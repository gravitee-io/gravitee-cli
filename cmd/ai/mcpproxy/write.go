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
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/mcpcli"
)

const defaultLabel = "gctl ai mcp-proxy"

func aim(segs ...string) string { return mcpcli.Path(mcpcli.AIM, segs...) }

// getProxy reads a proxy and decodes it.
func getProxy(f *factory.Factory, id string) ([]byte, map[string]any, error) {
	data, err := f.AI().GetMCPProxy(id)
	if err != nil {
		return nil, nil, err
	}

	return data, mcpcli.Object(data), nil
}

// syncClock is the clock of --wait-gateways (a seam for tests).
var syncClock = apim.SyncWait{}

// gatewayWait holds --wait-gateways, --timeout and --sync-margin.
type gatewayWait struct {
	enabled         bool
	timeout, margin time.Duration
}

func addGatewayWaitFlags(cmd *cobra.Command, g *gatewayWait) {
	cmd.Flags().BoolVar(&g.enabled, "wait-gateways", false, "After the deploy, wait until the running gateways that deploy the API have synced")
	cmd.Flags().DurationVar(&g.timeout, "timeout", time.Minute, "Maximum time --wait-gateways waits")
	cmd.Flags().DurationVar(&g.margin, "sync-margin", apim.DefaultSyncMargin, "How long after the deployment a gateway heartbeat counts as synced")
}

func (g gatewayWait) check(c *cobra.Command) error {
	if !g.enabled && (c.Flags().Changed("timeout") || c.Flags().Changed("sync-margin")) {
		return clierr.Usage("--timeout and --sync-margin apply to --wait-gateways only")
	}

	if g.enabled && (g.timeout <= 0 || g.margin <= 0) {
		return clierr.Usage("--timeout and --sync-margin must be positive")
	}

	return nil
}

// wait adds gatewaySync to the fields and prints a hint on stderr when the
// pickup cannot be confirmed. Nothing without --wait-gateways.
func (g gatewayWait) wait(f *factory.Factory, id string, fields map[string]any) {
	if !g.enabled {
		return
	}

	w := syncClock
	w.Timeout, w.Margin = g.timeout, g.margin
	rep := w.WaitDeployed(f.APIM(), id)
	fields["gatewaySync"] = rep

	if h := apim.SyncHint(rep); h != "" {
		aicmd.NewPrinter(f).Hint("%s", h)
	}
}

func newDeployCmd(f *factory.Factory) *cobra.Command {
	var (
		opts  aicmd.ConfirmOpts
		label string
		force bool
		gw    gatewayWait
	)

	cmd := &cobra.Command{
		Use:   "deploy <apiId>",
		Short: "Deploy the pending changes of an MCP proxy",
		Long: "Deploy an MCP proxy (POST management v2 deployments) and report the observed deployment state. " +
			"An API that is already DEPLOYED is left alone unless --force is given. The label is cut to 32 characters. " +
			"The gateways pick a deployment up on their next sync (every 5 s by default), so a call right after the " +
			"deploy can still reach the previous definition. --wait-gateways then waits (up to --timeout) until every " +
			"running gateway that deploys the API (by its sharding tags) reports a heartbeat --sync-margin after the " +
			"deployment, and adds gatewaySync to the result; when that cannot be confirmed (no gateway deploys it, a " +
			"stale heartbeat, the timeout) a hint goes to stderr and the exit code stays 0. A heartbeat shows the " +
			"gateway was running, not that it loaded the deployment.",
		Example: `  gctl ai mcp-proxy deploy 2f1c0e5a-0000-4000-8000-000000000001
  gctl ai mcp-proxy deploy 2f1c0e5a-0000-4000-8000-000000000001 --label "rotate upstream" --dry-run -o json
  gctl ai mcp-proxy deploy 2f1c0e5a-0000-4000-8000-000000000001 --force --wait-gateways -o json`,
		Args: aicmd.ExactArgs("apiId"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]

			if err := gw.check(c); err != nil {
				return err
			}

			state, err := f.AI().DeploymentState(id)
			if err != nil {
				return err
			}

			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, ID: id, Unchanged: state == "DEPLOYED" && !force,
				Items: []aicmd.PlanItem{mcpcli.DeployItem(id)},
				Notes: []string{"current deploymentState: " + state, "label: " + gamma.TruncateLabel(label)}}

			return w.Run(func() (aicmd.Action, error) {
				after, err := mcpcli.Deploy(f, id, label)
				if err != nil {
					return aicmd.Action{}, err
				}

				if after != "DEPLOYED" {
					return aicmd.Action{}, mcpcli.ReadbackMismatch("deploymentState is %s after the deployment", aicmd.Cell(after))
				}

				fields := map[string]any{"deploymentState": after}
				gw.wait(f, id, fields)

				return aicmd.Action{ID: id, Status: "deployed", Fields: fields}, nil
			})
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	cmd.Flags().StringVar(&label, "label", defaultLabel+" deploy", "Deployment label (cut to 32 characters)")
	cmd.Flags().BoolVar(&force, "force", false, "Deploy even when the API is already DEPLOYED")
	addGatewayWaitFlags(cmd, &gw)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement, cmdmeta.SurfaceGamma)

	return cmd
}

func newDeleteCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "delete <apiId>",
		Short: "Delete an MCP proxy and its backing API",
		Long: "Delete an MCP proxy (PROXY or STUDIO mode). The backing APIM API and its plans are deleted with it; " +
			"the plan shows the cascade.",
		Example: `  gctl ai mcp-proxy delete 2f1c0e5a-0000-4000-8000-000000000001 --dry-run -o json
  gctl ai mcp-proxy delete 2f1c0e5a-0000-4000-8000-000000000001 --confirm <token>`,
		Args: aicmd.ExactArgs("apiId"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]

			data, proxy, err := getProxy(f, id)
			if err != nil {
				return err
			}

			plans := 0
			if raw, err := f.AI().APIPlans(id); err == nil {
				var p struct {
					Data []json.RawMessage `json:"data"`
				}

				if json.Unmarshal(raw, &p) == nil {
					plans = len(p.Data)
				}
			}

			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, ID: id,
				Items: []aicmd.PlanItem{{Action: "delete", Method: "DELETE", Path: aim("mcp-proxies", id), Kind: "McpProxy",
					ID: id, BeforeDigest: aicmd.BeforeDigest(data)}},
				Notes: []string{fmt.Sprintf("cascade: deletes the %s-mode proxy, its backing API %s and its %d plan(s)",
					mcpcli.Str(proxy, "mode"), id, plans)}}

			return w.Run(func() (aicmd.Action, error) {
				if err := f.AI().DeleteMCPProxy(id); err != nil {
					return aicmd.Action{}, err
				}

				_, err := f.AI().GetMCPProxy(id)
				if err = mcpcli.ExpectGone(err, "the MCP proxy"); err != nil {
					return aicmd.Action{}, err
				}

				return aicmd.Action{ID: id, Status: "deleted",
					Fields: map[string]any{"cascade": map[string]any{"apiId": id, "plans": plans}}}, nil
			})
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement, cmdmeta.SurfaceGamma)

	return cmd
}

func newFgaGroup(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("fga", "Enable or disable fine-grained authorization on a studio or proxy")
	cmd.AddCommand(newFgaCmd(f, true), newFgaCmd(f, false))

	return cmd
}

func newFgaCmd(f *factory.Factory, enable bool) *cobra.Command {
	var (
		opts     aicmd.ConfirmOpts
		noDeploy bool
		label    string
	)

	use, short, status := "enable <apiId>", "Enable FGA on an MCP studio or proxy and redeploy", "fga-enabled"
	if !enable {
		use, short, status = "disable <apiId>", "Disable FGA on an MCP studio or proxy and redeploy", "fga-disabled"
	}

	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Long: "Turn fine-grained authorization (the authz PEP step) on or off for an MCP studio, then redeploy it. " +
			"Until the redeploy, calls are not governed by the new setting: with --no-deploy the result says " +
			"governed:false. A PROXY-mode proxy has no AIM FGA switch: on one, enable writes the flows FGA uses on a " +
			"studio (the authz PEP on tools/call, the authz list filter on tools/list) first in its API flows through " +
			"management v2, and disable removes them; both are dangerous there, and the result says via:flows. FGA decides on " +
			"the user a call carries (a JWT or OAuth2 plan): a call through an API key, keyless or mTLS plan carries " +
			"none and is denied by default, so enable counts the live subscriptions of those plans and warns (plan " +
			"note and stderr) when any would lose access.",
		Example: fmt.Sprintf(`  gctl ai mcp-proxy fga %s 2f1c0e5a-0000-4000-8000-000000000001 --dry-run -o json
  gctl ai mcp-proxy fga %s 2f1c0e5a-0000-4000-8000-000000000001 --confirm <token>`, strings.Fields(use)[0], strings.Fields(use)[0]),
		Args: aicmd.ExactArgs("apiId"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]

			data, proxy, err := getProxy(f, id)
			if err != nil {
				return err
			}

			if mcpcli.Str(proxy, "mode") == "PROXY" {
				return runProxyFga(f, c, opts, id, proxy, enable, noDeploy, label, status)
			}

			return runStudioFga(f, c, opts, id, data, proxy, enable, noDeploy, label, status)
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	cmd.Flags().BoolVar(&noDeploy, "no-deploy", false, "Change the setting without redeploying (governed stays false)")
	cmd.Flags().StringVar(&label, "label", defaultLabel+" fga", "Deployment label (cut to 32 characters)")
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement, cmdmeta.SurfaceGamma)

	if enable {
		cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
		cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
		cmdmeta.SecurityRelevant(cmd)
	} else {
		cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	}

	cmdmeta.Idempotent(cmd, true)

	return cmd
}

