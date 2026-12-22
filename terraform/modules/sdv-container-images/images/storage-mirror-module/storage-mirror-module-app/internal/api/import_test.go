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
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/catalog"
	"storage-mirror-module/internal/controller"
)

func catalogWith(metadata string) *corev1.ConfigMap {
	return &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: catalog.ConfigMapName, Namespace: "horizon"},
		Data: map[string]string{catalog.KeyMetadata: metadata, catalog.KeyReportedAt: "2026-12-22T10:00:00Z"}}
}

func testMirror(name, dir string) *smv1.StorageMirror {
	return &smv1.StorageMirror{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "horizon"},
		Spec: smv1.StorageMirrorSpec{Kind: smv1.KindRepo, Directory: dir, Repo: &smv1.RepoSpec{}, DeletionPolicy: smv1.DeletionPolicyRetain}}
}

func TestImportContract(t *testing.T) {
	s, c := newServer(t, testMirror("kernel", ""), catalogWith("horizon-mirrors:\n  A_b:\n    type: repo\n  a-b:\n    type: repo\n  kernel:\n    type: repo\n  qa:\n    type: repo\n"))
	for _, body := range []string{"", "{}", `{"mirrors":[]}`, `{"mirrors":null}`, `{"all":false}`, `{"all":true,"mirrors":["qa"]}`} {
		if rec := do(t, s, "POST", "/api/v1/import", "hapi", body); rec.Code != http.StatusBadRequest {
			t.Errorf("body %q: %d %s", body, rec.Code, rec.Body)
		}
	}
	post := func(body string, code int) map[string]interface{} {
		t.Helper()
		rec := do(t, s, "POST", "/api/v1/import", "hapi", body)
		var out map[string]interface{}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != code {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body)
		}
		return out
	}
	out := post(`{"all":true}`, http.StatusConflict)
	want := []interface{}{map[string]interface{}{"crName": "a-b", "directories": []interface{}{"A_b", "a-b"}}}
	if !reflect.DeepEqual(out["conflicts"], want) || out["detail"] == "" || !reflect.DeepEqual(out["imported"], []interface{}{}) {
		t.Fatalf("conflict: %v", out)
	}
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: "horizon", Name: "qa"}, &smv1.StorageMirror{}); !apierrors.IsNotFound(err) {
		t.Fatalf("imported in spite of the conflict: %v", err)
	}
	out = post(`{"mirrors":["qa","kernel","unknown"]}`, http.StatusOK)
	skipped := []interface{}{map[string]interface{}{"directory": "kernel", "name": "kernel", "reason": "AlreadyManaged"}, map[string]interface{}{"directory": "unknown", "reason": "NotInCatalog"}}
	if !reflect.DeepEqual(out["imported"], []interface{}{"qa"}) || !reflect.DeepEqual(out["skipped"], skipped) || out["catalogReportedAt"] != "2026-12-22T10:00:00Z" {
		t.Fatalf("import: %v", out)
	}
	if out = post(`{"mirrors":["qa"]}`, http.StatusOK); !reflect.DeepEqual(out["imported"], []interface{}{}) {
		t.Fatalf("second import: %v", out)
	}
}

