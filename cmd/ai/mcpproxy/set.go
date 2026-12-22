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

package mcpproxy

import (
	"encoding/json"
	"slices"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/mcpcli"
)

// hitlFeature is the licence feature human approval needs.
const hitlFeature = "gamma-aim-hitl"

// upstreamAuthOf returns the upstream auth object of the first endpoint.
func upstreamAuthOf(proxy map[string]any) map[string]any {
	groups, _ := proxy["endpointGroups"].([]any)
	for _, g := range groups {
		gm, _ := g.(map[string]any)
		eps, _ := gm["endpoints"].([]any)

		for _, e := range eps {
			em, _ := e.(map[string]any)
			cfg, _ := em["configuration"].(map[string]any)

			if ua, ok := cfg["upstreamAuth"].(map[string]any); ok {
				return ua
			}
		}
	}

	return map[string]any{}
}

func newSetConnectionCmd(f *factory.Factory) *cobra.Command {
	var (
		opts     aicmd.ConfirmOpts
		file     string
		noDeploy bool
		label    string
	)

	cmd := &cobra.Command{
		Use:   "set-connection <apiId>",
		Short: "Replace the upstream connection of an MCP proxy",
		Long: "Replace the upstream server URL and credential of a PROXY-mode MCP proxy, then redeploy it. The file " +
			"holds {serverUrl?, upstreamAuth, sharedConfiguration?}; serverUrl defaults to the current one. The " +
			"upstreamAuth type is none, bearer {token}, api-key {apiKeyHeader, apiKey} or basic {username, password}; " +
			"passthrough is accepted but stored as none on a proxy (AIM keeps no credential for either; gctl does not " +
			"check what the gateway then sends upstream), and " +
			"elicitation-oauth is refused by the server for a proxy (studios only). Credentials " +
			"come only from the file. A studio has no connection: use 'gctl ai mcp-studio set-upstream-auth'. " +
			"Because secrets are write-only, every run sends the PUT (it is not detected as a no-op).",
		Example: `  gctl ai mcp-proxy set-connection 2f1c0e5a-0000-4000-8000-000000000001 -f connection.json --dry-run -o json`,
		Args:    aicmd.ExactArgs("apiId"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]

			doc, err := mcpcli.ReadDocument(file)
			if err != nil {
				return err
			}

			if err = mcpcli.RejectMasked(doc, "connection file"); err != nil {
				return err
			}

			data, proxy, err := getProxy(f, id)
			if err != nil {
				return err
			}

			if err = mcpcli.RequireMode(proxy, "PROXY"); err != nil {
				return err
			}

			body := mcpcli.Object(doc)
			if _, ok := body["upstreamAuth"].(map[string]any); !ok {
				return clierr.Usage("the connection file needs an upstreamAuth object")
			}

			oldURL := mcpcli.Str(proxy, "serverUrl")
			if mcpcli.Str(body, "serverUrl") == "" {
				body["serverUrl"] = oldURL
			}

			// The current URL comes from a redacted read: a URL that carries a
			// credential reads back masked and must not be sent back as is.
			if err = mcpcli.RefuseMaskedMerge(body, "serverUrl"); err != nil {
				return err
			}

			items, notes, err := connectionPlan(f, id, proxy, data, body, noDeploy)
			if err != nil {
				return err
			}

			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, ID: id, Items: items, Notes: notes}

			return w.Run(func() (aicmd.Action, error) { return applyConnection(f, id, body, noDeploy, label) })
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	mcpcli.AddFileFlag(cmd, &file, "Connection document (JSON or YAML) with the upstream credential")
	cmd.Flags().BoolVar(&noDeploy, "no-deploy", false, "Change the connection without redeploying")
	cmd.Flags().StringVar(&label, "label", defaultLabel+" connection", "Deployment label (cut to 32 characters)")
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement, cmdmeta.SurfaceGamma)

	return cmd
}

