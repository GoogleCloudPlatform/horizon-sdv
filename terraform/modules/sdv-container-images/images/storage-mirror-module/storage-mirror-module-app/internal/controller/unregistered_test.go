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
	"reflect"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/catalog"
	"storage-mirror-module/internal/dispatch"
	"storage-mirror-module/internal/volume"
)

func snapshotOf(t *testing.T, metadata string) *catalog.Snapshot {
	t.Helper()
	snap, err := catalog.Parse([]byte(metadata), "horizon-mirrors")
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func unregistered(t *testing.T, c client.Client) []string {
	t.Helper()
	var cfg smv1.StorageMirrorConfig
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: "horizon", Name: "default"}, &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg.Status.UnregisteredDirectories
}

func mirrorExists(t *testing.T, c client.Client, name string) bool {
	t.Helper()
	err := c.Get(context.Background(), client.ObjectKey{Namespace: "horizon", Name: name}, &smv1.StorageMirror{})
	if client.IgnoreNotFound(err) != nil {
		t.Fatal(err)
	}
	return err == nil
}

// TestDeletedMirrorIsNotAdoptedAgain deletes the mirror as kubectl does, without the API.
func TestDeletedMirrorIsNotAdoptedAgain(t *testing.T) {
	ctx := context.Background()
	const metadata = "horizon-mirrors:\n  aosp:\n    type: repo\n  kernel:\n    type: repo\n"
	cfg := config()
	cfg.Spec.AdoptExisting = true
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: catalog.ConfigMapName, Namespace: "horizon"}, Data: map[string]string{catalog.KeyMetadata: metadata}}
	mr, _, c := newMirrorReconciler(cfg, cm)
	cr := &ConfigReconciler{Client: c, Namespace: "horizon", WorkflowNamespace: "workflows", Dispatcher: &fakeDispatcher{},
		TestNFS: &volume.TestNFS{Server: "nfs"}, Now: func() time.Time { return now }}
	reconcileConfig := func() {
		t.Helper()
		if _, err := cr.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(cfg)}); err != nil {
			t.Fatal(err)
		}
	}
	reconcileConfig()
	m := reconcileMirror(t, mr, "aosp")
	if len(m.Finalizers) != 1 || !mirrorExists(t, c, "kernel") {
		t.Fatalf("not adopted: %+v", m)
	}
	if err := c.Delete(ctx, &m); err != nil {
		t.Fatal(err)
	}
	reconcileMirror(t, mr, "aosp")
	if mirrorExists(t, c, "aosp") || !reflect.DeepEqual(unregistered(t, c), []string{"aosp"}) {
		t.Fatalf("after the delete: exists %v, list %v", mirrorExists(t, c, "aosp"), unregistered(t, c))
	}
	for range 2 {
		reconcileConfig()
	}
	if mirrorExists(t, c, "aosp") || !reflect.DeepEqual(unregistered(t, c), []string{"aosp"}) {
		t.Fatalf("after adoption: exists %v, list %v", mirrorExists(t, c, "aosp"), unregistered(t, c))
	}
	res, err := Import(ctx, c, c, "horizon", snapshotOf(t, metadata), []string{"aosp"}, "test")
	if err != nil || !reflect.DeepEqual(res.Imported, []string{"aosp"}) || !mirrorExists(t, c, "aosp") || len(unregistered(t, c)) != 0 {
		t.Fatalf("import %+v %v, list %v", res, err, unregistered(t, c))
	}
}

