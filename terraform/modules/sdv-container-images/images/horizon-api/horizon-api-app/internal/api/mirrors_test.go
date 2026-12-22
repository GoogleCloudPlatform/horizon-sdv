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
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/acn-horizon-sdv/horizon-api/internal/catalog"
	"github.com/acn-horizon-sdv/horizonauth"
)

func routeFor(t *testing.T, method, pattern string) mirrorRoute {
	t.Helper()
	for _, rt := range mirrorRoutes() {
		if rt.method == method && rt.pattern == pattern {
			return rt
		}
	}
	t.Fatalf("no route %s %s", method, pattern)
	return mirrorRoute{}
}

func mirrorServer(t *testing.T, upstream http.Handler, enabled bool) *Server {
	t.Helper()
	srv := httptest.NewServer(upstream)
	t.Cleanup(srv.Close)
	tok := filepath.Join(t.TempDir(), "horizon-api")
	if err := os.WriteFile(tok, []byte("module-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return &Server{opt: Options{
		MirrorModuleURL:       srv.URL,
		MirrorModuleTokenFile: tok,
		MirrorModuleEnabled:   func(context.Context) (bool, error) { return enabled, nil },
	}}
}

func TestMirrorProxyForwards(t *testing.T) {
	t.Parallel()
	var gotPath, gotQuery, gotAuth, gotUser, gotFrom, gotBody string
	s := mirrorServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.RawQuery
		gotAuth, gotUser, gotFrom = r.Header.Get("Authorization"), r.Header.Get("X-Horizon-User"), r.Header.Get("X-Horizon-Submitted-From")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"requestId":"r1"}`))
	}), true)
	req := httptest.NewRequest("DELETE", "/v1/storage-mirror/mirrors/aosp?purge=true&confirm=aosp", strings.NewReader(`{}`))
	req.SetPathValue("name", "aosp")
	req.Header.Set("X-Horizon-Submitted-From", "horizon-cli")
	rec := httptest.NewRecorder()
	s.handleMirrorProxy(rec, req, &horizonauth.Principal{Subject: "jane"}, routeFor(t, "DELETE", "/v1/storage-mirror/mirrors/{name}"))
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), "r1") {
		t.Fatalf("response %d %s", rec.Code, rec.Body)
	}
	if gotPath != "/api/v1/mirrors/aosp" || gotQuery != "purge=true&confirm=aosp" || gotAuth != "Bearer module-token" || gotUser != "jane" || gotFrom != "horizon-cli" || gotBody != "{}" {
		t.Fatalf("upstream %q %q %q %q %q %q", gotPath, gotQuery, gotAuth, gotUser, gotFrom, gotBody)
	}
}

func TestMirrorProxyGates(t *testing.T) {
	t.Parallel()
	called := false
	up := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true })

	disabled := mirrorServer(t, up, false)
	rec := httptest.NewRecorder()
	disabled.handleMirrorProxy(rec, httptest.NewRequest("GET", "/v1/storage-mirror/mirrors", nil), &horizonauth.Principal{}, routeFor(t, "GET", "/v1/storage-mirror/mirrors"))
	if rec.Code != http.StatusNotFound || called {
		t.Fatalf("disabled module: %d called=%v", rec.Code, called)
	}

	enabled := mirrorServer(t, up, true)
	bad := httptest.NewRequest("GET", "/v1/storage-mirror/mirrors/x", nil)
	bad.SetPathValue("name", "Bad_Name")
	rec = httptest.NewRecorder()
	enabled.handleMirrorProxy(rec, bad, &horizonauth.Principal{}, routeFor(t, "GET", "/v1/storage-mirror/mirrors/{name}"))
	if rec.Code != http.StatusBadRequest || called {
		t.Fatalf("name validation: %d called=%v", rec.Code, called)
	}
}

func TestMirrorBatchRoute(t *testing.T) {
	t.Parallel()
	var got []string
	s := mirrorServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}), true)
	const id = "0123456789abcdef01234567"
	for _, batch := range []string{id, "short", "../mirrors", "0123456789ABCDEF01234567"} {
		req := httptest.NewRequest("GET", "/v1/storage-mirror/syncs/x", nil)
		req.SetPathValue("batchId", batch)
		rec := httptest.NewRecorder()
		s.handleMirrorProxy(rec, req, &horizonauth.Principal{}, routeFor(t, "GET", "/v1/storage-mirror/syncs/{batchId}"))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d", batch, rec.Code)
		}
	}
	if len(got) != 1 || got[0] != "GET /api/v1/syncs/"+id {
		t.Errorf("upstream calls %q", got)
	}
}

// mirrorPath fills the parameters of a route pattern with valid values.
func mirrorPath(rt mirrorRoute) string {
	return strings.NewReplacer("{name}", "aosp", "{batchId}", "0123456789abcdef01234567").Replace(rt.pattern)
}

// newMirrorRoleEnv is a roleEnv whose Storage Mirror module is enabled and answers 200 to every
// call. upstreamCalls counts the calls that reached the module.
func newMirrorRoleEnv(t *testing.T, auth authFixture, roleChecks bool) (e *roleEnv, logs *bytes.Buffer, upstreamCalls *atomic.Int32) {
	t.Helper()
	upstreamCalls = &atomic.Int32{}
	e = newRoleEnv(t, auth, horizonauth.DefaultRoleOrder, roleChecks)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(up.Close)
	e.srv.opt.MirrorModuleURL = up.URL
	e.srv.opt.MirrorModuleToken = "module-token"
	e.srv.opt.MirrorModuleEnabled = func(context.Context) (bool, error) { return true, nil }
	return e, attachAuditBuffer(t, e), upstreamCalls
}

func TestMirrorRouteAuthorizationAndAudit(t *testing.T) {
	auth := newAuthFixture(t)
	e, logs, upstreamCalls := newMirrorRoleEnv(t, auth, true)
	for _, rt := range mirrorRoutes() {
		path := mirrorPath(rt)
		t.Run(rt.method+" "+path, func(t *testing.T) {
			logs.Reset()
			upstreamCalls.Store(0)
			if rec := e.call(rt.method, path, "{}", nil); rec.Code != http.StatusUnauthorized {
				t.Fatalf("no token: status %d, want 401", rec.Code)
			}
			if !rt.mutating() {
				for _, claims := range []map[string]any{viewerClaims, developerClaims, adminClaims} {
					if rec := e.call(rt.method, path, "", claims); rec.Code != http.StatusOK {
						t.Fatalf("read: status %d %s", rec.Code, rec.Body)
					}
				}
				if logs.Len() != 0 {
					t.Fatalf("reads are not audited: %s", logs)
				}
				return
			}
			if f := wantForbidden(t, e.call(rt.method, path, "{}", viewerClaims), "admin", "viewer"); f.Reason != capMirrorsAdmin.Reason {
				t.Errorf("reason = %q, want %q", f.Reason, capMirrorsAdmin.Reason)
			}
			wantForbidden(t, e.call(rt.method, path, "{}", developerClaims), "admin", "developer")
			if got := upstreamCalls.Load(); got != 0 {
				t.Fatalf("%d refused calls reached the module", got)
			}
			if rec := e.call(rt.method, path, "{}", adminClaims); rec.Code != http.StatusOK || upstreamCalls.Load() != 1 {
				t.Fatalf("admin: status %d %s", rec.Code, rec.Body)
			}
			entries := decodeAuditEntries(t, logs)
			wantResults := []string{horizonauth.AuditResultUnauthorized, horizonauth.AuditResultDenied, horizonauth.AuditResultDenied, horizonauth.AuditResultSucceeded}
			if len(entries) != len(wantResults) {
				t.Fatalf("write audit: %+v", entries)
			}
			wantTarget := "aosp"
			switch {
			case strings.HasPrefix(rt.pattern, "/v1/storage-mirror/volume"):
				wantTarget = "volume"
			case !strings.Contains(rt.pattern, "{name}"):
				wantTarget = strings.TrimPrefix(rt.pattern, "/v1/storage-mirror/")
			}
			for i, entry := range entries {
				if entry.Result != wantResults[i] || entry.Action != rt.auditAction || !strings.HasPrefix(entry.Action, "mirrors.") || entry.Target != wantTarget {
					t.Errorf("audit entry %d = %+v, want result %s, action %s, target %s", i, entry, wantResults[i], rt.auditAction, wantTarget)
				}
			}
		})
	}
}

func TestMirrorVolumeRecreate(t *testing.T) {
	t.Parallel()
	rt := routeFor(t, "POST", "/v1/storage-mirror/volume/recreate")
	if rt.auditAction != "mirrors.volume.recreate" || routeFor(t, "DELETE", "/v1/storage-mirror/volume").auditAction != "mirrors.volume.destroy" {
		t.Fatalf("audit action %q", rt.auditAction)
	}
	var got string
	s := mirrorServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Method + " " + r.URL.RequestURI()
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"detail":"the volume is not destroyed"}`))
	}), true)
	rec := httptest.NewRecorder()
	s.handleMirrorProxy(rec, httptest.NewRequest("POST", "/v1/storage-mirror/volume/recreate?confirm=sdv-storage-mirror", nil), &horizonauth.Principal{}, rt)
	if got != "POST /api/v1/volume/recreate?confirm=sdv-storage-mirror" || rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "not destroyed") {
		t.Fatalf("upstream %q, answer %d %s", got, rec.Code, rec.Body)
	}
}

