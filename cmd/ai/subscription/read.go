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

package subscription

import (
	"encoding/json"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

func newListCmd(f *factory.Factory) *cobra.Command {
	var (
		apiID, status string
		page          aicmd.PageOpts
	)

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the subscriptions of an AI proxy",
		Long: "List the subscriptions of an LLM, MCP or A2A proxy, optionally in one status. With no --status the " +
			"server lists only the PENDING, ACCEPTED and PAUSED subscriptions; name CLOSED or REJECTED to list the " +
			"ended ones. API keys are never listed.",
		Example: `  gctl ai subscription list --api ` + exampleAPI + `
  gctl ai subscription list --api ` + exampleAPI + ` --status ACCEPTED --all -o json`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := page.Validate(); err != nil {
				return err
			}

			want, err := statusFlag(status)
			if err != nil {
				return err
			}

			t, err := resolve(f, apiID)
			if err != nil {
				return err
			}

			p, err := f.AI().ListProxySubscriptions(t, apiID, gamma.ListOpts{Page: page.Page, PerPage: page.PerPage, All: page.All}, want)
			if err != nil {
				return err
			}

			return aicmd.PrintList(f, aicmd.NewListEnvelope(p.Items, p.Page, p.PerPage, p.TotalCount, p.Truncated), columns)
		},
	}

	cmd.Flags().StringVar(&apiID, "api", "", "The API id of the LLM, MCP or A2A proxy (required)")
	addStatusFlag(cmd, &status, "Keep subscriptions in this status")
	aicmd.AddPageFlags(cmd, &page)
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement, cmdmeta.SurfaceGamma)
	cmdmeta.UntrustedOutputFields(cmd, "applicationName", "applicationOwnerName", "subscribedByName")

	return cmd
}

func newGetCmd(f *factory.Factory) *cobra.Command {
	var apiID string

	cmd := &cobra.Command{
		Use:   "get <subId>",
		Short: "Show a subscription of an AI proxy",
		Long: "Show one subscription of an LLM, MCP or A2A proxy. Its API keys are listed with the key value masked " +
			"(their ids are not). metadata is read from the management v2 route (the AIM detail has none), with its " +
			"keys shown and its values masked (they often hold credentials); it is left out when that route cannot " +
			"be read.",
		Example: "  gctl ai subscription get --api " + exampleAPI + " " + exampleSub + " -o json",
		Args:    aicmd.ExactArgs("subId"),
		RunE: func(_ *cobra.Command, args []string) error {
			s, err := loadSub(f, apiID, args[0])
			if err != nil {
				return err
			}

			if md, err := v2Metadata(f, apiID, s.id); err == nil {
				s.m["metadata"] = cmdutil.MaskMetadata(md, f.ShowSecrets)

				raw, err := json.Marshal(s.m)
				if err != nil {
					return err
				}

				return aiop.PrintObject(f, raw)
			}

			return aiop.PrintObject(f, s.raw)
		},
	}

	cmd.Flags().StringVar(&apiID, "api", "", "The API id of the LLM, MCP or A2A proxy (required)")
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement, cmdmeta.SurfaceGamma)
	cmdmeta.UntrustedOutputFields(cmd, "applicationName", "applicationOwnerName", "subscribedByName")

	return cmd
}
