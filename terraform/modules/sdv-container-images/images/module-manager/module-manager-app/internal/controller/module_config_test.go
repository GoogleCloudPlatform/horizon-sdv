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
	"reflect"
	"testing"
)

func TestNamespacePrefixFromModuleConfig(t *testing.T) {
	t.Setenv("MODULE_CONFIG", "")
	if got := NamespacePrefixFromModuleConfig("namespacePrefix: ab-\n"); got != "ab-" {
		t.Fatalf("yaml: got %q", got)
	}
	if got := NamespacePrefixFromModuleConfig(`{"namespacePrefix":"xy-"}`); got != "xy-" {
		t.Fatalf("json: got %q", got)
	}
	t.Setenv("MODULE_CONFIG", "namespacePrefix: from-env-\n")
	if got := NamespacePrefixFromModuleConfig(""); got != "from-env-" {
		t.Fatalf("env fallback: got %q", got)
	}
}

func TestTestbenchNamespaceSuffixesFromModuleConfig(t *testing.T) {
	t.Setenv("MODULE_CONFIG", "")
	if got := TestbenchNamespaceSuffixesFromModuleConfig(""); !reflect.DeepEqual(got, []string{"workflows", "jenkins"}) {
		t.Fatalf("defaults: got %#v", got)
	}
	got := TestbenchNamespaceSuffixesFromModuleConfig("testbenchNamespaceSuffixes:\n  - workflows\n  - custom\n")
	if !reflect.DeepEqual(got, []string{"workflows", "custom"}) {
		t.Fatalf("yaml override: got %#v", got)
	}
	got = TestbenchNamespaceSuffixesFromModuleConfig(`{"testbenchNamespaceSuffixes":["only"]}`)
	if !reflect.DeepEqual(got, []string{"only"}) {
		t.Fatalf("json override: got %#v", got)
	}
	if got := TestbenchNamespaceSuffixesFromModuleConfig("testbenchNamespaceSuffixes: []\n"); !reflect.DeepEqual(got, []string{"workflows", "jenkins"}) {
		t.Fatalf("empty list falls back to defaults: got %#v", got)
	}
}