// runStudioFga turns FGA on or off on an MCP studio through the AIM switch.
func runStudioFga(f *factory.Factory, c *cobra.Command, opts aicmd.ConfirmOpts, id string, data []byte, proxy map[string]any,
	enable, noDeploy bool, label, status string) error {
	if err := mcpcli.RequireMode(proxy, "STUDIO"); err != nil {
		return err
	}

	state, err := f.AI().DeploymentState(id)
	if err != nil {
		return err
	}

	items := []aicmd.PlanItem{{Action: "update", Method: "PUT", Path: aim("mcp-studios", id, "fga"), ID: id,
		BeforeDigest: aicmd.BeforeDigest(data), BodyDigest: aicmd.BodyDigest(map[string]bool{"enabled": enable})}}
	notes := []string{}

	if !noDeploy {
		items = append(items, mcpcli.DeployItem(id))
		notes = append(notes, mcpcli.DeploymentStateNote(state))
	}

	fgaNotes, warns, err := fgaPlanNotes(f, id, proxy, enable)
	if err != nil {
		return err
	}

	for _, n := range warns {
		aicmd.NewPrinter(f).Warn("%s", n)
	}

	w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, ID: id, Items: items, Notes: append(notes, fgaNotes...),
		Unchanged: mcpcli.Bool(proxy, "fgaEnabled") == enable && (state == "DEPLOYED" || noDeploy)}

	return w.Run(func() (aicmd.Action, error) { return applyFga(f, id, enable, noDeploy, label, status) })
}

func applyFga(f *factory.Factory, id string, enable, noDeploy bool, label, status string) (aicmd.Action, error) {
	if _, err := f.AI().SetMCPStudioFGA(id, enable); err != nil {
		return aicmd.Action{}, err
	}

	after, err := redeploy(f, id, noDeploy, label)
	if err != nil {
		return aicmd.Action{}, err
	}

	_, observed, err := getProxy(f, id)
	if err != nil {
		return aicmd.Action{}, err
	}

	fga := mcpcli.Bool(observed, "fgaEnabled")
	if fga != enable {
		return aicmd.Action{}, mcpcli.ReadbackMismatch("fgaEnabled is %t", fga)
	}

	if noDeploy {
		aicmd.NewPrinter(f).Warn("not redeployed: the gateway still runs the previous setting until 'gctl ai mcp-proxy deploy %s'", id)
	}

	return aicmd.Action{ID: id, Status: status, Fields: map[string]any{
		"fgaEnabled": fga, "deploymentState": after, "governed": fga && after == "DEPLOYED"}}, nil
}

// planSecurity maps --plan-security to the AIM plan security object; jwt
// and oauth2 take their configuration from --plan-config-file.
var planSecurity = map[string]map[string]any{
	"api-key": {"type": "API_KEY", "configuration": map[string]any{"source": "HEADER"}},
	"keyless": {"type": "KEYLESS"},
	"jwt":     {"type": "JWT"},
	"oauth2":  {"type": "OAUTH2"},
}

// configuredSecurity are the --plan-security values that need
// --plan-config-file.
var configuredSecurity = map[string]bool{"jwt": true, "oauth2": true}

