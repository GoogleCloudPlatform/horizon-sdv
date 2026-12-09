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

package catalog

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// rebuiltCatalog returns a catalog rebuilt from a cluster where the module "sample" is enabled
// and has the given templates, and the cluster's client.
func rebuiltCatalog(t *testing.T, templates ...*unstructured.Unstructured) (*Catalog, client.Client) {
	t.Helper()
	object := func(kind, name string) *unstructured.Unstructured {
		u := &unstructured.Unstructured{}
		u.SetAPIVersion("horizon-sdv.io/v1alpha1")
		u.SetKind(kind)
		u.SetNamespace("module-manager")
		u.SetName(name)
		return u
	}
	state := object("ModuleManagerState", "cluster")
	modules := object("ModuleCatalog", "cluster")
	for _, err := range []error{
		unstructured.SetNestedStringSlice(state.Object, []string{"id-sample"}, "status", "enabledModules"),
		unstructured.SetNestedStringMap(state.Object, map[string]string{"sample": "id-sample"}, "status", "moduleIds"),
		unstructured.SetNestedSlice(modules.Object, []interface{}{map[string]interface{}{"name": "sample"}}, "spec", "modules"),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	objects := []client.Object{state, modules}
	for _, tpl := range templates {
		objects = append(objects, tpl)
	}
	cl := fake.NewClientBuilder().WithScheme(runtime.NewScheme()).WithObjects(objects...).Build()
	c := New("module-manager", "workflows", "cluster", "cluster")
	c.InjectClient(cl)
	if err := c.Rebuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	return c, cl
}

// exposedTemplate returns an exposed template of the module "sample". kind is WorkflowTemplate
// or ClusterWorkflowTemplate.
func exposedTemplate(kind, name string, annotations map[string]string) *unstructured.Unstructured {
	u := &unstructured.Unstructured{}
	u.SetAPIVersion("argoproj.io/v1alpha1")
	u.SetKind(kind)
	if kind == "WorkflowTemplate" {
		u.SetNamespace("workflows")
	}
	u.SetName(name)
	u.SetLabels(map[string]string{"horizon-sdv.io/expose": "true", "horizon-sdv.io/module": "sample"})
	u.SetAnnotations(annotations)
	return u
}

func TestRebuildReadsRequiredRole(t *testing.T) {
	const reason = "Deletes the shared instance template."
	tests := []struct {
		name        string
		annotations map[string]string
		wantRole    string
		wantReason  string
	}{
		{"no annotation needs developer", nil, "developer", ""},
		{
			"role and reason",
			map[string]string{"horizon-sdv.io/required-role": "admin", "horizon-sdv.io/required-role-reason": reason},
			"admin", reason,
		},
		{
			"surrounding space is trimmed",
			map[string]string{"horizon-sdv.io/required-role": " admin\n", "horizon-sdv.io/required-role-reason": " " + reason + "\n"},
			"admin", reason,
		},
		{"empty role needs developer", map[string]string{"horizon-sdv.io/required-role": " "}, "developer", ""},
		{"reason without a role", map[string]string{"horizon-sdv.io/required-role-reason": reason}, "developer", reason},
		// The catalog does not know the role order: a role can be named once it is in the order.
		{"role the default order lacks", map[string]string{"horizon-sdv.io/required-role": "maintainer"}, "maintainer", ""},
	}
	for _, tc := range tests {
		for _, kind := range []string{"WorkflowTemplate", "ClusterWorkflowTemplate"} {
			t.Run(kind+": "+tc.name, func(t *testing.T) {
				c, _ := rebuiltCatalog(t, exposedTemplate(kind, "tpl", tc.annotations))
				e, ok := c.Get("sample", "tpl")
				if !ok {
					t.Fatal("template is not in the catalog")
				}
				if e.RequiredRole != tc.wantRole || e.RequiredRoleReason != tc.wantReason {
					t.Errorf("required role %q, reason %q; want %q, %q", e.RequiredRole, e.RequiredRoleReason, tc.wantRole, tc.wantReason)
				}
			})
		}
	}
}

func TestRequiredRoleChangesOnRebuildOnly(t *testing.T) {
	ctx := context.Background()
	c, cl := rebuiltCatalog(t, exposedTemplate("WorkflowTemplate", "tpl", map[string]string{"horizon-sdv.io/required-role": "admin"}))
	tpl := exposedTemplate("WorkflowTemplate", "tpl", nil)
	if err := cl.Get(ctx, client.ObjectKeyFromObject(tpl), tpl); err != nil {
		t.Fatal(err)
	}
	tpl.SetAnnotations(nil)
	if err := cl.Update(ctx, tpl); err != nil {
		t.Fatal(err)
	}
	if e, _ := c.Get("sample", "tpl"); e.RequiredRole != "admin" {
		t.Errorf("before the rebuild: required role %q, want admin", e.RequiredRole)
	}
	if err := c.Rebuild(ctx); err != nil {
		t.Fatal(err)
	}
	if e, _ := c.Get("sample", "tpl"); e.RequiredRole != "developer" {
		t.Errorf("after the rebuild: required role %q, want developer", e.RequiredRole)
	}
}

func TestRebuildReadsSubmitWarning(t *testing.T) {
	const warning = "WARNING Never run parallel with Jenkins Instance Template creation jobs"
	for _, kind := range []string{"WorkflowTemplate", "ClusterWorkflowTemplate"} {
		t.Run(kind, func(t *testing.T) {
			c, _ := rebuiltCatalog(t, exposedTemplate(kind, "tpl", map[string]string{
				"horizon-sdv.io/submit-warning": " " + warning + "\n",
			}))
			e, ok := c.Get("sample", "tpl")
			if !ok {
				t.Fatal("template is not in the catalog")
			}
			if e.SubmitWarning != warning {
				t.Errorf("submit warning %q, want %q", e.SubmitWarning, warning)
			}
		})
	}
	c, _ := rebuiltCatalog(t, exposedTemplate("WorkflowTemplate", "tpl", nil))
	e, ok := c.Get("sample", "tpl")
	if !ok {
		t.Fatal("template is not in the catalog")
	}
	if e.SubmitWarning != "" {
		t.Errorf("submit warning %q, want none", e.SubmitWarning)
	}
}

func TestOpenAPICatalogEntryHasRequiredRole(t *testing.T) {
	t.Parallel()
	b, err := OpenAPISpec(nil, RetentionOpenAPI{})
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Components struct {
			Schemas struct {
				CatalogEntry struct {
					Properties map[string]json.RawMessage `json:"properties"`
					Required   []string                   `json:"required"`
				} `json:"CatalogEntry"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	entry := doc.Components.Schemas.CatalogEntry
	for _, name := range []string{"requiredRole", "requiredRoleReason", "submitWarning"} {
		if _, ok := entry.Properties[name]; !ok {
			t.Errorf("CatalogEntry has no property %s", name)
		}
	}
	if !slices.Contains(entry.Required, "requiredRole") || slices.Contains(entry.Required, "requiredRoleReason") || slices.Contains(entry.Required, "submitWarning") {
		t.Errorf("CatalogEntry required = %v, want requiredRole and not requiredRoleReason or submitWarning", entry.Required)
	}
}
