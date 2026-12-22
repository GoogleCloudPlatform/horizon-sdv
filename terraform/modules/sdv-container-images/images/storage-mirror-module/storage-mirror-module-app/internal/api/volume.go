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
	"io"
	"log"
	"net/http"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/catalog"
	"storage-mirror-module/internal/controller"
	"storage-mirror-module/internal/state"
	"storage-mirror-module/internal/volume"
)

func (s *Server) getVolume(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.config(r.Context())
	if err != nil {
		writeK8sErr(w, err)
		return
	}
	var actual *int64
	if gb := cfg.Status.Volume.ActualCapacityGb; gb > 0 {
		actual = &gb
	}
	st := publicStatus(cfg)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"instance":            volume.InstanceID(cfg.Spec.Volume),
		"tier":                cfg.Spec.Volume.Tier,
		"zone":                cfg.Spec.Volume.Zone,
		"capacityGb":          cfg.Spec.Volume.CapacityGb,
		"requestedCapacityGb": cfg.Spec.Volume.CapacityGb,
		"actualCapacityGb":    actual,
		"allowDestroy":        cfg.Spec.Volume.AllowDestroy,
		"status":              st.Volume,
		"conditions":          st.Conditions,
	})
}

// publicStatus is the config status for API clients: fixed condition messages and no address of the share.
func publicStatus(cfg *smv1.StorageMirrorConfig) smv1.StorageMirrorConfigStatus {
	st := *cfg.Status.DeepCopy()
	st.Volume.IP = ""
	st.Conditions = controller.PublicConditions(st.Conditions)
	return st
}

func (s *Server) getConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.config(r.Context())
	if err != nil {
		writeK8sErr(w, err)
		return
	}
	spec := *cfg.Spec.DeepCopy()
	spec.Volume.ReservedIPRange = ""
	writeJSON(w, http.StatusOK, map[string]interface{}{"spec": spec, "status": publicStatus(cfg)})
}

// confirmed refuses a call that does not name the Filestore instance.
func confirmed(w http.ResponseWriter, r *http.Request, instance string) bool {
	if r.URL.Query().Get("confirm") != instance {
		writeErr(w, http.StatusBadRequest, "pass confirm=<instance name> ("+instance+")")
		return false
	}
	return true
}

// destroyVolume is the API half of the two-key destroy: Git must set spec.volume.allowDestroy.
func (s *Server) destroyVolume(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cfg, err := s.config(ctx)
	if err != nil {
		writeK8sErr(w, err)
		return
	}
	instance := volume.InstanceID(cfg.Spec.Volume)
	if !cfg.Spec.Volume.AllowDestroy {
		writeErr(w, http.StatusForbidden, "volume destroy needs spec.volume.allowDestroy=true in Git")
		return
	}
	if !confirmed(w, r, instance) {
		return
	}
	var list smv1.StorageMirrorList
	if err := s.live().List(ctx, &list, client.InNamespace(s.Namespace)); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(list.Items) > 0 && r.URL.Query().Get("force") != "true" {
		writeErr(w, http.StatusConflict, "mirrors still exist; delete them first or pass force=true")
		return
	}
	patch := client.MergeFrom(cfg.DeepCopy())
	if cfg.Annotations == nil {
		cfg.Annotations = map[string]string{}
	}
	cfg.Annotations[controller.AnnotationVolumeDestroyed] = "true"
	if err := s.Client.Patch(ctx, cfg, patch); err != nil {
		writeK8sErr(w, err)
		return
	}
	for _, c := range volume.Consumers(cfg.Spec) {
		pvc := &corev1.PersistentVolumeClaim{}
		if err := s.live().Get(ctx, client.ObjectKey{Namespace: c.Namespace, Name: c.ClaimName}, pvc); err == nil && pvc.Labels[smv1.LabelModule] == smv1.ModuleName {
			_ = s.Client.Delete(ctx, pvc)
		}
		pv := &corev1.PersistentVolume{}
		if err := s.live().Get(ctx, client.ObjectKey{Name: c.PVName}, pv); err == nil && pv.Labels[smv1.LabelModule] == smv1.ModuleName {
			_ = s.Client.Delete(ctx, pv)
		}
	}
	fs := &unstructured.Unstructured{}
	fs.SetGroupVersionKind(volume.FilestoreGVK)
	if err := s.live().Get(ctx, client.ObjectKey{Namespace: s.Namespace, Name: volume.FilestoreInstanceName}, fs); err == nil {
		ann := fs.GetAnnotations()
		ann["cnrm.cloud.google.com/deletion-policy"] = "delete"
		fs.SetAnnotations(ann)
		if err := s.Client.Update(ctx, fs); err != nil {
			writeK8sErr(w, err)
			return
		}
		if err := s.Client.Delete(ctx, fs); err != nil && !apierrors.IsNotFound(err) {
			writeK8sErr(w, err)
			return
		}
	}
	// The mirrors and the catalog lived on the destroyed share: release the CRs without a delete run (Retain) and
	// drop the snapshot, so a recreated volume starts from volume-init.
	for i := range list.Items {
		m := &list.Items[i]
		patch := client.MergeFrom(m.DeepCopy())
		m.Spec.DeletionPolicy = smv1.DeletionPolicyRetain
		if m.Annotations == nil {
			m.Annotations = map[string]string{}
		}
		m.Annotations[smv1.AnnotationDeleteRequestedBy] = user(r)
		if err := s.Client.Patch(ctx, m, patch); client.IgnoreNotFound(err) != nil {
			writeK8sErr(w, err)
			return
		}
		if err := s.Client.Delete(ctx, m); client.IgnoreNotFound(err) != nil {
			writeK8sErr(w, err)
			return
		}
	}
	if err := s.deleteCatalog(ctx); err != nil {
		writeK8sErr(w, err)
		return
	}
	log.Printf("storage-mirror volume %s destroyed by %q (%d mirrors released)", instance, user(r), len(list.Items))
	s.wakeConfig()
	writeJSON(w, http.StatusAccepted, map[string]string{"instance": instance, "status": "destroying"})
}

