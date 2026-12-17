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

package api

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/automation"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

func newGetCmd(f *factory.Factory) *cobra.Command {
	var name, hrid string

	cmd := &cobra.Command{
		Use:   "get (<apiId> | --name <name> | --hrid <hrid>)",
		Short: "Get API details",
		Long: `Get an API by id, by context path (an argument starting with /), by exact name
(--name; exit 5 when no API has it, exit 6 when several do, with their ids), or
by the hrid of an API managed by 'gctl ai apply' (--hrid, read through the
Automation API).`,
		Example: `  gctl apim api get /my/api
  gctl apim api get --name weather -o json
  gctl apim api get --hrid weather`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			apiID, err := getTarget(f, cmd, args, name, hrid)
			if err != nil {
				return err
			}

			return runGet(f, apiID)
		},
	}

	cmd.Flags().StringVar(&name, "name", "", "Find the API by its exact name")
	cmd.Flags().StringVar(&hrid, "hrid", "", "Find an API managed by 'gctl ai apply' by its hrid")

	return cmd
}

// getTarget resolves exactly one of the argument, --name and --hrid.
func getTarget(f *factory.Factory, cmd *cobra.Command, args []string, name, hrid string) (string, error) {
	given := 0
	if len(args) == 1 {
		given++
	}

	for _, n := range []string{"name", "hrid"} {
		if cmd.Flags().Changed(n) {
			given++
		}
	}

	if given != 1 {
		return "", usageErr("give exactly one of <apiId>, --name or --hrid")
	}

	switch {
	case cmd.Flags().Changed("name"):
		return apiByName(f, name)
	case cmd.Flags().Changed("hrid"):
		return apiByHrid(f, hrid)
	}

	if err := cmdutil.RequireNonEmpty("apiId", args[0]); err != nil {
		return "", err
	}

	return f.APIM().ResolveAPI(args[0])
}

// apiByName searches the APIs and keeps the exact (case-sensitive) name
// matches.
func apiByName(f *factory.Factory, name string) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", usageErr("--name must not be empty")
	}

	items, err := apim.FetchAllPages(func(page int) (*apim.PaginatedResponse, error) {
		return f.APIM().ListAPIs(apim.ListAPIsParams{Query: name, Page: page, PerPage: 100})
	})
	if err != nil {
		return "", err
	}

	var ids []string

	for _, it := range items {
		var m struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}

		if json.Unmarshal(it, &m) == nil && m.Name == name && m.ID != "" {
			ids = append(ids, m.ID)
		}
	}

	switch len(ids) {
	case 0:
		return "", clierr.NotFound("no API is named %q", clierr.Sanitize(name)).
			WithHint("list the APIs with 'gctl apim api list --query <text>'")
	case 1:
		return ids[0], nil
	default:
		return "", clierr.Conflict("%d APIs are named %q", len(ids), clierr.Sanitize(name)).
			WithHint("get one by id: the ids are in error.details.ids, or list them with 'gctl apim api list --query <text>'").
			WithDetails(map[string]any{"ids": ids})
	}
}

// apiByHrid reads the Automation state of an apply-managed API for its id.
func apiByHrid(f *factory.Factory, hrid string) (string, error) {
	if !automation.ValidHrid(hrid) {
		return "", usageErr("invalid --hrid %q", clierr.Sanitize(hrid))
	}

	ac := f.Automation()
	if ac == nil {
		return "", clierr.Unsupported("the Automation API is not available in this context")
	}

	data, err := ac.Get(automation.Ref{Kind: automation.KindByName("ApiV4Definition"), Hrid: hrid})
	if err != nil {
		if clierr.Classify(err).Code == clierr.CodeNotFound {
			return "", clierr.NotFound("no API managed by 'gctl ai apply' has hrid %q", hrid).
				WithHint("an API made in the console or with 'gctl apim api create' has no hrid: use its id or --name")
		}

		return "", err
	}

	var state struct {
		ID string `json:"id"`
	}

	if json.Unmarshal(data, &state) != nil || state.ID == "" {
		return "", clierr.NotFound("the Automation state of hrid %q carries no API id", hrid)
	}

	return state.ID, nil
}

func runGet(f *factory.Factory, apiID string) error {
	data, err := f.APIM().GetAPI(apiID)
	if err != nil {
		return err
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if f.OutputFormat != printer.FormatTable {
		return p.PrintDetail(data)
	}

	return printAPIDetail(p, data)
}

func printAPIDetail(p *printer.Printer, data []byte) error {
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return fmt.Errorf("failed to parse response: %w", err)
	}

	fields := []struct {
		label string
		key   string
	}{
		{"Name", "name"},
		{"ID", "id"},
		{"Status", "state"},
		{"Definition", "definitionVersion"},
		{"Type", "type"},
		{"Visibility", "visibility"},
		{"Lifecycle", "lifecycleState"},
		{"Updated", "updatedAt"},
	}

	for _, field := range fields {
		if v, ok := m[field.key]; ok && v != nil {
			p.PrintMessage("%-16s%v", field.label+":", v)
		}
	}

	return nil
}
