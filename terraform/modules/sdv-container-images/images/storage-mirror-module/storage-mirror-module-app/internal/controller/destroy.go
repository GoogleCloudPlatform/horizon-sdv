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
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/util/retry"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/catalog"
	"storage-mirror-module/internal/dispatch"
	"storage-mirror-module/internal/volume"
)

// A volume destroy is a loop over destroySteps. Every pass starts at the first step and looks at the live objects, so a pass
// after a failure or a restart goes on where the last one ended. AnnotationDestroyInProgress and AnnotationVolumeDestroyed are
// the only durable state: at most one of them is set, and AlignDestroyStatus derives phase and conditions from them. The API
// confirms a destroy and runs the first pass; the ConfigReconciler runs the others. A DestroyRefusal pauses the destroy until
// its cause is gone.

const (
	// AnnotationDestroyInProgress is set by a confirmed destroy before anything is deleted. The write that removes it sets
	// AnnotationVolumeDestroyed.
	AnnotationDestroyInProgress = "storagemirror.horizon-sdv.io/volume-destroy-in-progress"
	// AnnotationDestroyInstance is the name of the instance that was confirmed. Without it, or when the config names another
	// instance, AnnotationDestroyInProgress alone deletes nothing.
	AnnotationDestroyInstance = "storagemirror.horizon-sdv.io/volume-destroy-instance"
	// AnnotationDestroyRequestedBy records who confirmed the destroy that is in progress.
	AnnotationDestroyRequestedBy = "storagemirror.horizon-sdv.io/volume-destroy-requested-by"

	conditionDestroying    = "VolumeDestroying"
	conditionDestroyFailed = "VolumeDestroyFailed"

	stepStopRuns       = "StoppingRuns"
	stepDeleteClaims   = "DeletingClaims"
	stepDeleteVolumes  = "DeletingVolumes"
	stepReleaseMirrors = "ReleasingMirrors"
	stepSetPolicy      = "SettingDeletionPolicy"
	stepDeleteInstance = "DeletingInstance"
	// reasonDestroyNotAllowed pauses a destroy whose Git key was taken back.
	reasonDestroyNotAllowed = "DestroyNotAllowed"
	// reasonDestroyNotConfirmed pauses a destroy that was not confirmed for the instance of the config.
	reasonDestroyNotConfirmed = "DestroyNotConfirmed"
	// RefusedOtherInstance and RefusedInUse are the refusals of CheckDestroy.
	RefusedOtherInstance = "OtherInstance"
	RefusedInUse         = "InstanceInUse"

	phaseDestroying = "Destroying"
	phaseDestroyed  = "Destroyed"

	// destroyPoll: claims and PVs are not watched, so a waiting destroy looks again.
	destroyPoll  = 5 * time.Second
	destroyRetry = 30 * time.Second
	// destroyedPoll: a Workflow whose event was sent before the destroy can still appear and is stopped then.
	destroyedPoll = time.Minute
	// destroyLockWait: a reconcile in progress holds the lock for up to 25 s while it calls the events webhook.
	destroyLockWait    = 5 * time.Second
	destroyStatusWrite = 5 * time.Second
)

var (
	// errDestroyStarted ends a reconcile that would provision a volume whose destroy was confirmed in the meantime.
	errDestroyStarted = errors.New("a volume destroy has started")
	// errDestroyEnded ends a pass whose config was replaced, as by a disable and enable of the module.
	errDestroyEnded        = errors.New("the volume destroy is no longer in progress")
	errDestroyNotAllowed   = &DestroyRefusal{reasonDestroyNotAllowed, PublicMessage(conditionDestroyFailed, reasonDestroyNotAllowed)}
	errDestroyNotConfirmed = &DestroyRefusal{reasonDestroyNotConfirmed, PublicMessage(conditionDestroyFailed, reasonDestroyNotConfirmed)}
)

type destroyStep struct {
	name string
	// run does what is left of the step and names the objects it waits for.
	run func(*ConfigReconciler, context.Context, *smv1.StorageMirrorConfig) ([]string, error)
}

