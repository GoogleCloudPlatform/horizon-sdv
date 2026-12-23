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
	"slices"
	"strings"
	"sync"
	"time"

	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/dispatch"
	"storage-mirror-module/internal/state"
)

const (
	// AnnotationSyncRequestID carries the request id the API chose for the pending sync or create.
	AnnotationSyncRequestID = "storagemirror.horizon-sdv.io/sync-request-id"
	// AnnotationSyncRequestedBy records who asked for the sync.
	AnnotationSyncRequestedBy = "storagemirror.horizon-sdv.io/sync-requested-by"
	// AnnotationSubmittedFrom records the Horizon client that asked for the run.
	AnnotationSubmittedFrom = "storagemirror.horizon-sdv.io/submitted-from"

	pendingRequestTTL = 2 * time.Minute
	statusWriteEvery  = 15 * time.Second
	conflictRetry     = time.Second
	progressStaleAge  = 60 * time.Second
)

// Dispatcher starts runs (implemented by dispatch.Dispatcher).
type Dispatcher interface {
	Dispatch(ctx context.Context, r dispatch.Request) (string, error)
}

// MirrorReconciler keeps StorageMirror status in step with the module's Workflows and starts runs.
type MirrorReconciler struct {
	client.Client
	// APIReader reads from the API server; it is used where the cache may not show a run or a write yet.
	APIReader         client.Reader
	Namespace         string
	WorkflowNamespace string
	Dispatcher        Dispatcher
	Progress          *state.Store
	// Events lets the REST API wake the reconciler (progress reports, sync requests).
	Events chan event.GenericEvent
	Now    func() time.Time

	// inflight remembers dispatches until their Workflow shows up. status.dispatch is the durable record; this one
	// also holds when that record was lost (status edited or cleared by hand).
	mu       sync.Mutex
	inflight map[string]inflightRequest
}

type inflightRequest struct {
	id string
	at time.Time
}

// inFlight reports a recent dispatch for the mirror whose Workflow has not appeared yet.
func (r *MirrorReconciler) inFlight(name string, runs []Run) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	req, ok := r.inflight[name]
	if !ok {
		return false
	}
	for _, run := range runs {
		if run.RequestID == req.id {
			delete(r.inflight, name)
			return false
		}
	}
	if r.now().Sub(req.at) > pendingRequestTTL {
		delete(r.inflight, name)
		return false
	}
	return true
}

// remember starts the guard at the time saved in status.dispatch, so that both end together.
func (r *MirrorReconciler) remember(name, id string, at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.inflight == nil {
		r.inflight = map[string]inflightRequest{}
	}
	r.inflight[name] = inflightRequest{id: id, at: at}
}

func (r *MirrorReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *MirrorReconciler) live() client.Reader {
	if r.APIReader != nil {
		return r.APIReader
	}
	return r.Client
}

// SetupWithManager registers watches on StorageMirror, module Workflows and the API event channel.
func (r *MirrorReconciler) SetupWithManager(mgr ctrl.Manager) error {
	wf := &unstructured.Unstructured{}
	wf.SetGroupVersionKind(WorkflowGVK)
	moduleOnly := predicate.NewPredicateFuncs(func(o client.Object) bool {
		return o.GetLabels()[smv1.LabelModule] == smv1.ModuleName && o.GetNamespace() == r.WorkflowNamespace
	})
	b := ctrl.NewControllerManagedBy(mgr).
		Named("storagemirror").
		For(&smv1.StorageMirror{}).
		Watches(wf, handler.EnqueueRequestsFromMapFunc(r.mapWorkflow), builder.WithPredicates(moduleOnly))
	if r.Events != nil {
		b = b.WatchesRawSource(source.Channel(r.Events, &handler.EnqueueRequestForObject{}))
	}
	return b.Complete(r)
}

