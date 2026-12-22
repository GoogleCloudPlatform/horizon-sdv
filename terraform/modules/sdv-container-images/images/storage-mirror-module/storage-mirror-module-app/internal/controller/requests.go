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
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/dispatch"
)

// A request lives in the annotations (sync-requested-at, sync-request-id); that patch alone makes it durable.
// status.pendingRequestId shows it to clients: RequestSync writes it right after the annotations, and the reconciler
// writes it again if that second call was lost. status.dispatch is saved before the event is posted and is the only
// permission to post, so neither a stale read nor a restart sends a request twice.

const (
	dispatchBackoffMin = 15 * time.Second
	dispatchBackoffMax = 5 * time.Minute

	conditionDispatched = "Dispatched"
	reasonInvalidSpec   = "InvalidSpec"
	reasonNotStarted    = "RunNotStarted"
	reasonFolded        = "Folded"
	reasonNoVolume      = "VolumeDestroyed"
)

var (
	// ErrMirrorDeleting refuses a sync of a mirror that is being deleted.
	ErrMirrorDeleting = errors.New("mirror is being deleted")
	// ErrMirrorSuspended refuses a sync of a suspended mirror.
	ErrMirrorSuspended = errors.New("mirror is suspended (PATCH suspend=false to resume)")
)

// SyncRequest asks for a sync of one mirror.
type SyncRequest struct {
	Mirror client.ObjectKey
	By     string
	From   string
	// Options apply to the run of this request only.
	Options dispatch.RunOptions
	// Batch makes the mirror a member of a batch, also when it joins another run or is refused. A mirror that is a member
	// already gets no second request.
	Batch Batch
	// Due is the tick of a schedule: a run that started since then serves the request too.
	Due time.Time
}

// SyncAnswer names the run that serves a sync request.
type SyncAnswer struct {
	RequestID string
	// RunID is the Workflow name when a run is already active.
	RunID string
	// Joined is set when an earlier request or run serves the caller.
	Joined bool
	// NotApplied names the requested options that the joined request or run was not given.
	NotApplied []string
	// InBatch is set, also next to an error, when the mirror has recorded its part in the batch.
	InBatch bool
}

// RequestSync records a sync request on the CR; the MirrorReconciler dispatches it. A mirror with an active run or a
// pending request gets no second one: the answer names the existing one. live must read from the API server.
func RequestSync(ctx context.Context, c client.Client, live client.Reader, req SyncRequest, now time.Time) (SyncAnswer, error) {
	retries := 1
	if req.Batch.ID != "" {
		// Joining a batch writes the status, which changes often while a run is active.
		retries = 4
	}
	for attempt := 0; ; attempt++ {
		ans, err := requestSync(ctx, c, live, req, now)
		if !apierrors.IsConflict(err) || attempt == retries {
			return ans, err
		}
		// Somebody changed the mirror since the read, possibly with a request of their own.
	}
}

