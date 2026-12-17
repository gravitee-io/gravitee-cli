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

// Package model holds `gctl ai model` (wp4-llm): the models of the AIM
// providers, their task type and their negotiated price.
package model

import (
	"encoding/json"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

// NewModelCmd builds the group.
func NewModelCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("model", "Manage provider models and their prices", "models")
	aicmd.ROHelp(cmd, "Browse provider models", "")

	cmd.AddCommand(newListCmd(f), newGetCmd(f), newAddCmd(f), newRemoveCmd(f), newUpdateCmd(f), newPriceCmd(f))

	return cmd
}

func newListCmd(f *factory.Factory) *cobra.Command {
	var (
		opts     aicmd.PageOpts
		provider string
	)

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List models across providers, with their negotiated price when one is set",
		Long: "List the models of every provider. --provider filters on the client: every page is read and the " +
			"filtered set is returned as one page. INPUT/1M, OUTPUT/1M and CURRENCY show the negotiated price " +
			"(pricingOverride) and are empty when none is set.",
		Example: `  gctl ai model list
  gctl ai model list --provider 3f6c1d2e-0b9a-4c8d-9e7f-1a2b3c4d5e6f -o json`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			fetch := f.AI().ListModels
			if provider != "" {
				fetch = filtered(f, provider)
			}

			return kit.List(f, opts, fetch, []aicmd.Column{
				kit.Col("name", "name"), kit.Col("provider", "providerName"), kit.Col("task", "taskType"),
				kit.NestedCol("input/1m", "pricingOverride.inputPer1M"), kit.NestedCol("output/1m", "pricingOverride.outputPer1M"),
				kit.NestedCol("currency", "pricingOverride.currency"), kit.Col("id", "id"),
			})
		},
	}

	aicmd.AddPageFlags(cmd, &opts)
	cmd.Flags().StringVar(&provider, "provider", "", "Only the models of this provider id (filtered on the client)")
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// filtered reads every page and keeps one provider's models.
func filtered(f *factory.Factory, provider string) func(gamma.ListOpts) (gamma.Page, error) {
	return func(gamma.ListOpts) (gamma.Page, error) {
		all, err := f.AI().ListModels(gamma.ListOpts{All: true})
		if err != nil {
			return gamma.Page{}, err
		}

		kept := []json.RawMessage{}

		for _, raw := range all.Items {
			var m struct {
				ProviderID string `json:"providerId"`
			}

			if json.Unmarshal(raw, &m) == nil && m.ProviderID == provider {
				kept = append(kept, raw)
			}
		}

		return gamma.Page{Items: kept, Page: 1, PerPage: len(kept), TotalCount: len(kept), Truncated: all.Truncated}, nil
	}
}

func newGetCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "get <providerId> <modelId>",
		Short:   "Show a provider model",
		Example: `  gctl ai model get 3f6c1d2e-0b9a-4c8d-9e7f-1a2b3c4d5e6f 11111111-aaaa-4bbb-8ccc-000000000002`,
		Args:    kit.UUIDArgs("provider id", "model id"),
		RunE: func(_ *cobra.Command, args []string) error {
			raw, err := f.AI().GetModel(args[0], args[1])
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
