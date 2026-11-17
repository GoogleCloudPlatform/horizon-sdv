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
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func withFastMTKDrain(t *testing.T) {
	t.Helper()
	oldPoll, oldStage := mtkDrainPollInterval, mtkDrainStageTimeout
	mtkDrainPollInterval = time.Millisecond
	mtkDrainStageTimeout = 30 * time.Millisecond
	t.Cleanup(func() { mtkDrainPollInterval, mtkDrainStageTimeout = oldPoll, oldStage })
}

func mtkTestScheme() *runtime.Scheme {
	s := runtime.NewScheme()
	gvks := []schema.GroupVersionKind{
		argoCDApplicationGVK,
		mtkGVK("MTKConnectDevice"),
		mtkGVK("MTKConnectTestbench"),
		mtkGVK("MTKConnectInstance"),
	}
	for _, gvk := range gvks {
		s.AddKnownTypeWithName(gvk, &unstructured.Unstructured{})
		s.AddKnownTypeWithName(schema.GroupVersionKind{Group: gvk.Group, Version: gvk.Version, Kind: gvk.Kind + "List"}, &unstructured.UnstructuredList{})
	}
	return s
}

func mtkObj(kind, namespace, name string, finalizers ...string) *unstructured.Unstructured {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(mtkGVK(kind))
	u.SetNamespace(namespace)
	u.SetName(name)
	if len(finalizers) > 0 {
		u.SetFinalizers(finalizers)
	}
	return u
}

func TestDrainMTKConnectModuleRemovesObjects(t *testing.T) {
	withFastMTKDrain(t)
	tb := mtkObj("MTKConnectTestbench", "sbx-workflows", "bench-a")
	dev := mtkObj("MTKConnectDevice", "sbx-workflows", "bench-a-1")
	inst := mtkObj("MTKConnectInstance", "sbx-mtk-connect", "default")
	c := fake.NewClientBuilder().WithScheme(mtkTestScheme()).WithObjects(tb, dev, inst).Build()
	if err := DrainMTKConnectModule(context.Background(), c, testArgoNS, "mtk-connect", "namespacePrefix: sbx-\n"); err != nil {
		t.Fatal(err)
	}
	checks := []struct {
		kind string
		key  client.ObjectKey
	}{
		{"MTKConnectTestbench", client.ObjectKey{Namespace: "sbx-workflows", Name: "bench-a"}},
		{"MTKConnectDevice", client.ObjectKey{Namespace: "sbx-workflows", Name: "bench-a-1"}},
		{"MTKConnectInstance", client.ObjectKey{Namespace: "sbx-mtk-connect", Name: "default"}},
	}
	for _, check := range checks {
		u := &unstructured.Unstructured{}
		u.SetGroupVersionKind(mtkGVK(check.kind))
		err := c.Get(context.Background(), check.key, u)
		if !errors.IsNotFound(err) {
			t.Fatalf("%s %s still present: %v", check.kind, check.key, err)
		}
	}
}

func TestDrainMTKConnectModuleTimesOutAndLeavesTheFinalizer(t *testing.T) {
	withFastMTKDrain(t)
	tb := mtkObj("MTKConnectTestbench", "workflows", "bench-a", "mtkconnect.horizon-sdv.io/agent-cleanup")
	c := fake.NewClientBuilder().WithScheme(mtkTestScheme()).WithObjects(tb).Build()
	err := DrainMTKConnectModule(context.Background(), c, testArgoNS, "mtk-connect", "")
	if err == nil {
		t.Fatal("expected a timeout")
	}
	got := &unstructured.Unstructured{}
	got.SetGroupVersionKind(mtkGVK("MTKConnectTestbench"))
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: "workflows", Name: "bench-a"}, got); err != nil {
		t.Fatal(err)
	}
	if len(got.GetFinalizers()) != 1 {
		t.Fatalf("finalizers %#v", got.GetFinalizers())
	}
}

func TestDrainMTKConnectModuleIgnoresOtherModules(t *testing.T) {
	tb := mtkObj("MTKConnectTestbench", "workflows", "bench-a")
	c := fake.NewClientBuilder().WithScheme(mtkTestScheme()).WithObjects(tb).Build()
	if err := DrainMTKConnectModule(context.Background(), c, testArgoNS, "sample", ""); err != nil {
		t.Fatal(err)
	}
	got := &unstructured.Unstructured{}
	got.SetGroupVersionKind(mtkGVK("MTKConnectTestbench"))
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: "workflows", Name: "bench-a"}, got); err != nil {
		t.Fatal(err)
	}
}

