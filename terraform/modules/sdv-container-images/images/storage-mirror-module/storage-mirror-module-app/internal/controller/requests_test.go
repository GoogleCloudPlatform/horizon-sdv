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
	"sync"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/dispatch"
	"storage-mirror-module/internal/state"
)

var aospKey = client.ObjectKey{Namespace: "horizon", Name: "aosp"}

// hookDispatcher records requests and runs a hook for each; the hook's error is the dispatch result.
type hookDispatcher struct {
	mu   sync.Mutex
	ids  []string
	reqs []dispatch.Request
	hook func(dispatch.Request) error
}

func (d *hookDispatcher) Dispatch(_ context.Context, r dispatch.Request) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.ids = append(d.ids, r.Params["requestId"])
	d.reqs = append(d.reqs, r)
	if d.hook != nil {
		if err := d.hook(r); err != nil {
			return "", err
		}
	}
	return r.Params["requestId"], nil
}

// tracker is a reconciler with a movable clock; restart drops everything the process remembers.
type tracker struct {
	t   *testing.T
	c   client.Client
	d   *hookDispatcher
	r   *MirrorReconciler
	now time.Time
	// opts go into the next requests.
	opts dispatch.RunOptions
}

func newTracker(t *testing.T, funcs interceptor.Funcs, objs ...client.Object) *tracker {
	t.Helper()
	c := fake.NewClientBuilder().WithScheme(testScheme()).WithObjects(objs...).WithInterceptorFuncs(funcs).
		WithStatusSubresource(&smv1.StorageMirror{}, &smv1.StorageMirrorConfig{}).Build()
	k := &tracker{t: t, c: c, d: &hookDispatcher{}, now: now}
	k.restart()
	return k
}

func (k *tracker) restart() {
	k.r = &MirrorReconciler{Client: k.c, Namespace: "horizon", WorkflowNamespace: "workflows", Dispatcher: k.d,
		Progress: state.NewStore(), Now: func() time.Time { return k.now }}
}

func (k *tracker) reconcile() (ctrl.Result, error) {
	return k.r.Reconcile(context.Background(), ctrl.Request{NamespacedName: aospKey})
}

// step moves the clock, reconciles and returns the mirror.
func (k *tracker) step(after time.Duration) (smv1.StorageMirror, ctrl.Result) {
	k.t.Helper()
	k.now = k.now.Add(after)
	res, err := k.reconcile()
	if err != nil {
		k.t.Fatalf("reconcile: %v", err)
	}
	return k.mirror(), res
}

func (k *tracker) mirror() smv1.StorageMirror {
	k.t.Helper()
	var m smv1.StorageMirror
	if err := k.c.Get(context.Background(), aospKey, &m); err != nil {
		k.t.Fatal(err)
	}
	return m
}

func (k *tracker) request() SyncAnswer {
	k.t.Helper()
	ans, err := RequestSync(context.Background(), k.c, k.c, SyncRequest{Mirror: aospKey, By: "jane", From: "api", Options: k.opts}, k.now)
	if err != nil {
		k.t.Fatalf("RequestSync: %v", err)
	}
	return ans
}

func (k *tracker) run(name, template, id, phase string) {
	k.t.Helper()
	if err := k.c.Create(context.Background(), workflow(name, template, "aosp", id, phase, k.now)); err != nil {
		k.t.Fatal(err)
	}
}

func (k *tracker) wantIDs(ids ...string) {
	k.t.Helper()
	if fmt.Sprint(k.d.ids) != fmt.Sprint(ids) {
		k.t.Fatalf("dispatched %v, want %v", k.d.ids, ids)
	}
}

func reason(m smv1.StorageMirror) string {
	if c := meta.FindStatusCondition(m.Status.Conditions, "Dispatched"); c != nil {
		return c.Reason
	}
	return ""
}

func created() client.Object {
	return workflow("create-1", dispatch.TemplateCreate, "aosp", "a", "Succeeded", now.Add(-3*time.Hour))
}

