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

package controller

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/dispatch"
	"storage-mirror-module/internal/volume"
)

// batch asks the mirror to join a batch of one.
func (k *tracker) batch(id string) SyncAnswer {
	k.t.Helper()
	ans, err := k.tryBatch(id)
	if err != nil || !ans.InBatch {
		k.t.Fatalf("batch %s: %+v %v", id, ans, err)
	}
	return ans
}

func (k *tracker) tryBatch(id string) (SyncAnswer, error) {
	req := SyncRequest{Mirror: aospKey, By: "jane", From: "api", Options: k.opts, Batch: Batch{ID: id, Size: 1, At: k.now}}
	return RequestSync(context.Background(), k.c, k.c, req, k.now)
}

// wantMember checks the part of the mirror in a batch, as GET /syncs/{batchId} reads it.
func (k *tracker) wantMember(batch, phase, requestID string) smv1.BatchMember {
	k.t.Helper()
	m := k.mirror()
	b, ok := MemberOf(&m, batch)
	if !ok || b.Phase != phase || b.RequestID != requestID {
		k.t.Fatalf("batch %s: %+v (found %v), want %s %s; status %+v", batch, b, ok, phase, requestID, m.Status)
	}
	return b
}

func (k *tracker) endRun(name, phase string) {
	k.t.Helper()
	wf := workflow(name, "", "", "", "", k.now)
	if err := k.c.Get(context.Background(), client.ObjectKeyFromObject(wf), wf); err != nil {
		k.t.Fatal(err)
	}
	wf.Object["status"] = map[string]interface{}{"phase": phase, "startedAt": k.now.Format(time.RFC3339), "finishedAt": k.now.Format(time.RFC3339)}
	if err := k.c.Update(context.Background(), wf); err != nil {
		k.t.Fatal(err)
	}
}

func readyTracker(t *testing.T) *tracker {
	t.Helper()
	k := newTracker(t, interceptor.Funcs{}, config(), mirror(), created())
	k.step(0)
	return k
}

func TestBatchFollowsItsRun(t *testing.T) {
	for _, end := range []string{"Succeeded", "Failed", "Error"} {
		k := readyTracker(t)
		var sent []string
		k.d.hook = func(r dispatch.Request) error { sent = append(sent, r.BatchID); return nil }
		id := k.batch("b1").RequestID
		k.wantMember("b1", smv1.BatchPending, id)
		k.step(0)
		k.wantMember("b1", smv1.BatchPending, id)
		k.run("sync-1", dispatch.TemplateSync, id, "Running")
		k.step(time.Second)
		k.wantMember("b1", smv1.BatchRunning, id)
		k.endRun("sync-1", end)
		k.step(time.Second)
		if b := k.wantMember("b1", end, id); b.WorkflowName != "sync-1" {
			t.Fatalf("run: %+v", b)
		}
		if _, ok := k.mirror().Annotations[AnnotationSyncBatch]; ok {
			t.Fatal("the batch annotation outlived its request")
		}

		// A later request is not part of the batch, and does not change its result.
		later := k.request().RequestID
		k.step(time.Second)
		if fmt.Sprint(sent) != "[b1 ]" {
			t.Fatalf("batch ids on the events: %q", sent)
		}
		k.run("sync-2", dispatch.TemplateSync, later, "Running")
		k.step(time.Second)
		k.endRun("sync-2", "Failed")
		k.step(time.Second)
		k.wantMember("b1", end, id)
	}
}

// TestBatchNoteOfAnEarlierRequest: the note stays behind when its request is replaced by hand; the new request must not use it.
func TestBatchNoteOfAnEarlierRequest(t *testing.T) {
	k := readyTracker(t)
	var sent []string
	k.d.hook = func(r dispatch.Request) error { sent = append(sent, r.BatchID); return nil }
	k.edit(func(m *smv1.StorageMirror) {
		m.Annotations[AnnotationSyncBatch] = batchAnnotation("old", Batch{ID: "b-old", Size: 1, At: k.now})
		m.Annotations[AnnotationSyncRequestID] = "new"
		m.Annotations[smv1.AnnotationSyncRequestedAt] = "by-hand"
	})
	k.step(0)
	m := k.mirror()
	if _, ok := MemberOf(&m, "b-old"); ok || fmt.Sprint(sent) != "[]" || len(sent) != 1 {
		t.Fatalf("leaked: %q %+v", sent, m.Status.Batches)
	}

	// The same for a request through the API: its patch removes the note.
	k = readyTracker(t)
	k.edit(func(m *smv1.StorageMirror) {
		m.Annotations[AnnotationSyncBatch] = batchAnnotation("old", Batch{ID: "b-old", Size: 1, At: k.now})
	})
	k.request()
	if v, ok := k.mirror().Annotations[AnnotationSyncBatch]; ok {
		t.Fatalf("left over: %s", v)
	}
}