func TestPauseMTKConnectIntegrationForDrain(t *testing.T) {
	app := &unstructured.Unstructured{}
	app.SetGroupVersionKind(argoCDApplicationGVK)
	app.SetNamespace("argocd")
	app.SetName("mod-mtk-connect-integration")
	c := fake.NewClientBuilder().WithScheme(mtkTestScheme()).WithObjects(app).Build()
	if err := pauseMTKConnectIntegrationForDrain(context.Background(), c, "argocd", "mtk-connect"); err != nil {
		t.Fatal(err)
	}
	got := &unstructured.Unstructured{}
	got.SetGroupVersionKind(argoCDApplicationGVK)
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: "argocd", Name: "mod-mtk-connect-integration"}, got); err != nil {
		t.Fatal(err)
	}
	if got.GetAnnotations()["argocd.argoproj.io/skip-reconcile"] != "true" {
		t.Fatalf("annotations %#v", got.GetAnnotations())
	}
	if err := resumeMTKConnectIntegrationAfterFailedDrain(context.Background(), c, "argocd", "mtk-connect"); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: "argocd", Name: "mod-mtk-connect-integration"}, got); err != nil {
		t.Fatal(err)
	}
	if _, ok := got.GetAnnotations()["argocd.argoproj.io/skip-reconcile"]; ok {
		t.Fatalf("skip-reconcile still set: %#v", got.GetAnnotations())
	}
}

const (
	mtkTestFinalizer      = "mtkconnect.horizon-sdv.io/agent-cleanup"
	mtkTestIntegrationApp = "mod-mtk-connect-integration"
	mtkTestOperatorApp    = "mod-mtk-connect-operator"
)

func mtkTestClient(funcs interceptor.Funcs, objs ...client.Object) client.Client {
	return fake.NewClientBuilder().WithScheme(mtkTestScheme()).WithObjects(objs...).WithInterceptorFuncs(funcs).Build()
}

// mtkApp is an Argo CD Application with automated sync and self-heal, as the module's children have.
func mtkApp(name string) *unstructured.Unstructured {
	app := &unstructured.Unstructured{}
	app.SetGroupVersionKind(argoCDApplicationGVK)
	app.SetNamespace(testArgoNS)
	app.SetName(name)
	app.Object["spec"] = map[string]interface{}{
		"syncPolicy": map[string]interface{}{
			"automated": map[string]interface{}{
				"prune":    true,
				"selfHeal": true,
			},
		},
	}
	return app
}

// mtkOperatorAppWithSuffixes is the operator Application with Helm values carrying testbenchNamespaceSuffixes.
func mtkOperatorAppWithSuffixes(suffixes ...string) *unstructured.Unstructured {
	app := mtkApp(mtkTestOperatorApp)
	lines := make([]string, 0, len(suffixes)+1)
	lines = append(lines, "testbenchNamespaceSuffixes:")
	for _, s := range suffixes {
		lines = append(lines, "  - "+s)
	}
	app.Object["spec"] = map[string]interface{}{
		"source": map[string]interface{}{
			"helm": map[string]interface{}{
				"values": strings.Join(lines, "\n") + "\n",
			},
		},
		"syncPolicy": map[string]interface{}{
			"automated": map[string]interface{}{
				"prune":    true,
				"selfHeal": true,
			},
		},
	}
	return app
}

func mtkGet(t *testing.T, c client.Client, gvk schema.GroupVersionKind, namespace, name string) (*unstructured.Unstructured, bool) {
	t.Helper()
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(gvk)
	err := c.Get(context.Background(), client.ObjectKey{Namespace: namespace, Name: name}, u)
	if errors.IsNotFound(err) {
		return nil, false
	}
	if err != nil {
		t.Fatalf("get %s %s/%s: %v", gvk.Kind, namespace, name, err)
	}
	return u, true
}

// mtkAppState returns whether skip-reconcile is set on the Application and the value of selfHeal.
func mtkAppState(t *testing.T, c client.Client, name string) (paused, selfHeal bool) {
	t.Helper()
	app, ok := mtkGet(t, c, argoCDApplicationGVK, testArgoNS, name)
	if !ok {
		t.Fatalf("Application %s must exist", name)
	}
	_, paused = app.GetAnnotations()[argoCDSkipReconcileAnnotationKey]
	selfHeal, found, err := unstructured.NestedBool(app.Object, "spec", "syncPolicy", "automated", "selfHeal")
	if err != nil || !found {
		t.Fatalf("Application %s selfHeal (found=%v, err=%v)", name, found, err)
	}
	return paused, selfHeal
}

func TestDrainMTKConnectModule_CRDsNotInstalledIsNoOp(t *testing.T) {
	c := mtkTestClient(interceptor.Funcs{
		List: func(_ context.Context, _ client.WithWatch, list client.ObjectList, _ ...client.ListOption) error {
			gvk := list.GetObjectKind().GroupVersionKind()
			return &meta.NoKindMatchError{GroupKind: gvk.GroupKind(), SearchedVersions: []string{gvk.Version}}
		},
	})
	if err := DrainMTKConnectModule(context.Background(), c, testArgoNS, mtkConnectModuleName, ""); err != nil {
		t.Fatalf("expected no-op when the CRDs are absent, got: %v", err)
	}
}

