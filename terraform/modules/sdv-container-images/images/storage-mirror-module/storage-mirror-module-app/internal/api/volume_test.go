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
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/event"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/catalog"
	"storage-mirror-module/internal/controller"
	"storage-mirror-module/internal/volume"
)

const recreatePath = "/api/v1/volume/recreate?confirm=sdv-storage-mirror"

func getConfig(t *testing.T, c client.Client) *smv1.StorageMirrorConfig {
	t.Helper()
	cfg := &smv1.StorageMirrorConfig{}
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: "horizon", Name: "default"}, cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func changeConfig(t *testing.T, c client.Client, change func(*smv1.StorageMirrorConfig)) {
	t.Helper()
	cfg := getConfig(t, c)
	change(cfg)
	st := cfg.Status
	if err := c.Update(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	cfg.Status = st
	if err := c.Status().Update(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
}

func markDestroyed(cfg *smv1.StorageMirrorConfig) {
	cfg.Annotations = map[string]string{controller.AnnotationVolumeDestroyed: "true", "other": "kept"}
}

func catalogMap() *corev1.ConfigMap {
	return &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: catalog.ConfigMapName, Namespace: "horizon"}}
}

func hasCatalog(c client.Client) bool {
	return c.Get(context.Background(), client.ObjectKeyFromObject(catalogMap()), &corev1.ConfigMap{}) == nil
}

func TestRecreateVolume(t *testing.T) {
	s, c := newServer(t, catalogMap())
	s.ConfigEvents = make(chan event.GenericEvent, 1)
	if rec := do(t, s, "POST", recreatePath, "hapi", ""); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "not destroyed") {
		t.Fatalf("volume is not destroyed: %d %s", rec.Code, rec.Body)
	}
	if !hasCatalog(c) {
		t.Fatal("a refused recreate removed the catalog")
	}
	changeConfig(t, c, markDestroyed)
	// The same refusal as for the destroy.
	changeConfig(t, c, func(cfg *smv1.StorageMirrorConfig) { cfg.Spec.Volume.AllowDestroy = true })
	for _, q := range []string{"", "?confirm=", "?confirm=wrong"} {
		rec := do(t, s, "POST", "/api/v1/volume/recreate"+q, "hapi", "")
		destroy := do(t, s, "DELETE", "/api/v1/volume"+q, "hapi", "")
		if rec.Code != http.StatusBadRequest || rec.Body.String() != destroy.Body.String() || destroy.Code != rec.Code {
			t.Fatalf("%q: %d %s, destroy %d %s", q, rec.Code, rec.Body, destroy.Code, destroy.Body)
		}
	}
	if !controller.VolumeDestroyed(getConfig(t, c)) || len(s.ConfigEvents) != 0 {
		t.Fatal("a refused recreate changed the config")
	}
	rec := do(t, s, "POST", recreatePath, "hapi", "")
	if rec.Code != http.StatusAccepted || strings.TrimSpace(rec.Body.String()) != `{"instance":"sdv-storage-mirror","status":"recreating"}` {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	cfg := getConfig(t, c)
	if controller.VolumeDestroyed(cfg) || cfg.Annotations["other"] != "kept" || hasCatalog(c) || len(s.ConfigEvents) != 1 {
		t.Fatalf("annotations %v, catalog %v, wake-ups %d", cfg.Annotations, hasCatalog(c), len(s.ConfigEvents))
	}
	// While the new volume is being created a second call must not touch it.
	if err := c.Create(context.Background(), catalogMap()); err != nil {
		t.Fatal(err)
	}
	if rec := do(t, s, "POST", recreatePath, "hapi", ""); rec.Code != http.StatusConflict {
		t.Fatalf("second call: %d", rec.Code)
	}
	if after := getConfig(t, c); after.ResourceVersion != cfg.ResourceVersion || !hasCatalog(c) {
		t.Fatal("second call changed something")
	}
	if rec := do(t, s, "POST", recreatePath, "agent", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("agent: %d", rec.Code)
	}
}