func TestBatchJoinsPendingAndActiveRuns(t *testing.T) {
	k := readyTracker(t)
	id := k.request().RequestID
	if ans := k.batch("b1"); !ans.Joined || ans.RequestID != id {
		t.Fatalf("join pending: %+v", ans)
	}
	k.wantMember("b1", smv1.BatchPending, id)
	k.step(0)
	k.run("sync-1", dispatch.TemplateSync, id, "Running")
	k.step(time.Second)
	if ans := k.batch("b2"); !ans.Joined || ans.RunID != "sync-1" {
		t.Fatalf("join active: %+v", ans)
	}
	// Asking again changes nothing.
	if ans := k.batch("b2"); ans.RunID != "sync-1" || len(k.mirror().Status.Batches) != 2 {
		t.Fatalf("asked twice: %+v", ans)
	}
	k.endRun("sync-1", "Succeeded")
	k.step(time.Second)
	k.wantMember("b1", smv1.BatchSucceeded, id)
	k.wantMember("b2", smv1.BatchSucceeded, id)
	k.wantIDs(id)
}

func TestFoldedBatchFollowsTheOtherRun(t *testing.T) {
	k := readyTracker(t)
	k.batch("b1")
	k.run("sync-1", dispatch.TemplateSync, "other", "Running")
	k.step(0)
	k.wantMember("b1", smv1.BatchRunning, "other")
	k.endRun("sync-1", "Failed")
	k.step(time.Second)
	k.wantMember("b1", smv1.BatchFailed, "other")
	k.wantIDs()
}

func TestBatchWithoutARunEnds(t *testing.T) {
	// Refused at once.
	k := readyTracker(t)
	k.edit(func(m *smv1.StorageMirror) { m.Spec.Suspend = true })
	if ans, err := k.tryBatch("b1"); !errors.Is(err, ErrMirrorSuspended) || !ans.InBatch {
		t.Fatalf("suspended: %+v %v", ans, err)
	}
	k.wantMember("b1", smv1.BatchRefused, "")
	k.step(time.Second)
	k.wantMember("b1", smv1.BatchRefused, "")

	// Suspended while the event could not be sent.
	k = readyTracker(t)
	id := k.batch("b1").RequestID
	k.d.hook = func(dispatch.Request) error { return errors.New("down") }
	k.step(0)
	k.step(time.Second)
	if b := k.wantMember("b1", smv1.BatchPending, id); b.Message == "" {
		t.Fatal("the reason of the wait is missing")
	}
	k.edit(func(m *smv1.StorageMirror) { m.Spec.Suspend = true })
	k.step(time.Second)
	k.wantMember("b1", smv1.BatchNotRun, id)

	// Sent, but no Workflow appears. If it does later, its result counts.
	k = readyTracker(t)
	id = k.batch("b1").RequestID
	k.step(0)
	k.step(pendingRequestTTL + time.Minute)
	k.wantMember("b1", smv1.BatchNotRun, id)
	k.run("sync-1", dispatch.TemplateSync, id, "Succeeded")
	k.step(time.Second)
	k.wantMember("b1", smv1.BatchSucceeded, id)

	// The Workflow is deleted while it runs.
	k = readyTracker(t)
	id = k.batch("b1").RequestID
	k.step(0)
	k.run("sync-1", dispatch.TemplateSync, id, "Running")
	k.step(time.Second)
	if err := k.c.Delete(context.Background(), workflow("sync-1", "", "", "", "", k.now)); err != nil {
		t.Fatal(err)
	}
	k.step(time.Second)
	k.wantMember("b1", smv1.BatchNotRun, id)

	// Invalid spec.
	cfg := config()
	cfg.Spec.Defaults.Repo = smv1.RepoDefaults{}
	k = newTracker(t, interceptor.Funcs{}, cfg, mirror())
	k.step(0)
	id = k.batch("b1").RequestID
	k.step(0)
	k.wantMember("b1", smv1.BatchNotRun, id)

	// Deleted.
	k = readyTracker(t)
	k.edit(func(m *smv1.StorageMirror) { m.Spec.DeletionPolicy = smv1.DeletionPolicyDelete })
	id = k.batch("b1").RequestID
	if err := k.c.Delete(context.Background(), &smv1.StorageMirror{ObjectMeta: metav1.ObjectMeta{Name: aospKey.Name, Namespace: aospKey.Namespace}}); err != nil {
		t.Fatal(err)
	}
	k.step(0)
	k.wantMember("b1", smv1.BatchNotRun, id)
	if ans, err := k.tryBatch("b2"); !errors.Is(err, ErrMirrorDeleting) || !ans.InBatch {
		t.Fatalf("deleting: %+v %v", ans, err)
	}
	k.wantMember("b2", smv1.BatchRefused, "")
}