func TestDrainMTKConnectModule_ContextCancelStopsWaiting(t *testing.T) {
	withFastMTKDrain(t)
	mtkDrainStageTimeout = time.Minute

	c := mtkTestClient(interceptor.Funcs{}, mtkObj("MTKConnectTestbench", "workflows", "stuck", mtkTestFinalizer))
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	if err := DrainMTKConnectModule(ctx, c, testArgoNS, mtkConnectModuleName, ""); err != context.DeadlineExceeded {
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}
}

// Devices go before their testbench, the workflows namespace before the jenkins namespace, and the
// instance last: a testbench finalizer needs the instance to reach MTK Connect.
func TestDrainMTKConnectModule_DrainsBothNamespacesInOrder(t *testing.T) {
	withFastMTKDrain(t)

	var mu sync.Mutex
	var order []string
	c := mtkTestClient(interceptor.Funcs{
		Delete: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
			mu.Lock()
			order = append(order, obj.GetNamespace()+"/"+obj.GetObjectKind().GroupVersionKind().Kind)
			mu.Unlock()
			return cl.Delete(ctx, obj, opts...)
		},
	},
		mtkObj("MTKConnectInstance", "sbx-mtk-connect", "default"),
		mtkObj("MTKConnectTestbench", "sbx-jenkins", "j-build-1"),
		mtkObj("MTKConnectDevice", "sbx-jenkins", "j-build-1-1"),
		mtkObj("MTKConnectTestbench", "sbx-workflows", "tb-1"),
		mtkObj("MTKConnectDevice", "sbx-workflows", "tb-1-1"),
	)

	if err := DrainMTKConnectModule(context.Background(), c, testArgoNS, mtkConnectModuleName, "namespacePrefix: sbx-\n"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{
		"sbx-workflows/MTKConnectDevice",
		"sbx-workflows/MTKConnectTestbench",
		"sbx-jenkins/MTKConnectDevice",
		"sbx-jenkins/MTKConnectTestbench",
		"sbx-mtk-connect/MTKConnectInstance",
	}
	if strings.Join(order, ",") != strings.Join(want, ",") {
		t.Fatalf("delete order = %v, want %v", order, want)
	}
	if _, ok := mtkGet(t, c, mtkGVK("MTKConnectTestbench"), "sbx-jenkins", "j-build-1"); ok {
		t.Error("the testbench in the jenkins namespace should have been drained")
	}
}

func TestDrainMTKConnectModule_UsesOperatorApplicationSuffixes(t *testing.T) {
	withFastMTKDrain(t)
	c := mtkTestClient(interceptor.Funcs{},
		mtkOperatorAppWithSuffixes("workflows", "custom"),
		mtkObj("MTKConnectTestbench", "sbx-custom", "tb-custom"),
		mtkObj("MTKConnectDevice", "sbx-custom", "tb-custom-1"),
		mtkObj("MTKConnectInstance", "sbx-mtk-connect", "default"),
	)
	if err := DrainMTKConnectModule(context.Background(), c, testArgoNS, mtkConnectModuleName, "namespacePrefix: sbx-\n"); err != nil {
		t.Fatal(err)
	}
	if _, ok := mtkGet(t, c, mtkGVK("MTKConnectTestbench"), "sbx-custom", "tb-custom"); ok {
		t.Error("custom suffix from the operator Application must be drained")
	}
	if _, ok := mtkGet(t, c, mtkGVK("MTKConnectInstance"), "sbx-mtk-connect", "default"); ok {
		t.Error("the instance must be drained after the custom namespace")
	}
}

func TestDrainMTKConnectModule_DoesNotDrainSiblingEnvPrefix(t *testing.T) {
	withFastMTKDrain(t)
	c := mtkTestClient(interceptor.Funcs{},
		mtkOperatorAppWithSuffixes("workflows", "jenkins"),
		mtkObj("MTKConnectTestbench", "sbx-workflows", "tb-sbx"),
		mtkObj("MTKConnectTestbench", "sbx-2-workflows", "tb-sibling"),
		mtkObj("MTKConnectInstance", "sbx-mtk-connect", "default"),
	)
	if err := DrainMTKConnectModule(context.Background(), c, testArgoNS, mtkConnectModuleName, "namespacePrefix: sbx-\n"); err != nil {
		t.Fatal(err)
	}
	if _, ok := mtkGet(t, c, mtkGVK("MTKConnectTestbench"), "sbx-workflows", "tb-sbx"); ok {
		t.Error("exact prefix+suffix namespace must be drained")
	}
	if _, ok := mtkGet(t, c, mtkGVK("MTKConnectTestbench"), "sbx-2-workflows", "tb-sibling"); !ok {
		t.Error("a sibling environment whose prefix extends this one must not be drained")
	}
}