// TestImportAllIgnoresAnEmptyList: clients may send the unused field empty.
func TestImportAllIgnoresAnEmptyList(t *testing.T) {
	for _, body := range []string{`{"all":true}`, `{"all":true,"mirrors":null}`, `{"all":true,"mirrors":[]}`} {
		s, _ := newServer(t, catalogWith("horizon-mirrors:\n  qa:\n    type: repo\n"))
		if rec := do(t, s, "POST", "/api/v1/import", "hapi", body); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"imported":["qa"]`) {
			t.Errorf("body %s: %d %s", body, rec.Code, rec.Body)
		}
	}
}

func TestDeleteWithoutPurgeUnregisters(t *testing.T) {
	s, c := newServer(t, testMirror("kernel", "Kernel"), testMirror("purged", ""), catalogWith("horizon-mirrors:\n  Kernel:\n    type: repo\n"))
	if rec := do(t, s, "DELETE", "/api/v1/mirrors/purged?purge=true&confirm=purged", "hapi", ""); rec.Code != http.StatusAccepted {
		t.Fatalf("purge: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, s, "DELETE", "/api/v1/mirrors/kernel", "hapi", ""); rec.Code != http.StatusAccepted {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if got := getConfig(t, c).Status.UnregisteredDirectories; !reflect.DeepEqual(got, []string{"Kernel"}) {
		t.Fatalf("list %v", got)
	}
	if rec := do(t, s, "GET", "/api/v1/config", "hapi", ""); !strings.Contains(rec.Body.String(), `"unregisteredDirectories":["Kernel"]`) {
		t.Fatalf("config: %s", rec.Body)
	}
	if rec := do(t, s, "POST", "/api/v1/import", "hapi", `{"mirrors":["Kernel"]}`); rec.Code != http.StatusOK {
		t.Fatalf("import: %d %s", rec.Code, rec.Body)
	}
	if got := getConfig(t, c).Status.UnregisteredDirectories; len(got) != 0 {
		t.Fatalf("list after the import %v", got)
	}
}

func TestFailedDeleteLeavesNoEntry(t *testing.T) {
	ctx := context.Background()
	s, c := newServer(t, testMirror("kernel", ""))
	refuse := errors.New("refused")
	var seen []string
	s.Client = interceptor.NewClient(c.(client.WithWatch), interceptor.Funcs{Delete: func(context.Context, client.WithWatch, client.Object, ...client.DeleteOption) error {
		seen = getConfig(t, c).Status.UnregisteredDirectories
		return refuse
	}})
	if rec := do(t, s, "DELETE", "/api/v1/mirrors/kernel", "hapi", ""); rec.Code != http.StatusInternalServerError {
		t.Fatalf("delete: %d", rec.Code)
	}
	if got := getConfig(t, c).Status.UnregisteredDirectories; !reflect.DeepEqual(seen, []string{"kernel"}) || len(got) != 0 {
		t.Fatalf("list during the delete %v, after it %v", seen, got)
	}
	// Without the entry the directory would be adopted again, so the mirror is not deleted.
	s.Client = interceptor.NewClient(c.(client.WithWatch), interceptor.Funcs{SubResourcePatch: func(context.Context, client.Client, string, client.Object, client.Patch, ...client.SubResourcePatchOption) error {
		return refuse
	}})
	if rec := do(t, s, "DELETE", "/api/v1/mirrors/kernel", "hapi", ""); rec.Code != http.StatusInternalServerError {
		t.Fatalf("delete: %d", rec.Code)
	}
	if err := c.Get(ctx, client.ObjectKey{Namespace: "horizon", Name: "kernel"}, &smv1.StorageMirror{}); err != nil {
		t.Fatalf("mirror deleted: %v", err)
	}
}

func TestRecreateClearsUnregistered(t *testing.T) {
	s, c := newServer(t)
	changeConfig(t, c, markDestroyed)
	changeConfig(t, c, func(cfg *smv1.StorageMirrorConfig) { cfg.Status.UnregisteredDirectories = []string{"kernel"} })
	if rec := do(t, s, "POST", recreatePath, "hapi", ""); rec.Code != http.StatusAccepted {
		t.Fatalf("recreate: %d %s", rec.Code, rec.Body)
	}
	if cfg := getConfig(t, c); len(cfg.Status.UnregisteredDirectories) != 0 || controller.VolumeDestroyed(cfg) {
		t.Fatalf("after the recreate: %v %v", cfg.Annotations, cfg.Status.UnregisteredDirectories)
	}
}

// TestCatalogConflictIsMarkedTransient: the agent retries a 409 only with Retry-After.
func TestCatalogConflictIsMarkedTransient(t *testing.T) {
	const body = `{"metadataYaml":"horizon-mirrors: {}","usage":{}}`
	s, c := newServer(t, catalogMap())
	s.Client = interceptor.NewClient(c.(client.WithWatch), interceptor.Funcs{Update: func(context.Context, client.WithWatch, client.Object, ...client.UpdateOption) error {
		return apierrors.NewConflict(schema.GroupResource{Resource: "configmaps"}, catalog.ConfigMapName, errors.New("raw"))
	}})
	rec := do(t, s, "POST", "/internal/v1/catalog", "agent", body)
	if rec.Code != http.StatusConflict || rec.Header().Get("Retry-After") == "" || strings.Contains(rec.Body.String(), "raw") {
		t.Fatalf("conflict: %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	changeConfig(t, c, markDestroyed)
	if rec := do(t, s, "POST", "/internal/v1/catalog", "agent", body); rec.Code != http.StatusConflict || rec.Header().Get("Retry-After") != "" {
		t.Fatalf("destroyed: %d %v", rec.Code, rec.Header())
	}
}