// createFlags are the flag form of an MCP proxy create.
type createFlags struct {
	file, name, description, contextPath, serverURL, authFile, planSecurity, planName, planConfigFile string
	protocolVersions, tags                                                                            []string
	noDeploy                                                                                          bool
}

// planConfig reads --plan-config-file: one JSON or YAML object, no masked
// value, every URL host checked like 'ai plan create', and the shared keys
// registered with the scrubber.
func (cf *createFlags) planConfig() (map[string]any, error) {
	if !configuredSecurity[cf.planSecurity] {
		if cf.planConfigFile != "" {
			return nil, clierr.Usage("--plan-config-file applies to --plan-security jwt or oauth2 only")
		}

		return nil, nil
	}

	if cf.planConfigFile == "" {
		return nil, clierr.Usage("--plan-security %s needs --plan-config-file with the security configuration", cf.planSecurity).
			WithHint("the same configuration 'gctl ai plan create --security " + cf.planSecurity + " --config-file' takes")
	}

	doc, err := mcpcli.ReadDocument(cf.planConfigFile)
	if err != nil {
		return nil, err
	}

	if err = mcpcli.RejectMasked(doc, "plan configuration file"); err != nil {
		return nil, err
	}

	conf, err := kit.Object(doc)
	if err != nil {
		return nil, clierr.Usage("the plan configuration file must hold a JSON or YAML object")
	}

	if err = mcpcli.CheckURLHosts("--plan-config-file", conf); err != nil {
		return nil, err
	}

	gamma.RegisterPlanSharedKeys(conf)

	return conf, nil
}

// security is the security object of the plan of a flag-form create.
func (cf *createFlags) security() (map[string]any, error) {
	base, ok := planSecurity[cf.planSecurity]
	if !ok {
		return nil, clierr.Usage("invalid --plan-security %q", clierr.Sanitize(cf.planSecurity)).
			WithHint("allowed values are api-key, keyless, jwt, oauth2")
	}

	sec := map[string]any{}
	for k, v := range base {
		sec[k] = v
	}

	conf, err := cf.planConfig()
	if err != nil {
		return nil, err
	}

	if conf != nil {
		sec["configuration"] = conf
	}

	return sec, nil
}

func (cf *createFlags) body() (json.RawMessage, error) {
	if cf.file != "" {
		if cf.name != "" || cf.contextPath != "" || cf.serverURL != "" || cf.authFile != "" || cf.planConfigFile != "" {
			return nil, clierr.Usage("-f cannot be combined with --name, --context-path, --server-url, --upstream-auth-file or --plan-config-file")
		}

		doc, err := mcpcli.ReadDocument(cf.file)
		if err != nil {
			return nil, err
		}

		return doc, mcpcli.RejectMasked(doc, "proxy definition")
	}

	if cf.name == "" || cf.contextPath == "" || cf.serverURL == "" {
		return nil, clierr.Usage("--name, --context-path and --server-url are required (or pass -f <file>)")
	}

	sec, err := cf.security()
	if err != nil {
		return nil, err
	}

	body := map[string]any{
		"name": cf.name, "contextPath": normPath(cf.contextPath), "mode": "PROXY", "serverUrl": cf.serverURL,
		"plans": []any{map[string]any{"name": cf.planName, "security": sec}}, "deploy": !cf.noDeploy,
	}

	if cf.description != "" {
		body["description"] = cf.description
	}

	if len(cf.protocolVersions) > 0 {
		body["supportedProtocolVersions"] = cf.protocolVersions
	}

	if cf.authFile != "" {
		auth, rerr := mcpcli.ReadDocument(cf.authFile)
		if rerr != nil {
			return nil, rerr
		}

		if err = mcpcli.RejectMasked(auth, "upstream auth file"); err != nil {
			return nil, err
		}

		body["upstreamAuth"] = auth
	}

	out, err := json.Marshal(body)

	return out, err
}

// normPath gives a context path its leading slash.
func normPath(p string) string {
	if strings.HasPrefix(p, "/") {
		return p
	}

	return "/" + p
}

func newCreateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		cf   createFlags
	)

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an MCP proxy",
		Long: "Create a PROXY-mode MCP proxy in front of one upstream MCP server, with one plan (API key by default) " +
			"and deploy it. --plan-security jwt or oauth2 takes the security configuration from --plan-config-file (the " +
			"configuration 'gctl ai plan create --config-file' takes, URL hosts checked the same way); the AIM create " +
			"drops some of its keys (a JWT plan's userClaim and useSystemProxy on 4.14), so gctl sets them through " +
			"management v2, reads them back, redeploys and reports planRepaired; a key that does not read back is exit 6. The context path is checked first (exit 6 when it is taken). Upstream credentials come " +
			"only from --upstream-auth-file or -f, never from a flag value. To curate catalog tools into one " +
			"endpoint, use 'gctl ai mcp-studio create'." + mcpcli.TagHelp,
		Example: `  gctl ai mcp-proxy create --name weather --context-path /weather --server-url https://mcp.example.com/mcp
  gctl ai mcp-proxy create --name weather --context-path /weather --server-url https://mcp.example.com/mcp --upstream-auth-file auth.json --dry-run -o json
  gctl ai mcp-proxy create --name weather --context-path /weather --server-url https://mcp.example.com/mcp --plan-security jwt --plan-config-file jwt.json --dry-run -o json
  gctl ai mcp-proxy create -f proxy.json
  gctl ai mcp-proxy create --name weather --context-path /weather --server-url https://mcp.example.com/mcp --tag internal --dry-run -o json`,
		Args: aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error { return runCreate(f, c, opts, &cf) },
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	mcpcli.AddFileFlag(cmd, &cf.file, "Create from this JSON or YAML request body (AIM create shape)")
	cmd.Flags().StringVar(&cf.name, "name", "", "Proxy name")
	cmd.Flags().StringVar(&cf.description, "description", "", "Proxy description")
	cmd.Flags().StringVar(&cf.contextPath, "context-path", "", "Gateway context path, e.g. /weather")
	cmd.Flags().StringVar(&cf.serverURL, "server-url", "", "Upstream MCP server URL")
	cmd.Flags().StringVar(&cf.authFile, "upstream-auth-file", "", "JSON or YAML upstream auth object ({type: bearer|api-key|basic|passthrough|none, …})")
	cmd.Flags().StringVar(&cf.planSecurity, "plan-security", "api-key", "Security of the plan: api-key, keyless, jwt or oauth2")
	cmd.Flags().StringVar(&cf.planConfigFile, "plan-config-file", "", "JSON or YAML security configuration of a jwt or oauth2 plan (required for them)")
	cmd.Flags().StringVar(&cf.planName, "plan-name", "Default", "Name of the plan")
	cmd.Flags().StringSliceVar(&cf.protocolVersions, "protocol-version", nil, "Supported MCP protocol version (repeatable; server default when omitted)")
	cmd.Flags().BoolVar(&cf.noDeploy, "no-deploy", false, "Create without deploying (the proxy stays STOPPED)")
	mcpcli.AddTagFlag(cmd, &cf.tags)
	cmdmeta.FlagEnum(cmd, "plan-security", "api-key", "keyless", "jwt", "oauth2")
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// runCreate plans and runs 'mcp-proxy create'.
func runCreate(f *factory.Factory, c *cobra.Command, opts aicmd.ConfirmOpts, cf *createFlags) error {
	body, err := cf.body()
	if err != nil {
		return err
	}

	keys, err := mcpcli.ResolveTags(f, cf.tags)
	if err != nil {
		return err
	}

	doc := mcpcli.Object(body)
	ctx := mcpcli.Str(doc, "contextPath")

	free, err := f.AI().VerifyMCPPath(ctx)
	if err != nil {
		return err
	}

	if !free {
		return clierr.Conflict("the context path %q is already used", aicmd.Cell(ctx)).
			WithHint("choose another --context-path")
	}

	tier, notes := keylessTier(doc)
	notes = append(notes, "upstream endpoint: "+mcpcli.Endpoint(mcpcli.Str(doc, "serverUrl")))
	notes = append(notes, mcpcli.TagNotes(keys)...)
	deploy := doc["deploy"] != false

	items, more := createItems(doc, body, ctx, keys, deploy)
	notes = append(notes, more...)

	w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, Tier: tier, Items: items, Notes: notes}

	return w.Run(func() (aicmd.Action, error) {
		created, err := f.AI().CreateMCPProxy(body)
		if err != nil {
			return aicmd.Action{}, err
		}

		id := mcpcli.Str(mcpcli.Object(created), "id")
		if err = tagCreated(f, id, keys, deploy); err != nil {
			return aicmd.Action{}, mcpcli.TagFailedAfterCreate(err, id, keys)
		}

		repaired, err := repairCreatedPlans(f, id, doc, deploy, defaultLabel+" plan")
		if err != nil {
			return aicmd.Action{}, err
		}

		a, err := readBackCreated(f, id, "created", nil)
		if err == nil && len(keys) > 0 {
			a.Fields["tags"] = keys
		}

		if err == nil {
			for k, v := range repaired {
				a.Fields[k] = v
			}
		}

		return a, err
	})
}

