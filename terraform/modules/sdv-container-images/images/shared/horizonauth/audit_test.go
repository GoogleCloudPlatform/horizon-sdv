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

package horizonauth

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

// decodeAuditLine returns the single entry in buf after checking that every key that is always
// written is present, including user and role for unauthenticated calls.
func decodeAuditLine(t *testing.T, buf *bytes.Buffer) AuditEntry {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
	if len(lines) != 1 {
		t.Fatalf("got %d lines, want 1: %q", len(lines), buf.String())
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &raw); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, lines[0])
	}
	for _, k := range []string{"audit", "severity", "time", "message", "user", "role", "action", "target", "result", "status"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("missing key %q in %s", k, lines[0])
		}
	}
	var e AuditEntry
	if err := json.Unmarshal([]byte(lines[0]), &e); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestAuditLoggerWrap(t *testing.T) {
	authz := NewAuthorizer(mustOrder(t, DefaultRoleOrder), true)
	alice := &Principal{Subject: "sub-1", Username: "dev-alice", ClientRoles: []string{"developer"}}
	noName := &Principal{Subject: "sub-2", ClientRoles: []string{"viewer"}}

	tests := []struct {
		name    string
		handler http.HandlerFunc
		want    AuditEntry
	}{
		{
			name: "succeeded",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				SetAuditPrincipal(w, alice)
				w.WriteHeader(http.StatusAccepted)
			},
			want: AuditEntry{User: "dev-alice", Role: "developer", Target: "mod-1", Result: AuditResultSucceeded, Status: http.StatusAccepted, Severity: "INFO"},
		},
		{
			name: "denied; user falls back to subject",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				SetAuditPrincipal(w, noName)
				WriteForbidden(w, authz.Check(noName, "admin", "Admins only."))
			},
			want: AuditEntry{User: "sub-2", Role: "viewer", Target: "mod-1", Result: AuditResultDenied, Status: http.StatusForbidden, Severity: "WARNING"},
		},
		{
			name: "unauthorized has no caller",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
			},
			want: AuditEntry{Target: "mod-1", Result: AuditResultUnauthorized, Status: http.StatusUnauthorized, Severity: "WARNING"},
		},
		{
			name: "server error",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				SetAuditPrincipal(w, alice)
				http.Error(w, "upstream failed", http.StatusBadGateway)
			},
			want: AuditEntry{User: "dev-alice", Role: "developer", Target: "mod-1", Result: AuditResultFailed, Status: http.StatusBadGateway, Severity: "ERROR"},
		},
		{
			name: "first status wins",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				SetAuditPrincipal(w, alice)
				_, _ = w.Write([]byte("ok"))
				w.WriteHeader(http.StatusInternalServerError)
			},
			want: AuditEntry{User: "dev-alice", Role: "developer", Target: "mod-1", Result: AuditResultSucceeded, Status: http.StatusOK, Severity: "INFO"},
		},
		{
			name: "nothing written counts as 200",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				SetAuditPrincipal(w, alice)
			},
			want: AuditEntry{User: "dev-alice", Role: "developer", Target: "mod-1", Result: AuditResultSucceeded, Status: http.StatusOK, Severity: "INFO"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := NewAuditLogger(authz, &buf)
			var handlerStart time.Time
			h := logger.Wrap("modules.enable", func(*http.Request) string { return "mod-1" }, func(w http.ResponseWriter, r *http.Request) {
				handlerStart = time.Now()
				tc.handler(w, r)
			})
			h(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/modules/mod-1/enable?x=1", nil))

			got := decodeAuditLine(t, &buf)
			ts, err := time.Parse(time.RFC3339Nano, got.Time)
			if err != nil || !strings.HasSuffix(got.Time, "Z") {
				t.Fatalf("time %q is not UTC RFC 3339: %v", got.Time, err)
			}
			if ts.After(handlerStart) {
				t.Errorf("time %s is after the handler started at %s", ts, handlerStart)
			}
			want := tc.want
			want.Audit = true
			want.Time = got.Time
			want.Message = fmt.Sprintf("audit: modules.enable %s: %s (%d)", want.Target, want.Result, want.Status)
			want.Action = "modules.enable"
			if got != want {
				t.Errorf("entry =\n%+v\nwant\n%+v", got, want)
			}
		})
	}
}