func requestSync(ctx context.Context, c client.Client, live client.Reader, req SyncRequest, now time.Time) (SyncAnswer, error) {
	var m smv1.StorageMirror
	if err := live.Get(ctx, req.Mirror, &m); err != nil {
		return SyncAnswer{}, err
	}
	if b, ok := MemberOf(&m, req.Batch.ID); ok {
		return SyncAnswer{RequestID: b.RequestID, RunID: b.WorkflowName, Joined: true, InBatch: true}, nil
	}
	// join records which request or run the batch follows on this mirror, or why there is none.
	join := func(ans SyncAnswer, phase string, refused error) (SyncAnswer, error) {
		if req.Batch.ID == "" {
			return ans, refused
		}
		b := newMember(req.Batch, phase, "")
		b.RequestID, b.WorkflowName = ans.RequestID, ans.RunID
		if refused != nil {
			b.Message = refused.Error()
		}
		if err := recordMember(ctx, c, &m, b); err != nil {
			return SyncAnswer{}, err
		}
		ans.InBatch = true
		return ans, refused
	}
	if !m.DeletionTimestamp.IsZero() {
		return join(SyncAnswer{}, smv1.BatchRefused, ErrMirrorDeleting)
	}
	if m.Spec.Suspend {
		return join(SyncAnswer{}, smv1.BatchRefused, ErrMirrorSuspended)
	}
	if run := m.Status.CurrentRun; run != nil {
		return join(SyncAnswer{RequestID: run.RequestID, RunID: run.WorkflowName, Joined: true, NotApplied: req.Options.Given()}, smv1.BatchRunning, nil)
	}
	if id := PendingRequest(&m); id != "" {
		return join(SyncAnswer{RequestID: id, Joined: true, NotApplied: req.Options.NotIn(runOptions(&m, id))}, smv1.BatchPending, nil)
	}
	if run := m.Status.LastRun; run != nil && !req.Due.IsZero() && startedSince(&m, req.Due) {
		return join(SyncAnswer{RequestID: run.RequestID, RunID: run.WorkflowName, Joined: true, NotApplied: req.Options.Given()}, smv1.BatchRunning, nil)
	}
	id := dispatch.NewRequestID()
	if err := recordRequest(ctx, c, &m, req, id, now); err != nil {
		return SyncAnswer{}, err
	}
	if err := recordPending(ctx, c, live, &m, id, now); err != nil {
		// The request is safe in the annotations: the reconciler sends it and writes pendingRequestId.
		log.FromContext(ctx).Error(err, "pendingRequestId not written", "mirror", m.Name, "requestId", id)
	}
	return SyncAnswer{RequestID: id, InBatch: req.Batch.ID != ""}, nil
}

func recordRequest(ctx context.Context, c client.Client, m *smv1.StorageMirror, req SyncRequest, id string, now time.Time) error {
	at := now.UTC().Format(time.RFC3339Nano)
	if at == m.Annotations[smv1.AnnotationSyncRequestedAt] {
		// The value identifies the request, so two requests must never share it.
		at = now.UTC().Add(time.Nanosecond).Format(time.RFC3339Nano)
	}
	values := OptionAnnotations(id, req.Options)
	values[smv1.AnnotationSyncRequestedAt] = at
	values[AnnotationSyncRequestID] = id
	values[AnnotationSyncRequestedBy] = req.By
	values[AnnotationSubmittedFrom] = req.From
	values[AnnotationSyncBatch] = batchAnnotation(id, req.Batch)
	return annotate(ctx, c, m, values)
}

// recordPending shows the request in the status. It writes the two pending fields and the batch only, and only while the
// request is open: on a conflict (usually the reconciler, which has seen the annotations) it looks again.
func recordPending(ctx context.Context, c client.Client, live client.Reader, m *smv1.StorageMirror, id string, now time.Time) error {
	first := true
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		if !first {
			// A new object: decoding into the old one keeps fields of list elements that are gone on the server.
			key := client.ObjectKeyFromObject(m)
			m = &smv1.StorageMirror{}
			if err := live.Get(ctx, key, m); err != nil {
				return client.IgnoreNotFound(err)
			}
		}
		first = false
		if m.Status.PendingRequestID != "" || !waitsForDispatch(m, id) {
			return nil
		}
		old := m.DeepCopy()
		markPending(&m.Status, id, now)
		adoptBatch(m, &m.Status)
		return c.Status().Patch(ctx, m, client.MergeFromWithOptions(old, client.MergeFromWithOptimisticLock{}))
	})
}

// annotate patches annotations on exactly the version of the mirror that was read (409 otherwise). An empty value removes
// the annotation.
func annotate(ctx context.Context, c client.Client, m *smv1.StorageMirror, values map[string]string) error {
	old := m.DeepCopy()
	if m.Annotations == nil {
		m.Annotations = map[string]string{}
	}
	for k, v := range values {
		if v == "" {
			delete(m.Annotations, k)
			continue
		}
		m.Annotations[k] = v
	}
	return c.Patch(ctx, m, client.MergeFromWithOptions(old, client.MergeFromWithOptimisticLock{}))
}

