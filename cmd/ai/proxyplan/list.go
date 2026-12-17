// Copyright (C) 2015 The Gravitee team (http://gravitee.io)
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

package proxyplan

import (
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

func newListCmd(f *factory.Factory) *cobra.Command {
	var apiID, status string

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the plans of an AI proxy",
		Long:  "List every plan of an LLM, MCP or A2A proxy (all statuses unless --status is set).",
		Example: `  gctl ai plan list --api 91b4d8f1-2d72-59a9-8073-7ea05e0638d4
  gctl ai plan list --api 91b4d8f1-2d72-59a9-8073-7ea05e0638d4 --status PUBLISHED -o json`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if status != "" {
				if err := aiop.OneOf("status", strings.ToUpper(status), statusStaging, statusPublished, statusDeprecated, statusClosed); err != nil {
					return err
				}
			}

			p, err := loadPlans(f, apiID)
			if err != nil {
				return err
			}

			kept := p.raw[:0:0]

			for i, it := range p.items {
				if status == "" || aiop.Str(it, "status") == strings.ToUpper(status) {
					kept = append(kept, p.raw[i])
				}
			}

			return aiop.PrintList(f, kept, len(kept), false, columns)
		},
	}

	cmd.Flags().StringVar(&apiID, "api", "", "The API id of the LLM, MCP or A2A proxy (required)")
	cmd.Flags().StringVar(&status, "status", "", "Keep plans in this status: STAGING, PUBLISHED, DEPRECATED, CLOSED")
	cmdmeta.FlagEnum(cmd, "status", statusStaging, statusPublished, statusDeprecated, statusClosed)
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement, cmdmeta.SurfaceGamma)
	cmdmeta.UntrustedOutputFields(cmd, "name", "description")

	return cmd
}