func TestDrainMTKConnectModule_MainEnvIgnoresSubEnvNamespaces(t *testing.T) {
	withFastMTKDrain(t)
	c := mtkTestClient(interceptor.Funcs{},
		mtkObj("MTKConnectTestbench", "workflows", "tb-main"),
		mtkObj("MTKConnectTestbench", "sbx-workflows", "tb-sub"),
		mtkObj("MTKConnectInstance", "mtk-connect", "default"),
	)
	if err := DrainMTKConnectModule(context.Background(), c, testArgoNS, mtkConnectModuleName, ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := mtkGet(t, c, mtkGVK("MTKConnectTestbench"), "workflows", "tb-main"); ok {
		t.Error("main-env workflows must be drained")
	}
	if _, ok := mtkGet(t, c, mtkGVK("MTKConnectTestbench"), "sbx-workflows", "tb-sub"); !ok {
		t.Error("sub-environment namespaces must not be drained when namespacePrefix is empty")
	}
}

func TestDrainMTKConnectModule_OperatorAppGetErrorFails(t *testing.T) {
	withFastMTKDrain(t)
	c := mtkTestClient(interceptor.Funcs{
		Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if key.Name == mtkTestOperatorApp {
				return fmt.Errorf("synthetic get failure")
			}
			return cl.Get(ctx, key, obj, opts...)
		},
	}, mtkObj("MTKConnectInstance", "mtk-connect", "default"))
	err := DrainMTKConnectModule(context.Background(), c, testArgoNS, mtkConnectModuleName, "")
	if err == nil || !strings.Contains(err.Error(), "synthetic get failure") {
		t.Fatalf("expected operator Application get error, got %v", err)
	}
	if _, ok := mtkGet(t, c, mtkGVK("MTKConnectInstance"), "mtk-connect", "default"); !ok {
		t.Error("instance must remain when suffix discovery fails")
	}
}

func TestDrainMTKConnectModule_OperatorAppMalformedValuesFails(t *testing.T) {
	withFastMTKDrain(t)
	app := mtkApp(mtkTestOperatorApp)
	app.Object["spec"] = map[string]interface{}{
		"source": map[string]interface{}{
			"helm": map[string]interface{}{
				"values": "testbenchNamespaceSuffixes: [\n",
			},
		},
	}
	c := mtkTestClient(interceptor.Funcs{}, app, mtkObj("MTKConnectInstance", "mtk-connect", "default"))
	err := DrainMTKConnectModule(context.Background(), c, testArgoNS, mtkConnectModuleName, "")
	if err == nil || !strings.Contains(err.Error(), "parse operator Application helm values") {
		t.Fatalf("expected helm values parse error, got %v", err)
	}
}

func TestDrainMTKConnectModule_MissingOperatorAppUsesDefaults(t *testing.T) {
	withFastMTKDrain(t)
	c := mtkTestClient(interceptor.Funcs{},
		mtkObj("MTKConnectTestbench", "workflows", "tb-main"),
		mtkObj("MTKConnectInstance", "mtk-connect", "default"),
	)
	if err := DrainMTKConnectModule(context.Background(), c, testArgoNS, mtkConnectModuleName, ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := mtkGet(t, c, mtkGVK("MTKConnectTestbench"), "workflows", "tb-main"); ok {
		t.Error("defaults must drain workflows when the operator Application is absent")
	}
}

func TestDrainMTKConnectModule_TimeoutNamesBlockerAndKeepsTheInstance(t *testing.T) {
	withFastMTKDrain(t)

	c := mtkTestClient(interceptor.Funcs{},
		mtkObj("MTKConnectTestbench", "jenkins", "j-stuck", mtkTestFinalizer),
		mtkObj("MTKConnectInstance", "mtk-connect", "default"),
	)

	err := DrainMTKConnectModule(context.Background(), c, testArgoNS, mtkConnectModuleName, "")
	if err == nil {
		t.Fatal("expected a timeout error")
	}
	for _, want := range []string{"timed out", "MTKConnectTestbench", `"jenkins"`, "j-stuck"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not contain %q", err.Error(), want)
		}
	}
	inst, ok := mtkGet(t, c, mtkGVK("MTKConnectInstance"), "mtk-connect", "default")
	if !ok || inst.GetDeletionTimestamp() != nil {
		t.Errorf("the instance must stay while a testbench blocks the drain (exists=%v)", ok)
	}
}

func TestPauseMTKConnectIntegrationForDrain_LeavesTheOperatorApplicationAlone(t *testing.T) {
	c := mtkTestClient(interceptor.Funcs{}, mtkApp(mtkTestIntegrationApp), mtkApp(mtkTestOperatorApp))
	if err := pauseMTKConnectIntegrationForDrain(context.Background(), c, testArgoNS, mtkConnectModuleName); err != nil {
		t.Fatal(err)
	}
	if paused, _ := mtkAppState(t, c, mtkTestIntegrationApp); !paused {
		t.Error("the integration Application must be paused: it renders the MTKConnectInstance")
	}
	if paused, selfHeal := mtkAppState(t, c, mtkTestOperatorApp); paused || !selfHeal {
		t.Errorf("the operator Application must be untouched (paused=%v, selfHeal=%v)", paused, selfHeal)
	}
}

