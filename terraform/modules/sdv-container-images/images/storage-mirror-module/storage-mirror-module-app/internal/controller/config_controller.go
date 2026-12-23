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
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"k8s.io/client-go/util/retry"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/catalog"
	"storage-mirror-module/internal/dispatch"
	"storage-mirror-module/internal/volume"
)

// AnnotationVolumeDestroyed stops the controller from recreating a volume destroyed through the API.
const AnnotationVolumeDestroyed = "storagemirror.horizon-sdv.io/volume-destroyed"

const (
	// volumeInitLost: a dispatch whose Workflow has not appeared by then was dropped (for example the webhook
	// accepted it before the Sensor subscribed to the event bus, as happens right after install) and is sent again.
	volumeInitLost = 2 * time.Minute
	// volumeInitRetry: back-off after a volume-init run that started but did not report the catalog.
	volumeInitRetry = 15 * time.Minute
)

// Usage is the volume usage reported by mirror-agent (statfs on the share).
type Usage struct {
	CapacityBytes  int64 `json:"capacityBytes"`
	UsedBytes      int64 `json:"usedBytes"`
	AvailableBytes int64 `json:"availableBytes"`
}

// ConfigReconciler reconciles StorageMirrorConfig/default into the Filestore instance and consumer claims.
type ConfigReconciler struct {
	client.Client
	// APIReader reads from the API server. The volume objects are read with it: after a destroy the cache can still show
	// the old ones.
	APIReader         client.Reader
	Namespace         string
	WorkflowNamespace string
	ProjectID         string
	Dispatcher        Dispatcher
	Events            chan event.GenericEvent
	Now               func() time.Time
	// Recorder writes the Events with the raw text of problems (report).
	Recorder events.EventRecorder
	// TestNFS replaces Filestore with a plain NFS export (kind end-to-end harness only).
	TestNFS *volume.TestNFS

	// volumeLock is held by a reconcile and by a destroy pass (lockVolume).
	volumeLock     chan struct{}
	volumeLockOnce sync.Once

	reportMu sync.Mutex
	reported map[string]reportedProblem
}

func (r *ConfigReconciler) live() client.Reader {
	if r.APIReader != nil {
		return r.APIReader
	}
	return r.Client
}

