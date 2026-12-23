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
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/catalog"
	"storage-mirror-module/internal/controller"
	"storage-mirror-module/internal/dispatch"
)

// MirrorView is one mirror in API responses.
type MirrorView struct {
	Name string `json:"name"`
	// UID tells a mirror from a later one with the same name; empty for an unmanaged directory.
	UID       string                    `json:"uid,omitempty"`
	Directory string                    `json:"directory"`
	Kind      string                    `json:"kind,omitempty"`
	Managed   bool                      `json:"managed"`
	Spec      *smv1.StorageMirrorSpec   `json:"spec,omitempty"`
	Status    *smv1.StorageMirrorStatus `json:"status,omitempty"`
	Catalog   catalog.Entry             `json:"catalog,omitempty"`
}

// RepoRequest is the repo part of a create body.
type RepoRequest struct {
	ManifestURL  string `json:"manifestUrl,omitempty"`
	ManifestRef  string `json:"manifestRef,omitempty"`
	ManifestFile string `json:"manifestFile,omitempty"`
	SyncJobs     int32  `json:"syncJobs,omitempty"`
}

// GitRequest is the git part of a create body.
type GitRequest struct {
	URL                   string   `json:"url"`
	Branches              []string `json:"branches,omitempty"`
	CredentialsSecretName string   `json:"credentialsSecretName,omitempty"`
}

// CreateRequest is the POST /api/v1/mirrors body.
type CreateRequest struct {
	Name           string       `json:"name"`
	Kind           string       `json:"kind"`
	Directory      string       `json:"directory,omitempty"`
	Repo           *RepoRequest `json:"repo,omitempty"`
	Git            *GitRequest  `json:"git,omitempty"`
	LFS            string       `json:"lfs,omitempty"`
	Schedule       string       `json:"schedule,omitempty"`
	SyncTimeout    string       `json:"syncTimeout,omitempty"`
	DeletionPolicy string       `json:"deletionPolicy,omitempty"`
	// GC and FirstRunSyncTimeout apply to the create run only. SyncTimeout above is a setting of the mirror.
	GC                  *string `json:"gc,omitempty"`
	FirstRunSyncTimeout *string `json:"firstRunSyncTimeout,omitempty"`
}

// PatchRequest holds the mutable mirror fields.
type PatchRequest struct {
	ManifestRef  *string  `json:"manifestRef,omitempty"`
	ManifestFile *string  `json:"manifestFile,omitempty"`
	SyncJobs     *int32   `json:"syncJobs,omitempty"`
	Branches     []string `json:"branches,omitempty"`
	LFS          *string  `json:"lfs,omitempty"`
	Schedule     *string  `json:"schedule,omitempty"`
	Suspend      *bool    `json:"suspend,omitempty"`
	SyncTimeout  *string  `json:"syncTimeout,omitempty"`
	// Immutable fields are accepted only to reject them with 422.
	ManifestURL *string `json:"manifestUrl,omitempty"`
	URL         *string `json:"url,omitempty"`
	Kind        *string `json:"kind,omitempty"`
	Directory   *string `json:"directory,omitempty"`
}

