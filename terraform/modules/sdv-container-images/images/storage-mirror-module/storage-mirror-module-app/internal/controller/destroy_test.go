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
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/catalog"
	"storage-mirror-module/internal/dispatch"
	"storage-mirror-module/internal/volume"
)

const testFinalizer = "test/hold"

func destroying(cfg *smv1.StorageMirrorConfig) *smv1.StorageMirrorConfig {
	cfg.Spec.Volume.AllowDestroy = true
	cfg.Annotations = map[string]string{AnnotationDestroyInProgress: "true", AnnotationDestroyInstance: volume.InstanceID(cfg.Spec.Volume),
		AnnotationDestroyRequestedBy: "jane", "other": "kept"}
	return cfg
}

func boundClaim(c volume.Consumer) *corev1.PersistentVolumeClaim {
	pvc := volume.PersistentVolumeClaim(c)
	pvc.Spec.VolumeName = c.PVName
	return pvc
}

// provisioned returns the objects of a ready volume; hold keeps deleted ones until the test releases them.
func provisioned(cfg *smv1.StorageMirrorConfig, hold bool) []client.Object {
	inst := volume.FilestoreInstance("horizon", "proj-1", cfg.Spec.Volume)
	kccReady("True", "UpToDate", "")(inst)
	objs := []client.Object{inst}
	for _, c := range volume.Consumers(cfg.Spec) {
		objs = append(objs, volume.PersistentVolume(c, cfg.Spec.Volume, "10.9.9.9"), boundClaim(c))
	}
	if hold {
		for _, o := range objs {
			o.SetFinalizers([]string{testFinalizer})
		}
	}
	m := mirror()
	m.Finalizers = []string{smv1.Finalizer}
	m.Spec.DeletionPolicy = smv1.DeletionPolicyDelete
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: catalog.ConfigMapName, Namespace: "horizon"}}
	return append(objs, m, cm)
}

type destroyFixture struct {
	*volumeFixture
	fail func(verb string, o client.Object) error
}

// newDestroyFixture has a volume in the cluster. fail can refuse a write.
func newDestroyFixture(t *testing.T, objs ...client.Object) *destroyFixture {
	f := &destroyFixture{}
	check := func(verb string, o client.Object) error {
		if f.fail == nil {
			return nil
		}
		return f.fail(verb, o)
	}
	f.volumeFixture = newVolumeFixture(t, interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.CreateOption) error {
			if err := check("create", o); err != nil {
				return err
			}
			return c.Create(ctx, o, opts...)
		},
		Update: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.UpdateOption) error {
			if err := check("update", o); err != nil {
				return err
			}
			return c.Update(ctx, o, opts...)
		},
		Patch: func(ctx context.Context, c client.WithWatch, o client.Object, p client.Patch, opts ...client.PatchOption) error {
			if err := check("patch", o); err != nil {
				return err
			}
			return c.Patch(ctx, o, p, opts...)
		},
		Delete: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.DeleteOption) error {
			if err := check("delete", o); err != nil {
				return err
			}
			return c.Delete(ctx, o, opts...)
		},
	}, objs...)
	return f
}

// restart replaces the reconciler, so nothing can be kept in memory.
func (f *destroyFixture) restart() {
	f.r = &ConfigReconciler{Client: f.c, Namespace: "horizon", WorkflowNamespace: "workflows", ProjectID: "proj-1", Dispatcher: f.d,
		Recorder: f.events, Now: func() time.Time { return f.now }}
}

func kindOf(o client.Object) string {
	switch o := o.(type) {
	case *unstructured.Unstructured:
		return o.GetKind()
	case *corev1.PersistentVolume:
		return "PersistentVolume"
	case *corev1.PersistentVolumeClaim:
		return "PersistentVolumeClaim"
	case *corev1.ConfigMap:
		return "ConfigMap"
	case *smv1.StorageMirror:
		return "StorageMirror"
	case *smv1.StorageMirrorConfig:
		return "StorageMirrorConfig"
	}
	return "?"
}

