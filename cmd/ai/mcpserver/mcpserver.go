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

// Package mcpserver holds `gctl ai mcp-server` (WP3): catalog MCP servers and
// their tools, prompts and resources.
package mcpserver

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/mcpcli"
)

// NewMCPServerCmd builds the group.
func NewMCPServerCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("mcp-server", "Manage catalog MCP servers", "mcp-servers")
	aicmd.ROHelp(cmd, "Browse catalog MCP servers", "")

	cmd.AddCommand(
		newListCmd(f), newGetCmd(f),
		newChildListCmd(f, gamma.MCPTools), newChildListCmd(f, gamma.MCPPrompts), newChildListCmd(f, gamma.MCPResources),
		newCreateCmd(f), newImportCmd(f), newTestConnectionCmd(f), newResyncCmd(f), newUpdateCmd(f), newDeleteCmd(f),
		newExportCmd(f), newImportEntryCmd(f),
		newChildGroup(f, gamma.MCPTools), newChildGroup(f, gamma.MCPPrompts), newChildGroup(f, gamma.MCPResources),
	)

	return cmd
}

func aim(segs ...string) string { return mcpcli.Path(mcpcli.AIM, segs...) }

func newListCmd(f *factory.Factory) *cobra.Command {
	var page aicmd.PageOpts

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List catalog MCP servers",
		Example: `  gctl ai mcp-server list
  gctl ai mcp-server list --all -o json`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := page.Validate(); err != nil {
				return err
			}

			res, err := f.AI().ListMCPServers(gamma.ListOpts{Page: page.Page, PerPage: page.PerPage, All: page.All})
			if err != nil {
				return err
			}

			return aicmd.PrintList(f, aicmd.NewListEnvelope(res.Items, res.Page, res.PerPage, res.TotalCount, res.Truncated), []aicmd.Column{
				{Name: "name", Value: func(m map[string]any) string { return mcpcli.Str(m, "definition", "serverInfo", "name") }},
				{Name: "entity-id", Value: func(m map[string]any) string { return aicmd.Field(m, "entityId") }},
				{Name: "source", Value: func(m map[string]any) string { return aicmd.Field(m, "sourceKind") }},
				{Name: "id", Value: func(m map[string]any) string { return aicmd.Field(m, "id") }},
			})
		},
	}

	aicmd.AddPageFlags(cmd, &page)
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

var serverRows = []mcpcli.Row{
	{Label: "NAME", Path: []string{"definition", "serverInfo", "name"}},
	{Label: "ID", Path: []string{"id"}},
	{Label: "ENTITY-ID", Path: []string{"entityId"}},
	{Label: "SOURCE-ID", Path: []string{"sourceId"}},
	{Label: "SOURCE-KIND", Path: []string{"sourceKind"}},
	{Label: "ORIGIN", Path: []string{"origin"}},
	{Label: "ENDPOINT", Path: []string{"extensions", "endpoint"}},
	{Label: "TRANSPORT", Path: []string{"extensions", "transport"}},
	{Label: "AUTH-TYPE", Path: []string{"extensions", "authType"}},
	{Label: "PROTOCOL-VERSION", Path: []string{"definition", "protocolVersion"}},
}

func newGetCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "get <id>",
		Short:   "Show a catalog MCP server (secrets redacted)",
		Example: `  gctl ai mcp-server get 7b2f467a-0000-4000-8000-000000000001 -o json`,
		Args:    aicmd.ExactArgs("id"),
		RunE: func(_ *cobra.Command, args []string) error {
			data, err := f.AI().GetMCPServer(args[0])
			if err != nil {
				return err
			}

			return mcpcli.PrintObject(f, data, serverRows)
		},
	}

	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// childInfo describes one child collection for help and output.
type childInfo struct {
	singular, plural string
	nameKey          string
}