func (s *Server) config(ctx context.Context) (*smv1.StorageMirrorConfig, error) {
	var cfg smv1.StorageMirrorConfig
	if err := s.live().Get(ctx, client.ObjectKey{Namespace: s.Namespace, Name: smv1.ConfigName}, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (s *Server) snapshot(ctx context.Context) (*catalog.Snapshot, error) {
	root := "horizon-mirrors"
	if cfg, err := s.config(ctx); err == nil {
		root = controller.RootKey(cfg)
	}
	return catalog.Load(ctx, s.reader(), s.Namespace, root)
}

func (s *Server) listMirrors(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var list smv1.StorageMirrorList
	if err := s.reader().List(ctx, &list, client.InNamespace(s.Namespace)); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	snap, err := s.snapshot(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	kind := strings.ToLower(r.URL.Query().Get("kind"))
	phase := r.URL.Query().Get("phase")
	seen := map[string]bool{}
	out := []MirrorView{}
	for i := range list.Items {
		m := &list.Items[i]
		seen[m.DirectoryOrName()] = true
		v := view(m, snap)
		if (kind == "" || strings.ToLower(v.Kind) == kind) && (phase == "" || strings.EqualFold(m.Status.Phase, phase)) {
			out = append(out, v)
		}
	}
	if phase == "" {
		for _, dir := range snap.Names() {
			if seen[dir] {
				continue
			}
			e := snap.Entries[dir]
			k := "repo"
			if e["type"] == "git" {
				k = "git"
			}
			if kind != "" && kind != k {
				continue
			}
			out = append(out, MirrorView{Name: dir, Directory: dir, Kind: k, Managed: false, Catalog: e})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	writeJSON(w, http.StatusOK, map[string]interface{}{"items": out, "catalogReportedAt": snap.ReportedAt})
}

func view(m *smv1.StorageMirror, snap *catalog.Snapshot) MirrorView {
	m.Status.PendingRequestID = controller.PendingRequest(m)
	// Up to 100 entries per mirror; GET /syncs/{batchId} answers for them.
	m.Status.Batches, m.Status.BatchesDroppedUntil = nil, nil
	v := MirrorView{Name: m.Name, UID: string(m.UID), Directory: m.DirectoryOrName(), Kind: strings.ToLower(m.Spec.Kind), Managed: true, Spec: &m.Spec, Status: &m.Status}
	if snap != nil {
		v.Catalog = snap.Entries[m.DirectoryOrName()]
	}
	return v
}

func (s *Server) getMirror(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	name := r.PathValue("name")
	snap, err := s.snapshot(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	m, err := s.mirror(ctx, name)
	if apierrors.IsNotFound(err) {
		if e, ok := snap.Entries[name]; ok {
			writeJSON(w, http.StatusOK, MirrorView{Name: name, Directory: name, Managed: false, Catalog: e})
			return
		}
		writeErr(w, http.StatusNotFound, "mirror not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, view(m, snap))
}

func (s *Server) mirror(ctx context.Context, name string) (*smv1.StorageMirror, error) {
	var m smv1.StorageMirror
	if err := s.live().Get(ctx, client.ObjectKey{Namespace: s.Namespace, Name: name}, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// BuildMirror validates a create body and returns the CR to create.
func BuildMirror(req CreateRequest, namespace string) (*smv1.StorageMirror, error) {
	if !dnsLabel.MatchString(req.Name) {
		return nil, fmt.Errorf("name must be a DNS-1123 label of at most 63 characters")
	}
	m := &smv1.StorageMirror{
		ObjectMeta: metav1.ObjectMeta{Name: req.Name, Namespace: namespace, Labels: map[string]string{}, Annotations: map[string]string{}},
		Spec: smv1.StorageMirrorSpec{
			Directory:      req.Directory,
			LFS:            normaliseEnum(req.LFS, smv1.LFSInherit, smv1.LFSInherit, smv1.LFSDisabled, smv1.LFSEnabled, smv1.LFSAuto),
			Schedule:       normaliseSchedule(req.Schedule),
			SyncTimeout:    req.SyncTimeout,
			DeletionPolicy: normaliseEnum(req.DeletionPolicy, smv1.DeletionPolicyRetain, smv1.DeletionPolicyRetain, smv1.DeletionPolicyDelete),
		},
	}
	if m.Spec.LFS == "" || m.Spec.DeletionPolicy == "" {
		return nil, fmt.Errorf("invalid lfs or deletionPolicy")
	}
	switch strings.ToLower(req.Kind) {
	case "repo", "":
		if req.Git != nil {
			return nil, fmt.Errorf("git settings given for a repo mirror")
		}
		m.Spec.Kind = smv1.KindRepo
		rr := RepoRequest{}
		if req.Repo != nil {
			rr = *req.Repo
		}
		if rr.ManifestURL != "" && !strings.HasPrefix(rr.ManifestURL, "https://") {
			return nil, fmt.Errorf("repo.manifestUrl must start with https://")
		}
		m.Spec.Repo = &smv1.RepoSpec{ManifestURL: rr.ManifestURL, ManifestRef: rr.ManifestRef, ManifestFile: rr.ManifestFile, SyncJobs: rr.SyncJobs}
	case "git":
		if req.Git == nil || !strings.HasPrefix(req.Git.URL, "https://") {
			return nil, fmt.Errorf("git mirrors need git.url starting with https://")
		}
		if req.Repo != nil {
			return nil, fmt.Errorf("repo settings given for a git mirror")
		}
		m.Spec.Kind = smv1.KindGit
		m.Spec.Git = &smv1.GitSpec{URL: req.Git.URL, Branches: req.Git.Branches}
		if req.Git.CredentialsSecretName != "" {
			if !strings.HasPrefix(req.Git.CredentialsSecretName, smv1.GitCredentialsSecretPrefix) || !dnsLabel.MatchString(req.Git.CredentialsSecretName) {
				return nil, fmt.Errorf("git.credentialsSecretName must be a DNS-1123 label starting with %s", smv1.GitCredentialsSecretPrefix)
			}
			m.Spec.Git.CredentialsSecretRef = &smv1.SecretRef{Name: req.Git.CredentialsSecretName}
		}
	default:
		return nil, fmt.Errorf("kind must be repo or git")
	}
	if strings.ContainsAny(req.Directory, "/\\") || req.Directory == "metadata.yaml" || strings.HasPrefix(req.Directory, ".") {
		return nil, fmt.Errorf("invalid directory")
	}
	if err := validateSchedule(m.Spec.Schedule); err != nil {
		return nil, err
	}
	m.Labels[smv1.LabelKind] = strings.ToLower(m.Spec.Kind)
	return m, nil
}

func normaliseEnum(v, def string, allowed ...string) string {
	if v == "" {
		return def
	}
	for _, a := range allowed {
		if strings.EqualFold(v, a) {
			return a
		}
	}
	return ""
}

func normaliseSchedule(v string) string {
	switch strings.ToLower(v) {
	case "", "inherit":
		return smv1.ScheduleInherit
	case "none":
		return smv1.ScheduleNone
	}
	return v
}

// validateSchedule accepts Inherit, None or a cron expression (UTC) that fires.
func validateSchedule(v string) error {
	if v == smv1.ScheduleInherit || v == smv1.ScheduleNone {
		return nil
	}
	if err := controller.ValidateSchedule(v, "UTC"); err != nil {
		return fmt.Errorf("schedule: %w", err)
	}
	return nil
}

func (s *Server) createMirror(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req CreateRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	m, err := BuildMirror(req, s.Namespace)
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	opts, err := dispatch.ParseRunOptions(req.GC, req.FirstRunSyncTimeout, "firstRunSyncTimeout")
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	cfg, err := s.config(ctx)
	if err != nil {
		writeK8sErr(w, err)
		return
	}
	if why := controller.VolumeRefusal(cfg); why != "" {
		writeErr(w, http.StatusConflict, why)
		return
	}
	if m.Spec.Kind == smv1.KindGit && cfg.Spec.Consumers.Jenkins.Enabled && !cfg.Spec.Consumers.Jenkins.ReadOnly {
		// Jenkins Sync All (before the type guard in sync_mirror.sh) treats every catalog entry as a repo mirror.
		writeErr(w, http.StatusConflict, "git mirrors need consumers.jenkins.readOnly=true (Jenkins mirror jobs would write to the volume)")
		return
	}
	snap, err := s.snapshot(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if _, ok := snap.Entries[m.DirectoryOrName()]; ok {
		writeErr(w, http.StatusConflict, "directory already exists in the catalog; use POST /api/v1/import to manage it")
		return
	}
	var list smv1.StorageMirrorList
	if err := s.live().List(ctx, &list, client.InNamespace(s.Namespace)); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, o := range list.Items {
		if o.DirectoryOrName() == m.DirectoryOrName() {
			writeErr(w, http.StatusConflict, "directory already used by mirror "+o.Name)
			return
		}
	}
	if err := dispatch.ValidateCreate(dispatch.MirrorRunParams(m, &cfg.Spec, opts)); err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	id := dispatch.NewRequestID()
	m.Annotations[smv1.AnnotationCreatedBy] = user(r)
	m.Annotations[controller.AnnotationSyncRequestID] = id
	m.Annotations[controller.AnnotationSubmittedFrom] = submittedFrom(r)
	for k, v := range controller.OptionAnnotations(id, opts) {
		if v != "" {
			m.Annotations[k] = v
		}
	}
	if err := s.Client.Create(ctx, m); err != nil {
		if apierrors.IsAlreadyExists(err) {
			writeErr(w, http.StatusConflict, "mirror already exists")
			return
		}
		if apierrors.IsInvalid(err) {
			writeErr(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.wakeMirror(m.Name)
	writeJSON(w, http.StatusCreated, map[string]interface{}{"name": m.Name, "requestId": id, "mirror": view(m, nil)})
}

func (s *Server) patchMirror(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req PatchRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if req.ManifestURL != nil || req.URL != nil || req.Kind != nil || req.Directory != nil {
		writeErr(w, http.StatusUnprocessableEntity, "kind, directory, manifestUrl and url are immutable; create a new mirror instead")
		return
	}
	m, err := s.mirror(ctx, r.PathValue("name"))
	if err != nil {
		writeK8sErr(w, err)
		return
	}
	patch := client.MergeFrom(m.DeepCopy())
	if err := ApplyPatch(m, req); err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if err := s.Client.Patch(ctx, m, patch); err != nil {
		writeK8sErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view(m, nil))
}

// ApplyPatch applies the mutable fields to the mirror.
func ApplyPatch(m *smv1.StorageMirror, req PatchRequest) error {
	if req.ManifestRef != nil || req.ManifestFile != nil || req.SyncJobs != nil {
		if m.Spec.Kind != smv1.KindRepo {
			return fmt.Errorf("manifestRef, manifestFile and syncJobs apply to repo mirrors only")
		}
		if m.Spec.Repo == nil {
			m.Spec.Repo = &smv1.RepoSpec{}
		}
		if req.ManifestRef != nil {
			m.Spec.Repo.ManifestRef = *req.ManifestRef
		}
		if req.ManifestFile != nil {
			m.Spec.Repo.ManifestFile = *req.ManifestFile
		}
		if req.SyncJobs != nil {
			if *req.SyncJobs < 1 {
				return fmt.Errorf("syncJobs must be at least 1")
			}
			m.Spec.Repo.SyncJobs = *req.SyncJobs
		}
	}
	if req.Branches != nil {
		if m.Spec.Kind != smv1.KindGit || m.Spec.Git == nil {
			return fmt.Errorf("branches apply to git mirrors only")
		}
		m.Spec.Git.Branches = req.Branches
	}
	if req.LFS != nil {
		v := normaliseEnum(*req.LFS, smv1.LFSInherit, smv1.LFSInherit, smv1.LFSDisabled, smv1.LFSEnabled, smv1.LFSAuto)
		if v == "" {
			return fmt.Errorf("lfs must be inherit, disabled, enabled or auto")
		}
		m.Spec.LFS = v
	}
	if req.Schedule != nil {
		m.Spec.Schedule = normaliseSchedule(*req.Schedule)
		if err := validateSchedule(m.Spec.Schedule); err != nil {
			return err
		}
	}
	if req.Suspend != nil {
		m.Spec.Suspend = *req.Suspend
	}
	if req.SyncTimeout != nil {
		m.Spec.SyncTimeout = *req.SyncTimeout
	}
	return nil
}

func (s *Server) syncMirror(w http.ResponseWriter, r *http.Request) {
	var req SyncOptions
	opts, ok := decodeSync(w, r, &req, &req)
	if !ok {
		return
	}
	if s.volumeRefused(w, r, "") {
		return
	}
	res, code := s.requestSync(r, r.PathValue("name"), opts)
	writeJSON(w, code, res)
}

// SyncResult is the outcome of one sync request. RequestID is the id to follow in GET .../status: the new request, or
// the pending request or active run that serves the caller. Detail then also names the requested options that the other
// run was not given.
type SyncResult struct {
	Mirror    string `json:"mirror"`
	RequestID string `json:"requestId,omitempty"`
	RunID     string `json:"runId,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

func (s *Server) requestSync(r *http.Request, name string, opts dispatch.RunOptions) (SyncResult, int) {
	res, code, _ := s.requestBatchSync(r, name, opts, controller.Batch{})
	return res, code
}

// requestBatchSync also reports whether the mirror has recorded its part in the batch, which a refused one does too.
func (s *Server) requestBatchSync(r *http.Request, name string, opts dispatch.RunOptions, batch controller.Batch) (SyncResult, int, bool) {
	req := controller.SyncRequest{Mirror: client.ObjectKey{Namespace: s.Namespace, Name: name}, By: user(r), From: submittedFrom(r), Options: opts, Batch: batch}
	ans, err := controller.RequestSync(r.Context(), s.Client, s.live(), req, s.now())
	res, code := s.syncResult(name, ans, err)
	return res, code, ans.InBatch
}

func (s *Server) syncResult(name string, ans controller.SyncAnswer, err error) (SyncResult, int) {
	switch {
	case apierrors.IsNotFound(err):
		return SyncResult{Mirror: name, Detail: "mirror not found or not managed (use POST /api/v1/import)"}, http.StatusNotFound
	case errors.Is(err, controller.ErrMirrorDeleting), errors.Is(err, controller.ErrMirrorSuspended):
		return SyncResult{Mirror: name, Detail: err.Error()}, http.StatusConflict
	case apierrors.IsConflict(err):
		return SyncResult{Mirror: name, Detail: "mirror was changed by another request; try again"}, http.StatusConflict
	case err != nil:
		return SyncResult{Mirror: name, Detail: err.Error()}, http.StatusInternalServerError
	}
	res := SyncResult{Mirror: name, RequestID: ans.RequestID, RunID: ans.RunID}
	switch {
	case ans.RunID != "":
		res.Detail = "a run is already active"
	case ans.Joined:
		res.Detail = "a run was already requested"
	default:
		s.wakeMirror(name)
	}
	if len(ans.NotApplied) > 0 {
		res.Detail += "; not applied: " + strings.Join(ans.NotApplied, ", ")
	}
	return res, http.StatusAccepted
}

func (s *Server) mirrorStatus(w http.ResponseWriter, r *http.Request) {
	m, err := s.mirror(r.Context(), r.PathValue("name"))
	if err != nil {
		writeK8sErr(w, err)
		return
	}
	st := m.Status.DeepCopy()
	if st.CurrentRun != nil && s.Progress != nil {
		if rep, ok := s.Progress.Get(st.CurrentRun.WorkflowName); ok {
			p := rep.Progress
			t := metav1.NewTime(rep.ReceivedAt)
			p.UpdatedAt = &t
			st.CurrentRun.Progress = &p
		}
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"mirror": m.Name, "phase": st.Phase, "catalogStatus": st.CatalogStatus,
		"currentRun": st.CurrentRun, "lastRun": st.LastRun, "pendingRequestId": controller.PendingRequest(m),
		"lastSuccessfulSyncTime": st.LastSuccessfulSyncTime, "conditions": st.Conditions,
	})
}

func (s *Server) mirrorRuns(w http.ResponseWriter, r *http.Request) {
	m, err := s.mirror(r.Context(), r.PathValue("name"))
	if err != nil {
		writeK8sErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"mirror": m.Name, "current": m.Status.CurrentRun, "items": m.Status.History})
}

func (s *Server) cancelSync(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	m, err := s.mirror(ctx, r.PathValue("name"))
	if err != nil {
		writeK8sErr(w, err)
		return
	}
	if m.Status.CurrentRun == nil {
		writeErr(w, http.StatusConflict, "no active run")
		return
	}
	wf := workflowObject()
	if err := s.live().Get(ctx, client.ObjectKey{Namespace: s.WorkflowNamespace, Name: m.Status.CurrentRun.WorkflowName}, wf); err != nil {
		writeK8sErr(w, err)
		return
	}
	if wf.GetLabels()[smv1.LabelMirror] != m.Name {
		writeErr(w, http.StatusConflict, "active run does not belong to this mirror")
		return
	}
	patch := client.RawPatch("application/merge-patch+json", []byte(`{"spec":{"shutdown":"Stop"}}`))
	if err := s.Client.Patch(ctx, wf, patch); err != nil {
		writeK8sErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"mirror": m.Name, "runId": wf.GetName(), "status": "stopping"})
}

func (s *Server) deleteMirror(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	name := r.PathValue("name")
	m, err := s.mirror(ctx, name)
	if err != nil {
		writeK8sErr(w, err)
		return
	}
	if uid := r.URL.Query().Get("uid"); uid != "" && uid != string(m.UID) {
		writeErr(w, http.StatusConflict, "the mirror was replaced by a new one with the same name; nothing was deleted")
		return
	}
	purge := r.URL.Query().Get("purge") == "true"
	policy := smv1.DeletionPolicyRetain
	if purge {
		if c := r.URL.Query().Get("confirm"); c != m.Name && c != m.DirectoryOrName() {
			writeErr(w, http.StatusBadRequest, "purge deletes the mirror data; pass confirm=<mirror name>")
			return
		}
		// A delete run could not mount the claim, and the mirror would wait for it.
		if s.volumeRefused(w, r, "; delete the mirror without purge") {
			return
		}
		policy = smv1.DeletionPolicyDelete
	} else if s.purgeActive(w, r, m) {
		return
	}
	// Without the uid in the base the patch carries it, and the API server refuses it for a mirror that was created since.
	base := m.DeepCopy()
	base.UID = ""
	patch := client.MergeFrom(base)
	if !purge {
		// A purge that starts after the check above has changed the mirror.
		patch = client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{})
	}
	m.Spec.DeletionPolicy = policy
	if m.Annotations == nil {
		m.Annotations = map[string]string{}
	}
	m.Annotations[smv1.AnnotationDeleteRequestedBy] = user(r)
	if err := s.Client.Patch(ctx, m, patch); err != nil {
		writeK8sErr(w, err)
		return
	}
	dir := m.DirectoryOrName()
	if !purge {
		// Before the delete: once the mirror is gone, adoptExisting could take the directory back.
		if err := controller.MarkUnregistered(ctx, s.live(), s.Client, s.Namespace, dir); err != nil {
			writeK8sErr(w, err)
			return
		}
	}
	if err := s.Client.Delete(ctx, m, client.Preconditions{UID: &m.UID}); err != nil && !apierrors.IsNotFound(err) {
		if !purge {
			// The mirror stays. An entry left behind has no effect while it exists.
			if uerr := controller.ClearUnregistered(ctx, s.live(), s.Client, s.Namespace, dir); uerr != nil {
				log.Printf("storage-mirror: unregistered directory %s not removed after a failed delete: %v", dir, uerr)
			}
		}
		writeK8sErr(w, err)
		return
	}
	s.wakeMirror(name)
	writeJSON(w, http.StatusAccepted, map[string]interface{}{"mirror": name, "purge": purge, "deletionPolicy": policy})
}

// purgeActive refuses a delete that keeps the data while a run deletes it: releasing the mirror does not stop the run.
// While the volume is destroyed the data is lost anyway, and the mirror must not wait for a run.
func (s *Server) purgeActive(w http.ResponseWriter, r *http.Request, m *smv1.StorageMirror) bool {
	active, err := controller.PurgeActive(r.Context(), s.live(), s.WorkflowNamespace, m, s.now())
	if err != nil {
		writeK8sErr(w, err)
		return true
	}
	if !active {
		return false
	}
	cfg, err := s.config(r.Context())
	if err != nil && !apierrors.IsNotFound(err) {
		writeK8sErr(w, err)
		return true
	}
	if err == nil && controller.VolumeRefusal(cfg) != "" {
		return false
	}
	writeErr(w, http.StatusConflict, "a run deletes the data of this mirror, so it cannot be kept; if the run hangs, cancel it first (sync/cancel)")
	return true
}

// importMirrors takes catalog entries under management: the named directories, or all of them. Two directories that
// map to one mirror name are refused before anything is imported.
func (s *Server) importMirrors(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mirrors []string `json:"mirrors"`
		All     bool     `json:"all"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	// An empty list counts as no list.
	if req.All == (len(req.Mirrors) > 0) {
		writeErr(w, http.StatusBadRequest, `pass {"mirrors":["<directory>",...]} or {"all":true}, not both`)
		return
	}
	if req.All {
		req.Mirrors = nil
	}
	if s.volumeRefused(w, r, "") {
		return
	}
	snap, err := s.snapshot(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	res, err := controller.Import(r.Context(), s.live(), s.Client, s.Namespace, snap, req.Mirrors, "api:"+user(r))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(res.Conflicts) > 0 {
		writeJSON(w, http.StatusConflict, map[string]interface{}{
			"detail":    "several directories map to the same mirror name",
			"conflicts": res.Conflicts, "imported": res.Imported, "skipped": res.Skipped,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"imported": res.Imported, "skipped": res.Skipped, "catalogReportedAt": snap.ReportedAt})
}

func writeK8sErr(w http.ResponseWriter, err error) {
	switch {
	case apierrors.IsNotFound(err):
		writeErr(w, http.StatusNotFound, "not found")
	case apierrors.IsInvalid(err):
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
	case apierrors.IsConflict(err):
		writeErr(w, http.StatusConflict, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}