func TestRecreateWaitsForTheOldVolume(t *testing.T) {
	module := map[string]string{smv1.LabelModule: smv1.ModuleName}
	fs := volume.FilestoreInstance("horizon", "proj-1", smv1.VolumeSpec{CapacityGb: 2048})
	leaving := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "storage-mirror-ro", Namespace: "workflows", Labels: module, Finalizers: []string{"kubernetes.io/pvc-protection"}}}
	for name, tc := range map[string]struct {
		obj  client.Object
		want string // empty: does not block
	}{
		"instance":                          {fs, "FilestoreInstance storage-mirror"},
		"claim":                             {&corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "storage-mirror-rw", Namespace: "workflows", Labels: module}}, "claim workflows/storage-mirror-rw"},
		"claim that is being deleted":       {leaving, "claim workflows/storage-mirror-ro"},
		"Jenkins claim":                     {&corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "sdv-mirror-filestore-pvc", Namespace: "jenkins", Labels: module}}, "claim jenkins/sdv-mirror-filestore-pvc"},
		"PV":                                {&corev1.PersistentVolume{ObjectMeta: metav1.ObjectMeta{Name: "storage-mirror-workflows-rw", Labels: module}}, "PersistentVolume storage-mirror-workflows-rw"},
		"PV of a consumer switched off":     {&corev1.PersistentVolume{ObjectMeta: metav1.ObjectMeta{Name: "storage-mirror-former", Labels: module}}, "PersistentVolume storage-mirror-former"},
		"mirror":                            {&smv1.StorageMirror{ObjectMeta: metav1.ObjectMeta{Name: "aosp", Namespace: "horizon"}, Spec: smv1.StorageMirrorSpec{Kind: smv1.KindRepo}}, "mirrors still exist: aosp"},
		"Jenkins claim of somebody else":    {&corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "sdv-mirror-filestore-pvc", Namespace: "jenkins"}}, ""},
		"PV of somebody else":               {&corev1.PersistentVolume{ObjectMeta: metav1.ObjectMeta{Name: "data"}}, ""},
		"module claim in another namespace": {&corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "x", Namespace: "elsewhere", Labels: module}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			s, c := newServer(t, tc.obj.DeepCopyObject().(client.Object), catalogMap())
			changeConfig(t, c, func(cfg *smv1.StorageMirrorConfig) {
				markDestroyed(cfg)
				cfg.Spec.Consumers.Jenkins.Enabled = true
			})
			if len(tc.obj.GetFinalizers()) > 0 {
				if err := c.Delete(context.Background(), tc.obj.DeepCopyObject().(client.Object)); err != nil {
					t.Fatal(err)
				}
			}
			rec := do(t, s, "POST", recreatePath, "hapi", "")
			if tc.want == "" {
				if rec.Code != http.StatusAccepted {
					t.Fatalf("%d %s", rec.Code, rec.Body)
				}
				return
			}
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), tc.want) {
				t.Fatalf("%d %s, want %q", rec.Code, rec.Body, tc.want)
			}
			if !controller.VolumeDestroyed(getConfig(t, c)) || !hasCatalog(c) {
				t.Fatal("a refused recreate changed something")
			}
		})
	}
}