// createItems are the plan items of a create: the create, the plan repair,
// the sharding tags and the redeploy after them; and the notes of the plan
// repair.
func createItems(doc map[string]any, body json.RawMessage, ctx string, keys []string, deploy bool) ([]aicmd.PlanItem, []string) {
	items := []aicmd.PlanItem{{Action: "create", Method: "POST", Path: aim("mcp-proxies"), Kind: "McpProxy",
		Description: "create " + mcpcli.Str(doc, "name") + " at " + ctx, BodyDigest: aicmd.BodyDigest(body)}}
	planItems, notes := createPlanItems(doc)
	items = append(items, planItems...)

	if len(keys) > 0 {
		items = append(items, mcpcli.TagItem(keys))
	}

	if deploy && len(keys)+len(planItems) > 0 {
		items = append(items, mcpcli.DeployItem("<new>"))
	}

	return items, notes
}

// tagCreated sets the sharding tags of a new proxy, redeploys it when the
// create deployed it, and warns when no running gateway deploys it. No
// tag does nothing.
func tagCreated(f *factory.Factory, id string, keys []string, deploy bool) error {
	if len(keys) == 0 {
		return nil
	}

	if id == "" {
		return mcpcli.ReadbackMismatch("the server answered without an id")
	}

	if err := mcpcli.SetTags(f, id, keys); err != nil {
		return err
	}

	if deploy {
		if _, err := mcpcli.Deploy(f, id, defaultLabel+" tags"); err != nil {
			return err
		}
	}

	mcpcli.WarnGatewayCoverage(f, id, keys)

	return nil
}

// keylessTier escalates a write that creates keyless access to dangerous:
// the proxy is deployed on create, so any caller that reaches the gateway
// can call the upstream with its stored credential. Each document is checked
// for keyless plans (see mcpcli.HasKeylessPlan).
func keylessTier(docs ...map[string]any) (string, []string) {
	for _, d := range docs {
		if mcpcli.HasKeylessPlan(d) {
			return cmdmeta.TierDangerous, []string{mcpcli.KeylessNote}
		}
	}

	return cmdmeta.TierWrite, []string{}
}

// readBackCreated reads a created proxy back and reports its observed state.
// Each non-empty value of want must read back on the proxy (exit 6
// otherwise; a context path compares without its trailing slash).
func readBackCreated(f *factory.Factory, id, status string, want map[string]string) (aicmd.Action, error) {
	if id == "" {
		return aicmd.Action{}, mcpcli.ReadbackMismatch("the server answered without an id")
	}

	_, proxy, err := getProxy(f, id)
	if err != nil {
		return aicmd.Action{}, err
	}

	if err = proxyShows(proxy, want); err != nil {
		return aicmd.Action{}, err
	}

	state, err := f.AI().DeploymentState(id)
	if err != nil {
		return aicmd.Action{}, err
	}

	return aicmd.Action{ID: id, Status: status, Fields: map[string]any{
		"name": mcpcli.Str(proxy, "name"), "contextPath": mcpcli.Str(proxy, "contextPath"),
		"mode": mcpcli.Str(proxy, "mode"), "deploymentState": state}}, nil
}

// proxyShows compares the read-back proxy with the requested values.
func proxyShows(proxy map[string]any, want map[string]string) error {
	keys := make([]string, 0, len(want))
	for k := range want {
		keys = append(keys, k)
	}

	slices.Sort(keys)

	for _, k := range keys {
		w, got := want[k], mcpcli.Str(proxy, k)
		if k == "contextPath" {
			w, got = strings.TrimSuffix(w, "/"), strings.TrimSuffix(got, "/")
		}

		if w != "" && got != w {
			return mcpcli.ReadbackMismatch("the proxy reads back with %s %q, not %q", k, aicmd.Cell(got), aicmd.Cell(w))
		}
	}

	return nil
}

// definitionShows is what an imported definition must read back with: the
// api name and description (live M3b.4 reads both back by get).
func definitionShows(def json.RawMessage) map[string]string {
	api, _ := mcpcli.Object(def)["api"].(map[string]any)

	return map[string]string{"name": mcpcli.Str(api, "name"), "description": mcpcli.Str(api, "description")}
}

