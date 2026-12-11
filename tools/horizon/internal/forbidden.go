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

package horizon

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// HTTPStatusError is returned when Horizon API responds with a non-2xx status
// other than a structured 403 role decision.
type HTTPStatusError struct {
	Method     string
	Path       string
	StatusCode int
	Body       string
}

func (e *HTTPStatusError) Error() string {
	if e.Path == "" {
		return fmt.Sprintf("%s: HTTP %d %s", e.Method, e.StatusCode, truncate(e.Body, 400))
	}
	return fmt.Sprintf("%s %s: HTTP %d %s", e.Method, e.Path, e.StatusCode, truncate(e.Body, 400))
}

// ForbiddenError represents the structured HTTP 403 role decision returned by
// Horizon API:
//
//	{"error":"forbidden","requiredRole":"...","currentRole":"...","reason":"..."}
type ForbiddenError struct {
	Method       string `json:"-"`
	Path         string `json:"-"`
	Code         string `json:"error"`
	RequiredRole string `json:"requiredRole"`
	CurrentRole  string `json:"currentRole"`
	Reason       string `json:"reason"`
}

func (e *ForbiddenError) Error() string {
	var b strings.Builder
	b.WriteString("Forbidden (HTTP 403)")
	if e.Reason != "" {
		b.WriteString(": ")
		b.WriteString(e.Reason)
	}
	if e.RequiredRole != "" {
		b.WriteString("\n  Required role: ")
		b.WriteString(e.RequiredRole)
	}
	if e.CurrentRole != "" {
		b.WriteString("\n  Current role:  ")
		b.WriteString(e.CurrentRole)
	}
	return b.String()
}

// parseForbidden decodes Horizon API's structured 403 body. Non-JSON responses
// (such as plain-text resource allowlist denials) and unrelated JSON objects
// return nil so callers fall back to HTTPStatusError.
func parseForbidden(method, path string, body []byte) *ForbiddenError {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil
	}
	var fe ForbiddenError
	if err := json.Unmarshal(trimmed, &fe); err != nil {
		return nil
	}
	fe.Code = strings.TrimSpace(fe.Code)
	fe.RequiredRole = strings.TrimSpace(fe.RequiredRole)
	fe.CurrentRole = strings.TrimSpace(fe.CurrentRole)
	fe.Reason = strings.TrimSpace(fe.Reason)
	if fe.Reason == "" && fe.RequiredRole == "" && fe.CurrentRole == "" {
		return nil
	}
	if fe.Code != "" && !strings.EqualFold(fe.Code, "forbidden") {
		return nil
	}
	fe.Method = method
	fe.Path = path
	return &fe
}

func httpError(method, path string, statusCode int, body []byte) error {
	if statusCode == http.StatusForbidden {
		if fe := parseForbidden(method, path, body); fe != nil {
			return fe
		}
	}
	return &HTTPStatusError{
		Method:     method,
		Path:       path,
		StatusCode: statusCode,
		Body:       string(body),
	}
}

// IsForbidden reports whether err represents an HTTP 403 response from Horizon API.
func IsForbidden(err error) bool {
	var fe *ForbiddenError
	if errors.As(err, &fe) {
		return true
	}
	var he *HTTPStatusError
	return errors.As(err, &he) && he.StatusCode == http.StatusForbidden
}