// TestRecreateReadsLive: the cache no longer has the old instance, the API server still does.
func TestRecreateReadsLive(t *testing.T) {
	s, c := newServer(t)
	changeConfig(t, c, markDestroyed)
	live, lc := newServer(t, volume.FilestoreInstance("horizon", "proj-1", smv1.VolumeSpec{CapacityGb: 2048}))
	changeConfig(t, lc, markDestroyed)
	s.APIReader = live.Client
	if rec := do(t, s, "POST", recreatePath, "hapi", ""); rec.Code != http.StatusConflict {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestRecreateRacesAndErrors(t *testing.T) {
	setup := func(funcs interceptor.Funcs) (*Server, client.Client) {
		s, c := newServer(t)
		changeConfig(t, c, markDestroyed)
		s.Client = interceptor.NewClient(c.(client.WithWatch), funcs)
		return s, c
	}
	noKind := &meta.NoKindMatchError{GroupKind: volume.FilestoreGVK.GroupKind()}
	instanceGet := func(fail error) func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
		return func(ctx context.Context, c client.WithWatch, key client.ObjectKey, o client.Object, opts ...client.GetOption) error {
			if u, ok := o.(*unstructured.Unstructured); ok && u.GetKind() == volume.FilestoreGVK.Kind {
				return fail
			}
			return c.Get(ctx, key, o, opts...)
		}
	}
	s, _ := setup(interceptor.Funcs{Get: instanceGet(noKind)})
	if rec := do(t, s, "POST", recreatePath, "hapi", ""); rec.Code != http.StatusAccepted {
		t.Fatalf("without the Config Connector kind: %d %s", rec.Code, rec.Body)
	}
	s, c := setup(interceptor.Funcs{Get: instanceGet(errors.New("dial tcp 10.0.0.1:443: refused"))})
	if rec := do(t, s, "POST", recreatePath, "hapi", ""); rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "10.0.0.1") {
		t.Fatalf("unknown state of the instance: %d %s", rec.Code, rec.Body)
	}
	if !controller.VolumeDestroyed(getConfig(t, c)) {
		t.Fatal("recreated although the old instance could not be checked")
	}

	// The controller writes the status between the check and the patch: tried again.
	writes := 0
	s, c = setup(interceptor.Funcs{Patch: func(ctx context.Context, c client.WithWatch, o client.Object, p client.Patch, opts ...client.PatchOption) error {
		if writes++; writes == 1 {
			changeConfig(t, c, func(cfg *smv1.StorageMirrorConfig) { cfg.Status.ObservedGeneration = 9 })
		}
		return c.Patch(ctx, o, p, opts...)
	}})
	if rec := do(t, s, "POST", recreatePath, "hapi", ""); rec.Code != http.StatusAccepted || writes != 2 || controller.VolumeDestroyed(getConfig(t, c)) {
		t.Fatalf("%d %s after %d writes", rec.Code, rec.Body, writes)
	}

	// Another call recreates the volume, and it is destroyed again: this call must not undo that.
	writes = 0
	s, c = setup(interceptor.Funcs{Patch: func(ctx context.Context, c client.WithWatch, o client.Object, p client.Patch, opts ...client.PatchOption) error {
		if writes++; writes == 1 {
			changeConfig(t, c, func(cfg *smv1.StorageMirrorConfig) { cfg.Annotations = nil })
			changeConfig(t, c, markDestroyed)
			if err := c.Create(ctx, volume.FilestoreInstance("horizon", "proj-1", smv1.VolumeSpec{CapacityGb: 2048})); err != nil {
				t.Fatal(err)
			}
		}
		return c.Patch(ctx, o, p, opts...)
	}})
	if rec := do(t, s, "POST", recreatePath, "hapi", ""); rec.Code != http.StatusConflict || !controller.VolumeDestroyed(getConfig(t, c)) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}

	writes = 0
	s, _ = setup(interceptor.Funcs{Patch: func(context.Context, client.WithWatch, client.Object, client.Patch, ...client.PatchOption) error {
		writes++
		return apierrors.NewConflict(schema.GroupResource{Resource: "storagemirrorconfigs"}, "default", errors.New("raw"))
	}})
	if rec := do(t, s, "POST", recreatePath, "hapi", ""); rec.Code != http.StatusConflict || strings.Contains(rec.Body.String(), "raw") || writes != 4 {
		t.Fatalf("%d %s after %d writes", rec.Code, rec.Body, writes)
	}
}