func (f *destroyFixture) objects(kind string) []client.Object {
	f.t.Helper()
	ctx := context.Background()
	var out []client.Object
	var err error
	switch kind {
	case "PersistentVolume":
		var l corev1.PersistentVolumeList
		err = f.c.List(ctx, &l)
		for i := range l.Items {
			out = append(out, &l.Items[i])
		}
	case "PersistentVolumeClaim":
		var l corev1.PersistentVolumeClaimList
		err = f.c.List(ctx, &l)
		for i := range l.Items {
			out = append(out, &l.Items[i])
		}
	case "StorageMirror":
		var l smv1.StorageMirrorList
		err = f.c.List(ctx, &l)
		for i := range l.Items {
			out = append(out, &l.Items[i])
		}
	case "ConfigMap":
		var l corev1.ConfigMapList
		err = f.c.List(ctx, &l)
		for i := range l.Items {
			out = append(out, &l.Items[i])
		}
	default:
		inst, ierr := filestoreInstance(ctx, f.c, "horizon")
		err = ierr
		if inst != nil {
			out = append(out, inst)
		}
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return out
}

// deleted counts the objects of a kind that are being deleted, and all of them.
func (f *destroyFixture) deleted(kind string) (int, int) {
	n, objs := 0, f.objects(kind)
	for _, o := range objs {
		if !o.GetDeletionTimestamp().IsZero() {
			n++
		}
	}
	return n, len(objs)
}

// release removes the finalizers of the objects that are being deleted.
func (f *destroyFixture) release(kind string) {
	f.t.Helper()
	for _, o := range f.objects(kind) {
		if !o.GetDeletionTimestamp().IsZero() {
			o.SetFinalizers(nil)
			if err := f.c.Update(context.Background(), o); err != nil {
				f.t.Fatal(err)
			}
		}
	}
}

func (f *destroyFixture) policy() string {
	f.t.Helper()
	objs := f.objects("FilestoreInstance")
	if len(objs) == 0 {
		return "gone"
	}
	return objs[0].GetAnnotations()[volume.AnnotationDeletionPolicy]
}

// consistent checks the invariant of the state: at most one annotation, and conditions and phase that agree with it.
func (f *destroyFixture) consistent(cfg *smv1.StorageMirrorConfig) {
	f.t.Helper()
	running, done := cfg.Annotations[AnnotationDestroyInProgress] != "", cfg.Annotations[AnnotationVolumeDestroyed] != ""
	step := meta.FindStatusCondition(cfg.Status.Conditions, conditionDestroying)
	failed := meta.FindStatusCondition(cfg.Status.Conditions, conditionDestroyFailed)
	phase := cfg.Status.Volume.Phase
	ok := !(running && done) && (step != nil) == running && (failed == nil || running) && (phase == phaseDestroying) == running && (phase == phaseDestroyed) == done
	if !ok || cfg.Annotations["other"] != "kept" {
		f.t.Fatalf("contradiction: annotations %v, phase %s, step %+v, failed %+v", cfg.Annotations, phase, step, failed)
	}
}

func (f *destroyFixture) pass(wantStep string) *smv1.StorageMirrorConfig {
	f.t.Helper()
	f.restart()
	cfg := f.step(time.Second)
	f.consistent(cfg)
	if wantStep == "" {
		if !VolumeDestroyed(cfg) {
			f.t.Fatalf("not destroyed: %+v", cfg.Status.Conditions)
		}
		return cfg
	}
	f.wantCondition(cfg, conditionDestroying, wantStep)
	return cfg
}

// TestDestroyWaitsForEveryStep: nothing of a later step is touched while an earlier one waits, with a restart before every pass.
func TestDestroyWaitsForEveryStep(t *testing.T) {
	cfg := destroying(config())
	f := newDestroyFixture(t, append(provisioned(cfg, true), cfg)...)
	want := func(claims, pvs, instances int, policy string, mirrors int) {
		t.Helper()
		c, _ := f.deleted("PersistentVolumeClaim")
		p, _ := f.deleted("PersistentVolume")
		i, _ := f.deleted("FilestoreInstance")
		m, _ := f.deleted("StorageMirror")
		if c != claims || p != pvs || i != instances || m != mirrors || f.policy() != policy {
			t.Fatalf("being deleted: %d claims, %d PVs, %d instances (policy %s), %d mirrors", c, p, i, f.policy(), m)
		}
	}
	for i := 0; i < 2; i++ {
		f.pass(stepDeleteClaims)
		want(3, 0, 0, volume.DeletionPolicyAbandon, 0)
	}
	f.release("PersistentVolumeClaim")
	for i := 0; i < 2; i++ {
		f.pass(stepDeleteVolumes)
		want(0, 3, 0, volume.DeletionPolicyAbandon, 0)
		if _, n := f.deleted("ConfigMap"); n != 1 {
			t.Fatal("catalog removed before the PVs were gone")
		}
	}
	f.release("PersistentVolume")
	for i := 0; i < 2; i++ {
		f.pass(stepDeleteInstance)
		want(0, 0, 1, volume.DeletionPolicyDelete, 1)
	}
	m := f.objects("StorageMirror")[0].(*smv1.StorageMirror)
	if m.Spec.DeletionPolicy != smv1.DeletionPolicyRetain || m.Annotations[smv1.AnnotationDeleteRequestedBy] != "jane" {
		t.Fatalf("mirror not released: %+v", m)
	}
	if _, n := f.deleted("ConfigMap"); n != 0 {
		t.Fatal("catalog snapshot kept")
	}
	f.release("FilestoreInstance")
	got := f.pass("")
	if got.Annotations[AnnotationDestroyRequestedBy] != "" || got.Status.Volume != (smv1.VolumeStatus{Phase: phaseDestroyed}) {
		t.Fatalf("%v %+v", got.Annotations, got.Status.Volume)
	}
	f.wantCondition(got, "VolumeReady", "Destroyed")
	f.pass("")
	if _, n := f.deleted("FilestoreInstance"); n != 0 || len(f.d.reqs) != 0 {
		t.Fatal("a destroyed volume was provisioned")
	}
	f.wantEvents()
}

// TestDestroyResumesAfterAFailureAtEveryStep fails one write of each step. The destroy stops there, names the step without the
// raw text, and a new process goes on from it.
func TestDestroyResumesAfterAFailureAtEveryStep(t *testing.T) {
	raw := errors.New("dial tcp 10.0.0.1:443: refused")
	for _, tc := range []struct {
		name, verb, kind, step string
		untouched              []string // kinds of later steps
	}{
		{"stop a run", "patch", "Workflow", stepStopRuns, []string{"PersistentVolumeClaim", "PersistentVolume", "StorageMirror", "ConfigMap", "FilestoreInstance"}},
		{"delete a claim", "delete", "PersistentVolumeClaim", stepDeleteClaims, []string{"PersistentVolume", "StorageMirror", "ConfigMap", "FilestoreInstance"}},
		{"delete a PV", "delete", "PersistentVolume", stepDeleteVolumes, []string{"StorageMirror", "ConfigMap", "FilestoreInstance"}},
		{"patch a mirror", "patch", "StorageMirror", stepReleaseMirrors, []string{"ConfigMap", "FilestoreInstance"}},
		{"delete a mirror", "delete", "StorageMirror", stepReleaseMirrors, []string{"ConfigMap", "FilestoreInstance"}},
		{"delete the catalog", "delete", "ConfigMap", stepReleaseMirrors, []string{"FilestoreInstance"}},
		{"set the policy", "update", "FilestoreInstance", stepSetPolicy, []string{"FilestoreInstance"}},
		{"delete the instance", "delete", "FilestoreInstance", stepDeleteInstance, nil},
		{"set the destroyed annotation", "patch", "StorageMirrorConfig", stepDeleteInstance, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := destroying(config())
			f := newDestroyFixture(t, append(provisioned(cfg, false), cfg, workflow("sync-1", dispatch.TemplateSync, "aosp", "r1", "Running", now))...)
			f.fail = func(verb string, o client.Object) error {
				if verb == tc.verb && kindOf(o) == tc.kind {
					return raw
				}
				return nil
			}
			for i := 0; i < 2; i++ {
				got := f.pass(tc.step)
				f.wantCondition(got, conditionDestroyFailed, tc.step)
				if c := meta.FindStatusCondition(got.Status.Conditions, conditionDestroyFailed); c.Status != metav1.ConditionTrue || strings.Contains(c.Message, "10.0.0.1") {
					t.Fatalf("%+v", c)
				}
				for _, kind := range tc.untouched {
					if gone, n := f.deleted(kind); gone != 0 || n == 0 {
						t.Fatalf("%s was deleted before %s has succeeded", kind, tc.step)
					}
				}
				if len(tc.untouched) > 0 && f.policy() != volume.DeletionPolicyAbandon {
					t.Fatal("the deletion policy was changed too early")
				}
			}
			if e := <-f.events.Events; !strings.Contains(e, raw.Error()) || !strings.Contains(e, conditionDestroyFailed) && !strings.Contains(e, tc.step) {
				t.Fatalf("event %q", e)
			}
			f.fail = nil
			f.pass("")
			for _, kind := range []string{"PersistentVolumeClaim", "PersistentVolume", "ConfigMap", "FilestoreInstance"} {
				if _, n := f.deleted(kind); n != 0 {
					t.Fatalf("%d %s left", n, kind)
				}
			}
		})
	}
}

