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

package mcpserver

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/mcpcli"
)

const exampleServer = "7b2f467a-0000-4000-8000-000000000001"

func newChildGroup(f *factory.Factory, kind gamma.MCPChildKind) *cobra.Command {
	ci := children[kind]

	cmd := aicmd.GroupCmd(ci.singular, "Manage the "+ci.plural+" of a catalog MCP server")
	aicmd.ROHelp(cmd, "Browse the "+ci.plural+" of a catalog MCP server", "")
	cmd.AddCommand(newChildGetCmd(f, kind), newChildAddCmd(f, kind), newChildUpdateCmd(f, kind), newChildDeleteCmd(f, kind))

	if kind == gamma.MCPTools {
		cmd.AddCommand(newImportFromAPIsCmd(f))
	}

	return cmd
}

func childArg(ci childInfo) string { return "<" + ci.singular + "Id>" }

func newChildGetCmd(f *factory.Factory, kind gamma.MCPChildKind) *cobra.Command {
	ci := children[kind]

	cmd := &cobra.Command{
		Use:   "get <id> " + childArg(ci),
		Short: "Show an MCP server " + ci.singular,
		Long: "Show one " + ci.singular + " of a catalog MCP server. A " + ci.singular + " of another server is not " +
			"found here (exit 5).",
		Example: fmt.Sprintf("  gctl ai mcp-server %s get %s 0f4f2520-0000-4000-8000-000000000002 -o json", ci.singular, exampleServer),
		Args:    aicmd.ExactArgs("id", ci.singular+"Id"),
		RunE: func(_ *cobra.Command, args []string) error {
			data, _, err := getChild(f, args[0], kind, args[1])
			if err != nil {
				return err
			}

			return mcpcli.PrintObject(f, data, []mcpcli.Row{
				{Label: "NAME", Path: []string{"definition", "name"}},
				{Label: "ID", Path: []string{"id"}},
				{Label: "ENTITY-ID", Path: []string{"entityId"}},
				{Label: "URI", Path: []string{"definition", "uri"}},
				{Label: "DESCRIPTION", Path: []string{"definition", "description"}},
				{Label: "SERVER", Path: []string{"parentId"}},
			})
		},
	}

	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)
	cmdmeta.UntrustedOutputFields(cmd, "description")

	return cmd
}

// childBody builds an add/update body: a document with a definition is
// taken as the request, any other document as the definition itself.
func childBody(doc map[string]any) map[string]any {
	if _, ok := doc["definition"].(map[string]any); ok {
		return doc
	}

	return map[string]any{"definition": doc}
}

