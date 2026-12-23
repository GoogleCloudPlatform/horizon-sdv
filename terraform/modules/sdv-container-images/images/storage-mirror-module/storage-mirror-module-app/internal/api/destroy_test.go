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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/controller"
	"storage-mirror-module/internal/dispatch"
	"storage-mirror-module/internal/volume"
)

const destroyPath = "/api/v1/volume?confirm=sdv-storage-mirror"

func gitMirror(name string) *smv1.StorageMirror {
	return &smv1.StorageMirror{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "horizon", Finalizers: []string{smv1.Finalizer}},
		Spec:   smv1.StorageMirrorSpec{Kind: smv1.KindGit, Git: &smv1.GitSpec{URL: "https://example.com/g.git"}, DeletionPolicy: smv1.DeletionPolicyRetain},
		Status: smv1.StorageMirrorStatus{Phase: smv1.PhaseReady}}
}

func moduleWorkflow(name, mirror, phase string) *unstructured.Unstructured {
	wf := workflowObject()
	wf.SetName(name)
	wf.SetNamespace("workflows")
	wf.SetLabels(map[string]string{smv1.LabelModule: smv1.ModuleName, smv1.LabelMirror: mirror})
	_ = unstructured.SetNestedField(wf.Object, phase, "status", "phase")
	return wf
}

func moduleVolume() []client.Object {
	spec := smv1.StorageMirrorConfigSpec{Volume: smv1.VolumeSpec{CapacityGb: 2048}}
	objs := []client.Object{volume.FilestoreInstance("horizon", "proj-1", spec.Volume)}
	for _, c := range volume.Consumers(spec) {
		objs = append(objs, volume.PersistentVolume(c, spec.Volume, "10.9.9.9"), volume.PersistentVolumeClaim(c))
	}
	return objs
}

// hooked lets a test see or refuse the writes of the API and of the destroy steps.
func hooked(s *Server, c client.Client, hook func(verb string, o client.Object) error) {
	h := interceptor.NewClient(c.(client.WithWatch), interceptor.Funcs{
		Create: func(ctx context.Context, w client.WithWatch, o client.Object, opts ...client.CreateOption) error {
			if err := hook("create", o); err != nil {
				return err
			}
			return w.Create(ctx, o, opts...)
		},
		Update: func(ctx context.Context, w client.WithWatch, o client.Object, opts ...client.UpdateOption) error {
			if err := hook("update", o); err != nil {
				return err
			}
			return w.Update(ctx, o, opts...)
		},
		Patch: func(ctx context.Context, w client.WithWatch, o client.Object, p client.Patch, opts ...client.PatchOption) error {
			if err := hook("patch", o); err != nil {
				return err
			}
			return w.Patch(ctx, o, p, opts...)
		},
		Delete: func(ctx context.Context, w client.WithWatch, o client.Object, opts ...client.DeleteOption) error {
			if err := hook("delete", o); err != nil {
				return err
			}
			return w.Delete(ctx, o, opts...)
		},
	})
	s.Client = h
	s.Destroyer = &controller.ConfigReconciler{Client: h, Namespace: "horizon", WorkflowNamespace: "workflows"}
}

func allowDestroy(cfg *smv1.StorageMirrorConfig) { cfg.Spec.Volume.AllowDestroy = true }

func markDestroying(cfg *smv1.StorageMirrorConfig) {
	cfg.Annotations = map[string]string{controller.AnnotationDestroyInProgress: "true", controller.AnnotationDestroyInstance: "sdv-storage-mirror"}
}

func answer(t *testing.T, rec *httptest.ResponseRecorder) map[string]interface{} {
	t.Helper()
	var out map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%v: %s", err, rec.Body)
	}
	return out
}