func TestDestroyInstanceWithoutAnnotations(t *testing.T) {
	cfg := destroying(config())
	inst := volume.FilestoreInstance("horizon", "proj-1", cfg.Spec.Volume)
	inst.SetAnnotations(nil)
	inst.SetFinalizers([]string{testFinalizer})
	f := newDestroyFixture(t, cfg, inst)
	f.pass(stepDeleteInstance)
	if n, _ := f.deleted("FilestoreInstance"); n != 1 || f.policy() != volume.DeletionPolicyDelete {
		t.Fatalf("%d deleted, policy %q", n, f.policy())
	}
}

// TestDestroyPausesWithoutTheGitKey: allowDestroy taken back during a destroy.
func TestDestroyPausesWithoutTheGitKey(t *testing.T) {
	cfg := destroying(config())
	cfg.Spec.Volume.AllowDestroy = false
	f := newDestroyFixture(t, append(provisioned(cfg, true), cfg)...)
	got := f.pass(stepDeleteClaims)
	f.wantCondition(got, conditionDestroyFailed, reasonDestroyNotAllowed)
	if n, _ := f.deleted("PersistentVolumeClaim"); n != 0 {
		t.Fatal("claims deleted")
	}

	// Stopped between the policy and the delete: the policy goes back.
	cfg = destroying(config())
	cfg.Spec.Volume.AllowDestroy = false
	inst := volume.FilestoreInstance("horizon", "proj-1", cfg.Spec.Volume)
	inst.SetAnnotations(map[string]string{volume.AnnotationDeletionPolicy: volume.DeletionPolicyDelete})
	inst.SetFinalizers([]string{testFinalizer})
	f = newDestroyFixture(t, cfg, inst)
	f.wantCondition(f.pass(stepSetPolicy), conditionDestroyFailed, reasonDestroyNotAllowed)
	if n, _ := f.deleted("FilestoreInstance"); n != 0 || f.policy() != volume.DeletionPolicyAbandon {
		t.Fatalf("%d deleted, policy %s", n, f.policy())
	}
	// Allowed again: it goes on.
	allow := func(v bool) {
		cur := f.config()
		cur.Spec.Volume.AllowDestroy = v
		if err := f.c.Update(context.Background(), cur); err != nil {
			t.Fatal(err)
		}
	}
	allow(true)
	f.pass(stepDeleteInstance)
	// The delete cannot be called back. The destroy still ends.
	allow(false)
	f.pass(stepDeleteInstance)
	if f.policy() != volume.DeletionPolicyDelete {
		t.Fatal("policy of an instance that is being deleted was changed")
	}
	f.release("FilestoreInstance")
	f.pass("")
}