// destroySteps in order. The data is kept until the last one.
var destroySteps = []destroyStep{
	{stepStopRuns, (*ConfigReconciler).stopRuns},
	{stepDeleteClaims, (*ConfigReconciler).deleteClaims},
	{stepDeleteVolumes, (*ConfigReconciler).deleteVolumes},
	{stepReleaseMirrors, (*ConfigReconciler).releaseMirrors},
	{stepSetPolicy, (*ConfigReconciler).setDeletionPolicy},
	{stepDeleteInstance, (*ConfigReconciler).deleteInstance},
}

// DestroyProgress tells how far a destroy has come. Remaining names the objects that Step waits for.
type DestroyProgress struct {
	Done      bool
	Step      string
	Remaining []string
}

// DestroyError is the failure of one step. Err has the raw text and is not for API clients.
type DestroyError struct {
	Step string
	Err  error
}

func (e *DestroyError) Error() string { return e.Step + ": " + e.Err.Error() }

func (e *DestroyError) Unwrap() error { return e.Err }

// Refusal returns why the destroy is paused, or nil for a failure.
func (e *DestroyError) Refusal() *DestroyRefusal {
	var refusal *DestroyRefusal
	errors.As(e.Err, &refusal)
	return refusal
}

// Public returns the text for API clients.
func (e *DestroyError) Public() string {
	if refusal := e.Refusal(); refusal != nil {
		return refusal.Detail
	}
	return PublicMessage(conditionDestroyFailed, e.Step)
}

// DestroyRefusal is why a volume must not be destroyed. Detail is for API clients.
type DestroyRefusal struct {
	Reason string
	Detail string
}

func (d *DestroyRefusal) Error() string { return d.Detail }

// NotAllowed reports a destroy that waits for spec.volume.allowDestroy.
func (d *DestroyRefusal) NotAllowed() bool { return d.Reason == reasonDestroyNotAllowed }

// VolumeDestroying reports a destroy that has not finished.
func VolumeDestroying(cfg *smv1.StorageMirrorConfig) bool {
	return cfg.Annotations[AnnotationDestroyInProgress] == "true"
}

// DestroyConfirmed reports a destroy that was confirmed for the instance that the config names now.
func DestroyConfirmed(cfg *smv1.StorageMirrorConfig) bool {
	return VolumeDestroying(cfg) && cfg.Annotations[AnnotationDestroyInstance] == volume.InstanceID(cfg.Spec.Volume)
}

// VolumeDestroyed reports a volume that was destroyed through the API and not recreated since.
func VolumeDestroyed(cfg *smv1.StorageMirrorConfig) bool {
	return cfg.Annotations[AnnotationVolumeDestroyed] == "true" && !VolumeDestroying(cfg)
}

// VolumeRefusal tells why no run may use the volume, or returns "".
func VolumeRefusal(cfg *smv1.StorageMirrorConfig) string {
	switch {
	case VolumeDestroying(cfg):
		return "the volume is being destroyed"
	case VolumeDestroyed(cfg):
		return "the volume is destroyed; recreate it first"
	}
	return ""
}

// StartDestroy records a destroy that was confirmed for the instance of cfg, bound to the version of the config that was checked.
func StartDestroy(ctx context.Context, c client.Client, cfg *smv1.StorageMirrorConfig, by string) error {
	patch := client.MergeFromWithOptions(cfg.DeepCopy(), client.MergeFromWithOptimisticLock{})
	if cfg.Annotations == nil {
		cfg.Annotations = map[string]string{}
	}
	delete(cfg.Annotations, AnnotationVolumeDestroyed)
	cfg.Annotations[AnnotationDestroyInProgress] = "true"
	cfg.Annotations[AnnotationDestroyInstance] = volume.InstanceID(cfg.Spec.Volume)
	cfg.Annotations[AnnotationDestroyRequestedBy] = by
	return c.Patch(ctx, cfg, patch)
}

