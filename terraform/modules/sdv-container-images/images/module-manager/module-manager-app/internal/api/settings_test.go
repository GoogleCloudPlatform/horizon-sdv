// Copyright (c) 2026 Accenture, All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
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
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	horizonv1alpha1 "github.com/acn-horizon-sdv/module-manager/api/v1alpha1"
	"github.com/acn-horizon-sdv/module-manager/internal/controller"
)

func wantStorageMirrorUI(t *testing.T, srv *testAPI, claims map[string]any, want string) {
	t.Helper()
	rec := srv.call(t, "GET", "/settings/storage-mirror-ui", "", claims)
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != want {
		t.Errorf("GET /settings/storage-mirror-ui = %d %s, want 200 %s", rec.Code, got, want)
	}
}

func TestStorageMirrorUISetting(t *testing.T) {
	iss, v := newAuthFixture(t)
	srv := newTestAPI(t, iss, newTestAuth(t, v, true))

	wantStorageMirrorUI(t, srv, viewerClaims, `{"storageMirrorUi":false}`)
	for _, value := range []string{"true", "false"} {
		body := `{"storageMirrorUi":` + value + `}`
		if rec := srv.call(t, "PUT", "/settings/storage-mirror-ui", body, adminClaims); rec.Code != http.StatusOK {
			t.Fatalf("PUT %s = %d %s, want 200", body, rec.Code, rec.Body)
		}
		wantStorageMirrorUI(t, srv, viewerClaims, body)
	}
}

func TestStorageMirrorUIRefusesABodyWithoutTheValue(t *testing.T) {
	iss, v := newAuthFixture(t)
	srv := newTestAPI(t, iss, newTestAuth(t, v, true))
	srv.state.st.StorageMirrorUI = true
	for _, body := range []string{``, `{bad`, `{}`, `{"storageMirrorUi":null}`, `{"storageMirrorUi":"false"}`, `{"allowedSubmittedFrom":[]}`} {
		if rec := srv.call(t, "PUT", "/settings/storage-mirror-ui", body, adminClaims); rec.Code != http.StatusBadRequest {
			t.Errorf("PUT %q = %d %s, want 400", body, rec.Code, rec.Body)
		}
	}
	if !srv.state.st.StorageMirrorUI || srv.state.updates != 0 {
		t.Errorf("a refused body changed the state: %+v after %d updates", srv.state.st, srv.state.updates)
	}
}

func TestSettingsDoNotResetEachOther(t *testing.T) {
	iss, v := newAuthFixture(t)
	srv := newTestAPI(t, iss, newTestAuth(t, v, true))
	srv.state.st = controller.State{
		EnabledModules:      []string{"mod-11223344"},
		ModuleIDs:           map[string]string{"sample": "mod-11223344"},
		WorkflowsVisibility: &controller.WorkflowsVisibilitySettings{AllowedSubmittedFrom: []string{"api"}},
	}
	put := func(path, body string) {
		t.Helper()
		if rec := srv.call(t, "PUT", path, body, adminClaims); rec.Code != http.StatusOK {
			t.Fatalf("PUT %s %s = %d %s, want 200", path, body, rec.Code, rec.Body)
		}
	}

	put("/settings/storage-mirror-ui", `{"storageMirrorUi":true}`)
	st := srv.state.st
	if st.WorkflowsVisibility == nil || !slices.Equal(st.WorkflowsVisibility.AllowedSubmittedFrom, []string{"api"}) {
		t.Errorf("workflows visibility = %+v after the storage mirror UI change, want [api]", st.WorkflowsVisibility)
	}
	if !slices.Equal(st.EnabledModules, []string{"mod-11223344"}) || st.ModuleIDs["sample"] != "mod-11223344" {
		t.Errorf("module state changed: %+v", st)
	}

	// Clients that predate storageMirrorUi send these bodies.
	for _, body := range []string{`{"allowedSubmittedFrom":["developer-portal"]}`, `{"allowedSubmittedFrom":null}`, `{}`} {
		put("/settings/workflows-visibility", body)
		if !srv.state.st.StorageMirrorUI {
			t.Fatalf("PUT /settings/workflows-visibility %s reset storageMirrorUi", body)
		}
	}
}

func TestConcurrentSettingsWritesKeepBoth(t *testing.T) {
	iss, v := newAuthFixture(t)
	srv := newTestAPI(t, iss, newTestAuth(t, v, true))
	token := iss.Token(t, iss.Claims(adminClaims))
	for range 20 {
		srv.state.st = controller.State{}
		var wg sync.WaitGroup
		for path, body := range map[string]string{
			"/settings/storage-mirror-ui":    `{"storageMirrorUi":true}`,
			"/settings/workflows-visibility": `{"allowedSubmittedFrom":["api"]}`,
		} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if rec := srv.callWithToken("PUT", path, body, token); rec.Code != http.StatusOK {
					t.Errorf("PUT %s = %d %s, want 200", path, rec.Code, rec.Body)
				}
			}()
		}
		wg.Wait()
		if st := srv.state.st; !st.StorageMirrorUI || st.WorkflowsVisibility == nil {
			t.Fatalf("one setting was lost: %+v", st)
		}
	}
}

// clusterAPI serves the API with the real StateStoreCR on a fake cluster that stores the visibility
// list [api] and no storageMirrorUi.
type clusterAPI struct {
	*testAPI
	client client.Client
	// refuseWrites makes every status write fail.
	refuseWrites bool
	// lagging, when set, is what reads return, like an informer that has not seen the last write.
	lagging *horizonv1alpha1.ModuleManagerState
}