func (r *MirrorReconciler) mapWorkflow(_ context.Context, o client.Object) []reconcile.Request {
	m := o.GetLabels()[smv1.LabelMirror]
	if m == "" {
		return nil
	}
	return []reconcile.Request{{NamespacedName: client.ObjectKey{Namespace: r.Namespace, Name: m}}}
}

// Reconcile handles one mirror. Every write is bound to the version that was read; after a conflict the mirror is
// looked at again from the start.
func (r *MirrorReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	res, err := r.reconcile(ctx, req)
	if apierrors.IsConflict(err) {
		log.FromContext(ctx).V(1).Info("mirror changed during the reconcile; retrying", "mirror", req.Name)
		return ctrl.Result{RequeueAfter: conflictRetry}, nil
	}
	return res, err
}

func (r *MirrorReconciler) reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := log.FromContext(ctx)
	var m smv1.StorageMirror
	if err := r.Get(ctx, req.NamespacedName, &m); err != nil {
		// Workflows of a mirror without a CR (deleted, or posted straight to the webhook) are not adopted;
		// POST /api/v1/import brings their catalog entry under management.
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	var runReader client.Reader = r.Client
	if unsettled(&m) {
		runReader = r.live()
	}
	runs, err := ListRuns(ctx, runReader, r.WorkflowNamespace, req.Name)
	if err != nil {
		return ctrl.Result{}, err
	}
	var cfg smv1.StorageMirrorConfig
	if err := r.Get(ctx, client.ObjectKey{Namespace: r.Namespace, Name: smv1.ConfigName}, &cfg); err != nil {
		if apierrors.IsNotFound(err) {
			logger.Info("StorageMirrorConfig default not found; waiting")
			return ctrl.Result{RequeueAfter: time.Minute}, nil
		}
		return ctrl.Result{}, err
	}

	if !m.DeletionTimestamp.IsZero() {
		return r.reconcileDelete(ctx, &m, &cfg, runs)
	}
	if !controllerutil.ContainsFinalizer(&m, smv1.Finalizer) {
		// A new mirror, from any source, manages its directory again.
		if err := ClearUnregistered(ctx, r.live(), r.Client, r.Namespace, m.DirectoryOrName()); err != nil {
			return ctrl.Result{}, err
		}
		controllerutil.AddFinalizer(&m, smv1.Finalizer)
		if err := r.Update(ctx, &m); err != nil {
			return ctrl.Result{}, err
		}
	}

	status := ComputeStatus(&m, runs, r.Progress, cfg.Spec.Retention, r.now())
	wait, err := r.serveRequest(ctx, &m, &cfg, runs, &status)
	if err != nil {
		return ctrl.Result{}, err
	}
	if err := r.writeStatus(ctx, &m, status); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if err := r.dropOptions(ctx, &m, runs, &status); err != nil {
		return ctrl.Result{}, err
	}
	switch {
	case wait > 0:
		return ctrl.Result{RequeueAfter: wait}, nil
	case status.CurrentRun != nil || status.PendingRequestID != "":
		return ctrl.Result{RequeueAfter: statusWriteEvery}, nil
	}
	return ctrl.Result{RequeueAfter: 10 * time.Minute}, nil
}

// imported reports a mirror imported from the catalog: it is never created automatically (an uninitialized entry
// waits for a sync request, which creates the mirror when its directory is missing).
func imported(m *smv1.StorageMirror) bool {
	_, ok := m.Annotations[AnnotationImportedStatus]
	return ok
}

func hasRun(runs []Run, template string) bool {
	return slices.ContainsFunc(runs, func(run Run) bool { return run.Template == template })
}

// volumeRefusal is VolumeRefusal for the config on the API server: the cache can miss a destroy that was just confirmed.
func (r *MirrorReconciler) volumeRefusal(ctx context.Context) (string, error) {
	var cfg smv1.StorageMirrorConfig
	if err := r.live().Get(ctx, client.ObjectKey{Namespace: r.Namespace, Name: smv1.ConfigName}, &cfg); err != nil {
		return "", err
	}
	return VolumeRefusal(&cfg), nil
}

