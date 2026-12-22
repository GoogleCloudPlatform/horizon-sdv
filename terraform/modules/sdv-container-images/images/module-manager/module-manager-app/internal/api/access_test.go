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
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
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

// Token claims of one caller per role. The viewer is the authtest default user, who holds no
// client role. Keycloak makes admin a composite of developer, so an admin token lists both.
var (
	viewerClaims    = map[string]any{}
	developerClaims = map[string]any{"preferred_username": "dev-bob", "resource_access": authtest.Roles("developer")}
	adminClaims     = map[string]any{"preferred_username": "anna", "resource_access": authtest.Roles("admin", "developer")}
)

// memState is a StateStoreInterface in memory that counts updates.
type memState struct {
	st      controller.State
	updates int
}

func (m *memState) Get(context.Context) (*controller.State, error) {
	st := m.st
	return &st, nil
}

func (m *memState) Update(_ context.Context, st *controller.State) error {
	m.st = *st
	m.updates++
	return nil
}

func (m *memState) InvalidateCache() {}

// emptyCatalog is a CatalogStoreInterface with no modules, so every module call ends in 404.
type emptyCatalog struct{}

func (emptyCatalog) List(context.Context) ([]controller.CatalogEntry, error) { return nil, nil }

func (emptyCatalog) GetPath(_ context.Context, name string) (string, error) {
	return "", fmt.Errorf("module %q is not in the catalog", name)
}

// newAuthFixture starts a fake Keycloak realm and returns it with a verifier for it.
func newAuthFixture(t *testing.T) (*authtest.Issuer, *horizonauth.Verifier) {
	t.Helper()
	iss := authtest.NewIssuer(t)
	v, err := horizonauth.NewVerifier(context.Background(), iss.URL(), "horizon-api")
	if err != nil {
		t.Fatal(err)
	}
	return iss, v
}

// newTestAuth returns an Auth with the default role order that accepts the tokens v verifies.
func newTestAuth(t *testing.T, v *horizonauth.Verifier, roleChecks bool) *Auth {
	t.Helper()
	order, err := horizonauth.ParseRoleOrder(horizonauth.DefaultRoleOrder)
	if err != nil {
		t.Fatal(err)
	}
	auth := NewAuth(horizonauth.NewAuthorizer(order, roleChecks))
	if v != nil {
		auth.SetVerifier(v)
	}
	return auth
}

// testAPI serves the API against an empty catalog.
type testAPI struct {
	iss   *authtest.Issuer
	mux   *http.ServeMux
	state *memState
}

func newTestAPI(t *testing.T, iss *authtest.Issuer, auth *Auth) *testAPI {
	t.Helper()
	s := runtime.NewScheme()
	s.AddKnownTypeWithName(schema.GroupVersionKind{Group: "argoproj.io", Version: "v1alpha1", Kind: "Application"}, &unstructured.Unstructured{})
	c := fake.NewClientBuilder().WithScheme(s).Build()
	state := &memState{}
	h := NewHandler(c, c, state, emptyCatalog{}, "module-manager", "argocd", "horizon-sdv", "https://example.com/repo.git", "main", "", []string{"horizon-sdv"})
	return &testAPI{iss: iss, mux: h.Routes(auth), state: state}
}

// call sends a request with a token for claims; nil claims sends no token.
func (a *testAPI) call(t *testing.T, method, path, body string, claims map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	token := ""
	if claims != nil {
		token = a.iss.Token(t, a.iss.Claims(claims))
	}
	return a.callWithToken(method, path, body, token)
}

func (a *testAPI) callWithToken(method, path, body, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	return rec
}