func (f *destroyFixture) config() *smv1.StorageMirrorConfig {
	f.t.Helper()
	cfg := &smv1.StorageMirrorConfig{}
	if err := f.c.Get(context.Background(), client.ObjectKey{Namespace: "horizon", Name: "default"}, cfg); err != nil {
		f.t.Fatal(err)
	}
	return cfg
}

func TestDestroyReportsAFailedInstanceDelete(t *testing.T) {
	cfg := destroying(config())
	inst := volume.FilestoreInstance("horizon", "proj-1", cfg.Spec.Volume)
	inst.SetFinalizers([]string{testFinalizer})
	f := newDestroyFixture(t, cfg, inst)
	f.pass(stepDeleteInstance)
	f.instance(kccReady("False", "Deleting", "in progress"))
	if c := meta.FindStatusCondition(f.pass(stepDeleteInstance).Status.Conditions, conditionDestroyFailed); c != nil {
		t.Fatalf("a running delete is no failure: %+v", c)
	}
	f.instance(kccReady("False", "DeleteFailed", "googleapi: Error 403 in project proj-1"))
	f.wantCondition(f.pass(stepDeleteInstance), conditionDestroyFailed, stepDeleteInstance)
	f.wantEvents("googleapi: Error 403 in project proj-1")
	f.instance(kccReady("False", "Deleting", "in progress"))
	if c := meta.FindStatusCondition(f.pass(stepDeleteInstance).Status.Conditions, conditionDestroyFailed); c != nil {
		t.Fatalf("failure kept: %+v", c)
	}
}

// TestDestroyTakesOnlyTheObjectsOfTheVolume includes the claim and PV of a Jenkins consumer that was switched off.
func TestDestroyTakesOnlyTheObjectsOfTheVolume(t *testing.T) {
	cfg := destroying(config())
	objs := provisioned(cfg, false)
	cfg.Spec.Consumers.Jenkins.Enabled = false
	module := map[string]string{smv1.LabelModule: smv1.ModuleName}
	pv := func(name, instance string, labels map[string]string) *corev1.PersistentVolume {
		return &corev1.PersistentVolume{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels},
			Spec: corev1.PersistentVolumeSpec{PersistentVolumeSource: corev1.PersistentVolumeSource{CSI: &corev1.CSIPersistentVolumeSource{
				Driver: volume.CSIDriver, VolumeHandle: "modeInstance/europe-west1-d/" + instance + "/mirror"}}}}
	}
	claim := func(ns, name, pv string, labels map[string]string) *corev1.PersistentVolumeClaim {
		return &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name, Labels: labels}, Spec: corev1.PersistentVolumeClaimSpec{VolumeName: pv}}
	}
	others := []client.Object{
		pv("storage-mirror-other", "another-instance", module),
		pv("storage-mirror-copy", "another-instance", nil),
		claim("workflows", "on-other-instance", "storage-mirror-other", module),
		claim("workflows", "storage-mirror-scratch", "", nil),
		claim("jenkins", "jenkins-home", "", nil),
		claim("elsewhere", "storage-mirror-rw", "", module),
	}
	f := newDestroyFixture(t, append(append(objs, others...), cfg)...)
	f.pass("")
	var left []string
	for _, o := range append(f.objects("PersistentVolume"), f.objects("PersistentVolumeClaim")...) {
		left = append(left, o.GetName())
	}
	slices.Sort(left)
	if got := strings.Join(left, " "); got != "jenkins-home on-other-instance storage-mirror-copy storage-mirror-other storage-mirror-rw storage-mirror-scratch" {
		t.Fatalf("left: %s", got)
	}
}

func shutdown(t *testing.T, c client.Client, name string) string {
	t.Helper()
	wf := workflow(name, "", "", "", "", now)
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: "workflows", Name: name}, wf); err != nil {
		t.Fatal(err)
	}
	s, _, _ := unstructured.NestedString(wf.Object, "spec", "shutdown")
	return s
}