func (r *MirrorReconciler) reconcileDelete(ctx context.Context, m *smv1.StorageMirror, cfg *smv1.StorageMirrorConfig, runs []Run) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(m, smv1.Finalizer) {
		return ctrl.Result{}, nil
	}
	release := m.Spec.DeletionPolicy != smv1.DeletionPolicyDelete
	if !release && VolumeDestroyed(cfg) {
		// The data to purge is gone with the volume, and a delete run could not mount the claim.
		var cur smv1.StorageMirrorConfig
		if err := r.live().Get(ctx, client.ObjectKeyFromObject(cfg), &cur); err != nil {
			return ctrl.Result{}, err
		}
		release = VolumeDestroyed(&cur)
	}
	if release {
		// Also for deletes with kubectl or from Git, which do not pass the API.
		if err := MarkUnregistered(ctx, r.live(), r.Client, r.Namespace, m.DirectoryOrName()); err != nil {
			return ctrl.Result{}, err
		}
		controllerutil.RemoveFinalizer(m, smv1.Finalizer)
		return ctrl.Result{}, r.Update(ctx, m)
	}
	st := ComputeStatus(m, runs, r.Progress, cfg.Spec.Retention, r.now())
	awaiting := awaitsRun(m, &st, r.now())
	if at, open := openSyncRequest(m); open && !awaiting {
		// The delete replaces a sync request that was not sent.
		closeRequest(&st, at, requestID(m))
		closeBatches(&st, requestID(m), ErrMirrorDeleting.Error())
	}
	id := m.Annotations[smv1.AnnotationDeleteRequestID]
	requeue := statusWriteEvery
	run := deleteRun(runs, id)
	if run == nil || run.Active() {
		// Left by an earlier run: when its Workflow is cleaned up, the delete is started again.
		meta.RemoveStatusCondition(&st.Conditions, "Deleted")
	}
	switch {
	case run != nil && run.Succeeded():
		if err := ClearUnregistered(ctx, r.live(), r.Client, r.Namespace, m.DirectoryOrName()); err != nil {
			return ctrl.Result{}, err
		}
		controllerutil.RemoveFinalizer(m, smv1.Finalizer)
		return ctrl.Result{}, r.Update(ctx, m)
	case run != nil && !run.Active():
		setCondition(&st, "Deleted", metav1.ConditionFalse, "DeleteFailed", run.Message, m.Generation)
		requeue = time.Minute
	case run != nil || st.CurrentRun != nil || awaiting || r.inFlight(m.Name, runs):
		// Wait for the delete run, or for the create or sync before it; the per-mirror mutex would hold the delete
		// anyway.
	default:
		if why, err := r.volumeRefusal(ctx); err != nil {
			return ctrl.Result{}, err
		} else if why != "" {
			// The destroy releases the mirror.
			requeue = time.Minute
			break
		}
		if wait := retryIn(&st, id, r.now()); wait > 0 {
			requeue = wait
			break
		}
		if id == "" {
			id = dispatch.NewRequestID()
			if err := annotate(ctx, r.Client, m, map[string]string{smv1.AnnotationDeleteRequestID: id}); err != nil {
				return ctrl.Result{}, err
			}
		}
		wait, err := r.dispatchRun(ctx, m, &st, "", dispatch.Request{
			Template:    dispatch.TemplateDelete,
			SubmittedBy: firstNonEmpty(m.Annotations[smv1.AnnotationDeleteRequestedBy], dispatch.ControllerUser),
			Params: map[string]string{
				"requestId": id, "mirror": m.Name, "directory": m.DirectoryOrName(), "confirm": m.DirectoryOrName(),
			},
		})
		if err != nil {
			return ctrl.Result{}, err
		}
		if wait > 0 {
			requeue = wait
		}
	}
	if err := r.writeStatus(ctx, m, st); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	return ctrl.Result{RequeueAfter: requeue}, r.dropOptions(ctx, m, runs, &st)
}