func TestDispatchFailureIsRetriedWithBackoff(t *testing.T) {
	k := newTracker(t, interceptor.Funcs{}, config(), mirror(), created())
	k.step(0)
	id := k.request().RequestID
	down := errors.New("events webhook: HTTP 503")
	k.d.hook = func(dispatch.Request) error { return down }

	var want []string
	wait := time.Duration(0)
	for i, next := range []time.Duration{15 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 5 * time.Minute, 5 * time.Minute} {
		m, res := k.step(wait)
		want = append(want, id)
		k.wantIDs(want...)
		if res.RequeueAfter != next {
			t.Fatalf("failure %d: requeue %s, want %s", i+1, res.RequeueAfter, next)
		}
		if m.Status.LastHandledSyncRequest != "" || m.Status.PendingRequestID != id || reason(m) != "DispatchFailed" {
			t.Fatalf("failure %d: status %+v", i+1, m.Status)
		}
		// A wake-up in between (a watch event, a restart) does not shorten the pause, and a new request joins.
		k.restart()
		if _, res := k.step(next / 3); res.RequeueAfter != next-next/3 {
			t.Fatalf("failure %d: early wake-up requeues after %s", i+1, res.RequeueAfter)
		}
		k.wantIDs(want...)
		if ans := k.request(); ans.RequestID != id || !ans.Joined {
			t.Fatalf("request during the retries: %+v", ans)
		}
		wait = next - next/3
	}

	k.d.hook = nil
	m, _ := k.step(wait)
	k.wantIDs(append(want, id)...)
	at := m.Annotations[smv1.AnnotationSyncRequestedAt]
	if m.Status.LastHandledSyncRequest != at || m.Status.Dispatch.Failures != 0 || m.Status.Dispatch.State != smv1.DispatchSent || reason(m) != "Dispatched" {
		t.Fatalf("after the success: %+v", m.Status)
	}
	k.run("sync-1", dispatch.TemplateSync, id, "Succeeded")
	if m, _ := k.step(time.Second); m.Status.PendingRequestID != "" || m.Status.LastRun.RequestID != id {
		t.Fatalf("after the run: %+v", m.Status)
	}
	k.d.hook = func(dispatch.Request) error { return down }
	k.request()
	if _, res := k.step(time.Second); res.RequeueAfter != dispatchBackoffMin {
		t.Fatalf("back-off not reset after a success: %s", res.RequeueAfter)
	}
}

func TestCreateFailureIsRetriedWithTheSameID(t *testing.T) {
	m := mirror()
	m.Annotations[AnnotationSyncRequestID] = "req-create"
	k := newTracker(t, interceptor.Funcs{}, config(), m)
	k.d.hook = func(dispatch.Request) error { return errors.New("down") }
	if got, res := k.step(0); res.RequeueAfter != dispatchBackoffMin || got.Status.PendingRequestID != "req-create" {
		t.Fatalf("%s %+v", res.RequeueAfter, got.Status)
	}
	k.d.hook = nil
	k.step(dispatchBackoffMin)
	k.wantIDs("req-create", "req-create")
	// Sent, but the event was lost: the mirror cannot exist without this run, so it is sent again.
	k.step(pendingRequestTTL)
	k.wantIDs("req-create", "req-create")
	if got, _ := k.step(time.Second); got.Status.PendingRequestID != "req-create" {
		t.Fatalf("status %+v", got.Status)
	}
	k.wantIDs("req-create", "req-create", "req-create")
}

// crashed returns a tracker whose process died after the event was posted and before the outcome was saved.
func crashed(t *testing.T) (*tracker, string) {
	t.Helper()
	dead := false
	k := newTracker(t, interceptor.Funcs{SubResourceUpdate: func(ctx context.Context, c client.Client, sub string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
		if dead {
			return errors.New("process died")
		}
		return c.SubResource(sub).Update(ctx, obj, opts...)
	}}, config(), mirror(), created())
	k.step(0)
	id := k.request().RequestID
	k.d.hook = func(dispatch.Request) error { dead = true; return nil }
	if _, err := k.reconcile(); err == nil {
		t.Fatal("the outcome was saved")
	}
	dead, k.d.hook = false, nil
	k.wantIDs(id)
	if m := k.mirror(); m.Status.LastHandledSyncRequest != "" || m.Status.PendingRequestID != id || m.Status.Dispatch.State != smv1.DispatchSending {
		t.Fatalf("state after the crash: %+v", m.Status)
	}
	k.restart()
	return k, id
}

