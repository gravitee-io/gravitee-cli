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

// Package mcpstudio holds `gctl ai mcp-studio`: create a curated MCP
// studio from catalog tools, change its tool set, and replace the upstream
// credential of one of its servers. A studio is read, deployed, governed
// (fga) and deleted with `gctl ai mcp-proxy`.
package mcpstudio

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/mcpcli"
)

// NewMCPStudioCmd builds the group.
func NewMCPStudioCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("mcp-studio", "Create and compose MCP studios", "mcp-studios")
	cmd.Long = "Create and compose MCP studios. A studio is an MCP proxy in STUDIO mode: read, deploy, delete it and " +
		"change its flows, analytics or FGA with 'gctl ai mcp-proxy' (for example 'gctl ai mcp-proxy set <apiId> " +
		"--section flows -f flows.json')."
	cmd.AddCommand(newCreateCmd(f), newComposeCmd(f), newSetUpstreamAuthCmd(f))

	return cmd
}

const defaultProtocolVersion = "2025-11-25"

func aim(segs ...string) string { return mcpcli.Path(mcpcli.AIM, segs...) }

var planSecurity = map[string]map[string]any{
	"api-key": {"type": "API_KEY", "configuration": map[string]any{"source": "HEADER"}},
	"keyless": {"type": "KEYLESS"},
}

func normPath(p string) string {
	if strings.HasPrefix(p, "/") {
		return p
	}

	return "/" + p
}

// createOpts are the flags of `mcp-studio create`.
type createOpts struct {
	file, name, description, ctxPath, authFile  string
	authServer, security, planName              string
	tools, prompts, resources, protocolVersions []string
	tags                                        []string
	fga, filterTools                            bool
}

// body builds the create request from -f or the flags.
func (o *createOpts) body() (json.RawMessage, error) {
	if o.file != "" {
		if o.name != "" || o.ctxPath != "" || len(o.tools) > 0 {
			return nil, clierr.Usage("-f cannot be combined with --name, --context-path or --tool")
		}

		doc, err := mcpcli.ReadDocument(o.file)
		if err != nil {
			return nil, err
		}

		return doc, mcpcli.RejectMasked(doc, "studio definition")
	}

	if o.name == "" || o.ctxPath == "" || len(o.tools) == 0 {
		return nil, clierr.Usage("--name, --context-path and at least one --tool are required (or pass -f <file>)")
	}

	sec, ok := planSecurity[o.security]
	if !ok {
		return nil, clierr.Usage("invalid --plan-security %q", clierr.Sanitize(o.security)).WithHint("allowed values are api-key, keyless")
	}

	versions := o.protocolVersions
	if len(versions) == 0 {
		versions = []string{defaultProtocolVersion}
	}

	m := map[string]any{
		"name": o.name, "contextPath": normPath(o.ctxPath), "supportedProtocolVersions": versions,
		"specification": spec(o.tools, o.prompts, o.resources, nil),
		"plans":         []any{map[string]any{"name": o.planName, "security": sec}},
		"fgaEnabled":    o.fga, "filterToolsList": o.filterTools,
	}

	if o.description != "" {
		m["description"] = o.description
	}

	auth, err := o.upstreamAuth()
	if err != nil {
		return nil, err
	}

	if auth != nil {
		m["upstreamAuth"] = auth
	}

	return json.Marshal(m)
}

func (o *createOpts) upstreamAuth() ([]any, error) {
	if (o.authFile == "") != (o.authServer == "") {
		return nil, clierr.Usage("--upstream-auth-file and --upstream-auth-server go together")
	}

	if o.authFile == "" {
		return nil, nil
	}

	_, auth, err := readUpstreamAuth(o.authFile)
	if err != nil {
		return nil, err
	}

	return []any{map[string]any{"catalogSourceId": o.authServer, "upstreamAuth": auth}}, nil
}

func newCreateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts       aicmd.ConfirmOpts
		o          createOpts
		gatewayURL string
	)

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an MCP studio",
		Long: "Create an MCP studio: one governed MCP endpoint that serves a curated set of catalog tools (and " +
			"optionally prompts and resources), with one plan (API key by default). The studio is deployed on " +
			"create. Pass --fga to create it with fine-grained authorization on. Upstream credentials come only " +
			"from --upstream-auth-file (for the catalog server named by --upstream-auth-server) or -f. Every tool " +
			"must be a catalog MCP tool, every --prompt a catalog MCP prompt and every --resource a catalog MCP " +
			"resource (exit 2 before any write otherwise: the server would store a tool id it does not hold and drops " +
			"an unknown prompt or resource without a word). Two tools served under one name (alias, else the tool's " +
			"name), --filter-tools-list without --fga, and an upstream credential whose shape its type does not take or " +
			"whose server the studio does not serve are exit 2 before any write too, as is an API_KEY plan of -f " +
			"without security.configuration (the server answers 500). The new studio is read back (tools, " +
			"prompts, resources, name, context path, FGA, filter, description, upstream auth type and a stored secret): " +
			"exit 6 on a mismatch. A context path already in use is exit 6, so a second run creates nothing. A tool made from an " +
			"API (catalog sourceKind apim.api) calls that API through the gateway: AIM puts the environment's portal " +
			"entrypoint in front of the API's context path, and that entrypoint defaults to the placeholder host " +
			mcpcli.PlaceholderGatewayHost + ", a third-party domain: API tools on it make the create dangerous " +
			"(confirm with a token). --gateway-url replaces it in the new studio (a management v2 " +
			"update of the studio's API, then a redeploy, read back); every API tool call, with its arguments, then " +
			"goes to that URL, so --gateway-url other than the entrypoint is dangerous too (plain http to a host " +
			"that is not loopback is warned). 'mcp-studio compose' needs it again, because AIM " +
			"sets the target anew on every change of the tool set. gctl reads that API definition with its secrets " +
			"masked, so --gateway-url is refused (exit 8) for a studio whose servers store an upstream credential." +
			mcpcli.TagHelp,
		Example: `  gctl ai mcp-studio create --name toolbelt --context-path /toolbelt --tool 4c1d2e3f-0000-4000-8000-000000000011 --tool 9e2a5b6c-0000-4000-8000-000000000012 --fga
  gctl ai mcp-studio create -f studio.json --dry-run -o json
  gctl ai mcp-studio create --name orders --context-path /orders-mcp --tool 5d2e6f7a-0000-4000-8000-000000000014 --gateway-url http://localhost:8082 --dry-run -o json
  gctl ai mcp-studio create --name toolbelt --context-path /toolbelt --tool 4c1d2e3f-0000-4000-8000-000000000011 --tag internal`,
		Args: aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error { return runCreate(f, c, opts, &o, gatewayURL) },
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	mcpcli.AddFileFlag(cmd, &o.file, "Create from this JSON or YAML request body (AIM mcp-studios shape)")
	cmd.Flags().StringVar(&o.name, "name", "", "Studio name")
	cmd.Flags().StringVar(&o.description, "description", "", "Studio description")
	cmd.Flags().StringVar(&o.ctxPath, "context-path", "", "Gateway context path, e.g. /toolbelt")
	cmd.Flags().StringSliceVar(&o.tools, "tool", nil, "Catalog MCP tool id to serve (repeatable)")
	cmd.Flags().StringSliceVar(&o.prompts, "prompt", nil, "Catalog MCP prompt id to serve (repeatable)")
	cmd.Flags().StringSliceVar(&o.resources, "resource", nil, "Catalog MCP resource id to serve (repeatable)")
	cmd.Flags().StringSliceVar(&o.protocolVersions, "protocol-version", nil, "Supported MCP protocol version (repeatable; default "+defaultProtocolVersion+")")
	cmd.Flags().StringVar(&o.security, "plan-security", "api-key", "Security of the plan: api-key or keyless")
	cmd.Flags().StringVar(&o.planName, "plan-name", "Default", "Name of the plan")
	cmd.Flags().BoolVar(&o.fga, "fga", false, "Create with fine-grained authorization (authz PEP) on")
	cmd.Flags().BoolVar(&o.filterTools, "filter-tools-list", false, "Filter tools/list by what the caller may call")
	cmd.Flags().StringVar(&o.authFile, "upstream-auth-file", "", "JSON or YAML upstream auth object for --upstream-auth-server")
	cmd.Flags().StringVar(&o.authServer, "upstream-auth-server", "", "Catalog MCP server id the upstream auth applies to")
	cmd.Flags().StringVar(&gatewayURL, "gateway-url", "", "URL the studio calls the APIs of its API tools at (replaces the environment entrypoint)")
	mcpcli.AddTagFlag(cmd, &o.tags)
	cmdmeta.FlagEnum(cmd, "plan-security", "api-key", "keyless")
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.SecurityRelevant(cmd) // --gateway-url sets where every API tool call goes
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// runCreate plans and runs 'mcp-studio create'.
func runCreate(f *factory.Factory, c *cobra.Command, opts aicmd.ConfirmOpts, o *createOpts, gatewayURL string) error {
	body, err := o.body()
	if err != nil {
		return err
	}

	doc := mcpcli.Object(body)
	ctx := mcpcli.Str(doc, "contextPath")

	chk, err := checkCreate(f, doc)
	if err != nil {
		return err
	}

	gw, err := createGateway(f, doc, gatewayURL, chk.apiTools)
	if err != nil {
		return err
	}

	keys, err := mcpcli.ResolveTags(f, o.tags)
	if err != nil {
		return err
	}

	free, err := f.AI().VerifyMCPPath(ctx)
	if err != nil {
		return err
	}

	if !free {
		return clierr.Conflict("the context path %q is already used", aicmd.Cell(ctx)).WithHint("choose another --context-path")
	}

	tier := cmdmeta.TierWrite
	notes := []string{}

	if !mcpcli.Bool(doc, "fgaEnabled") {
		notes = append(notes, "FGA is off: every caller with a subscription can call every tool (pass --fga, or run 'gctl ai mcp-proxy fga enable')")
	}

	// The studio is deployed on create, so a keyless plan opens its
	// tools, with their stored upstream credentials, to any caller that
	// reaches the gateway.
	if mcpcli.HasKeylessPlan(doc) {
		tier = cmdmeta.TierDangerous
		notes = append(notes, mcpcli.KeylessNote)
	}

	items := []aicmd.PlanItem{{Action: "create", Method: "POST", Path: aim("mcp-studios"), Kind: "McpStudio",
		Description: "create " + mcpcli.Str(doc, "name") + " at " + ctx, BodyDigest: aicmd.BodyDigest(body)}}
	if gw.url != "" {
		items = append(items, gw.item("<new studio>"))
	}

	if len(keys) > 0 {
		items = append(items, mcpcli.TagItem(keys))
	}

	if gw.url != "" || len(keys) > 0 {
		items = append(items, mcpcli.DeployItem("<new studio>"))
	}

	tier, notes = gw.escalate(tier, notes)
	notes = append(notes, mcpcli.TagNotes(keys)...)
	w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, Tier: tier, Notes: append(notes, gw.notes...), Items: items}

	return w.Run(func() (aicmd.Action, error) { return applyCreate(f, body, doc, gw, chk.auth, keys) })
}

