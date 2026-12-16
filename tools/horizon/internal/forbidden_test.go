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
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestParseForbiddenAndFormat(t *testing.T) {
	body := `{"error":"forbidden","requiredRole":"developer","currentRole":"viewer","reason":"Submitting a workflow uses shared build and test capacity."}`
	err := httpError(http.MethodPost, "/v1/modules/sample/workflowTemplates/sample-smoke-test/submit", http.StatusForbidden, []byte(body))
	var fe *ForbiddenError
	if !errors.As(err, &fe) {
		t.Fatalf("expected *ForbiddenError, got %T (%v)", err, err)
	}
	if !IsForbidden(err) {
		t.Fatal("IsForbidden should be true")
	}
	if fe.RequiredRole != "developer" || fe.CurrentRole != "viewer" || fe.Reason != "Submitting a workflow uses shared build and test capacity." {
		t.Fatalf("fe = %+v", fe)
	}
	want := "Forbidden (HTTP 403): Submitting a workflow uses shared build and test capacity.\n  Required role: developer\n  Current role:  viewer"
	if fe.Error() != want {
		t.Fatalf("Error() =\n%s\nwant:\n%s", fe.Error(), want)
	}

	// Long reasons must not be truncated at 400 characters.
	longReason := strings.Repeat("reason ", 80)
	longErr := httpError(http.MethodPost, "/v1/x", http.StatusForbidden, []byte(`{"error":"forbidden","requiredRole":"admin","currentRole":"developer","reason":"`+longReason+`"}`))
	if !strings.Contains(longErr.Error(), strings.TrimSpace(longReason)) {
		t.Fatalf("long reason was truncated: %s", longErr.Error())
	}

	// Plain-text 403 (e.g. bucket allowlist) falls back to HTTPStatusError but is still IsForbidden.
	plain := httpError(http.MethodGet, "/v1/artifacts/buckets/other/objects", http.StatusForbidden, []byte("bucket not allowed"))
	var he *HTTPStatusError
	if !errors.As(plain, &he) {
		t.Fatalf("expected *HTTPStatusError, got %T (%v)", plain, plain)
	}
	if !IsForbidden(plain) {
		t.Fatal("plain-text 403 should satisfy IsForbidden")
	}
	if !strings.Contains(plain.Error(), "HTTP 403 bucket not allowed") {
		t.Fatalf("plain err = %v", plain)
	}

	// Unrelated JSON on 403 falls back to HTTPStatusError.
	otherJSON := httpError(http.MethodGet, "/v1/x", http.StatusForbidden, []byte(`{"error":"proxy_denied","detail":"blocked"}`))
	if errors.As(otherJSON, &fe) {
		t.Fatalf("unrelated JSON should not parse as ForbiddenError: %+v", fe)
	}

	// Non-403 status with forbidden JSON does not parse as ForbiddenError.
	serverErr := httpError(http.MethodGet, "/v1/x", http.StatusInternalServerError, []byte(body))
	if IsForbidden(serverErr) {
		t.Fatalf("HTTP 500 should not satisfy IsForbidden: %v", serverErr)
	}
}

func TestClientStructured403AcrossMethods(t *testing.T) {
	body := `{"error":"forbidden","requiredRole":"admin","currentRole":"developer","reason":"Deleting removes the workflow record and its logs for everyone."}`
	c, srv := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/artifacts/buckets/other/objects" {
			http.Error(w, "bucket not allowed", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(body))
	}))

	check := func(name string, err error) {
		t.Helper()
		var fe *ForbiddenError
		if !errors.As(err, &fe) {
			t.Fatalf("%s: expected *ForbiddenError, got %T (%v)", name, err, err)
		}
		if fe.RequiredRole != "admin" || fe.CurrentRole != "developer" || !strings.Contains(fe.Reason, "Deleting removes") {
			t.Fatalf("%s: fe = %+v", name, fe)
		}
	}

	_, err := c.GetJSON(context.Background(), "/v1/me")
	check("GetJSON", err)

	_, err = c.DoJSON(context.Background(), http.MethodDelete, "/v1/workflows/wf", nil)
	check("DoJSON", err)

	_, err = c.DoJSONWithHeaders(context.Background(), http.MethodPost, "/v1/modules/m/workflowTemplates/t/submit", []byte(`{}`), map[string]string{"X-Test": "1"})
	check("DoJSONWithHeaders", err)

	_, err = c.StreamGET(context.Background(), srv.URL+"/v1/workflows/wf/log")
	check("StreamGET", err)

	// Plain-text 403 from bucket allowlist keeps the plain message.
	_, err = c.ListObjects(context.Background(), "other", "", "", 0)
	if err == nil || !IsForbidden(err) || !strings.Contains(err.Error(), "bucket not allowed") {
		t.Fatalf("ListObjects 403 = %v", err)
	}
}