// connectionPlan is the plan of set-connection: the PUT (bound to the
// before-state and the body), the redeploy unless --no-deploy, and notes
// that name where the credential goes.
func connectionPlan(f *factory.Factory, id string, proxy map[string]any, before []byte, body map[string]any, noDeploy bool) ([]aicmd.PlanItem, []string, error) {
	newType := mcpcli.Str(body, "upstreamAuth", "type")
	notes := connectionNotes(mcpcli.Str(proxy, "serverUrl"), mcpcli.Str(body, "serverUrl"), mcpcli.Str(upstreamAuthOf(proxy), "type"), newType)

	if newType == "passthrough" {
		notes = append(notes, passthroughNote)
	}

	items := []aicmd.PlanItem{{Action: "replace", Method: "PUT", Path: aim("mcp-proxies", id, "connection"), ID: id,
		Description:  "replace the upstream credential, sent to " + mcpcli.Host(mcpcli.Str(body, "serverUrl")),
		BeforeDigest: aicmd.BeforeDigest(before), BodyDigest: aicmd.BodyDigest(body)}}
	if noDeploy {
		return items, notes, nil
	}

	notes, err := withStateNote(f, id, notes)

	return append(items, mcpcli.DeployItem(id)), notes, err
}

func applyConnection(f *factory.Factory, id string, body map[string]any, noDeploy bool, label string) (aicmd.Action, error) {
	if _, err := f.AI().SetMCPProxySection(id, gamma.MCPSectionConnection, body); err != nil {
		return aicmd.Action{}, err
	}

	state, err := redeploy(f, id, noDeploy, label)
	if err != nil {
		return aicmd.Action{}, err
	}

	_, after, err := getProxy(f, id)
	if err != nil {
		return aicmd.Action{}, err
	}

	wantType := mcpcli.ProxyAuthType(mcpcli.Str(body, "upstreamAuth", "type"))
	gotType := mcpcli.AuthType(upstreamAuthOf(after))

	if mcpcli.Str(after, "serverUrl") != mcpcli.Str(body, "serverUrl") || gotType != wantType {
		return aicmd.Action{}, mcpcli.ReadbackMismatch("serverUrl or upstreamAuth.type differs from the file")
	}

	return aicmd.Action{ID: id, Status: "connection-updated", Fields: map[string]any{
		"serverUrl": mcpcli.Str(after, "serverUrl"), "upstreamAuthType": gotType, "deploymentState": state}}, nil
}

// passthroughNote is the plan note of a passthrough connection: AIM stores
// it as none on a PROXY-mode proxy (product gap). It says only what is
// stored: what the gateway forwards upstream with such a connection is not
// proved.
const passthroughNote = "on a proxy, passthrough is stored as none: the stored connection holds no credential, and the " +
	"read-back shows none (what the gateway forwards upstream is not checked here)"

// connectionNotes show where the credential goes: the upstream endpoint
// and the auth type, old and new. Userinfo and query are never shown.
func connectionNotes(oldURL, newURL, oldType, newType string) []string {
	notes := []string{
		mcpcli.Transition("upstream endpoint", mcpcli.Endpoint(oldURL), mcpcli.Endpoint(newURL)),
		mcpcli.Transition("upstream auth type", orNone(oldType), orNone(newType)),
	}

	if mcpcli.Host(oldURL) != mcpcli.Host(newURL) {
		notes = append(notes, "the credential will be sent to a different host: "+mcpcli.Host(newURL))
	}

	return notes
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}

	return s
}

// withStateNote appends the current deployment state to the notes of a plan
// that redeploys (pending changes of another actor go out with it).
func withStateNote(f *factory.Factory, id string, notes []string) ([]string, error) {
	state, err := f.AI().DeploymentState(id)
	if err != nil {
		return nil, err
	}

	return append(notes, mcpcli.DeploymentStateNote(state)), nil
}

// redeploy deploys unless noDeploy, and returns the observed state.
func redeploy(f *factory.Factory, id string, noDeploy bool, label string) (string, error) {
	if noDeploy {
		return f.AI().DeploymentState(id)
	}

	return mcpcli.Deploy(f, id, label)
}