func previewNotes(preview []byte) []string {
	p := mcpcli.Object(preview)

	return []string{fmt.Sprintf("preview: %s-mode proxy %q at %s, %d tool(s), %d prompt(s), %d resource(s), upstream auth provided: %s",
		mcpcli.Str(p, "mode"), mcpcli.Str(p, "name"), mcpcli.Str(p, "contextPath"), mcpcli.Int(p, "toolCount"),
		mcpcli.Int(p, "promptCount"), mcpcli.Int(p, "resourceCount"), mcpcli.Str(p, "upstreamAuthProvided"))}
}

func readDefinition(file string) (json.RawMessage, error) {
	doc, err := mcpcli.ReadDocument(file)
	if err != nil {
		return nil, err
	}

	return doc, mcpcli.RejectMasked(doc, "definition")
}

func newImportCmd(f *factory.Factory) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		file string
	)

	cmd := &cobra.Command{
		Use:   "import",
		Short: "Import an MCP proxy from a definition",
		Long: "Create an MCP proxy from an exported definition (the 'mcp-proxy export' format). The server previews " +
			"the import first (nothing is stored) and the plan shows the preview; --dry-run stops there. A masked " +
			"value (an export is redacted) is refused: put the secrets back in the file first. A definition whose " +
			"proxy already exists (the same file imported twice, or an unrenamed export) exits 6: rename api.name " +
			"and the listener paths and drop gamma.entityId for a copy, or use 'reimport' to replace that proxy. The " +
			"import route stores neither api.flows nor the flows of a plan: gctl then sets them through management v2, " +
			"reads them back and reports flowsRepaired; a part that does not read back is exit 6, which names it.",
		Example: `  gctl ai mcp-proxy import -f proxy.json --dry-run -o json
  gctl ai mcp-proxy import -f proxy.json`,
		Args: aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			def, err := readDefinition(file)
			if err != nil {
				return err
			}

			flows, err := flowsOf(def)
			if err != nil {
				return err
			}

			preview, err := f.AI().PreviewMCPProxyImport(def)
			if err != nil {
				return alreadyExists(err)
			}

			tier, notes := keylessTier(mcpcli.Object(def), mcpcli.Object(preview))
			items := []aicmd.PlanItem{{Action: "create", Method: "POST", Path: aim("mcp-proxies", "_import", "definition"),
				Kind: "McpProxy", BodyDigest: aicmd.BodyDigest(def)}}

			if flows.wanted(false) {
				items = append(items, flows.items("<new>")...)
				notes = append(notes, importFlowsNote)
			}

			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, Tier: tier, Notes: append(previewNotes(preview), notes...), Items: items}

			return w.Run(func() (aicmd.Action, error) {
				created, err := f.AI().ImportMCPProxy(def)
				if err != nil {
					return aicmd.Action{}, alreadyExists(err)
				}

				a, err := readBackCreated(f, mcpcli.Str(mcpcli.Object(created), "id"), "imported", definitionShows(def))
				if err != nil {
					return a, err
				}

				return withFlows(f, a, flows, false, "imported")
			})
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	mcpcli.AddFileFlag(cmd, &file, "Exported definition (JSON or YAML)")
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunServer)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// alreadyExists maps the AIM 400 mcp.proxy.already_exists (a live
// probe: the preview and the import of a definition whose proxy exists)
// to a conflict, exit 6, like a taken context path.
func alreadyExists(err error) error {
	if err == nil {
		return nil
	}

	if ce := clierr.Classify(err); ce.TechnicalCode != "mcp.proxy.already_exists" {
		return err
	}

	return clierr.Conflict("the definition names an MCP proxy that already exists").
		WithHint("rename api.name and the listener paths and drop gamma.entityId to import a copy, or use " +
			"'gctl ai mcp-proxy reimport <apiId>' to replace it").WithCause(err)
}

