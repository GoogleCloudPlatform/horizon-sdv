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
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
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
		s.volumeError(w, "read the config", err)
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

// publicStatus is the config status for API clients: fixed condition messages, no address of the share, and never behind the
// start or the end of a destroy.
func publicStatus(cfg *smv1.StorageMirrorConfig) smv1.StorageMirrorConfigStatus {
	st := *cfg.Status.DeepCopy()
	controller.AlignDestroyStatus(cfg, &st)
	st.Volume.IP = ""
	st.Conditions = controller.PublicConditions(st.Conditions)
	return st
}

func (s *Server) getConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.config(r.Context())
	if err != nil {
		s.volumeError(w, "read the config", err)
		return
	}
	spec := *cfg.Spec.DeepCopy()
	spec.Volume.ReservedIPRange = ""
	writeJSON(w, http.StatusOK, map[string]interface{}{"spec": spec, "status": publicStatus(cfg)})
}

// confirmed refuses a call that does not name the Filestore instance.
func confirmed(w http.ResponseWriter, r *http.Request, instance string) bool {
	if r.URL.Query().Get("confirm") != instance {
		writeErr(w, http.StatusBadRequest, needConfirm(instance))
		return false
	}
	return true
}

func needConfirm(instance string) string { return "pass confirm=<instance name> (" + instance + ")" }

// destroyTimeout bounds a destroy call, with the last status write, below the 30 s of the Horizon API proxy.
const destroyTimeout = 20 * time.Second

// VolumeDestroyer runs one pass of a confirmed destroy (controller.ConfigReconciler).
type VolumeDestroyer interface {
	ContinueDestroy(ctx context.Context) (controller.DestroyProgress, error)
}

// refusal is a 4xx answer.
type refusal struct {
	code int
	body map[string]interface{}
}

func refuse(code int, detail string) *refusal {
	return &refusal{code, map[string]interface{}{"detail": detail}}
}

// destroyVolume is the API half of the two-key destroy: Git must set spec.volume.allowDestroy. It confirms the destroy and
// runs the first pass; the reconciler does the rest. A call while a destroy is in progress runs a pass at once.
func (s *Server) destroyVolume(w http.ResponseWriter, r *http.Request) {
	// A client that goes away does not interrupt the pass.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), destroyTimeout)
	defer cancel()
	var instance string
	var gone bool
	var refused *refusal
	var err error
	for attempt := 0; ; attempt++ {
		// After a conflict everything is checked again.
		if instance, gone, refused, err = s.confirmDestroy(ctx, r); !apierrors.IsConflict(err) || attempt == 3 {
			break
		}
	}
	switch {
	case err != nil:
		s.volumeError(w, "destroy the volume", err)
		return
	case refused != nil:
		writeJSON(w, refused.code, refused.body)
		return
	case gone:
		writeJSON(w, http.StatusOK, map[string]string{"instance": instance, "status": "destroyed"})
		return
	}
	progress, err := s.Destroyer.ContinueDestroy(ctx)
	s.wakeConfig()
	if err != nil {
		log.Printf("storage-mirror volume %s: destroy: %v", instance, err)
		var failed *controller.DestroyError
		if !errors.As(err, &failed) {
			writeErr(w, http.StatusInternalServerError, "could not destroy the volume")
			return
		}
		code, body := http.StatusInternalServerError, map[string]string{"detail": failed.Public(), "step": failed.Step}
		if paused := failed.Refusal(); paused != nil {
			body["reason"] = paused.Reason
			if code = http.StatusConflict; paused.NotAllowed() {
				code = http.StatusForbidden
			}
		}
		writeJSON(w, code, body)
		return
	}
	if progress.Done {
		writeJSON(w, http.StatusAccepted, map[string]string{"instance": instance, "status": "destroyed"})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]interface{}{
		"instance": instance, "status": "destroying", "step": progress.Step, "remaining": append([]string{}, progress.Remaining...),
	})
}