func newChildAddCmd(f *factory.Factory, kind gamma.MCPChildKind) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		file string
	)

	ci := children[kind]

	cmd := &cobra.Command{
		Use:   "add <id>",
		Short: "Add an MCP server " + ci.singular,
		Long: "Add a " + ci.singular + " to a catalog MCP server. The file holds the " + ci.singular + " definition " +
			"(or a full request with definition, entityId and metadata); the source and parent ids are taken from the server. " +
			"A " + ci.nameKey + " the server already has is refused (exit 6) before any write: change that " + ci.singular +
			" with update instead.",
		Example: fmt.Sprintf("  gctl ai mcp-server %s add %s -f %s.json --dry-run -o json", ci.singular, exampleServer, ci.singular),
		Args:    aicmd.ExactArgs("id"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]

			doc, err := mcpcli.ReadDocument(file)
			if err != nil {
				return err
			}

			_, srv, err := getServer(f, id)
			if err != nil {
				return err
			}

			body := childBody(mcpcli.Object(doc))
			body["sourceId"], body["parentId"] = mcpcli.Str(srv, "sourceId"), id

			def, _ := body["definition"].(map[string]any)
			if mcpcli.Str(def, ci.nameKey) == "" {
				return clierr.Usage("the %s definition needs %q", ci.singular, ci.nameKey)
			}

			name := mcpcli.Str(def, ci.nameKey)
			if err := requireFreeChild(f, id, kind, name, ""); err != nil {
				return err
			}

			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts,
				Items: []aicmd.PlanItem{{Action: "create", Method: "POST", Path: aim("catalog", "mcp-servers", id, string(kind)),
					Description: "add " + mcpcli.Str(def, ci.nameKey), BodyDigest: aicmd.BodyDigest(body)}}}

			return w.Run(func() (aicmd.Action, error) {
				created, err := f.AI().AddMCPServerChild(id, kind, body)
				if err != nil {
					return aicmd.Action{}, err
				}

				a, err := childAction(f, id, kind, mcpcli.Str(mcpcli.Object(created), "id"), "created")
				if err == nil && a.Fields["name"] != name {
					return aicmd.Action{}, mcpcli.ReadbackMismatch("the added %s reads back with another %s", ci.singular, ci.nameKey)
				}

				return a, err
			})
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	mcpcli.AddFileFlag(cmd, &file, ci.singular+" definition (JSON or YAML)")
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// childAction reads a child back and reports it.
func childAction(f *factory.Factory, id string, kind gamma.MCPChildKind, childID, status string) (aicmd.Action, error) {
	if childID == "" {
		return aicmd.Action{}, mcpcli.ReadbackMismatch("the server answered without an id")
	}

	_, ch, err := getChild(f, id, kind, childID)
	if err != nil {
		return aicmd.Action{}, err
	}

	return aicmd.Action{ID: childID, Status: status, Fields: map[string]any{
		"name": mcpcli.Str(ch, "definition", children[kind].nameKey), "entityId": mcpcli.Str(ch, "entityId"), "server": id}}, nil
}

