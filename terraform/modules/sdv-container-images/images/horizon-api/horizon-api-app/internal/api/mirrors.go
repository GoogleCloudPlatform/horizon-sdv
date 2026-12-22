// Copyright (c) 2026 Accenture, All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//         http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package api

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/acn-horizon-sdv/horizon-api/internal/workflow"
	"github.com/acn-horizon-sdv/horizonauth"
)

// MirrorModuleName is the Module Manager catalog name of the Storage Mirror module.
const MirrorModuleName = "storage-mirror"

const (
	mirrorProxyTimeout = 30 * time.Second
	mirrorMaxBody      = 1 << 20
)

var mirrorNameRe = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

var mirrorBatchRe = regexp.MustCompile(`^[0-9a-f]{24}$`)

// mirrorRoute is one public Storage Mirror route and its upstream path on the module.
type mirrorRoute struct {
	method      string
	pattern     string
	upstream    func(r *http.Request) string
	auditAction string // Empty for reads.
}

func (rt mirrorRoute) mutating() bool {
	return rt.method != http.MethodGet
}

func mirrorRoutes() []mirrorRoute {
	name := func(suffix string) func(*http.Request) string {
		return func(r *http.Request) string { return "/api/v1/mirrors/" + url.PathEscape(r.PathValue("name")) + suffix }
	}
	batch := func(r *http.Request) string { return "/api/v1/syncs/" + url.PathEscape(r.PathValue("batchId")) }
	fixed := func(p string) func(*http.Request) string { return func(*http.Request) string { return p } }
	return []mirrorRoute{
		{"GET", "/v1/storage-mirror/mirrors", fixed("/api/v1/mirrors"), ""},
		{"POST", "/v1/storage-mirror/mirrors", fixed("/api/v1/mirrors"), "mirrors.create"},
		{"GET", "/v1/storage-mirror/mirrors/{name}", name(""), ""},
		{"PATCH", "/v1/storage-mirror/mirrors/{name}", name(""), "mirrors.update"},
		{"DELETE", "/v1/storage-mirror/mirrors/{name}", name(""), "mirrors.delete"},
		{"POST", "/v1/storage-mirror/mirrors/{name}/sync", name("/sync"), "mirrors.sync"},
		{"POST", "/v1/storage-mirror/mirrors/{name}/sync/cancel", name("/sync/cancel"), "mirrors.cancel"},
		{"GET", "/v1/storage-mirror/mirrors/{name}/status", name("/status"), ""},
		{"GET", "/v1/storage-mirror/mirrors/{name}/runs", name("/runs"), ""},
		{"POST", "/v1/storage-mirror/syncs", fixed("/api/v1/syncs"), "mirrors.sync"},
		{"GET", "/v1/storage-mirror/syncs/{batchId}", batch, ""},
		{"POST", "/v1/storage-mirror/import", fixed("/api/v1/import"), "mirrors.import"},
		{"GET", "/v1/storage-mirror/volume", fixed("/api/v1/volume"), ""},
		{"DELETE", "/v1/storage-mirror/volume", fixed("/api/v1/volume"), "mirrors.volume.destroy"},
		{"POST", "/v1/storage-mirror/volume/recreate", fixed("/api/v1/volume/recreate"), "mirrors.volume.recreate"},
		{"GET", "/v1/storage-mirror/config", fixed("/api/v1/config"), ""},
	}
}

func (s *Server) registerMirrorRoutes(
	authed func(string, capability, authedHandler),
	audited func(string, capability, string, func(*http.Request) string, authedHandler),
) {
	for _, rt := range mirrorRoutes() {
		pattern := rt.method + " " + rt.pattern
		handler := func(w http.ResponseWriter, r *http.Request, p *horizonauth.Principal) {
			s.handleMirrorProxy(w, r, p, rt)
		}
		if rt.mutating() {
			audited(pattern, capMirrorsAdmin, rt.auditAction, mirrorAuditTarget, handler)
		} else {
			authed(pattern, capView, handler)
		}
	}
}

func mirrorAuditTarget(r *http.Request) string {
	if name := r.PathValue("name"); name != "" {
		return name
	}
	// "volume" for every write call on the volume; the action tells them apart.
	return strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/storage-mirror/"), "/recreate")
}