func TestMirrorRoutesWithRoleChecksOff(t *testing.T) {
	auth := newAuthFixture(t)
	e, _, upstreamCalls := newMirrorRoleEnv(t, auth, false)
	for _, rt := range mirrorRoutes() {
		path := mirrorPath(rt)
		t.Run(rt.method+" "+path, func(t *testing.T) {
			upstreamCalls.Store(0)
			if rec := e.call(rt.method, path, "{}", nil); rec.Code != http.StatusUnauthorized {
				t.Fatalf("no token: status %d, want 401", rec.Code)
			}
			// With role checks off a signed-in user keeps the access they had before.
			if rec := e.call(rt.method, path, "{}", viewerClaims); rec.Code != http.StatusOK || upstreamCalls.Load() != 1 {
				t.Fatalf("viewer: status %d %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestMirrorProxyUpstreamUnauthorized(t *testing.T) {
	t.Parallel()
	s := mirrorServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) }), true)
	rec := httptest.NewRecorder()
	s.handleMirrorProxy(rec, httptest.NewRequest("GET", "/v1/storage-mirror/volume", nil), &horizonauth.Principal{}, routeFor(t, "GET", "/v1/storage-mirror/volume"))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("got %d", rec.Code)
	}
}

func TestOpenAPIDocumentsMirrorPaths(t *testing.T) {
	t.Parallel()
	b, err := catalog.OpenAPISpec(nil, catalog.RetentionOpenAPI{})
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]interface{} `json:"paths"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	for _, rt := range mirrorRoutes() {
		if _, ok := doc.Paths[rt.pattern]; !ok {
			t.Errorf("OpenAPI misses %s", rt.pattern)
		}
	}
}

// TestOpenAPIDocumentsRunOptions: the per-run options of the storage-mirror controller, by body.
func TestOpenAPIDocumentsRunOptions(t *testing.T) {
	t.Parallel()
	b, err := catalog.OpenAPISpec(nil, catalog.RetentionOpenAPI{})
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			RequestBody struct {
				Required bool `json:"required"`
				Content  map[string]struct {
					Schema struct {
						Properties map[string]struct {
							Enum []string `json:"enum"`
						} `json:"properties"`
					} `json:"schema"`
				} `json:"content"`
			} `json:"requestBody"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path, timeout string
		required      bool
	}{
		{"/v1/storage-mirror/mirrors", "firstRunSyncTimeout", true},
		{"/v1/storage-mirror/mirrors/{name}/sync", "syncTimeout", false},
		{"/v1/storage-mirror/syncs", "syncTimeout", true},
	} {
		body := doc.Paths[tc.path]["post"].RequestBody
		props := body.Content["application/json"].Schema.Properties
		_, timeout := props[tc.timeout]
		if body.Required != tc.required || !timeout || strings.Join(props["gc"].Enum, ",") != "None,Auto,Aggressive" {
			t.Errorf("%s: required %v, properties %v", tc.path, body.Required, props)
		}
	}
}

