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
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/controller"
)

func annotations(t *testing.T, c client.Client, name string) map[string]string {
	t.Helper()
	var m smv1.StorageMirror
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: "horizon", Name: name}, &m); err != nil {
		t.Fatal(err)
	}
	return m.Annotations
}

func TestRunOptionValidation(t *testing.T) {
	const timeoutMsg = ": must be a duration greater than zero, for example 6h or 90m"
	bad := map[string]string{`"gc":"Sometimes"`: "gc: must be None, Auto or Aggressive", `"gc":""`: "gc: must be None, Auto or Aggressive"}
	for _, v := range []string{"", " ", "soon", "6 hours", "0", "0s", "0h", "-1h", "-5", "-1d", "NaN", "inf", "infh", "1e300h", "9999999999h", "h"} {
		bad[`"syncTimeout":"`+v+`"`] = "syncTimeout" + timeoutMsg
	}
	for field, msg := range bad {
		s, c := newServer(t, readyMirror("aosp"), readyMirror("kernel"))
		want := `{"detail":"` + msg + `"}`
		for path, body := range map[string]string{
			"/api/v1/mirrors/aosp/sync": `{` + field + `}`,
			"/api/v1/syncs":             `{"mirrors":["aosp","kernel"],` + field + `}`,
		} {
			if rec := do(t, s, "POST", path, "hapi", body); rec.Code != http.StatusUnprocessableEntity || strings.TrimSpace(rec.Body.String()) != want {
				t.Errorf("%s %s: %d %s", path, body, rec.Code, rec.Body)
			}
		}
		for _, name := range []string{"aosp", "kernel"} {
			if a := annotations(t, c, name); len(a) != 0 {
				t.Errorf("%s: a refused request left %v on %s", field, a, name)
			}
		}
		field = strings.Replace(field, "syncTimeout", "firstRunSyncTimeout", 1)
		want = strings.Replace(want, "syncTimeout", "firstRunSyncTimeout", 1)
		rec := do(t, s, "POST", "/api/v1/mirrors", "hapi", `{"name":"new","kind":"git","git":{"url":"https://example.com/n.git"},`+field+`}`)
		if rec.Code != http.StatusUnprocessableEntity || strings.TrimSpace(rec.Body.String()) != want {
			t.Errorf("create %s: %d %s", field, rec.Code, rec.Body)
		}
		if rec := do(t, s, "GET", "/api/v1/mirrors/new", "hapi", ""); rec.Code != http.StatusNotFound {
			t.Errorf("create %s: the mirror exists", field)
		}
	}
	s, _ := newServer(t, readyMirror("aosp"))
	for _, body := range []string{`{"gc":1}`, `{"timeout":"6h"}`} {
		if rec := do(t, s, "POST", "/api/v1/mirrors/aosp/sync", "hapi", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
}

func TestRunOptionsAreStoredWithTheRequest(t *testing.T) {
	for _, tc := range []struct{ body, gc, timeout string }{
		{``, "", ""},
		{`{}`, "", ""},
		{`{"gc":null,"syncTimeout":null}`, "", ""},
		{`{"gc":"none"}`, "None", ""},
		{`{"gc":"Aggressive","syncTimeout":"6h"}`, "Aggressive", "6h0m0s"},
		{`{"syncTimeout":"1.5d"}`, "", "36h0m0s"},
		{`{"syncTimeout":" 90 "}`, "", "1m30s"},
	} {
		s, c := newServer(t, readyMirror("aosp"))
		rec := do(t, s, "POST", "/api/v1/mirrors/aosp/sync", "hapi", tc.body)
		var res SyncResult
		_ = json.Unmarshal(rec.Body.Bytes(), &res)
		if rec.Code != http.StatusAccepted || res.RequestID == "" || res.Detail != "" {
			t.Fatalf("%s: %d %s", tc.body, rec.Code, rec.Body)
		}
		a := annotations(t, c, "aosp")
		id := res.RequestID
		if tc.gc == "" && tc.timeout == "" {
			id = ""
		}
		if a[controller.AnnotationSyncGC] != tc.gc || a[controller.AnnotationSyncTimeout] != tc.timeout || a[controller.AnnotationSyncOptionsFor] != id {
			t.Errorf("%s: %v", tc.body, a)
		}
	}
}

func TestCreateOptionsAreNotStoredInTheSpec(t *testing.T) {
	s, c := newServer(t)
	rec := do(t, s, "POST", "/api/v1/mirrors", "hapi",
		`{"name":"k","kind":"git","git":{"url":"https://example.com/k.git"},"syncTimeout":"8h","gc":"Auto","firstRunSyncTimeout":"30h"}`)
	var created struct {
		RequestID string `json:"requestId"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	a := annotations(t, c, "k")
	if rec.Code != http.StatusCreated || a[controller.AnnotationSyncOptionsFor] != created.RequestID || a[controller.AnnotationSyncGC] != "Auto" || a[controller.AnnotationSyncTimeout] != "30h0m0s" {
		t.Fatalf("%d %s: %v", rec.Code, rec.Body, a)
	}
	var m smv1.StorageMirror
	_ = c.Get(context.Background(), client.ObjectKey{Namespace: "horizon", Name: "k"}, &m)
	if m.Spec.SyncTimeout != "8h" {
		t.Fatalf("spec %+v", m.Spec)
	}
}

func TestJoinedSyncNamesTheOptionsNotApplied(t *testing.T) {
	running := readyMirror("busy")
	running.Status.CurrentRun = &smv1.RunStatus{WorkflowName: "sync-7", RequestID: "r7", Phase: "Running"}
	s, _ := newServer(t, readyMirror("aosp"), running)
	var first SyncResult
	_ = json.Unmarshal(do(t, s, "POST", "/api/v1/mirrors/aosp/sync", "hapi", `{"gc":"None"}`).Body.Bytes(), &first)
	for body, want := range map[string]string{
		`{"mirrors":["aosp","busy"],"gc":"None"}`: `{"results":[` +
			`{"mirror":"aosp","requestId":"` + first.RequestID + `","detail":"a run was already requested"},` +
			`{"mirror":"busy","requestId":"r7","runId":"sync-7","detail":"a run is already active; not applied: gc"}]}`,
		`{"mirrors":["aosp","busy"],"gc":"Auto","syncTimeout":"1h"}`: `{"results":[` +
			`{"mirror":"aosp","requestId":"` + first.RequestID + `","detail":"a run was already requested; not applied: gc, syncTimeout"},` +
			`{"mirror":"busy","requestId":"r7","runId":"sync-7","detail":"a run is already active; not applied: gc, syncTimeout"}]}`,
	} {
		rec := do(t, s, "POST", "/api/v1/syncs", "hapi", body)
		want = `{"batchId":"` + batchOf(t, rec) + `","items":[{"name":"aosp","requestId":"` + first.RequestID + `"},{"name":"busy","requestId":"r7"}],` + strings.TrimPrefix(want, "{")
		if rec.Code != http.StatusAccepted || strings.TrimSpace(rec.Body.String()) != want {
			t.Errorf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
}