// AlignDestroyStatus brings phase and conditions in step with the annotations. It is applied to every status that is written
// or shown, so a status from before the last change of the annotations does not contradict them.
func AlignDestroyStatus(cfg *smv1.StorageMirrorConfig, st *smv1.StorageMirrorConfigStatus) {
	if VolumeRefusal(cfg) == "" {
		meta.RemoveStatusCondition(&st.Conditions, conditionDestroying)
		meta.RemoveStatusCondition(&st.Conditions, conditionDestroyFailed)
		if st.Volume.Phase == phaseDestroying || st.Volume.Phase == phaseDestroyed {
			st.Volume.Phase = "Provisioning"
			SetConfigCondition(st, "VolumeReady", metav1.ConditionFalse, "Provisioning", cfg.Generation)
		}
		return
	}
	// Nothing that was observed on the old volume holds any more, and a recreated one gets its volume-init at once.
	st.VolumeInitRequestID, st.VolumeInitRequestedAt = "", nil
	for _, t := range []string{"ConsumersReady", "ResizeAccepted", "VolumeInitialized"} {
		meta.RemoveStatusCondition(&st.Conditions, t)
	}
	if VolumeDestroying(cfg) {
		st.Volume.Phase = phaseDestroying
		SetConfigCondition(st, "VolumeReady", metav1.ConditionFalse, "Destroying", cfg.Generation)
		if meta.FindStatusCondition(st.Conditions, conditionDestroying) == nil {
			setDestroyStep(st, stepStopRuns, false, cfg.Generation)
		}
		return
	}
	st.Volume = smv1.VolumeStatus{Phase: phaseDestroyed}
	SetConfigCondition(st, "VolumeReady", metav1.ConditionFalse, "Destroyed", cfg.Generation)
	meta.RemoveStatusCondition(&st.Conditions, conditionDestroying)
	meta.RemoveStatusCondition(&st.Conditions, conditionDestroyFailed)
}

// setDestroyStep shows the step a destroy is at. VolumeDestroyFailed exists only while the last attempt has failed.
func setDestroyStep(st *smv1.StorageMirrorConfigStatus, step string, failed bool, gen int64) {
	const yes = metav1.ConditionTrue
	switch step {
	case stepStopRuns:
		SetConfigCondition(st, conditionDestroying, yes, stepStopRuns, gen)
		SetConfigCondition(st, conditionDestroyFailed, yes, stepStopRuns, gen)
	case stepDeleteClaims:
		SetConfigCondition(st, conditionDestroying, yes, stepDeleteClaims, gen)
		SetConfigCondition(st, conditionDestroyFailed, yes, stepDeleteClaims, gen)
	case stepDeleteVolumes:
		SetConfigCondition(st, conditionDestroying, yes, stepDeleteVolumes, gen)
		SetConfigCondition(st, conditionDestroyFailed, yes, stepDeleteVolumes, gen)
	case stepReleaseMirrors:
		SetConfigCondition(st, conditionDestroying, yes, stepReleaseMirrors, gen)
		SetConfigCondition(st, conditionDestroyFailed, yes, stepReleaseMirrors, gen)
	case stepSetPolicy:
		SetConfigCondition(st, conditionDestroying, yes, stepSetPolicy, gen)
		SetConfigCondition(st, conditionDestroyFailed, yes, stepSetPolicy, gen)
	case stepDeleteInstance:
		SetConfigCondition(st, conditionDestroying, yes, stepDeleteInstance, gen)
		SetConfigCondition(st, conditionDestroyFailed, yes, stepDeleteInstance, gen)
	}
	if !failed {
		meta.RemoveStatusCondition(&st.Conditions, conditionDestroyFailed)
	}
}