func TestRestartAfterDispatchFindsTheRun(t *testing.T) {
	for _, phase := range []string{"Running", "Succeeded"} {
		k, id := crashed(t)
		// The Workflow is not visible yet: wait, do not send again.
		if m, _ := k.step(30 * time.Second); m.Status.PendingRequestID != id {
			t.Fatalf("%s: %+v", phase, m.Status)
		}
		k.run("sync-1", dispatch.TemplateSync, id, phase)
		m, _ := k.step(time.Second)
		if m.Status.LastHandledSyncRequest != m.Annotations[smv1.AnnotationSyncRequestedAt] || m.Status.PendingRequestID != "" || m.Status.Dispatch.State != smv1.DispatchSent {
			t.Fatalf("%s: %+v", phase, m.Status)
		}
		k.step(time.Hour)
		k.wantIDs(id)
	}
}

func TestRestartAfterDispatchReadsRunsLive(t *testing.T) {
	k, id := crashed(t)
	k.run("sync-1", dispatch.TemplateSync, id, "Running")
	// The cache has no Workflows at all; only the API server knows the run.
	cache := fake.NewClientBuilder().WithScheme(testScheme()).Build()
	k.r.APIReader = k.c
	k.r.Client = interceptor.NewClient(k.c.(client.WithWatch), interceptor.Funcs{
		List: func(ctx context.Context, _ client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			return cache.List(ctx, list, opts...)
		},
	})
	k.step(pendingRequestTTL + time.Second)
	k.wantIDs(id)
}

func TestRestartAfterLostDispatchSendsTheSameID(t *testing.T) {
	k, id := crashed(t)
	k.step(pendingRequestTTL)
	k.wantIDs(id)
	m, _ := k.step(time.Second)
	k.wantIDs(id, id)
	if m.Status.LastHandledSyncRequest == "" || m.Status.Dispatch.State != smv1.DispatchSent {
		t.Fatalf("status %+v", m.Status)
	}
}

func TestSentSyncWithoutWorkflowIsReported(t *testing.T) {
	k := newTracker(t, interceptor.Funcs{}, config(), mirror(), created())
	k.step(0)
	id := k.request().RequestID
	k.step(0)
	m, _ := k.step(pendingRequestTTL + time.Second)
	if m.Status.PendingRequestID != "" || PendingRequest(&m) != "" || reason(m) != reasonNotStarted {
		t.Fatalf("status %+v", m.Status)
	}
	k.wantIDs(id)
	k.run("sync-late", dispatch.TemplateSync, id, "Running")
	if m, _ := k.step(time.Second); m.Status.CurrentRun == nil || reason(m) != "Dispatched" {
		t.Fatalf("late run: %+v", m.Status)
	}
}

func TestStaleReadDoesNotDispatch(t *testing.T) {
	k := newTracker(t, interceptor.Funcs{}, config(), mirror(), created())
	k.step(0)
	id := k.request().RequestID
	old := k.mirror()
	k.step(0)
	k.wantIDs(id)
	// Another process (nothing remembered) with a cache from before the dispatch.
	k.restart()
	k.r.Client = interceptor.NewClient(k.c.(client.WithWatch), interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if m, ok := obj.(*smv1.StorageMirror); ok {
				old.DeepCopyInto(m)
				return nil
			}
			return c.Get(ctx, key, obj, opts...)
		},
	})
	before := k.mirror()
	if _, res := k.step(time.Second); res.RequeueAfter != conflictRetry {
		t.Fatalf("requeue %s", res.RequeueAfter)
	}
	k.wantIDs(id)
	if after := k.mirror(); after.ResourceVersion != before.ResourceVersion {
		t.Fatal("a stale status was written")
	}
}