func TestMTKConnectIntegrationDrainHelpers_NoOpForOtherModulesAndMissingApplication(t *testing.T) {
	c := mtkTestClient(interceptor.Funcs{}, mtkApp(mtkTestIntegrationApp))
	ctx := context.Background()
	steps := map[string]func(context.Context, client.Client, string, string) error{
		"pause":    pauseMTKConnectIntegrationForDrain,
		"resume":   resumeMTKConnectIntegrationAfterFailedDrain,
		"complete": completeMTKConnectIntegrationDrain,
		"recover":  recoverMTKConnectIntegrationAfterIncompleteCompletion,
	}
	for name, step := range steps {
		if err := step(ctx, c, testArgoNS, "sample"); err != nil {
			t.Errorf("%s for another module: %v", name, err)
		}
	}
	if paused, selfHeal := mtkAppState(t, c, mtkTestIntegrationApp); paused || !selfHeal {
		t.Errorf("another module must not change the Application (paused=%v, selfHeal=%v)", paused, selfHeal)
	}

	empty := mtkTestClient(interceptor.Funcs{})
	for name, step := range steps {
		if err := step(ctx, empty, testArgoNS, mtkConnectModuleName); err != nil {
			t.Errorf("%s without the Application: %v", name, err)
		}
	}
}

func TestCompleteAndRecoverMTKConnectIntegrationDrain(t *testing.T) {
	c := mtkTestClient(interceptor.Funcs{}, mtkApp(mtkTestIntegrationApp))
	ctx := context.Background()
	if err := pauseMTKConnectIntegrationForDrain(ctx, c, testArgoNS, mtkConnectModuleName); err != nil {
		t.Fatal(err)
	}
	if err := completeMTKConnectIntegrationDrain(ctx, c, testArgoNS, mtkConnectModuleName); err != nil {
		t.Fatal(err)
	}
	if paused, selfHeal := mtkAppState(t, c, mtkTestIntegrationApp); paused || selfHeal {
		t.Errorf("after completion the Application reconciles with self-heal off (paused=%v, selfHeal=%v)", paused, selfHeal)
	}
	if err := recoverMTKConnectIntegrationAfterIncompleteCompletion(ctx, c, testArgoNS, mtkConnectModuleName); err != nil {
		t.Fatal(err)
	}
	if paused, selfHeal := mtkAppState(t, c, mtkTestIntegrationApp); paused || !selfHeal {
		t.Errorf("recovery restores self-heal and leaves the Application reconciling (paused=%v, selfHeal=%v)", paused, selfHeal)
	}
}

func TestPerformModuleDisable_MTKConnectDrainFailureLeavesModuleEnabled(t *testing.T) {
	withFastMTKDrain(t)

	c := mtkTestClient(interceptor.Funcs{},
		mtkApp(ApplicationName(mtkConnectModuleName)), mtkApp(mtkTestIntegrationApp),
		mtkObj("MTKConnectTestbench", "workflows", "stuck", mtkTestFinalizer),
		mtkObj("MTKConnectInstance", "mtk-connect", "default"),
	)
	store := &memStateStore{state: stateForModules(mtkConnectModuleName)}

	err := PerformModuleDisable(context.Background(), c, store, nil, testArgoNS, "module-manager", mtkConnectModuleName, mtkConnectModuleName, false, "")
	if err == nil || !strings.Contains(err.Error(), "stuck") {
		t.Fatalf("expected a drain error naming the blocking testbench, got %v", err)
	}
	if got := store.disabledOrder(); len(got) != 0 {
		t.Errorf("state must be untouched on drain failure, disabled=%v", got)
	}
	if _, ok := mtkGet(t, c, argoCDApplicationGVK, testArgoNS, ApplicationName(mtkConnectModuleName)); !ok {
		t.Error("the parent Application must not be deleted when the drain fails")
	}
	if paused, selfHeal := mtkAppState(t, c, mtkTestIntegrationApp); paused || !selfHeal {
		t.Errorf("the integration Application must reconcile with self-heal on after a failed drain (paused=%v, selfHeal=%v)", paused, selfHeal)
	}
	if _, ok := mtkGet(t, c, mtkGVK("MTKConnectInstance"), "mtk-connect", "default"); !ok {
		t.Error("the instance must stay when the drain fails before its stage")
	}
}