func TestDestroyStopsRuns(t *testing.T) {
	foreign := workflow("build-1", "aaos-builder", "", "", "Running", now)
	foreign.SetLabels(nil)
	cfg := destroying(config())
	f := newDestroyFixture(t, append(provisioned(cfg, true), cfg, foreign,
		workflow("sync-1", dispatch.TemplateSync, "aosp", "r1", "Running", now),
		workflow("init-1", dispatch.TemplateVolumeInit, "", "r2", "Pending", now),
		workflow("sync-0", dispatch.TemplateSync, "aosp", "r0", "Succeeded", now))...)
	f.pass(stepDeleteClaims)
	for name, want := range map[string]string{"sync-1": "Stop", "init-1": "Stop", "sync-0": "", "build-1": ""} {
		if got := shutdown(t, f.c, name); got != want {
			t.Errorf("%s: shutdown %q, want %q", name, got, want)
		}
	}
	for _, kind := range []string{"PersistentVolumeClaim", "PersistentVolume", "FilestoreInstance"} {
		f.release(kind)
		f.pass(map[string]string{"PersistentVolumeClaim": stepDeleteVolumes, "PersistentVolume": stepDeleteInstance}[kind])
	}
	// Its event was sent before the destroy.
	if err := f.c.Create(context.Background(), workflow("late-1", dispatch.TemplateSync, "aosp", "r3", "Pending", now)); err != nil {
		t.Fatal(err)
	}
	res, err := f.r.Reconcile(context.Background(), ctrl.Request{NamespacedName: client.ObjectKey{Namespace: "horizon", Name: "default"}})
	if err != nil || res.RequeueAfter != destroyedPoll || shutdown(t, f.c, "late-1") != "Stop" {
		t.Fatalf("%v %v, late run %q", res, err, shutdown(t, f.c, "late-1"))
	}
}

// TestReconcileUnderWayDoesNotProvisionAgain starts the destroy, as the API of another process would, in the middle of a
// reconcile: right after it has looked at the object that it is about to create or change.
func TestReconcileUnderWayDoesNotProvisionAgain(t *testing.T) {
	for _, tc := range []struct {
		name, trigger string
		missing       []string // kinds the volume does not have yet
		stale         string   // kind that needs an update
	}{
		{"instance", "FilestoreInstance", []string{"FilestoreInstance", "PersistentVolume", "PersistentVolumeClaim"}, ""},
		{"change of the instance", "FilestoreInstance", nil, "FilestoreInstance"},
		{"PV", "PersistentVolume", []string{"PersistentVolume", "PersistentVolumeClaim"}, ""},
		{"size of the PV", "PersistentVolume", nil, "PersistentVolume"},
		{"claim", "PersistentVolume", []string{"PersistentVolumeClaim"}, ""},
		{"adoption", "ConfigMap", nil, "ConfigMap"},
		{"volume-init", "ConfigMap", []string{"ConfigMap"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config()
			cfg.Annotations = map[string]string{"other": "kept"}
			cfg.Spec.Volume.AllowDestroy = true
			cfg.Spec.AdoptExisting = true
			var objs []client.Object
			for _, o := range provisioned(cfg, false) {
				if slices.Contains(tc.missing, kindOf(o)) {
					continue
				}
				if tc.stale == kindOf(o) {
					switch o := o.(type) {
					case *unstructured.Unstructured:
						o.SetAnnotations(map[string]string{volume.AnnotationDeletionPolicy: volume.DeletionPolicyDelete})
					case *corev1.PersistentVolume:
						o.Spec.Capacity = corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Ti")}
					case *corev1.ConfigMap:
						o.Data = map[string]string{catalog.KeyMetadata: "horizon-mirrors:\n  found:\n    type: repo\n    manifest_url: u\n"}
					}
				}
				objs = append(objs, o)
			}
			started := false
			var c client.Client
			var writes []string
			note := func(verb string, o client.Object) {
				if started && kindOf(o) != "StorageMirrorConfig" {
					writes = append(writes, verb+" "+kindOf(o)+" "+o.GetName())
				}
			}
			f := newVolumeFixture(t, interceptor.Funcs{
				Get: func(ctx context.Context, w client.WithWatch, key client.ObjectKey, o client.Object, opts ...client.GetOption) error {
					err := w.Get(ctx, key, o, opts...)
					if kindOf(o) == tc.trigger && !started {
						started = true
						var cur smv1.StorageMirrorConfig
						if gerr := w.Get(ctx, client.ObjectKeyFromObject(cfg), &cur); gerr != nil {
							t.Fatal(gerr)
						}
						if serr := StartDestroy(ctx, w, &cur, "jane"); serr != nil {
							t.Fatal(serr)
						}
					}
					return err
				},
				Create: func(ctx context.Context, w client.WithWatch, o client.Object, opts ...client.CreateOption) error {
					note("create", o)
					return w.Create(ctx, o, opts...)
				},
				Update: func(ctx context.Context, w client.WithWatch, o client.Object, opts ...client.UpdateOption) error {
					note("update", o)
					return w.Update(ctx, o, opts...)
				},
			}, append(objs, cfg)...)
			c = f.c
			got := f.step(0)
			if !started || len(writes) != 0 || len(f.d.reqs) != 0 {
				t.Fatalf("destroy started %t; the reconcile went on with %q and %d dispatches", started, writes, len(f.d.reqs))
			}
			f.wantEvents()
			if !VolumeDestroying(got) || got.Status.Volume.Phase == "Ready" {
				t.Fatalf("%v %+v", got.Annotations, got.Status.Volume)
			}
			// The next reconcile finishes the destroy.
			if got = f.step(time.Second); !VolumeDestroyed(got) {
				left, _ := VolumeRemains(context.Background(), c, got)
				t.Fatalf("not destroyed, left %v: %+v", left, got.Status.Conditions)
			}
		})
	}
}

