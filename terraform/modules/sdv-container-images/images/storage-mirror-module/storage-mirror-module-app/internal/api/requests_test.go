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
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/controller"
	"storage-mirror-module/internal/dispatch"
)

type countingDispatcher struct {
	mu  sync.Mutex
	ids []string
}

func (d *countingDispatcher) Dispatch(_ context.Context, r dispatch.Request) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.ids = append(d.ids, r.Params["requestId"])
	return r.Params["requestId"], nil
}

func readyMirror(name string) *smv1.StorageMirror {
	return &smv1.StorageMirror{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "horizon"},
		Spec:   smv1.StorageMirrorSpec{Kind: smv1.KindGit, Git: &smv1.GitSpec{URL: "https://example.com/" + name + ".git"}},
		Status: smv1.StorageMirrorStatus{Phase: smv1.PhaseReady, LastRun: &smv1.RunStatus{WorkflowName: "create-1", RequestID: "a", Phase: "Succeeded"}}}
}

// TestParallelSyncPosts: two POSTs at the same time, with the controller running, start one run and get one request id.
func TestParallelSyncPosts(t *testing.T) {
	s, c := newServer(t, readyMirror("aosp"))
	d := &countingDispatcher{}
	r := &controller.MirrorReconciler{Client: c, Namespace: "horizon", WorkflowNamespace: "workflows", Dispatcher: d, Progress: s.Progress, Now: s.Now}
	req := ctrl.Request{NamespacedName: client.ObjectKey{Namespace: "horizon", Name: "aosp"}}
	reconcile := func() {
		if _, err := r.Reconcile(context.Background(), req); err != nil {
			t.Errorf("reconcile: %v", err)
		}
	}
	reconcile() // finalizer and first status, as on any mirror that exists for a moment

	var results [2]SyncResult
	var posts sync.WaitGroup
	start, stop, stopped := make(chan struct{}), make(chan struct{}), make(chan struct{})
	for i := range results {
		posts.Add(1)
		go func() {
			defer posts.Done()
			<-start
			rec := do(t, s, "POST", "/api/v1/mirrors/aosp/sync", "hapi", "")
			if rec.Code != http.StatusAccepted {
				t.Errorf("POST %d: %d %s", i, rec.Code, rec.Body)
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &results[i])
		}()
	}
	go func() {
		defer close(stopped)
		<-start
		for {
			select {
			case <-stop:
				return
			default:
				reconcile()
			}
		}
	}()
	close(start)
	posts.Wait()
	close(stop)
	<-stopped
	reconcile()
	if results[0].RequestID == "" || results[0].RequestID != results[1].RequestID {
		t.Fatalf("request ids differ: %+v", results)
	}
	if len(d.ids) != 1 || d.ids[0] != results[0].RequestID {
		t.Fatalf("dispatched %v for %+v", d.ids, results)
	}
}

func TestSyncResponsesAndPendingStatus(t *testing.T) {
	running := readyMirror("busy")
	running.Status.CurrentRun = &smv1.RunStatus{WorkflowName: "sync-7", RequestID: "r7", Phase: "Running"}
	s, c := newServer(t, readyMirror("aosp"), running)

	rec := do(t, s, "POST", "/api/v1/mirrors/aosp/sync", "hapi", "")
	var first SyncResult
	_ = json.Unmarshal(rec.Body.Bytes(), &first)
	id := first.RequestID
	if want := `{"mirror":"aosp","requestId":"` + id + `"}`; rec.Code != http.StatusAccepted || id == "" || strings.TrimSpace(rec.Body.String()) != want {
		t.Fatalf("sync: %d %s", rec.Code, rec.Body)
	}
	var m smv1.StorageMirror
	_ = c.Get(context.Background(), client.ObjectKey{Namespace: "horizon", Name: "aosp"}, &m)
	if m.Status.PendingRequestID != id || m.Status.PendingRequestAt == nil || m.Status.Phase != smv1.PhaseReady {
		t.Fatalf("status after the POST: %+v", m.Status)
	}
	if rec := do(t, s, "GET", "/api/v1/mirrors/aosp/status", "hapi", ""); !strings.Contains(rec.Body.String(), `"pendingRequestId":"`+id+`"`) {
		t.Fatalf("GET status: %s", rec.Body)
	}

	rec = do(t, s, "POST", "/api/v1/syncs", "hapi", `{"mirrors":["aosp","busy","nope"]}`)
	want := `{"batchId":"` + batchOf(t, rec) + `","items":[{"name":"aosp","requestId":"` + id + `"},{"name":"busy","requestId":"r7"},{"name":"nope"}],"results":[` +
		`{"mirror":"aosp","requestId":"` + id + `","detail":"a run was already requested"},` +
		`{"mirror":"busy","requestId":"r7","runId":"sync-7","detail":"a run is already active"},` +
		`{"mirror":"nope","detail":"mirror not found or not managed (use POST /api/v1/import)"}]}`
	if rec.Code != http.StatusAccepted || strings.TrimSpace(rec.Body.String()) != want {
		t.Fatalf("batch: %d %s", rec.Code, rec.Body)
	}
}

// TestSyncRightAfterCreateJoinsTheCreateRun: the create request id stays valid.
func TestSyncRightAfterCreateJoinsTheCreateRun(t *testing.T) {
	s, _ := newServer(t)
	rec := do(t, s, "POST", "/api/v1/mirrors", "hapi", `{"name":"k","kind":"git","git":{"url":"https://example.com/k.git"}}`)
	var created struct {
		RequestID string `json:"requestId"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if rec := do(t, s, "GET", "/api/v1/mirrors/k/status", "hapi", ""); !strings.Contains(rec.Body.String(), `"pendingRequestId":"`+created.RequestID+`"`) {
		t.Fatalf("status after create: %s", rec.Body)
	}
	var res SyncResult
	_ = json.Unmarshal(do(t, s, "POST", "/api/v1/mirrors/k/sync", "hapi", "").Body.Bytes(), &res)
	if created.RequestID == "" || res.RequestID != created.RequestID {
		t.Fatalf("create %q, sync %+v", created.RequestID, res)
	}
}