func applyCreate(f *factory.Factory, body json.RawMessage, doc map[string]any, gw gatewayPlan, auth []authEntry, keys []string) (aicmd.Action, error) {
	created, err := f.AI().CreateMCPStudio(body)
	if err != nil {
		return aicmd.Action{}, err
	}

	id := mcpcli.Str(mcpcli.Object(created), "id")
	if id == "" {
		return aicmd.Action{}, mcpcli.ReadbackMismatch("the server answered without an id")
	}

	data, err := f.AI().GetMCPProxy(id)
	if err != nil {
		return aicmd.Action{}, err
	}

	obs := mcpcli.Object(data)
	got := toolIDs(obs)
	want := specToolIDs(doc)

	if !sameIDs(got, want) {
		return aicmd.Action{}, mcpcli.ReadbackMismatch("the studio serves %d tool(s), %d were requested", len(got), len(want))
	}

	if err = createReadBack(obs, doc, auth); err != nil {
		return aicmd.Action{}, err
	}

	fields := map[string]any{
		"name": mcpcli.Str(obs, "name"), "contextPath": mcpcli.Str(obs, "contextPath"), "mode": mcpcli.Str(obs, "mode"),
		"tools": len(got), "fgaEnabled": mcpcli.Bool(obs, "fgaEnabled")}

	if len(keys) > 0 {
		if err = mcpcli.SetTags(f, id, keys); err != nil {
			return aicmd.Action{}, mcpcli.TagFailedAfterCreate(err, id, keys)
		}

		fields["tags"] = keys
	}

	// AIM deploys the studio on create; a rewrite or new tags need a redeploy.
	state, err := gw.apply(f, id, gw.url == "" && len(keys) == 0, "gctl ai mcp-studio create", fields)
	if err != nil {
		if len(keys) > 0 {
			err = mcpcli.TagFailedAfterCreate(err, id, keys)
		}

		return aicmd.Action{}, err
	}

	fields["deploymentState"] = state

	if len(keys) > 0 {
		mcpcli.WarnGatewayCoverage(f, id, keys)
	}

	return aicmd.Action{ID: id, Status: "created", Fields: fields}, nil
}

// spec builds a specification; aliases keeps the alias of a kept tool.
func spec(tools, prompts, resources []string, aliases map[string]string) map[string]any {
	ts := make([]any, 0, len(tools))
	for _, t := range tools {
		entry := map[string]any{"id": t}
		if a := aliases[t]; a != "" {
			entry["alias"] = a
		}

		ts = append(ts, entry)
	}

	s := map[string]any{"tools": ts}
	if len(prompts) > 0 {
		s["promptIds"] = prompts
	}

	if len(resources) > 0 {
		s["resourceIds"] = resources
	}

	return s
}

// endpointConfigs returns the configuration of every endpoint of a studio.
func endpointConfigs(proxy map[string]any) []map[string]any {
	var out []map[string]any

	groups, _ := proxy["endpointGroups"].([]any)
	for _, g := range groups {
		gm, _ := g.(map[string]any)
		eps, _ := gm["endpoints"].([]any)

		for _, e := range eps {
			em, _ := e.(map[string]any)
			if cfg, ok := em["configuration"].(map[string]any); ok {
				out = append(out, cfg)
			}
		}
	}

	return out
}

// specItems returns the ids (and tool aliases) of one specification list
// across every endpoint of a studio.
func specItems(proxy map[string]any, key string) ([]string, map[string]string) {
	ids := []string{}
	aliases := map[string]string{}

	for _, cfg := range endpointConfigs(proxy) {
		s, _ := cfg["specification"].(map[string]any)
		items, _ := s[key].([]any)

		for _, it := range items {
			m, _ := it.(map[string]any)
			if id := mcpcli.Str(m, "id"); id != "" && !slices.Contains(ids, id) {
				ids = append(ids, id)
				if a := mcpcli.Str(m, "alias"); a != "" {
					aliases[id] = a
				}
			}
		}
	}

	return ids, aliases
}