// confirmDestroy checks every precondition and then records the destroy; before that nothing is changed. A destroy that is in
// progress and confirmed for this instance needs the two keys only; its steps check the instance again. gone reports a destroyed volume of which nothing is left.
func (s *Server) confirmDestroy(ctx context.Context, r *http.Request) (instance string, gone bool, refused *refusal, err error) {
	cfg, err := s.config(ctx)
	if err != nil {
		return "", false, nil, err
	}
	instance = volume.InstanceID(cfg.Spec.Volume)
	if !cfg.Spec.Volume.AllowDestroy {
		return instance, false, refuse(http.StatusForbidden, "volume destroy needs spec.volume.allowDestroy=true in Git"), nil
	}
	if r.URL.Query().Get("confirm") != instance {
		return instance, false, refuse(http.StatusBadRequest, needConfirm(instance)), nil
	}
	if controller.DestroyConfirmed(cfg) {
		return instance, false, nil, nil
	}
	check, err := controller.CheckDestroy(ctx, s.live(), cfg)
	if err != nil {
		return instance, false, nil, err
	}
	if check != nil {
		refused = refuse(http.StatusConflict, check.Detail)
		refused.body["reason"] = check.Reason
		return instance, false, refused, nil
	}
	if controller.VolumeDestroyed(cfg) {
		// Something of the volume can have been created since. The reconciler stops the runs of a destroyed volume.
		left, err := controller.VolumeRemains(ctx, s.live(), cfg)
		if err != nil || len(left) == 0 {
			return instance, err == nil, nil, err
		}
	} else {
		runs, err := controller.ActiveRuns(ctx, s.live(), s.Namespace, s.WorkflowNamespace)
		if err != nil {
			return instance, false, nil, err
		}
		if len(runs) > 0 && r.URL.Query().Get("force") != "true" {
			names := make([]string, 0, len(runs))
			for _, run := range runs {
				names = append(names, run.String())
			}
			refused = refuse(http.StatusConflict, "runs are active: "+listed(names)+"; wait for them, or pass force=true to stop them")
			refused.body["reason"], refused.body["runs"] = "RunsActive", runs
			return instance, false, refused, nil
		}
	}
	if err := controller.StartDestroy(ctx, s.Client, cfg, user(r)); err != nil {
		return instance, false, nil, err
	}
	log.Printf("storage-mirror volume %s: destroy confirmed by %q (force=%t)", instance, user(r), r.URL.Query().Get("force") == "true")
	return instance, false, nil, nil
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
	if controller.VolumeDestroying(cfg) {
		return "the volume is still being destroyed; try again later", nil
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
	// They would use the new volume, or report the catalog of the old one.
	runs, err := controller.ActiveRuns(ctx, s.live(), s.Namespace, s.WorkflowNamespace)
	if err != nil {
		return "", err
	}
	var active []string
	for _, run := range runs {
		if run.RunID != "" {
			active = append(active, run.String())
		}
	}
	if len(active) > 0 {
		return "runs of the old volume are still being stopped: " + listed(active) + "; try again later", nil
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

// volumeRefused answers a request that needs the volume with 409 while it is being destroyed or is destroyed. Without a
// config there is no volume to protect, and the request decides itself.
func (s *Server) volumeRefused(w http.ResponseWriter, r *http.Request, hint string) bool {
	cfg, err := s.config(r.Context())
	if apierrors.IsNotFound(err) {
		return false
	}
	if err != nil {
		s.volumeError(w, "read the config", err)
		return true
	}
	why := controller.VolumeRefusal(cfg)
	if why != "" {
		writeErr(w, http.StatusConflict, why+hint)
	}
	return why != ""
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
		if why := controller.VolumeRefusal(cfg); why != "" {
			// A run that was still active reports the share that is gone; a recreated volume would start with it.
			writeErr(w, http.StatusConflict, why)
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
