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
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/dispatch"
	"storage-mirror-module/internal/volume"
)

const instanceIP = "10.9.9.9"

func csiPV(name, driver, handle string, attributes map[string]string) *corev1.PersistentVolume {
	return &corev1.PersistentVolume{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: corev1.PersistentVolumeSpec{PersistentVolumeSource: corev1.PersistentVolumeSource{
		CSI: &corev1.CSIPersistentVolumeSource{Driver: driver, VolumeHandle: handle, VolumeAttributes: attributes}}}}
}

func nfsPV(name, server string) *corev1.PersistentVolume {
	return &corev1.PersistentVolume{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: corev1.PersistentVolumeSpec{PersistentVolumeSource: corev1.PersistentVolumeSource{
		NFS: &corev1.NFSVolumeSource{Server: server, Path: "/mirror"}}}}
}

// foreignPV is a PV of somebody else on the instance of the config.
func foreignPV(cfg *smv1.StorageMirrorConfig) *corev1.PersistentVolume {
	return csiPV("pvc-1234", volume.CSIDriver, "modeInstance/europe-west1-d/"+volume.InstanceID(cfg.Spec.Volume)+"/vol1", nil)
}

func setIP(inst *unstructured.Unstructured, ip string) {
	_ = unstructured.SetNestedSlice(inst.Object, []interface{}{map[string]interface{}{"ipAddresses": []interface{}{ip}}}, "spec", "networks")
}

// untouched: nothing of the volume, no mirror and no catalog was deleted, and the instance would survive its object.
func (f *destroyFixture) untouched() {
	f.t.Helper()
	for kind, want := range map[string]int{"PersistentVolumeClaim": 3, "PersistentVolume": 3, "FilestoreInstance": 1, "StorageMirror": 1, "ConfigMap": 1} {
		if gone, n := f.deleted(kind); gone != 0 || n < want {
			f.t.Errorf("%s: %d of %d being deleted, want at least %d", kind, gone, n, want)
		}
	}
	if f.policy() != volume.DeletionPolicyAbandon {
		f.t.Errorf("policy %s", f.policy())
	}
}

func (f *destroyFixture) annotate(change func(cfg *smv1.StorageMirrorConfig)) {
	f.t.Helper()
	cfg := f.config()
	change(cfg)
	if err := f.c.Update(context.Background(), cfg); err != nil {
		f.t.Fatal(err)
	}
}

// TestAnnotationAloneDestroysNothing: volume-destroy-in-progress was set by hand, or the name that was confirmed is another one.
func TestAnnotationAloneDestroysNothing(t *testing.T) {
	for name, confirmed := range map[string]string{"no name": "", "another name": "pvc-1234"} {
		t.Run(name, func(t *testing.T) {
			cfg := config()
			cfg.Spec.Volume.AllowDestroy = true
			cfg.Annotations = map[string]string{"other": "kept", AnnotationDestroyInProgress: "true"}
			if confirmed != "" {
				cfg.Annotations[AnnotationDestroyInstance] = confirmed
			}
			f := newDestroyFixture(t, append(provisioned(cfg, false), cfg, foreignPV(cfg), workflow("sync-1", dispatch.TemplateSync, "aosp", "r1", "Running", now))...)
			for i := 0; i < 3; i++ {
				f.restart()
				got := f.step(time.Minute)
				f.untouched()
				f.wantCondition(got, conditionDestroyFailed, reasonDestroyNotConfirmed)
				f.consistent(got)
			}
			if shutdown(t, f.c, "sync-1") != "" {
				t.Error("a run was stopped")
			}
			// Confirmed through the API: it goes on.
			if err := f.c.Delete(context.Background(), foreignPV(cfg)); err != nil {
				t.Fatal(err)
			}
			if err := StartDestroy(context.Background(), f.c, f.config(), "jane"); err != nil {
				t.Fatal(err)
			}
			if got := f.pass(""); got.Annotations[AnnotationDestroyInstance] != "" {
				t.Fatalf("%v", got.Annotations)
			}
		})
	}
}

