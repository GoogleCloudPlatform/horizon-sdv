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
	"context"

	horizon "github.com/horizon-sdv/horizon/internal"
	"github.com/spf13/cobra"
)

func NewAuthStatusCmd() *cobra.Command {
	var output string
	authStatusCmd := &cobra.Command{
		Use:   "status",
		Short: "Show the caller's role and capabilities from Horizon API",
		Long:  "Call GET /v1/me on Horizon API and print the signed-in caller's role, whether role checks are enabled, and the allowed and denied capabilities.",
		Args:  cobra.NoArgs,
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			outMode := output
			if horizon.IsJSON() {
				outMode = string(horizon.OutputJsonFormat)
			}
			if err := horizon.ValidateAuthStatusOutput(outMode); err != nil {
				return err
			}
			c, _, err := horizon.LoadAPIClient()
			if err != nil {
				return err
			}
			return horizon.CmdAuthStatus(context.Background(), c, outMode, cobraCmd.OutOrStdout())
		},
	}

	authStatusCmd.Flags().StringVar(&output, "output", "text", "text | json")

	return authStatusCmd
}
