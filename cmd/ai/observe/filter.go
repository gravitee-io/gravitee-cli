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

package observe

import (
	"encoding/json"
	"slices"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/observe/leaf"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

var filterColumns = []aicmd.Column{
	leaf.Col("name", "name"),
	leaf.Col("label", "label"),
	leaf.Col("type", "type"),
	leaf.Col("operators", "operators"),
	leaf.Col("api types", "apiTypes"),
}

var valueColumns = []aicmd.Column{leaf.Col("value", "value"), leaf.Col("label", "label")}

// namedValueColumns are the columns of the values of several filters.
var namedValueColumns = append([]aicmd.Column{leaf.Col("filter", "filter")}, valueColumns...)

func newFilterListCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List observability filters",
		Long:    "List the filters (dimensions) that searches and analytics queries accept, with their operators.",
		Example: `  gctl ai observe filter list -o json`,
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			data, err := f.AI().FilterDefinitions()
			if err != nil {
				return err
			}

			return leaf.PrintItems(f, data, "data", filterColumns)
		},
	}

	return readLeaf(cmd, cmdmeta.SurfaceGamma)
}

func newFilterValuesCmd(f *factory.Factory) *cobra.Command {
	var (
		names []string
		page  aicmd.PageOpts
	)

	cmd := &cobra.Command{
		Use:   "values [<name>]",
		Short: "List the values of an observability filter",
		Long: "List the known values of one filter, or with --names of several (custom and additional metrics). " +
			"With several --names, each filter is read with its own request (the server answers only the first " +
			"name of a request) and fetched whole; every value carries its filter name, and --page is refused.",
		Example: `  gctl ai observe filter values AUTHZ_DECISION
  gctl ai observe filter values --names custom.actor,additional-metrics.keyword_sub_user`,
		Args: aicmd.MaximumArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := page.Validate(); err != nil {
				return err
			}

			if (len(args) == 1) == (len(names) > 0) {
				return clierr.Usage("pass one filter name, or --names, not both")
			}

			p := leaf.PageFlags(page)

			if len(args) == 1 {
				pg, err := f.AI().FilterValues(args[0], p)
				if err != nil {
					return err
				}

				return leaf.PrintPage(f, pg, valueColumns)
			}

			if names = dedupe(names); len(names) > 1 {
				return printSeveralFilterValues(f, names, page)
			}

			pg, err := f.AI().FilterValuesByName(names[0], p)
			if err != nil {
				return err
			}

			return leaf.PrintPage(f, pg, valueColumns)
		},
	}

	cmd.Flags().StringSliceVar(&names, "names", nil, "Several filter names (comma-separated)")
	aicmd.AddPageFlags(cmd, &page)

	return readLeaf(cmd, cmdmeta.SurfaceGamma)
}

func newFilterResolveCmd(f *factory.Factory) *cobra.Command {
	var file string

	cmd := &cobra.Command{
		Use:   "resolve",
		Short: "Resolve observability filter values",
		Long: "Resolve filter value ids (API, APPLICATION, PLAN …) to display labels (a read). The body is " +
			`{"entries":[{"filterName":"API","ids":["<apiId>"]}]}. ` +
			"The table has one row per id sent (LABEL - when the server has no label for it); JSON and YAML are the " +
			"server's answer. The server leaves out an unknown id or filter name: a warning on stderr counts them.",
		Example: `  gctl ai observe filter resolve -f labels.json -o json
  echo '{"entries":[{"filterName":"API","ids":["<apiId>"]}]}' | gctl ai observe filter resolve -f -`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			body, err := leaf.ReadBody(f, file)
			if err != nil {
				return err
			}

			sent, err := resolveEntries(body)
			if err != nil {
				return err
			}

			data, err := f.AI().ResolveFilters(body)
			if err != nil {
				return err
			}

			return printResolved(f, sent, data)
		},
	}

	leaf.FileFlag(cmd, &file, "Body file (JSON or YAML, - for stdin)")

	return postReadLeaf(cmd, cmdmeta.SurfaceGamma)
}

// printSeveralFilterValues reads each filter's values with its own request
// (GET …/filters/values?name= answers only the first name of a request and
// ignores the others, spike WP12-C5-1), fetching every page, and prints one
// list whose items carry their filter name.
func printSeveralFilterValues(f *factory.Factory, names []string, page aicmd.PageOpts) error {
	if page.Page != 1 {
		return clierr.Usage("--page applies to one filter name; several --names are each fetched whole")
	}

	var (
		items     []json.RawMessage
		total     int
		truncated bool
	)

	for _, name := range names {
		pg, err := f.AI().FilterValuesByName(name, gamma.ListOpts{PerPage: page.PerPage, All: true})
		if err != nil {
			return err
		}

		for _, raw := range pg.Items {
			var item map[string]any
			if json.Unmarshal(raw, &item) != nil || item == nil {
				item = map[string]any{"value": raw}
			}

			item["filter"] = name

			tagged, err := json.Marshal(item)
			if err != nil {
				return err
			}

			items = append(items, tagged)
		}

		total += max(pg.TotalCount, len(pg.Items))
		truncated = truncated || pg.Truncated
	}

	if items == nil {
		items = []json.RawMessage{}
	}

	return leaf.PrintPage(f, gamma.Page{Items: items, Page: 1, PerPage: len(items), TotalCount: total, Truncated: truncated}, namedValueColumns)
}

// dedupe keeps the first occurrence of each name, in order.
func dedupe(names []string) []string {
	out := make([]string, 0, len(names))

	for _, n := range names {
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}

	return out
}