// recreateVolume lets the controller provision again after a destroy. It changes nothing unless the volume is destroyed, so a
// second call while the new volume is being created is refused without an effect on it.
func (s *Server) recreateVolume(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cfg, err := s.config(ctx)
	if err != nil {
		s.volumeError(w, "read the config", err)
		return
	}
	instance := volume.InstanceID(cfg.Spec.Volume)
	if !confirmed(w, r, instance) {
		return
	}
	var refused string
	for attempt := 0; ; attempt++ {
		// A conflict is usually a status write of the controller. Everything is checked again: it can also be another
		// recreate, or a destroy after it.
		if refused, err = s.allowProvisioning(ctx); !apierrors.IsConflict(err) || attempt == 3 {
			break
		}
	}
	switch {
	case err != nil:
		s.volumeError(w, "recreate the volume", err)
		return
	case refused != "":
		writeErr(w, http.StatusConflict, refused)
		return
	}
	log.Printf("storage-mirror volume %s: recreate requested by %q", instance, user(r))
	s.wakeConfig()
	writeJSON(w, http.StatusAccepted, map[string]string{"instance": instance, "status": "recreating"})
}

// allowProvisioning removes the destroyed annotation when nothing of the old volume is left, or tells why not.
func (s *Server) allowProvisioning(ctx context.Context) (string, error) {
	cfg, err := s.config(ctx)
	if err != nil {
		return "", err
	}
	if !controller.VolumeDestroyed(cfg) {
		return "the volume is not destroyed", nil
	}
	left, err := controller.VolumeRemains(ctx, s.live(), cfg)
	if err != nil {
		return "", err
	}
	if len(left) > 0 {
		return "the old volume is still being removed: " + listed(left) + "; try again later, or repeat the destroy if this does not change", nil
	}
	// Their status, history and requests belong to the old volume.
	var mirrors smv1.StorageMirrorList
	if err := s.live().List(ctx, &mirrors, client.InNamespace(s.Namespace)); err != nil {
		return "", err
	}
	if len(mirrors.Items) > 0 {
		names := make([]string, 0, len(mirrors.Items))
		for _, m := range mirrors.Items {
			names = append(names, m.Name)
		}
		return "mirrors still exist: " + listed(names) + "; delete them first, without purge", nil
	}
	// With a snapshot of the old volume the new one would count as initialized and show the old mirrors.
	if err := s.deleteCatalog(ctx); err != nil {
		return "", err
	}
	if len(cfg.Status.UnregisteredDirectories) > 0 {
		// They were directories of the old volume.
		patch := client.MergeFromWithOptions(cfg.DeepCopy(), client.MergeFromWithOptimisticLock{})
		cfg.Status.UnregisteredDirectories = nil
		if err := s.Client.Status().Patch(ctx, cfg, patch); err != nil {
			return "", err
		}
	}
	patch := client.MergeFromWithOptions(cfg.DeepCopy(), client.MergeFromWithOptimisticLock{})
	delete(cfg.Annotations, controller.AnnotationVolumeDestroyed)
	return "", s.Client.Patch(ctx, cfg, patch)
}