var children = map[gamma.MCPChildKind]childInfo{
	gamma.MCPTools:     {singular: "tool", plural: "tools", nameKey: "name"},
	gamma.MCPPrompts:   {singular: "prompt", plural: "prompts", nameKey: "name"},
	gamma.MCPResources: {singular: "resource", plural: "resources", nameKey: "uri"},
}

func newChildListCmd(f *factory.Factory, kind gamma.MCPChildKind) *cobra.Command {
	var page aicmd.PageOpts

	ci := children[kind]

	cmd := &cobra.Command{
		Use:     ci.plural + " <id>",
		Short:   "List the " + ci.plural + " of a catalog MCP server",
		Long:    childListLong(kind),
		Example: fmt.Sprintf("  gctl ai mcp-server %s 7b2f467a-0000-4000-8000-000000000001 --all -o json", ci.plural),
		Args:    aicmd.ExactArgs("id"),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := page.Validate(); err != nil {
				return err
			}

			// AIM lists the children of a server that does not exist as an
			// empty page (spike WP3-COMPL-11): read the server first.
			if err := requireServer(f, args[0]); err != nil {
				return err
			}

			res, err := f.AI().ListMCPServerChildren(args[0], kind, gamma.ListOpts{Page: page.Page, PerPage: page.PerPage, All: page.All})
			if err != nil {
				return err
			}

			if kind == gamma.MCPTools && res.TotalCount == 0 && len(res.Items) == 0 {
				aicmd.NewPrinter(f).Hint("%s", apiToolsHint)
			}

			return aicmd.PrintList(f, aicmd.NewListEnvelope(res.Items, res.Page, res.PerPage, res.TotalCount, res.Truncated), []aicmd.Column{
				{Name: "name", Value: func(m map[string]any) string { return mcpcli.Str(m, "definition", "name") }},
				{Name: "entity-id", Value: func(m map[string]any) string { return aicmd.Field(m, "entityId") }},
				{Name: "description", Value: func(m map[string]any) string {
					return truncate(mcpcli.Str(m, "definition", "description"), 60)
				}},
				{Name: "id", Value: func(m map[string]any) string { return aicmd.Field(m, "id") }},
			})
		},
	}

	aicmd.AddPageFlags(cmd, &page)
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)
	cmdmeta.UntrustedOutputFields(cmd, "description")

	return cmd
}

// apiToolsHint follows an empty tool list: tools imported from APIs are
// catalog items of an apim.api source, never children of a server (spike
// WP3-COMPL-12), so a user who imported them here finds none (rough2
// acceptance R2-C10).
const apiToolsHint = "Hint: tools made from APIs ('mcp-server tool import-from-apis') belong to an apim.api catalog " +
	"source, not to a server: list them with 'gctl ai catalog item list --kind mcp-tool --source-kind apim.api'"

func childListLong(kind gamma.MCPChildKind) string {
	ci := children[kind]
	long := "List the " + ci.plural + " of a catalog MCP server. A server that does not exist is exit 5, not an empty list."

	if kind == gamma.MCPTools {
		long += " Tools made from APIs are not listed here (they belong to an apim.api catalog source): an empty " +
			"list says where to find them on stderr."
	}

	return long
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}

	return string(r[:n-1]) + "…"
}