// PendingRequest returns the id of the accepted request that has no Workflow yet, or "". It also covers a request
// whose id is not in the status yet: a new mirror, or a sync request whose status write was lost.
func PendingRequest(m *smv1.StorageMirror) string {
	if m.Status.PendingRequestID != "" || !m.DeletionTimestamp.IsZero() {
		return m.Status.PendingRequestID
	}
	if _, open := openSyncRequest(m); open || waitsForCreate(m) {
		return requestID(m)
	}
	return ""
}

// openSyncRequest returns the sync-requested-at value that was not handled yet.
func openSyncRequest(m *smv1.StorageMirror) (string, bool) {
	at := m.Annotations[smv1.AnnotationSyncRequestedAt]
	return at, at != "" && at != m.Status.LastHandledSyncRequest
}

func waitsForDispatch(m *smv1.StorageMirror, id string) bool {
	_, open := openSyncRequest(m)
	return open && requestID(m) == id
}

// waitsForCreate reports a new mirror whose create run has not started. A mirror with an incomplete spec waits for a
// change, not for a run, and one on a destroyed volume for its deletion.
func waitsForCreate(m *smv1.StorageMirror) bool {
	st := m.Status
	if imported(m) || st.CurrentRun != nil || st.LastRun != nil || (st.Phase != "" && st.Phase != smv1.PhasePending) {
		return false
	}
	c := meta.FindStatusCondition(st.Conditions, conditionDispatched)
	return c == nil || c.Reason != reasonInvalidSpec && c.Reason != reasonNoVolume
}

// requestID returns the id annotation, or "" when it is missing or belongs to an earlier request (somebody set
// sync-requested-at by hand and left the old id).
func requestID(m *smv1.StorageMirror) string {
	id := m.Annotations[AnnotationSyncRequestID]
	if id == "" {
		return ""
	}
	if d := m.Status.Dispatch; d != nil && d.RequestID == id {
		if d.SyncRequest == m.Annotations[smv1.AnnotationSyncRequestedAt] {
			return id
		}
		return ""
	}
	if runWithRequest(m, id) {
		return ""
	}
	return id
}

func runWithRequest(m *smv1.StorageMirror, id string) bool {
	for _, run := range []*smv1.RunStatus{m.Status.CurrentRun, m.Status.LastRun} {
		if run != nil && run.RequestID == id {
			return true
		}
	}
	for _, h := range m.Status.History {
		if h.RequestID == id {
			return true
		}
	}
	return false
}

func markPending(st *smv1.StorageMirrorStatus, id string, now time.Time) {
	if st.PendingRequestID == id && st.PendingRequestAt != nil {
		return
	}
	st.PendingRequestID = id
	t := metav1.NewTime(now)
	st.PendingRequestAt = &t
}

func clearPending(st *smv1.StorageMirrorStatus) {
	st.PendingRequestID = ""
	st.PendingRequestAt = nil
}

// closeRequest marks the request handled without a dispatch of its own (joined to another run, refused or replaced).
func closeRequest(st *smv1.StorageMirrorStatus, at, id string) {
	if at != "" {
		st.LastHandledSyncRequest = at
	}
	if id == "" {
		return
	}
	if st.PendingRequestID == id {
		clearPending(st)
	}
	if d := st.Dispatch; d != nil && d.RequestID == id && d.State != smv1.DispatchSent {
		st.Dispatch = nil
	}
}

// confirmDispatch settles an attempt whose outcome was not saved or that was reported too early as not started: its
// Workflow exists.
func confirmDispatch(st *smv1.StorageMirrorStatus, id string, gen int64) {
	d := st.Dispatch
	if d == nil || id == "" || d.RequestID != id {
		return
	}
	c := meta.FindStatusCondition(st.Conditions, conditionDispatched)
	if d.State == smv1.DispatchSent && (c == nil || c.Reason != reasonNotStarted) {
		return
	}
	d.State = smv1.DispatchSent
	d.Failures = 0
	setCondition(st, conditionDispatched, metav1.ConditionTrue, "Dispatched", "request "+id+" started a run", gen)
}

