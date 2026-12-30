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
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	vmv1alpha1 "vm-manager-module/api/v1alpha1"
)

const testNamespace = "vm-manager"

func newConfig(name string) *vmv1alpha1.VMManagerConfig {
	return &vmv1alpha1.VMManagerConfig{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNamespace, Generation: 1},
		Spec: vmv1alpha1.VMManagerConfigSpec{
			Limits: vmv1alpha1.Limits{MaxVMs: 20, MaxConcurrentImageBuilds: 1, MaxConcurrentCommands: 10},
			Defaults: vmv1alpha1.Defaults{
				MaxLifetime:    "24h",
				MaxRunDuration: "12h",
				IdleTimeout:    "0s",
				IdleAction:     vmv1alpha1.IdleActionStop,
				CommandTimeout: "10m",
			},
			GarbageCollection: vmv1alpha1.GarbageCollection{Interval: "15m", OrphanGrace: "30m"},
		},
	}
}

// newReconciler returns a reconciler on a fake API server that holds obj, and a counter of status writes.
func newReconciler(t *testing.T, obj client.Object) (*VMManagerConfigReconciler, *int) {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := vmv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	writes := 0
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(obj).
		WithStatusSubresource(&vmv1alpha1.VMManagerConfig{}).
		WithInterceptorFuncs(interceptor.Funcs{
			SubResourcePatch: func(ctx context.Context, c client.Client, sub string, obj client.Object, patch client.Patch, opts ...client.SubResourcePatchOption) error {
				writes++
				return c.SubResource(sub).Patch(ctx, obj, patch, opts...)
			},
		}).Build()
	return &VMManagerConfigReconciler{Client: c}, &writes
}

func reconcile(t *testing.T, r *VMManagerConfigReconciler, name string) *vmv1alpha1.VMManagerConfig {
	t.Helper()
	key := client.ObjectKey{Namespace: testNamespace, Name: name}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key}); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	var got vmv1alpha1.VMManagerConfig
	if err := r.Get(context.Background(), key, &got); err != nil {
		t.Fatal(err)
	}
	return &got
}

func TestValidConfigBecomesReady(t *testing.T) {
	r, writes := newReconciler(t, newConfig("default"))
	got := reconcile(t, r, "default")
	if got.Status.Phase != vmv1alpha1.ConfigPhaseReady || got.Status.ObservedGeneration != 1 {
		t.Fatalf("status = %+v", got.Status)
	}
	if !meta.IsStatusConditionTrue(got.Status.Conditions, vmv1alpha1.ConditionReady) {
		t.Fatalf("conditions = %+v", got.Status.Conditions)
	}

	reconcile(t, r, "default")
	if *writes != 1 {
		t.Fatalf("an unchanged config must not be written again, got %d writes", *writes)
	}
}

func TestInvalidConfigIsDegradedUntilFixed(t *testing.T) {
	config := newConfig("default")
	config.Spec.Defaults.MaxLifetime = "0s"
	config.Spec.GarbageCollection.Interval = "soon"
	r, _ := newReconciler(t, config)

	got := reconcile(t, r, "default")
	ready := meta.FindStatusCondition(got.Status.Conditions, vmv1alpha1.ConditionReady)
	if got.Status.Phase != vmv1alpha1.ConfigPhaseDegraded || ready == nil || ready.Status != metav1.ConditionFalse {
		t.Fatalf("status = %+v", got.Status)
	}
	for _, field := range []string{"spec.defaults.maxLifetime", "spec.garbageCollection.interval"} {
		if !strings.Contains(ready.Message, field) {
			t.Errorf("message %q does not name %s", ready.Message, field)
		}
	}

	got.Spec = newConfig("default").Spec
	got.Generation = 2
	if err := r.Update(context.Background(), got); err != nil {
		t.Fatal(err)
	}
	got = reconcile(t, r, "default")
	if got.Status.Phase != vmv1alpha1.ConfigPhaseReady || got.Status.ObservedGeneration != got.Generation {
		t.Fatalf("generation %d, status = %+v", got.Generation, got.Status)
	}
}

func TestOtherNamesAreIgnored(t *testing.T) {
	r, writes := newReconciler(t, newConfig("other"))
	if got := reconcile(t, r, "other"); got.Status.Phase != "" || *writes != 0 {
		t.Fatalf("status = %+v after %d writes", got.Status, *writes)
	}
}

func TestMissingConfigIsNotAnError(t *testing.T) {
	r, _ := newReconciler(t, newConfig("other"))
	key := client.ObjectKey{Namespace: testNamespace, Name: "default"}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}
}

func TestValidateConfigDurations(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*vmv1alpha1.VMManagerConfigSpec)
		valid  bool
	}{
		"idleTimeout 0s turns the rule off": {func(s *vmv1alpha1.VMManagerConfigSpec) { s.Defaults.IdleTimeout = "0s" }, true},
		"compound duration":                 {func(s *vmv1alpha1.VMManagerConfigSpec) { s.Defaults.MaxLifetime = "12h30m" }, true},
		"negative idleTimeout":              {func(s *vmv1alpha1.VMManagerConfigSpec) { s.Defaults.IdleTimeout = "-1m" }, false},
		"idleTimeout overflows":             {func(s *vmv1alpha1.VMManagerConfigSpec) { s.Defaults.IdleTimeout = "99999999999h" }, false},
		"maxLifetime below min":             {func(s *vmv1alpha1.VMManagerConfigSpec) { s.Defaults.MaxLifetime = "4m"; s.Defaults.MaxRunDuration = "5m" }, false},
		"maxLifetime above max":             {func(s *vmv1alpha1.VMManagerConfigSpec) { s.Defaults.MaxLifetime = "73h" }, false},
		"maxRunDuration 0s":                 {func(s *vmv1alpha1.VMManagerConfigSpec) { s.Defaults.MaxRunDuration = "0s" }, false},
		"maxRunDuration above max":          {func(s *vmv1alpha1.VMManagerConfigSpec) { s.Defaults.MaxRunDuration = "25h" }, false},
		"maxRunDuration exceeds lifetime":   {func(s *vmv1alpha1.VMManagerConfigSpec) { s.Defaults.MaxLifetime = "6h"; s.Defaults.MaxRunDuration = "12h" }, false},
		"commandTimeout missing":            {func(s *vmv1alpha1.VMManagerConfigSpec) { s.Defaults.CommandTimeout = "" }, false},
		"orphanGrace overflows":             {func(s *vmv1alpha1.VMManagerConfigSpec) { s.GarbageCollection.OrphanGrace = "99999999999h" }, false},
	} {
		t.Run(name, func(t *testing.T) {
			spec := newConfig("default").Spec
			tc.change(&spec)
			if err := validateConfig(&spec); (err == nil) != tc.valid {
				t.Fatalf("valid = %v, error = %v", tc.valid, err)
			}
		})
	}
}