// lockVolume keeps a reconcile, which creates the objects of the volume, and a destroy pass apart.
func (r *ConfigReconciler) lockVolume(ctx context.Context) (func(), error) {
	r.volumeLockOnce.Do(func() { r.volumeLock = make(chan struct{}, 1) })
	select {
	case r.volumeLock <- struct{}{}:
		return func() { <-r.volumeLock }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// mayProvision is asked before every write that creates or changes the volume. The lock does not cover the API of another
// controller pod during a rollout.
func (r *ConfigReconciler) mayProvision(ctx context.Context) error {
	var cfg smv1.StorageMirrorConfig
	if err := r.live().Get(ctx, client.ObjectKey{Namespace: r.Namespace, Name: smv1.ConfigName}, &cfg); err != nil {
		return err
	}
	if VolumeRefusal(&cfg) != "" {
		return errDestroyStarted
	}
	return nil
}

// ContinueDestroy runs one pass of a destroy that StartDestroy has recorded. When a reconcile keeps the lock, it leaves the
// pass to the reconciler.
func (r *ConfigReconciler) ContinueDestroy(ctx context.Context) (DestroyProgress, error) {
	lockCtx, cancel := context.WithTimeout(ctx, destroyLockWait)
	defer cancel()
	unlock, err := r.lockVolume(lockCtx)
	if err != nil {
		return DestroyProgress{Step: stepStopRuns}, nil
	}
	defer unlock()
	var cfg smv1.StorageMirrorConfig
	if err := r.live().Get(ctx, client.ObjectKey{Namespace: r.Namespace, Name: smv1.ConfigName}, &cfg); err != nil {
		return DestroyProgress{}, &DestroyError{Step: stepStopRuns, Err: err}
	}
	if !VolumeDestroying(&cfg) {
		return DestroyProgress{Done: true}, nil
	}
	st := *cfg.Status.DeepCopy()
	return r.destroyPass(ctx, &cfg, &st)
}

// reconcileDestroy is the part of Reconcile for a volume that is being destroyed. It holds the lock.
func (r *ConfigReconciler) reconcileDestroy(ctx context.Context, cfg *smv1.StorageMirrorConfig, st *smv1.StorageMirrorConfigStatus) ctrl.Result {
	p, err := r.destroyPass(ctx, cfg, st)
	switch {
	case err != nil:
		return ctrl.Result{RequeueAfter: destroyRetry}
	case p.Done:
		return ctrl.Result{RequeueAfter: destroyedPoll}
	}
	return ctrl.Result{RequeueAfter: destroyPoll}
}

// destroyPass goes through the steps until one fails or has to wait. A step is shown before it starts; steps that an earlier
// pass has finished are checked again without showing them.
func (r *ConfigReconciler) destroyPass(ctx context.Context, cfg *smv1.StorageMirrorConfig, st *smv1.StorageMirrorConfigStatus) (DestroyProgress, error) {
	AlignDestroyStatus(cfg, st)
	shown := 0
	if c := meta.FindStatusCondition(st.Conditions, conditionDestroying); c != nil {
		for i, s := range destroySteps {
			if s.name == c.Reason {
				shown = i
			}
		}
	}
	for i, s := range destroySteps {
		// A change in Git takes effect at the next step.
		if err := r.readConfirmed(ctx, cfg); err != nil {
			return DestroyProgress{}, r.destroyFailed(ctx, cfg, st, destroySteps[max(i, shown)].name, err)
		}
		if i > shown {
			setDestroyStep(st, s.name, false, cfg.Generation)
			r.showDestroy(ctx, cfg, st)
		}
		left, err := s.run(r, ctx, cfg)
		if err != nil {
			return DestroyProgress{}, r.destroyFailed(ctx, cfg, st, s.name, err)
		}
		if len(left) > 0 {
			return r.destroyWaits(ctx, cfg, st, s.name, left), nil
		}
	}
	left, err := VolumeRemains(ctx, r.live(), cfg)
	if err == nil && len(left) == 0 {
		err = r.finishDestroy(ctx, cfg)
	}
	if err != nil {
		return DestroyProgress{}, r.destroyFailed(ctx, cfg, st, stepDeleteInstance, err)
	}
	if len(left) > 0 {
		// Created again during this pass; the next one deletes it.
		return r.destroyWaits(ctx, cfg, st, stepDeleteInstance, left), nil
	}
	AlignDestroyStatus(cfg, st)
	r.showDestroy(ctx, cfg, st)
	log.FromContext(ctx).Info("storage-mirror volume destroyed", "instance", volume.InstanceID(cfg.Spec.Volume))
	return DestroyProgress{Done: true}, nil
}

// readConfirmed reads the config live into cfg and fails unless it still has a destroy that was confirmed for its instance.
func (r *ConfigReconciler) readConfirmed(ctx context.Context, cfg *smv1.StorageMirrorConfig) error {
	var cur smv1.StorageMirrorConfig
	if err := r.live().Get(ctx, client.ObjectKeyFromObject(cfg), &cur); err != nil {
		return err
	}
	if !VolumeDestroying(&cur) {
		return errDestroyEnded
	}
	*cfg = cur
	if !DestroyConfirmed(cfg) {
		return errDestroyNotConfirmed
	}
	return nil
}

func (r *ConfigReconciler) destroyWaits(ctx context.Context, cfg *smv1.StorageMirrorConfig, st *smv1.StorageMirrorConfigStatus, step string, left []string) DestroyProgress {
	setDestroyStep(st, step, false, cfg.Generation)
	r.showDestroy(ctx, cfg, st)
	return DestroyProgress{Step: step, Remaining: left}
}

func (r *ConfigReconciler) destroyFailed(ctx context.Context, cfg *smv1.StorageMirrorConfig, st *smv1.StorageMirrorConfigStatus, step string, err error) error {
	failed := &DestroyError{Step: step, Err: err}
	setDestroyStep(st, step, true, cfg.Generation)
	if refusal := failed.Refusal(); refusal != nil {
		switch refusal.Reason {
		case reasonDestroyNotAllowed:
			SetConfigCondition(st, conditionDestroyFailed, metav1.ConditionTrue, reasonDestroyNotAllowed, cfg.Generation)
		case reasonDestroyNotConfirmed:
			SetConfigCondition(st, conditionDestroyFailed, metav1.ConditionTrue, reasonDestroyNotConfirmed, cfg.Generation)
		case RefusedInUse:
			SetConfigCondition(st, conditionDestroyFailed, metav1.ConditionTrue, RefusedInUse, cfg.Generation)
		case RefusedOtherInstance:
			SetConfigCondition(st, conditionDestroyFailed, metav1.ConditionTrue, RefusedOtherInstance, cfg.Generation)
		}
		if err := r.keepInstance(ctx); err != nil {
			log.FromContext(ctx).Error(err, "deletion policy of the FilestoreInstance not set back")
		}
	}
	r.report(ctx, cfg, st, conditionDestroyFailed, failed.Error())
	r.showDestroy(ctx, cfg, st)
	return failed
}

// showDestroy writes the status, also when the time of the pass is used up. A failure is not one of the destroy: the
// annotations decide, and the next pass writes the status again.
func (r *ConfigReconciler) showDestroy(ctx context.Context, cfg *smv1.StorageMirrorConfig, st *smv1.StorageMirrorConfigStatus) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), destroyStatusWrite)
	defer cancel()
	if err := r.writeStatus(ctx, cfg, *st.DeepCopy()); err != nil {
		log.FromContext(ctx).Error(err, "status of the volume destroy not written")
	}
}