// needsCreate reports a mirror whose create run is still to be started. Any other run of the mirror ends that, because it
// sets the phase.
func needsCreate(m *smv1.StorageMirror, runs []Run, st *smv1.StorageMirrorStatus) bool {
	return !hasRun(runs, dispatch.TemplateCreate) && st.Phase == smv1.PhasePending && st.CurrentRun == nil && !imported(m)
}

// expirePending clears a pending request that nothing will resolve any more: sent without a Workflow showing up in time,
// or not sent and not going to be. It keeps an unsent request only while the reconciler still has a reason to send it: an
// open sync request, a mirror to create or a mirror to delete. st must have its phase and current run.
func expirePending(m *smv1.StorageMirror, runs []Run, st *smv1.StorageMirrorStatus, now time.Time) {
	id := st.PendingRequestID
	if id == "" || waitsForDispatch(m, id) {
		return
	}
	d := st.Dispatch
	why := fmt.Sprintf("request %s is closed: another run or request took its place, or it was withdrawn", id)
	switch {
	case d == nil:
		// Status of an earlier version, which had no dispatch record.
		if at := st.PendingRequestAt; at != nil && now.Sub(at.Time) <= pendingRequestTTL {
			return
		}
	case d.RequestID != id:
	case d.State == smv1.DispatchSent:
		if !dispatchOlderThan(d, now, pendingRequestTTL) {
			return
		}
		why = fmt.Sprintf("request %s was sent but no Workflow appeared within %s", id, pendingRequestTTL)
		setCondition(st, conditionDispatched, metav1.ConditionFalse, reasonNotStarted, why, m.Generation)
	case d.State == smv1.DispatchSending && !dispatchOlderThan(d, now, pendingRequestTTL):
		// It may have been sent.
		return
	case id == m.Annotations[AnnotationSyncRequestID] && needsCreate(m, runs, st):
		return
	case id == m.Annotations[smv1.AnnotationDeleteRequestID] && !m.DeletionTimestamp.IsZero():
		return
	default:
		st.Dispatch = nil
		setCondition(st, conditionDispatched, metav1.ConditionTrue, reasonFolded, why, m.Generation)
	}
	closeBatches(st, id, why)
	clearPending(st)
}

func dispatchOlderThan(d *smv1.DispatchStatus, now time.Time, age time.Duration) bool {
	return d.AttemptedAt == nil || now.Sub(d.AttemptedAt.Time) > age
}

// awaitsRun reports an event that was sent, or may have been sent before a restart, and has no Workflow yet.
// st comes from ComputeStatus, which has settled every request that has one.
func awaitsRun(m *smv1.StorageMirror, st *smv1.StorageMirrorStatus, now time.Time) bool {
	d := st.Dispatch
	switch {
	case d == nil:
		return st.PendingRequestID != "" && !waitsForDispatch(m, st.PendingRequestID)
	case d.State == smv1.DispatchSending:
		return !dispatchOlderThan(d, now, pendingRequestTTL)
	case d.State == smv1.DispatchSent:
		return st.PendingRequestID == d.RequestID
	}
	return false
}

// unsettled reports a request whose Workflow may exist without being in the cache; its runs are read live.
func unsettled(m *smv1.StorageMirror) bool {
	d := m.Status.Dispatch
	return d != nil && (d.State != smv1.DispatchSent || m.Status.PendingRequestID == d.RequestID)
}

// dispatchBackoff is the pause after the given number of consecutive failures: 15 s, doubling up to 5 min.
func dispatchBackoff(failures int32) time.Duration {
	d := dispatchBackoffMin
	for i := int32(1); i < failures && d < dispatchBackoffMax; i++ {
		d *= 2
	}
	return min(d, dispatchBackoffMax)
}