func deleteRun(runs []Run, id string) *Run {
	for i := range runs {
		if id != "" && runs[i].Template == dispatch.TemplateDelete && runs[i].RequestID == id {
			return &runs[i]
		}
	}
	return nil
}

// PurgeActive reports that a run deletes the data of the mirror, or was started and has no Workflow yet. The runs are
// read live. The controller saves an attempt in the status before it starts a run, so a caller that writes m with an
// optimistic lock after this cannot miss one.
func PurgeActive(ctx context.Context, live client.Reader, workflowNamespace string, m *smv1.StorageMirror, now time.Time) (bool, error) {
	if m.DeletionTimestamp.IsZero() || m.Spec.DeletionPolicy != smv1.DeletionPolicyDelete {
		return false, nil
	}
	runs, err := ListRuns(ctx, live, workflowNamespace, m.Name)
	if err != nil {
		return false, err
	}
	for _, run := range runs {
		if run.Template == dispatch.TemplateDelete && run.Active() {
			return true, nil
		}
	}
	st := ComputeStatus(m, runs, nil, smv1.RetentionSpec{}, now)
	id := m.Annotations[smv1.AnnotationDeleteRequestID]
	return id != "" && st.Dispatch != nil && st.Dispatch.RequestID == id && awaitsRun(m, &st, now), nil
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// writeStatus replaces the status of the version that was read; it returns a conflict when the mirror has changed since,
// so it cannot undo a request the API recorded in the meantime.
func (r *MirrorReconciler) writeStatus(ctx context.Context, m *smv1.StorageMirror, st smv1.StorageMirrorStatus) error {
	st.ObservedGeneration = m.Generation
	if !statusChanged(m.Status, st, r.now()) {
		return nil
	}
	m.Status = *st.DeepCopy()
	return r.Status().Update(ctx, m)
}

// statusChanged skips progress-only writes more often than statusWriteEvery.
func statusChanged(old, new smv1.StorageMirrorStatus, now time.Time) bool {
	o, n := old.DeepCopy(), new.DeepCopy()
	op, np := progressOf(o), progressOf(n)
	if o.CurrentRun != nil {
		o.CurrentRun.Progress = nil
	}
	if n.CurrentRun != nil {
		n.CurrentRun.Progress = nil
	}
	if !apiequality.Semantic.DeepEqual(stripTimes(o), stripTimes(n)) {
		return true
	}
	if (op == nil) != (np == nil) {
		return true
	}
	if op == nil {
		return false
	}
	if op.State != np.State || op.Phase != np.Phase || op.Attempt != np.Attempt {
		return true
	}
	if op.UpdatedAt == nil || np.UpdatedAt == nil {
		return op.UpdatedAt != np.UpdatedAt
	}
	return np.UpdatedAt.Sub(op.UpdatedAt.Time) >= statusWriteEvery || now.Sub(op.UpdatedAt.Time) >= statusWriteEvery && np.UpdatedAt.After(op.UpdatedAt.Time)
}

func progressOf(s *smv1.StorageMirrorStatus) *smv1.Progress {
	if s.CurrentRun == nil {
		return nil
	}
	return s.CurrentRun.Progress
}

func stripTimes(s *smv1.StorageMirrorStatus) *smv1.StorageMirrorStatus {
	for i := range s.Conditions {
		s.Conditions[i].LastTransitionTime = metav1.Time{}
	}
	return s
}

func setCondition(st *smv1.StorageMirrorStatus, t string, status metav1.ConditionStatus, reason, msg string, gen int64) {
	meta.SetStatusCondition(&st.Conditions, metav1.Condition{Type: t, Status: status, Reason: reason, Message: truncate(msg, 512), ObservedGeneration: gen})
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