func TestBatchSurvivesRetryAndRestart(t *testing.T) {
	k := readyTracker(t)
	var sent []string
	fail := true
	k.d.hook = func(r dispatch.Request) error {
		sent = append(sent, r.BatchID)
		if fail {
			return errors.New("down")
		}
		return nil
	}
	id := k.batch("b1").RequestID
	k.step(0)
	k.restart()
	fail = false
	k.step(time.Minute)
	if fmt.Sprint(sent) != "[b1 b1]" {
		t.Fatalf("batch ids on the events: %q", sent)
	}
	k.wantIDs(id, id)
	k.wantMember("b1", smv1.BatchPending, id)
}

// TestBatchJoinRepeatsOnConflict: the run ends between the read and the write of the join; the batch gets its own run.
func TestBatchJoinRepeatsOnConflict(t *testing.T) {
	k := readyTracker(t)
	id := k.request().RequestID
	k.step(0)
	k.run("sync-1", dispatch.TemplateSync, id, "Running")
	k.step(time.Second)
	stale := k.mirror()
	k.endRun("sync-1", "Succeeded")
	k.step(time.Second)
	live := &staleOnce{Reader: k.c, stale: &stale}
	ans, err := RequestSync(context.Background(), k.c, live, SyncRequest{Mirror: aospKey, Batch: Batch{ID: "b1", Size: 1, At: k.now}}, k.now)
	if err != nil || ans.Joined || ans.RequestID == id {
		t.Fatalf("joined a finished run: %+v %v", ans, err)
	}
	k.wantMember("b1", smv1.BatchPending, ans.RequestID)
}

type staleOnce struct {
	client.Reader
	stale *smv1.StorageMirror
}

func (r *staleOnce) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if r.stale != nil {
		r.stale.DeepCopyInto(obj.(*smv1.StorageMirror))
		r.stale = nil
		return nil
	}
	return r.Reader.Get(ctx, key, obj, opts...)
}

func TestBatchesAreBounded(t *testing.T) {
	var st smv1.StorageMirrorStatus
	at := func(i int) time.Time { return now.Add(time.Duration(i) * time.Minute) }
	addMember(&st, newMember(Batch{ID: "open", Size: 1, At: at(0)}, smv1.BatchRunning, ""))
	for i := 1; i <= maxBatches+1; i++ {
		addMember(&st, newMember(Batch{ID: fmt.Sprint("b", i), Size: 1, At: at(i)}, smv1.BatchSucceeded, ""))
	}
	if len(st.Batches) != maxBatches || findMember(&st, "open") == nil || findMember(&st, "b2") != nil || findMember(&st, "b3") == nil {
		t.Fatalf("%d batches", len(st.Batches))
	}
	if d := st.BatchesDroppedUntil; d == nil || !d.Time.Equal(at(2)) {
		t.Fatalf("dropped until %v", d)
	}
	// A dropped batch does not come back from an annotation.
	m := mirror()
	m.Annotations[AnnotationSyncRequestID] = "r"
	m.Annotations[AnnotationSyncBatch] = batchAnnotation("r", Batch{ID: "b2", Size: 1, At: at(2)})
	m.Status = st
	if _, ok := MemberOf(m, "b2"); ok {
		t.Fatal("dropped batch is back")
	}
}