// servesAny reports whether an endpoint configuration serves one of ids.
func servesAny(cfg map[string]any, ids []string) bool {
	s, _ := cfg["specification"].(map[string]any)
	items, _ := s["tools"].([]any)

	for _, it := range items {
		m, _ := it.(map[string]any)
		if slices.Contains(ids, mcpcli.Str(m, "id")) {
			return true
		}
	}

	return false
}

func toolIDs(proxy map[string]any) []string {
	ids, _ := specItems(proxy, "tools")

	return ids
}

// specToolIDs reads the tool ids of a create body.
func specToolIDs(doc map[string]any) []string {
	s, _ := doc["specification"].(map[string]any)
	items, _ := s["tools"].([]any)

	ids := []string{}

	for _, it := range items {
		if m, ok := it.(map[string]any); ok {
			ids = append(ids, mcpcli.Str(m, "id"))
		}
	}

	return ids
}

func sameIDs(a, b []string) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)

	return slices.Equal(x, y)
}

// requireCatalogTools refuses (exit 2, before any write) a tool id that is
// not a catalog MCP tool: AIM 4.14.3 stores a studio, or a specification,
// that names a tool the catalog does not hold (201/200, product gap), and
// the read-back would then show the id as served. It returns how many of the
// tools were made from APIs (sourceKind apim.api): their endpoint target
// comes from the environment entrypoint; and each tool's name (the
// duplicate-name check).
func requireCatalogTools(f *factory.Factory, ids []string) (int, map[string]string, error) {
	items, err := requireCatalogItems(f, ids, kindTool)
	if err != nil {
		return 0, nil, err
	}

	apiTools := 0
	names := map[string]string{}

	for i, item := range items {
		if mcpcli.Str(item, "sourceKind") == mcpcli.APIToolSourceKind {
			apiTools++
		}

		if n := mcpcli.Str(item, "definition", "name"); n != "" {
			names[ids[i]] = n
		}
	}

	return apiTools, names, nil
}

// getStudio reads a proxy and requires STUDIO mode (exit 8 otherwise).
func getStudio(f *factory.Factory, id string) ([]byte, map[string]any, error) {
	data, err := f.AI().GetMCPProxy(id)
	if err != nil {
		return nil, nil, err
	}

	obj := mcpcli.Object(data)
	if err = mcpcli.RequireMode(obj, "STUDIO"); err != nil {
		return nil, nil, err
	}

	return data, obj, nil
}

// currentSpec rebuilds the PUT specification of a studio from its read-back.
func currentSpec(proxy map[string]any, tools []string) map[string]any {
	_, aliases := specItems(proxy, "tools")
	prompts, _ := specItems(proxy, "prompts")
	resources, _ := specItems(proxy, "resources")

	return spec(tools, prompts, resources, aliases)
}

// composeLong is the help of 'mcp-studio compose'.
var composeLong = "Change the tools an MCP studio serves: --tool replaces the whole set, --add and --remove edit it. " +
	"Prompts, resources and tool aliases are kept. The studio is redeployed and read back: the command " +
	"fails (exit 6) when the read-back does not show the new set. Adding a tool to a studio whose FGA is " +
	"off gives every subscriber that tool, so it is dangerous (confirm with a token). An added tool must " +
	"be a catalog MCP tool, and no two tools of the new set may share a name (exit 2 before any write). The " +
	"read-back also checks that the studio still serves its prompts and resources. The same set again changes nothing. AIM sets the target " +
	"of the studio's API tools (tools made from APIs) anew from the environment entrypoint on every change: " +
	"pass --gateway-url to put the gateway URL back (alone, it keeps the tool set and only fixes the target; " +
	"see 'mcp-studio create'). A compose that moves API tool calls to another host is dangerous: " +
	"--gateway-url other than the current targets, or targets reset onto the placeholder entrypoint " +
	mcpcli.PlaceholderGatewayHost + "."

