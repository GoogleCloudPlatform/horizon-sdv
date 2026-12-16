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
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Audit result values emitted in AuditEntry.Result.
const (
	AuditResultSucceeded    = "succeeded"
	AuditResultDenied       = "denied"
	AuditResultUnauthorized = "unauthorized"
	AuditResultFailed       = "failed"
)

// AuditEntry is the JSON line written for one write call. On GKE the logging agent promotes
// severity and time to the Cloud Logging entry and shows message as its summary; audit=true
// marks the line as an audit entry. The agent only promotes an RFC 3339 string under "time";
// it leaves a "timestamp" string in jsonPayload.
type AuditEntry struct {
	Audit    bool   `json:"audit"`
	Severity string `json:"severity"`
	Time     string `json:"time"`
	Message  string `json:"message"`
	User     string `json:"user"`
	Role     string `json:"role"`
	Action   string `json:"action"`
	Target   string `json:"target"`
	Result   string `json:"result"`
	Status   int    `json:"status"`
}

// AuditLogger writes one AuditEntry per write call to out. It is safe for concurrent use.
type AuditLogger struct {
	authorizer *Authorizer
	mu         sync.Mutex
	out        io.Writer
}

// NewAuditLogger returns an AuditLogger that takes the caller's role from a.
func NewAuditLogger(a *Authorizer, out io.Writer) *AuditLogger {
	return &AuditLogger{authorizer: a, out: out}
}

// maxAuditTargetBytes bounds AuditEntry.Target, which comes from the request path and is logged
// for callers without a token too. A Kubernetes name is at most 253 bytes, so this leaves room
// for "<module>/<template>".
const maxAuditTargetBytes = 512

// Wrap returns a handler that calls next and then writes one entry for the call, timestamped
// when the call arrived. target names what the call changes and is cut to maxAuditTargetBytes.
// The auth check inside next reports the caller with SetAuditPrincipal. A call whose handler
// panics is recorded as a 500, and the panic then continues to net/http.
func (l *AuditLogger) Wrap(action string, target func(*http.Request) string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rec := &auditRecorder{ResponseWriter: w, entry: AuditEntry{
			Time:   time.Now().UTC().Format(time.RFC3339Nano),
			Action: action,
			Target: truncateAuditTarget(target(r)),
		}}
		returned := false
		defer func() {
			if !returned {
				// next panicked: whatever status it had sent, the call did not complete.
				rec.entry.Status = http.StatusInternalServerError
			}
			l.write(rec)
		}()
		next(rec, r)
		returned = true
	}
}

// truncateAuditTarget cuts s to maxAuditTargetBytes on a rune boundary and marks the cut.
func truncateAuditTarget(s string) string {
	if len(s) <= maxAuditTargetBytes {
		return s
	}
	cut := maxAuditTargetBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "..."
}

func (l *AuditLogger) write(rec *auditRecorder) {
	e := rec.entry
	if e.Status == 0 {
		// next returned without writing, so net/http sends 200.
		e.Status = http.StatusOK
	}
	if p := rec.principal; p != nil {
		e.User = strings.TrimSpace(p.Username)
		if e.User == "" {
			e.User = p.Subject
		}
		e.Role = l.authorizer.Role(p)
	}
	e.Audit = true
	e.Result = auditResult(e.Status)
	e.Severity = auditSeverity(e.Status)
	e.Message = fmt.Sprintf("audit: %s %s: %s (%d)", e.Action, e.Target, e.Result, e.Status)
	line, _ := json.Marshal(e)

	l.mu.Lock()
	defer l.mu.Unlock()
	_, _ = l.out.Write(append(line, '\n'))
}

func auditResult(status int) string {
	switch {
	case status >= 200 && status <= 299:
		return AuditResultSucceeded
	case status == http.StatusUnauthorized:
		return AuditResultUnauthorized
	case status == http.StatusForbidden:
		return AuditResultDenied
	default:
		return AuditResultFailed
	}
}

func auditSeverity(status int) string {
	switch {
	case status >= 500:
		return "ERROR"
	case status >= 400:
		return "WARNING"
	default:
		return "INFO"
	}
}

// auditRecorder records the status a write handler sends and the verified caller.
type auditRecorder struct {
	http.ResponseWriter
	entry     AuditEntry
	principal *Principal
}

func (r *auditRecorder) WriteHeader(code int) {
	if r.entry.Status == 0 {
		r.entry.Status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *auditRecorder) Write(b []byte) (int, error) {
	if r.entry.Status == 0 {
		r.entry.Status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

// Unwrap returns the underlying writer for http.ResponseController.
func (r *auditRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

// SetAuditPrincipal records the verified caller of a write call. It does nothing unless w comes
// from AuditLogger.Wrap.
func SetAuditPrincipal(w http.ResponseWriter, p *Principal) {
	if rec, ok := w.(*auditRecorder); ok {
		rec.principal = p
	}
}