// TestUnregisteredSurvivesModuleDisable: Argo CD deletes the StorageMirrorConfig when the module is disabled, and enable
// creates it again without status.
func TestUnregisteredSurvivesModuleDisable(t *testing.T) {
	ctx := context.Background()
	const metadata = "horizon-mirrors:\n  aosp:\n    type: repo\n  kernel:\n    type: repo\n"
	for name, tc := range map[string]struct {
		reportedFirst, configGone bool
	}{
		"deleted while enabled":                   {true, false},
		"deleted before the first report":         {false, false},
		"deleted when the config is gone already": {true, true},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := config()
			_, _, c := newMirrorReconciler(cfg)
			cr := &ConfigReconciler{Client: c, Namespace: "horizon", WorkflowNamespace: "workflows", Dispatcher: &fakeDispatcher{},
				TestNFS: &volume.TestNFS{Server: "nfs"}, Now: func() time.Time { return now }}
			reconcileConfig := func() {
				t.Helper()
				if _, err := cr.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(cfg)}); err != nil {
					t.Fatal(err)
				}
			}
			report := func() {
				t.Helper()
				if err := catalog.Store(ctx, c, c, "horizon", []byte(metadata), nil, now); err != nil {
					t.Fatal(err)
				}
			}
			disable := func() {
				t.Helper()
				if err := c.Delete(ctx, config()); err != nil {
					t.Fatal(err)
				}
			}
			enable := func() {
				t.Helper()
				again := config()
				again.Spec.AdoptExisting = true
				if err := c.Create(ctx, again); err != nil {
					t.Fatal(err)
				}
				reconcileConfig()
				reconcileConfig()
			}
			if tc.reportedFirst {
				report()
			}
			if tc.configGone {
				disable()
			}
			if err := MarkUnregistered(ctx, c, c, "horizon", "aosp"); err != nil {
				t.Fatal(err)
			}
			report()
			if !tc.configGone {
				reconcileConfig()
				disable()
			}
			enable()
			if mirrorExists(t, c, "aosp") || !mirrorExists(t, c, "kernel") || !reflect.DeepEqual(unregistered(t, c), []string{"aosp"}) {
				t.Fatalf("after enable: aosp %v, kernel %v, list %v", mirrorExists(t, c, "aosp"), mirrorExists(t, c, "kernel"), unregistered(t, c))
			}
			// This time nothing is adopted, which would write the list too.
			disable()
			enable()
			if got := unregistered(t, c); !reflect.DeepEqual(got, []string{"aosp"}) {
				t.Fatalf("after the second enable: %v", got)
			}
			if _, err := Import(ctx, c, c, "horizon", snapshotOf(t, metadata), []string{"aosp"}, "test"); err != nil {
				t.Fatal(err)
			}
			disable()
			enable()
			if got := unregistered(t, c); len(got) != 0 {
				t.Fatalf("imported, but listed after the next enable: %v", got)
			}
		})
	}
}

// TestConfigStatusWriteKeepsUnregistered: a reconcile that started before the delete must not drop the entry.
func TestConfigStatusWriteKeepsUnregistered(t *testing.T) {
	ctx := context.Background()
	_, _, c := newMirrorReconciler(config())
	var old smv1.StorageMirrorConfig
	if err := c.Get(ctx, client.ObjectKey{Namespace: "horizon", Name: "default"}, &old); err != nil {
		t.Fatal(err)
	}
	if err := MarkUnregistered(ctx, c, c, "horizon", "aosp"); err != nil {
		t.Fatal(err)
	}
	st := *old.Status.DeepCopy()
	st.ObservedGeneration = 7
	r := &ConfigReconciler{Client: c, Namespace: "horizon"}
	if err := r.writeStatus(ctx, &old, st); err != nil {
		t.Fatal(err)
	}
	var got smv1.StorageMirrorConfig
	_ = c.Get(ctx, client.ObjectKeyFromObject(&old), &got)
	if got.Status.ObservedGeneration != 7 || !reflect.DeepEqual(got.Status.UnregisteredDirectories, []string{"aosp"}) {
		t.Fatalf("status %+v", got.Status)
	}
}

// TestUnregisteredEditRetriesOnConflict: another status write between the read and the patch is kept.
func TestUnregisteredEditRetriesOnConflict(t *testing.T) {
	ctx := context.Background()
	_, _, base := newMirrorReconciler(config())
	writes := 0
	c := interceptor.NewClient(base.(client.WithWatch), interceptor.Funcs{
		SubResourcePatch: func(ctx context.Context, c client.Client, sub string, o client.Object, p client.Patch, opts ...client.SubResourcePatchOption) error {
			if writes++; writes == 1 {
				if err := MarkUnregistered(ctx, base, base, "horizon", "other"); err != nil {
					t.Fatal(err)
				}
			}
			return c.SubResource(sub).Patch(ctx, o, p, opts...)
		}})
	if err := MarkUnregistered(ctx, c, c, "horizon", "aosp"); err != nil {
		t.Fatal(err)
	}
	if got := unregistered(t, base); writes != 2 || !reflect.DeepEqual(got, []string{"aosp", "other"}) {
		t.Fatalf("list %v after %d writes", got, writes)
	}
}

func TestUnregisteredEntryIsRemoved(t *testing.T) {
	ctx := context.Background()
	listed := func() *smv1.StorageMirrorConfig {
		cfg := config()
		cfg.Status.UnregisteredDirectories = []string{"aosp", "other"}
		return cfg
	}
	r, _, c := newMirrorReconciler(listed(), mirror())
	reconcileMirror(t, r, "aosp")
	if got := unregistered(t, c); !reflect.DeepEqual(got, []string{"other"}) {
		t.Fatalf("new mirror with the directory: %v", got)
	}

	m := mirror()
	m.Finalizers = []string{smv1.Finalizer}
	m.Spec.DeletionPolicy = smv1.DeletionPolicyDelete
	m.Annotations[smv1.AnnotationDeleteRequestID] = "del"
	r, _, c = newMirrorReconciler(listed(), m, workflow("delete-1", dispatch.TemplateDelete, "aosp", "del", "Succeeded", now))
	if err := c.Delete(ctx, m); err != nil {
		t.Fatal(err)
	}
	reconcileMirror(t, r, "aosp")
	if got := unregistered(t, c); mirrorExists(t, c, "aosp") || !reflect.DeepEqual(got, []string{"other"}) {
		t.Fatalf("purge: %v", got)
	}

	cfg := config()
	cfg.Annotations = map[string]string{AnnotationVolumeDestroyed: "true"}
	_, _, c = newMirrorReconciler(cfg)
	if err := MarkUnregistered(ctx, c, c, "horizon", "aosp"); err != nil || len(unregistered(t, c)) != 0 {
		t.Fatalf("destroyed volume: %v %v", unregistered(t, c), err)
	}
}