func TestPerformModuleDisable_MTKConnectDrainsThenDeletesParent(t *testing.T) {
	withFastMTKDrain(t)

	sawParentDelete := false
	c := mtkTestClient(interceptor.Funcs{
		Delete: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
			if obj.GetName() == ApplicationName(mtkConnectModuleName) {
				sawParentDelete = true
				if paused, selfHeal := mtkAppState(t, cl, mtkTestIntegrationApp); paused || selfHeal {
					t.Errorf("before the parent delete the integration Application reconciles with self-heal off (paused=%v, selfHeal=%v)", paused, selfHeal)
				}
				if _, ok := mtkGet(t, cl, mtkGVK("MTKConnectInstance"), "sbx-mtk-connect", "default"); ok {
					t.Error("the instance must be gone before the parent delete")
				}
			}
			return cl.Delete(ctx, obj, opts...)
		},
	},
		mtkApp(ApplicationName(mtkConnectModuleName)), mtkApp(mtkTestIntegrationApp),
		mtkObj("MTKConnectTestbench", "sbx-workflows", "tb-1"),
		mtkObj("MTKConnectDevice", "sbx-workflows", "tb-1-1"),
		mtkObj("MTKConnectTestbench", "sbx-jenkins", "j-build-1"),
		mtkObj("MTKConnectInstance", "sbx-mtk-connect", "default"),
	)
	store := &memStateStore{state: stateForModules(mtkConnectModuleName)}

	err := PerformModuleDisable(context.Background(), c, store, nil, testArgoNS, "module-manager", mtkConnectModuleName, mtkConnectModuleName, false, "namespacePrefix: sbx-\n")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !sawParentDelete {
		t.Error("the parent Application delete was not observed")
	}
	if _, ok := mtkGet(t, c, argoCDApplicationGVK, testArgoNS, ApplicationName(mtkConnectModuleName)); ok {
		t.Error("the parent Application should be deleted after a successful drain")
	}
	for _, check := range []struct{ kind, namespace, name string }{
		{"MTKConnectTestbench", "sbx-workflows", "tb-1"},
		{"MTKConnectDevice", "sbx-workflows", "tb-1-1"},
		{"MTKConnectTestbench", "sbx-jenkins", "j-build-1"},
	} {
		if _, ok := mtkGet(t, c, mtkGVK(check.kind), check.namespace, check.name); ok {
			t.Errorf("%s %s/%s should have been drained", check.kind, check.namespace, check.name)
		}
	}
	if got := store.disabledOrder(); len(got) != 1 || got[0] != mtkConnectModuleName {
		t.Errorf("state should record the module as disabled, got %v", got)
	}
}

// failThirdIntegrationPatch fails the third Patch on the integration Application: #1 pause sets
// skip-reconcile, #2 turns self-heal off, #3 is the clear of skip-reconcile that fails here.
func failThirdIntegrationPatch() interceptor.Funcs {
	var mu sync.Mutex
	patchCount := 0
	return interceptor.Funcs{
		Patch: func(ctx context.Context, cl client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
			if obj.GetObjectKind().GroupVersionKind() == argoCDApplicationGVK && obj.GetName() == mtkTestIntegrationApp {
				mu.Lock()
				patchCount++
				n := patchCount
				mu.Unlock()
				if n == 3 {
					return fmt.Errorf("injected failure clearing skip-reconcile")
				}
			}
			return cl.Patch(ctx, obj, patch, opts...)
		},
	}
}

func TestPerformModuleDisable_MTKConnectCompleteFailureRecoversIntegrationApplication(t *testing.T) {
	withFastMTKDrain(t)

	c := mtkTestClient(failThirdIntegrationPatch(),
		mtkApp(ApplicationName(mtkConnectModuleName)), mtkApp(mtkTestIntegrationApp),
		mtkObj("MTKConnectTestbench", "workflows", "tb-1"),
		mtkObj("MTKConnectInstance", "mtk-connect", "default"),
	)
	store := &memStateStore{state: stateForModules(mtkConnectModuleName)}

	err := PerformModuleDisable(context.Background(), c, store, nil, testArgoNS, "module-manager", mtkConnectModuleName, mtkConnectModuleName, false, "")
	if err == nil || !strings.Contains(err.Error(), "injected failure clearing skip-reconcile") {
		t.Fatalf("expected the injected completion failure, got %v", err)
	}
	if got := store.disabledOrder(); len(got) != 0 {
		t.Errorf("state must be untouched when completion fails, disabled=%v", got)
	}
	if _, ok := mtkGet(t, c, argoCDApplicationGVK, testArgoNS, ApplicationName(mtkConnectModuleName)); !ok {
		t.Error("the parent Application must not be deleted when completion fails")
	}
	if paused, selfHeal := mtkAppState(t, c, mtkTestIntegrationApp); paused || !selfHeal {
		t.Errorf("recovery must leave the integration Application reconciling with self-heal on (paused=%v, selfHeal=%v)", paused, selfHeal)
	}
}