// TestDestroyPreconditions: a refused destroy has changed nothing, and force overrides the active runs only.
func TestDestroyPreconditions(t *testing.T) {
	busy := gitMirror("busy")
	busy.Status.CurrentRun = &smv1.RunStatus{WorkflowName: "sync-7", RequestID: "r7"}
	asked := gitMirror("asked")
	asked.Annotations = map[string]string{smv1.AnnotationSyncRequestedAt: "2026-11-25T11:59:00Z", controller.AnnotationSyncRequestID: "r8"}
	other := volume.FilestoreInstance("horizon", "proj-1", smv1.VolumeSpec{CapacityGb: 2048, ResourceID: "another"})
	instance := volume.FilestoreInstance("horizon", "proj-1", smv1.VolumeSpec{CapacityGb: 2048})
	jenkins := &corev1.PersistentVolume{ObjectMeta: metav1.ObjectMeta{Name: "pvc-1234"}, Spec: corev1.PersistentVolumeSpec{PersistentVolumeSource: corev1.PersistentVolumeSource{
		CSI: &corev1.CSIPersistentVolumeSource{Driver: volume.CSIDriver, VolumeHandle: "modeInstance/europe-west1-d/sdv-storage-mirror/vol1"}}}}
	for name, tc := range map[string]struct {
		objs   []client.Object
		config func(*smv1.StorageMirrorConfig)
		query  string
		code   int
		detail string
		reason interface{}
		forced int // code with force=true
	}{
		"not allowed in Git":     {config: func(*smv1.StorageMirrorConfig) {}, code: 403, detail: "allowDestroy", forced: 403},
		"no confirm":             {config: allowDestroy, query: "/api/v1/volume?x=1", code: 400, detail: "confirm=<instance name>", forced: 400},
		"wrong confirm":          {config: allowDestroy, query: "/api/v1/volume?confirm=other", code: 400, detail: "confirm=<instance name>", forced: 400},
		"active run":             {objs: []client.Object{busy}, config: allowDestroy, code: 409, detail: "busy (sync-7)", reason: "RunsActive", forced: 202},
		"requested run":          {objs: []client.Object{asked}, config: allowDestroy, code: 409, detail: "asked (requested)", reason: "RunsActive", forced: 202},
		"run without a mirror":   {objs: []client.Object{moduleWorkflow("init-1", "", "Running")}, config: allowDestroy, code: 409, detail: "init-1", reason: "RunsActive", forced: 202},
		"object of another name": {objs: []client.Object{other}, config: allowDestroy, code: 409, detail: "another", reason: controller.RefusedOtherInstance, forced: 409},
		"used by another PV":     {objs: []client.Object{instance, jenkins}, config: allowDestroy, code: 409, detail: "pvc-1234", reason: controller.RefusedInUse, forced: 409},
	} {
		t.Run(name, func(t *testing.T) {
			path := destroyPath
			if tc.query != "" {
				path = tc.query
			}
			for _, force := range []bool{false, true} {
				var objs []client.Object
				for _, o := range tc.objs {
					objs = append(objs, o.DeepCopyObject().(client.Object))
				}
				s, c := newServer(t, objs...)
				changeConfig(t, c, tc.config)
				var writes []string
				hooked(s, c, func(verb string, o client.Object) error {
					writes = append(writes, verb+" "+o.GetName())
					return nil
				})
				want, p := tc.code, path
				if force {
					want, p = tc.forced, path+"&force=true"
				}
				rec := do(t, s, "DELETE", p, "hapi", "")
				if rec.Code != want {
					t.Fatalf("force=%t: %d %s", force, rec.Code, rec.Body)
				}
				if want == 202 {
					continue
				}
				out := answer(t, rec)
				if !strings.Contains(out["detail"].(string), tc.detail) || out["reason"] != tc.reason {
					t.Fatalf("%v", out)
				}
				if cfg := getConfig(t, c); len(writes) != 0 || controller.VolumeRefusal(cfg) != "" {
					t.Fatalf("a refused destroy wrote %v", writes)
				}
			}
		})
	}
}

