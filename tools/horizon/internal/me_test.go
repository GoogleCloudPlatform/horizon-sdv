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

package horizon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

const sampleMeJSON = `{
  "name": "qa-developer",
  "subject": "d9e14c1c-af5f-42b9-94b9-583f3af74c02",
  "role": "developer",
  "roles": ["viewer", "developer", "admin"],
  "roleChecks": true,
  "capabilities": [
    {
      "id": "platform.view",
      "group": "platform",
      "label": "View modules, catalog, workflows, logs, artifacts",
      "requiredRole": "viewer",
      "allowed": true
    },
    {
      "id": "workflows.submit",
      "group": "workflows",
      "label": "Submit a developer-level workflow template",
      "requiredRole": "developer",
      "allowed": true,
      "reason": "Submitting a workflow uses shared build and test capacity."
    },
    {
      "id": "workflows.delete",
      "group": "workflows",
      "label": "Delete workflow record (history, logs)",
      "requiredRole": "admin",
      "allowed": false,
      "reason": "Deleting removes the workflow record and its logs for everyone, including workflows you started."
    }
  ]
}`

func TestFormatAuthStatusTextAndJSON(t *testing.T) {
	text, err := FormatAuthStatus([]byte(sampleMeJSON), "text")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"User:        qa-developer",
		"Subject:     d9e14c1c-af5f-42b9-94b9-583f3af74c02",
		"Role:        developer",
		"Role checks: enabled",
		"STATUS",
		"CAPABILITY",
		"REQUIRED",
		"ACTION",
		"allowed",
		"platform.view",
		"workflows.submit",
		"denied",
		"workflows.delete",
		"admin",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}

	// roleChecks: false and empty capabilities.
	disabled, err := FormatAuthStatus([]byte(`{"name":"qa-viewer","role":"viewer","roleChecks":false,"capabilities":[]}`), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"User:        qa-viewer", "Role:        viewer", "Role checks: disabled", "Capabilities: (none)"} {
		if !strings.Contains(disabled, want) {
			t.Fatalf("missing %q in:\n%s", want, disabled)
		}
	}

	// JSON mode preserves the response and pretty-prints it.
	raw, err := FormatAuthStatus([]byte(sampleMeJSON), "json")
	if err != nil {
		t.Fatal(err)
	}
	var decoded MeResponse
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatalf("invalid JSON output: %v\n%s", err, raw)
	}
	if decoded.Name != "qa-developer" || decoded.Role != "developer" || !decoded.RoleChecks || len(decoded.Capabilities) != 3 {
		t.Fatalf("decoded = %+v", decoded)
	}

	if _, err := FormatAuthStatus([]byte(sampleMeJSON), "yaml"); err == nil {
		t.Fatal("expected error for unsupported --output")
	}
	if _, err := FormatAuthStatus([]byte("{"), "text"); err == nil {
		t.Fatal("expected JSON error in text mode")
	}
	if _, err := FormatAuthStatus([]byte("{"), "json"); err == nil {
		t.Fatal("expected JSON error in json mode")
	}
}

func TestGetMeAndCmdAuthStatus(t *testing.T) {
	var gotPath, gotAuth string
	c, _ := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(sampleMeJSON))
	}))

	me, err := c.GetMe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/v1/me" || gotAuth != "Bearer access" || me.Role != "developer" {
		t.Fatalf("path=%q auth=%q me=%+v", gotPath, gotAuth, me)
	}

	var out bytes.Buffer
	if err := CmdAuthStatus(context.Background(), c, "text", &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Role:        developer") || !strings.Contains(out.String(), "workflows.delete") {
		t.Fatalf("out =\n%s", out.String())
	}

	// Structured 403 from /v1/me surfaces as *ForbiddenError.
	denied, _ := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"forbidden","requiredRole":"viewer","currentRole":"none","reason":"Requires the viewer role."}`))
	}))
	err = CmdAuthStatus(context.Background(), denied, "text", &out)
	if !IsForbidden(err) || !strings.Contains(err.Error(), "Required role: viewer") {
		t.Fatalf("err = %v", err)
	}
}