var sections = map[string]gamma.MCPProxySection{
	"entrypoints":       gamma.MCPSectionEntrypoints,
	"protocol-versions": gamma.MCPSectionProtocolVersions,
}

// sectionKeys are the keys a section's PUT body may carry.
var sectionKeys = map[gamma.MCPProxySection][]string{
	gamma.MCPSectionEntrypoints:      {"contextPath"},
	gamma.MCPSectionProtocolVersions: {"supportedProtocolVersions", "endpointProtocolVersions"},
}

func newSetCmd(f *factory.Factory) *cobra.Command {
	var (
		opts          aicmd.ConfirmOpts
		file, section string
		noDeploy      bool
		label         string
	)

	cmd := &cobra.Command{
		Use:   "set <apiId>",
		Short: "Replace one section of an MCP proxy or studio (flows: rate limits and other policies)",
		Long: "Replace one section of an MCP proxy (PROXY or STUDIO mode) and redeploy it: entrypoints ({contextPath}), " +
			"protocol-versions ({supportedProtocolVersions, endpointProtocolVersions}), flows ({flows, flowExecution?}, " +
			"the shape 'gctl ai mcp-proxy get <apiId> --section flows -o json' prints, or a list of flows) or analytics (the analytics object: logging, " +
			"tracing, sampling). A file equal to the current section changes nothing. " + apiDefSetHelp,
		Example: `  gctl ai mcp-proxy set 2f1c0e5a-0000-4000-8000-000000000001 --section entrypoints -f entrypoints.json
  gctl ai mcp-proxy set 2f1c0e5a-0000-4000-8000-000000000001 --section protocol-versions -f versions.json --dry-run -o json
  gctl ai mcp-proxy set 2f1c0e5a-0000-4000-8000-000000000001 --section flows -f flows.json --dry-run -o json`,
		Args: aicmd.ExactArgs("apiId"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]

			if slices.Contains(kit.APIDefSections, section) {
				return runAPIDefSet(f, c, opts, id, section, file, noDeploy, label)
			}

			sec, body, err := sectionBody(section, file)
			if err != nil {
				return err
			}

			data, proxy, err := getProxy(f, id)
			if err != nil {
				return err
			}

			unchanged := !sectionDiffers(proxy, body)
			notes := []string{}

			items := []aicmd.PlanItem{{Action: "update", Method: "PUT", Path: aim("mcp-proxies", id, string(sec)), ID: id,
				BeforeDigest: aicmd.BeforeDigest(data), BodyDigest: aicmd.BodyDigest(body)}}
			if !noDeploy {
				items = append(items, mcpcli.DeployItem(id))

				if !unchanged {
					if notes, err = withStateNote(f, id, notes); err != nil {
						return err
					}
				}
			}

			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, ID: id, Items: items, Notes: notes, Unchanged: unchanged}

			return w.Run(func() (aicmd.Action, error) { return applySection(f, id, section, sec, body, noDeploy, label) })
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	mcpcli.AddFileFlag(cmd, &file, "Section document (JSON or YAML)")
	cmd.Flags().StringVar(&section, "section", "", "Section to replace: entrypoints, protocol-versions, flows or analytics")
	cmd.Flags().BoolVar(&noDeploy, "no-deploy", false, "Change the section without redeploying")
	cmd.Flags().StringVar(&label, "label", defaultLabel+" set", "Deployment label (cut to 32 characters)")
	cmdmeta.FlagEnum(cmd, "section", "entrypoints", "protocol-versions", "flows", "analytics")
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.SecurityRelevant(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement, cmdmeta.SurfaceGamma)

	return cmd
}