func wantForbidden(t *testing.T, rec *httptest.ResponseRecorder, requiredRole, currentRole string) horizonauth.Forbidden {
	t.Helper()
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d %s, want 403", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("content type = %q, want application/json", got)
	}
	var f horizonauth.Forbidden
	dec := json.NewDecoder(rec.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		t.Fatalf("403 body: %v", err)
	}
	if f.Code != "forbidden" || f.RequiredRole != requiredRole || f.CurrentRole != currentRole || f.Reason == "" {
		t.Errorf("403 body = %+v, want error forbidden, requiredRole %q, currentRole %q and a reason", f, requiredRole, currentRole)
	}
	return f
}

// routeCall is one request per route. status is the handler's answer when the call is allowed: the
// catalog is empty, so a module call that gets past the role check ends in 404.
type routeCall struct {
	route              string
	method, path, body string
	status             int
	required           access
}

var calls = []routeCall{
	{"GET /openapi.json", "GET", "/openapi.json", "", 200, accessRead},
	{"GET /settings/workflows-visibility", "GET", "/settings/workflows-visibility", "", 200, accessRead},
	{"PUT /settings/workflows-visibility", "PUT", "/settings/workflows-visibility", `{"allowedSubmittedFrom":["portal"]}`, 200, accessSettings},
	{"GET /modules", "GET", "/modules", "", 200, accessRead},
	{"GET /modules/{idOrName}/status", "GET", "/modules/sample/status", "", 404, accessRead},
	{"GET /modules/{idOrName}/overview", "GET", "/modules/sample/overview", "", 404, accessRead},
	{"PUT /modules/{idOrName}/target-revision", "PUT", "/modules/sample/target-revision", `{"targetRevision":"feature/x"}`, 404, accessTargetRevision},
	{"DELETE /modules/{idOrName}/target-revision", "DELETE", "/modules/sample/target-revision", "", 404, accessTargetRevision},
	{"POST /modules/{idOrName}/enable", "POST", "/modules/sample/enable", `{"targetRevision":"feature/x"}`, 404, accessEnable},
	{"DELETE /modules/{idOrName}/disable", "DELETE", "/modules/sample/disable", "", 404, accessDisable},
	{"GET /modules/{idOrName}", "GET", "/modules/sample", "", 404, accessRead},
}

func TestPermissionMatrix(t *testing.T) {
	iss, v := newAuthFixture(t)
	order, err := horizonauth.ParseRoleOrder(horizonauth.DefaultRoleOrder)
	if err != nil {
		t.Fatal(err)
	}
	callers := []struct {
		role   string
		claims map[string]any
	}{
		{"viewer", viewerClaims},
		{"developer", developerClaims},
		{"admin", adminClaims},
	}
	for _, roleChecks := range []bool{true, false} {
		for _, caller := range callers {
			t.Run(fmt.Sprintf("%s with role checks %t", caller.role, roleChecks), func(t *testing.T) {
				srv := newTestAPI(t, iss, newTestAuth(t, v, roleChecks))
				wantUpdates := 0
				for _, c := range calls {
					rec := srv.call(t, c.method, c.path, c.body, caller.claims)
					// With role checks off a signed-in user keeps the access they had before.
					if roleChecks && !order.Includes(caller.role, c.required.RequiredRole) {
						t.Run(c.route+" is refused", func(t *testing.T) {
							wantForbidden(t, rec, c.required.RequiredRole, caller.role)
						})
						continue
					}
					if rec.Code != c.status {
						t.Errorf("%s = %d %s, want %d", c.route, rec.Code, rec.Body, c.status)
					}
					if c.route == "PUT /settings/workflows-visibility" {
						wantUpdates++
					}
				}
				if srv.state.updates != wantUpdates {
					t.Errorf("state was updated %d times, want %d", srv.state.updates, wantUpdates)
				}
			})
		}
	}
	if got := iss.KeyFetches(); got != 1 {
		t.Errorf("signing keys were fetched %d times, want 1 (cached locally across all requests)", got)
	}
}