func scheduleAll(cron string) *smv1.ScheduleAllSpec {
	return &smv1.ScheduleAllSpec{Enabled: true, Cron: cron}
}

// allTracker has two repo mirrors, a git mirror, a suspended one and one with its own schedule switched off.
func allTracker(t *testing.T, all *smv1.ScheduleAllSpec, change func(*smv1.StorageMirrorConfig), funcs interceptor.Funcs) (*tracker, *Scheduler) {
	t.Helper()
	cfg := config()
	cfg.Spec.ScheduleAll = all
	if change != nil {
		change(cfg)
	}
	objs := []client.Object{cfg, created(), mirror()}
	for _, name := range []string{"second", "git", "asleep"} {
		m := mirror()
		m.Name = name
		m.Spec.Schedule = smv1.ScheduleNone
		m.Spec.Suspend = name == "asleep"
		if name == "git" {
			m.Spec.Kind, m.Spec.Repo, m.Spec.Git = smv1.KindGit, nil, &smv1.GitSpec{URL: "https://example.com/a.git"}
		}
		m.Status = smv1.StorageMirrorStatus{Phase: smv1.PhaseReady}
		objs = append(objs, m)
	}
	k := newTracker(t, funcs, objs...)
	k.step(0)
	return k, &Scheduler{Client: k.c, Namespace: "horizon", Now: func() time.Time { return k.now }}
}

func (k *tracker) tick(s *Scheduler, after time.Duration) {
	k.t.Helper()
	k.now = k.now.Add(after)
	if err := s.Tick(context.Background()); err != nil {
		k.t.Fatal(err)
	}
}

// batches returns "mirror:batches" for every mirror that is in a batch or has a request.
func (k *tracker) batches() map[string][]string {
	k.t.Helper()
	var list smv1.StorageMirrorList
	if err := k.c.List(context.Background(), &list); err != nil {
		k.t.Fatal(err)
	}
	out := map[string][]string{}
	for _, m := range list.Items {
		for _, b := range m.Status.Batches {
			out[m.Name] = append(out[m.Name], b.BatchID)
		}
	}
	return out
}

func TestScheduleAll(t *testing.T) {
	tick := now.Truncate(24 * time.Hour).Add(now.Sub(now.Truncate(24*time.Hour)).Truncate(time.Minute) + time.Minute)
	cron := fmt.Sprintf("%d %d * * *", tick.Minute(), tick.Hour())
	id := scheduledBatchID(tick)

	all := scheduleAll(cron)
	all.GC, all.SyncTimeout = "aggressive", "90m"
	k, s := allTracker(t, all, nil, interceptor.Funcs{})
	k.tick(s, 0)
	if got := k.batches(); len(got) != 0 {
		t.Fatalf("fired early: %v", got)
	}
	k.tick(s, time.Minute)
	if got := fmt.Sprint(k.batches()); got != fmt.Sprintf("map[aosp:[%s] second:[%s]]", id, id) {
		t.Fatalf("default kinds: %v", got)
	}
	m := k.mirror()
	if b := m.Status.Batches[0]; b.Size != 2 || !b.RequestedAt.Time.Equal(tick) || m.Annotations[AnnotationSyncRequestedBy] != dispatch.SchedulerUser {
		t.Fatalf("batch %+v, annotations %v", b, m.Annotations)
	}
	if o := runOptions(&m, m.Status.PendingRequestID); o != (dispatch.RunOptions{GC: "Aggressive", SyncTimeout: "1h30m0s"}) {
		t.Fatalf("options %+v", o)
	}
	// The run ends, and the controller restarts within the look-back window: the tick is not served twice.
	k.step(0)
	k.run("sync-1", dispatch.TemplateSync, m.Status.PendingRequestID, "Succeeded")
	k.step(time.Second)
	s = &Scheduler{Client: k.c, Namespace: "horizon", Now: s.Now, last: k.now.Add(-time.Hour)}
	k.tick(s, time.Second)
	k.step(0)
	if len(k.d.ids) != 1 || len(k.mirror().Status.Batches) != 1 {
		t.Fatalf("served twice: %v %+v", k.d.ids, k.mirror().Status.Batches)
	}
	// The next day is another batch.
	k.tick(s, 24*time.Hour)
	if got := k.batches()["aosp"]; len(got) != 2 || got[0] == id {
		t.Fatalf("next day: %v", got)
	}

	all = scheduleAll(cron)
	all.Kinds = []string{"git"}
	k, s = allTracker(t, all, nil, interceptor.Funcs{})
	k.tick(s, time.Minute)
	if got := fmt.Sprint(k.batches()); got != fmt.Sprintf("map[git:[%s]]", id) {
		t.Fatalf("git only: %v", got)
	}

	all = scheduleAll(cron)
	all.Enabled = false
	invalid := scheduleAll("H 2 * * *")
	for _, off := range []*smv1.ScheduleAllSpec{nil, all, invalid} {
		k, s = allTracker(t, off, nil, interceptor.Funcs{})
		k.tick(s, time.Minute)
		if got := k.batches(); len(got) != 0 || k.mirror().Status.PendingRequestID != "" {
			t.Fatalf("%+v started %v", off, got)
		}
	}
}