// sectionBody reads the -f file of `set` and keeps the keys of the section.
func sectionBody(section, file string) (gamma.MCPProxySection, map[string]any, error) {
	sec, ok := sections[section]
	if !ok {
		return "", nil, clierr.Usage("invalid --section %q", clierr.Sanitize(section)).
			WithHint("allowed values are entrypoints, protocol-versions, flows, analytics (use set-connection for the connection)")
	}

	doc, err := mcpcli.ReadDocument(file)
	if err != nil {
		return "", nil, err
	}

	body := map[string]any{}
	in := mcpcli.Object(doc)

	for _, k := range sectionKeys[sec] {
		if v, ok := in[k]; ok {
			body[k] = v
		}
	}

	if len(body) == 0 {
		return "", nil, clierr.Usage("the file sets none of the %s keys %v", section, sectionKeys[sec])
	}

	if ctx, ok := body["contextPath"].(string); ok {
		body["contextPath"] = normPath(ctx)
	}

	return sec, body, nil
}

func applySection(f *factory.Factory, id, section string, sec gamma.MCPProxySection, body map[string]any, noDeploy bool, label string) (aicmd.Action, error) {
	if _, err := f.AI().SetMCPProxySection(id, sec, body); err != nil {
		return aicmd.Action{}, err
	}

	state, err := redeploy(f, id, noDeploy, label)
	if err != nil {
		return aicmd.Action{}, err
	}

	_, after, err := getProxy(f, id)
	if err != nil {
		return aicmd.Action{}, err
	}

	if sectionDiffers(after, body) {
		return aicmd.Action{}, mcpcli.ReadbackMismatch("the %s section does not show the change", section)
	}

	return aicmd.Action{ID: id, Status: "updated", Fields: map[string]any{"section": section, "deploymentState": state}}, nil
}

// sectionDiffers reports whether a proxy differs from the section body on
// any key the body sets. Version lists compare as sets.
func sectionDiffers(proxy, body map[string]any) bool {
	for k, want := range body {
		have := proxy[k]

		wl, wok := want.([]any)
		hl, hok := have.([]any)

		if wok && hok {
			if !sameSet(wl, hl) {
				return true
			}

			continue
		}

		if mcpcli.Changed(have, want) {
			return true
		}
	}

	return false
}

func sameSet(a, b []any) bool {
	as, bs := strs(a), strs(b)
	slices.Sort(as)
	slices.Sort(bs)

	return slices.Equal(as, bs)
}

func strs(v []any) []string {
	out := make([]string, 0, len(v))
	for _, x := range v {
		b, _ := json.Marshal(x)
		out = append(out, string(b))
	}

	return out
}

func newHumanApprovalSetCmd(f *factory.Factory, enable bool) *cobra.Command {
	var opts aicmd.ConfirmOpts

	use, short, status := "enable <apiId>", "Turn on human approval for an MCP proxy and redeploy", "human-approval-enabled"
	if !enable {
		use, short, status = "disable <apiId>", "Turn off human approval for an MCP proxy", "human-approval-disabled"
	}

	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Long: "Turn human-in-the-loop approval of tool calls on or off for an MCP proxy. The server deploys the API " +
			"itself on this change, pending changes included, even when it was never deployed (a proxy created with " +
			"--no-deploy goes live); the plan shows the current deployment state. Enabling needs the " + hitlFeature +
			" licence feature: without it the command exits 8 without any change. Disabling removes a control, so it " +
			"is dangerous. A proxy already in the requested state is left alone (no token needed, no write).",
		Example: "  gctl ai mcp-proxy human-approval " + use[:len(use)-len(" <apiId>")] +
			" 2f1c0e5a-0000-4000-8000-000000000001 --dry-run -o json",
		Args: aicmd.ExactArgs("apiId"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]

			if enable {
				if err := requireLicence(f); err != nil {
					return err
				}
			}

			data, err := f.AI().GetMCPProxyHumanApproval(id)
			if err != nil {
				return err
			}

			cur := mcpcli.Object(data)
			if mcpcli.Bool(cur, "managedByAutomation") {
				return clierr.Conflict("human approval of this proxy is managed by the Automation API").
					WithHint("change it in the declaration and apply it with 'gctl ai apply'")
			}

			unchanged := mcpcli.Bool(cur, "enabled") == enable
			notes := []string{}

			if !unchanged {
				if notes, err = withStateNote(f, id, notes); err != nil {
					return err
				}
			}

			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, ID: id, Unchanged: unchanged, Notes: notes,
				Items: []aicmd.PlanItem{{Action: "update", Method: "PUT", Path: aim("mcp-proxies", id, "human-approval"), ID: id,
					BeforeDigest: aicmd.BeforeDigest(data), BodyDigest: aicmd.BodyDigest(map[string]bool{"enabled": enable}),
					Description: "the server redeploys the API"}}}

			return w.Run(func() (aicmd.Action, error) { return applyHumanApproval(f, id, enable, status) })
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	if enable {
		cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	} else {
		cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	}

	cmdmeta.Idempotent(cmd, true)

	return cmd
}