func TestPlatformDrainer_DisableOne_MTKConnectDrainFailureResumesIntegrationApplication(t *testing.T) {
	withFastMTKDrain(t)
	t.Setenv("MODULE_CONFIG", "")

	c := mtkTestClient(interceptor.Funcs{},
		mtkApp(ApplicationName(mtkConnectModuleName)), mtkApp(mtkTestIntegrationApp),
		mtkObj("MTKConnectTestbench", "jenkins", "j-stuck", mtkTestFinalizer),
	)
	d, store := testDrainer(c, stateForModules(mtkConnectModuleName), []CatalogEntry{{Name: mtkConnectModuleName}})

	err := d.disableOne(context.Background(), mtkConnectModuleName, false)
	if err == nil || !strings.Contains(err.Error(), "j-stuck") {
		t.Fatalf("expected a drain error naming the blocking testbench, got %v", err)
	}
	if got := store.disabledOrder(); len(got) != 0 {
		t.Errorf("state must be untouched on drain failure, disabled=%v", got)
	}
	if _, ok := mtkGet(t, c, argoCDApplicationGVK, testArgoNS, ApplicationName(mtkConnectModuleName)); !ok {
		t.Error("the parent Application must not be deleted when the drain fails")
	}
	if paused, selfHeal := mtkAppState(t, c, mtkTestIntegrationApp); paused || !selfHeal {
		t.Errorf("the integration Application must reconcile with self-heal on after a failed drain (paused=%v, selfHeal=%v)", paused, selfHeal)
	}
}

func TestPlatformDrainer_DisableOne_MTKConnectCompleteFailureRecoversIntegrationApplication(t *testing.T) {
	withFastMTKDrain(t)
	t.Setenv("MODULE_CONFIG", "")

	c := mtkTestClient(failThirdIntegrationPatch(),
		mtkApp(ApplicationName(mtkConnectModuleName)), mtkApp(mtkTestIntegrationApp),
		mtkObj("MTKConnectTestbench", "workflows", "tb-1"),
		mtkObj("MTKConnectInstance", "mtk-connect", "default"),
	)
	d, _ := testDrainer(c, stateForModules(mtkConnectModuleName), []CatalogEntry{{Name: mtkConnectModuleName}})

	err := d.disableOne(context.Background(), mtkConnectModuleName, false)
	if err == nil || !strings.Contains(err.Error(), "injected failure clearing skip-reconcile") {
		t.Fatalf("expected the injected completion failure, got %v", err)
	}
	if paused, selfHeal := mtkAppState(t, c, mtkTestIntegrationApp); paused || !selfHeal {
		t.Errorf("recovery must leave the integration Application reconciling with self-heal on (paused=%v, selfHeal=%v)", paused, selfHeal)
	}
}

func TestPlatformDrainer_DisableOne_MTKConnectDrainsThenDeletesParent(t *testing.T) {
	withFastMTKDrain(t)
	t.Setenv("MODULE_CONFIG", "")

	c := mtkTestClient(interceptor.Funcs{},
		mtkApp(ApplicationName(mtkConnectModuleName)), mtkApp(mtkTestIntegrationApp),
		mtkObj("MTKConnectTestbench", "workflows", "tb-1"),
		mtkObj("MTKConnectDevice", "workflows", "tb-1-1"),
		mtkObj("MTKConnectInstance", "mtk-connect", "default"),
	)
	d, store := testDrainer(c, stateForModules(mtkConnectModuleName), []CatalogEntry{{Name: mtkConnectModuleName}})

	if err := d.disableOne(context.Background(), mtkConnectModuleName, false); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := mtkGet(t, c, mtkGVK("MTKConnectTestbench"), "workflows", "tb-1"); ok {
		t.Error("the testbench should have been drained")
	}
	if _, ok := mtkGet(t, c, mtkGVK("MTKConnectInstance"), "mtk-connect", "default"); ok {
		t.Error("the instance should have been drained")
	}
	if _, ok := mtkGet(t, c, argoCDApplicationGVK, testArgoNS, ApplicationName(mtkConnectModuleName)); ok {
		t.Error("the parent Application should be deleted after a successful drain")
	}
	if got := store.disabledOrder(); len(got) != 1 || got[0] != mtkConnectModuleName {
		t.Errorf("state should record the module as disabled, got %v", got)
	}
}

