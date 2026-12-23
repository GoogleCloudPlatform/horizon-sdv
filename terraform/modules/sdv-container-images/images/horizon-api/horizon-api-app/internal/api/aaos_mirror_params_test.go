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
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"

	"github.com/acn-horizon-sdv/horizon-api/internal/catalog"
)

// TestAaosBuilderMirrorParamsOptional renders aaos-builder with the Storage Mirror parameters and checks that a submit
// without useLocalAospMirror and aospMirrorDirName passes validateParams (both have non-empty template defaults).
func TestAaosBuilderMirrorParamsOptional(t *testing.T) {
	chart := findChart(t, filepath.Join("workloads", "android", "pipelines", "builds", "aaos_builder", "helm"))
	helm := os.Getenv("HELM")
	if helm == "" {
		helm, _ = exec.LookPath("helm")
	}
	if helm == "" {
		t.Skip("helm not found (set HELM)")
	}
	out, err := exec.Command(helm, "template", "aaos", chart, "--set", "aospMirror.enabled=true").Output()
	if err != nil {
		t.Fatalf("helm template: %v", err)
	}
	dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(out), 4096)
	found := false
	for {
		u := &unstructured.Unstructured{}
		if err := dec.Decode(&u.Object); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			t.Fatal(err)
		}
		if u.GetKind() != "WorkflowTemplate" {
			continue
		}
		params, _, _ := unstructured.NestedSlice(u.Object, "spec", "arguments", "parameters")
		ent := catalog.Entry{}
		got := map[string]string{}
		for _, p := range params {
			m, _ := p.(map[string]interface{})
			name, _, _ := unstructured.NestedString(m, "name")
			def, _, _ := unstructured.NestedString(m, "value")
			ent.Parameters = append(ent.Parameters, catalog.Parameter{Name: name, Default: def})
			switch name {
			case "useLocalAospMirror", "aospMirrorDirName":
				found = true
			default:
				if def == "" {
					got[name] = "x"
				}
			}
		}
		if err := validateParams(ent, got); err != nil {
			t.Errorf("%s: submit without the mirror parameters rejected: %v", u.GetName(), err)
		}
	}
	if !found {
		t.Fatal("no WorkflowTemplate with the Storage Mirror parameters rendered")
	}
}

func findChart(t *testing.T, rel string) string {
	t.Helper()
	dir, _ := os.Getwd()
	for i := 0; i < 12 && dir != "/"; i++ {
		if st, err := os.Stat(filepath.Join(dir, rel)); err == nil && st.IsDir() {
			return filepath.Join(dir, rel)
		}
		dir = filepath.Dir(dir)
	}
	t.Skip(rel + " not found (image build context)")
	return ""
}
