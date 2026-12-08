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
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// NamespacePrefixFromModuleConfig reads namespacePrefix from MODULE_CONFIG-style YAML/JSON.
// If moduleConfig is empty, falls back to the MODULE_CONFIG environment variable (same source
// as the Module Manager Deployment) so controller callers without inline config still resolve prefix.
func NamespacePrefixFromModuleConfig(moduleConfig string) string {
	m := parseModuleConfigMap(moduleConfig)
	if m == nil {
		return ""
	}
	v, ok := m["namespacePrefix"]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	default:
		return strings.TrimSpace(fmt.Sprint(t))
	}
}

// defaultMTKTestbenchNamespaceSuffixes matches gitops/modules/mtk-connect-module/values.yaml
// testbenchNamespaceSuffixes. That list lives outside `config` because MODULE_CONFIG replaces the
// whole config map; drain keeps the same defaults unless moduleConfig carries an override.
var defaultMTKTestbenchNamespaceSuffixes = []string{"workflows", "jenkins"}

// TestbenchNamespaceSuffixesFromModuleConfig returns the namespace suffixes drained for
// MTKConnectTestbench/Device resources. It reads optional top-level testbenchNamespaceSuffixes from
// MODULE_CONFIG-style YAML/JSON; when absent or empty it returns the chart defaults.
func TestbenchNamespaceSuffixesFromModuleConfig(moduleConfig string) []string {
	if suffixes := testbenchNamespaceSuffixesFromMap(parseModuleConfigMap(moduleConfig)); len(suffixes) > 0 {
		return suffixes
	}
	out := make([]string, len(defaultMTKTestbenchNamespaceSuffixes))
	copy(out, defaultMTKTestbenchNamespaceSuffixes)
	return out
}

func parseModuleConfigMap(moduleConfig string) map[string]interface{} {
	moduleConfig = strings.TrimSpace(moduleConfig)
	if moduleConfig == "" {
		moduleConfig = strings.TrimSpace(os.Getenv("MODULE_CONFIG"))
	}
	if moduleConfig == "" {
		return nil
	}
	var m map[string]interface{}
	switch {
	case yaml.Unmarshal([]byte(moduleConfig), &m) == nil:
	case json.Unmarshal([]byte(moduleConfig), &m) == nil:
	default:
		return nil
	}
	return m
}

func testbenchNamespaceSuffixesFromMap(m map[string]interface{}) []string {
	if m == nil {
		return nil
	}
	v, ok := m["testbenchNamespaceSuffixes"]
	if !ok || v == nil {
		return nil
	}
	var raw []interface{}
	switch t := v.(type) {
	case []interface{}:
		raw = t
	case []string:
		out := make([]string, 0, len(t))
		for _, s := range t {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		s := strings.TrimSpace(fmt.Sprint(item))
		if s == "" || s == "<nil>" {
			continue
		}
		out = append(out, s)
	}
	return out
}
