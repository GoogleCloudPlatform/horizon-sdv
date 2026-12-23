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
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/acn-horizon-sdv/horizonauth"
	"github.com/acn-horizon-sdv/horizonauth/authtest"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/acn-horizon-sdv/module-manager/internal/controller"
)

type staticCatalog struct {
	entries []controller.CatalogEntry
}

func (c staticCatalog) List(context.Context) ([]controller.CatalogEntry, error) {
	return c.entries, nil
}

func (c staticCatalog) GetPath(_ context.Context, name string) (string, error) {
	for _, e := range c.entries {
		if e.Name == name {
			return e.Path, nil
		}
	}
	return "", fmt.Errorf("module %q is not in the catalog", name)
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

func newAuditedModuleAPI(t *testing.T, iss *authtest.Issuer, auth *Auth, initial controller.State, appPresent bool) (*testAPI, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	auth.audit = horizonauth.NewAuditLogger(auth.authorizer, &buf)

	s := runtime.NewScheme()
	s.AddKnownTypeWithName(schema.GroupVersionKind{Group: "argoproj.io", Version: "v1alpha1", Kind: "Application"}, &unstructured.Unstructured{})
	s.AddKnownTypeWithName(schema.GroupVersionKind{Group: "argoproj.io", Version: "v1alpha1", Kind: "ApplicationList"}, &unstructured.UnstructuredList{})

	builder := fake.NewClientBuilder().WithScheme(s)
	if appPresent {
		app := BuildArgoCDApplication(controller.ApplicationName("sample"), "sample", "argocd", "horizon-sdv", "module-manager", "https://example.com/repo.git", "main", "gitops/modules/sample-module", "", "")
		builder = builder.WithObjects(app)
	}
	c := builder.Build()

	state := &memState{st: initial}
	cat := staticCatalog{
		entries: []controller.CatalogEntry{
			{Name: "sample", Path: "gitops/modules/sample-module"},
			{Name: "dependent", Path: "gitops/modules/dependent", HardDependencies: []string{"sample"}},
		},
	}
	h := NewHandler(c, c, state, cat, "module-manager", "argocd", "horizon-sdv", "https://example.com/repo.git", "main", "", []string{"horizon-sdv"})
	return &testAPI{iss: iss, mux: h.Routes(auth), state: state}, &buf
}

func TestWriteCallsEmitStructuredAuditEntries(t *testing.T) {
	iss, v := newAuthFixture(t)

	enabledSample := controller.State{
		EnabledModules: []string{"mod-11223344"},
		ModuleIDs:      map[string]string{"sample": "mod-11223344"},
	}
	disabledSample := controller.State{
		ModuleIDs: map[string]string{"sample": "mod-11223344"},
	}
	sampleWithDependent := controller.State{
		EnabledModules: []string{"mod-11223344", "mod-55667788"},
		ModuleIDs:      map[string]string{"sample": "mod-11223344", "dependent": "mod-55667788"},
	}

	tests := []struct {
		name          string
		roleChecks    bool
		verifierReady bool
		initialState  controller.State
		appPresent    bool
		method, path  string
		body          string
		claims        map[string]any
		wantStatus    int
		wantUser      string
		wantRole      string
		wantAction    string
		wantTarget    string
		wantResult    string
		wantSeverity  string
	}{
		{
			name: "update workflows visibility succeeded", roleChecks: true, verifierReady: true,
			method: "PUT", path: "/settings/workflows-visibility", body: `{"allowedSubmittedFrom":["developer-portal"]}`, claims: adminClaims,
			wantStatus: 200, wantUser: "anna", wantRole: "admin",
			wantAction: "settings.update", wantTarget: "workflows-visibility", wantResult: horizonauth.AuditResultSucceeded, wantSeverity: "INFO",
		},
		{
			name: "update workflows visibility denied for developer", roleChecks: true, verifierReady: true,
			method: "PUT", path: "/settings/workflows-visibility", body: `{}`, claims: developerClaims,
			wantStatus: 403, wantUser: "dev-bob", wantRole: "developer",
			wantAction: "settings.update", wantTarget: "workflows-visibility", wantResult: horizonauth.AuditResultDenied, wantSeverity: "WARNING",
		},
		{
			name: "update workflows visibility failed on bad json", roleChecks: true, verifierReady: true,
			method: "PUT", path: "/settings/workflows-visibility", body: `{bad`, claims: adminClaims,
			wantStatus: 400, wantUser: "anna", wantRole: "admin",
			wantAction: "settings.update", wantTarget: "workflows-visibility", wantResult: horizonauth.AuditResultFailed, wantSeverity: "WARNING",
		},
		{
			name: "update storage mirror UI succeeded", roleChecks: true, verifierReady: true,
			method: "PUT", path: "/settings/storage-mirror-ui", body: `{"storageMirrorUi":true}`, claims: adminClaims,
			wantStatus: 200, wantUser: "anna", wantRole: "admin",
			wantAction: "settings.update", wantTarget: "storage-mirror-ui", wantResult: horizonauth.AuditResultSucceeded, wantSeverity: "INFO",
		},
		{
			name: "update storage mirror UI denied for viewer", roleChecks: true, verifierReady: true,
			method: "PUT", path: "/settings/storage-mirror-ui", body: `{"storageMirrorUi":true}`, claims: viewerClaims,
			wantStatus: 403, wantUser: "dev-alice", wantRole: "viewer",
			wantAction: "settings.update", wantTarget: "storage-mirror-ui", wantResult: horizonauth.AuditResultDenied, wantSeverity: "WARNING",
		},
		{
			name: "enable module by ID succeeded", roleChecks: true, verifierReady: true,
			initialState: disabledSample,
			method:       "POST", path: "/modules/mod-11223344/enable", body: `{}`, claims: adminClaims,
			wantStatus: 200, wantUser: "anna", wantRole: "admin",
			wantAction: "modules.enable", wantTarget: "mod-11223344", wantResult: horizonauth.AuditResultSucceeded, wantSeverity: "INFO",
		},
		{
			name: "enable module denied for developer", roleChecks: true, verifierReady: true,
			initialState: disabledSample,
			method:       "POST", path: "/modules/sample/enable", body: `{}`, claims: developerClaims,
			wantStatus: 403, wantUser: "dev-bob", wantRole: "developer",
			wantAction: "modules.enable", wantTarget: "sample", wantResult: horizonauth.AuditResultDenied, wantSeverity: "WARNING",
		},
		{
			name: "set target-revision by ID succeeded", roleChecks: true, verifierReady: true,
			initialState: enabledSample, appPresent: true,
			method: "PUT", path: "/modules/mod-11223344/target-revision", body: `{"targetRevision":"feature/test"}`, claims: adminClaims,
			wantStatus: 200, wantUser: "anna", wantRole: "admin",
			wantAction: "modules.setTargetRevision", wantTarget: "mod-11223344", wantResult: horizonauth.AuditResultSucceeded, wantSeverity: "INFO",
		},
		{
			name: "set target-revision denied for viewer", roleChecks: true, verifierReady: true,
			initialState: enabledSample, appPresent: true,
			method: "PUT", path: "/modules/sample/target-revision", body: `{"targetRevision":"feature/test"}`, claims: viewerClaims,
			wantStatus: 403, wantUser: "dev-alice", wantRole: "viewer",
			wantAction: "modules.setTargetRevision", wantTarget: "sample", wantResult: horizonauth.AuditResultDenied, wantSeverity: "WARNING",
		},
		{
			name: "reset target-revision succeeded", roleChecks: true, verifierReady: true,
			initialState: enabledSample, appPresent: true,
			method: "DELETE", path: "/modules/mod-11223344/target-revision", claims: adminClaims,
			wantStatus: 200, wantUser: "anna", wantRole: "admin",
			wantAction: "modules.resetTargetRevision", wantTarget: "mod-11223344", wantResult: horizonauth.AuditResultSucceeded, wantSeverity: "INFO",
		},
		{
			name: "reset target-revision denied for developer", roleChecks: true, verifierReady: true,
			initialState: enabledSample, appPresent: true,
			method: "DELETE", path: "/modules/sample/target-revision", claims: developerClaims,
			wantStatus: 403, wantUser: "dev-bob", wantRole: "developer",
			wantAction: "modules.resetTargetRevision", wantTarget: "sample", wantResult: horizonauth.AuditResultDenied, wantSeverity: "WARNING",
		},
		{
			name: "disable already-disabled module succeeded", roleChecks: true, verifierReady: true,
			initialState: disabledSample,
			method:       "DELETE", path: "/modules/mod-11223344/disable", claims: adminClaims,
			wantStatus: 200, wantUser: "anna", wantRole: "admin",
			wantAction: "modules.disable", wantTarget: "mod-11223344", wantResult: horizonauth.AuditResultSucceeded, wantSeverity: "INFO",
		},
		{
			name: "disable blocked by hard dependent records failed 409", roleChecks: true, verifierReady: true,
			initialState: sampleWithDependent, appPresent: true,
			method: "DELETE", path: "/modules/sample/disable", claims: adminClaims,
			wantStatus: 409, wantUser: "anna", wantRole: "admin",
			wantAction: "modules.disable", wantTarget: "sample", wantResult: horizonauth.AuditResultFailed, wantSeverity: "WARNING",
		},
		{
			name: "disable denied for developer", roleChecks: true, verifierReady: true,
			initialState: enabledSample,
			method:       "DELETE", path: "/modules/sample/disable", claims: developerClaims,
			wantStatus: 403, wantUser: "dev-bob", wantRole: "developer",
			wantAction: "modules.disable", wantTarget: "sample", wantResult: horizonauth.AuditResultDenied, wantSeverity: "WARNING",
		},
		{
			name: "disable unknown module failed with 404", roleChecks: true, verifierReady: true,
			method: "DELETE", path: "/modules/missing/disable", claims: adminClaims,
			wantStatus: 404, wantUser: "anna", wantRole: "admin",
			wantAction: "modules.disable", wantTarget: "missing", wantResult: horizonauth.AuditResultFailed, wantSeverity: "WARNING",
		},
		{
			name: "write without token emits unauthorized entry", roleChecks: true, verifierReady: true,
			method: "DELETE", path: "/modules/sample/disable", claims: nil,
			wantStatus: 401, wantUser: "", wantRole: "",
			wantAction: "modules.disable", wantTarget: "sample", wantResult: horizonauth.AuditResultUnauthorized, wantSeverity: "WARNING",
		},
		{
			name: "write before Keycloak verifier ready emits 503 failed entry", roleChecks: true, verifierReady: false,
			method: "POST", path: "/modules/sample/enable", body: `{}`, claims: adminClaims,
			wantStatus: 503, wantUser: "", wantRole: "",
			wantAction: "modules.enable", wantTarget: "sample", wantResult: horizonauth.AuditResultFailed, wantSeverity: "ERROR",
		},
		{
			name: "role checks off: viewer updates settings and records viewer", roleChecks: false, verifierReady: true,
			method: "PUT", path: "/settings/workflows-visibility", body: `{}`, claims: viewerClaims,
			wantStatus: 200, wantUser: "dev-alice", wantRole: "viewer",
			wantAction: "settings.update", wantTarget: "workflows-visibility", wantResult: horizonauth.AuditResultSucceeded, wantSeverity: "INFO",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var verifier *horizonauth.Verifier
			if tc.verifierReady {
				verifier = v
			}
			auth := newTestAuth(t, verifier, tc.roleChecks)
			srv, buf := newAuditedModuleAPI(t, iss, auth, tc.initialState, tc.appPresent)

			rec := srv.call(t, tc.method, tc.path, tc.body, tc.claims)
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

func TestReadCallsEmitNoAuditEntries(t *testing.T) {
	iss, v := newAuthFixture(t)
	auth := newTestAuth(t, v, true)
	srv, buf := newAuditedModuleAPI(t, iss, auth, controller.State{}, false)

	for _, c := range calls {
		if c.method != http.MethodGet {
			continue
		}
		for _, claims := range []map[string]any{nil, viewerClaims, adminClaims} {
			srv.call(t, c.method, c.path, c.body, claims)
		}
	}
	if buf.Len() != 0 {
		t.Fatalf("reads emitted unexpected audit entries:\n%s", buf.String())
	}
}