func newComposeCmd(f *factory.Factory) *cobra.Command {
	var (
		opts             aicmd.ConfirmOpts
		set, add, remove []string
		noDeploy         bool
		label            string
		gatewayURL       string
	)

	cmd := &cobra.Command{
		Use:   "compose <apiId>",
		Short: "Change the curated tool set of an MCP studio",
		Long:  composeLong,
		Example: `  gctl ai mcp-studio compose 2f1c0e5a-0000-4000-8000-000000000001 --add 4c1d2e3f-0000-4000-8000-000000000011 --dry-run -o json
  gctl ai mcp-studio compose 2f1c0e5a-0000-4000-8000-000000000001 --remove 9e2a5b6c-0000-4000-8000-000000000012
  gctl ai mcp-studio compose 2f1c0e5a-0000-4000-8000-000000000001 --gateway-url http://localhost:8082 --dry-run -o json`,
		Args: aicmd.ExactArgs("apiId"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]

			if err := checkComposeFlags(set, add, remove, gatewayURL); err != nil {
				return err
			}

			data, proxy, err := getStudio(f, id)
			if err != nil {
				return err
			}

			cur := toolIDs(proxy)
			next := nextTools(cur, set, add, remove)

			added, removed, apiAdded, err := composeChange(f, proxy, cur, next)
			if err != nil {
				return err
			}

			gw, err := composeGateway(f, id, gatewayURL, apiAdded, proxy)
			if err != nil {
				return err
			}

			fga := mcpcli.Bool(proxy, "fgaEnabled")
			tier, notes := gw.escalate(composeTier(cur, next, added, removed, fga))
			body := map[string]any{"specification": currentSpec(proxy, next)}

			items, notes, unchanged, err := composePlan(f, id, data, body, gw, sameIDs(cur, next), noDeploy, notes)
			if err != nil {
				return err
			}

			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, ID: id, Tier: tier, Items: items, Notes: notes,
				Unchanged: unchanged}

			return w.Run(func() (aicmd.Action, error) {
				return applyCompose(f, id, body, composeResult{next: next, added: added, removed: removed, fga: fga, before: proxy}, gw, noDeploy, label)
			})
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	cmd.Flags().StringSliceVar(&set, "tool", nil, "Replace the tool set with these catalog tool ids (repeatable)")
	cmd.Flags().StringSliceVar(&add, "add", nil, "Catalog tool id to add (repeatable)")
	cmd.Flags().StringSliceVar(&remove, "remove", nil, "Catalog tool id to remove (repeatable)")
	cmd.Flags().BoolVar(&noDeploy, "no-deploy", false, "Change the set without redeploying")
	cmd.Flags().StringVar(&label, "label", "gctl ai mcp-studio compose", "Deployment label (cut to 32 characters)")
	cmd.Flags().StringVar(&gatewayURL, "gateway-url", "", "URL the studio calls the APIs of its API tools at (AIM resets it on every compose)")
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.SecurityRelevant(cmd) // --gateway-url sets where every API tool call goes
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement, cmdmeta.SurfaceGamma)

	return cmd
}

// composePlan builds the plan items of a compose and tells whether it
// changes nothing: the same set, and with --gateway-url the targets
// already on it.
func composePlan(f *factory.Factory, id string, data []byte, body map[string]any, gw gatewayPlan, sameSet, noDeploy bool,
	notes []string) ([]aicmd.PlanItem, []string, bool, error) {
	items := []aicmd.PlanItem{{Action: "update", Method: "PUT", Path: aim("mcp-studios", id, "specification"), ID: id,
		BeforeDigest: aicmd.BeforeDigest(data), BodyDigest: aicmd.BodyDigest(body)}}
	notes = append(notes, gw.notes...)
	unchanged := sameSet

	if gw.url != "" {
		items = append(items, gw.item(id))
		unchanged = unchanged && gw.onTarget
	}

	if noDeploy {
		return items, notes, unchanged, nil
	}

	items = append(items, mcpcli.DeployItem(id))

	if unchanged {
		return items, notes, true, nil
	}

	notes, err := withStateNote(f, id, notes)

	return items, notes, false, err
}

// composeChange returns the tools a compose adds and removes; every added
// tool must be a catalog MCP tool, and no two tools of the next set may
// share an effective name (AIM 400). It also reports whether an added
// tool was made from an API.
func composeChange(f *factory.Factory, proxy map[string]any, cur, next []string) ([]string, []string, bool, error) {
	if len(next) == 0 {
		return nil, nil, false, clierr.Usage("the studio would serve no tool")
	}

	added := diff(next, cur)

	apiTools, names, err := requireCatalogTools(f, added)
	if err != nil {
		return nil, nil, false, err
	}

	return added, diff(cur, next), apiTools > 0, composeNames(proxy, next, added, names)
}

// composeTier escalates a compose that adds tools to a studio whose FGA is
// off (every subscriber gets them) and summarises the change.
func composeTier(cur, next, added, removed []string, fga bool) (string, []string) {
	notes := []string{fmt.Sprintf("tools: %d now, %d after (+%d, -%d)", len(cur), len(next), len(added), len(removed))}

	if len(added) > 0 && !fga {
		return cmdmeta.TierDangerous, append(notes, "escalated to dangerous: FGA is off, so every subscriber can call the added tools")
	}

	return cmdmeta.TierWrite, notes
}

// composeResult is the tool set change of a compose.
type composeResult struct {
	next, added, removed []string
	fga                  bool
	before               map[string]any
}

func applyCompose(f *factory.Factory, id string, body map[string]any, r composeResult, gw gatewayPlan, noDeploy bool, label string) (aicmd.Action, error) {
	if _, err := f.AI().SetMCPStudioSpecification(id, body); err != nil {
		return aicmd.Action{}, err
	}

	fields := map[string]any{"added": len(r.added), "removed": len(r.removed), "fgaEnabled": r.fga}

	state, err := gw.apply(f, id, noDeploy, label, fields)
	if err != nil {
		return aicmd.Action{}, err
	}

	after, err := f.AI().GetMCPProxy(id)
	if err != nil {
		return aicmd.Action{}, err
	}

	got := toolIDs(mcpcli.Object(after))
	if !sameIDs(got, r.next) {
		return aicmd.Action{}, mcpcli.ReadbackMismatch("the studio serves %d tool(s) after the change, %d were requested", len(got), len(r.next))
	}

	if err = keptItems(r.before, mcpcli.Object(after)); err != nil {
		return aicmd.Action{}, err
	}

	fields["tools"], fields["deploymentState"] = len(got), state

	return aicmd.Action{ID: id, Status: "composed", Fields: fields}, nil
}

