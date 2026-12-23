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

package controller

import (
	"context"
	"slices"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	horizonv1alpha1 "github.com/acn-horizon-sdv/module-manager/api/v1alpha1"
)

func newStateClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	s := runtime.NewScheme()
	if err := horizonv1alpha1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().WithScheme(s).
		WithStatusSubresource(&horizonv1alpha1.ModuleManagerState{}).
		WithObjects(objs...).
		Build()
}

func TestStateStoreCRPersistsStorageMirrorUI(t *testing.T) {
	existing := &horizonv1alpha1.ModuleManagerState{
		ObjectMeta: metav1.ObjectMeta{Namespace: "mm", Name: DefaultModuleManagerStateName},
		Status: horizonv1alpha1.ModuleManagerStateStatus{
			WorkflowsVisibility: &horizonv1alpha1.WorkflowsVisibilitySettings{AllowedSubmittedFrom: []string{"api"}},
		},
	}
	for name, objs := range map[string][]client.Object{
		"no resource yet":                nil,
		"resource stored without a flag": {existing},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			c := newStateClient(t, objs...)
			if st, err := NewStateStoreCR(c, "mm", "").Get(ctx); err != nil || st.StorageMirrorUI {
				t.Fatalf("before any write: state %+v, error %v, want StorageMirrorUI false", st, err)
			}
			for _, want := range []bool{true, false} {
				st, err := NewStateStoreCR(c, "mm", "").Get(ctx)
				if err != nil {
					t.Fatal(err)
				}
				st.StorageMirrorUI = want
				if err := NewStateStoreCR(c, "mm", "").Update(ctx, st); err != nil {
					t.Fatal(err)
				}
				// A new store has no cache, so this reads what the cluster holds.
				got, err := NewStateStoreCR(c, "mm", "").Get(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if got.StorageMirrorUI != want {
					t.Errorf("StorageMirrorUI = %t, want %t", got.StorageMirrorUI, want)
				}
				if len(objs) > 0 && (got.WorkflowsVisibility == nil || !slices.Equal(got.WorkflowsVisibility.AllowedSubmittedFrom, []string{"api"})) {
					t.Errorf("WorkflowsVisibility = %+v, want [api]", got.WorkflowsVisibility)
				}
			}
		})
	}
}