func newReimportCmd(f *factory.Factory) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		file string
	)

	cmd := &cobra.Command{
		Use:   "reimport <apiId>",
		Short: "Re-import the whole definition of an MCP proxy",
		Long: "Replace the whole definition of an existing MCP proxy with a definition file. Anything the file does " +
			"not carry (a flow step, an authz PEP, a plan) is removed, so this is dangerous. The server previews it first. " +
			"The import route stores neither api.flows nor the flows of a plan: when the file carries them, gctl then " +
			"sets them through management v2 so the stored flows equal the file's, reads them back, and reports " +
			"flowsRepaired; a part that does not read back is exit 6, which names it (the proxy is reimported).",
		Example: `  gctl ai mcp-proxy reimport 2f1c0e5a-0000-4000-8000-000000000001 -f proxy.json --dry-run -o json`,
		Args:    aicmd.ExactArgs("apiId"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]

			def, err := readDefinition(file)
			if err != nil {
				return err
			}

			flows, err := flowsOf(def)
			if err != nil {
				return err
			}

			before, _, err := getProxy(f, id)
			if err != nil {
				return err
			}

			preview, err := f.AI().PreviewMCPProxyReimport(id, def)
			if err != nil {
				return err
			}

			notes := append(previewNotes(preview), "replaces the whole definition: flows, policies and plans not in the file are removed")
			if _, kl := keylessTier(mcpcli.Object(def), mcpcli.Object(preview)); len(kl) > 0 {
				notes = append(notes, "the definition has a KEYLESS plan: any caller that reaches the gateway can use it")
			}

			items := []aicmd.PlanItem{{Action: "replace", Method: "PUT", Path: aim("mcp-proxies", id, "_import", "definition"),
				Kind: "McpProxy", ID: id, BeforeDigest: aicmd.BeforeDigest(before), BodyDigest: aicmd.BodyDigest(def)}}

			if flows.wanted(true) {
				items = append(items, flows.items(id)...)
				notes = append(notes, importFlowsNote)
			}

			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, ID: id, Notes: notes, Items: items}

			return w.Run(func() (aicmd.Action, error) {
				if _, err := f.AI().ReimportMCPProxy(id, def); err != nil {
					return aicmd.Action{}, err
				}

				a, err := readBackCreated(f, id, "reimported", definitionShows(def))
				if err != nil {
					return a, err
				}

				return withFlows(f, a, flows, true, "reimported")
			})
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	mcpcli.AddFileFlag(cmd, &file, "Definition to import (JSON or YAML)")
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunServer)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func newDuplicateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts             aicmd.ConfirmOpts
		ctxPath, version string
	)

	cmd := &cobra.Command{
		Use:   "duplicate <apiId>",
		Short: "Duplicate an MCP proxy",
		Long: "Copy an MCP proxy to a new context path. The copy keeps the source name (the server's duplicate takes " +
			"no name); rename it in the console or re-create it with 'create' if the name matters.",
		Example: `  gctl ai mcp-proxy duplicate 2f1c0e5a-0000-4000-8000-000000000001 --context-path /weather-copy`,
		Args:    aicmd.ExactArgs("apiId"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]
			if ctxPath == "" {
				return clierr.Usage("--context-path is required")
			}

			ctx := normPath(ctxPath)

			if _, _, err := getProxy(f, id); err != nil {
				return err
			}

			free, err := f.AI().VerifyMCPPath(ctx)
			if err != nil {
				return err
			}

			if !free {
				return clierr.Conflict("the context path %q is already used", aicmd.Cell(ctx))
			}

			body := map[string]any{"contextPath": ctx}
			if version != "" {
				body["version"] = version
			}

			plans, err := f.AI().APIPlans(id)
			if err != nil {
				return err
			}

			// The copy gets the source's plans: a keyless one escalates.
			tier, notes := keylessTier(mcpcli.Object(plans))

			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, ID: id, Tier: tier, Notes: notes,
				Items: []aicmd.PlanItem{{Action: "create", Method: "POST", Path: aim("mcp-proxies", id, "_duplicate"),
					Kind: "McpProxy", ID: id, BodyDigest: aicmd.BodyDigest(body)}}}

			return w.Run(func() (aicmd.Action, error) {
				created, err := f.AI().DuplicateMCPProxy(id, body)
				if err != nil {
					return aicmd.Action{}, err
				}

				a, err := readBackCreated(f, mcpcli.Str(mcpcli.Object(created), "id"), "duplicated",
					map[string]string{"contextPath": ctx})
				if err == nil {
					a.Fields["sourceId"] = id
				}

				return a, err
			})
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	cmd.Flags().StringVar(&ctxPath, "context-path", "", "Context path of the copy")
	cmd.Flags().StringVar(&version, "version", "", "API version of the copy")
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}
