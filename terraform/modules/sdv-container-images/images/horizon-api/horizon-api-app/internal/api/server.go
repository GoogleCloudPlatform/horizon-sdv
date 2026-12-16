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
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/acn-horizon-sdv/horizon-api/internal/argo"
	"github.com/acn-horizon-sdv/horizon-api/internal/catalog"
	"github.com/acn-horizon-sdv/horizon-api/internal/invoke"
	"github.com/acn-horizon-sdv/horizon-api/internal/softfeature"
	"github.com/acn-horizon-sdv/horizon-api/internal/workflow"
	"github.com/acn-horizon-sdv/horizonauth"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type Options struct {
	Catalog          *catalog.Catalog
	Verifier         *horizonauth.Verifier
	Authorizer       *horizonauth.Authorizer
	Audit            *horizonauth.AuditLogger
	WorkflowsNS      string
	HTTPAddr         string
	EventsWebhookURL string
	// Argo REST client (in-cluster SA token → Argo server with --auth-mode=client). Nil or empty BaseURL disables log streaming.
	Argo            *argo.Client
	LogReadIdle     time.Duration
	LogMaxReconnect int
	WorkflowStore   *workflow.Store
	// GCSArtifactBucket builds gs:// links in archivedLogs when status uses relative keys (optional).
	GCSArtifactBucket string
	// GCSSigningServiceAccount is the service account email used to sign V4 GET URLs for artifact download; empty disables signing (501).
	GCSSigningServiceAccount string
	Retention                workflow.Retention
	// WorkflowDeleteWaitTimeout bounds how long DELETE /v1/workflows/{name} waits for the CR to disappear (finalizers). Zero means 10 minutes.
	WorkflowDeleteWaitTimeout time.Duration
	// K8sClient is used for runtime injection (e.g. sampleSoftEnabled). Nil skips injection.
	K8sClient       client.Client
	ModuleManagerNS string
	// GCSBucketsNS is the namespace of GCSBucket CRs (storage-gcs-module MANAGER_NAMESPACE, normally horizon).
	GCSBucketsNS  string
	StateCRName   string
	CatalogCRName string
	// Artifacts module configuration for GCS bucket/object listing.
	ArtifactsModuleURL string
	// ArtifactsModuleToken is a static bearer token, used only when ArtifactsModuleTokenFile is empty.
	ArtifactsModuleToken string
	// ArtifactsModuleTokenFile is read on each object-list request. A secret volume
	// updates after storage-gcs-module creates or rotates the token; an env
	// secretKeyRef stays at whatever value the container started with.
	ArtifactsModuleTokenFile      string
	ArtifactsModuleCAFile         string
	ArtifactsGCSProjectID         string
	ArtifactsStaticAllowedBuckets map[string]struct{}
	// Storage Mirror module proxy (/v1/storage-mirror/*).
	MirrorModuleURL string
	// MirrorModuleToken is a static bearer token, used only when MirrorModuleTokenFile is empty.
	MirrorModuleToken     string
	MirrorModuleTokenFile string
	MirrorModuleCAFile    string
	// MirrorAdminRole, when set, is the Keycloak realm role required for mutating mirror calls.
	MirrorAdminRole string
	// MirrorModuleEnabled overrides the Module Manager lookup (tests).
	MirrorModuleEnabled func(ctx context.Context) (bool, error)
}

type Server struct {
	opt Options
	srv *http.Server
}

// authedHandler serves a request from a caller whose token was verified.
type authedHandler func(http.ResponseWriter, *http.Request, *horizonauth.Principal)

