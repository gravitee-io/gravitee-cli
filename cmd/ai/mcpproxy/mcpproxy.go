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

// Package mcpproxy holds `gctl ai mcp-proxy`: MCP proxies in PROXY and
// STUDIO mode (a studio is read, deployed and deleted here; it is created
// and composed with `gctl ai mcp-studio`).
package mcpproxy

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/mcpcli"
)

// NewMCPProxyCmd builds the group.
func NewMCPProxyCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("mcp-proxy", "Manage MCP proxies", "mcp-proxies", "mcpp")
	aicmd.ROHelp(cmd, "Browse MCP proxies", "")

	cmd.AddCommand(
		newListCmd(f), newGetCmd(f), newDeployCmd(f), newDeleteCmd(f), newStatsCmd(f),
		newUnavailableToolsCmd(f), newFgaGroup(f), newFilterToolsListGroup(f),
		newCreateCmd(f), newImportCmd(f), newReimportCmd(f), newExportCmd(f), newDuplicateCmd(f),
		newSetConnectionCmd(f), newSetCmd(f), newHumanApprovalGroup(f),
	)

	return cmd
}

var modes = map[string]string{"proxy": "PROXY", "studio": "STUDIO"}

func newListCmd(f *factory.Factory) *cobra.Command {
	var (
		page aicmd.PageOpts
		mode string
	)

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List MCP proxies",
		Long: "List MCP proxies in PROXY and STUDIO mode. The CLI page is 1-based (the server's is 0-based). " +
			"--mode filters on the client: gctl fetches every page, keeps the proxies of that mode and then applies " +
			"--page and --per-page (or --all) to what it kept.",
		Example: `  gctl ai mcp-proxy list
  gctl ai mcp-proxy list --mode studio -o json
  gctl ai mcp-proxy list --all -o id`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := page.Validate(); err != nil {
				return err
			}

			want := ""
			if mode != "" {
				m, ok := modes[strings.ToLower(mode)]
				if !ok {
					return clierr.Usage("invalid --mode %q", clierr.Sanitize(mode)).WithHint("allowed values are proxy, studio")
				}

				want = m
			}

			opts := gamma.ListOpts{Page: page.Page, PerPage: page.PerPage, All: page.All || want != ""}

			res, err := f.AI().ListMCPProxies(opts)
			if err != nil {
				return err
			}

			if want != "" {
				kept := []json.RawMessage{}

				for _, raw := range res.Items {
					if mcpcli.Str(mcpcli.Object(raw), "mode") == want {
						kept = append(kept, raw)
					}
				}

				res = pageOf(kept, page, res.Truncated)
			}

			env := aicmd.NewListEnvelope(res.Items, res.Page, res.PerPage, res.TotalCount, res.Truncated)

			return aicmd.PrintList(f, env, []aicmd.Column{
				{Name: "name", Value: func(m map[string]any) string { return aicmd.Field(m, "name") }},
				{Name: "mode", Value: func(m map[string]any) string { return aicmd.Field(m, "mode") }},
				{Name: "status", Value: func(m map[string]any) string { return aicmd.Field(m, "status") }},
				{Name: "context-path", Value: func(m map[string]any) string { return aicmd.Field(m, "contextPath") }},
				{Name: "id", Value: func(m map[string]any) string { return aicmd.Field(m, "id") }},
			})
		},
	}

	aicmd.AddPageFlags(cmd, &page)
	cmd.Flags().StringVar(&mode, "mode", "", "Keep only proxies of this mode: proxy or studio")
	cmdmeta.FlagEnum(cmd, "mode", "proxy", "studio")
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// pageOf pages a client-side filtered list with the CLI's --page and
// --per-page (every item with --all).
func pageOf(items []json.RawMessage, page aicmd.PageOpts, truncated bool) gamma.Page {
	if page.All {
		return gamma.Page{Items: items, Page: 1, PerPage: max(len(items), 1), TotalCount: len(items), Truncated: truncated}
	}

	from := min((page.Page-1)*page.PerPage, len(items))
	to := min(from+page.PerPage, len(items))

	return gamma.Page{Items: items[from:to], Page: page.Page, PerPage: page.PerPage, TotalCount: len(items), Truncated: truncated}
}