func TestSwaggerRouteRemoved(t *testing.T) {
	iss, v := newAuthFixture(t)
	srv := newTestAPI(t, iss, newTestAuth(t, v, true))
	for _, claims := range []map[string]any{nil, adminClaims} {
		if rec := srv.call(t, "GET", "/swagger", "", claims); rec.Code != http.StatusNotFound {
			t.Errorf("GET /swagger (authed=%t) = %d, want 404", claims != nil, rec.Code)
		}
	}
}

func TestRefusedChangesSayWhy(t *testing.T) {
	iss, v := newAuthFixture(t)
	srv := newTestAPI(t, iss, newTestAuth(t, v, true))
	for _, c := range calls {
		if c.required.RequiredRole != roleAdmin {
			continue
		}
		f := wantForbidden(t, srv.call(t, c.method, c.path, c.body, developerClaims), roleAdmin, "developer")
		if f.Reason != c.required.Reason {
			t.Errorf("%s reason = %q, want %q", c.route, f.Reason, c.required.Reason)
		}
	}
	if !strings.Contains(accessDisable.Reason, "deletes its cloud resources") {
		t.Errorf("disable reason %q does not say that disabling deletes cloud resources", accessDisable.Reason)
	}
}

func TestEveryCallNeedsAValidToken(t *testing.T) {
	iss, v := newAuthFixture(t)
	otherKey := authtest.NewKey(t)
	bad := map[string]func(t *testing.T) string{
		"no token":            func(t *testing.T) string { return "" },
		"not a JWT":           func(t *testing.T) string { return "not-a-jwt" },
		"another realm's key": func(t *testing.T) string { return authtest.Sign(t, otherKey, iss.Claims(adminClaims)) },
		"expired": func(t *testing.T) string {
			return iss.Token(t, iss.Claims(withClaim(adminClaims, "exp", time.Now().Add(-time.Minute).Unix())))
		},
		"meant for another app": func(t *testing.T) string {
			return iss.Token(t, iss.Claims(withClaim(adminClaims, "aud", []string{"grafana", "account"})))
		},
		"an ID token, not access": func(t *testing.T) string { return iss.Token(t, iss.Claims(withClaim(adminClaims, "typ", "ID"))) },
	}
	// The token check does not depend on role checks.
	for _, roleChecks := range []bool{true, false} {
		srv := newTestAPI(t, iss, newTestAuth(t, v, roleChecks))
		for name, token := range bad {
			raw := token(t)
			for _, c := range calls {
				if rec := srv.callWithToken(c.method, c.path, c.body, raw); rec.Code != http.StatusUnauthorized {
					t.Errorf("role checks %t, %s: %s = %d, want 401", roleChecks, name, c.route, rec.Code)
				}
			}
		}
		if srv.state.updates != 0 {
			t.Errorf("role checks %t: state was updated %d times without a valid token", roleChecks, srv.state.updates)
		}
	}
}

// withClaim returns a copy of claims with one claim set.
func withClaim(claims map[string]any, name string, value any) map[string]any {
	out := maps.Clone(claims)
	out[name] = value
	return out
}

func TestAPIAnswers503UntilKeycloakAnswers(t *testing.T) {
	iss, v := newAuthFixture(t)
	auth := newTestAuth(t, nil, true)
	srv := newTestAPI(t, iss, auth)
	for _, c := range calls {
		rec := srv.call(t, c.method, c.path, c.body, adminClaims)
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
			t.Errorf("%s before the verifier = %d with Retry-After %q, want 503 with Retry-After", c.route, rec.Code, rec.Header().Get("Retry-After"))
		}
		if rec := srv.call(t, c.method, c.path, c.body, nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s with no token before the verifier = %d, want 401", c.route, rec.Code)
		}
	}
	if srv.state.updates != 0 {
		t.Errorf("state was updated %d times before the verifier", srv.state.updates)
	}

	auth.SetVerifier(v)
	if rec := srv.call(t, "PUT", "/settings/workflows-visibility", `{}`, adminClaims); rec.Code != http.StatusOK {
		t.Errorf("PUT /settings/workflows-visibility after the verifier = %d %s, want 200", rec.Code, rec.Body)
	}
}