// TestScheduleAllWithOwnSchedule: both fire at the same minute and start one run.
func TestScheduleAllWithOwnSchedule(t *testing.T) {
	own := func(cfg *smv1.StorageMirrorConfig) {
		cfg.Spec.Schedules = []smv1.ScheduleSpec{{Name: "often", Cron: "* * * * *"}}
	}
	k, s := allTracker(t, scheduleAll("* * * * *"), own, interceptor.Funcs{})
	k.tick(s, time.Minute)
	id := k.mirror().Status.PendingRequestID
	k.wantMember(k.batches()["aosp"][0], smv1.BatchPending, id)
	k.step(0)
	k.wantIDs(id)

	// Its own run started and ended already when the batch comes late (restart).
	k, s = allTracker(t, scheduleAll("* * * * *"), nil, interceptor.Funcs{})
	k.now = k.now.Truncate(time.Minute).Add(time.Minute)
	k.run("sync-1", dispatch.TemplateSync, "own", "Running")
	k.endRun("sync-1", "Succeeded")
	k.step(time.Second)
	k.tick(s, time.Second)
	k.wantMember(k.batches()["aosp"][0], smv1.BatchSucceeded, "own")
	k.step(0)
	k.wantIDs()
}

// TestScheduleAllRepeatsFailedMirrors: a mirror that could not be asked is asked at the next tick, in the same batch.
func TestScheduleAllRepeatsFailedMirrors(t *testing.T) {
	tick := now.Truncate(time.Minute).Add(time.Minute)
	broken := true
	k, s := allTracker(t, scheduleAll(fmt.Sprintf("%d %d * * *", tick.UTC().Minute(), tick.UTC().Hour())), nil, interceptor.Funcs{
		Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, p client.Patch, opts ...client.PatchOption) error {
			if broken && obj.GetName() == "second" {
				return errors.New("API server gone")
			}
			return c.Patch(ctx, obj, p, opts...)
		}})
	k.tick(s, time.Minute)
	if got := k.batches(); len(got["aosp"]) != 1 || len(got["second"]) != 0 {
		t.Fatalf("one failure stopped the others: %v", got)
	}
	broken = false
	for range 3 {
		k.tick(s, time.Minute)
	}
	if got := k.batches(); fmt.Sprint(got["second"]) != fmt.Sprint(got["aosp"]) || len(got["aosp"]) != 1 {
		t.Fatalf("not repeated in the same batch: %v", got)
	}
}

