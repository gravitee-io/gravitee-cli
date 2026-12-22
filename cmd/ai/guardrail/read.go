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

package guardrail

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

const (
	exampleID  = "9c56c63c-5650-57ea-b2f4-ef7c21f455d3"
	exampleDep = "18bbff39-22a3-548f-898f-aca05cdac80b"
	// exampleUnref is a guardrail no API references (undeploy's example).
	exampleUnref = "4f1d2e3c-6b7a-5c8d-9e0f-a1b2c3d4e5f6"
)

var columns = []aicmd.Column{
	aiop.Col("ID", "id"), aiop.Col("NAME", "name"), aiop.Col("PHASE", "phase"), aiop.Col("STATE", "lifecycleState"),
	{Name: "API TYPES", Value: func(m map[string]any) string { return joinList(m["apiTypes"]) }},
	aiop.Col("POLICIES", "guardrailPolicyCount"),
}

func joinList(v any) string {
	list, _ := v.([]any)
	out := ""

	for i, it := range list {
		if s, ok := it.(string); ok {
			if i > 0 {
				out += ","
			}

			out += s
		}
	}

	return out
}

func readLeaf(cmd *cobra.Command) *cobra.Command {
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)
	cmdmeta.UntrustedOutputFields(cmd, "name", "description")

	return cmd
}

func newListCmd(f *factory.Factory) *cobra.Command {
	var page aicmd.PageOpts

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List guardrails",
		Long:  "List the guardrails of the environment with their phase, API types and lifecycle state.",
		Example: `  gctl ai guardrail list
  gctl ai guardrail list --all -o json`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := page.Validate(); err != nil {
				return err
			}

			p, err := f.AI().ListGuardrails(gamma.ListOpts{Page: page.Page, PerPage: page.PerPage, All: page.All})
			if err != nil {
				return err
			}

			return aicmd.PrintList(f, aicmd.NewListEnvelope(p.Items, p.Page, p.PerPage, p.TotalCount, p.Truncated), columns)
		},
	}

	aicmd.AddPageFlags(cmd, &page)

	return readLeaf(cmd)
}

func newGetCmd(f *factory.Factory) *cobra.Command {
	return readLeaf(&cobra.Command{
		Use:     "get <id>",
		Short:   "Show a guardrail",
		Long:    "Show a guardrail with its policies and resources (secret configuration values are masked).",
		Example: "  gctl ai guardrail get " + exampleID + " -o json",
		Args:    aicmd.ExactArgs("id"),
		RunE: func(_ *cobra.Command, args []string) error {
			data, err := f.AI().GetGuardrail(args[0])
			if err != nil {
				return err
			}

			return aiop.PrintObject(f, data)
		},
	})
}

func newAPIsCmd(f *factory.Factory) *cobra.Command {
	return readLeaf(&cobra.Command{
		Use:     "apis <id>",
		Short:   "List the APIs a guardrail reaches",
		Long:    "List every API that references the guardrail (the APIs its deployment reaches).",
		Example: "  gctl ai guardrail apis " + exampleID,
		Args:    aicmd.ExactArgs("id"),
		RunE: func(_ *cobra.Command, args []string) error {
			p, err := f.AI().GuardrailAPIs(args[0])
			if err != nil {
				return err
			}

			return aiop.PrintList(f, p.Items, p.TotalCount, p.Truncated, []aicmd.Column{aiop.Col("ID", "id"), aiop.Col("NAME", "name")})
		},
	})
}

func newDeploymentsCmd(f *factory.Factory) *cobra.Command {
	var (
		depID string
		page  aicmd.PageOpts
	)

	cmd := &cobra.Command{
		Use:   "deployments <id>",
		Short: "List the deployments of a guardrail",
		Long:  "List the deployments of a guardrail, or show one with --deployment (its deployed policies and resources).",
		Example: "  gctl ai guardrail deployments " + exampleID + `
  gctl ai guardrail deployments ` + exampleID + " --deployment " + exampleDep + " -o json",
		Args: aicmd.ExactArgs("id"),
		RunE: func(_ *cobra.Command, args []string) error {
			if depID != "" {
				data, err := f.AI().GuardrailDeployment(args[0], depID)
				if err != nil {
					return err
				}

				return aiop.PrintObject(f, data)
			}

			if err := page.Validate(); err != nil {
				return err
			}

			p, err := f.AI().GuardrailDeployments(args[0], gamma.ListOpts{Page: page.Page, PerPage: page.PerPage, All: page.All})
			if err != nil {
				return err
			}

			return aicmd.PrintList(f, aicmd.NewListEnvelope(p.Items, p.Page, p.PerPage, p.TotalCount, p.Truncated), []aicmd.Column{
				aiop.Col("ID", "id"), aiop.Col("LABEL", "label"), aiop.Col("DEPLOYED", "deployedAt"), aiop.Col("BY", "deployedBy.displayName"),
			})
		},
	}

	cmd.Flags().StringVar(&depID, "deployment", "", "Show this deployment")
	aicmd.AddPageFlags(cmd, &page)

	return readLeaf(cmd)
}