// blockingDispatcher holds a reconcile in the call of the events webhook.
type blockingDispatcher struct{ entered, leave chan struct{} }

func (b *blockingDispatcher) Dispatch(context.Context, dispatch.Request) (string, error) {
	close(b.entered)
	<-b.leave
	return "id", nil
}

func TestDestroyPassAndReconcileDoNotOverlap(t *testing.T) {
	cfg := config()
	cfg.Annotations = map[string]string{"other": "kept"}
	cfg.Spec.Volume.AllowDestroy = true
	objs := slices.DeleteFunc(provisioned(cfg, false), func(o client.Object) bool { return kindOf(o) == "ConfigMap" })
	f := newDestroyFixture(t, append(objs, cfg)...)
	b := &blockingDispatcher{entered: make(chan struct{}), leave: make(chan struct{})}
	f.r.Dispatcher = b
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = f.r.Reconcile(context.Background(), ctrl.Request{NamespacedName: client.ObjectKey{Namespace: "horizon", Name: "default"}})
	}()
	<-b.entered
	if err := StartDestroy(context.Background(), f.c, f.config(), "jane"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	p, err := f.r.ContinueDestroy(ctx)
	if err != nil || p.Done || p.Step != stepStopRuns {
		t.Fatalf("%+v %v", p, err)
	}
	if n, all := f.deleted("PersistentVolumeClaim"); n != 0 || all != 3 {
		t.Fatal("a pass ran during the reconcile")
	}
	close(b.leave)
	<-done
	// The status written by that reconcile does not hide the destroy.
	f.consistent(f.config())
	if p, err := f.r.ContinueDestroy(context.Background()); err != nil || !p.Done {
		t.Fatalf("%+v %v", p, err)
	}
	f.consistent(f.config())
	if p, err := f.r.ContinueDestroy(context.Background()); err != nil || !p.Done {
		t.Fatalf("after the end: %+v %v", p, err)
	}
}

// TestInstanceIsKeptWithoutADestroy: no reconcile outside a confirmed destroy deletes the instance or lets it be deleted.
func TestInstanceIsKeptWithoutADestroy(t *testing.T) {
	for name, change := range map[string]func(*smv1.StorageMirrorConfig){
		"ready":            func(*smv1.StorageMirrorConfig) {},
		"adopted":          func(cfg *smv1.StorageMirrorConfig) { cfg.Spec.Volume.ExistingInstance = "pvc-1234" },
		"allowed":          func(cfg *smv1.StorageMirrorConfig) { cfg.Spec.Volume.AllowDestroy = true },
		"destroyed before": func(cfg *smv1.StorageMirrorConfig) { cfg.Annotations[AnnotationVolumeDestroyed] = "true" },
		"key only half": func(cfg *smv1.StorageMirrorConfig) {
			cfg.Annotations[AnnotationDestroyInProgress] = "true"
			cfg.Spec.Volume.AllowDestroy = false
		},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := config()
			cfg.Annotations = map[string]string{"other": "kept"}
			change(cfg)
			f := newDestroyFixture(t, append(provisioned(cfg, true), cfg)...)
			f.fail = func(verb string, o client.Object) error {
				if verb == "delete" {
					t.Errorf("%s %s", verb, kindOf(o))
				}
				return nil
			}
			for i := 0; i < 3; i++ {
				f.step(time.Minute)
			}
			if f.policy() != volume.DeletionPolicyAbandon {
				t.Fatalf("policy %s", f.policy())
			}
		})
	}
}

func TestDestroyOfAnotherInstanceStops(t *testing.T) {
	cfg := config()
	inst := volume.FilestoreInstance("horizon", "proj-1", cfg.Spec.Volume)
	cfg.Spec.Volume.ExistingInstance = "pvc-1234"
	f := newDestroyFixture(t, destroying(cfg), inst)
	f.wantCondition(f.pass(stepSetPolicy), conditionDestroyFailed, RefusedOtherInstance)
	if n, _ := f.deleted("FilestoreInstance"); n != 0 || f.policy() != volume.DeletionPolicyAbandon {
		t.Fatal("the other instance was touched")
	}
}

// TestStartDestroyIsOneWrite: bound to the config that was checked, and never with both annotations.
func TestStartDestroyIsOneWrite(t *testing.T) {
	ctx := context.Background()
	cfg := config()
	cfg.Annotations = map[string]string{"other": "kept", AnnotationVolumeDestroyed: "true"}
	f := newDestroyFixture(t, cfg)
	checked, cur := f.config(), f.config()
	cur.Spec.Volume.AllowDestroy = !cur.Spec.Volume.AllowDestroy
	if err := f.c.Update(ctx, cur); err != nil {
		t.Fatal(err)
	}
	if err := StartDestroy(ctx, f.c, checked, "jane"); !apierrors.IsConflict(err) || VolumeDestroying(f.config()) {
		t.Fatalf("started from an old config: %v", err)
	}
	if err := StartDestroy(ctx, f.c, f.config(), "jane"); err != nil {
		t.Fatal(err)
	}
	ann := f.config().Annotations
	if _, both := ann[AnnotationVolumeDestroyed]; both || ann[AnnotationDestroyInProgress] != "true" || ann[AnnotationDestroyRequestedBy] != "jane" || ann["other"] != "kept" {
		t.Fatalf("%v", ann)
	}
}