func newClusterAPI(t *testing.T) *clusterAPI {
	t.Helper()
	iss, v := newAuthFixture(t)
	s := runtime.NewScheme()
	if err := horizonv1alpha1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	a := &clusterAPI{}
	a.client = fake.NewClientBuilder().WithScheme(s).
		WithStatusSubresource(&horizonv1alpha1.ModuleManagerState{}).
		WithObjects(&horizonv1alpha1.ModuleManagerState{
			ObjectMeta: metav1.ObjectMeta{Namespace: "module-manager", Name: controller.DefaultModuleManagerStateName},
			Status: horizonv1alpha1.ModuleManagerStateStatus{
				WorkflowsVisibility: &horizonv1alpha1.WorkflowsVisibilitySettings{AllowedSubmittedFrom: []string{"api"}},
			},
		}).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if a.lagging != nil {
					a.lagging.DeepCopyInto(obj.(*horizonv1alpha1.ModuleManagerState))
					return nil
				}
				return c.Get(ctx, key, obj, opts...)
			},
			SubResourceUpdate: func(ctx context.Context, c client.Client, sub string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
				if a.refuseWrites {
					return errors.New("cluster is down")
				}
				return c.SubResource(sub).Update(ctx, obj, opts...)
			},
		}).
		Build()
	h := NewHandler(a.client, a.client, controller.NewStateStoreCR(a.client, "module-manager", ""), emptyCatalog{}, "module-manager", "argocd", "horizon-sdv", "https://example.com/repo.git", "main", "", nil)
	a.testAPI = &testAPI{iss: iss, mux: h.Routes(newTestAuth(t, v, true))}
	return a
}

// stored returns the resource the cluster holds.
func (a *clusterAPI) stored(t *testing.T) *horizonv1alpha1.ModuleManagerState {
	t.Helper()
	obj := &horizonv1alpha1.ModuleManagerState{}
	if err := a.client.Get(context.Background(), client.ObjectKey{Namespace: "module-manager", Name: controller.DefaultModuleManagerStateName}, obj); err != nil {
		t.Fatal(err)
	}
	return obj
}

func (a *clusterAPI) wantStored(t *testing.T, visibility string, mirrorUI bool) {
	t.Helper()
	st := a.stored(t).Status
	if st.WorkflowsVisibility == nil || !slices.Equal(st.WorkflowsVisibility.AllowedSubmittedFrom, []string{visibility}) {
		t.Errorf("stored workflows visibility = %+v, want [%s]", st.WorkflowsVisibility, visibility)
	}
	if st.StorageMirrorUI != mirrorUI {
		t.Errorf("stored storageMirrorUi = %t, want %t", st.StorageMirrorUI, mirrorUI)
	}
}

func (a *clusterAPI) put(t *testing.T, path, body string, want int) {
	t.Helper()
	if rec := a.call(t, "PUT", path, body, adminClaims); rec.Code != want {
		t.Fatalf("PUT %s %s = %d %s, want %d", path, body, rec.Code, rec.Body, want)
	}
}

func (a *clusterAPI) wantGet(t *testing.T, path, want string) {
	t.Helper()
	rec := a.call(t, "GET", path, "", viewerClaims)
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != want {
		t.Errorf("GET %s = %d %s, want 200 %s", path, rec.Code, got, want)
	}
}

const (
	visibilityPath = "/settings/workflows-visibility"
	mirrorUIPath   = "/settings/storage-mirror-ui"
	putPortal      = `{"allowedSubmittedFrom":["portal"]}`
	putMirrorOn    = `{"storageMirrorUi":true}`
)

func TestRefusedSettingIsNotStoredByTheNextSave(t *testing.T) {
	t.Run("workflows visibility refused", func(t *testing.T) {
		a := newClusterAPI(t)
		a.refuseWrites = true
		a.put(t, visibilityPath, putPortal, http.StatusInternalServerError)
		a.refuseWrites = false
		a.wantGet(t, visibilityPath, `{"allowedSubmittedFrom":["api"]}`)
		a.put(t, mirrorUIPath, putMirrorOn, http.StatusOK)
		a.wantStored(t, "api", true)
	})
	t.Run("storage mirror UI refused", func(t *testing.T) {
		a := newClusterAPI(t)
		a.refuseWrites = true
		a.put(t, mirrorUIPath, putMirrorOn, http.StatusInternalServerError)
		a.refuseWrites = false
		a.wantGet(t, mirrorUIPath, `{"storageMirrorUi":false}`)
		a.put(t, visibilityPath, putPortal, http.StatusOK)
		a.wantStored(t, "portal", false)
	})
}

func TestStaleReadAfterASaveIsNotWrittenBack(t *testing.T) {
	for _, tc := range []struct{ name, first, firstBody, second, secondBody string }{
		{"storage mirror UI saved first", mirrorUIPath, putMirrorOn, visibilityPath, putPortal},
		{"workflows visibility saved first", visibilityPath, putPortal, mirrorUIPath, putMirrorOn},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newClusterAPI(t)
			before := a.stored(t)
			a.put(t, tc.first, tc.firstBody, http.StatusOK)

			a.lagging = before
			if rec := a.call(t, "GET", tc.first, "", viewerClaims); rec.Code != http.StatusOK {
				t.Fatalf("GET %s = %d %s, want 200", tc.first, rec.Code, rec.Body)
			}
			a.lagging = nil

			a.put(t, tc.second, tc.secondBody, http.StatusOK)
			a.wantStored(t, "portal", true)
		})
	}
}