// TestInstanceChangedDuringADestroy: the name in Git is not the confirmed one any more. Mirrors and catalog stay too.
func TestInstanceChangedDuringADestroy(t *testing.T) {
	cfg := config()
	cfg.Spec.Volume.AllowDestroy = true
	cfg.Annotations = map[string]string{"other": "kept"}
	f := newDestroyFixture(t, append(provisioned(cfg, true), cfg)...)
	if err := StartDestroy(context.Background(), f.c, f.config(), "jane"); err != nil {
		t.Fatal(err)
	}
	f.pass(stepDeleteClaims)
	f.annotate(func(cfg *smv1.StorageMirrorConfig) { cfg.Spec.Volume.ExistingInstance = "pvc-1234" })
	f.release("PersistentVolumeClaim")
	f.wantCondition(f.pass(stepDeleteClaims), conditionDestroyFailed, reasonDestroyNotConfirmed)
	if n, all := f.deleted("PersistentVolume"); n != 0 || all != 3 {
		t.Fatalf("%d of %d PVs being deleted", n, all)
	}
	// Corrected in Git: the first confirmation holds again.
	f.annotate(func(cfg *smv1.StorageMirrorConfig) { cfg.Spec.Volume.ExistingInstance = "" })
	f.pass(stepDeleteVolumes)
}

// TestInUseIsCheckedBeforeTheInstanceIsDeleted: a PV of somebody else appears while a confirmed destroy waits for the claims.
func TestInUseIsCheckedBeforeTheInstanceIsDeleted(t *testing.T) {
	ctx := context.Background()
	for name, foreign := range map[string]*corev1.PersistentVolume{
		"same instance":        foreignPV(config()),
		"nfs with the address": nfsPV("legacy", instanceIP),
	} {
		t.Run(name, func(t *testing.T) {
			cfg := config()
			cfg.Spec.Volume.AllowDestroy = true
			cfg.Annotations = map[string]string{"other": "kept"}
			objs := provisioned(cfg, true)
			setIP(objs[0].(*unstructured.Unstructured), instanceIP)
			f := newDestroyFixture(t, append(objs, cfg)...)
			if err := StartDestroy(ctx, f.c, f.config(), "jane"); err != nil {
				t.Fatal(err)
			}
			f.pass(stepDeleteClaims)
			if err := f.c.Create(ctx, foreign.DeepCopy()); err != nil {
				t.Fatal(err)
			}
			f.release("PersistentVolumeClaim")
			f.pass(stepDeleteVolumes)
			f.release("PersistentVolume")
			for i := 0; i < 2; i++ {
				got := f.pass(stepSetPolicy)
				f.wantCondition(got, conditionDestroyFailed, RefusedInUse)
				if n, _ := f.deleted("FilestoreInstance"); n != 0 || f.policy() != volume.DeletionPolicyAbandon {
					t.Fatalf("%d deleted, policy %s", n, f.policy())
				}
			}
			if err := f.c.Delete(ctx, foreign.DeepCopy()); err != nil {
				t.Fatal(err)
			}
			got := f.pass(stepDeleteInstance)
			if c := meta.FindStatusCondition(got.Status.Conditions, conditionDestroyFailed); c != nil {
				t.Fatalf("%+v", c)
			}
			// The delete cannot be called back any more, so a PV that comes now does not stop the destroy.
			if err := f.c.Create(ctx, foreign.DeepCopy()); err != nil {
				t.Fatal(err)
			}
			f.pass(stepDeleteInstance)
			f.release("FilestoreInstance")
			f.pass("")
		})
	}
}

