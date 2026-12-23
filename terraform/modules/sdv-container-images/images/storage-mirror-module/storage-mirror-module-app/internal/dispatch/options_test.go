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
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	smv1 "storage-mirror-module/api/v1alpha1"
)

// TestRunOptionPrecedence: request, then mirror spec, then config, then the built-in default.
func TestRunOptionPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		opts                       RunOptions
		configGC, mirror, defaults string
		wantGC, wantRepo, wantGit  string
	}{
		{"built-in", RunOptions{}, "", "", "", "None", "20h", "6h"},
		{"config", RunOptions{}, "Aggressive", "", "12h", "Aggressive", "12h", "12h"},
		{"mirror", RunOptions{}, "Aggressive", "10h", "12h", "Aggressive", "10h", "10h"},
		{"request", RunOptions{GC: "Auto", SyncTimeout: "1h0m0s"}, "Aggressive", "10h", "12h", "Auto", "1h0m0s", "1h0m0s"},
		{"request switches gc off", RunOptions{GC: "None"}, "Aggressive", "10h", "12h", "None", "10h", "10h"},
	} {
		cfg := &smv1.StorageMirrorConfigSpec{Retention: smv1.RetentionSpec{GC: tc.configGC},
			Defaults: smv1.MirrorDefaults{Repo: smv1.RepoDefaults{SyncTimeout: tc.defaults}, Git: smv1.GitDefaults{SyncTimeout: tc.defaults}}}
		for kind, want := range map[string]string{smv1.KindRepo: tc.wantRepo, smv1.KindGit: tc.wantGit} {
			m := &smv1.StorageMirror{ObjectMeta: metav1.ObjectMeta{Name: "m"}, Spec: smv1.StorageMirrorSpec{Kind: kind, SyncTimeout: tc.mirror}}
			if p := MirrorRunParams(m, cfg, tc.opts); p["gc"] != tc.wantGC || p["syncTimeout"] != want {
				t.Errorf("%s, %s: gc %q, syncTimeout %q; want %q, %q", tc.name, kind, p["gc"], p["syncTimeout"], tc.wantGC, want)
			}
		}
	}
}