func newChildUpdateCmd(f *factory.Factory, kind gamma.MCPChildKind) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		file string
	)

	ci := children[kind]

	cmd := &cobra.Command{
		Use:   "update <id> " + childArg(ci),
		Short: "Update an MCP server " + ci.singular,
		Long: "Update a " + ci.singular + " of a catalog MCP server: the file's definition keys are laid over the " +
			"current definition (GET, merge, PUT). A file that changes nothing sends no request. A key that reads " +
			"back masked (a schema property named like a credential) must be given in full in the file (exit 2 " +
			"otherwise), so the mask is never written back. A new " + ci.nameKey + " another " + ci.singular + " of the " +
			"server holds is refused (exit 6) before any write.",
		Example: fmt.Sprintf("  gctl ai mcp-server %s update %s 0f4f2520-0000-4000-8000-000000000002 -f patch.json", ci.singular, exampleServer),
		Args:    aicmd.ExactArgs("id", ci.singular+"Id"),
		RunE: func(c *cobra.Command, args []string) error {
			id, childID := args[0], args[1]

			doc, err := mcpcli.ReadDocument(file)
			if err != nil {
				return err
			}

			data, cur, err := getChild(f, id, kind, childID)
			if err != nil {
				return err
			}

			patch := childBody(mcpcli.Object(doc))
			merged := mergeInto(cur, patch, "definition", "extensions", "metadata")
			merged["sourceId"], merged["parentId"] = mcpcli.Str(cur, "sourceId"), id

			if e := mcpcli.Str(cur, "entityId"); e != "" {
				merged["entityId"] = e
			}

			// The current child comes from a redacted read: a schema property
			// named like a credential (token, api_key) reads back masked and
			// must not be written back (review SEC-WP3-02).
			if err = mcpcli.RefuseMaskedMerge(merged, "the definition key (for example inputSchema)"); err != nil {
				return err
			}

			if err = requireFreeRename(f, id, kind, childID, cur, merged); err != nil {
				return err
			}

			before := mergeInto(cur, map[string]any{}, "definition", "extensions", "metadata")
			unchanged := !mcpcli.Changed(before["definition"], merged["definition"]) &&
				!mcpcli.Changed(before["extensions"], merged["extensions"]) && !mcpcli.Changed(before["metadata"], merged["metadata"])

			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, ID: childID, Unchanged: unchanged,
				Items: []aicmd.PlanItem{{Action: "update", Method: "PUT", Path: aim("catalog", "mcp-servers", id, string(kind), childID),
					ID: childID, BeforeDigest: aicmd.BeforeDigest(data), BodyDigest: aicmd.BodyDigest(merged)}}}

			return w.Run(func() (aicmd.Action, error) {
				if _, err := f.AI().UpdateMCPServerChild(id, kind, childID, merged); err != nil {
					return aicmd.Action{}, err
				}

				after, err := f.AI().GetMCPServerChild(id, kind, childID)
				if err != nil {
					return aicmd.Action{}, err
				}

				if mcpcli.Changed(mcpcli.Object(after)["definition"], merged["definition"]) {
					return aicmd.Action{}, mcpcli.ReadbackMismatch("the %s definition does not show the change", ci.singular)
				}

				return childAction(f, id, kind, childID, "updated")
			})
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	mcpcli.AddFileFlag(cmd, &file, "Patch: definition keys (JSON or YAML)")
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func newChildDeleteCmd(f *factory.Factory, kind gamma.MCPChildKind) *cobra.Command {
	var opts aicmd.ConfirmOpts

	ci := children[kind]

	cmd := &cobra.Command{
		Use:   "delete <id> " + childArg(ci),
		Short: "Delete an MCP server " + ci.singular,
		Long: "Delete a " + ci.singular + " of a catalog MCP server. A studio that serves it loses it (see " +
			"'gctl ai mcp-proxy unavailable-tools'). A " + ci.singular + " of another server is not found (exit 5).",
		Example: fmt.Sprintf("  gctl ai mcp-server %s delete %s 0f4f2520-0000-4000-8000-000000000002 --dry-run -o json", ci.singular, exampleServer),
		Args:    aicmd.ExactArgs("id", ci.singular+"Id"),
		RunE: func(c *cobra.Command, args []string) error {
			id, childID := args[0], args[1]

			data, _, err := getChild(f, id, kind, childID)
			if err != nil {
				return err
			}

			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, ID: childID,
				Items: []aicmd.PlanItem{{Action: "delete", Method: "DELETE", Path: aim("catalog", "mcp-servers", id, string(kind), childID),
					ID: childID, BeforeDigest: aicmd.BeforeDigest(data)}}}

			return w.Run(func() (aicmd.Action, error) {
				if err := f.AI().DeleteMCPServerChild(id, kind, childID); err != nil {
					return aicmd.Action{}, err
				}

				_, err := f.AI().GetMCPServerChild(id, kind, childID)
				if err = mcpcli.ExpectGone(err, "the "+ci.singular); err != nil {
					return aicmd.Action{}, err
				}

				return aicmd.Action{ID: childID, Status: "deleted", Fields: map[string]any{"server": id}}, nil
			})
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// fromAPIsRequest is the part of an _importFromApis request the CLI checks.
type fromAPIsRequest struct {
	Sources []struct {
		APIID string `json:"apiId"`
	} `json:"sources"`
	Tools []struct {
		APIID string `json:"apiId"`
	} `json:"tools"`
}

// checkFromAPIs refuses (exit 2) a request AIM would refuse: no tools, no
// sources, or a tool whose apiId is not one of the sources.
func checkFromAPIs(doc []byte) (int, error) {
	var in fromAPIsRequest
	if json.Unmarshal(doc, &in) != nil || len(in.Tools) == 0 {
		return 0, clierr.Usage("the file needs a non-empty tools list")
	}

	apis := map[string]bool{}
	for _, src := range in.Sources {
		apis[src.APIID] = true
	}

	for i, tl := range in.Tools {
		if tl.APIID == "" || !apis[tl.APIID] {
			return 0, clierr.Usage("tools[%d].apiId %q is not one of the sources[].apiId", i, aicmd.Cell(tl.APIID)).
				WithHint("list every API the tools come from in sources: [{apiId, apiName}]")
		}
	}

	return len(in.Tools), nil
}

// fromAPIsNote says where the imported tools go (spike WP3-COMPL-12).
const fromAPIsNote = "the tools become catalog API tools of an apim-api catalog source per API (reused or created), not " +
	"tools of this server: AIM does not attach them to it, deleting the server leaves them, deleting that source removes them"

// fromAPIsAction reads every imported tool back from the catalog and
// reports their ids and sources.
func fromAPIsAction(f *factory.Factory, id string, raw []byte) (aicmd.Action, error) {
	var out struct {
		Data []map[string]any `json:"data"`
	}

	if json.Unmarshal(raw, &out) != nil || len(out.Data) == 0 {
		return aicmd.Action{}, mcpcli.ReadbackMismatch("the server answered without the imported tools")
	}

	ids, sources, seen := []string{}, []string{}, map[string]bool{}

	for _, tl := range out.Data {
		tid := mcpcli.Str(tl, "id")
		if tid == "" {
			return aicmd.Action{}, mcpcli.ReadbackMismatch("an imported tool has no id")
		}

		if _, err := f.AI().GetCatalogItem(tid); err != nil {
			if mcpcli.IsNotFound(err) {
				return aicmd.Action{}, mcpcli.ReadbackMismatch("the imported tool %s is not in the catalog", aicmd.Cell(tid))
			}

			return aicmd.Action{}, err
		}

		ids = append(ids, tid)

		if src := mcpcli.Str(tl, "sourceId"); src != "" && !seen[src] {
			seen[src] = true
			sources = append(sources, src)
		}
	}

	return aicmd.Action{ID: id, Status: "tools-imported", Fields: map[string]any{
		"tools": len(ids), "toolIds": ids, "sourceIds": sources, "attachedToServer": false}}, nil
}

// fromAPIsConflict maps the 409 of a tool id that already exists: AIM
// checks every id before it writes, so nothing was stored.
func fromAPIsConflict(err error) error {
	if ce := clierr.Classify(err); ce.HTTPStatus == 409 {
		return clierr.Conflict("a tool of the request already exists in the catalog; nothing was stored").
			WithHint("the tools were imported before: find them with 'gctl ai catalog item list'").WithCause(err)
	}

	return err
}

func newImportFromAPIsCmd(f *factory.Factory) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		file string
	)

	cmd := &cobra.Command{
		Use:   "import-from-apis <id>",
		Short: "Generate catalog MCP tools from API proxies",
		Long: "Store MCP tools generated from API proxy operations in the catalog. The file is {sources:[{apiId, " +
			"apiName}], tools:[{apiId, definition, gatewayMapping}]}, as 'gctl ai api-tool generate' returns them; every " +
			"tool's apiId must be one of the sources. The route is under the server, but AIM does not attach the tools to " +
			"it: they belong to an apim-api catalog source per API (reused or created), so 'mcp-server tools' does not " +
			"list them and deleting the server leaves them. The result lists the tool ids (read back from the catalog) " +
			"and their sources. A tool that already exists makes AIM refuse the whole request (exit 6, nothing stored).",
		Example: fmt.Sprintf("  gctl ai mcp-server tool import-from-apis %s -f tools.json --dry-run -o json", exampleServer),
		Args:    aicmd.ExactArgs("id"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]

			doc, err := mcpcli.ReadDocument(file)
			if err != nil {
				return err
			}

			n, err := checkFromAPIs(doc)
			if err != nil {
				return err
			}

			if err := requireServer(f, id); err != nil {
				return err
			}

			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts,
				Notes: []string{fmt.Sprintf("%d tool(s) to add", n), fromAPIsNote},
				Items: []aicmd.PlanItem{{Action: "create", Method: "POST", Path: aim("catalog", "mcp-servers", id, "tools", "_importFromApis"),
					ID: id, BodyDigest: aicmd.BodyDigest(doc)}}}

			return w.Run(func() (aicmd.Action, error) {
				raw, err := f.AI().ImportMCPServerToolsFromAPIs(id, doc)
				if err != nil {
					return aicmd.Action{}, fromAPIsConflict(err)
				}

				return fromAPIsAction(f, id, raw)
			})
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	mcpcli.AddFileFlag(cmd, &file, "Import request (JSON or YAML)")
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}