func TestAuditLoggerWritesOneLinePerCall(t *testing.T) {
	authz := NewAuthorizer(mustOrder(t, DefaultRoleOrder), true)
	var buf bytes.Buffer
	logger := NewAuditLogger(authz, &buf)
	h := logger.Wrap("workflows.delete",
		func(*http.Request) string { return "bad\n{\"audit\":true,\"result\":\"succeeded\"}" },
		func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "not found", http.StatusNotFound) },
	)

	const calls = 50
	var wg sync.WaitGroup
	for range calls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h(httptest.NewRecorder(), httptest.NewRequest(http.MethodDelete, "/v1/workflows/bad", nil))
		}()
	}
	wg.Wait()

	lines := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
	if len(lines) != calls {
		t.Fatalf("got %d lines, want %d", len(lines), calls)
	}
	for i, line := range lines {
		var e AuditEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("line %d is not one JSON entry: %v\n%s", i, err, line)
		}
		if e.Result != AuditResultFailed || e.Status != http.StatusNotFound {
			t.Fatalf("line %d = %+v", i, e)
		}
	}
}

func TestAuditLoggerWrapRecordsPanic(t *testing.T) {
	authz := NewAuthorizer(mustOrder(t, DefaultRoleOrder), true)
	anna := &Principal{Subject: "sub-3", Username: "anna", ClientRoles: []string{"admin"}}

	tests := []struct {
		name    string
		handler http.HandlerFunc
	}{
		{
			name: "before a status is sent",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				SetAuditPrincipal(w, anna)
				panic("boom")
			},
		},
		{
			name: "after a success status is sent",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				SetAuditPrincipal(w, anna)
				w.WriteHeader(http.StatusAccepted)
				panic("boom")
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			h := NewAuditLogger(authz, &buf).Wrap("workflows.delete", func(*http.Request) string { return "wf-1" }, tc.handler)

			var recovered any
			func() {
				defer func() { recovered = recover() }()
				h(httptest.NewRecorder(), httptest.NewRequest(http.MethodDelete, "/v1/workflows/wf-1", nil))
			}()
			if recovered != "boom" {
				t.Fatalf("panic value = %v, want it to reach the caller unchanged", recovered)
			}

			got := decodeAuditLine(t, &buf)
			if got.User != "anna" || got.Role != "admin" {
				t.Errorf("caller = user:%q role:%q, want anna admin", got.User, got.Role)
			}
			if got.Result != AuditResultFailed || got.Status != http.StatusInternalServerError || got.Severity != "ERROR" {
				t.Errorf("outcome = result:%q status:%d severity:%q, want failed 500 ERROR", got.Result, got.Status, got.Severity)
			}
		})
	}
}

func TestAuditLoggerWrapTruncatesTarget(t *testing.T) {
	authz := NewAuthorizer(mustOrder(t, DefaultRoleOrder), true)
	longestValid := strings.Repeat("m", 253) + "/" + strings.Repeat("t", 253)
	atLimit := strings.Repeat("a", maxAuditTargetBytes)

	tests := []struct {
		name   string
		target string
		want   string
	}{
		{name: "longest valid target is kept", target: longestValid, want: longestValid},
		{name: "target at the limit is kept", target: atLimit, want: atLimit},
		{name: "longer target is cut and marked", target: strings.Repeat("a", 400000), want: atLimit + "..."},
		// "é" is two bytes, so after the leading "a" the limit falls inside a rune.
		{name: "cut falls on a rune boundary", target: "a" + strings.Repeat("é", 400), want: "a" + strings.Repeat("é", 255) + "..."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			h := NewAuditLogger(authz, &buf).Wrap("workflows.abort",
				func(*http.Request) string { return tc.target },
				func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "unauthorized", http.StatusUnauthorized) },
			)
			h(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/v1/workflows/x/abort", nil))

			lineBytes := buf.Len()
			got := decodeAuditLine(t, &buf)
			if got.Target != tc.want {
				t.Errorf("target is %d bytes, want %d bytes", len(got.Target), len(tc.want))
			}
			if !utf8.ValidString(got.Target) {
				t.Errorf("target is not valid UTF-8 after the cut")
			}
			if got.Message != fmt.Sprintf("audit: workflows.abort %s: unauthorized (401)", tc.want) {
				t.Errorf("message does not carry the same target as the target field")
			}
			// The target appears twice, in target and in message; the other fields are short.
			if limit := 2*(maxAuditTargetBytes+len("...")) + 512; lineBytes > limit {
				t.Errorf("line is %d bytes, want at most %d", lineBytes, limit)
			}
		})
	}
}