func TestCommandsStructured403AndNoLocalRoleCheck(t *testing.T) {
	var submitPosts atomic.Int32
	c, _ := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/catalog":
			// Catalog declares admin requiredRole; the CLI must NOT block locally.
			_, _ = w.Write([]byte(`{"entries":[{"module":"sample","templateName":"wipe","requiredRole":"admin","requiredRoleReason":"Deletes shared state.","parameters":[]}]}`))
		case strings.HasPrefix(r.URL.Path, "/v1/workflows/running"):
			_, _ = w.Write([]byte(`{"items":[]}`))
		case strings.HasSuffix(r.URL.Path, "/submit"):
			submitPosts.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"forbidden","requiredRole":"admin","currentRole":"developer","reason":"Deletes shared state."}`))
		case r.Method == http.MethodDelete:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"forbidden","requiredRole":"admin","currentRole":"developer","reason":"Deleting removes the workflow record and its logs for everyone."}`))
		case strings.Contains(r.URL.Path, "/downloadArtifact/"):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"forbidden","requiredRole":"viewer","currentRole":"none","reason":"Requires the viewer role."}`))
		case strings.HasSuffix(r.URL.Path, "/log"):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"forbidden","requiredRole":"viewer","currentRole":"none","reason":"Requires the viewer role."}`))
		case strings.HasSuffix(r.URL.Path, "/wf"):
			_, _ = w.Write([]byte(`{"phase":"Running","nodes":[{"podName":"p1"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))

	cfg := &Config{BaseURL: c.cfg.BaseURL, Module: "sample", Template: "wipe", RunningPollLimit: 10, LogStreamMaxSecs: 5, LogWaitPodSecs: 0}

	code, err := CmdSubmit(c, cfg, "", "", false, false, OutputTextFormat, true)
	if submitPosts.Load() != 1 {
		t.Fatalf("submit POST count = %d, want 1 (CLI must not add its own role check)", submitPosts.Load())
	}
	if code == 0 || err == nil {
		t.Fatalf("CmdSubmit = (%d, %v), want non-zero error", code, err)
	}
	for _, want := range []string{"Deletes shared state.", "Required role: admin", "Current role:  developer"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("submit err missing %q:\n%s", want, err.Error())
		}
	}

	if err := CmdDeleteWorkflowName(context.Background(), c, "wf"); !IsForbidden(err) || !strings.Contains(err.Error(), "Required role: admin") {
		t.Fatalf("delete err = %v", err)
	}

	if err := CmdWorkflowDownloadArtifact(context.Background(), c, "wf", "art", true, 0, "", "", "", false, OutputTextFormat, true); !IsForbidden(err) || !strings.Contains(err.Error(), "Requires the viewer role.") {
		t.Fatalf("downloadArtifact err = %v", err)
	}

	if err := CmdLogsForWorkflow(c, cfg, "wf"); !IsForbidden(err) || !strings.Contains(err.Error(), "Requires the viewer role.") {
		t.Fatalf("logs err = %v, want non-nil ForbiddenError", err)
	}
}

func TestAbortDoesNotSwallow403WhenWorkflowFinishes(t *testing.T) {
	var aborted atomic.Bool
	c, _ := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			aborted.Store(true)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"forbidden","requiredRole":"admin","currentRole":"developer","reason":"You can only abort workflows you started."}`))
			return
		}
		if aborted.Load() {
			_, _ = w.Write([]byte(`{"phase":"Succeeded"}`))
			return
		}
		_, _ = w.Write([]byte(`{"phase":"Running"}`))
	}))

	err := CmdAbortWorkflowName(c, "other-users-run")
	if err == nil || !IsForbidden(err) {
		t.Fatalf("abort err = %v, want ForbiddenError even if workflow finished during request", err)
	}
	for _, want := range []string{"You can only abort workflows you started.", "Required role: admin", "Current role:  developer"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("abort err missing %q:\n%s", want, err.Error())
		}
	}
}