func TestVolumeStateOfAnnotations(t *testing.T) {
	for _, tc := range []struct {
		progress, destroyed   string
		isDestroying, isGone  bool
		refusal, phase, ready string
	}{
		{"", "", false, false, "", "Provisioning", "Provisioning"},
		{"true", "", true, false, "the volume is being destroyed", phaseDestroying, "Destroying"},
		{"", "true", false, true, "the volume is destroyed; recreate it first", phaseDestroyed, "Destroyed"},
		// Set by hand: the destroy goes on and ends in a clean state.
		{"true", "true", true, false, "the volume is being destroyed", phaseDestroying, "Destroying"},
	} {
		cfg := config()
		cfg.Annotations = map[string]string{AnnotationDestroyInProgress: tc.progress, AnnotationVolumeDestroyed: tc.destroyed}
		if VolumeDestroying(cfg) != tc.isDestroying || VolumeDestroyed(cfg) != tc.isGone || VolumeRefusal(cfg) != tc.refusal {
			t.Errorf("%+v: %t %t %q", tc, VolumeDestroying(cfg), VolumeDestroyed(cfg), VolumeRefusal(cfg))
		}
		// From a status of each earlier state.
		for _, before := range []string{"Ready", phaseDestroying, phaseDestroyed} {
			st := smv1.StorageMirrorConfigStatus{Volume: smv1.VolumeStatus{Phase: before}}
			setDestroyStep(&st, stepDeleteVolumes, true, 1)
			AlignDestroyStatus(cfg, &st)
			ready := meta.FindStatusCondition(st.Conditions, "VolumeReady")
			step := meta.FindStatusCondition(st.Conditions, conditionDestroying)
			if tc.phase == "Provisioning" && before == "Ready" {
				if st.Volume.Phase != "Ready" || step != nil {
					t.Errorf("a normal status was changed: %+v", st)
				}
				continue
			}
			if st.Volume.Phase != tc.phase || ready == nil || ready.Reason != tc.ready || (step != nil) != tc.isDestroying {
				t.Errorf("%+v from %s: %+v", tc, before, st)
			}
		}
	}
}

// goneFixture is a mirror reconciler whose cache has not seen that the volume is being destroyed or is destroyed.
func goneFixture(t *testing.T, annotation string, m *smv1.StorageMirror) (*MirrorReconciler, client.Client, *fakeDispatcher) {
	t.Helper()
	live := config()
	live.Annotations = map[string]string{annotation: "true"}
	c := fake.NewClientBuilder().WithScheme(testScheme()).WithObjects(live, m).WithStatusSubresource(&smv1.StorageMirror{}, &smv1.StorageMirrorConfig{}).Build()
	cached := interceptor.NewClient(c, interceptor.Funcs{Get: func(ctx context.Context, w client.WithWatch, key client.ObjectKey, o client.Object, opts ...client.GetOption) error {
		if cfg, ok := o.(*smv1.StorageMirrorConfig); ok {
			config().DeepCopyInto(cfg)
			return nil
		}
		return w.Get(ctx, key, o, opts...)
	}})
	d := &fakeDispatcher{}
	return &MirrorReconciler{Client: cached, APIReader: c, Namespace: "horizon", WorkflowNamespace: "workflows", Dispatcher: d, Now: func() time.Time { return now }}, c, d
}

func TestNoRunIsStartedWithoutAVolume(t *testing.T) {
	ctx := context.Background()
	for _, annotation := range []string{AnnotationDestroyInProgress, AnnotationVolumeDestroyed} {
		create := mirror()
		create.Annotations[AnnotationSyncRequestID] = "c1"
		sync := mirror()
		sync.Status.Phase = smv1.PhaseReady
		sync.Annotations[smv1.AnnotationSyncRequestedAt] = now.Format(time.RFC3339Nano)
		sync.Annotations[AnnotationSyncRequestID] = "s1"
		for name, m := range map[string]*smv1.StorageMirror{"create": create, "sync": sync} {
			r, c, d := goneFixture(t, annotation, m)
			var got smv1.StorageMirror
			for i := 0; i < 3; i++ {
				if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(m)}); err != nil {
					t.Fatal(err)
				}
			}
			if err := c.Get(ctx, client.ObjectKeyFromObject(m), &got); err != nil {
				t.Fatal(err)
			}
			cond := meta.FindStatusCondition(got.Status.Conditions, conditionDispatched)
			if len(d.reqs) != 0 || PendingRequest(&got) != "" || cond == nil || cond.Reason != reasonNoVolume {
				t.Errorf("%s with %s: %d dispatches, pending %q, %+v", name, annotation, len(d.reqs), PendingRequest(&got), cond)
			}
		}
	}
}

