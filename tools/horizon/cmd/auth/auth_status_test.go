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

package auth

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	horizon "github.com/horizon-sdv/horizon/internal"
)

func isolateAuthEnv(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	for _, k := range []string{
		"HORIZON_API_BASE_URL", "HORIZON_DOMAIN", "KEYCLOAK_BASE",
		"KEYCLOAK_REALM", "KEYCLOAK_CLIENT_SECRET", "KEYCLOAK_CLIENT_ID",
		"HORIZON_ACCESS_TOKEN",
	} {
		t.Setenv(k, "")
	}
	oldAPI, oldDomain := horizon.FlagAPI, horizon.FlagDomain
	oldJSON := horizon.IsJSON()
	oldDev, oldCI := authLoginDevice, authLoginClientCreds
	t.Cleanup(func() {
		horizon.FlagAPI, horizon.FlagDomain = oldAPI, oldDomain
		*horizon.TargetJSON() = oldJSON
		authLoginDevice, authLoginClientCreds = oldDev, oldCI
	})
	horizon.FlagAPI, horizon.FlagDomain = "", ""
	*horizon.TargetJSON() = false
	authLoginDevice, authLoginClientCreds = false, false
}

func TestAuthStatusWithCachedDeviceToken(t *testing.T) {
	isolateAuthEnv(t)

	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/me" {
			http.NotFound(w, r)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"name":"qa-developer",
			"subject":"sub-dev",
			"role":"developer",
			"roles":["viewer","developer","admin"],
			"roleChecks":true,
			"capabilities":[
				{"id":"workflows.submit","group":"workflows","label":"Submit a developer-level workflow template","requiredRole":"developer","allowed":true},
				{"id":"workflows.delete","group":"workflows","label":"Delete workflow record (history, logs)","requiredRole":"admin","allowed":false}
			]
		}`))
	}))
	defer srv.Close()

	if err := horizon.SaveTokenCache(&horizon.TokenCache{
		AccessToken:  "device-user-token",
		ExpiresAt:    time.Now().Add(5 * time.Minute).Unix(),
		KeycloakBase: srv.URL,
		Realm:        "horizon",
		ClientID:     "horizon-api",
	}); err != nil {
		t.Fatal(err)
	}

	cmd := NewAuthCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"status", "--api", srv.URL})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer device-user-token" {
		t.Fatalf("auth = %q", gotAuth)
	}
	for _, want := range []string{"User:        qa-developer", "Role:        developer", "Role checks: enabled", "workflows.submit", "workflows.delete"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in:\n%s", want, out.String())
		}
	}

	// Global -j / --json flag switches status output to JSON.
	*horizon.TargetJSON() = true
	out.Reset()
	cmd = NewAuthCmd()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"status", "--api", srv.URL})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	var decoded horizon.MeResponse
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatalf("json output = %q err=%v", out.String(), err)
	}
	if decoded.Role != "developer" || len(decoded.Capabilities) != 2 {
		t.Fatalf("decoded = %+v", decoded)
	}
}

func TestAuthStatusWithCIClientCredentials(t *testing.T) {
	isolateAuthEnv(t)

	var gotGrant, gotClientID, gotSecret, gotAPIAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/protocol/openid-connect/token"):
			b, _ := io.ReadAll(r.Body)
			form, _ := url.ParseQuery(string(b))
			gotGrant = form.Get("grant_type")
			gotClientID = form.Get("client_id")
			gotSecret = form.Get("client_secret")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"ci-sa-token","expires_in":300}`))
		case r.URL.Path == "/v1/me":
			gotAPIAuth = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"name":"service-account-horizon-api-ci",
				"subject":"sub-ci",
				"role":"developer",
				"roles":["viewer","developer","admin"],
				"roleChecks":true,
				"capabilities":[
					{"id":"workflows.submit","group":"workflows","label":"Submit a developer-level workflow template","requiredRole":"developer","allowed":true}
				]
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Setenv("KEYCLOAK_BASE", srv.URL)
	t.Setenv("KEYCLOAK_CLIENT_SECRET", "ci-secret")

	cmd := NewAuthCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"status", "--api", srv.URL})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if gotGrant != "client_credentials" || gotClientID != "horizon-api-ci" || gotSecret != "ci-secret" {
		t.Fatalf("oauth = grant:%q client:%q secret:%q", gotGrant, gotClientID, gotSecret)
	}
	if gotAPIAuth != "Bearer ci-sa-token" {
		t.Fatalf("api auth = %q", gotAPIAuth)
	}
	if !strings.Contains(out.String(), "User:        service-account-horizon-api-ci") || !strings.Contains(out.String(), "Role:        developer") {
		t.Fatalf("out =\n%s", out.String())
	}
}

func TestAuthStatusInvalidOutput(t *testing.T) {
	isolateAuthEnv(t)

	// Invalid --output fails before touching credentials or network.
	cmd := NewAuthCmd()
	cmd.SetArgs([]string{"status", "--output", "yaml"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "text or json") {
		t.Fatalf("invalid output err = %v", err)
	}
}