func New(opt Options) *Server {
	if opt.Authorizer == nil {
		order, err := horizonauth.ParseRoleOrder(horizonauth.DefaultRoleOrder)
		if err != nil {
			panic("horizonauth.DefaultRoleOrder: " + err.Error())
		}
		opt.Authorizer = horizonauth.NewAuthorizer(order, false)
	}
	if opt.Audit == nil {
		opt.Audit = horizonauth.NewAuditLogger(opt.Authorizer, os.Stdout)
	}
	mux := http.NewServeMux()
	s := &Server{opt: opt}
	// Register routes only through public, authed (reads) and audited (writes), so every route
	// declares its capability and every write emits one audit log entry.
	public := func(pattern string, h http.HandlerFunc) {
		mux.HandleFunc(pattern, h)
	}
	authed := func(pattern string, c capability, h authedHandler) {
		mux.HandleFunc(pattern, s.withAuth(c, h))
	}
	audited := func(pattern string, c capability, action string, target func(*http.Request) string, h authedHandler) {
		mux.HandleFunc(pattern, opt.Audit.Wrap(action, target, s.withAuth(c, h)))
	}
	public("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	// The API description is public so that the Swagger page loads before sign-in.
	public("GET /openapi.json", s.handleOpenAPI)
	public("GET /swagger", s.handleSwagger)

	authed("GET /v1/me", capView, s.handleMe)
	authed("GET /v1/catalog", capView, s.handleCatalog)
	audited("POST /v1/modules/{module}/workflowTemplates/{template}/submit", capSubmit, "workflows.submit", submitAuditTarget, s.handleSubmit)
	authed("GET /v1/workflows/running", capView, s.handleWorkflowsRunning)
	authed("GET /v1/workflows/history", capView, s.handleWorkflowsHistory)
	authed("GET /v1/workflows/{workflowName}/log", capView, s.handleWorkflowLogs)
	authed("GET /v1/workflows/{workflowName}/downloadArtifact/{artifactName}", capView, s.handleWorkflowDownloadArtifact)
	authed("GET /v1/workflows/{workflowName}", capView, s.handleWorkflowGet)
	// Admin only, including for the caller's own workflows.
	audited("DELETE /v1/workflows/{workflowName}", capDelete, "workflows.delete", workflowAuditTarget, s.handleWorkflowDelete)
	// capAbortOwn is the floor. The handler also requires capAbortOthers unless the caller
	// owns the workflow.
	audited("POST /v1/workflows/{workflowName}/abort", capAbortOwn, "workflows.abort", workflowAuditTarget, s.handleWorkflowAbort)
	authed("GET /v1/artifacts/buckets", capView, s.handleArtifactsListBuckets)
	authed("GET /v1/artifacts/buckets/{bucket}/objects", capView, s.handleArtifactsListObjects)

	s.registerMirrorRoutes(authed, audited)
	s.srv = &http.Server{Addr: opt.HTTPAddr, Handler: mux}
	return s
}

func (s *Server) Start(ctx context.Context) error {
	errCh := make(chan error, 1)
	go func() {
		log.Printf("http: listening on %s", s.srv.Addr)
		if err := s.srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()
	select {
	case <-ctx.Done():
		shCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return s.srv.Shutdown(shCtx)
	case err := <-errCh:
		return err
	}
}

func (s *Server) bearerAuth(r *http.Request) (*horizonauth.Principal, error) {
	raw, err := horizonauth.BearerToken(r)
	if err != nil {
		return nil, err
	}
	return s.opt.Verifier.Verify(r.Context(), raw)
}

// withAuth verifies the caller's token and then applies the minimum role of capability c. With
// role checks off the role is not applied, so every signed-in caller reaches next.
func (s *Server) withAuth(c capability, next authedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, err := s.bearerAuth(r)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		horizonauth.SetAuditPrincipal(w, p)
		if f := s.opt.Authorizer.Check(p, c.RequiredRole, c.Reason); f != nil {
			horizonauth.WriteForbidden(w, f)
			return
		}
		next(w, r, p)
	}
}

func submitAuditTarget(r *http.Request) string {
	return r.PathValue("module") + "/" + r.PathValue("template")
}

func workflowAuditTarget(r *http.Request) string {
	return r.PathValue("workflowName")
}

func (s *Server) handleCatalog(w http.ResponseWriter, r *http.Request, _ *horizonauth.Principal) {
	if r.Method != http.MethodGet {
		http.NotFound(w, r)
		return
	}
	entries := s.opt.Catalog.Snapshot()
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"entries": entries})
}

func (s *Server) handleOpenAPI(w http.ResponseWriter, r *http.Request) {
	meta := catalog.RetentionOpenAPI{
		SecondsAfterSuccess:    s.opt.Retention.SecondsAfterSuccess,
		SecondsAfterFailure:    s.opt.Retention.SecondsAfterFailure,
		SecondsAfterCompletion: s.opt.Retention.SecondsAfterCompletion,
		Explanation:            s.opt.Retention.Explanation,
	}
	b, err := catalog.OpenAPISpec(s.opt.Catalog.Snapshot(), meta)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

func (s *Server) handleSwagger(w http.ResponseWriter, r *http.Request) {
	const html = `<!DOCTYPE html><html><head><title>Horizon API</title>
<link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@5/swagger-ui.css"/>
</head><body><div id="swagger-ui"></div>
<script src="https://unpkg.com/swagger-ui-dist@5/swagger-ui-bundle.js"></script>
<script>SwaggerUIBundle({url:new URL('openapi.json',window.location.href).href,dom_id:'#swagger-ui'});</script>
</body></html>`
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(html))
}

