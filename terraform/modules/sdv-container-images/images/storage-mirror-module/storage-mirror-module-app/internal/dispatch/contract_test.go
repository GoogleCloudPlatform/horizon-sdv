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

package dispatch

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// chartFile reads a file of gitops/modules/storage-mirror-module.
func chartFile(t *testing.T, name string) []byte {
	t.Helper()
	dir, _ := os.Getwd()
	for i := 0; i < 12 && dir != "/"; i++ {
		p := filepath.Join(dir, "gitops", "modules", "storage-mirror-module", filepath.FromSlash(name))
		if _, err := os.Stat(p); err == nil {
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			return b
		}
		dir = filepath.Dir(dir)
	}
	t.Skip("chart not found (image build context)")
	return nil
}

// TestGCDefaultMatchesChart: gc is off by default in both charts and in the CRD, as in MirrorRunParams.
func TestGCDefaultMatchesChart(t *testing.T) {
	for name, re := range map[string]string{
		"values.yaml":                    `(?m)^    gc: None$`,
		"argo-workflows/values.yaml":     `(?m)^  gc: None$`,
		"crds/storagemirrorconfigs.yaml": `gc:\n\s+default: None\n`,
	} {
		if !regexp.MustCompile(re).Match(chartFile(t, name)) {
			t.Errorf("%s: gc default is not None", name)
		}
	}
}

// TestParamOrderMatchesChart keeps the controller and the Sensors (index-mapped) on the same parameter order.
func TestParamOrderMatchesChart(t *testing.T) {
	b := chartFile(t, "argo-workflows/templates/_helpers.tpl")
	for name, want := range map[string][]string{"mirror": MirrorParams, "delete": DeleteParams, "volume-init": VolumeInitParams} {
		re := regexp.MustCompile(`define "smw\.params\.` + regexp.QuoteMeta(name) + `" -}}\s*\n([^\n{]+)`)
		m := re.FindSubmatch(b)
		if m == nil {
			t.Fatalf("smw.params.%s not found", name)
		}
		if got := strings.Fields(string(m[1])); strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("%s: chart %v, controller %v", name, got, want)
		}
	}
}