func newExportCmd(f *factory.Factory) *cobra.Command {
	var (
		out   string
		force bool
	)

	cmd := &cobra.Command{
		Use:   "export <id>",
		Short: "Export a catalog MCP server (secrets redacted)",
		Long: "Export a catalog MCP server with its tools, prompts and resources in the format 'mcp-server " +
			"import-entry' reads. The server leaves credentials out; gctl redacts anything else secret-like. Not " +
			"available in gctl-ro (the read-only build denies every AIM _export route).",
		Example: `  gctl ai mcp-server export 7b2f467a-0000-4000-8000-000000000001 --out server.json`,
		Args:    aicmd.ExactArgs("id"),
		RunE: func(_ *cobra.Command, args []string) error {
			data, err := f.AI().ExportMCPServer(args[0])
			if err != nil {
				return err
			}

			if out == "" {
				return mcpcli.PrintDocument(f, json.RawMessage(data))
			}

			return mcpcli.WriteFile(f, out, data, force)
		},
	}

	cmd.Flags().StringVar(&out, "out", "", "Write the export to this file (mode 0600) instead of stdout")
	cmd.Flags().BoolVar(&force, "force", false, "Overwrite --out when it exists")
	cmdmeta.MarkRead(cmd)
	cmdmeta.ExcludeFromRO(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// getServer reads a server and decodes it.
func getServer(f *factory.Factory, id string) ([]byte, map[string]any, error) {
	data, err := f.AI().GetMCPServer(id)
	if err != nil {
		return nil, nil, err
	}

	return data, mcpcli.Object(data), nil
}

// serverAction reads a server back and reports it.
func serverAction(f *factory.Factory, id, status string, extra map[string]any) (aicmd.Action, error) {
	if id == "" {
		return aicmd.Action{}, mcpcli.ReadbackMismatch("the server answered without an id")
	}

	_, srv, err := getServer(f, id)
	if err != nil {
		return aicmd.Action{}, err
	}

	fields := map[string]any{
		"name": mcpcli.Str(srv, "definition", "serverInfo", "name"), "entityId": mcpcli.Str(srv, "entityId"),
		"sourceId": mcpcli.Str(srv, "sourceId"),
	}

	for k, v := range extra {
		fields[k] = v
	}

	return aicmd.Action{ID: id, Status: status, Fields: fields}, nil
}

func newDeleteCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a catalog MCP server",
		Long: "Delete a catalog MCP server with all its tools, prompts and resources (the plan counts them). The " +
			"server refuses (exit 6) while a studio serves one of them: remove them from the studio first. A server " +
			"held by an mcp.server catalog source (every imported server) takes that source with it; the plan names it.",
		Example: `  gctl ai mcp-server delete 7b2f467a-0000-4000-8000-000000000001 --dry-run -o json`,
		Args:    aicmd.ExactArgs("id"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]

			data, srv, err := getServer(f, id)
			if err != nil {
				return err
			}

			counts, err := childCounts(f, id)
			if err != nil {
				return err
			}

			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, ID: id,
				Items: []aicmd.PlanItem{{Action: "delete", Method: "DELETE", Path: aim("catalog", "mcp-servers", id), Kind: "CatalogMcpServer",
					ID: id, BeforeDigest: aicmd.BeforeDigest(data)}},
				Notes: deleteNotes(srv, counts)}

			return w.Run(func() (aicmd.Action, error) {
				if err := f.AI().DeleteMCPServer(id); err != nil {
					return aicmd.Action{}, err
				}

				_, err := f.AI().GetMCPServer(id)
				if err = mcpcli.ExpectGone(err, "the MCP server"); err != nil {
					return aicmd.Action{}, err
				}

				return aicmd.Action{ID: id, Status: "deleted", Fields: map[string]any{"cascade": counts}}, nil
			})
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// deleteNotes are the cascade notes of a server delete. AIM deletes the
// mcp.server catalog source of a server with it (spikes SB-MCP-6 and
// WP3-COMPL-7); a manual source stays (WP3-COMPL-9).
func deleteNotes(srv, counts map[string]any) []string {
	notes := []string{fmt.Sprintf("cascade: deletes %v tool(s), %v prompt(s) and %v resource(s)",
		counts["tools"], counts["prompts"], counts["resources"])}

	// An imported server's mcp.server source and an entry server's own
	// mcp.manual source go with it (spikes WP3-COMPL-9, WP3-COMPL-13b).
	if kind := mcpcli.Str(srv, "sourceKind"); kind == "mcp.server" || kind == entrySourceKind {
		notes = append(notes, "cascade: the server's "+kind+" catalog source "+mcpcli.Str(srv, "sourceId")+" is deleted with it")
	}

	return notes
}