func TestDrainMTKConnectForPlatformTeardown_RemovesFinalizersNobodyReleased(t *testing.T) {
	withFastMTKDrain(t)

	c := mtkTestClient(interceptor.Funcs{},
		mtkObj("MTKConnectDevice", "workflows", "tb-1-1", "mtkconnect.horizon-sdv.io/device-cleanup"),
		mtkObj("MTKConnectTestbench", "workflows", "tb-1", mtkTestFinalizer),
		mtkObj("MTKConnectTestbench", "jenkins", "j-build-1", mtkTestFinalizer),
		mtkObj("MTKConnectInstance", "mtk-connect", "default"),
	)

	if err := DrainMTKConnectForPlatformTeardown(context.Background(), c, testArgoNS, mtkConnectModuleName, ""); err != nil {
		t.Fatalf("platform teardown must get past finalizers nobody releases: %v", err)
	}
	for _, o := range []struct{ kind, ns, name string }{
		{"MTKConnectDevice", "workflows", "tb-1-1"},
		{"MTKConnectTestbench", "workflows", "tb-1"},
		{"MTKConnectTestbench", "jenkins", "j-build-1"},
		{"MTKConnectInstance", "mtk-connect", "default"},
	} {
		if _, ok := mtkGet(t, c, mtkGVK(o.kind), o.ns, o.name); ok {
			t.Errorf("%s %s/%s is still present", o.kind, o.ns, o.name)
		}
	}
}

func TestDrainMTKConnectForPlatformTeardown_KeepsFinalizersOfOtherOwners(t *testing.T) {
	withFastMTKDrain(t)

	c := mtkTestClient(interceptor.Funcs{},
		mtkObj("MTKConnectTestbench", "workflows", "tb-held", mtkTestFinalizer, "example.com/hold"),
		mtkObj("MTKConnectInstance", "mtk-connect", "default"),
	)

	err := DrainMTKConnectForPlatformTeardown(context.Background(), c, testArgoNS, mtkConnectModuleName, "")
	if err == nil || !strings.Contains(err.Error(), "tb-held") {
		t.Fatalf("expected a timeout naming the testbench another owner holds, got %v", err)
	}
	tb, ok := mtkGet(t, c, mtkGVK("MTKConnectTestbench"), "workflows", "tb-held")
	if !ok {
		t.Fatal("the testbench held by another owner was removed")
	}
	if got := tb.GetFinalizers(); len(got) != 1 || got[0] != "example.com/hold" {
		t.Errorf("finalizers %v, want only example.com/hold", got)
	}
	if _, ok := mtkGet(t, c, mtkGVK("MTKConnectInstance"), "mtk-connect", "default"); !ok {
		t.Error("the instance must stay while a testbench blocks the drain")
	}
}

func TestDrainMTKConnectForPlatformTeardown_LeavesObjectsThatAreNotBeingDeleted(t *testing.T) {
	withFastMTKDrain(t)

	// The delete is refused, so the testbench never gets a deletion timestamp.
	funcs := interceptor.Funcs{
		Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
			if obj.GetName() == "tb-1" {
				return fmt.Errorf("injected delete failure")
			}
			return c.Delete(ctx, obj, opts...)
		},
	}
	c := mtkTestClient(funcs, mtkObj("MTKConnectTestbench", "workflows", "tb-1", mtkTestFinalizer))

	err := DrainMTKConnectForPlatformTeardown(context.Background(), c, testArgoNS, mtkConnectModuleName, "")
	if err == nil || !strings.Contains(err.Error(), "injected delete failure") {
		t.Fatalf("expected the delete failure, got %v", err)
	}
	tb, ok := mtkGet(t, c, mtkGVK("MTKConnectTestbench"), "workflows", "tb-1")
	if !ok || len(tb.GetFinalizers()) != 1 {
		t.Errorf("a failure other than a timeout must leave the finalizer (exists=%v)", ok)
	}
}

func TestPlatformDrainer_DisableOne_BestEffortGetsPastStuckMTKConnectFinalizers(t *testing.T) {
	withFastMTKDrain(t)
	t.Setenv("MODULE_CONFIG", "")

	c := mtkTestClient(interceptor.Funcs{},
		mtkApp(ApplicationName(mtkConnectModuleName)), mtkApp(mtkTestIntegrationApp),
		mtkObj("MTKConnectTestbench", "jenkins", "j-stuck", mtkTestFinalizer),
		mtkObj("MTKConnectInstance", "mtk-connect", "default"),
	)
	d, store := testDrainer(c, stateForModules(mtkConnectModuleName), []CatalogEntry{{Name: mtkConnectModuleName}})

	if err := d.disableOne(context.Background(), mtkConnectModuleName, true); err != nil {
		t.Fatalf("best-effort platform teardown must not fail on a stuck MTK Connect finalizer: %v", err)
	}
	if _, ok := mtkGet(t, c, mtkGVK("MTKConnectTestbench"), "jenkins", "j-stuck"); ok {
		t.Error("the stuck testbench should be gone")
	}
	if _, ok := mtkGet(t, c, argoCDApplicationGVK, testArgoNS, ApplicationName(mtkConnectModuleName)); ok {
		t.Error("the parent Application should be deleted")
	}
	if got := store.disabledOrder(); len(got) != 1 || got[0] != mtkConnectModuleName {
		t.Errorf("state should record the module as disabled, got %v", got)
	}
}
