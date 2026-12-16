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

package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/acn-horizon-sdv/horizonauth"
	"github.com/acn-horizon-sdv/horizonauth/authtest"
)

// attachAuditBuffer rebuilds e's server so that its audit entries go to the returned buffer.
func attachAuditBuffer(t *testing.T, e *roleEnv) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	opt := e.srv.opt
	opt.Audit = horizonauth.NewAuditLogger(opt.Authorizer, &buf)
	e.srv = New(opt)
	return &buf
}

func decodeAuditEntries(t *testing.T, buf *bytes.Buffer) []horizonauth.AuditEntry {
	t.Helper()
	raw := strings.TrimSpace(buf.String())
	if raw == "" {
		return nil
	}
	lines := strings.Split(raw, "\n")
	out := make([]horizonauth.AuditEntry, 0, len(lines))
	for i, line := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("audit line %d is not valid JSON: %v\n%s", i, err, line)
		}
		for _, k := range []string{"audit", "severity", "time", "message", "user", "role", "action", "target", "result", "status"} {
			if _, ok := m[k]; !ok {
				t.Errorf("audit line %d missing key %q: %s", i, k, line)
			}
		}
		var e horizonauth.AuditEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("audit line %d decode: %v", i, err)
		}
		if _, err := time.Parse(time.RFC3339Nano, e.Time); err != nil {
			t.Errorf("audit line %d invalid RFC3339 time %q: %v", i, e.Time, err)
		}
		if !e.Audit {
			t.Errorf("audit line %d unexpected envelope: %+v", i, e)
		}
		out = append(out, e)
	}
	return out
}

func TestWriteCallsEmitStructuredAuditEntries(t *testing.T) {
	auth := newAuthFixture(t)
	noUsernameAdmin := map[string]any{
		"sub": adminSubject, "preferred_username": nil,
		"resource_access": authtest.Roles("admin", "developer"),
	}

	workflows := []testWorkflow{
		{name: "alice-running", owner: testUserSubject, startedBy: "dev-alice"},
		{name: "bob-running", owner: bobSubject, startedBy: "dev-bob"},
		{name: "alice-finished", owner: testUserSubject, startedBy: "dev-alice", phase: "Succeeded"},
	}

	tests := []struct {
		name         string
		roleChecks   bool
		method, path string
		body         string
		claims       map[string]any
		wantStatus   int
		wantUser     string
		wantRole     string
		wantAction   string
		wantTarget   string
		wantResult   string
		wantSeverity string
	}{
		{
			name: "submit succeeded by developer", roleChecks: true,
			method: "POST", path: "/v1/modules/sample/workflowTemplates/smoke/submit",
			body: `{"parameters":{"note":"n"}}`, claims: developerClaims,
			wantStatus: 202, wantUser: "dev-alice", wantRole: "developer",
			wantAction: "workflows.submit", wantTarget: "sample/smoke", wantResult: horizonauth.AuditResultSucceeded, wantSeverity: "INFO",
		},
		{
			name: "submit denied for viewer", roleChecks: true,
			method: "POST", path: "/v1/modules/sample/workflowTemplates/smoke/submit",
			body: `{"parameters":{"note":"n"}}`, claims: viewerClaims,
			wantStatus: 403, wantUser: "vera", wantRole: "viewer",
			wantAction: "workflows.submit", wantTarget: "sample/smoke", wantResult: horizonauth.AuditResultDenied, wantSeverity: "WARNING",
		},
		{
			name: "submit denied by template required-role", roleChecks: true,
			method: "POST", path: "/v1/modules/sample/workflowTemplates/wipe/submit",
			body: `{"parameters":{}}`, claims: developerClaims,
			wantStatus: 403, wantUser: "dev-alice", wantRole: "developer",
			wantAction: "workflows.submit", wantTarget: "sample/wipe", wantResult: horizonauth.AuditResultDenied, wantSeverity: "WARNING",
		},
		{
			name: "submit failed on invalid JSON", roleChecks: true,
			method: "POST", path: "/v1/modules/sample/workflowTemplates/smoke/submit",
			body: `{bad`, claims: developerClaims,
			wantStatus: 400, wantUser: "dev-alice", wantRole: "developer",
			wantAction: "workflows.submit", wantTarget: "sample/smoke", wantResult: horizonauth.AuditResultFailed, wantSeverity: "WARNING",
		},
		{
			name: "submit failed on unknown template", roleChecks: true,
			method: "POST", path: "/v1/modules/sample/workflowTemplates/missing/submit",
			body: `{"parameters":{}}`, claims: developerClaims,
			wantStatus: 404, wantUser: "dev-alice", wantRole: "developer",
			wantAction: "workflows.submit", wantTarget: "sample/missing", wantResult: horizonauth.AuditResultFailed, wantSeverity: "WARNING",
		},
		{
			name: "submit unauthorized without token", roleChecks: true,
			method: "POST", path: "/v1/modules/sample/workflowTemplates/smoke/submit",
			body: `{"parameters":{"note":"n"}}`, claims: nil,
			wantStatus: 401, wantUser: "", wantRole: "",
			wantAction: "workflows.submit", wantTarget: "sample/smoke", wantResult: horizonauth.AuditResultUnauthorized, wantSeverity: "WARNING",
		},
		{
			name: "abort own workflow succeeded", roleChecks: true,
			method: "POST", path: "/v1/workflows/alice-running/abort", claims: developerClaims,
			wantStatus: 202, wantUser: "dev-alice", wantRole: "developer",
			wantAction: "workflows.abort", wantTarget: "alice-running", wantResult: horizonauth.AuditResultSucceeded, wantSeverity: "INFO",
		},
		{
			name: "abort other user's workflow denied", roleChecks: true,
			method: "POST", path: "/v1/workflows/bob-running/abort", claims: developerClaims,
			wantStatus: 403, wantUser: "dev-alice", wantRole: "developer",
			wantAction: "workflows.abort", wantTarget: "bob-running", wantResult: horizonauth.AuditResultDenied, wantSeverity: "WARNING",
		},
		{
			name: "abort finished workflow failed with conflict", roleChecks: true,
			method: "POST", path: "/v1/workflows/alice-finished/abort", claims: developerClaims,
			wantStatus: 409, wantUser: "dev-alice", wantRole: "developer",
			wantAction: "workflows.abort", wantTarget: "alice-finished", wantResult: horizonauth.AuditResultFailed, wantSeverity: "WARNING",
		},
		{
			name: "delete succeeded by admin without username falls back to subject", roleChecks: true,
			method: "DELETE", path: "/v1/workflows/alice-finished", claims: noUsernameAdmin,
			wantStatus: 200, wantUser: adminSubject, wantRole: "admin",
			wantAction: "workflows.delete", wantTarget: "alice-finished", wantResult: horizonauth.AuditResultSucceeded, wantSeverity: "INFO",
		},
		{
			name: "delete denied for developer", roleChecks: true,
			method: "DELETE", path: "/v1/workflows/alice-finished", claims: developerClaims,
			wantStatus: 403, wantUser: "dev-alice", wantRole: "developer",
			wantAction: "workflows.delete", wantTarget: "alice-finished", wantResult: horizonauth.AuditResultDenied, wantSeverity: "WARNING",
		},
		{
			name: "delete running workflow failed with conflict", roleChecks: true,
			method: "DELETE", path: "/v1/workflows/alice-running", claims: adminClaims,
			wantStatus: 409, wantUser: "anna", wantRole: "admin",
			wantAction: "workflows.delete", wantTarget: "alice-running", wantResult: horizonauth.AuditResultFailed, wantSeverity: "WARNING",
		},
		{
			name: "role checks off: viewer delete succeeds and records viewer", roleChecks: false,
			method: "DELETE", path: "/v1/workflows/alice-finished", claims: viewerClaims,
			wantStatus: 200, wantUser: "vera", wantRole: "viewer",
			wantAction: "workflows.delete", wantTarget: "alice-finished", wantResult: horizonauth.AuditResultSucceeded, wantSeverity: "INFO",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newRoleEnv(t, auth, horizonauth.DefaultRoleOrder, tc.roleChecks, workflows...)
			buf := attachAuditBuffer(t, e)

			rec := e.call(tc.method, tc.path, tc.body, tc.claims)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d %s, want %d", rec.Code, rec.Body, tc.wantStatus)
			}

			entries := decodeAuditEntries(t, buf)
			if len(entries) != 1 {
				t.Fatalf("got %d audit entries, want 1:\n%s", len(entries), buf.String())
			}
			got := entries[0]
			if got.User != tc.wantUser || got.Role != tc.wantRole {
				t.Errorf("caller = user:%q role:%q; want %q %q", got.User, got.Role, tc.wantUser, tc.wantRole)
			}
			if got.Action != tc.wantAction || got.Target != tc.wantTarget {
				t.Errorf("action/target = %q / %q, want %q / %q", got.Action, got.Target, tc.wantAction, tc.wantTarget)
			}
			if got.Result != tc.wantResult || got.Status != tc.wantStatus || got.Severity != tc.wantSeverity {
				t.Errorf("outcome = result:%q status:%d severity:%q; want %q %d %q",
					got.Result, got.Status, got.Severity, tc.wantResult, tc.wantStatus, tc.wantSeverity)
			}
		})
	}
}