func checkComposeFlags(set, add, remove []string, gatewayURL string) error {
	if len(set) > 0 && (len(add) > 0 || len(remove) > 0) {
		return clierr.Usage("--tool replaces the set: do not combine it with --add or --remove")
	}

	if len(set) == 0 && len(add) == 0 && len(remove) == 0 && gatewayURL == "" {
		return clierr.Usage("pass --tool, or --add and/or --remove (or --gateway-url alone)")
	}

	return nil
}

// nextTools computes the new tool set: --tool replaces, --add/--remove edit.
func nextTools(cur, set, add, remove []string) []string {
	if len(set) > 0 {
		return slices.Clone(set)
	}

	next := slices.Clone(cur)
	for _, a := range add {
		if !slices.Contains(next, a) {
			next = append(next, a)
		}
	}

	return slices.DeleteFunc(next, func(t string) bool { return slices.Contains(remove, t) })
}

func diff(a, b []string) []string {
	out := []string{}

	for _, x := range a {
		if !slices.Contains(b, x) {
			out = append(out, x)
		}
	}

	return out
}

func deployOrState(f *factory.Factory, id string, noDeploy bool, label string) (string, error) {
	if noDeploy {
		return f.AI().DeploymentState(id)
	}

	return mcpcli.Deploy(f, id, label)
}

const setUpstreamAuthLong = "Replace the credential an MCP studio uses towards one of its catalog MCP servers (--server is the " +
	"catalog MCP SERVER id, not the source id), then redeploy. The tool set is kept. The file holds the " +
	"upstream auth object: {type: none}, {type: passthrough} (the caller's credential), bearer {token}, api-key " +
	"{apiKeyHeader, apiKey}, basic {username, password} or elicitation-oauth {authorizeUrl, tokenUrl, clientId, " +
	"clientSecret?, scopes?}. A type the server does not know, a key the type needs that is missing (the " +
	"server would store a bearer without its token) or a key the type does not take is refused before any " +
	"call. Only this server's credential changes: the other catalog servers of the studio keep theirs, and " +
	"the read-back checks both. Secrets are write-only, so every run sends the PUT (and needs a token). " +
	"The PUT makes AIM set the targets of the studio's API tools anew from the environment entrypoint: gctl " +
	"rewrites them back onto the gateway URL they use now (or onto --gateway-url) before the deploy, and the " +
	"plan says so. When the studio's API definition will hold a secret (a bearer, api-key, basic or " +
	"client-secret credential) gctl cannot send it back: the plan then says the targets reset to the " +
	"entrypoint, and --gateway-url is refused (exit 8)."

func newSetUpstreamAuthCmd(f *factory.Factory) *cobra.Command {
	var (
		opts                aicmd.ConfirmOpts
		server, file, label string
		gatewayURL          string
		noDeploy            bool
	)

	cmd := &cobra.Command{
		Use:     "set-upstream-auth <apiId>",
		Short:   "Replace the upstream authentication of a studio server",
		Long:    setUpstreamAuthLong,
		Example: `  gctl ai mcp-studio set-upstream-auth 189177bd-018d-5e43-9b71-cf25e35af662 --server 7b2f0c1d-0000-4000-8000-000000000013 -f auth.json --dry-run -o json`,
		Args:    aicmd.ExactArgs("apiId"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]
			if server == "" {
				return clierr.Usage("--server is required")
			}

			auth, authObj, err := readUpstreamAuth(file)
			if err != nil {
				return err
			}

			data, proxy, err := getStudio(f, id)
			if err != nil {
				return err
			}

			srv, served, err := studioServer(f, "--server", server, toolIDs(proxy))
			if err != nil {
				return err
			}

			body := map[string]any{
				"specification": currentSpec(proxy, toolIDs(proxy)),
				"upstreamAuth":  []any{map[string]any{"catalogSourceId": server, "upstreamAuth": auth}},
			}

			cur := endpointAuth(proxy, served)
			items, notes := upstreamAuthPlan(id, server, authTransition(cur.own, authObj), srv, data, body, len(cur.others))

			// The specification PUT also sets the API tool targets anew:
			// keep them.
			gw, err := upstreamGateway(f, id, gatewayURL, proxy, authObj)
			if err != nil {
				return err
			}

			notes = append(notes, gw.notes...)
			if gw.url != "" {
				items = append(items, gw.item(id))
			}

			if !noDeploy {
				items = append(items, mcpcli.DeployItem(id))

				if notes, err = withStateNote(f, id, notes); err != nil {
					return err
				}
			}

			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, ID: id, Items: items, Notes: notes}

			return w.Run(func() (aicmd.Action, error) {
				return applyUpstreamAuth(f, upstreamAuthWrite{id: id, server: server, auth: authObj, served: served,
					others: cur.others, body: body, noDeploy: noDeploy, label: label, gw: gw})
			})
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	cmd.Flags().StringVar(&server, "server", "", "Catalog MCP server id whose upstream credential is replaced")
	mcpcli.AddFileFlag(cmd, &file, "Upstream auth object (JSON or YAML)")
	cmd.Flags().BoolVar(&noDeploy, "no-deploy", false, "Change the credential without redeploying")
	cmd.Flags().StringVar(&label, "label", "gctl ai mcp-studio upstream-auth", "Deployment label (cut to 32 characters)")
	cmd.Flags().StringVar(&gatewayURL, "gateway-url", "", "URL the studio calls the APIs of its API tools at after the change (default: the one they use now)")
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement, cmdmeta.SurfaceGamma)

	return cmd
}