func (s *Server) deleteCatalog(ctx context.Context) error {
	cm := &corev1.ConfigMap{}
	cm.Name, cm.Namespace = catalog.ConfigMapName, s.Namespace
	return client.IgnoreNotFound(s.Client.Delete(ctx, cm))
}

// volumeError answers without the text of the Kubernetes API, which goes to the log.
func (s *Server) volumeError(w http.ResponseWriter, what string, err error) {
	log.Printf("storage-mirror volume: %s: %v", what, err)
	switch {
	case apierrors.IsNotFound(err):
		writeErr(w, http.StatusNotFound, "not found")
	case apierrors.IsConflict(err):
		writeErr(w, http.StatusConflict, "the configuration is being changed; try again")
	default:
		writeErr(w, http.StatusInternalServerError, "could not "+what)
	}
}

// listed joins names for a message and shortens a long list.
func listed(names []string) string {
	const most = 5
	if len(names) > most {
		return strings.Join(names[:most], ", ") + fmt.Sprintf(" and %d more", len(names)-most)
	}
	return strings.Join(names, ", ")
}

// ProgressReport is the PUT /internal/v1/runs/{runId}/progress body.
type ProgressReport struct {
	Mirror      string        `json:"mirror"`
	Progress    smv1.Progress `json:"progress"`
	LFSDetected bool          `json:"lfsDetected,omitempty"`
}

func (s *Server) putProgress(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	run := r.PathValue("runId")
	var rep ProgressReport
	if err := json.NewDecoder(io.LimitReader(r.Body, maxBody)).Decode(&rep); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	wf := workflowObject()
	if err := s.reader().Get(ctx, client.ObjectKey{Namespace: s.WorkflowNamespace, Name: run}, wf); err != nil {
		writeErr(w, http.StatusNotFound, "unknown run")
		return
	}
	labels := wf.GetLabels()
	if labels[smv1.LabelModule] != smv1.ModuleName || labels[smv1.LabelMirror] != rep.Mirror {
		writeErr(w, http.StatusForbidden, "run does not belong to this mirror")
		return
	}
	rep.Progress.UpdatedAt = nil
	s.Progress.Put(run, state.Report{Mirror: rep.Mirror, Progress: rep.Progress, LFSDetected: rep.LFSDetected, ReceivedAt: s.now()})
	s.wakeMirror(rep.Mirror)
	w.WriteHeader(http.StatusNoContent)
}

// CatalogReport is the POST /internal/v1/catalog body.
type CatalogReport struct {
	MetadataYAML string           `json:"metadataYaml"`
	Usage        controller.Usage `json:"usage"`
}

func (s *Server) postCatalog(w http.ResponseWriter, r *http.Request) {
	var rep CatalogReport
	if err := json.NewDecoder(io.LimitReader(r.Body, maxCatalogBody)).Decode(&rep); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	root := "horizon-mirrors"
	if cfg, err := s.config(r.Context()); err == nil {
		if controller.VolumeDestroyed(cfg) {
			// A run that was still active reports the share that is gone; a recreated volume would start with it.
			writeErr(w, http.StatusConflict, "the volume is destroyed")
			return
		}
		root = controller.RootKey(cfg)
	}
	if _, err := catalog.Parse([]byte(rep.MetadataYAML), root); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	usage, _ := json.Marshal(rep.Usage)
	if err := catalog.Store(r.Context(), s.live(), s.Client, s.Namespace, []byte(rep.MetadataYAML), usage, s.now()); err != nil {
		if apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err) {
			// Retry-After tells the agent that this 409, unlike the one above, is worth a retry.
			w.Header().Set("Retry-After", "1")
			writeErr(w, http.StatusConflict, "the catalog snapshot is being written by another request")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.wakeConfig()
	w.WriteHeader(http.StatusNoContent)
}