func TestValidateScheduleAll(t *testing.T) {
	const hashed = "Jenkins hashed cron (H) is not supported; use explicit minutes and hours (UTC)"
	for cron, want := range map[string]string{
		"0 2 * * *": "", "*/5 1-3 * * THU": "", "0 0 1 MAR *": "",
		"H 2 * * *": hashed, "H(0-29) 2 * * *": hashed, "H/15 * * * *": hashed, "0 H * * *": hashed,
		"": "five fields", "@daily": "five fields", "0 0 2 * * *": "five fields", "CRON_TZ=Europe/Rome 0 2 * * *": "five fields",
		"61 2 * * *": "cron", "0 0 30 2 *": "never fires",
	} {
		_, err := ValidateScheduleAll(scheduleAll(cron))
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%q: %v, want %q", cron, err, want)
		}
	}
	for _, change := range []func(*smv1.ScheduleAllSpec){
		func(a *smv1.ScheduleAllSpec) { a.Kinds = []string{"svn"} },
		func(a *smv1.ScheduleAllSpec) { a.GC = "maybe" },
		func(a *smv1.ScheduleAllSpec) { a.SyncTimeout = "0" },
	} {
		all := scheduleAll("0 2 * * *")
		change(all)
		if _, err := ValidateScheduleAll(all); err == nil {
			t.Errorf("accepted %+v", all)
		}
	}
}

func TestScheduleAllCondition(t *testing.T) {
	cfg := config()
	cfg.Spec.ScheduleAll = scheduleAll("H 2 * * *")
	k := newTracker(t, interceptor.Funcs{}, cfg)
	recorder := events.NewFakeRecorder(5)
	r := &ConfigReconciler{Client: k.c, Namespace: "horizon", WorkflowNamespace: "workflows", Dispatcher: &fakeDispatcher{},
		TestNFS: &volume.TestNFS{Server: "nfs"}, Recorder: recorder, Now: func() time.Time { return now }}
	check := func(want string, change func(*smv1.StorageMirrorConfig)) {
		t.Helper()
		var got smv1.StorageMirrorConfig
		if err := k.c.Get(context.Background(), client.ObjectKeyFromObject(cfg), &got); err != nil {
			t.Fatal(err)
		}
		change(&got)
		if err := k.c.Update(context.Background(), &got); err != nil {
			t.Fatal(err)
		}
		// Only the condition matters here; the volume part has its own tests.
		_, _ = r.Reconcile(context.Background(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(cfg)})
		_ = k.c.Get(context.Background(), client.ObjectKeyFromObject(cfg), &got)
		state := ""
		if c := meta.FindStatusCondition(got.Status.Conditions, conditionScheduleAll); c != nil {
			state = string(c.Status) + "/" + c.Reason
		}
		if state != want {
			t.Fatalf("condition %q, want %q", state, want)
		}
	}
	check("False/InvalidSchedule", func(*smv1.StorageMirrorConfig) {})
	if len(recorder.Events) != 1 || !strings.Contains(<-recorder.Events, "Jenkins hashed cron (H) is not supported; use explicit minutes and hours (UTC)") {
		t.Fatal("no event tells why the schedule is refused")
	}
	check("True/Valid", func(c *smv1.StorageMirrorConfig) { c.Spec.ScheduleAll.Cron = "0 2 * * *" })
	check("True/Disabled", func(c *smv1.StorageMirrorConfig) { c.Spec.ScheduleAll.Enabled = false })
	check("", func(c *smv1.StorageMirrorConfig) { c.Spec.ScheduleAll = nil })
}

// TestBatchExpiredWaitIsNotStored: the end of the wait is only read; the controller keeps trying and the run still counts.
func TestBatchExpiredWaitIsNotStored(t *testing.T) {
	k := readyTracker(t)
	id := k.batch("b1").RequestID
	k.d.hook = func(dispatch.Request) error { return errors.New("down") }
	k.step(0)
	k.step(3 * time.Hour)
	b := k.wantMember("b1", smv1.BatchPending, id)
	if ExpireWait(&b, k.now); b.Phase != smv1.BatchNotRun {
		t.Fatalf("%+v", b)
	}
	k.d.hook = nil
	k.step(time.Hour)
	k.run("sync-1", dispatch.TemplateSync, id, "Succeeded")
	k.step(time.Second)
	b = k.wantMember("b1", smv1.BatchSucceeded, id)
	if ExpireWait(&b, k.now); b.Phase != smv1.BatchSucceeded {
		t.Fatalf("%+v", b)
	}
}

func TestSelectMirrorsIsSorted(t *testing.T) {
	list := make([]smv1.StorageMirror, 3)
	for i, n := range []string{"c", "a", "b"} {
		list[i].Name = n
	}
	if got := strings.Join(SelectMirrors(list, nil), " "); got != "a b c" {
		t.Errorf("order: %s", got)
	}
}