// readUpstreamAuth reads the upstream auth file and refuses (exit 2, before
// any call) a masked value, a missing type and a shape its type does not
// take.
func readUpstreamAuth(file string) (json.RawMessage, map[string]any, error) {
	auth, err := mcpcli.ReadDocument(file)
	if err != nil {
		return nil, nil, err
	}

	if err = mcpcli.RejectMasked(auth, "upstream auth file"); err != nil {
		return nil, nil, err
	}

	obj := mcpcli.Object(auth)
	if mcpcli.Str(obj, "type") == "" {
		return nil, nil, clierr.Usage("the upstream auth file needs a type")
	}

	if err = mcpcli.CheckUpstreamAuth(obj); err != nil {
		return nil, nil, err
	}

	return auth, obj, nil
}

// upstreamAuthPlan plans the credential PUT of set-upstream-auth and names
// where the credential goes (server name, endpoint without userinfo or
// query, auth type old -> new) and what it leaves alone.
func upstreamAuthPlan(id, server, transition string, srv map[string]any, before []byte, body map[string]any, others int) ([]aicmd.PlanItem, []string) {
	endpoint := mcpcli.Str(srv, "extensions", "endpoint")
	notes := []string{
		"catalog server: " + mcpcli.Str(srv, "definition", "serverInfo", "name"),
		"upstream endpoint: " + mcpcli.Endpoint(endpoint),
		transition,
	}

	if others > 0 {
		notes = append(notes, fmt.Sprintf("the studio's %d other server endpoint(s) keep their upstream auth (the PUT names only this server)", others))
	}

	return []aicmd.PlanItem{{Action: "replace", Method: "PUT", Path: aim("mcp-studios", id, "specification"), ID: id,
		Description:  "replace the upstream credential for catalog server " + server + ", sent to " + mcpcli.Host(endpoint),
		BeforeDigest: aicmd.BeforeDigest(before), BodyDigest: aicmd.BodyDigest(body)}}, notes
}

// authTransition is the plan note "upstream auth type: old -> new". A secret
// is write-only, so the same type is still a replacement.
func authTransition(own []string, auth map[string]any) string {
	next := mcpcli.Str(auth, "type")
	old := strings.Join(slices.Compact(slices.Sorted(slices.Values(own))), "+")

	if old == next {
		return "upstream auth type: " + next + " (same type; the stored values are replaced)"
	}

	return mcpcli.Transition("upstream auth type", old, next)
}

// studioAuth is the upstream auth type of each endpoint of a studio: own
// for the endpoints that serve the server's tools, others keyed by the tools
// each other endpoint serves.
type studioAuth struct {
	own    []string
	others map[string]string
}

func endpointAuth(proxy map[string]any, served []string) studioAuth {
	a := studioAuth{others: map[string]string{}}

	for _, cfg := range endpointConfigs(proxy) {
		stored, _ := cfg["upstreamAuth"].(map[string]any)

		if servesAny(cfg, served) {
			a.own = append(a.own, mcpcli.AuthType(stored))

			continue
		}

		a.others[endpointKey(cfg)] = endpointAuthType(cfg)
	}

	return a
}

// secretKeys are the upstream auth keys that hold a secret.
var secretKeys = []string{"token", "apiKey", "password", "clientSecret"}

// endpointAuthType is the upstream auth type of an endpoint. The endpoint of
// a workflow tool carries the credentials of its sourceAuth in stepAuth:
// their types, and whether each holds a secret, are added, so a write that
// drops one is seen.
func endpointAuthType(cfg map[string]any) string {
	stored, _ := cfg["upstreamAuth"].(map[string]any)
	t := mcpcli.AuthType(stored)

	steps, ok := cfg["stepAuth"].([]any)
	if !ok {
		return t
	}

	types := make([]string, 0, len(steps))

	for _, raw := range steps {
		m, _ := raw.(map[string]any)
		st := mcpcli.AuthType(m)

		for _, k := range secretKeys {
			if mcpcli.Str(m, k) != "" {
				st += "+secret"

				break
			}
		}

		types = append(types, st)
	}

	return t + " (workflow steps: " + strings.Join(types, ", ") + ")"
}