var proxyRows = []mcpcli.Row{
	{Label: "NAME", Path: []string{"name"}},
	{Label: "ID", Path: []string{"id"}},
	{Label: "MODE", Path: []string{"mode"}},
	{Label: "STATUS", Path: []string{"status"}},
	{Label: "CONTEXT-PATH", Path: []string{"contextPath"}},
	{Label: "MCP-URL", Path: []string{"mcpUrl"}},
	{Label: "SERVER-URL", Path: []string{"serverUrl"}},
	{Label: "FGA", Path: []string{"fgaEnabled"}},
	{Label: "FILTER-TOOLS-LIST", Path: []string{"filterToolsList"}},
	{Label: "PROTOCOL-VERSION", Path: []string{"protocolVersion"}},
}

func newGetCmd(f *factory.Factory) *cobra.Command {
	var section string

	cmd := &cobra.Command{
		Use:   "get <apiId>",
		Short: "Show an MCP proxy, or one section of it (secrets redacted)",
		Long: "Show an MCP proxy. The server returns upstream credentials in clear; gctl always masks them " +
			"(there is no flag to show them). --section flows or analytics shows that section of the management v2 " +
			"API definition, in the shape 'set --section' takes.",
		Example: `  gctl ai mcp-proxy get 2f1c0e5a-0000-4000-8000-000000000001
  gctl ai mcp-proxy get 2f1c0e5a-0000-4000-8000-000000000001 -o json
  gctl ai mcp-proxy get 2f1c0e5a-0000-4000-8000-000000000001 --section flows -o json`,
		Args: aicmd.ExactArgs("apiId"),
		RunE: func(_ *cobra.Command, args []string) error {
			if section != "" {
				return printAPIDefSection(f, args[0], section)
			}

			data, err := f.AI().GetMCPProxy(args[0])
			if err != nil {
				return err
			}

			return mcpcli.PrintObject(f, data, proxyRows)
		},
	}

	cmd.Flags().StringVar(&section, "section", "", "Show one section instead of the proxy: flows or analytics")
	cmdmeta.FlagEnum(cmd, "section", kit.APIDefSections...)
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma, cmdmeta.SurfaceManagement)

	return cmd
}

func newStatsCmd(f *factory.Factory) *cobra.Command {
	var w aicmd.Window

	cmd := &cobra.Command{
		Use:   "stats <apiId>",
		Short: "Show request counts for an MCP proxy",
		Long: "Show the request count and the status ranges of an MCP proxy over a time window, from management v2 " +
			"analytics. The AIM stats route is never used: it is a short rolling window that under-counts.",
		Example: `  gctl ai mcp-proxy stats 2f1c0e5a-0000-4000-8000-000000000001 --since 7d
  gctl ai mcp-proxy stats 2f1c0e5a-0000-4000-8000-000000000001 --from 2026-12-01T00:00:00Z --to 2026-12-02T00:00:00Z -o json`,
		Args: aicmd.ExactArgs("apiId"),
		RunE: func(_ *cobra.Command, args []string) error {
			from, to, err := w.Resolve(time.Now())
			if err != nil {
				return err
			}

			count, err := f.AI().RequestsCount(args[0], from, to)
			if err != nil {
				return err
			}

			ranges, err := f.AI().StatusRanges(args[0], from, to)
			if err != nil {
				return err
			}

			out, err := aicmd.NewProxyStats(args[0], from, to, count, ranges)
			if err != nil {
				return err
			}

			return mcpcli.PrintDocument(f, out)
		},
	}

	aicmd.AddWindowFlags(cmd, &w)
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	return cmd
}

func newUnavailableToolsCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "unavailable-tools <apiId>",
		Short:   "List studio tools whose catalog source is gone",
		Example: `  gctl ai mcp-proxy unavailable-tools 2f1c0e5a-0000-4000-8000-000000000001 -o json`,
		Args:    aicmd.ExactArgs("apiId"),
		RunE: func(_ *cobra.Command, args []string) error {
			data, err := f.AI().MCPStudioUnavailableItems(args[0])
			if err != nil {
				return err
			}

			var body struct {
				Items []json.RawMessage `json:"items"`
			}

			if err := json.Unmarshal(data, &body); err != nil {
				return clierr.New(clierr.CodeError, "failed to parse the server response")
			}

			env := aicmd.NewListEnvelope(body.Items, 1, max(len(body.Items), 1), len(body.Items), false)

			return aicmd.PrintList(f, env, []aicmd.Column{
				{Name: "name", Value: func(m map[string]any) string { return aicmd.Field(m, "name") }},
				{Name: "kind", Value: func(m map[string]any) string { return aicmd.Field(m, "kind") }},
				{Name: "id", Value: func(m map[string]any) string { return aicmd.Field(m, "id") }},
			})
		},
	}

	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)
	cmdmeta.UntrustedOutputFields(cmd, "name")

	return cmd
}

func newExportCmd(f *factory.Factory) *cobra.Command {
	var (
		out   string
		force bool
	)

	cmd := &cobra.Command{
		Use:   "export <apiId>",
		Short: "Export an MCP proxy (secrets redacted)",
		Long: "Export an MCP proxy definition in the format 'mcp-proxy import' reads. Upstream credentials are " +
			"masked: put them back in the file before importing it. Not available in gctl-ro: an export can carry " +
			"upstream credentials, and redaction would be its only guard.",
		Example: `  gctl ai mcp-proxy export 2f1c0e5a-0000-4000-8000-000000000001 -o json
  gctl ai mcp-proxy export 2f1c0e5a-0000-4000-8000-000000000001 --out proxy.json`,
		Args: aicmd.ExactArgs("apiId"),
		RunE: func(_ *cobra.Command, args []string) error {
			data, err := f.AI().ExportMCPProxy(args[0])
			if err != nil {
				return err
			}

			return writeExport(f, data, out, force)
		},
	}

	cmd.Flags().StringVar(&out, "out", "", "Write the export to this file (mode 0600) instead of stdout")
	cmd.Flags().BoolVar(&force, "force", false, "Overwrite --out when it exists")
	cmdmeta.MarkRead(cmd)
	cmdmeta.ExcludeFromRO(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// writeExport prints a redacted export or writes it to a new 0600 file.
func writeExport(f *factory.Factory, data []byte, out string, force bool) error {
	if out == "" {
		return mcpcli.PrintDocument(f, json.RawMessage(data))
	}

	return mcpcli.WriteFile(f, out, data, force)
}

func newHumanApprovalGroup(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("human-approval", "Manage human approval on an MCP proxy")
	aicmd.ROHelp(cmd, "Show human approval on an MCP proxy", "")

	get := &cobra.Command{
		Use:     "get <apiId>",
		Short:   "Show whether human approval is on for an MCP proxy",
		Example: `  gctl ai mcp-proxy human-approval get 2f1c0e5a-0000-4000-8000-000000000001 -o json`,
		Args:    aicmd.ExactArgs("apiId"),
		RunE: func(_ *cobra.Command, args []string) error {
			data, err := f.AI().GetMCPProxyHumanApproval(args[0])
			if err != nil {
				return err
			}

			return mcpcli.PrintObject(f, data, []mcpcli.Row{
				{Label: "ENABLED", Path: []string{"enabled"}},
				{Label: "MANAGED-BY-AUTOMATION", Path: []string{"managedByAutomation"}},
			})
		},
	}

	cmdmeta.MarkRead(get)
	cmdmeta.Surfaces(get, cmdmeta.SurfaceGamma)

	cmd.AddCommand(get, newHumanApprovalSetCmd(f, true), newHumanApprovalSetCmd(f, false))

	return cmd
}

// printAPIDefSection prints one section of the management v2 definition
// of an MCP proxy (it must exist as one: exit 5 otherwise).
func printAPIDefSection(f *factory.Factory, id, section string) error {
	if !slices.Contains(kit.APIDefSections, section) {
		return clierr.Usage("unknown --section %q", clierr.Sanitize(section)).WithHint("allowed values are flows, analytics")
	}

	if _, err := f.AI().GetMCPProxy(id); err != nil {
		return err
	}

	v, err := kit.APIDefRead(f, id, section)
	if err != nil {
		return err
	}

	return kit.PrintValue(f, v)
}
