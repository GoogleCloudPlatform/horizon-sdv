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

// Package report publishes progress: controller REST API, Argo progress file, log lines and a disk snapshot.
// Every channel is best effort; a failing one never fails the run.
package report

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"storage-mirror-sync/internal/progress"
)

// Usage is the share usage from statfs.
type Usage struct {
	CapacityBytes  int64 `json:"capacityBytes"`
	UsedBytes      int64 `json:"usedBytes"`
	AvailableBytes int64 `json:"availableBytes"`
}

// StatFS returns the usage of the file system holding path.
func StatFS(path string) (Usage, error) {
	var s syscall.Statfs_t
	if err := syscall.Statfs(path, &s); err != nil {
		return Usage{}, err
	}
	bs := int64(s.Bsize)
	total := int64(s.Blocks) * bs
	avail := int64(s.Bavail) * bs
	return Usage{CapacityBytes: total, UsedBytes: total - int64(s.Bfree)*bs, AvailableBytes: avail}, nil
}

// Reporter sends progress for one run. Publish is safe for concurrent use (the reporting loop and the final report).
type Reporter struct {
	ControllerURL string
	Token         string
	RunID         string
	Mirror        string
	// ArgoProgressFile is $ARGO_PROGRESS_FILE ("N/M").
	ArgoProgressFile string
	// SnapshotFile is <root>/.storage-mirror/progress/<dir>.json.
	SnapshotFile string
	HTTP         *http.Client

	// Wait pauses between two attempts of a final report; nil waits for real.
	Wait func(context.Context, time.Duration) error

	lfsDetected atomic.Bool
	mu          sync.Mutex
	lastLog     time.Time
	lastDisk    time.Time
}

// retryDelays are the pauses between the attempts of a final report.
var retryDelays = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}

// SetLFSDetected marks the run as having found git-lfs content.
func (r *Reporter) SetLFSDetected() { r.lfsDetected.Store(true) }

// LFSDetected reports whether SetLFSDetected was called.
func (r *Reporter) LFSDetected() bool { return r.lfsDetected.Load() }

// NewHTTPClient trusts only the controller CA in caFile. It fails when caFile is set but cannot be read or holds no
// certificate; it never falls back to the system roots then. An empty caFile uses the system roots.
func NewHTTPClient(caFile string) (*http.Client, error) {
	tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("controller CA: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("controller CA %s: no PEM certificate", caFile)
		}
		tr.TLSClientConfig.RootCAs = pool
	}
	return &http.Client{Timeout: 10 * time.Second, Transport: tr}, nil
}

// Publish sends one progress snapshot. final forces every channel and retries the controller.
func (r *Reporter) Publish(ctx context.Context, p progress.Progress, final bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	if r.ArgoProgressFile != "" {
		_ = os.WriteFile(r.ArgoProgressFile, []byte(p.ArgoProgress()), 0o644)
	}
	body, _ := json.Marshal(p)
	if final || now.Sub(r.lastLog) >= 30*time.Second {
		fmt.Printf("STORAGE_MIRROR_PROGRESS %s\n", body)
		r.lastLog = now
	}
	if r.SnapshotFile != "" && (final || now.Sub(r.lastDisk) >= 30*time.Second) {
		_ = os.MkdirAll(filepath.Dir(r.SnapshotFile), 0o2775)
		snap, _ := json.Marshal(map[string]interface{}{"runId": r.RunID, "mirror": r.Mirror, "progress": p, "updatedAt": now.UTC().Format(time.RFC3339)})
		_ = os.WriteFile(r.SnapshotFile, snap, 0o664)
		r.lastDisk = now
	}
	if r.ControllerURL == "" || r.Token == "" || r.RunID == "" {
		return
	}
	payload, _ := json.Marshal(map[string]interface{}{"mirror": r.Mirror, "progress": p, "lfsDetected": r.LFSDetected()})
	send := func() error { return r.send(ctx, http.MethodPut, "/internal/v1/runs/"+r.RunID+"/progress", payload) }
	if !final {
		// The next snapshot of the loop replaces this one.
		_ = send()
		return
	}
	if err := r.retry(ctx, send); err != nil {
		log.Printf("progress report: %v", err)
	}
}

// Catalog sends the catalog snapshot and the share usage. read is called for every attempt, so that a retry does not
// send a snapshot that another run has replaced.
func (r *Reporter) Catalog(ctx context.Context, read func() ([]byte, Usage, error)) {
	if r.ControllerURL == "" || r.Token == "" {
		return
	}
	if err := r.retry(ctx, func() error {
		metadata, usage, err := read()
		if err != nil {
			return err
		}
		payload, _ := json.Marshal(map[string]interface{}{"metadataYaml": string(metadata), "usage": usage})
		return r.send(ctx, http.MethodPost, "/internal/v1/catalog", payload)
	}); err != nil {
		log.Printf("catalog report: %v", err)
	}
}

// statusError is an answer of the controller other than success.
type statusError struct {
	request   string
	code      int
	transient bool
}

func (e *statusError) Error() string { return fmt.Sprintf("%s: HTTP %d", e.request, e.code) }

// retry repeats send while the controller answers with a transient error, until ctx is done.
func (r *Reporter) retry(ctx context.Context, send func() error) error {
	pause := r.Wait
	if pause == nil {
		pause = wait
	}
	for _, d := range retryDelays {
		err := send()
		var se *statusError
		if !errors.As(err, &se) || !se.transient {
			return err
		}
		if pause(ctx, d) != nil {
			return err
		}
	}
	return send()
}

func wait(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func (r *Reporter) send(ctx context.Context, method, path string, payload []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, r.ControllerURL+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+r.Token)
	client := r.HTTP
	if client == nil {
		client, _ = NewHTTPClient("")
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		// A 409 without Retry-After is a refusal that a retry does not change (volume destroyed).
		return &statusError{request: method + " " + path, code: res.StatusCode,
			transient: res.StatusCode >= 500 || res.StatusCode == http.StatusConflict && res.Header.Get("Retry-After") != ""}
	}
	return nil
}

// Loop publishes the tracker every interval until ctx ends.
func (r *Reporter) Loop(ctx context.Context, t *progress.Tracker, interval time.Duration) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			r.Publish(ctx, t.Snapshot(), false)
		}
	}
}