// finishDestroy replaces the in-progress annotation by the destroyed one in a single write.
func (r *ConfigReconciler) finishDestroy(ctx context.Context, cfg *smv1.StorageMirrorConfig) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var cur smv1.StorageMirrorConfig
		if err := r.live().Get(ctx, client.ObjectKeyFromObject(cfg), &cur); err != nil {
			return err
		}
		if VolumeDestroying(&cur) {
			patch := client.MergeFromWithOptions(cur.DeepCopy(), client.MergeFromWithOptimisticLock{})
			delete(cur.Annotations, AnnotationDestroyInProgress)
			delete(cur.Annotations, AnnotationDestroyInstance)
			delete(cur.Annotations, AnnotationDestroyRequestedBy)
			cur.Annotations[AnnotationVolumeDestroyed] = "true"
			if err := r.Patch(ctx, &cur, patch); err != nil {
				return err
			}
		}
		*cfg = cur
		return nil
	})
}

// remove deletes the object that was read, not a later one with its name. An object that is being deleted is left alone.
func (r *ConfigReconciler) remove(ctx context.Context, cfg *smv1.StorageMirrorConfig, o client.Object) error {
	if !o.GetDeletionTimestamp().IsZero() {
		return nil
	}
	if !cfg.Spec.Volume.AllowDestroy {
		return errDestroyNotAllowed
	}
	uid := o.GetUID()
	err := r.Delete(ctx, o, client.Preconditions{UID: &uid})
	if apierrors.IsNotFound(err) || apierrors.IsConflict(err) {
		return nil
	}
	return err
}

// stopRuns asks Argo to stop the runs of the module, as a cancel does, so that their pods release the claims. It does not
// wait: the claims stay until the pods are gone, and a run that appears later is stopped by the next pass.
func (r *ConfigReconciler) stopRuns(ctx context.Context, _ *smv1.StorageMirrorConfig) ([]string, error) {
	active, err := activeWorkflows(ctx, r.live(), r.WorkflowNamespace)
	if err != nil {
		return nil, err
	}
	for i := range active {
		wf := &active[i]
		if s, _, _ := unstructured.NestedString(wf.Object, "spec", "shutdown"); s != "" {
			continue
		}
		stop := client.RawPatch("application/merge-patch+json", []byte(`{"spec":{"shutdown":"Stop"}}`))
		if err := r.Patch(ctx, wf, stop); client.IgnoreNotFound(err) != nil {
			return nil, fmt.Errorf("stop workflow %s: %w", wf.GetName(), err)
		}
		log.FromContext(ctx).Info("run stopped by the volume destroy", "workflow", wf.GetName())
	}
	return nil, nil
}

