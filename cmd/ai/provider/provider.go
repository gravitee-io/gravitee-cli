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

// Package provider holds `gctl ai provider` (wp4-llm): the AIM model
// providers, their connection, their declared models and their credential
// (an auth profile).
package provider

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// NewProviderCmd builds the group.
func NewProviderCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("provider", "Manage LLM providers (connections, models, credentials)", "providers")
	aicmd.ROHelp(cmd, "Browse LLM providers", "")

	cmd.AddCommand(
		newListCmd(f), newGetCmd(f), newServicesCmd(f),
		newCreateCmd(f), newUpdateCmd(f), newDeleteCmd(f), newTestCmd(f), newRotateKeyCmd(f),
	)

	return cmd
}

func newListCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.PageOpts

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List LLM providers",
		Example: `  gctl ai provider list
  gctl ai provider list --all -o json`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return kit.List(f, opts, f.AI().ListProviders, []aicmd.Column{
				kit.Col("name", "name"), kit.Col("slug", "slug"), kit.NestedCol("type", "connection.type"),
				kit.Col("visibility", "visibility"), kit.LenCol("models", "models"), kit.Col("id", "id"),
			})
		},
	}

	aicmd.AddPageFlags(cmd, &opts)
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func newGetCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "get <id>",
		Short:   "Show an LLM provider (header values are never returned; secrets redacted)",
		Example: `  gctl ai provider get 3f6c1d2e-0b9a-4c8d-9e7f-1a2b3c4d5e6f -o yaml`,
		Args:    kit.UUIDArgs("provider id"),
		RunE: func(_ *cobra.Command, args []string) error {
			raw, err := f.AI().GetProvider(args[0])
			if err != nil {
				return err
			}

			return kit.PrintDoc(f, raw)
		},
	}

	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func newServicesCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "services",
		Short:   "List the provider services and the credential strategies each connection type accepts",
		Example: `  gctl ai provider services -o json`,
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			raw, err := f.AI().ProviderServices()
			if err != nil {
				return err
			}

			return kit.PrintDoc(f, raw)
		},
	}

	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}