// TestDestroyUnreadableState: when a check cannot be made, nothing is destroyed and no raw text is shown.
func TestDestroyUnreadableState(t *testing.T) {
	raw := errors.New("Get \"https://10.0.0.1:443/api\": dial tcp 10.0.0.1:443: refused")
	for _, kind := range []string{"config", "instance", "volumes", "mirrors", "workflows"} {
		s, c := newServer(t, moduleVolume()...)
		changeConfig(t, c, allowDestroy)
		s.APIReader = interceptor.NewClient(c.(client.WithWatch), interceptor.Funcs{
			Get: func(ctx context.Context, w client.WithWatch, key client.ObjectKey, o client.Object, opts ...client.GetOption) error {
				_, isConfig := o.(*smv1.StorageMirrorConfig)
				_, isInstance := o.(*unstructured.Unstructured)
				if kind == "config" && isConfig || kind == "instance" && isInstance {
					return raw
				}
				return w.Get(ctx, key, o, opts...)
			},
			List: func(ctx context.Context, w client.WithWatch, l client.ObjectList, opts ...client.ListOption) error {
				_, isPV := l.(*corev1.PersistentVolumeList)
				_, isMirror := l.(*smv1.StorageMirrorList)
				_, isWorkflow := l.(*unstructured.UnstructuredList)
				if kind == "volumes" && isPV || kind == "mirrors" && isMirror || kind == "workflows" && isWorkflow {
					return raw
				}
				return w.List(ctx, l, opts...)
			},
		})
		calls := []string{"DELETE " + destroyPath + "&force=true"}
		if kind == "config" {
			calls = append(calls, "GET /api/v1/volume", "GET /api/v1/config", "POST /api/v1/mirrors/x/sync")
		}
		for _, call := range calls {
			method, path, _ := strings.Cut(call, " ")
			if rec := do(t, s, method, path, "hapi", ""); rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "10.0.0.1") {
				t.Errorf("%s unreadable, %s: %d %s", kind, call, rec.Code, rec.Body)
			}
		}
		if controller.VolumeRefusal(getConfig(t, c)) != "" {
			t.Errorf("%s unreadable: destroy started", kind)
		}
	}
}