func TestStatusWriteKeepsANewerRequest(t *testing.T) {
	var during func()
	k := newTracker(t, interceptor.Funcs{List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
		if f := during; f != nil {
			during = nil
			f()
		}
		return c.List(ctx, list, opts...)
	}}, config(), mirror(), created())
	// The request arrives after the reconciler has read the mirror and before it writes the first status.
	var id string
	k.step(0)
	k.run("sync-1", dispatch.TemplateSync, "x", "Succeeded")
	during = func() { id = k.request().RequestID }
	m, res := k.step(0)
	if id == "" || res.RequeueAfter != conflictRetry || m.Status.PendingRequestID != id {
		t.Fatalf("id %q requeue %s status %+v", id, res.RequeueAfter, m.Status)
	}
	k.step(conflictRetry)
	k.wantIDs(id)
}

func TestLostStatusWriteKeepsTheRequest(t *testing.T) {
	k := newTracker(t, interceptor.Funcs{SubResourcePatch: func(context.Context, client.Client, string, client.Object, client.Patch, ...client.SubResourcePatchOption) error {
		return errors.New("API server gone")
	}}, config(), mirror(), created())
	k.step(0)
	ans := k.request()
	m := k.mirror()
	if m.Status.PendingRequestID != "" || PendingRequest(&m) != ans.RequestID {
		t.Fatalf("answer %+v status %+v", ans, m.Status)
	}
	if again := k.request(); again.RequestID != ans.RequestID || !again.Joined {
		t.Fatalf("second request %+v", again)
	}
	k.restart()
	if m, _ := k.step(0); m.Status.PendingRequestID != ans.RequestID {
		t.Fatalf("status %+v", m.Status)
	}
	k.wantIDs(ans.RequestID)
}

func TestRequestSyncConflict(t *testing.T) {
	var before func(c client.Client)
	k := newTracker(t, interceptor.Funcs{Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, p client.Patch, opts ...client.PatchOption) error {
		if f := before; f != nil {
			f(c)
		}
		return c.Patch(ctx, obj, p, opts...)
	}}, config(), mirror(), created())
	k.step(0)

	touch := func(c client.Client) {
		m := k.mirror()
		m.Labels = map[string]string{"touched": m.ResourceVersion}
		if err := c.Update(context.Background(), &m); err != nil {
			t.Error(err)
		}
	}
	before = touch
	_, err := RequestSync(context.Background(), k.c, k.c, SyncRequest{Mirror: aospKey}, k.now)
	if !apierrors.IsConflict(err) {
		t.Fatalf("two conflicts in a row: %v", err)
	}
	before = func(c client.Client) { before = nil; touch(c) }
	if ans := k.request(); ans.Joined || ans.RequestID == "" {
		t.Fatalf("one unrelated change: %+v", ans)
	}
	first := k.mirror().Status.PendingRequestID
	k.step(0)
	k.run("sync-1", dispatch.TemplateSync, first, "Succeeded")
	k.step(0)

	var other SyncAnswer
	before = func(client.Client) { before = nil; other = k.request() }
	if ans := k.request(); !ans.Joined || ans.RequestID != other.RequestID || other.Joined {
		t.Fatalf("lost race: %+v, winner %+v", ans, other)
	}
	k.step(0)
	k.wantIDs(first, other.RequestID)
}

