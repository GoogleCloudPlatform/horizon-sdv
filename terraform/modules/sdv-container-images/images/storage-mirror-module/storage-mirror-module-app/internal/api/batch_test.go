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
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	smv1 "storage-mirror-module/api/v1alpha1"
)

// batchOf returns the batch id of a POST /syncs answer.
func batchOf(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		BatchID string `json:"batchId"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if !regexp.MustCompile("^[0-9a-f]{24}$").MatchString(body.BatchID) {
		t.Fatalf("batchId: %d %s", rec.Code, rec.Body)
	}
	return body.BatchID
}

func batchTime(minute int) time.Time { return time.Date(2026, 11, 25, 12, minute, 0, 0, time.UTC) }

// inBatch returns a mirror that is in batch b1 (requested at minute 5, size mirrors) with the given phase.
func inBatch(name, phase string, size int32) *smv1.StorageMirror {
	m := readyMirror(name)
	m.Status.Batches = []smv1.BatchMember{{BatchID: "b1", RequestedAt: metav1.NewTime(batchTime(5)), Size: size, RequestID: "r-" + name, Phase: phase}}
	return m
}

func getBatch(t *testing.T, id string, mirrors ...client.Object) (int, BatchView) {
	t.Helper()
	s, _ := newServer(t, mirrors...)
	rec := do(t, s, "GET", "/api/v1/syncs/"+id, "hapi", "")
	var v BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &v)
	return rec.Code, v
}

func TestBatchAggregate(t *testing.T) {
	for _, tc := range []struct {
		phases string
		size   int32
		want   BatchAggregate
	}{
		{"Succeeded Succeeded", 2, BatchAggregate{State: "succeeded", Total: 2, Succeeded: 2}},
		{"Succeeded Running", 2, BatchAggregate{State: "running", Total: 2, Running: 1, Succeeded: 1}},
		{"Pending", 1, BatchAggregate{State: "running", Total: 1, Running: 1}},
		// One failure does not end the batch.
		{"Failed Running", 2, BatchAggregate{State: "running", Total: 2, Running: 1, Failed: 1}},
		{"Failed Pending Succeeded", 3, BatchAggregate{State: "running", Total: 3, Running: 1, Succeeded: 1, Failed: 1}},
		{"Failed Succeeded", 2, BatchAggregate{State: "failed", Total: 2, Succeeded: 1, Failed: 1}},
		{"Error Refused NotRun", 3, BatchAggregate{State: "failed", Total: 3, Failed: 3}},
		// A mirror that has no part in it is a failure, never a success.
		{"Succeeded", 2, BatchAggregate{State: "failed", Total: 2, Succeeded: 1, Failed: 1, Missing: 1}},
		{"Running", 3, BatchAggregate{State: "running", Total: 3, Running: 1, Failed: 2, Missing: 2}},
	} {
		objs := []client.Object{readyMirror("outside")}
		for i, p := range strings.Fields(tc.phases) {
			objs = append(objs, inBatch(fmt.Sprint("m", i), p, tc.size))
		}
		code, v := getBatch(t, "b1", objs...)
		if code != http.StatusOK || v.Aggregate != tc.want || len(v.Mirrors) != len(objs)-1 {
			t.Errorf("%s of %d: %d %+v", tc.phases, tc.size, code, v)
		}
		for i, p := range strings.Fields(tc.phases) {
			want := map[string]string{"Pending": "", "Running": "", "Succeeded": "succeeded"}
			result, open := want[p]
			if !open {
				result = "failed"
			}
			if m := v.Mirrors[i]; m.Name != fmt.Sprint("m", i) || m.Phase != p || m.Result != result || m.RequestID != "r-"+m.Name {
				t.Errorf("%s: %+v", tc.phases, m)
			}
		}
	}
}

func TestBatchUnknownOrExpired(t *testing.T) {
	if code, _ := getBatch(t, "b2", inBatch("a", "Succeeded", 1)); code != http.StatusNotFound {
		t.Errorf("unknown: %d", code)
	}
	dropped := func(minute int) *smv1.StorageMirror {
		m := readyMirror("busy")
		at := metav1.NewTime(batchTime(minute))
		m.Status.BatchesDroppedUntil = &at
		return m
	}
	// The part of "busy" is gone; whether it failed is not known any more.
	if code, v := getBatch(t, "b1", inBatch("a", "Succeeded", 2), dropped(5)); code != http.StatusNotFound {
		t.Errorf("expired: %d %+v", code, v)
	}
	// It dropped older batches only.
	if code, v := getBatch(t, "b1", inBatch("a", "Succeeded", 2), dropped(4)); code != http.StatusOK || v.Aggregate.State != "failed" {
		t.Errorf("incomplete: %d %+v", code, v)
	}
	// Every part is there.
	if code, v := getBatch(t, "b1", inBatch("a", "Succeeded", 1), dropped(9)); code != http.StatusOK || v.Aggregate.State != "succeeded" {
		t.Errorf("complete: %d %+v", code, v)
	}
}

// TestBatchDoesNotWaitForEver: a mirror that gets no Workflow ends its part of the batch, and a run that starts after all
// decides again.
func TestBatchDoesNotWaitForEver(t *testing.T) {
	state := func(age time.Duration, change func(*smv1.BatchMember)) (string, BatchMirror) {
		t.Helper()
		m := inBatch("a", "Pending", 1)
		m.Status.Batches[0].RequestedAt = metav1.NewTime(batchTime(0).Add(-age))
		change(&m.Status.Batches[0])
		code, v := getBatch(t, "b1", m)
		if code != http.StatusOK {
			t.Fatalf("%d", code)
		}
		return v.Aggregate.State, v.Mirrors[0]
	}
	failing := func(b *smv1.BatchMember) { b.Message = "the events webhook is down" }
	if s, _ := state(2*time.Hour, failing); s != "running" {
		t.Errorf("ended too early: %s", s)
	}
	if s, m := state(2*time.Hour+time.Second, failing); s != "failed" || m.Phase != "NotRun" || m.Result != "failed" ||
		m.Message != "no run was started within 2h0m0s; the events webhook is down" {
		t.Errorf("still open: %s %+v", s, m)
	}
	// Queued behind other mirrors: Argo has the Workflow.
	if s, _ := state(200*time.Hour, func(b *smv1.BatchMember) { b.WorkflowName = "sync-1" }); s != "running" {
		t.Errorf("queued: %s", s)
	}
	if s, _ := state(200*time.Hour, func(b *smv1.BatchMember) { b.WorkflowName, b.Phase = "sync-1", "Running" }); s != "running" {
		t.Errorf("late run: %s", s)
	}
}

func TestBatchKinds(t *testing.T) {
	repo := readyMirror("aosp")
	repo.Spec = smv1.StorageMirrorSpec{Kind: smv1.KindRepo, Repo: &smv1.RepoSpec{}}
	asleep := readyMirror("asleep")
	asleep.Spec.Suspend = true
	for _, tc := range []struct{ body, names string }{
		{`{"all":true}`, "aosp tools"},
		{`{"all":true,"kinds":null}`, "aosp tools"},
		{`{"all":true,"kinds":["repo"]}`, "aosp"},
		{`{"all":true,"kinds":["GIT"]}`, "tools"},
		{`{"all":true,"kinds":["repo","git"],"gc":"None","syncTimeout":"6h"}`, "aosp tools"},
		{`{"mirrors":["tools","tools"]}`, "tools"},
		{`{"all":true,"kinds":[]}`, ""},
		{`{"all":true,"kinds":["svn"]}`, ""},
		{`{"mirrors":["aosp"],"kinds":["repo"]}`, ""},
		{`{}`, ""},
	} {
		s, _ := newServer(t, repo.DeepCopy(), readyMirror("tools"), asleep.DeepCopy())
		rec := do(t, s, "POST", "/api/v1/syncs", "hapi", tc.body)
		if tc.names == "" {
			if rec.Code != http.StatusUnprocessableEntity {
				t.Errorf("%s: %d %s", tc.body, rec.Code, rec.Body)
			}
			continue
		}
		var body struct{ Results []SyncResult }
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		var names []string
		for _, r := range body.Results {
			names = append(names, r.Mirror)
		}
		if rec.Code != http.StatusAccepted || strings.Join(names, " ") != tc.names {
			t.Errorf("%s: %d %s", tc.body, rec.Code, rec.Body)
		}
	}
	s, _ := newServer(t, readyMirror("tools"))
	if rec := do(t, s, "POST", "/api/v1/syncs", "hapi", `{"all":true,"kinds":["repo"]}`); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("no mirror of the kind: %d %s", rec.Code, rec.Body)
	}
}

// TestBatchRoundTrip: the batch of a POST can be read at once, with the mirrors that got no run of their own.
func TestBatchRoundTrip(t *testing.T) {
	busy := readyMirror("busy")
	busy.Status.CurrentRun = &smv1.RunStatus{WorkflowName: "sync-7", RequestID: "r7", Phase: "Running"}
	asleep := readyMirror("asleep")
	asleep.Spec.Suspend = true
	s, c := newServer(t, readyMirror("aosp"), busy, asleep)
	id := batchOf(t, do(t, s, "POST", "/api/v1/syncs", "hapi", `{"mirrors":["aosp","busy","asleep","nope"]}`))
	var m smv1.StorageMirror
	_ = c.Get(context.Background(), client.ObjectKey{Namespace: "horizon", Name: "aosp"}, &m)
	want := `{"batchId":"` + id + `","requestedAt":"2026-11-25T12:00:00Z",` +
		`"aggregate":{"state":"running","total":4,"running":2,"succeeded":0,"failed":2,"missing":1},"mirrors":[` +
		`{"name":"aosp","requestId":"` + m.Status.PendingRequestID + `","phase":"Pending"},` +
		`{"name":"asleep","phase":"Refused","result":"failed","message":"mirror is suspended (PATCH suspend=false to resume)"},` +
		`{"name":"busy","requestId":"r7","runId":"sync-7","phase":"Running"}]}`
	if rec := do(t, s, "GET", "/api/v1/syncs/"+id, "hapi", ""); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != want {
		t.Fatalf("%d\n%s\nwant\n%s", rec.Code, rec.Body, want)
	}
	if rec := do(t, s, "GET", "/api/v1/mirrors", "hapi", ""); strings.Contains(rec.Body.String(), id) {
		t.Fatalf("batches in the mirror list: %s", rec.Body)
	}

	// Nothing to follow: no batch id.
	rec := do(t, s, "POST", "/api/v1/syncs", "hapi", `{"mirrors":["nope"]}`)
	if rec.Code != http.StatusAccepted || strings.Contains(rec.Body.String(), "batchId") {
		t.Fatalf("unknown mirrors only: %d %s", rec.Code, rec.Body)
	}
}