func (r *ConfigReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// SetupWithManager watches the config, the Filestore instance, volume-init Workflows and API events.
func (r *ConfigReconciler) SetupWithManager(mgr ctrl.Manager) error {
	fs := &unstructured.Unstructured{}
	fs.SetGroupVersionKind(volume.FilestoreGVK)
	wf := &unstructured.Unstructured{}
	wf.SetGroupVersionKind(WorkflowGVK)
	toConfig := handler.EnqueueRequestsFromMapFunc(func(context.Context, client.Object) []reconcile.Request {
		return []reconcile.Request{{NamespacedName: client.ObjectKey{Namespace: r.Namespace, Name: smv1.ConfigName}}}
	})
	volumeInit := predicate.NewPredicateFuncs(func(o client.Object) bool {
		return o.GetLabels()[smv1.LabelModule] == smv1.ModuleName && o.GetLabels()[smv1.LabelMirror] == ""
	})
	b := ctrl.NewControllerManagedBy(mgr).
		Named("storagemirrorconfig").
		For(&smv1.StorageMirrorConfig{}).
		Watches(wf, toConfig, builder.WithPredicates(volumeInit))
	if r.TestNFS == nil {
		b = b.Watches(fs, toConfig)
	}
	if r.Events != nil {
		b = b.WatchesRawSource(source.Channel(r.Events, toConfig))
	}
	return b.Complete(r)
}

// Reconcile handles StorageMirrorConfig/default.
func (r *ConfigReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := log.FromContext(ctx)
	if req.Name != smv1.ConfigName {
		return ctrl.Result{}, nil
	}
	unlock, err := r.lockVolume(ctx)
	if err != nil {
		return ctrl.Result{}, err
	}
	defer unlock()
	var cfg smv1.StorageMirrorConfig
	if err := r.live().Get(ctx, req.NamespacedName, &cfg); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	st := *cfg.Status.DeepCopy()
	st.ObservedGeneration = cfg.Generation
	if err := ValidateSchedules(cfg.Spec.Schedules); err != nil {
		SetConfigCondition(&st, "SchedulesValid", metav1.ConditionFalse, "InvalidSchedule", cfg.Generation)
		r.report(ctx, &cfg, &st, "SchedulesValid", err.Error())
	} else {
		SetConfigCondition(&st, "SchedulesValid", metav1.ConditionTrue, "Valid", cfg.Generation)
	}
	if all := cfg.Spec.ScheduleAll; all == nil {
		meta.RemoveStatusCondition(&st.Conditions, conditionScheduleAll)
	} else if !all.Enabled {
		SetConfigCondition(&st, conditionScheduleAll, metav1.ConditionTrue, "Disabled", cfg.Generation)
	} else if _, err := ValidateScheduleAll(all); err != nil {
		SetConfigCondition(&st, conditionScheduleAll, metav1.ConditionFalse, "InvalidSchedule", cfg.Generation)
		r.report(ctx, &cfg, &st, conditionScheduleAll, err.Error())
	} else {
		SetConfigCondition(&st, conditionScheduleAll, metav1.ConditionTrue, "Valid", cfg.Generation)
	}

	AlignDestroyStatus(&cfg, &st)
	switch {
	case VolumeDestroying(&cfg):
		return r.reconcileDestroy(ctx, &cfg, &st), nil
	case VolumeDestroyed(&cfg):
		if _, err := r.stopRuns(ctx, &cfg); err != nil {
			logger.Error(err, "stop the runs of the destroyed volume")
		}
		return ctrl.Result{RequeueAfter: destroyedPoll}, r.writeStatus(ctx, &cfg, st)
	}

	var ip, kccReason, kccMsg string
	if r.TestNFS != nil {
		ip = r.TestNFS.Server
		st.Volume.InstanceName = "test-nfs"
		st.Volume.IP = ip
		st.Volume.CapacityGb = cfg.Spec.Volume.CapacityGb
		st.Volume.ActualCapacityGb = cfg.Spec.Volume.CapacityGb
	} else {
		inst, err := r.ensureInstance(ctx, &cfg, &st)
		if errors.Is(err, errDestroyStarted) {
			return ctrl.Result{RequeueAfter: conflictRetry}, nil
		}
		if err != nil {
			SetConfigCondition(&st, "VolumeReady", metav1.ConditionFalse, "InstanceError", cfg.Generation)
			r.report(ctx, &cfg, &st, "VolumeReady", err.Error())
			_ = r.writeStatus(ctx, &cfg, st)
			return ctrl.Result{RequeueAfter: time.Minute}, err
		}
		ip = volume.InstanceIP(inst)
		st.Volume.InstanceName = volume.InstanceID(cfg.Spec.Volume)
		st.Volume.IP = ip
		st.Volume.CapacityGb = volume.InstanceCapacityGb(inst)
		if !volume.InstanceReady(inst) {
			ip = ""
			kccReason, kccMsg = volume.InstanceNotReady(inst)
		}
	}
	if ip == "" {
		st.Volume.Phase = "Provisioning"
		if kccReason != "" || kccMsg != "" {
			SetConfigCondition(&st, "VolumeReady", metav1.ConditionFalse, "InstanceNotReady", cfg.Generation)
			r.report(ctx, &cfg, &st, "VolumeReady", fmt.Sprintf("Config Connector reports the Filestore instance not Ready (%s): %s", kccReason, kccMsg))
		} else {
			// No Ready condition yet, or Ready without an IP.
			SetConfigCondition(&st, "VolumeReady", metav1.ConditionFalse, "Provisioning", cfg.Generation)
		}
		return ctrl.Result{RequeueAfter: 30 * time.Second}, r.writeStatus(ctx, &cfg, st)
	}
	st.Volume.Phase = "Ready"
	SetConfigCondition(&st, "VolumeReady", metav1.ConditionTrue, "Ready", cfg.Generation)

	conflicts, err := r.ensureConsumers(ctx, &cfg, ip)
	if errors.Is(err, errDestroyStarted) {
		return ctrl.Result{RequeueAfter: conflictRetry}, nil
	}
	if err != nil {
		SetConfigCondition(&st, "ConsumersReady", metav1.ConditionFalse, "Error", cfg.Generation)
		r.report(ctx, &cfg, &st, "ConsumersReady", err.Error())
		_ = r.writeStatus(ctx, &cfg, st)
		return ctrl.Result{RequeueAfter: time.Minute}, err
	}
	if len(conflicts) > 0 {
		SetConfigCondition(&st, "ConsumersReady", metav1.ConditionFalse, "JenkinsClaimConflict", cfg.Generation)
		r.report(ctx, &cfg, &st, "ConsumersReady", fmt.Sprintf("claims not owned by the module left untouched: %v", conflicts))
	} else {
		SetConfigCondition(&st, "ConsumersReady", metav1.ConditionTrue, "Bound", cfg.Generation)
	}

	if err := r.reconcileCatalog(ctx, &cfg, &st); err != nil {
		logger.Error(err, "catalog")
	}
	requeue := 5 * time.Minute
	if c := apimeta.FindStatusCondition(st.Conditions, "VolumeInitialized"); c == nil || c.Status != metav1.ConditionTrue {
		requeue = time.Minute
	}
	return ctrl.Result{RequeueAfter: requeue}, r.writeStatus(ctx, &cfg, st)
}

func (r *ConfigReconciler) ensureInstance(ctx context.Context, cfg *smv1.StorageMirrorConfig, st *smv1.StorageMirrorConfigStatus) (*unstructured.Unstructured, error) {
	if err := volume.ValidateCapacity(cfg.Spec.Volume.CapacityGb); err != nil {
		SetConfigCondition(st, "ResizeAccepted", metav1.ConditionFalse, "ResizeRejected", cfg.Generation)
		r.report(ctx, cfg, st, "ResizeAccepted", err.Error())
		return nil, err
	}
	desired := volume.FilestoreInstance(r.Namespace, r.ProjectID, cfg.Spec.Volume)
	cur := &unstructured.Unstructured{}
	cur.SetGroupVersionKind(volume.FilestoreGVK)
	err := r.live().Get(ctx, client.ObjectKey{Namespace: r.Namespace, Name: volume.FilestoreInstanceName}, cur)
	if apierrors.IsNotFound(err) {
		st.Volume.ActualCapacityGb = 0
		if err := r.mayProvision(ctx); err != nil {
			return nil, err
		}
		if err := r.Create(ctx, desired); err != nil {
			return nil, fmt.Errorf("create FilestoreInstance: %w", err)
		}
		return desired, nil
	}
	if err != nil {
		return nil, err
	}
	// Before the changes below: they are only requested until Config Connector has applied them.
	if gb, ok := volume.ActualCapacityGb(cur); ok {
		st.Volume.ActualCapacityGb = gb
	}
	metaChanged := volume.SyncFilestoreAnnotations(cur, desired)
	have := volume.InstanceCapacityGb(cur)
	want := cfg.Spec.Volume.CapacityGb
	capacityChanged := false
	switch {
	case want > have:
		volume.SetInstanceCapacityGb(cur, want)
		capacityChanged = true
		SetConfigCondition(st, "ResizeAccepted", metav1.ConditionTrue, "Resizing", cfg.Generation)
		log.FromContext(ctx).Info("resizing the Filestore instance", "fromGb", have, "toGb", want)
	case want < have:
		SetConfigCondition(st, "ResizeAccepted", metav1.ConditionFalse, "ResizeRejected", cfg.Generation)
		r.report(ctx, cfg, st, "ResizeAccepted", fmt.Sprintf("shrinking from %d to %d GiB is not supported", have, want))
	default:
		SetConfigCondition(st, "ResizeAccepted", metav1.ConditionTrue, "Steady", cfg.Generation)
	}
	if metaChanged || capacityChanged {
		// It would also set the deletion policy back.
		if err := r.mayProvision(ctx); err != nil {
			return nil, err
		}
		if err := r.Update(ctx, cur); err != nil {
			if capacityChanged {
				return nil, fmt.Errorf("resize FilestoreInstance: %w", err)
			}
			return nil, fmt.Errorf("update FilestoreInstance: %w", err)
		}
	}
	return cur, nil
}

// ensureConsumers creates or updates the static PVs and claims; foreign claims are reported, never touched.
func (r *ConfigReconciler) ensureConsumers(ctx context.Context, cfg *smv1.StorageMirrorConfig, ip string) ([]string, error) {
	var conflicts []string
	for _, c := range volume.Consumers(cfg.Spec) {
		var pvc corev1.PersistentVolumeClaim
		err := r.live().Get(ctx, client.ObjectKey{Namespace: c.Namespace, Name: c.ClaimName}, &pvc)
		if err == nil && pvc.Labels[smv1.LabelModule] != smv1.ModuleName {
			conflicts = append(conflicts, c.Namespace+"/"+c.ClaimName)
			continue
		}
		if err != nil && !apierrors.IsNotFound(err) {
			return conflicts, err
		}
		pv := volume.PersistentVolume(c, cfg.Spec.Volume, ip)
		if r.TestNFS != nil {
			pv = volume.PersistentVolumeTestNFS(c, cfg.Spec.Volume, *r.TestNFS)
		}
		if err := r.ensurePV(ctx, pv, pvc.UID); err != nil {
			return conflicts, err
		}
		if apierrors.IsNotFound(err) {
			if err := r.mayProvision(ctx); err != nil {
				return conflicts, err
			}
			if err := r.Create(ctx, volume.PersistentVolumeClaim(c)); err != nil && !apierrors.IsAlreadyExists(err) {
				return conflicts, fmt.Errorf("create claim %s/%s: %w", c.Namespace, c.ClaimName, err)
			}
		}
	}
	return conflicts, nil
}

// ensurePV creates or updates a PV. claim is the UID of the configured claim, "" when that does not exist.
func (r *ConfigReconciler) ensurePV(ctx context.Context, want *corev1.PersistentVolume, claim types.UID) error {
	var pv corev1.PersistentVolume
	err := r.live().Get(ctx, client.ObjectKey{Name: want.Name}, &pv)
	if apierrors.IsNotFound(err) {
		if err := r.mayProvision(ctx); err != nil {
			return err
		}
		return r.Create(ctx, want)
	}
	if err != nil {
		return err
	}
	if pv.Labels[smv1.LabelModule] != smv1.ModuleName {
		return fmt.Errorf("PersistentVolume %s exists and is not owned by the module", want.Name)
	}
	changed := false
	if pv.Spec.Capacity.Storage().Cmp(want.Spec.Capacity[corev1.ResourceStorage]) != 0 {
		pv.Spec.Capacity, changed = want.Spec.Capacity, true
	}
	// After a destroy that was broken off (module disabled and enabled) the PV can be reserved for a deleted claim. Kubernetes
	// binds it to no other claim, also not to one of the same name, until the UID is gone. A PV that is reserved for a claim of
	// another name stays as it is: the name was changed in the config, and the old claim can still be bound.
	ref := pv.Spec.ClaimRef
	configured := ref != nil && ref.Namespace == want.Spec.ClaimRef.Namespace && ref.Name == want.Spec.ClaimRef.Name
	if configured && ref.UID != "" && ref.UID != claim && pv.DeletionTimestamp.IsZero() {
		ref.UID, ref.ResourceVersion, changed = "", "", true
	}
	if !changed {
		return nil
	}
	if err := r.mayProvision(ctx); err != nil {
		return err
	}
	return r.Update(ctx, &pv)
}

// reconcileCatalog starts volume-init until the agent has reported the catalog, applies usage and adoption.
func (r *ConfigReconciler) reconcileCatalog(ctx context.Context, cfg *smv1.StorageMirrorConfig, st *smv1.StorageMirrorConfigStatus) error {
	var cm corev1.ConfigMap
	err := r.live().Get(ctx, client.ObjectKey{Namespace: r.Namespace, Name: catalog.ConfigMapName}, &cm)
	if apierrors.IsNotFound(err) {
		SetConfigCondition(st, "VolumeInitialized", metav1.ConditionFalse, "Pending", cfg.Generation)
		return r.maybeVolumeInit(ctx, st)
	}
	if err != nil {
		return err
	}
	SetConfigCondition(st, "VolumeInitialized", metav1.ConditionTrue, "CatalogReported", cfg.Generation)
	var u Usage
	if json.Unmarshal([]byte(cm.Data[catalog.KeyUsage]), &u) == nil && u.CapacityBytes > 0 {
		st.Volume.UsedBytes = u.UsedBytes
		st.Volume.AvailableBytes = u.AvailableBytes
		if t, err := time.Parse(time.RFC3339, cm.Data[catalog.KeyReportedAt]); err == nil {
			mt := metav1.NewTime(t)
			st.Volume.UsageReportedAt = &mt
		}
	}
	if cfg.Spec.AdoptExisting {
		snap, err := catalog.Parse([]byte(cm.Data[catalog.KeyMetadata]), RootKey(cfg))
		if err != nil {
			return err
		}
		if err := r.mayProvision(ctx); err != nil {
			return err
		}
		return Adopt(ctx, r.live(), r.Client, r.Namespace, snap)
	}
	return nil
}

func (r *ConfigReconciler) maybeVolumeInit(ctx context.Context, st *smv1.StorageMirrorConfigStatus) error {
	runs, err := ListRuns(ctx, r.Client, r.WorkflowNamespace, "")
	if err != nil {
		return err
	}
	seen := false
	for _, run := range runs {
		if run.Template != dispatch.TemplateVolumeInit {
			continue
		}
		if run.Active() {
			return nil
		}
		if st.VolumeInitRequestID != "" && run.RequestID == st.VolumeInitRequestID {
			seen = true
		}
	}
	// The webhook returns no Workflow name: give a dispatched request time to appear, and a run that appeared time
	// to finish, before retrying.
	if at := st.VolumeInitRequestedAt; at != nil {
		wait := volumeInitLost
		if seen {
			wait = volumeInitRetry
		}
		if r.now().Sub(at.Time) < wait {
			return nil
		}
	}
	if err := r.mayProvision(ctx); err != nil {
		return err
	}
	id, err := r.Dispatcher.Dispatch(ctx, dispatch.Request{
		Template:    dispatch.TemplateVolumeInit,
		SubmittedBy: dispatch.ControllerUser,
		Params:      map[string]string{},
	})
	if err != nil {
		return err
	}
	st.VolumeInitRequestID = id
	t := metav1.NewTime(r.now())
	st.VolumeInitRequestedAt = &t
	return nil
}

// RootKey is the metadata.yaml root key: the root subdirectory, a single path component (CRD pattern), as in the
// Jenkins scripts and mirror-agent.
func RootKey(cfg *smv1.StorageMirrorConfig) string {
	if cfg.Spec.Layout.RootSubdir != "" {
		return cfg.Spec.Layout.RootSubdir
	}
	return "horizon-mirrors"
}

func (r *ConfigReconciler) writeStatus(ctx context.Context, cfg *smv1.StorageMirrorConfig, st smv1.StorageMirrorConfigStatus) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var cur smv1.StorageMirrorConfig
		if err := r.live().Get(ctx, client.ObjectKeyFromObject(cfg), &cur); err != nil {
			return client.IgnoreNotFound(err)
		}
		// The list has other writers (editUnregistered) and can have changed since the reconcile started. After a module
		// disable and enable only the ConfigMap has it.
		u, err := readUnregistered(ctx, r.live(), r.Namespace, &cur)
		if err != nil {
			return err
		}
		if err := u.save(ctx, r.Client, u.dirs); err != nil {
			return err
		}
		st.UnregisteredDirectories = u.dirs
		// A destroy can have started since the reconcile has read the config.
		AlignDestroyStatus(&cur, &st)
		cur.Status = st
		return r.Status().Update(ctx, &cur)
	})
}