func TestFoldedAndRefusedRequestsAreClosed(t *testing.T) {
	k := newTracker(t, interceptor.Funcs{}, config(), mirror(), created())
	k.step(0)
	k.request()
	// A run posted straight to the webhook is active, but not in the status yet.
	k.run("sync-1", dispatch.TemplateSync, "other", "Running")
	m, _ := k.step(0)
	if m.Status.PendingRequestID != "" || PendingRequest(&m) != "" || reason(m) != "Folded" {
		t.Fatalf("folded: %+v", m.Status)
	}
	k.wantIDs()

	k = newTracker(t, interceptor.Funcs{}, config(), mirror(), created())
	k.step(0)
	id := k.request().RequestID
	k.d.hook = func(dispatch.Request) error { return errors.New("down") }
	m, _ = k.step(0)
	m.Spec.Suspend = true
	if err := k.c.Update(context.Background(), &m); err != nil {
		t.Fatal(err)
	}
	if m, _ = k.step(time.Second); m.Status.PendingRequestID != "" || PendingRequest(&m) != "" || reason(m) != "Suspended" {
		t.Fatalf("suspended: %+v", m.Status)
	}
	k.step(time.Hour)
	k.wantIDs(id)

	cfg := config()
	cfg.Spec.Defaults.Repo = smv1.RepoDefaults{}
	k = newTracker(t, interceptor.Funcs{}, cfg, mirror())
	k.step(0)
	k.request()
	if m, _ := k.step(0); m.Status.PendingRequestID != "" || PendingRequest(&m) != "" || reason(m) != reasonInvalidSpec {
		t.Fatalf("invalid spec: %+v", m.Status)
	}
	k.wantIDs()
}

// wantSync requests a sync and expects a request of its own that is dispatched within a few seconds.
func (k *tracker) wantSync() {
	k.t.Helper()
	before := append([]string{}, k.d.ids...)
	ans := k.request()
	if ans.Joined {
		k.t.Fatalf("the sync joined %+v; status %+v", ans, k.mirror().Status)
	}
	for range 30 {
		if m, _ := k.step(time.Second); reason(m) == "Folded" {
			k.t.Fatalf("folded without a run: %+v", m.Status)
		}
	}
	k.wantIDs(append(before, ans.RequestID)...)
}

func TestCreateReplacedByAnotherRunIsClosed(t *testing.T) {
	for _, end := range []string{"Succeeded", "Failed", "deleted"} {
		for _, template := range []string{dispatch.TemplateCreate, dispatch.TemplateSync} {
			for _, crash := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s %s crash=%v", template, end, crash), func(t *testing.T) {
					m := mirror()
					m.Annotations[AnnotationSyncRequestID] = "req-create"
					dead := false
					k := newTracker(t, interceptor.Funcs{SubResourceUpdate: func(ctx context.Context, c client.Client, sub string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
						if dead {
							return errors.New("process died")
						}
						return c.SubResource(sub).Update(ctx, obj, opts...)
					}}, config(), m)
					k.d.hook = func(dispatch.Request) error {
						dead = crash
						return errors.New("down")
					}
					if _, err := k.reconcile(); (err != nil) != crash {
						t.Fatal(err)
					}
					dead, k.d.hook = false, nil
					k.restart()

					k.run("other-1", template, "other", "Running")
					// Never sent: closed at once. Perhaps sent before the crash: its own run may still appear.
					want := map[bool]string{true: "req-create"}[crash]
					if got, _ := k.step(time.Second); got.Status.PendingRequestID != want {
						t.Fatalf("next to the other run: %+v", got.Status)
					}
					wf := workflow("other-1", template, "aosp", "other", end, k.now)
					if err := k.c.Delete(context.Background(), wf); err != nil {
						t.Fatal(err)
					}
					if end != "deleted" {
						k.run("other-1", template, "other", end)
					}
					k.step(time.Second)
					got, _ := k.step(pendingRequestTTL + time.Second)
					if got.Status.PendingRequestID != "" || PendingRequest(&got) != "" || reason(got) == "DispatchFailed" {
						t.Fatalf("status %+v", got.Status)
					}
					k.wantIDs("req-create")
					k.wantSync()
				})
			}
		}
	}
}

func TestWithdrawnRequestIsClosed(t *testing.T) {
	k := newTracker(t, interceptor.Funcs{}, config(), mirror(), created())
	k.step(0)
	id := k.request().RequestID
	k.d.hook = func(dispatch.Request) error { return errors.New("down") }
	m, _ := k.step(0)
	k.d.hook = nil
	delete(m.Annotations, smv1.AnnotationSyncRequestedAt)
	if err := k.c.Update(context.Background(), &m); err != nil {
		t.Fatal(err)
	}
	if m, _ = k.step(time.Hour); m.Status.PendingRequestID != "" || PendingRequest(&m) != "" {
		t.Fatalf("status %+v", m.Status)
	}
	k.wantIDs(id)
	k.wantSync()
}