// TestPurgeWithoutAVolume: a purge gets no run. After the destroy the mirror goes by itself; during it, a delete without purge
// still releases it.
func TestPurgeWithoutAVolume(t *testing.T) {
	ctx := context.Background()
	purge := func() *smv1.StorageMirror {
		m := mirror()
		at := metav1.NewTime(now)
		m.Finalizers, m.DeletionTimestamp = []string{smv1.Finalizer}, &at
		m.Spec.DeletionPolicy = smv1.DeletionPolicyDelete
		return m
	}
	exists := func(c client.Client) bool {
		err := c.Get(ctx, client.ObjectKeyFromObject(mirror()), &smv1.StorageMirror{})
		if client.IgnoreNotFound(err) != nil {
			t.Fatal(err)
		}
		return !apierrors.IsNotFound(err)
	}
	run := func(r *MirrorReconciler) {
		t.Helper()
		if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(mirror())}); err != nil {
			t.Fatal(err)
		}
	}
	r, c, d := goneFixture(t, AnnotationVolumeDestroyed, purge())
	run(r)
	if !exists(c) || len(d.reqs) != 0 {
		t.Fatalf("stale cache: exists %t, %d dispatches", exists(c), len(d.reqs))
	}
	r.Client = c
	run(r)
	if exists(c) || len(d.reqs) != 0 {
		t.Fatal("the purge of a destroyed volume hangs")
	}

	// The cache still has the destroyed volume, but it was recreated: the purge is not dropped.
	r, c, d = goneFixture(t, "recreated", purge())
	r.Client = interceptor.NewClient(c.(client.WithWatch), interceptor.Funcs{Get: func(ctx context.Context, w client.WithWatch, key client.ObjectKey, o client.Object, opts ...client.GetOption) error {
		err := w.Get(ctx, key, o, opts...)
		if cfg, ok := o.(*smv1.StorageMirrorConfig); ok {
			cfg.Annotations = map[string]string{AnnotationVolumeDestroyed: "true"}
		}
		return err
	}})
	run(r)
	if !exists(c) || len(d.reqs) != 1 {
		t.Fatalf("recreated: exists %t, %d dispatches", exists(c), len(d.reqs))
	}

	r, c, d = goneFixture(t, AnnotationDestroyInProgress, purge())
	r.Client = c
	run(r)
	if !exists(c) || len(d.reqs) != 0 {
		t.Fatalf("exists %t, %d dispatches", exists(c), len(d.reqs))
	}
	var m smv1.StorageMirror
	_ = c.Get(ctx, client.ObjectKeyFromObject(mirror()), &m)
	m.Spec.DeletionPolicy = smv1.DeletionPolicyRetain
	if err := c.Update(ctx, &m); err != nil {
		t.Fatal(err)
	}
	run(r)
	if exists(c) {
		t.Fatal("not released")
	}
	var cfg smv1.StorageMirrorConfig
	if err := c.Get(ctx, client.ObjectKey{Namespace: "horizon", Name: "default"}, &cfg); err != nil || len(cfg.Status.UnregisteredDirectories) != 0 {
		t.Fatalf("%v %v", err, cfg.Status.UnregisteredDirectories)
	}
}

func TestSchedulerRestsWithoutAVolume(t *testing.T) {
	ctx := context.Background()
	for _, annotation := range []string{AnnotationDestroyInProgress, AnnotationVolumeDestroyed} {
		cfg := config()
		cfg.Spec.Schedules = []smv1.ScheduleSpec{{Name: "often", Cron: "* * * * *"}}
		cfg.Spec.ScheduleAll = &smv1.ScheduleAllSpec{Enabled: true, Cron: "* * * * *"}
		cfg.Annotations = map[string]string{annotation: "true"}
		m := mirror()
		m.Status.Phase = smv1.PhaseReady
		c := fake.NewClientBuilder().WithScheme(testScheme()).WithObjects(cfg, m).WithStatusSubresource(&smv1.StorageMirror{}, &smv1.StorageMirrorConfig{}).Build()
		at := now
		s := &Scheduler{Client: c, Namespace: "horizon", Now: func() time.Time { return at }, last: now.Add(-time.Hour)}
		requested := func() bool {
			var got smv1.StorageMirror
			if err := c.Get(ctx, client.ObjectKeyFromObject(m), &got); err != nil {
				t.Fatal(err)
			}
			return got.Annotations[smv1.AnnotationSyncRequestedAt] != "" || len(got.Status.Batches) != 0
		}
		if err := s.Tick(ctx); err != nil || requested() {
			t.Fatalf("%s: %v, requested %t", annotation, err, requested())
		}
		// Afterwards only new ticks count.
		var cur smv1.StorageMirrorConfig
		_ = c.Get(ctx, client.ObjectKeyFromObject(cfg), &cur)
		cur.Annotations = nil
		if err := c.Update(ctx, &cur); err != nil {
			t.Fatal(err)
		}
		at = now.Add(30 * time.Second)
		if err := s.Tick(ctx); err != nil || requested() {
			t.Fatalf("%s: a tick of the destroyed volume was made up for (%v)", annotation, err)
		}
		at = now.Add(time.Minute)
		if err := s.Tick(ctx); err != nil || !requested() {
			t.Fatalf("%s: %v, requested %t", annotation, err, requested())
		}
	}
}