// TestChangeRightBeforeTheDelete: the change comes after the read at the start of each of the two steps that delete the instance
// in Google Cloud. The next pass sets the policy back.
func TestChangeRightBeforeTheDelete(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(f *destroyFixture)
		reason string
	}{
		"foreign PV": {func(f *destroyFixture) {
			if err := f.c.Create(context.Background(), foreignPV(config())); err != nil {
				f.t.Fatal(err)
			}
		}, RefusedInUse},
		"allowDestroy": {func(f *destroyFixture) {
			f.annotate(func(cfg *smv1.StorageMirrorConfig) { cfg.Spec.Volume.AllowDestroy = false })
		}, reasonDestroyNotAllowed},
		"confirmed name": {func(f *destroyFixture) {
			f.annotate(func(cfg *smv1.StorageMirrorConfig) { delete(cfg.Annotations, AnnotationDestroyInstance) })
		}, reasonDestroyNotConfirmed},
	} {
		for _, at := range []string{stepSetPolicy, stepDeleteInstance} {
			t.Run(name+"/"+at, func(t *testing.T) {
				cfg := config()
				cfg.Spec.Volume.AllowDestroy = true
				cfg.Annotations = map[string]string{"other": "kept"}
				f := newDestroyFixture(t, append(provisioned(cfg, false), cfg)...)
				if err := StartDestroy(context.Background(), f.c, f.config(), "jane"); err != nil {
					t.Fatal(err)
				}
				steps := destroySteps
				defer func() { destroySteps = steps }()
				destroySteps = append([]destroyStep(nil), steps...)
				for i, s := range steps {
					if s.name == at {
						destroySteps[i].run = func(r *ConfigReconciler, ctx context.Context, cfg *smv1.StorageMirrorConfig) ([]string, error) {
							tc.change(f)
							return s.run(r, ctx, cfg)
						}
					}
				}
				f.wantCondition(f.pass(at), conditionDestroyFailed, tc.reason)
				if n, all := f.deleted("FilestoreInstance"); n != 0 || all != 1 {
					t.Fatal("deleted")
				}
				destroySteps = steps
				f.restart()
				f.wantCondition(f.step(time.Minute), conditionDestroyFailed, tc.reason)
				if n, all := f.deleted("FilestoreInstance"); n != 0 || all != 1 || f.policy() != volume.DeletionPolicyAbandon {
					t.Fatalf("policy %s", f.policy())
				}
			})
		}
	}
}

// TestAllowDestroyIsReadDuringAPass: switched off while the PVs are deleted, the pass that is running stops.
func TestAllowDestroyIsReadDuringAPass(t *testing.T) {
	cfg := config()
	cfg.Spec.Volume.AllowDestroy = true
	cfg.Annotations = map[string]string{"other": "kept"}
	f := newDestroyFixture(t, append(provisioned(cfg, false), cfg)...)
	if err := StartDestroy(context.Background(), f.c, f.config(), "jane"); err != nil {
		t.Fatal(err)
	}
	f.fail = func(verb string, o client.Object) error {
		if verb == "delete" && kindOf(o) == "PersistentVolume" {
			f.fail = nil
			f.annotate(func(cfg *smv1.StorageMirrorConfig) { cfg.Spec.Volume.AllowDestroy = false })
		}
		return nil
	}
	got := f.pass(stepReleaseMirrors)
	f.wantCondition(got, conditionDestroyFailed, reasonDestroyNotAllowed)
	for kind, want := range map[string]int{"FilestoreInstance": 1, "StorageMirror": 1, "ConfigMap": 1} {
		if n, all := f.deleted(kind); n != 0 || all != want {
			t.Errorf("%s: %d of %d being deleted", kind, n, all)
		}
	}
	if f.policy() != volume.DeletionPolicyAbandon {
		t.Errorf("policy %s", f.policy())
	}
}