// TestCLIOpenAPICopyMatchesMirrorPaths compares the mirror paths with the copy embedded in the CLI.
func TestCLIOpenAPICopyMatchesMirrorPaths(t *testing.T) {
	t.Parallel()
	dir, _ := os.Getwd()
	var embedded []byte
	for i := 0; i < 12 && dir != "/" && embedded == nil; i++ {
		embedded, _ = os.ReadFile(filepath.Join(dir, "tools", "horizon", "internal", "openapi_embed.json"))
		dir = filepath.Dir(dir)
	}
	if embedded == nil {
		t.Skip("CLI not found (image build context)")
	}
	b, err := catalog.OpenAPISpec(nil, catalog.RetentionOpenAPI{})
	if err != nil {
		t.Fatal(err)
	}
	var want, got struct {
		Paths map[string]interface{} `json:"paths"`
	}
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(embedded, &got); err != nil {
		t.Fatal(err)
	}
	for _, rt := range mirrorRoutes() {
		if !reflect.DeepEqual(got.Paths[rt.pattern], want.Paths[rt.pattern]) {
			t.Errorf("tools/horizon/internal/openapi_embed.json differs for %s", rt.pattern)
		}
	}
}

func TestMirrorProxyHidesUpstreamServerErrors(t *testing.T) {
	t.Parallel()
	s := mirrorServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"etcdserver: internal detail"}`, http.StatusInternalServerError)
	}), true)
	rec := httptest.NewRecorder()
	s.handleMirrorProxy(rec, httptest.NewRequest("GET", "/v1/storage-mirror/volume", nil), &horizonauth.Principal{}, routeFor(t, "GET", "/v1/storage-mirror/volume"))
	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "etcdserver") {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
}