// endpointKey names an endpoint by the sorted ids of the tools it serves.
func endpointKey(cfg map[string]any) string {
	s, _ := cfg["specification"].(map[string]any)
	items, _ := s["tools"].([]any)
	ids := []string{}

	for _, it := range items {
		m, _ := it.(map[string]any)
		ids = append(ids, mcpcli.Str(m, "id"))
	}

	sort.Strings(ids)

	return strings.Join(ids, ",")
}

// studioServer reads the catalog MCP server named by --server and requires
// that the studio serves at least one of its tools: a wrong id would
// attach the credential to another server's endpoint.
func studioServer(f *factory.Factory, flag, server string, studioTools []string) (map[string]any, []string, error) {
	data, err := f.AI().GetMCPServer(server)
	if err != nil {
		// 404 for an unknown id, 400 for one that is not an id at all.
		var apiErr *client.APIError
		if errors.As(err, &apiErr) && (apiErr.Status == 404 || apiErr.Status == 400) {
			return nil, nil, clierr.Usage("%s %s is not a catalog MCP server", flag, aicmd.Cell(server)).
				WithHint("pass the catalog MCP SERVER id ('gctl ai mcp-server list'), not a source or tool id; a workflow " +
					"tool's upstream credentials are its sourceAuth ('gctl ai workflow-tool update <id> -f <patch>')")
		}

		return nil, nil, err
	}

	page, err := f.AI().ListMCPServerChildren(server, gamma.MCPTools, gamma.ListOpts{All: true})
	if err != nil {
		return nil, nil, err
	}

	served := []string{}

	for _, raw := range page.Items {
		if id := mcpcli.Str(mcpcli.Object(raw), "id"); slices.Contains(studioTools, id) {
			served = append(served, id)
		}
	}

	if len(served) > 0 {
		return mcpcli.Object(data), served, nil
	}

	return nil, nil, clierr.Usage("the studio serves none of the tools of catalog server %s", aicmd.Cell(server)).
		WithHint("pass the id of a catalog MCP server whose tools the studio serves")
}

// withStateNote appends the current deployment state to the notes of a plan
// that redeploys.
func withStateNote(f *factory.Factory, id string, notes []string) ([]string, error) {
	state, err := f.AI().DeploymentState(id)
	if err != nil {
		return nil, err
	}

	return append(notes, mcpcli.DeploymentStateNote(state)), nil
}

// upstreamAuthWrite is one confirmed set-upstream-auth.
type upstreamAuthWrite struct {
	id, server, label string
	auth              map[string]any
	served            []string
	others            map[string]string
	body              map[string]any
	noDeploy          bool
	gw                gatewayPlan
}

func applyUpstreamAuth(f *factory.Factory, w upstreamAuthWrite) (aicmd.Action, error) {
	if _, err := f.AI().SetMCPStudioSpecification(w.id, w.body); err != nil {
		return aicmd.Action{}, err
	}

	fields := map[string]any{}

	// Rewrites the API tool targets back, deploys, reads them back.
	state, err := w.gw.apply(f, w.id, w.noDeploy, w.label, fields)
	if err != nil {
		return aicmd.Action{}, err
	}

	after, err := f.AI().GetMCPProxy(w.id)
	if err != nil {
		return aicmd.Action{}, err
	}

	if err = upstreamAuthReadBack(mcpcli.Object(after), w); err != nil {
		return aicmd.Action{}, err
	}

	fields["server"], fields["upstreamAuthType"], fields["deploymentState"] = w.server, mcpcli.Str(w.auth, "type"), state
	fields["otherEndpointsKept"] = len(w.others)

	return aicmd.Action{ID: w.id, Status: "upstream-auth-updated", Fields: fields}, nil
}

// upstreamAuthReadBack requires every endpoint that serves the server's
// tools to show the auth that was sent (type, non-secret keys, a stored
// secret), and every other endpoint to keep its auth type: another server's
// endpoint with the same type proves nothing, and the PUT must not touch it.
func upstreamAuthReadBack(after map[string]any, w upstreamAuthWrite) error {
	found := false

	for _, cfg := range endpointConfigs(after) {
		stored, _ := cfg["upstreamAuth"].(map[string]any)

		if !servesAny(cfg, w.served) {
			key := endpointKey(cfg)
			if before, ok := w.others[key]; ok && before != endpointAuthType(cfg) {
				return mcpcli.ReadbackMismatch("another server's endpoint changed its upstream auth from %s to %s",
					aicmd.Cell(before), aicmd.Cell(endpointAuthType(cfg)))
			}

			continue
		}

		if diff := mcpcli.UpstreamAuthDiff(w.auth, stored); diff != "" {
			return mcpcli.ReadbackMismatch("the endpoint of catalog server %s does not show the upstream auth sent (%s)",
				aicmd.Cell(w.server), aicmd.Cell(diff))
		}

		found = true
	}

	if !found {
		return mcpcli.ReadbackMismatch("no studio endpoint serves the tools of catalog server %s", aicmd.Cell(w.server))
	}

	return nil
}