func TestSubmitWebhookErrorEmitsFailedErrorSeverityAudit(t *testing.T) {
	auth := newAuthFixture(t)
	brokenWebhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer brokenWebhook.Close()

	e := newRoleEnv(t, auth, horizonauth.DefaultRoleOrder, true)
	e.srv.opt.EventsWebhookURL = brokenWebhook.URL
	buf := attachAuditBuffer(t, e)

	rec := e.call("POST", "/v1/modules/sample/workflowTemplates/smoke/submit", `{"parameters":{"note":"n"}}`, developerClaims)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	entries := decodeAuditEntries(t, buf)
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
	if entries[0].Result != horizonauth.AuditResultFailed || entries[0].Status != http.StatusBadGateway || entries[0].Severity != "ERROR" {
		t.Errorf("entry = %+v", entries[0])
	}
}

func TestReadCallsEmitNoAuditEntries(t *testing.T) {
	auth := newAuthFixture(t)
	e := newRoleEnv(t, auth, horizonauth.DefaultRoleOrder, true,
		testWorkflow{name: "alice-running", owner: testUserSubject, startedBy: "dev-alice"},
	)
	buf := attachAuditBuffer(t, e)

	reads := []string{
		"/healthz",
		"/openapi.json",
		"/swagger",
		"/v1/me",
		"/v1/catalog",
		"/v1/workflows/running",
		"/v1/workflows/history",
		"/v1/workflows/alice-running",
		"/v1/workflows/alice-running/log",
		"/v1/workflows/alice-running/downloadArtifact/main-logs",
		"/v1/artifacts/buckets",
		"/v1/artifacts/buckets/not-allowed/objects",
	}
	for _, claims := range []map[string]any{nil, viewerClaims, adminClaims} {
		for _, path := range reads {
			e.call("GET", path, "", claims)
		}
	}
	if buf.Len() != 0 {
		t.Fatalf("reads emitted unexpected audit entries:\n%s", buf.String())
	}
}