func (r *ConfigReconciler) deleteClaims(ctx context.Context, cfg *smv1.StorageMirrorConfig) ([]string, error) {
	list := func() ([]corev1.PersistentVolumeClaim, error) {
		pvs, err := ownVolumes(ctx, r.live(), cfg)
		if err != nil {
			return nil, err
		}
		return ownClaims(ctx, r.live(), cfg, pvs)
	}
	claims, err := list()
	if err != nil {
		return nil, err
	}
	for i := range claims {
		if err := r.remove(ctx, cfg, &claims[i]); err != nil {
			return nil, fmt.Errorf("delete claim %s/%s: %w", claims[i].Namespace, claims[i].Name, err)
		}
	}
	if len(claims) == 0 {
		return nil, nil
	}
	claims, err = list()
	return claimNames(claims), err
}

func (r *ConfigReconciler) deleteVolumes(ctx context.Context, cfg *smv1.StorageMirrorConfig) ([]string, error) {
	pvs, err := ownVolumes(ctx, r.live(), cfg)
	if err != nil {
		return nil, err
	}
	for i := range pvs {
		if err := r.remove(ctx, cfg, &pvs[i]); err != nil {
			return nil, fmt.Errorf("delete PersistentVolume %s: %w", pvs[i].Name, err)
		}
	}
	if len(pvs) == 0 {
		return nil, nil
	}
	pvs, err = ownVolumes(ctx, r.live(), cfg)
	return volumeNames(pvs), err
}

// releaseMirrors lets every mirror go without a delete run (Retain), also one whose purge hangs, and drops the catalog
// snapshot: both describe the share that the next steps delete, and a recreated volume starts from volume-init.
func (r *ConfigReconciler) releaseMirrors(ctx context.Context, cfg *smv1.StorageMirrorConfig) ([]string, error) {
	var mirrors smv1.StorageMirrorList
	if err := r.live().List(ctx, &mirrors, client.InNamespace(r.Namespace)); err != nil {
		return nil, err
	}
	by := firstNonEmpty(cfg.Annotations[AnnotationDestroyRequestedBy], dispatch.ControllerUser)
	for i := range mirrors.Items {
		m := &mirrors.Items[i]
		if !cfg.Spec.Volume.AllowDestroy {
			return nil, errDestroyNotAllowed
		}
		if m.Spec.DeletionPolicy != smv1.DeletionPolicyRetain || m.DeletionTimestamp.IsZero() {
			patch := client.MergeFrom(m.DeepCopy())
			m.Spec.DeletionPolicy = smv1.DeletionPolicyRetain
			if m.Annotations == nil {
				m.Annotations = map[string]string{}
			}
			m.Annotations[smv1.AnnotationDeleteRequestedBy] = by
			if err := r.Patch(ctx, m, patch); client.IgnoreNotFound(err) != nil {
				return nil, fmt.Errorf("release mirror %s: %w", m.Name, err)
			}
		}
		if err := r.remove(ctx, cfg, m); err != nil {
			return nil, fmt.Errorf("release mirror %s: %w", m.Name, err)
		}
	}
	var cm corev1.ConfigMap
	if err := r.live().Get(ctx, client.ObjectKey{Namespace: r.Namespace, Name: catalog.ConfigMapName}, &cm); err != nil {
		return nil, client.IgnoreNotFound(err)
	}
	if err := r.remove(ctx, cfg, &cm); err != nil {
		return nil, fmt.Errorf("delete the catalog snapshot: %w", err)
	}
	return nil, nil
}

// setDeletionPolicy makes Config Connector delete the instance in Google Cloud with the object. This and deleteInstance are the
// only places that do so.
func (r *ConfigReconciler) setDeletionPolicy(ctx context.Context, cfg *smv1.StorageMirrorConfig) ([]string, error) {
	return nil, retry.RetryOnConflict(retry.DefaultRetry, func() error {
		inst, err := filestoreInstance(ctx, r.live(), r.Namespace)
		if err != nil || inst == nil {
			return err
		}
		if err := r.mayDeleteInstance(ctx, cfg); err != nil {
			if !inst.GetDeletionTimestamp().IsZero() {
				// The delete cannot be called back.
				return nil
			}
			return err
		}
		return r.writePolicy(ctx, inst, volume.DeletionPolicyDelete)
	})
}