func (s *Server) mirrorModuleEnabled(ctx context.Context) (bool, error) {
	if s.opt.MirrorModuleEnabled != nil {
		return s.opt.MirrorModuleEnabled(ctx)
	}
	if s.opt.Catalog == nil {
		return false, errors.New("catalog not configured")
	}
	return s.opt.Catalog.ModuleEnabled(ctx, MirrorModuleName)
}

// handleMirrorProxy forwards one Storage Mirror call to the module's in-cluster REST API as caller horizon-api.
func (s *Server) handleMirrorProxy(w http.ResponseWriter, r *http.Request, p *horizonauth.Principal, rt mirrorRoute) {
	if n := r.PathValue("name"); n != "" && !mirrorNameRe.MatchString(n) {
		http.Error(w, "invalid mirror name", http.StatusBadRequest)
		return
	}
	if id := r.PathValue("batchId"); id != "" && !mirrorBatchRe.MatchString(id) {
		http.Error(w, "batch not found or expired", http.StatusNotFound)
		return
	}
	enabled, err := s.mirrorModuleEnabled(r.Context())
	if err != nil {
		log.Printf("storage-mirror enabled check: %v", err)
		http.Error(w, "could not resolve module state", http.StatusInternalServerError)
		return
	}
	if !enabled {
		http.Error(w, "storage-mirror module is not enabled", http.StatusNotFound)
		return
	}
	if s.opt.MirrorModuleURL == "" {
		http.Error(w, "storage-mirror module not configured", http.StatusServiceUnavailable)
		return
	}
	token, err := readSecretFile(s.opt.MirrorModuleTokenFile, s.opt.MirrorModuleToken)
	if err != nil || token == "" {
		http.Error(w, "storage-mirror module token not configured", http.StatusServiceUnavailable)
		return
	}
	client, err := moduleHTTPClient(s.opt.MirrorModuleCAFile, mirrorProxyTimeout)
	if err != nil {
		log.Printf("storage-mirror client: %v", err)
		http.Error(w, "storage-mirror module CA not configured", http.StatusServiceUnavailable)
		return
	}
	target := strings.TrimSuffix(s.opt.MirrorModuleURL, "/") + rt.upstream(r)
	if q := r.URL.RawQuery; q != "" {
		target += "?" + q
	}
	var body io.Reader
	if r.Body != nil && r.Method != http.MethodGet {
		body = io.LimitReader(r.Body, mirrorMaxBody)
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, target, body)
	if err != nil {
		http.Error(w, "failed to create proxy request", http.StatusInternalServerError)
		return
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Horizon-User", p.Subject)
	if from, err := workflow.ParseSubmittedFromHeader(r); err == nil && from != "" {
		req.Header.Set("X-Horizon-Submitted-From", from)
	}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("storage-mirror proxy: %v", err)
		if errors.Is(err, context.DeadlineExceeded) {
			http.Error(w, "storage-mirror module timed out", http.StatusGatewayTimeout)
			return
		}
		http.Error(w, "failed to proxy to storage-mirror module", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		http.Error(w, "storage-mirror module rejected the Horizon API token", http.StatusBadGateway)
		return
	}
	if resp.StatusCode >= http.StatusInternalServerError {
		// Upstream 5xx bodies carry internal errors (Kubernetes API messages); log them, return a generic body.
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		log.Printf("storage-mirror proxy: upstream HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
		http.Error(w, "storage-mirror module error", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 16<<20))
}

// readSecretFile reads a mounted secret key on every call (rotation), falling back to a static value.
func readSecretFile(path, fallback string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return strings.TrimSpace(fallback), nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

func moduleHTTPClient(caFile string, timeout time.Duration) (*http.Client, error) {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		base = &http.Transport{}
	}
	tr := base.Clone()
	if caFile = strings.TrimSpace(caFile); caFile != "" {
		pemBytes, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("read CA: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pemBytes) {
			return nil, errors.New("parse CA")
		}
		tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool}
	}
	return &http.Client{Timeout: timeout, Transport: tr}, nil
}