// retryIn returns how long a failed request still has to wait.
func retryIn(st *smv1.StorageMirrorStatus, id string, now time.Time) time.Duration {
	d := st.Dispatch
	if d == nil || d.RequestID != id || d.State != smv1.DispatchFailed || d.AttemptedAt == nil {
		return 0
	}
	return max(0, d.AttemptedAt.Add(dispatchBackoff(d.Failures)).Sub(now))
}

// serveRequest starts the create run of a new mirror or the run of an open sync request. It returns the time to the
// next attempt after a failed dispatch.
func (r *MirrorReconciler) serveRequest(ctx context.Context, m *smv1.StorageMirror, cfg *smv1.StorageMirrorConfig, runs []Run, st *smv1.StorageMirrorStatus) (time.Duration, error) {
	at, open := openSyncRequest(m)
	create := needsCreate(m, runs, st)
	if !open && !create {
		return 0, nil
	}
	if !open {
		at = ""
	}
	id := requestID(m)
	own := id != "" && st.Dispatch != nil && st.Dispatch.RequestID == id
	started := id != "" && slices.ContainsFunc(runs, func(run Run) bool { return run.RequestID == id })
	if open && (started || own && st.Dispatch.State == smv1.DispatchSent) {
		// Found by its request id after a restart, a lost reply or a lost status.
		closeRequest(st, at, id)
		return 0, nil
	}

	awaiting := awaitsRun(m, st, r.now())
	if awaiting && own {
		markPending(st, id, r.now())
		return 0, nil
	}
	if awaiting || st.CurrentRun != nil {
		if open {
			log.FromContext(ctx).Info("sync request folded into active run", "mirror", m.Name, "requestId", id)
			closeRequest(st, at, id)
			moveBatches(st, id)
			setCondition(st, conditionDispatched, metav1.ConditionTrue, reasonFolded, foldedMessage(id, st, runOptions(m, id)), m.Generation)
		}
		return 0, nil
	}
	if r.inFlight(m.Name, runs) {
		// Only the process knows of this dispatch, and it may have no run: wait for the run or for the end of the
		// guard. Folding here could lose the request.
		if open && id != "" {
			markPending(st, id, r.now())
		}
		return conflictRetry, nil
	}

	if why, err := r.volumeRefusal(ctx); err != nil {
		return 0, err
	} else if why != "" {
		closeRequest(st, at, id)
		closeBatches(st, id, why)
		setCondition(st, conditionDispatched, metav1.ConditionFalse, reasonNoVolume, why, m.Generation)
		return time.Minute, nil
	}

	params := dispatch.MirrorRunParams(m, &cfg.Spec, runOptions(m, id))
	template, by := dispatch.TemplateSync, m.Annotations[AnnotationSyncRequestedBy]
	if create {
		template, by = dispatch.TemplateCreate, m.Annotations[smv1.AnnotationCreatedBy]
		if err := dispatch.ValidateCreate(params); err != nil {
			closeRequest(st, at, id)
			closeBatches(st, id, err.Error())
			setCondition(st, conditionDispatched, metav1.ConditionFalse, reasonInvalidSpec, err.Error(), m.Generation)
			return 0, nil
		}
	} else if m.Spec.Suspend {
		closeRequest(st, at, id)
		closeBatches(st, id, "mirror is suspended")
		setCondition(st, conditionDispatched, metav1.ConditionFalse, "Suspended", "mirror is suspended", m.Generation)
		return 0, nil
	}

	if wait := retryIn(st, id, r.now()); wait > 0 {
		markPending(st, id, r.now())
		return wait, nil
	}
	if id == "" {
		id = dispatch.NewRequestID()
		if err := annotate(ctx, r.Client, m, map[string]string{AnnotationSyncRequestID: id}); err != nil {
			return 0, err
		}
	}
	batch, _ := noteFor(m, id)
	by = firstNonEmpty(by, dispatch.ControllerUser)
	params["requestId"] = id
	params["submittedBy"] = by
	return r.dispatchRun(ctx, m, st, at, dispatch.Request{
		Template:      template,
		SubmittedBy:   by,
		SubmittedFrom: m.Annotations[AnnotationSubmittedFrom],
		BatchID:       batch.ID,
		Params:        params,
	})
}