func TestDestroyAnswers(t *testing.T) {
	objs := moduleVolume()
	for _, o := range objs {
		if pvc, ok := o.(*corev1.PersistentVolumeClaim); ok {
			pvc.Finalizers = []string{"kubernetes.io/pvc-protection"}
		}
	}
	s, c := newServer(t, append(objs, gitMirror("idle"))...)
	changeConfig(t, c, allowDestroy)
	// Idle mirrors need no force.
	rec := do(t, s, "DELETE", destroyPath, "hapi", "")
	if want := `{"instance":"sdv-storage-mirror","remaining":["claim workflows/storage-mirror-ro","claim workflows/storage-mirror-rw"],"status":"destroying","step":"DeletingClaims"}`; rec.Code != 202 || strings.TrimSpace(rec.Body.String()) != want {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if out := answer(t, do(t, s, "GET", "/api/v1/volume", "hapi", "")); out["status"].(map[string]interface{})["phase"] != "Destroying" ||
		!strings.Contains(do(t, s, "GET", "/api/v1/volume", "hapi", "").Body.String(), controller.PublicMessage("VolumeDestroying", "DeletingClaims")) {
		t.Fatalf("%v", out)
	}
	if rec := do(t, s, "POST", recreatePath, "hapi", ""); rec.Code != 409 || !strings.Contains(rec.Body.String(), "still being destroyed") {
		t.Fatalf("recreate during a destroy: %d %s", rec.Code, rec.Body)
	}
	// Both keys are needed for every call.
	if rec := do(t, s, "DELETE", "/api/v1/volume?confirm=wrong", "hapi", ""); rec.Code != 400 {
		t.Fatalf("%d", rec.Code)
	}
	for _, name := range []string{"storage-mirror-ro", "storage-mirror-rw"} {
		var pvc corev1.PersistentVolumeClaim
		if err := c.Get(context.Background(), client.ObjectKey{Namespace: "workflows", Name: name}, &pvc); err != nil {
			t.Fatal(err)
		}
		pvc.Finalizers = nil
		if err := c.Update(context.Background(), &pvc); err != nil {
			t.Fatal(err)
		}
	}
	if rec := do(t, s, "DELETE", destroyPath, "hapi", ""); rec.Code != 202 || strings.TrimSpace(rec.Body.String()) != `{"instance":"sdv-storage-mirror","status":"destroyed"}` {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := do(t, s, "DELETE", destroyPath, "hapi", ""); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"instance":"sdv-storage-mirror","status":"destroyed"}` {
		t.Fatalf("repeated: %d %s", rec.Code, rec.Body)
	}
	// Something was created after the end: a repeated destroy removes it.
	left := volume.PersistentVolumeClaim(volume.Consumers(smv1.StorageMirrorConfigSpec{})[0])
	if err := c.Create(context.Background(), left); err != nil {
		t.Fatal(err)
	}
	if rec := do(t, s, "POST", recreatePath, "hapi", ""); rec.Code != 409 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := do(t, s, "DELETE", destroyPath, "hapi", ""); rec.Code != 202 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(left), left); !apierrors.IsNotFound(err) {
		t.Fatalf("not removed: %v", err)
	}
}

// TestDestroyFailureAndResume: 500 with the step, then another DELETE goes on without a new check of the runs.
func TestDestroyFailureAndResume(t *testing.T) {
	busy := gitMirror("busy")
	busy.Status.CurrentRun = &smv1.RunStatus{WorkflowName: "sync-7"}
	s, c := newServer(t, append(moduleVolume(), busy, moduleWorkflow("sync-7", "busy", "Running"))...)
	changeConfig(t, c, allowDestroy)
	broken := true
	hooked(s, c, func(verb string, o client.Object) error {
		if _, ok := o.(*corev1.PersistentVolume); ok && verb == "delete" && broken {
			return errors.New("dial tcp 10.0.0.1:443: refused")
		}
		return nil
	})
	rec := do(t, s, "DELETE", destroyPath+"&force=true", "hapi", "")
	out := answer(t, rec)
	if rec.Code != 500 || out["step"] != "DeletingVolumes" || out["detail"] != controller.PublicMessage("VolumeDestroyFailed", "DeletingVolumes") {
		t.Fatalf("%d %v", rec.Code, out)
	}
	cfg := getConfig(t, c)
	if !controller.VolumeDestroying(cfg) || controller.VolumeDestroyed(cfg) {
		t.Fatalf("%v", cfg.Annotations)
	}
	broken = false
	if rec := do(t, s, "DELETE", destroyPath, "hapi", ""); rec.Code != 202 || !controller.VolumeDestroyed(getConfig(t, c)) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	// Argo has not ended the run yet.
	if rec := do(t, s, "POST", recreatePath, "hapi", ""); rec.Code != 409 || !strings.Contains(rec.Body.String(), "sync-7") {
		t.Fatalf("recreate with a run of the old volume: %d %s", rec.Code, rec.Body)
	}
}

// TestDestroyNotConfirmed: volume-destroy-in-progress was set by hand. A DELETE is checked like the first one and confirms the
// destroy, so that nobody needs kubectl.
func TestDestroyNotConfirmed(t *testing.T) {
	foreign := &corev1.PersistentVolume{ObjectMeta: metav1.ObjectMeta{Name: "legacy"}, Spec: corev1.PersistentVolumeSpec{PersistentVolumeSource: corev1.PersistentVolumeSource{
		CSI: &corev1.CSIPersistentVolumeSource{Driver: volume.CSIDriver, VolumeHandle: "modeInstance/europe-west1-d/sdv-storage-mirror/vol1"}}}}
	busy := gitMirror("busy")
	busy.Status.CurrentRun = &smv1.RunStatus{WorkflowName: "sync-7"}
	s, c := newServer(t, append(moduleVolume(), foreign, busy)...)
	changeConfig(t, c, func(cfg *smv1.StorageMirrorConfig) {
		allowDestroy(cfg)
		cfg.Annotations = map[string]string{controller.AnnotationDestroyInProgress: "true"}
	})
	if rec := do(t, s, "DELETE", destroyPath+"&force=true", "hapi", ""); rec.Code != 409 || answer(t, rec)["reason"] != controller.RefusedInUse {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if err := c.Delete(context.Background(), foreign); err != nil {
		t.Fatal(err)
	}
	if rec := do(t, s, "DELETE", destroyPath, "hapi", ""); rec.Code != 409 || answer(t, rec)["reason"] != "RunsActive" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if left, err := controller.VolumeRemains(context.Background(), c, getConfig(t, c)); err != nil || len(left) != 5 {
		t.Fatalf("%v %v", left, err)
	}
	if rec := do(t, s, "DELETE", destroyPath+"&force=true", "hapi", ""); rec.Code != 202 || !controller.VolumeDestroyed(getConfig(t, c)) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

// TestDestroyPausedByAPV: the PV came after the start, so the DELETE that goes on names it and the step.
func TestDestroyPausedByAPV(t *testing.T) {
	s, c := newServer(t, moduleVolume()...)
	changeConfig(t, c, func(cfg *smv1.StorageMirrorConfig) {
		allowDestroy(cfg)
		markDestroying(cfg)
		cfg.Status.Volume.IP = "10.9.9.9"
	})
	foreign := &corev1.PersistentVolume{ObjectMeta: metav1.ObjectMeta{Name: "legacy"}, Spec: corev1.PersistentVolumeSpec{PersistentVolumeSource: corev1.PersistentVolumeSource{
		NFS: &corev1.NFSVolumeSource{Server: "10.9.9.9", Path: "/mirror"}}}}
	if err := c.Create(context.Background(), foreign); err != nil {
		t.Fatal(err)
	}
	rec := do(t, s, "DELETE", destroyPath, "hapi", "")
	out := answer(t, rec)
	if rec.Code != 409 || out["reason"] != controller.RefusedInUse || out["step"] != "SettingDeletionPolicy" || !strings.Contains(out["detail"].(string), "legacy") {
		t.Fatalf("%d %v", rec.Code, out)
	}
	if body := do(t, s, "GET", "/api/v1/volume", "hapi", "").Body.String(); !strings.Contains(body, controller.PublicMessage("VolumeDestroyFailed", controller.RefusedInUse)) || strings.Contains(body, "legacy") {
		t.Fatalf("%s", body)
	}
	if err := c.Delete(context.Background(), foreign); err != nil {
		t.Fatal(err)
	}
	if rec := do(t, s, "DELETE", destroyPath, "hapi", ""); rec.Code != 202 || !controller.VolumeDestroyed(getConfig(t, c)) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	// The PV is back, but there is no instance any more that it could protect: what is left can still be removed.
	if err := c.Create(context.Background(), &corev1.PersistentVolume{ObjectMeta: metav1.ObjectMeta{Name: "legacy"}, Spec: foreign.Spec}); err != nil {
		t.Fatal(err)
	}
	if err := c.Create(context.Background(), volume.PersistentVolumeClaim(volume.Consumers(smv1.StorageMirrorConfigSpec{})[0])); err != nil {
		t.Fatal(err)
	}
	if rec := do(t, s, "DELETE", destroyPath, "hapi", ""); rec.Code != 202 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

// slowDestroyer records the context of the pass.
type slowDestroyer struct {
	left time.Duration
	err  error
}

func (d *slowDestroyer) ContinueDestroy(ctx context.Context) (controller.DestroyProgress, error) {
	at, _ := ctx.Deadline()
	d.left, d.err = time.Until(at), ctx.Err()
	return controller.DestroyProgress{Step: "DeletingClaims"}, nil
}

func TestDestroyCallIsBounded(t *testing.T) {
	s, c := newServer(t)
	changeConfig(t, c, allowDestroy)
	d := &slowDestroyer{}
	s.Destroyer = d
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest("DELETE", destroyPath, nil).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer hapi")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if d.err != nil || d.left <= 0 || d.left > 25*time.Second {
		t.Fatalf("%v left, %v", d.left, d.err)
	}
	if rec.Code != 202 || !strings.Contains(rec.Body.String(), `"remaining":[]`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

// TestDestroyChecksAgainAfterAConflict: a run starts between the checks and the write.
func TestDestroyChecksAgainAfterAConflict(t *testing.T) {
	s, c := newServer(t)
	changeConfig(t, c, allowDestroy)
	first := true
	hooked(s, c, func(_ string, o client.Object) error {
		if _, ok := o.(*smv1.StorageMirrorConfig); ok && first {
			first = false
			if err := c.Create(context.Background(), moduleWorkflow("sync-9", "aosp", "Running")); err != nil {
				t.Fatal(err)
			}
			return apierrors.NewConflict(schema.GroupResource{Resource: "storagemirrorconfigs"}, "default", errors.New("raw"))
		}
		return nil
	})
	if rec := do(t, s, "DELETE", destroyPath, "hapi", ""); rec.Code != 409 || !strings.Contains(rec.Body.String(), "sync-9") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if controller.VolumeDestroying(getConfig(t, c)) {
		t.Fatal("started")
	}
}

func TestRequestsWithoutAVolume(t *testing.T) {
	for state, mark := range map[string]func(*smv1.StorageMirrorConfig){"being destroyed": markDestroying, "is destroyed": markDestroyed} {
		purging := gitMirror("purging")
		purging.Spec.DeletionPolicy = smv1.DeletionPolicyDelete
		s, c := newServer(t, gitMirror("idle"), purging, catalogMap())
		changeConfig(t, c, mark)
		if err := c.Delete(context.Background(), purging); err != nil {
			t.Fatal(err)
		}
		var writes []string
		hooked(s, c, func(verb string, o client.Object) error {
			writes = append(writes, verb+" "+o.GetName())
			return nil
		})
		for _, call := range [][3]string{
			{"POST", "/api/v1/mirrors", `{"name":"new","kind":"git","git":{"url":"https://example.com/n.git"}}`},
			{"POST", "/api/v1/mirrors/idle/sync", ""},
			{"POST", "/api/v1/syncs", `{"all":true}`},
			{"POST", "/api/v1/syncs", `{"mirrors":["idle"]}`},
			{"POST", "/api/v1/import", `{"all":true}`},
			{"DELETE", "/api/v1/mirrors/idle?purge=true&confirm=idle", ""},
		} {
			rec := do(t, s, call[0], call[1], "hapi", call[2])
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), state) {
				t.Errorf("%s %s while the volume %s: %d %s", call[0], call[1], state, rec.Code, rec.Body)
			}
		}
		if rec := do(t, s, "POST", "/internal/v1/catalog", "agent", `{"metadataYaml":"horizon-mirrors: {}\n","usage":{}}`); rec.Code != 409 || rec.Header().Get("Retry-After") != "" {
			t.Errorf("catalog report: %d", rec.Code)
		}
		if len(writes) != 0 {
			t.Errorf("a refused request wrote %v", writes)
		}
		// A delete without purge works, also for a purge that hangs.
		for _, name := range []string{"idle", "purging"} {
			if rec := do(t, s, "DELETE", "/api/v1/mirrors/"+name, "hapi", ""); rec.Code != http.StatusAccepted {
				t.Errorf("delete of %s while the volume %s: %d %s", name, state, rec.Code, rec.Body)
			}
			var m smv1.StorageMirror
			if err := c.Get(context.Background(), client.ObjectKey{Namespace: "horizon", Name: name}, &m); err != nil {
				t.Fatal(err)
			}
			if m.DeletionTimestamp.IsZero() || m.Spec.DeletionPolicy != smv1.DeletionPolicyRetain {
				t.Errorf("%s is not released: %+v", name, m.Spec)
			}
		}
		if dirs := getConfig(t, c).Status.UnregisteredDirectories; len(dirs) != 0 {
			t.Errorf("unregistered %v", dirs)
		}
	}
}

// TestVolumeAnswerFollowsTheAnnotations: the status is older than the start or the end of a destroy.
func TestVolumeAnswerFollowsTheAnnotations(t *testing.T) {
	s, c := newServer(t)
	changeConfig(t, c, func(cfg *smv1.StorageMirrorConfig) {
		markDestroying(cfg)
		cfg.Status.Volume.Phase = "Ready"
		controller.SetConfigCondition(&cfg.Status, "VolumeReady", metav1.ConditionTrue, "Ready", 1)
	})
	for _, path := range []string{"/api/v1/volume", "/api/v1/config"} {
		body := do(t, s, "GET", path, "hapi", "").Body.String()
		if !strings.Contains(body, `"phase":"Destroying"`) || !strings.Contains(body, `"type":"VolumeDestroying"`) || strings.Contains(body, `"reason":"Ready"`) {
			t.Errorf("%s: %s", path, body)
		}
	}
}

type noDispatcher struct{ sent int }

func (d *noDispatcher) Dispatch(context.Context, dispatch.Request) (string, error) {
	d.sent++
	return "id", nil
}

func TestDestroyThenRecreate(t *testing.T) {
	ctx := context.Background()
	s, c := newServer(t, append(moduleVolume(), catalogMap())...)
	changeConfig(t, c, func(cfg *smv1.StorageMirrorConfig) {
		allowDestroy(cfg)
		cfg.Status.UnregisteredDirectories = []string{"old"}
	})
	d := &noDispatcher{}
	r := &controller.ConfigReconciler{Client: c, Namespace: "horizon", WorkflowNamespace: "workflows", ProjectID: "proj-1", Dispatcher: d}
	s.Destroyer = r
	reconcile := func() {
		t.Helper()
		if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKey{Namespace: "horizon", Name: "default"}}); err != nil {
			t.Fatal(err)
		}
	}
	if rec := do(t, s, "DELETE", destroyPath, "hapi", ""); rec.Code != 202 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	reconcile()
	if rec := do(t, s, "POST", recreatePath, "hapi", ""); rec.Code != 202 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	reconcile()
	inst := &unstructured.Unstructured{}
	inst.SetGroupVersionKind(volume.FilestoreGVK)
	if err := c.Get(ctx, client.ObjectKey{Namespace: "horizon", Name: volume.FilestoreInstanceName}, inst); err != nil {
		t.Fatal(err)
	}
	if inst.GetAnnotations()[volume.AnnotationDeletionPolicy] != volume.DeletionPolicyAbandon {
		t.Fatalf("new instance: %v", inst.GetAnnotations())
	}
	_ = unstructured.SetNestedSlice(inst.Object, []interface{}{map[string]interface{}{"type": "Ready", "status": "True"}}, "status", "conditions")
	_ = unstructured.SetNestedSlice(inst.Object, []interface{}{map[string]interface{}{"ipAddresses": []interface{}{"10.1.1.1"}}}, "status", "networks")
	if err := c.Update(ctx, inst); err != nil {
		t.Fatal(err)
	}
	reconcile()
	cfg := getConfig(t, c)
	left, err := controller.VolumeRemains(ctx, c, cfg)
	if err != nil || len(left) != 5 || d.sent != 1 || cfg.Status.Volume.Phase != "Ready" || len(cfg.Status.UnregisteredDirectories) != 0 || hasCatalog(c) {
		t.Fatalf("%v, %v, %d volume-init, %+v", err, left, d.sent, cfg.Status)
	}
	if rec := do(t, s, "POST", "/api/v1/mirrors", "hapi", `{"name":"new","kind":"git","git":{"url":"https://example.com/n.git"}}`); rec.Code != 201 {
		t.Fatalf("create on the new volume: %d %s", rec.Code, rec.Body)
	}
	// The first confirmation does not hold for the new volume.
	if _, ok := cfg.Annotations[controller.AnnotationDestroyInstance]; ok {
		t.Fatalf("%v", cfg.Annotations)
	}
	if rec := do(t, s, "DELETE", destroyPath, "hapi", ""); rec.Code != 409 || answer(t, rec)["reason"] != "RunsActive" {
		t.Fatalf("second destroy: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, s, "DELETE", destroyPath+"&force=true", "hapi", ""); rec.Code != 202 || !controller.VolumeDestroyed(getConfig(t, c)) {
		t.Fatalf("second destroy: %d %s", rec.Code, rec.Body)
	}
}