func TestCheckRoleOrder(t *testing.T) {
	tests := []struct {
		order   string
		wantErr string
	}{
		{horizonauth.DefaultRoleOrder, ""},
		{"viewer,developer,maintainer,admin", ""},
		{"guest,viewer,developer,admin", ""},
		{"viewer,admin", ""},
		{"developer,admin", `role order "developer,admin" must include viewer`},
		{"reader,operator", `role order "reader,operator" must include viewer, admin`},
		{"admin,developer,viewer", `role order "admin,developer,viewer" must rank viewer < admin, lowest first`},
		{"admin,viewer", `role order "admin,viewer" must rank viewer < admin, lowest first`},
	}
	for _, tc := range tests {
		order, err := horizonauth.ParseRoleOrder(tc.order)
		if err != nil {
			t.Fatal(err)
		}
		// The result must not depend on whether role checks are on.
		for _, roleChecks := range []bool{false, true} {
			err := CheckRoleOrder(horizonauth.NewAuthorizer(order, roleChecks))
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != tc.wantErr {
				t.Errorf("CheckRoleOrder(%q, role checks %t) = %q, want %q", tc.order, roleChecks, got, tc.wantErr)
			}
		}
	}
}

func TestOpenAPIDocumentsEndpointRoles(t *testing.T) {
	var doc struct {
		Paths      map[string]map[string]json.RawMessage `json:"paths"`
		Components struct {
			Responses map[string]json.RawMessage `json:"responses"`
			Schemas   map[string]json.RawMessage `json:"schemas"`
		} `json:"components"`
		Security []map[string][]string `json:"security"`
	}
	if err := json.Unmarshal(OpenAPISpec(), &doc); err != nil {
		t.Fatalf("OpenAPISpec is not valid JSON: %v", err)
	}
	if len(doc.Security) != 1 || doc.Security[0]["bearerAuth"] == nil {
		t.Errorf("security = %v, want bearerAuth for every operation", doc.Security)
	}
	if _, ok := doc.Components.Schemas["Forbidden"]; !ok {
		t.Error("components.schemas has no Forbidden")
	}
	forbiddenResponse := map[string]string{roleViewer: "BelowViewer", roleAdmin: "BelowAdmin"}
	want := map[string]string{
		"401": "#/components/responses/Unauthorized",
		"503": "#/components/responses/AuthNotReady",
	}
	for _, ref := range []string{"Unauthorized", "AuthNotReady", "BelowViewer", "BelowAdmin"} {
		if _, ok := doc.Components.Responses[ref]; !ok {
			t.Errorf("components.responses has no %s", ref)
		}
	}

	documented := 0
	for _, c := range calls {
		method, path, _ := strings.Cut(c.route, " ")
		if path == "/openapi.json" {
			continue
		}
		raw, ok := doc.Paths[path][strings.ToLower(method)]
		if !ok {
			t.Errorf("%s is not documented", c.route)
			continue
		}
		documented++
		var op struct {
			Responses map[string]struct {
				Ref string `json:"$ref"`
			} `json:"responses"`
		}
		if err := json.Unmarshal(raw, &op); err != nil {
			t.Fatalf("%s: %v", c.route, err)
		}
		wantRefs := map[string]string{"403": "#/components/responses/" + forbiddenResponse[c.required.RequiredRole]}
		for status, ref := range want {
			wantRefs[status] = ref
		}
		for status, ref := range wantRefs {
			if got := op.Responses[status].Ref; got != ref {
				t.Errorf("%s: %s response = %q, want %q", c.route, status, got, ref)
			}
		}
	}
	operations := 0
	for _, ops := range doc.Paths {
		operations += len(ops)
	}
	if operations != documented {
		t.Errorf("the document has %d operations, %d of them match a route", operations, documented)
	}
}