// keepInstance sets the deletion policy of a paused destroy back, unless the instance is being deleted already.
func (r *ConfigReconciler) keepInstance(ctx context.Context) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		inst, err := filestoreInstance(ctx, r.live(), r.Namespace)
		if err != nil || inst == nil || !inst.GetDeletionTimestamp().IsZero() {
			return err
		}
		return r.writePolicy(ctx, inst, volume.DeletionPolicyAbandon)
	})
}

func (r *ConfigReconciler) writePolicy(ctx context.Context, inst *unstructured.Unstructured, policy string) error {
	ann := inst.GetAnnotations()
	if ann[volume.AnnotationDeletionPolicy] == policy {
		return nil
	}
	if ann == nil {
		ann = map[string]string{}
	}
	ann[volume.AnnotationDeletionPolicy] = policy
	inst.SetAnnotations(ann)
	return r.Update(ctx, inst)
}

// mayDeleteInstance repeats the checks of a new destroy on live data, except the one for active runs. It is asked right before
// each of the two writes that delete the instance in Google Cloud: the steps before them can take hours.
func (r *ConfigReconciler) mayDeleteInstance(ctx context.Context, cfg *smv1.StorageMirrorConfig) error {
	if err := r.readConfirmed(ctx, cfg); err != nil {
		return err
	}
	if !cfg.Spec.Volume.AllowDestroy {
		return errDestroyNotAllowed
	}
	refusal, err := CheckDestroy(ctx, r.live(), cfg)
	if err != nil {
		return err
	}
	if refusal != nil {
		return refusal
	}
	return nil
}

func (r *ConfigReconciler) deleteInstance(ctx context.Context, cfg *smv1.StorageMirrorConfig) ([]string, error) {
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		inst, err := filestoreInstance(ctx, r.live(), r.Namespace)
		if err != nil || inst == nil {
			return err
		}
		if !inst.GetDeletionTimestamp().IsZero() {
			if reason, msg := volume.InstanceNotReady(inst); reason == "DeleteFailed" {
				return fmt.Errorf("Config Connector could not delete the Filestore instance (it tries again): %s", msg)
			}
			return nil
		}
		if err := r.mayDeleteInstance(ctx, cfg); err != nil {
			return err
		}
		if inst.GetAnnotations()[volume.AnnotationDeletionPolicy] != volume.DeletionPolicyDelete {
			return errors.New("the deletion policy of the FilestoreInstance was changed")
		}
		// The version too: with another policy the instance would stay in Google Cloud without an object.
		uid, version := inst.GetUID(), inst.GetResourceVersion()
		return client.IgnoreNotFound(r.Delete(ctx, inst, client.Preconditions{UID: &uid, ResourceVersion: &version}))
	})
	if err != nil {
		return nil, err
	}
	inst, err := filestoreInstance(ctx, r.live(), r.Namespace)
	if err != nil || inst == nil {
		return nil, err
	}
	return []string{"FilestoreInstance " + inst.GetName()}, nil
}

// filestoreInstance returns nil when there is no such object, also without the Config Connector kind (end-to-end harness).
func filestoreInstance(ctx context.Context, live client.Reader, namespace string) (*unstructured.Unstructured, error) {
	inst := &unstructured.Unstructured{}
	inst.SetGroupVersionKind(volume.FilestoreGVK)
	err := live.Get(ctx, client.ObjectKey{Namespace: namespace, Name: volume.FilestoreInstanceName}, inst)
	if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return inst, nil
}

// checkInstance compares the instance of the object with the one that the caller has confirmed. They differ when
// existingInstance was set after the object was created.
func checkInstance(inst *unstructured.Unstructured, cfg *smv1.StorageMirrorConfig) error {
	have, _, _ := unstructured.NestedString(inst.Object, "spec", "resourceID")
	if have == "" {
		have = inst.GetName()
	}
	if want := volume.InstanceID(cfg.Spec.Volume); have != want {
		return fmt.Errorf("the FilestoreInstance stands for the instance %s, not for %s", have, want)
	}
	return nil
}