// TestInstanceInUse: what counts as a use of the instance by somebody else.
func TestInstanceInUse(t *testing.T) {
	cfg := config()
	own := nfsPV("own", instanceIP)
	own.Labels = map[string]string{smv1.LabelModule: smv1.ModuleName}
	for name, tc := range map[string]struct {
		pv    *corev1.PersistentVolume
		noIP  bool
		state string // of the FilestoreInstance: "", gone or terminating
		known string // address in the status of the config
		inUse bool
	}{
		"handle":                       {pv: foreignPV(cfg), inUse: true},
		"handle, address unknown":      {pv: foreignPV(cfg), noIP: true, inUse: true},
		"nfs":                          {pv: nfsPV("p", instanceIP), inUse: true},
		"nfs, address unknown":         {pv: nfsPV("p", instanceIP), noIP: true},
		"nfs, address only in status":  {pv: nfsPV("p", instanceIP), noIP: true, known: instanceIP, inUse: true},
		"nfs of another server":        {pv: nfsPV("p", "10.9.9.99")},
		"attribute ip":                 {pv: csiPV("p", volume.CSIDriver, "modeInstance/z/renamed/s", map[string]string{"ip": instanceIP}), inUse: true},
		"attribute server":             {pv: csiPV("p", "nfs.csi.k8s.io", "vol", map[string]string{"server": instanceIP, "share": "/"}), inUse: true},
		"attribute with a path":        {pv: csiPV("p", "x", "vol", map[string]string{"source": instanceIP + ":/mirror"}), inUse: true},
		"attribute of another address": {pv: csiPV("p", "x", "vol", map[string]string{"source": "110.9.9.9:/mirror", "server": "10.9.9.90"})},
		"own PV":                       {pv: own},
		"no instance":                  {pv: foreignPV(cfg), state: "gone"},
		"instance is being deleted":    {pv: foreignPV(cfg), state: "terminating"},
	} {
		c := cfg.DeepCopy()
		c.Status.Volume.IP = tc.known
		inst := volume.FilestoreInstance("horizon", "proj-1", c.Spec.Volume)
		if !tc.noIP {
			setIP(inst, instanceIP)
		}
		objs := []client.Object{c, tc.pv}
		if tc.state == "terminating" {
			inst.SetFinalizers([]string{"cnrm.cloud.google.com/finalizer"})
			inst.SetDeletionTimestamp(&metav1.Time{Time: now})
		}
		if tc.state != "gone" {
			objs = append(objs, inst)
		}
		f := newDestroyFixture(t, objs...)
		got, err := CheckDestroy(context.Background(), f.c, c)
		if err != nil || (got != nil) != tc.inUse || got != nil && got.Reason != RefusedInUse {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
}

// TestModuleEnabledAgainDuringADestroy: a disable and enable of the module makes a new config without annotations. The volume is
// provisioned again, and a PV whose claim is gone can be bound by the new claim.
func TestModuleEnabledAgainDuringADestroy(t *testing.T) {
	ctx := context.Background()
	cfg := config()
	cfg.Spec.Volume.AllowDestroy = true
	cfg.Annotations = map[string]string{"other": "kept"}
	objs := provisioned(cfg, true)
	setIP(objs[0].(*unstructured.Unstructured), instanceIP)
	f := newDestroyFixture(t, append(withUIDs(objs), cfg)...)
	if err := StartDestroy(ctx, f.c, f.config(), "jane"); err != nil {
		t.Fatal(err)
	}
	f.pass(stepDeleteClaims)
	// Pods still hold the claim of Jenkins; the others are gone.
	for _, o := range f.objects("PersistentVolumeClaim") {
		if o.GetNamespace() == "workflows" {
			o.SetFinalizers(nil)
			if err := f.c.Update(ctx, o); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := f.c.Delete(ctx, f.config()); err != nil {
		t.Fatal(err)
	}
	fresh := config()
	fresh.Annotations = map[string]string{"other": "kept"}
	if err := f.c.Create(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	f.restart()
	if got := f.step(time.Second); got.Status.Volume.Phase != "Ready" {
		t.Fatalf("%+v", got.Status)
	}
	if gone, n := f.deleted("PersistentVolumeClaim"); gone != 1 || n != 3 {
		t.Fatalf("%d of %d claims being deleted", gone, n)
	}
	for _, o := range f.objects("PersistentVolume") {
		ref := o.(*corev1.PersistentVolume).Spec.ClaimRef
		if held := ref.Namespace == "jenkins"; (ref.UID != "") != held || (ref.ResourceVersion != "") != held {
			t.Errorf("%s is reserved for %s/%s %q", o.GetName(), ref.Namespace, ref.Name, ref.UID)
		}
	}
	f.release("PersistentVolumeClaim")
	f.step(time.Second)
	f.untouched()
	for _, o := range f.objects("PersistentVolume") {
		if ref := o.(*corev1.PersistentVolume).Spec.ClaimRef; ref.UID != "" {
			t.Errorf("%s cannot be bound: %+v", o.GetName(), ref)
		}
	}
}

// withUIDs binds every PV to its claim, as Kubernetes does.
func withUIDs(objs []client.Object) []client.Object {
	for _, o := range objs {
		if pv, ok := o.(*corev1.PersistentVolume); ok {
			pv.Spec.ClaimRef.UID, pv.Spec.ClaimRef.ResourceVersion = types.UID("uid-"+pv.Name), "7"
		}
		if pvc, ok := o.(*corev1.PersistentVolumeClaim); ok {
			pvc.UID = types.UID("uid-" + pvc.Spec.VolumeName)
		}
	}
	return objs
}

// TestRenamedClaimKeepsItsPV: a claim gets another name or namespace in Git and then the old one again. The old claim exists all
// the time, so its PV must stay reserved for it: without the UID the claim would be Lost for good.
func TestRenamedClaimKeepsItsPV(t *testing.T) {
	for name, tc := range map[string]struct {
		rename func(c *smv1.ConsumersSpec)
		added  int
	}{
		"workflows ro":        {func(c *smv1.ConsumersSpec) { c.Workflows.ROClaimName = "renamed" }, 1},
		"workflows rw":        {func(c *smv1.ConsumersSpec) { c.Workflows.RWClaimName = "renamed" }, 1},
		"workflows namespace": {func(c *smv1.ConsumersSpec) { c.Workflows.Namespace = "other" }, 2},
		"jenkins":             {func(c *smv1.ConsumersSpec) { c.Jenkins.ClaimName = "renamed" }, 1},
		"jenkins namespace":   {func(c *smv1.ConsumersSpec) { c.Jenkins.Namespace = "other" }, 1},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := config()
			objs := withUIDs(provisioned(cfg, false))
			setIP(objs[0].(*unstructured.Unstructured), instanceIP)
			f := newDestroyFixture(t, append(objs, cfg)...)
			check := func(when string, claims int) {
				t.Helper()
				if got := f.step(time.Second); got.Status.Volume.Phase != "Ready" {
					t.Fatalf("%s: %+v", when, got.Status)
				}
				for _, c := range volume.Consumers(config().Spec) {
					var pv corev1.PersistentVolume
					if err := f.c.Get(context.Background(), client.ObjectKey{Name: c.PVName}, &pv); err != nil {
						t.Fatal(err)
					}
					want := types.UID("uid-" + c.PVName)
					if ref := pv.Spec.ClaimRef; ref.Namespace != c.Namespace || ref.Name != c.ClaimName || ref.UID != want || ref.ResourceVersion != "7" {
						t.Errorf("%s: %s is reserved for %+v", when, c.PVName, ref)
					}
					var pvc corev1.PersistentVolumeClaim
					if err := f.c.Get(context.Background(), client.ObjectKey{Namespace: c.Namespace, Name: c.ClaimName}, &pvc); err != nil || pvc.UID != want || !pvc.DeletionTimestamp.IsZero() {
						t.Errorf("%s: old claim %s: %v %v", when, c.ClaimName, pvc.ObjectMeta, err)
					}
				}
				if n := len(f.objects("PersistentVolumeClaim")); n != claims {
					t.Errorf("%s: %d claims, want %d", when, n, claims)
				}
			}
			check("before", 3)
			f.annotate(func(cfg *smv1.StorageMirrorConfig) { tc.rename(&cfg.Spec.Consumers) })
			check("renamed", 3+tc.added)
			check("renamed, next reconcile", 3+tc.added)
			f.annotate(func(cfg *smv1.StorageMirrorConfig) { cfg.Spec.Consumers = config().Spec.Consumers })
			check("undone", 3+tc.added)
		})
	}
}

// TestPVOfAReplacedClaim: the claim has the configured name, but it is not the one that the PV was bound to.
func TestPVOfAReplacedClaim(t *testing.T) {
	cfg := config()
	objs := withUIDs(provisioned(cfg, false))
	setIP(objs[0].(*unstructured.Unstructured), instanceIP)
	for _, o := range objs {
		if pvc, ok := o.(*corev1.PersistentVolumeClaim); ok {
			pvc.UID += "-new"
		}
	}
	f := newDestroyFixture(t, append(objs, cfg)...)
	f.step(time.Second)
	for _, o := range f.objects("PersistentVolume") {
		if ref := o.(*corev1.PersistentVolume).Spec.ClaimRef; ref.UID != "" || ref.ResourceVersion != "" {
			t.Errorf("%s is reserved for %+v", o.GetName(), ref)
		}
	}
}