// The webhook may take up to 25 s to answer; the waiting time and the back-off count from the answer.
func TestSlowWebhookThenNewRequest(t *testing.T) {
	k := newTracker(t, interceptor.Funcs{}, config(), mirror(), created())
	k.step(0)
	k.request()
	k.d.hook = func(dispatch.Request) error { k.now = k.now.Add(20 * time.Second); return nil }
	m, _ := k.step(300 * time.Millisecond)
	k.d.hook = nil
	for i := 0; reason(m) != reasonNotStarted; i++ {
		if i > 200 {
			t.Fatalf("status %+v", m.Status)
		}
		m, _ = k.step(time.Second)
	}
	k.wantSync()
}

func TestSlowFailureKeepsThePause(t *testing.T) {
	k := newTracker(t, interceptor.Funcs{}, config(), mirror(), created())
	k.step(0)
	id := k.request().RequestID
	k.d.hook = func(dispatch.Request) error { k.now = k.now.Add(20 * time.Second); return errors.New("timeout") }
	k.step(0)
	// The status write wakes the reconciler at once.
	if _, res := k.step(0); res.RequeueAfter <= dispatchBackoffMin-2*time.Second {
		t.Fatalf("requeue %s", res.RequeueAfter)
	}
	k.wantIDs(id)
}

func TestLostCreateEventIsSentAgainInTime(t *testing.T) {
	m := mirror()
	m.Annotations[AnnotationSyncRequestID] = "req-create"
	k := newTracker(t, interceptor.Funcs{}, config(), m)
	k.d.hook = func(dispatch.Request) error { k.now = k.now.Add(20 * time.Second); return nil }
	_, res := k.step(0)
	k.d.hook = nil
	start := k.now
	for range 30 {
		if len(k.d.ids) == 1 {
			_, res = k.step(res.RequeueAfter)
		}
	}
	k.wantIDs("req-create", "req-create")
	if d := k.now.Sub(start); d > pendingRequestTTL+statusWriteEvery {
		t.Fatalf("sent again after %s", d)
	}
}

// The outcome is not saved but the process lives on: it remembers the dispatch longer than status.dispatch does.
func TestLostOutcomeInTheSameProcess(t *testing.T) {
	dead := false
	k := newTracker(t, interceptor.Funcs{SubResourceUpdate: func(ctx context.Context, c client.Client, sub string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
		if dead {
			return errors.New("API server gone")
		}
		return c.SubResource(sub).Update(ctx, obj, opts...)
	}}, config(), mirror(), created())
	k.step(0)
	id := k.request().RequestID
	k.d.hook = func(dispatch.Request) error { k.now = k.now.Add(20 * time.Second); dead = true; return nil }
	if _, err := k.reconcile(); err == nil {
		t.Fatal("the outcome was saved")
	}
	dead, k.d.hook = false, nil
	for range 125 {
		if m, _ := k.step(time.Second); m.Status.PendingRequestID != id || reason(m) == "Folded" {
			t.Fatalf("status %+v", m.Status)
		}
	}
	k.wantIDs(id, id)
}

func TestStatusClearedByHandDoesNotSendTwice(t *testing.T) {
	for _, phase := range []string{"Running", "Succeeded"} {
		k := newTracker(t, interceptor.Funcs{}, config(), mirror(), created())
		k.step(0)
		id := k.request().RequestID
		m, _ := k.step(0)
		m.Status = smv1.StorageMirrorStatus{}
		if err := k.c.Status().Update(context.Background(), &m); err != nil {
			t.Fatal(err)
		}
		if m, _ = k.step(time.Second); m.Status.PendingRequestID != id || reason(m) == "Folded" {
			t.Fatalf("%s: %+v", phase, m.Status)
		}
		k.run("sync-1", dispatch.TemplateSync, id, phase)
		m, _ = k.step(time.Second)
		if m.Status.PendingRequestID != "" || PendingRequest(&m) != "" {
			t.Fatalf("%s: %+v", phase, m.Status)
		}
		k.step(time.Hour)
		k.wantIDs(id)
	}
}