func TestVolumeCapacityFields(t *testing.T) {
	s, c := newServer(t)
	get := func() map[string]interface{} {
		t.Helper()
		var out map[string]interface{}
		rec := do(t, s, "GET", "/api/v1/volume", "hapi", "")
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		return out
	}
	out := get()
	if actual, ok := out["actualCapacityGb"]; !ok || actual != nil || out["capacityGb"] != 2048.0 || out["requestedCapacityGb"] != 2048.0 {
		t.Fatalf("before the instance is ready: %v", out)
	}
	// Shrink: refused by the controller, visible with both sizes.
	changeConfig(t, c, func(cfg *smv1.StorageMirrorConfig) {
		cfg.Status.Volume.CapacityGb, cfg.Status.Volume.ActualCapacityGb = 2304, 2304
		controller.SetConfigCondition(&cfg.Status, "ResizeAccepted", metav1.ConditionFalse, "ResizeRejected", 2)
	})
	out = get()
	cond := out["conditions"].([]interface{})[0].(map[string]interface{})
	if out["actualCapacityGb"] != 2304.0 || out["requestedCapacityGb"] != 2048.0 || out["capacityGb"] != 2048.0 ||
		cond["type"] != "ResizeAccepted" || cond["status"] != "False" || cond["reason"] != "ResizeRejected" || cond["message"] != controller.PublicMessage("ResizeAccepted", "ResizeRejected") {
		t.Fatalf("%v", out)
	}
}

func TestVolumeAndConfigHideRawText(t *testing.T) {
	s, c := newServer(t)
	changeConfig(t, c, func(cfg *smv1.StorageMirrorConfig) {
		cfg.Spec.Volume.ReservedIPRange = "10.7.0.0/29"
		cfg.Status.Volume = smv1.VolumeStatus{Phase: "Provisioning", IP: "10.9.9.9"}
		for _, reason := range []string{"InstanceNotReady", "FromTheFuture"} {
			cfg.Status.Conditions = append(cfg.Status.Conditions, metav1.Condition{Type: "VolumeReady" + reason, Status: metav1.ConditionFalse, Reason: reason,
				Message: "googleapi: Error 403 in project proj-1 at 10.8.8.8", LastTransitionTime: metav1.Now()})
		}
		cfg.Status.Conditions[0].Type = "VolumeReady"
	})
	for _, path := range []string{"/api/v1/volume", "/api/v1/config"} {
		body := do(t, s, "GET", path, "hapi", "").Body.String()
		for _, raw := range []string{"googleapi", "proj-1", "10.", `"ip"`, "reservedIpRange"} {
			if strings.Contains(body, raw) {
				t.Errorf("%s contains %q: %s", path, raw, body)
			}
		}
		for _, want := range []string{controller.PublicMessage("VolumeReady", "InstanceNotReady"), "No description is available", "FromTheFuture"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s misses %q: %s", path, want, body)
			}
		}
	}
	if cfg := getConfig(t, c); cfg.Status.Volume.IP != "10.9.9.9" || cfg.Spec.Volume.ReservedIPRange == "" {
		t.Fatal("the stored config changed")
	}
}

func TestCatalogReportOfADestroyedVolumeIsRefused(t *testing.T) {
	s, c := newServer(t)
	body := `{"metadataYaml":"horizon-mirrors: {}\n","usage":{"capacityBytes":1}}`
	changeConfig(t, c, markDestroyed)
	if rec := do(t, s, "POST", "/internal/v1/catalog", "agent", body); rec.Code != http.StatusConflict || hasCatalog(c) {
		t.Fatalf("%d %s, catalog %v", rec.Code, rec.Body, hasCatalog(c))
	}
	changeConfig(t, c, func(cfg *smv1.StorageMirrorConfig) { cfg.Annotations = nil })
	if rec := do(t, s, "POST", "/internal/v1/catalog", "agent", body); rec.Code >= 300 || !hasCatalog(c) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}
