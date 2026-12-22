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

package a2aproxy

import (
	"slices"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

func newSetCmd(f *factory.Factory) *cobra.Command {
	var (
		opts                 aicmd.ConfirmOpts
		file, section, label string
		noDeploy             bool
	)

	cmd := &cobra.Command{
		Use:   "set <apiId>",
		Short: "Replace the flows (rate limits and other policies) or analytics of an A2A proxy, then deploy it",
		Long: "Replace one section of an A2A proxy with the -f body: flows ({flows, flowExecution?}, the shape " +
			"'gctl ai a2a-proxy get <apiId> --section flows -o json' prints, or a list of flows) or analytics (the analytics object: logging, tracing, " +
			"sampling). Both are written on the management v2 API definition (PUT with If-Match; the rest of the " +
			"definition is sent back as read): AIM has no route for them. A body equal to the stored section makes no " +
			"PUT. A flows body without flowExecution keeps the stored one; plan flows are not set here ('gctl apim plan " +
			"update'). The plan is dangerous (confirm token) when the change adds, enables, removes, disables or " +
			"changes any policy step (an authz PEP included), or the selectors or condition of the flow that holds " +
			"an enabled step (as for a flows change in 'gctl ai apply'; a step that can send request data to another " +
			"host, run a script or set identity says so), changes the flow execution, turns analytics off, or makes " +
			"logging record headers or payloads. A new flow with no step stays a write. The proxy is deployed " +
			"afterwards only when it was DEPLOYED before the change (so no earlier pending change is published with " +
			"it), unless --no-deploy.",
		Example: `  gctl ai a2a-proxy set <apiId> --section flows -f flows.json --dry-run -o json
  gctl ai a2a-proxy set <apiId> --section analytics -f analytics.json --confirm <token>`,
		Args: kit.IDArgs("apiId"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]

			if !slices.Contains(kit.APIDefSections, section) {
				return clierr.Usage("invalid --section %q", clierr.Sanitize(section)).WithHint("allowed values are flows, analytics")
			}

			body, err := kit.ReadBody(f, file)
			if err != nil {
				return err
			}

			svc := f.AI()
			if _, _, err = readProxy(svc, id); err != nil {
				return err
			}

			sec, err := kit.APIDefSection(f, id, section)
			if err != nil {
				return err
			}

			return kit.RunAPIDefSet(f, c, opts, id, sec, body, kit.APIDefSet{Kind: "A2AProxy", NoDeploy: noDeploy,
				Deploy: func() (string, error) {
					if _, err := svc.DeployAPI(id, label); err != nil {
						return "", err
					}

					return awaitDeployed(svc, id)
				}})
		},
	}

	cmd.Flags().StringVar(&section, "section", "", "Section to replace: flows or analytics")
	cmd.Flags().StringVarP(&file, "file", "f", "", "Section body (JSON or YAML; - for stdin)")
	cmd.Flags().BoolVar(&noDeploy, "no-deploy", false, "Leave the change undeployed (NEED_REDEPLOY)")
	cmd.Flags().StringVar(&label, "label", "gctl ai a2a-proxy set", "Deployment label (at most 32 characters are kept)")
	cmdmeta.FlagEnum(cmd, "section", kit.APIDefSections...)
	kit.AddWriteFlags(cmd, &opts)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.SecurityRelevant(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma, cmdmeta.SurfaceManagement)

	return cmd
}
