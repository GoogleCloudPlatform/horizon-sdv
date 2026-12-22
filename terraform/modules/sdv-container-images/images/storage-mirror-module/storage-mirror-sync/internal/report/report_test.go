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

package report

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"storage-mirror-sync/internal/progress"
)

func TestPublishAllChannels(t *testing.T) {
	var path, auth string
	var body map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, auth = r.URL.Path, r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	dir := t.TempDir()
	r := &Reporter{ControllerURL: srv.URL, Token: "tok", RunID: "run-1", Mirror: "m",
		ArgoProgressFile: filepath.Join(dir, "progress"), SnapshotFile: filepath.Join(dir, "snap", "m.json"), HTTP: srv.Client()}
	r.Publish(context.Background(), progress.Progress{Phase: "fetch", OverallPercent: 42}, true)
	if path != "/internal/v1/runs/run-1/progress" || auth != "Bearer tok" || body["mirror"] != "m" {
		t.Fatalf("request %s %s %v", path, auth, body)
	}
	if b, _ := os.ReadFile(r.ArgoProgressFile); string(b) != "42/100" {
		t.Fatalf("argo progress %q", b)
	}
	if _, err := os.Stat(r.SnapshotFile); err != nil {
		t.Fatal("snapshot missing")
	}
	r.Catalog(context.Background(), func() ([]byte, Usage, error) {
		return []byte("horizon-mirrors: {}\n"), Usage{CapacityBytes: 1}, nil
	})
	if path != "/internal/v1/catalog" || body["metadataYaml"] != "horizon-mirrors: {}\n" {
		t.Fatalf("catalog %s %v", path, body)
	}
}

// TestConcurrentPublish runs the reporting loop, a final Publish and SetLFSDetected at the same time (go test -race).
func TestConcurrentPublish(t *testing.T) {
	var last map[string]interface{}
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		last = b
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	dir := t.TempDir()
	r := &Reporter{ControllerURL: srv.URL, Token: "tok", RunID: "run-1", Mirror: "m", HTTP: srv.Client(),
		ArgoProgressFile: filepath.Join(dir, "progress"), SnapshotFile: filepath.Join(dir, "m.json")}
	tr := progress.NewTracker("git", 3, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Loop(ctx, tr, time.Millisecond); close(done) }()
	for i := 0; i < 20; i++ {
		tr.SetCounts(int64(i), 20, "p")
		if i == 10 {
			r.SetLFSDetected()
		}
		r.Publish(ctx, tr.Snapshot(), i%5 == 0)
		time.Sleep(time.Millisecond)
	}
	r.Publish(ctx, tr.Snapshot(), true)
	cancel()
	<-done
	mu.Lock()
	defer mu.Unlock()
	if last["lfsDetected"] != true {
		t.Fatalf("last report %v", last)
	}
}

func TestStatFS(t *testing.T) {
	u, err := StatFS(t.TempDir())
	if err != nil || u.CapacityBytes <= 0 || u.AvailableBytes > u.CapacityBytes {
		t.Fatalf("%+v %v", u, err)
	}
}

func TestNewHTTPClientNeverFallsBackToSystemRoots(t *testing.T) {
	if _, err := NewHTTPClient(filepath.Join(t.TempDir(), "missing.crt")); err == nil {
		t.Fatal("missing CA file accepted")
	}
	empty := filepath.Join(t.TempDir(), "empty.crt")
	_ = os.WriteFile(empty, []byte("not a certificate"), 0o600)
	if _, err := NewHTTPClient(empty); err == nil {
		t.Fatal("CA file without a certificate accepted")
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer srv.Close()
	ca := filepath.Join(t.TempDir(), "ca.crt")
	_ = os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600)
	c, err := NewHTTPClient(ca)
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Get(srv.URL)
	if err != nil {
		t.Fatalf("CA from file not trusted: %v", err)
	}
	res.Body.Close()
}

// TestFinalReportsAreRetried: 5xx and a 409 with Retry-After are repeated after 1, 2 and 4 seconds; a refusal is not.
func TestFinalReportsAreRetried(t *testing.T) {
	const transient409 = -http.StatusConflict
	for name, tc := range map[string]struct {
		answers []int
		waits   []time.Duration
	}{
		"success":           {[]int{204}, nil},
		"5xx, then success": {[]int{503, 500, 204}, []time.Duration{time.Second, 2 * time.Second}},
		"transient 409":     {[]int{transient409, 204}, []time.Duration{time.Second}},
		"always 5xx":        {[]int{500, 500, 500, 500}, []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}},
		"volume destroyed":  {[]int{409}, nil},
		"wrong mirror":      {[]int{403}, nil},
		"unknown run":       {[]int{404}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			var bodies []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var b struct{ MetadataYaml string }
				_ = json.NewDecoder(r.Body).Decode(&b)
				bodies = append(bodies, b.MetadataYaml)
				code := http.StatusTeapot
				if len(bodies) <= len(tc.answers) {
					code = tc.answers[len(bodies)-1]
				}
				if code < 0 {
					w.Header().Set("Retry-After", "1")
					code = -code
				}
				w.WriteHeader(code)
			}))
			defer srv.Close()
			var waits []time.Duration
			r := &Reporter{ControllerURL: srv.URL, Token: "tok", RunID: "run-1", Mirror: "m", HTTP: srv.Client(),
				Wait: func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }}
			reads := 0
			r.Catalog(context.Background(), func() ([]byte, Usage, error) {
				reads++
				return []byte{byte('0' + reads)}, Usage{}, nil
			})
			if len(bodies) != len(tc.answers) || !slices.Equal(waits, tc.waits) {
				t.Fatalf("catalog: %d requests, waits %v", len(bodies), waits)
			}
			for i, b := range bodies {
				if b != string(byte('1'+i)) {
					t.Fatalf("attempt %d sent catalog %q", i+1, b)
				}
			}
			bodies, waits = nil, nil
			r.Publish(context.Background(), progress.Progress{}, true)
			if len(bodies) != len(tc.answers) || !slices.Equal(waits, tc.waits) {
				t.Fatalf("final progress: %d requests, waits %v", len(bodies), waits)
			}
			bodies, waits = nil, nil
			r.Publish(context.Background(), progress.Progress{}, false)
			if len(bodies) != 1 || len(waits) != 0 {
				t.Fatalf("progress of the loop: %d requests, waits %v", len(bodies), waits)
			}
		})
	}
}

func TestRetryEndsWithContext(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n++
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	begin := time.Now()
	(&Reporter{ControllerURL: srv.URL, Token: "tok", RunID: "run-1", HTTP: srv.Client()}).Publish(ctx, progress.Progress{}, true)
	if d := time.Since(begin); n != 1 || d > 900*time.Millisecond {
		t.Fatalf("%d requests in %s", n, d)
	}
}