func applyHumanApproval(f *factory.Factory, id string, enable bool, status string) (aicmd.Action, error) {
	resp, err := f.AI().SetMCPProxyHumanApproval(id, enable)
	if err != nil {
		return aicmd.Action{}, err
	}

	after, err := f.AI().GetMCPProxyHumanApproval(id)
	if err != nil {
		return aicmd.Action{}, err
	}

	got := mcpcli.Bool(mcpcli.Object(after), "enabled")
	if got != enable {
		return aicmd.Action{}, mcpcli.ReadbackMismatch("enabled is %t", got)
	}

	state, err := f.AI().DeploymentState(id)
	if err != nil {
		return aicmd.Action{}, err
	}

	fields := map[string]any{"enabled": got, "deploymentState": state}
	if refusal := mcpcli.Str(mcpcli.Object(resp), "deploymentRefusal"); refusal != "" {
		fields["deploymentRefusal"] = refusal
	}

	return aicmd.Action{ID: id, Status: status, Fields: fields}, nil
}

// requireLicence refuses (exit 8, before any write) when the platform
// licence lacks the human-approval feature.
func requireLicence(f *factory.Factory) error {
	data, err := f.AI().Settings()
	if err != nil {
		return err
	}

	var s struct {
		LicensedFeatures []string `json:"licensedFeatures"`
	}

	_ = json.Unmarshal(data, &s)

	if !slices.Contains(s.LicensedFeatures, hitlFeature) {
		return clierr.Unsupported("human approval needs the %s licence feature, which this installation lacks", hitlFeature)
	}

	return nil
}

// apiDefSetHelp is the help paragraph of the flows and analytics sections.
const apiDefSetHelp = "The flows and analytics sections are written on the management v2 API definition (PUT with " +
	"If-Match; the rest of the definition is sent back as read): AIM has no route for them. A flows body without " +
	"flowExecution keeps the stored one; plan flows are not set here ('gctl apim plan update'). The plan is dangerous " +
	"(confirm token) when the change adds, enables, removes, disables or changes any policy step (an authz PEP " +
	"included), or the selectors or condition of the flow that holds an enabled step (as for a flows change in " +
	"'gctl ai apply'; a step that can send request data to another host, run a script or set identity says so), " +
	"changes the flow execution, turns analytics off, or makes logging record headers or payloads. A new flow with " +
	"no step stays a write. For these two sections the proxy is deployed afterwards only when it was " +
	"DEPLOYED before the change (so no earlier pending change is published with it), unless --no-deploy."

// runAPIDefSet is `set --section flows|analytics`: the management v2
// definition, read, compared, written with If-Match and read back.
func runAPIDefSet(f *factory.Factory, c *cobra.Command, opts aicmd.ConfirmOpts, id, section, file string, noDeploy bool, label string) error {
	body, err := kit.ReadBody(f, file)
	if err != nil {
		return err
	}

	if _, _, err = getProxy(f, id); err != nil {
		return err
	}

	sec, err := kit.APIDefSection(f, id, section)
	if err != nil {
		return err
	}

	return kit.RunAPIDefSet(f, c, opts, id, sec, body, kit.APIDefSet{Kind: "McpProxy", NoDeploy: noDeploy,
		Deploy: func() (string, error) { return mcpcli.Deploy(f, id, label) }})
}
