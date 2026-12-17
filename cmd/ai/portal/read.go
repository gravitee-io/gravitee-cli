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

package portal

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/printer"
)

func col(name, key string) aicmd.Column {
	return aicmd.Column{Name: name, Value: func(m map[string]any) string { return aicmd.Field(m, key) }}
}

// readLeaf marks a read leaf on the management surface. Server-supplied
// strings in the listed fields are untrusted (SEC-10).
func readLeaf(cmd *cobra.Command, untrusted ...string) *cobra.Command {
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	if len(untrusted) > 0 {
		cmdmeta.UntrustedOutputFields(cmd, untrusted...)
	}

	return cmd
}

func newListCmd(f *factory.Factory) *cobra.Command {
	opts := &aicmd.PageOpts{}

	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List developer portals",
		Example: "gctl ai portal list -o json",
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := opts.Validate(); err != nil {
				return err
			}

			page, err := f.AI().ListPortals(gamma.ListOpts{Page: opts.Page, PerPage: opts.PerPage, All: opts.All})
			if err != nil {
				return err
			}

			return aicmd.PrintList(f, aicmd.NewListEnvelope(page.Items, page.Page, page.PerPage, page.TotalCount, page.Truncated),
				[]aicmd.Column{col("ID", "id"), col("NAME", "name"), col("DEFAULT", "default"),
					col("PUBLISHED APIS", "publishedApisCount"), col("URL", "url")})
		},
	}

	aicmd.AddPageFlags(cmd, opts)

	return readLeaf(cmd, "name", "url")
}

func newGetCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "get <portalId>",
		Short:   "Show a developer portal",
		Example: "gctl ai portal get DEFAULT -o json",
		Args:    aicmd.ExactArgs("portalId"),
		RunE: func(_ *cobra.Command, args []string) error {
			body, err := f.AI().GetPortal(args[0])
			if err != nil {
				return err
			}

			return printObject(f, body)
		},
	}

	return readLeaf(cmd, "name", "url")
}

func newNavListCmd(f *factory.Factory) *cobra.Command {
	var area string

	cmd := &cobra.Command{
		Use:     "list <portalId>",
		Short:   "List portal navigation items",
		Example: "gctl ai portal nav list DEFAULT --area TOP_NAVBAR",
		Args:    aicmd.ExactArgs("portalId"),
		RunE: func(_ *cobra.Command, args []string) error {
			if area != "" && area != "TOP_NAVBAR" && area != "HOMEPAGE" {
				return clierr.Usage("--area must be TOP_NAVBAR or HOMEPAGE")
			}

			items, err := f.AI().ListPortalNav(args[0], area)
			if err != nil {
				return err
			}

			return printBare(f, items, []aicmd.Column{col("ID", "id"), col("TYPE", "type"), col("TITLE", "title"),
				col("AREA", "area"), col("PUBLISHED", "published"), col("VISIBILITY", "visibility"), col("PARENT", "parentId")})
		},
	}

	cmd.Flags().StringVar(&area, "area", "", "Only this area: TOP_NAVBAR or HOMEPAGE")
	cmdmeta.FlagEnum(cmd, "area", "TOP_NAVBAR", "HOMEPAGE")

	return readLeaf(cmd, "title", "url")
}

func newCategoryListCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List portal categories",
		Example: "gctl ai portal category list -o json",
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			items, err := f.AI().ListPortalCategories()
			if err != nil {
				return err
			}

			return printBare(f, items, []aicmd.Column{col("ID", "id"), col("TITLE", "title"), col("VISIBLE", "visible")})
		},
	}

	return readLeaf(cmd, "title")
}

func newFormListCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List subscription forms",
		Example: "gctl ai portal subscription-form list -o json",
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			items, err := f.AI().ListSubscriptionForms()
			if err != nil {
				return err
			}

			return printBare(f, items, []aicmd.Column{col("ID", "id"), col("NAME", "name"), col("ENABLED", "enabled"),
				{Name: "APIS", Value: func(m map[string]any) string { return countOf(m["apiIds"]) }}})
		},
	}

	return readLeaf(cmd, "name", "gmdContent")
}

func countOf(v any) string {
	list, _ := v.([]any)

	return fmt.Sprint(len(list))
}

func newFormGetCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "get <id>",
		Short:   "Show a subscription form",
		Example: "gctl ai portal subscription-form get 550e8400-e29b-41d4-a716-446655440000 -o yaml",
		Args:    aicmd.ExactArgs("id"),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := client.ValidateUUID(args[0]); err != nil {
				return clierr.Usage("the subscription form id must be a UUID")
			}

			body, err := f.AI().GetSubscriptionForm(args[0])
			if err != nil {
				return err
			}

			return printObject(f, body)
		},
	}

	return readLeaf(cmd, "name", "gmdContent")
}

func newFormTemplateCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "template",
		Short:   "Show the subscription form template",
		Example: "gctl ai portal subscription-form template -o json",
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			body, err := f.AI().SubscriptionFormTemplate()
			if err != nil {
				return err
			}

			return printObject(f, body)
		},
	}

	return readLeaf(cmd, "gmdContent")
}

// printBare prints an unpaged array as the standard list envelope.
func printBare(f *factory.Factory, items []json.RawMessage, cols []aicmd.Column) error {
	return aicmd.PrintList(f, aicmd.NewListEnvelope(items, 1, max(len(items), 1), len(items), false), cols)
}

// printObject prints one redacted object: the document for json/yaml, its
// id for -o id, otherwise one sanitised "key: value" line per field.
func printObject(f *factory.Factory, body []byte) error {
	var m map[string]any

	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()

	if err := dec.Decode(&m); err != nil {
		return clierr.New(clierr.CodeError, "failed to parse the server response")
	}

	p := aicmd.NewPrinter(f)

	switch p.Format() {
	case printer.FormatJSON, printer.FormatYAML:
		return p.Value(m)
	case printer.FormatID:
		id := aicmd.Field(m, "id")
		if id == "" || f.Quiet || client.ValidatePrintableID(id) != nil {
			return nil
		}

		_, err := f.IOStreams.Out.Write([]byte(id + "\n"))

		return err
	}

	if f.Quiet {
		return nil
	}

	_, err := f.IOStreams.Out.Write([]byte(objectLines(m)))

	return err
}

func objectLines(m map[string]any) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	var b strings.Builder

	for _, k := range keys {
		v := m[k]

		switch t := v.(type) {
		case []any:
			v = fmt.Sprintf("(%d items)", len(t))
		case map[string]any:
			v = fmt.Sprintf("(%d fields)", len(t))
		case nil:
			v = ""
		}

		val := aicmd.Cell(fmt.Sprint(v))
		if strings.Contains(fmt.Sprint(v), "\n") {
			val = aicmd.Cell(strings.ReplaceAll(fmt.Sprint(v), "\n", " "))
		}

		fmt.Fprintf(&b, "%s: %s\n", aicmd.Cell(k), val)
	}

	return b.String()
}