const conflicting = "horizon-mirrors:\n  My_Mirror:\n    type: repo\n  my-mirror:\n    type: repo\n  Taken!:\n    type: repo\n" +
	"  fine:\n    type: repo\n  nourl:\n    type: git\n"

func TestImportConflictsImportNothing(t *testing.T) {
	ctx := context.Background()
	m := mirror()
	m.Name, m.Spec.Directory = "taken", "elsewhere"
	_, _, c := newMirrorReconciler(config(), m)
	snap := snapshotOf(t, conflicting)
	res, err := Import(ctx, c, c, "horizon", snap, nil, "test")
	want := []ImportConflict{{CRName: "my-mirror", Directories: []string{"My_Mirror", "my-mirror"}}, {CRName: "taken", Directories: []string{"elsewhere", "Taken!"}}}
	if err != nil || !reflect.DeepEqual(res.Conflicts, want) || len(res.Imported) != 0 || mirrorExists(t, c, "fine") {
		t.Fatalf("%+v %v", res, err)
	}
	// One of the two directories alone is no conflict; the same name given twice is one directory.
	res, err = Import(ctx, c, c, "horizon", snap, []string{"My_Mirror", "My_Mirror", "elsewhere", "nourl", "unknown"}, "test")
	skipped := []ImportSkip{{Directory: "elsewhere", Name: "taken", Reason: SkipAlreadyManaged}, {Directory: "nourl", Reason: SkipNoRepositoryURL}, {Directory: "unknown", Reason: SkipNotInCatalog}}
	if err != nil || len(res.Conflicts) != 0 || !reflect.DeepEqual(res.Imported, []string{"my-mirror"}) || !reflect.DeepEqual(res.Skipped, skipped) {
		t.Fatalf("%+v %v", res, err)
	}
}

// TestImportConflictWhileCreating: a mirror created after the check still ends in a conflict, with the partial result.
func TestImportConflictWhileCreating(t *testing.T) {
	ctx := context.Background()
	_, _, base := newMirrorReconciler(config())
	c := interceptor.NewClient(base.(client.WithWatch), interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.CreateOption) error {
			if o.GetName() == "b" {
				other := mirror()
				other.Name, other.Spec.Directory = "b", "elsewhere"
				if err := c.Create(ctx, other); err != nil {
					t.Fatal(err)
				}
			}
			return c.Create(ctx, o, opts...)
		}})
	res, err := Import(ctx, c, c, "horizon", snapshotOf(t, "horizon-mirrors:\n  a:\n    type: repo\n  b:\n    type: repo\n  c:\n    type: repo\n"), nil, "test")
	want := ImportResult{Imported: []string{"a"}, Skipped: []ImportSkip{}, Conflicts: []ImportConflict{{CRName: "b", Directories: []string{"elsewhere", "b"}}}}
	if err != nil || !reflect.DeepEqual(res, want) {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestAdoptLeavesOutConflicts(t *testing.T) {
	m := mirror()
	m.Name, m.Spec.Directory = "taken", "elsewhere"
	_, _, c := newMirrorReconciler(config(), m)
	if err := Adopt(context.Background(), c, c, "horizon", snapshotOf(t, conflicting)); err != nil {
		t.Fatal(err)
	}
	if !mirrorExists(t, c, "fine") || mirrorExists(t, c, "my-mirror") {
		t.Fatal("only the directory without a conflict must be adopted")
	}
}

func TestImportSkipsMirrorBeingDeleted(t *testing.T) {
	ctx := context.Background()
	m := mirror()
	m.Finalizers = []string{smv1.Finalizer}
	_, _, c := newMirrorReconciler(config(), m)
	if err := c.Delete(ctx, m); err != nil && !apierrors.IsNotFound(err) {
		t.Fatal(err)
	}
	res, err := Import(ctx, c, c, "horizon", snapshotOf(t, "horizon-mirrors:\n  aosp:\n    type: repo\n"), []string{"aosp"}, "test")
	if err != nil || !reflect.DeepEqual(res.Skipped, []ImportSkip{{Directory: "aosp", Name: "aosp", Reason: SkipDeleting}}) {
		t.Fatalf("%+v %v", res, err)
	}
}