// CheckDestroy looks for a reason against the delete of the instance that no parameter overrides. Without a FilestoreInstance, or
// when it is being deleted already, there is nothing left to protect.
func CheckDestroy(ctx context.Context, live client.Reader, cfg *smv1.StorageMirrorConfig) (*DestroyRefusal, error) {
	inst, err := filestoreInstance(ctx, live, cfg.Namespace)
	if err != nil {
		return nil, err
	}
	if inst == nil || !inst.GetDeletionTimestamp().IsZero() {
		return nil, nil
	}
	if err := checkInstance(inst, cfg); err != nil {
		return &DestroyRefusal{RefusedOtherInstance, err.Error() + "; correct mirror.volume in Git"}, nil
	}
	ips := volume.InstanceIPs(inst)
	if len(ips) == 0 && cfg.Status.Volume.IP != "" {
		ips = []string{cfg.Status.Volume.IP}
	}
	// An adopted instance can still serve the volume it was created for.
	var pvs corev1.PersistentVolumeList
	if err := live.List(ctx, &pvs); err != nil {
		return nil, err
	}
	var others []string
	for i := range pvs.Items {
		pv := &pvs.Items[i]
		if pv.Labels[smv1.LabelModule] == smv1.ModuleName {
			continue
		}
		if volume.InstanceOf(pv) == volume.InstanceID(cfg.Spec.Volume) || volume.UsesAddress(pv, ips) {
			others = append(others, pv.Name)
		}
	}
	if len(others) > 0 {
		return &DestroyRefusal{RefusedInUse, fmt.Sprintf("PersistentVolumes that do not belong to the module use the instance: %s; remove them first", shortList(others))}, nil
	}
	return nil, nil
}

// ActiveRun is a run, or a request for one, that a destroy would interrupt.
type ActiveRun struct {
	Mirror    string `json:"mirror,omitempty"`
	RunID     string `json:"runId,omitempty"`
	RequestID string `json:"requestId,omitempty"`
}

func (a ActiveRun) String() string {
	switch {
	case a.RunID == "":
		return a.Mirror + " (requested)"
	case a.Mirror == "":
		return a.RunID
	}
	return a.Mirror + " (" + a.RunID + ")"
}

// ActiveRuns lists the active and requested runs of all mirrors and the other unfinished Workflows of the module.
func ActiveRuns(ctx context.Context, live client.Reader, namespace, workflowNamespace string) ([]ActiveRun, error) {
	var mirrors smv1.StorageMirrorList
	if err := live.List(ctx, &mirrors, client.InNamespace(namespace)); err != nil {
		return nil, err
	}
	workflows, err := activeWorkflows(ctx, live, workflowNamespace)
	if err != nil {
		return nil, err
	}
	var out []ActiveRun
	seen := map[string]bool{}
	for i := range mirrors.Items {
		m := &mirrors.Items[i]
		if run := m.Status.CurrentRun; run != nil {
			seen[run.WorkflowName] = true
			out = append(out, ActiveRun{Mirror: m.Name, RunID: run.WorkflowName, RequestID: run.RequestID})
		} else if id := PendingRequest(m); id != "" {
			out = append(out, ActiveRun{Mirror: m.Name, RequestID: id})
		}
	}
	for i := range workflows {
		if run := RunFromWorkflow(&workflows[i]); !seen[run.Name] {
			out = append(out, ActiveRun{Mirror: run.Mirror, RunID: run.Name, RequestID: run.RequestID})
		}
	}
	return out, nil
}

// activeWorkflows returns the Workflows of the module that have not finished.
func activeWorkflows(ctx context.Context, live client.Reader, namespace string) ([]unstructured.Unstructured, error) {
	var list unstructured.UnstructuredList
	list.SetGroupVersionKind(schema.GroupVersionKind{Group: WorkflowGVK.Group, Version: WorkflowGVK.Version, Kind: "WorkflowList"})
	if err := live.List(ctx, &list, client.InNamespace(namespace), client.MatchingLabels{smv1.LabelModule: smv1.ModuleName}); err != nil {
		return nil, err
	}
	var out []unstructured.Unstructured
	for i := range list.Items {
		if RunFromWorkflow(&list.Items[i]).Active() {
			out = append(out, list.Items[i])
		}
	}
	return out, nil
}
