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
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
)

// MeCapability is one row of the permission matrix returned by GET /v1/me.
type MeCapability struct {
	ID           string `json:"id"`
	Group        string `json:"group"`
	Label        string `json:"label"`
	RequiredRole string `json:"requiredRole"`
	Allowed      bool   `json:"allowed"`
	Reason       string `json:"reason,omitempty"`
}

// MeResponse is the body of GET /v1/me.
type MeResponse struct {
	Name         string         `json:"name"`
	Subject      string         `json:"subject"`
	Role         string         `json:"role"`
	Roles        []string       `json:"roles"`
	RoleChecks   bool           `json:"roleChecks"`
	Capabilities []MeCapability `json:"capabilities"`
}

// GetMeRaw fetches the raw JSON body of GET /v1/me.
func (c *Client) GetMeRaw(ctx context.Context) ([]byte, error) {
	return c.GetJSON(ctx, "/v1/me")
}

// GetMe fetches and decodes GET /v1/me.
func (c *Client) GetMe(ctx context.Context) (*MeResponse, error) {
	b, err := c.GetMeRaw(ctx)
	if err != nil {
		return nil, err
	}
	var me MeResponse
	if err := json.Unmarshal(b, &me); err != nil {
		return nil, fmt.Errorf("decode /v1/me JSON: %w", err)
	}
	return &me, nil
}

// ValidateAuthStatusOutput checks --output for `horizon auth status`.
func ValidateAuthStatusOutput(output string) error {
	switch strings.ToLower(strings.TrimSpace(output)) {
	case "", "text", "json":
		return nil
	default:
		return fmt.Errorf("auth status: --output must be text or json")
	}
}

// FormatAuthStatus formats a GET /v1/me response as human-readable text or pretty JSON.
func FormatAuthStatus(raw []byte, output string) (string, error) {
	if err := ValidateAuthStatusOutput(output); err != nil {
		return "", err
	}
	switch strings.ToLower(strings.TrimSpace(output)) {
	case "json":
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, raw, "", "  "); err != nil {
			return "", fmt.Errorf("decode /v1/me JSON: %w", err)
		}
		pretty.WriteByte('\n')
		return pretty.String(), nil
	default:
		var me MeResponse
		if err := json.Unmarshal(raw, &me); err != nil {
			return "", fmt.Errorf("decode /v1/me JSON: %w", err)
		}
		return formatMeText(&me), nil
	}
}

func formatMeText(me *MeResponse) string {
	var b strings.Builder
	fmt.Fprintf(&b, "User:        %s\n", me.Name)
	if me.Subject != "" {
		fmt.Fprintf(&b, "Subject:     %s\n", me.Subject)
	}
	fmt.Fprintf(&b, "Role:        %s\n", me.Role)
	if me.RoleChecks {
		b.WriteString("Role checks: enabled\n")
	} else {
		b.WriteString("Role checks: disabled\n")
	}
	if len(me.Capabilities) == 0 {
		b.WriteString("\nCapabilities: (none)\n")
		return b.String()
	}
	b.WriteString("\nCapabilities:\n")
	tw := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "  STATUS\tCAPABILITY\tREQUIRED\tACTION")
	for _, cap := range me.Capabilities {
		status := "denied"
		if cap.Allowed {
			status = "allowed"
		}
		fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\n", status, cap.ID, cap.RequiredRole, cap.Label)
	}
	_ = tw.Flush()
	return b.String()
}

// CmdAuthStatus calls GET /v1/me and writes the formatted output to w.
func CmdAuthStatus(ctx context.Context, c *Client, output string, w io.Writer) error {
	if err := ValidateAuthStatusOutput(output); err != nil {
		return err
	}
	b, err := c.GetMeRaw(ctx)
	if err != nil {
		return err
	}
	s, err := FormatAuthStatus(b, output)
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, s)
	return err
}
