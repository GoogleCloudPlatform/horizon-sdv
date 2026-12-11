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
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/acn-horizon-sdv/horizonauth"
)

// Roles that Module Manager endpoints require. The configured role order must rank both.
const (
	roleViewer = "viewer"
	roleAdmin  = "admin"
)

// access is the minimum role of an endpoint and why that role is needed.
type access struct {
	RequiredRole string
	// Reason tells a caller below RequiredRole why the role is needed. It is the reason in the
	// 403 body. Empty uses the default reason of horizonauth.
	Reason string
}

// Module lifecycle and portal settings are platform functions, so they are admin only here and
// never expressed as WorkflowTemplate annotations. Horizon API lists them in GET /v1/me as
// platform.modules and platform.settings.
var (
	accessRead   = access{RequiredRole: roleViewer}
	accessEnable = access{
		RequiredRole: roleAdmin,
		Reason:       "Enabling a module creates cloud resources that everyone shares.",
	}
	accessDisable = access{
		RequiredRole: roleAdmin,
		Reason:       "Disabling a module deletes its cloud resources for everyone.",
	}
	accessTargetRevision = access{
		RequiredRole: roleAdmin,
		Reason:       "Changing a module's Git ref redeploys it for everyone.",
	}
	accessSettings = access{
		RequiredRole: roleAdmin,
		Reason:       "Portal settings change what every signed-in user sees.",
	}
)

// CheckRoleOrder returns an error when the role order does not rank every role that an endpoint
// requires, lowest first. With role checks on, an endpoint that requires an unranked role refuses
// every caller, and because every signed-in user holds the first role, an order that puts admin
// first makes everyone admin.
func CheckRoleOrder(a *horizonauth.Authorizer) error {
	roles := a.Roles()
	required := []string{roleViewer, roleAdmin}
	var missing []string
	for _, role := range required {
		if !slices.Contains(roles, role) {
			missing = append(missing, role)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("role order %q must include %s", strings.Join(roles, ","), strings.Join(missing, ", "))
	}
	for i := 1; i < len(required); i++ {
		if slices.Index(roles, required[i-1]) > slices.Index(roles, required[i]) {
			return fmt.Errorf("role order %q must rank %s, lowest first", strings.Join(roles, ","), strings.Join(required, " < "))
		}
	}
	return nil
}

// Auth verifies the caller's token on every endpoint and applies the endpoint's minimum role.
// The token is required whether or not role checks are on. Write endpoints are wrapped by audit.
type Auth struct {
	authorizer *horizonauth.Authorizer
	verifier   atomic.Pointer[horizonauth.Verifier]
	audit      *horizonauth.AuditLogger
}

// NewAuth returns an Auth that answers 503 until SetVerifier is called.
func NewAuth(a *horizonauth.Authorizer) *Auth {
	return &Auth{authorizer: a, audit: horizonauth.NewAuditLogger(a, os.Stdout)}
}

// SetVerifier starts accepting the tokens v verifies.
func (a *Auth) SetVerifier(v *horizonauth.Verifier) {
	a.verifier.Store(v)
}

func (a *Auth) require(e access, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw, err := horizonauth.BearerToken(r)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		v := a.verifier.Load()
		if v == nil {
			// Not 401: the portal treats 401 as an expired session and signs the user out.
			w.Header().Set("Retry-After", "5")
			http.Error(w, "Module Manager cannot verify tokens yet: Keycloak has not answered", http.StatusServiceUnavailable)
			return
		}
		p, err := v.Verify(r.Context(), raw)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		horizonauth.SetAuditPrincipal(w, p)
		if f := a.authorizer.Check(p, e.RequiredRole, e.Reason); f != nil {
			horizonauth.WriteForbidden(w, f)
			return
		}
		next(w, r)
	}
}