func TestHandWrittenRequestGetsItsOwnID(t *testing.T) {
	k := newTracker(t, interceptor.Funcs{}, config(), mirror(), created())
	k.step(0)
	first := k.request().RequestID
	k.step(0)
	k.run("sync-1", dispatch.TemplateSync, first, "Succeeded")
	k.step(0)
	m := k.mirror()
	m.Annotations[smv1.AnnotationSyncRequestedAt] = "by hand"
	if err := k.c.Update(context.Background(), &m); err != nil {
		t.Fatal(err)
	}
	m, _ = k.step(0)
	second := m.Status.PendingRequestID
	if second == "" || second == first || m.Annotations[AnnotationSyncRequestID] != second || m.Status.LastHandledSyncRequest != "by hand" {
		t.Fatalf("status %+v annotations %v", m.Status, m.Annotations)
	}
	k.wantIDs(first, second)
}

func TestDeleteIDIsSavedBeforeDispatch(t *testing.T) {
	m := mirror()
	m.Finalizers = []string{smv1.Finalizer}
	m.Spec.DeletionPolicy = smv1.DeletionPolicyDelete
	k := newTracker(t, interceptor.Funcs{}, config(), m, created())
	k.step(0)
	syncID := k.request().RequestID
	if err := k.c.Delete(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	fail := true
	k.d.hook = func(r dispatch.Request) error {
		id := r.Params["requestId"]
		saved := k.mirror()
		if saved.Annotations[smv1.AnnotationDeleteRequestID] != id || saved.Status.PendingRequestID != id || saved.Status.Phase != smv1.PhaseDeleting {
			t.Errorf("not saved before the dispatch: %v %+v", saved.Annotations, saved.Status)
		}
		if fail {
			return errors.New("down")
		}
		return nil
	}
	got, res := k.step(0)
	id := got.Annotations[smv1.AnnotationDeleteRequestID]
	if id == "" || id == syncID || res.RequeueAfter != dispatchBackoffMin || got.Status.LastHandledSyncRequest == "" {
		t.Fatalf("id %q requeue %s status %+v", id, res.RequeueAfter, got.Status)
	}
	fail = false
	k.restart()
	k.step(dispatchBackoffMin)
	k.wantIDs(id, id)
	k.run("delete-1", dispatch.TemplateDelete, id, "Running")
	if got, _ := k.step(time.Second); got.Status.PendingRequestID != "" || got.Status.CurrentRun == nil {
		t.Fatalf("running delete: %+v", got.Status)
	}
	k.step(time.Hour)
	k.wantIDs(id, id)
}

func TestDeleteAfterAFailedCreate(t *testing.T) {
	m := mirror()
	m.Finalizers = []string{smv1.Finalizer}
	m.Spec.DeletionPolicy = smv1.DeletionPolicyDelete
	m.Annotations[AnnotationSyncRequestID] = "req-create"
	k := newTracker(t, interceptor.Funcs{}, config(), m)
	k.d.hook = func(dispatch.Request) error { return errors.New("down") }
	k.step(0)
	if err := k.c.Delete(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	// Another run holds the delete back; the create request is closed all the same.
	k.run("other-1", dispatch.TemplateSync, "other", "Running")
	if got, _ := k.step(time.Second); got.Status.PendingRequestID != "" {
		t.Fatalf("status %+v", got.Status)
	}
	if err := k.c.Delete(context.Background(), workflow("other-1", dispatch.TemplateSync, "aosp", "other", "", k.now)); err != nil {
		t.Fatal(err)
	}
	// The delete event is accepted slowly and then lost.
	k.d.hook = func(dispatch.Request) error { k.now = k.now.Add(20 * time.Second); return nil }
	got, res := k.step(time.Second)
	k.d.hook = nil
	id := got.Annotations[smv1.AnnotationDeleteRequestID]
	if id == "" || got.Status.PendingRequestID != id {
		t.Fatalf("status %+v", got.Status)
	}
	start := k.now
	for range 30 {
		if len(k.d.ids) == 2 {
			_, res = k.step(res.RequeueAfter)
		}
	}
	k.wantIDs("req-create", id, id)
	if d := k.now.Sub(start); d > pendingRequestTTL+statusWriteEvery {
		t.Fatalf("sent again after %s", d)
	}
}

func TestSchedulerUsesTheSamePath(t *testing.T) {
	cfg := config()
	cfg.Spec.Schedules = []smv1.ScheduleSpec{{Name: "often", Cron: "* * * * *"}}
	k := newTracker(t, interceptor.Funcs{}, cfg, mirror(), created())
	k.step(0)
	s := &Scheduler{Client: k.c, Namespace: "horizon", Now: func() time.Time { return k.now }}
	tick := func() {
		t.Helper()
		k.now = k.now.Add(time.Minute)
		if err := s.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	tick()
	m := k.mirror()
	id := m.Status.PendingRequestID
	if id == "" || m.Annotations[AnnotationSyncRequestID] != id || m.Annotations[AnnotationSyncRequestedBy] != dispatch.SchedulerUser {
		t.Fatalf("scheduled request: %v %+v", m.Annotations, m.Status)
	}
	if ans := k.request(); ans.RequestID != id || !ans.Joined {
		t.Fatalf("API request after the tick: %+v", ans)
	}
	k.d.hook = func(dispatch.Request) error { return errors.New("down") }
	k.step(0)
	tick()
	if got := k.mirror(); got.Annotations[AnnotationSyncRequestID] != id {
		t.Fatal("a tick replaced the pending request")
	}
	k.d.hook = nil
	k.step(0)
	k.wantIDs(id, id)
}

func TestSchedulerRepeatsAFailedRequest(t *testing.T) {
	cfg := config()
	cfg.Spec.Schedules = []smv1.ScheduleSpec{{Name: "nightly", Cron: "1 12 * * *"}}
	broken := true
	k := newTracker(t, interceptor.Funcs{Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, p client.Patch, opts ...client.PatchOption) error {
		if broken {
			return errors.New("API server gone")
		}
		return c.Patch(ctx, obj, p, opts...)
	}}, cfg, mirror(), created())
	k.step(0)
	s := &Scheduler{Client: k.c, Namespace: "horizon", Now: func() time.Time { return k.now }}
	for i := range 4 {
		broken = i < 2
		k.now = k.now.Add(time.Minute)
		if err := s.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		if m := k.mirror(); (m.Status.PendingRequestID == "") != broken {
			t.Fatalf("tick %d: %+v", i, m.Status)
		}
	}
	k.step(0)
	if len(k.d.ids) != 1 {
		t.Fatalf("dispatched %v", k.d.ids)
	}
}

func TestParallelRequestsDispatchOnce(t *testing.T) {
	k := newTracker(t, interceptor.Funcs{}, config(), mirror(), created())
	k.step(0)
	const callers = 8
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
				if _, err := k.reconcile(); err != nil {
					t.Errorf("reconcile: %v", err)
				}
			}
		}
	}()
	answers := make([]SyncAnswer, callers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range answers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for {
				var err error
				answers[i], err = RequestSync(context.Background(), k.c, k.c, SyncRequest{Mirror: aospKey, By: fmt.Sprint(i)}, now)
				if !apierrors.IsConflict(err) {
					if err != nil {
						t.Errorf("caller %d: %v", i, err)
					}
					return
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	close(stop)
	<-stopped
	k.step(0)
	fresh := 0
	for _, a := range answers {
		if a.RequestID == "" || a.RequestID != answers[0].RequestID {
			t.Fatalf("answers differ: %+v", answers)
		}
		if !a.Joined {
			fresh++
		}
	}
	if fresh != 1 {
		t.Fatalf("%d callers started a request", fresh)
	}
	k.wantIDs(answers[0].RequestID)
	if m := k.mirror(); m.Status.PendingRequestID != answers[0].RequestID || m.Status.PendingRequestAt == nil {
		t.Fatalf("status %+v", m.Status)
	}
}