func (s *Server) handleSubmit(w http.ResponseWriter, r *http.Request, p *horizonauth.Principal) {
	if r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	module := r.PathValue("module")
	tpl := r.PathValue("template")
	if module == "" || tpl == "" {
		http.Error(w, "bad path", http.StatusBadRequest)
		return
	}
	ent, ok := s.opt.Catalog.Get(module, tpl)
	if !ok {
		http.Error(w, "unknown or disabled template", http.StatusNotFound)
		return
	}
	if f := s.opt.Authorizer.Check(p, ent.RequiredRole, ent.RequiredRoleReason); f != nil {
		horizonauth.WriteForbidden(w, f)
		return
	}
	var req struct {
		Parameters map[string]string `json:"parameters"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if err := validateParams(ent, req.Parameters); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if s.opt.EventsWebhookURL == "" {
		http.Error(w, "Argo Events webhook URL not configured", http.StatusServiceUnavailable)
		return
	}
	submittedFrom, err := workflow.ParseSubmittedFromHeader(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Parameters != nil {
		if raw := strings.TrimSpace(req.Parameters[workflow.SubmitParamSubmittedFrom]); raw != "" {
			submittedFrom, err = workflow.ParseSubmittedFromValue(raw)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
	}
	owner, submittedBy := callerIdentity(r, p, req.Parameters)
	body := map[string]interface{}{
		"workflowTemplateName":            ent.TemplateName,
		"workflowTemplateNamespace":       ent.Namespace,
		"horizonModule":                   module,
		workflow.WebhookFieldSubmittedBy:  owner,
		workflow.SubmitParamSubmittedBy:   submittedBy,
		workflow.SubmitParamSubmittedFrom: submittedFrom,
	}
	if req.Parameters != nil {
		for k, v := range req.Parameters {
			if k == workflow.SubmitParamSubmittedFrom ||
				k == workflow.SubmitParamSubmittedBy ||
				k == workflow.WebhookFieldSubmittedBy {
				continue
			}
			body[k] = v
		}
	}
	if module == "sample" && ent.TemplateName == "sample-smoke-test" {
		val := "false"
		if s.opt.K8sClient != nil {
			enabled, err := softfeature.SoftModuleEnabledForParent(
				r.Context(),
				s.opt.K8sClient,
				s.opt.ModuleManagerNS,
				s.opt.StateCRName,
				s.opt.CatalogCRName,
				"sample",
				"sample-soft",
			)
			if err != nil {
				log.Printf("sampleSoftEnabled: %v", err)
				http.Error(w, "could not resolve soft features: "+err.Error(), http.StatusInternalServerError)
				return
			}
			if enabled {
				val = "true"
			}
		}
		// Always set so Argo Events Sensor can map body.sampleSoftEnabled (fifth parameter) on every submit.
		body[workflow.SubmitParamSampleSoftEnabled] = val
	}
	if err := invoke.PostArgoEventsWebhook(r.Context(), s.opt.EventsWebhookURL, body); err != nil {
		log.Printf("events webhook: %v", err)
		http.Error(w, "could not dispatch to Argo Events: "+err.Error(), http.StatusBadGateway)
		return
	}
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "dispatched"})
}

// roleImpersonate is the horizon-api client role that lets a service account name the user a
// run is for.
const roleImpersonate = "impersonate"

// callerIdentity returns who a submitted workflow belongs to, taken from the verified token.
// owner is the token subject. submittedBy is the caller's username, or the subject when the
// token has none. Only a caller with the impersonate role may name another user, in the
// submittedBy parameter or the X-Horizon-Submitted-By header; the owner is still that caller.
// From any other caller both are ignored. None of this depends on the role-check setting.
func callerIdentity(r *http.Request, p *horizonauth.Principal, params map[string]string) (owner, submittedBy string) {
	owner = p.Subject
	submittedBy = strings.TrimSpace(p.Username)
	if submittedBy == "" {
		submittedBy = owner
	}
	if !p.HasClientRole(roleImpersonate) {
		return owner, submittedBy
	}
	if v := strings.TrimSpace(params[workflow.SubmitParamSubmittedBy]); v != "" {
		return owner, v
	}
	if v := workflow.ParseSubmittedByHeader(r); v != "" {
		return owner, v
	}
	return owner, submittedBy
}

func enumContains(values []string, got string) bool {
	for _, v := range values {
		if v == got {
			return true
		}
	}
	return false
}

func validateParams(ent catalog.Entry, got map[string]string) error {
	if got == nil {
		got = map[string]string{}
	}
	allowed := make(map[string]bool)
	enums := make(map[string][]string)
	for _, p := range ent.Parameters {
		allowed[p.Name] = true
		if v, ok := got[p.Name]; ok && len(p.Enum) > 0 && !enumContains(p.Enum, v) {
			return fmt.Errorf("parameter %q must be one of %s", p.Name, strings.Join(p.Enum, ", "))
		}
		if p.Default != "" {
			continue
		}
		// Horizon API fills these in: submitted-from from the header or body, submittedBy from the caller's token.
		if p.Name == workflow.SubmitParamSubmittedFrom || p.Name == workflow.SubmitParamSubmittedBy {
			continue
		}
		if _, ok := got[p.Name]; !ok {
			return fmt.Errorf("missing parameter %q", p.Name)
		}
	}
	for k, v := range got {
		if k == workflow.WebhookFieldSubmittedBy {
			continue
		}
		if k == "" || !allowed[k] {
			return fmt.Errorf("unknown or empty parameter key %q", k)
		}
		if vals, ok := enums[k]; ok && v != "" && !slices.Contains(vals, v) {
			return fmt.Errorf("invalid value %q for parameter %q, allowed: %s", v, k, strings.Join(vals, ", "))
		}
	}
	return nil
}