func foldedMessage(id string, st *smv1.StorageMirrorStatus, opts dispatch.RunOptions) string {
	into := "the run being started"
	if st.CurrentRun != nil {
		into = "run " + st.CurrentRun.WorkflowName
	} else if st.PendingRequestID != "" {
		into = "request " + st.PendingRequestID
	}
	msg := fmt.Sprintf("sync request %s joined %s", id, into)
	if given := opts.Given(); len(given) > 0 {
		msg += "; not applied: " + strings.Join(given, ", ")
	}
	return msg
}

// dispatchRun saves the attempt, posts the event and saves the outcome. Saving the attempt fails with a conflict when
// the decision was based on an old version of the mirror; then nothing is posted. On return st equals the saved status.
func (r *MirrorReconciler) dispatchRun(ctx context.Context, m *smv1.StorageMirror, st *smv1.StorageMirrorStatus, syncRequest string, req dispatch.Request) (time.Duration, error) {
	id := req.Params["requestId"]
	failures := int32(0)
	if d := st.Dispatch; d != nil && d.RequestID == id && d.State != smv1.DispatchSent {
		failures = d.Failures
	}
	if syncRequest == "" && req.Template == dispatch.TemplateCreate {
		// Keeps requestID() valid when an already handled sync request left its annotation on the new mirror.
		syncRequest = m.Annotations[smv1.AnnotationSyncRequestedAt]
	}
	attemptedAt := metav1.NewTime(r.now())
	st.Dispatch = &smv1.DispatchStatus{RequestID: id, SyncRequest: syncRequest, State: smv1.DispatchSending, AttemptedAt: &attemptedAt, Failures: failures}
	markPending(st, id, r.now())
	if err := r.writeStatus(ctx, m, *st); err != nil {
		return 0, err
	}

	_, sendErr := r.Dispatcher.Dispatch(ctx, req)
	// The webhook may take a while to answer: the wait for the Workflow and the back-off count from the answer. Whole
	// seconds, as the status stores them.
	attemptedAt = metav1.NewTime(r.now()).Rfc3339Copy()
	if sendErr == nil {
		r.remember(m.Name, id, attemptedAt.Time)
	} else {
		failures++
		log.FromContext(ctx).Error(sendErr, "dispatch failed", "mirror", m.Name, "template", req.Template, "requestId", id, "failures", failures)
	}
	err := r.saveOutcome(ctx, m, func(s *smv1.StorageMirrorStatus) {
		s.Dispatch = st.Dispatch.DeepCopy()
		s.Dispatch.AttemptedAt = &attemptedAt
		if sendErr != nil {
			s.Dispatch.State, s.Dispatch.Failures = smv1.DispatchFailed, failures
			setCondition(s, conditionDispatched, metav1.ConditionFalse, "DispatchFailed", sendErr.Error(), m.Generation)
			return
		}
		s.Dispatch.State, s.Dispatch.Failures = smv1.DispatchSent, 0
		if syncRequest != "" {
			s.LastHandledSyncRequest = syncRequest
		}
		setCondition(s, conditionDispatched, metav1.ConditionTrue, "Dispatched", "request "+id+" sent", m.Generation)
	})
	if err != nil {
		return 0, err
	}
	*st = *m.Status.DeepCopy()
	if sendErr != nil {
		return dispatchBackoff(failures), nil
	}
	return 0, nil
}

// saveOutcome applies the result of a dispatch to the current status; other fields stay as they are.
func (r *MirrorReconciler) saveOutcome(ctx context.Context, m *smv1.StorageMirror, apply func(*smv1.StorageMirrorStatus)) error {
	first := true
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		if !first {
			// A new object, see recordPending.
			var cur smv1.StorageMirror
			if err := r.live().Get(ctx, client.ObjectKeyFromObject(m), &cur); err != nil {
				return err
			}
			*m = cur
		}
		first = false
		apply(&m.Status)
		return r.Status().Update(ctx, m)
	})
}
