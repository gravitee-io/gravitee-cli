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

package declarative

import (
	"time"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/apply"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

type applyOpts struct {
	files            []string
	confirm          aicmd.ConfirmOpts
	exitCode         bool
	continueOnError  bool
	allowBroadPermit bool
	waitGateways     bool
	pruneFields      bool
	lintMode         string
	noRecursive      bool
	timeout, margin  time.Duration
}

// syncClock is the clock of --wait-gateways (a seam for tests).
var syncClock = apim.SyncWait{}

const applyLong = `Create or update resources from manifests, in dependency and rank order.

-f <dir> reads the directory's *.yaml, *.yml and *.json files and those of its sub-directories
(sorted by path; directories starting with a dot and symlinked directories are skipped); each
item's source is its path below <dir>. --no-recursive reads only the directory's own files. diff
reads directories the same way; delete -f <dir> reads only the directory's own files.

Automation kinds (ApiV4Definition incl. LLM_PROXY and A2A_PROXY, McpProxy, CatalogMcpServer,
Authz*, Application, Subscription, Dictionary, SharedPolicyGroup, Portal*, ...) are upserted by
hrid through the Automation API. Objects created this way are managed by Automation (origin
KUBERNETES) and are read-only in the console; apply never adopts an object made in the console.

Client-reconcile kinds (apiVersion gctl.gravitee.io/v1alpha1: AuthProfile, Provider, Guardrail,
WorkflowTool, EdgeConfiguration) are read by their natural key, compared and written
through the module APIs: not atomic, and without a server dry run (EdgeConfiguration excepted).
On an environment with no edge configuration yet, an EdgeConfiguration plans a create: its PUT is
the first save (as 'gctl ai edge config apply' does it), dangerous like every edge change, and the
plan says that gatewayUrl and reactorUrl lock after it.
A Guardrail update is a conditional PUT: apply sends the version it has just read as If-Match
(the server answers 428 without one), so a guardrail changed in between fails the item instead
of being overwritten. A Provider's connection is written and compared in its write shape: an
anthropic connection is sent with anthropicVersion (its read-back says apiVersion), and a manifest
may use either key, so a second diff is a noop.

A Subscription references its plan by planHrid; when its API is declared in the same set, a
planHrid that names none of that API's plans is refused before any request (exit 2).

Subscription has no server dry run: the server stores a subscription sent with dryRun=true, so
--dry-run and diff --server never send one (it is compared client-side only). The same holds for
the DELETE of core kinds (APIs, applications, subscriptions): delete --dry-run never sends them.

An Automation upsert replaces the object: a field the manifest leaves out is reset, not kept.
The diff names each reset field (flows, plans, properties, response templates, labels of an API;
flows, plans, state, studio.enableFGA and studio.filterToolsList of an MCP proxy; steps of a shared
policy group; parents and attributes of an authz entity).

The diff compares only the fields a manifest declares (the server fills defaults), so a field
deleted from a manifest is not a change by itself, and the upsert keeps some omitted fields (a
plan's selectionRule, for example). Each item lists the non-empty fields the server holds and the
manifest omits in "unmanaged" (warning APPLY-006), except the defaults the server fills on every
API (visibility, analytics, flowExecution, a plan's type, mode or validation, ...). A
security-relevant one (a plan's security or selectionRule, flows, steps, a condition, TLS settings
such as ssl, trustAll or hostnameVerifier, CORS, virtual hosts, resources, payload logging, an
omitted listeners list) is also a note, makes an update dangerous, and makes --exit-code return
10 even when nothing else changes: the gateway still enforces it. Declare the value you want, or
pass --prune-fields: apply then sends each omitted field empty ("" for text, [] or {}), lists it
in "pruned" and in the diff, and the plan is dangerous. --prune-fields sends the empty value of the
field's type, not the plugin's default: it never resets a number, a boolean that is true (it may
be the secure setting), a server default or a required field (listeners, endpointGroups, name,
type); declare those. Preview with 'gctl ai diff --prune-fields'.

An unchanged document sends no write at all, so a second apply makes zero writes. A value can
reference another document's object with valueFrom {ref: {kind, name, field}}; secrets come from
valueFrom {file|env} or secret:// references, never inline. valueFrom.file is a path relative to
the manifest that stays in its directory (no symlink); valueFrom.env never reads GCTL_* variables.
A SECRET_* variable is an export placeholder (SECRET_<KIND>_<HRID>_<PATH>, see 'gctl ai export
--help') and belongs to one object: apply and diff refuse one that two objects read (exit 2), so one
value never reaches several upstreams by accident; to share a value on purpose, use another name.

The plan tier is write, raised to dangerous by any security-reducing change, declared or caused by
an omitted field: an update that changes an API's plans, flows, endpoints, resources, CORS
settings or payload logging (an McpProxy's plans, flows or upstream; a version, description or
label change alone stays write), an authz-pep step
removed or changed or its flow disabled, FGA or the tools list filter turned off, a STOPPED proxy
started (creating a STARTED API stays write), a plan closed, a new KEY_LESS plan (or one that
becomes KEY_LESS) or a security type change, a plan's validation going from MANUAL to AUTO (any value but MANUAL counts as AUTO, and
so does an omitted ApiV4Definition validation), a credential or authentication type replaced, an authz entity's parents or active flag
changed, a guardrail policy off, a budget raised, any Authz policy, PDP or schema, the edge
configuration. A Subscription created on (or moved to) a plan whose validation is not AUTO is
dangerous too: the server accepts it at once, so the plan's approval is skipped; the plan is
read from the manifests, else from the server, and an unknown validation counts as MANUAL.
Every escalation is a plan note that names the item and its trigger ("ApiV4Definition/orders is
dangerous: plan p is KEY_LESS: anyone can call the API"), and the item's tierReasons list them.
A dangerous plan needs --confirm <token> from --dry-run or the exit-2 envelope.

A flow or step condition is an EL template ({#...}); one that does not evaluate to true, including
one the gateway cannot parse, skips its step without an error, so test every deny rule. Worked
examples: 'gctl apim api update --help'. apply and diff lint conditions and plan selection rules
before any request (a light check, not an EL parser): APPLY-010 a value that is not one EL
template is an error on a condition, because the gateway skips it and a deny rule fails open, and
a warning on a selection rule (the plan is never selected). The gateway starts a template at {#,
{( or {T( (spaces after the brace allowed), so {(#a && !#b)} is one; {!(...)} is text to it, and
so is a value with leading text or space, text after the closing brace, or unbalanced quotes,
braces, parentheses or brackets. APPLY-011 an unknown #root; APPLY-012 #request.method.name()
(use toString()); APPLY-013 a JWT plan's selectionRule that reads JWT claims (they are extracted
after plan selection, so every call gets 401: check iss/aud in a flow condition instead).

A lint error stops apply before any request. --lint=warn reports lint errors as warnings
instead ("accepted": true on the finding), and an item created or updated despite one is
dangerous (tierReasons names the rules), so it needs --confirm. A literal secret (APPLY-005) and
an unconditional permit (GAPL-010, see --allow-broad-permit) stay errors.

A policy may name a group by a readable id (GAPL-001) when the files define that group or the
server holds it.

APPLY-007: an AuthProfile that does not exist yet needs credentials, which the server never
returns. The plan (apply, apply --dry-run and diff) refuses a create without them with exit 7
before any write, and the finding says to add credentials with valueFrom {env|file}; it stays an
error under --lint=warn. An update needs none: the stored credentials are kept. A secret field
taken whole from one valueFrom {env|file} (an export's SECRET_AUTH_PROFILE_<NAME>_CREDENTIALS)
holds the object as JSON; any other value is refused (exit 2) without printing it.

--dry-run (and diff --server) sends the resolved manifests, secrets included, to the server's dry
run, which may contact the upstreams they name (a catalog MCP server's discovery).

The gateways pick a deployment up on their next sync (every 5 s by default), so a call right after
apply can still reach the previous definition. --wait-gateways then waits, for each API
(ApiV4Definition, McpProxy) the run created or updated, until every running gateway that deploys
it (by its sharding tags) reports a heartbeat --sync-margin after its latest deployment (up to
--timeout per API), and adds gatewaySync to the result. When that cannot be confirmed (no gateway
deploys it, a stale heartbeat, the timeout) a hint goes to stderr; the exit code does not change.`

func newApplyCmd(f *factory.Factory) *cobra.Command {
	opts := &applyOpts{}

	cmd := &cobra.Command{
		Use:   "apply",
		Short: "Create or update resources from manifests",
		Long:  applyLong,
		Example: `gctl ai apply -f stack/ --dry-run -o json
gctl ai apply -f stack/ --confirm gct1.1765000000.0123456789abcdef
gctl ai apply -f proxy.yaml --exit-code
gctl ai apply -f stack/ --wait-gateways -o json`,
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !opts.waitGateways && (cmd.Flags().Changed("timeout") || cmd.Flags().Changed("sync-margin")) {
				return clierr.Usage("--timeout and --sync-margin apply to --wait-gateways only")
			}

			if opts.timeout <= 0 || opts.margin <= 0 {
				return clierr.Usage("--timeout and --sync-margin must be positive")
			}

			return runApply(f, cmd, opts)
		},
	}

	addRecursiveFileFlags(cmd, &opts.files, &opts.noRecursive)
	cmd.Flags().BoolVar(&opts.waitGateways, "wait-gateways", false,
		"After the writes, wait until the running gateways that deploy each changed API have synced")
	cmd.Flags().DurationVar(&opts.timeout, "timeout", time.Minute, "Maximum time --wait-gateways waits per API")
	cmd.Flags().DurationVar(&opts.margin, "sync-margin", apim.DefaultSyncMargin,
		"How long after a deployment a gateway heartbeat counts as synced")
	aicmd.AddConfirmFlags(cmd, &opts.confirm)
	cmd.Flags().BoolVar(&opts.exitCode, "exit-code", false,
		"Exit 10 when changes are planned or the server keeps security-relevant fields the manifests omit")
	cmd.Flags().BoolVar(&opts.continueOnError, "continue-on-error", false,
		"Keep applying the remaining items after a failure")
	cmd.Flags().BoolVar(&opts.allowBroadPermit, "allow-broad-permit", false,
		"Accept an unconditional GAPL permit (GAPL-010); makes the plan dangerous")
	cmd.Flags().BoolVar(&opts.pruneFields, pruneFlag, false, pruneUsage)
	addLintFlag(cmd, &opts.lintMode, applyLintUsage)
	_ = cmd.MarkFlagRequired("filename")

	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunServer)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.SecurityRelevant(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceAutomation, cmdmeta.SurfaceGamma, cmdmeta.SurfaceManagement)

	return cmd
}

// planOpts are the options of planSet.
type planOpts struct {
	lint        apply.LintOptions
	pruneFields bool
	keepGoing   bool
	noRecursive bool
}

// knownGroups returns the group ids the policies of the set may name: those
// the set defines and, only when a policy names another one, those of the
// server. When these cannot be read, the lint reports the group.
func knownGroups(f *factory.Factory, set *apply.Set) map[string]bool {
	missing, known := apply.NamedGroups(set)
	if len(missing) == 0 {
		return known
	}

	page, err := f.AI().ListAuthzEntities(gamma.ListOpts{All: true}, gamma.AuthzEntityFilter{EntityType: "Group"})
	if err != nil {
		return known
	}

	for id := range gamma.EntityIDs(page) {
		known[id] = true
	}

	return known
}

func planSet(f *factory.Factory, cmd *cobra.Command, files []string, po planOpts) (*apply.Engine, *apply.Result, error) {
	set, err := apply.LoadWith(files, f.IOStreams.In, apply.LoadOptions{Recursive: !po.noRecursive})
	if err != nil {
		return nil, nil, err
	}

	po.lint.KnownGroups = knownGroups(f, set)

	eng := apply.NewEngine(f.Automation())
	eng.Lint = po.lint
	eng.PruneFields = po.pruneFields
	eng.KeepGoing = po.keepGoing

	res := apply.NewResult(commandPath(cmd), aicmd.TargetOf(f))

	if err := eng.Plan(set, res); err != nil {
		if clierr.Classify(err).Code == clierr.CodeInvalid && len(res.Items) > 0 {
			_ = printResult(f, res)
		}

		return nil, nil, err
	}

	return eng, res, nil
}

func runApply(f *factory.Factory, cmd *cobra.Command, opts *applyOpts) error {
	target := aicmd.TargetOf(f)

	warn, err := lintWarn(opts.lintMode)
	if err != nil {
		return err
	}

	eng, res, err := planSet(f, cmd, opts.files, planOpts{pruneFields: opts.pruneFields, noRecursive: opts.noRecursive,
		lint: apply.LintOptions{Protected: target.Protected, AllowBroadPermit: opts.allowBroadPermit, Warn: warn}})
	if err != nil {
		return err
	}

	plan, err := eng.ConfirmPlan(res, commandPath(cmd))
	if err != nil {
		return err
	}

	if opts.confirm.DryRun {
		if err = withToken(f, plan); err != nil {
			return err
		}

		res.DryRun, res.Plan = true, plan

		if err = eng.ServerDryRun(res); err != nil {
			return err
		}

		if err = printResult(f, res); err != nil {
			return err
		}

		return outcome(res, opts.exitCode, nil)
	}

	if !res.Changes() {
		if err = printResult(f, res); err != nil {
			return err
		}

		return outcome(res, opts.exitCode, nil)
	}

	proceed, err := aicmd.Confirm(f, opts.confirm, plan)
	if err != nil || !proceed {
		return err
	}

	// Pre-flight: the full server dry run passes before the first write.
	if err := eng.ServerDryRun(res); err != nil {
		return err
	}

	if res.Summary.Severe == 0 {
		eng.Run(res, opts.continueOnError)
	}

	if opts.waitGateways {
		waitGateways(f, res, opts)
	}

	if err := printResult(f, res); err != nil {
		return err
	}

	return outcome(res, opts.exitCode, res.FirstError())
}

type diffOpts struct {
	files       []string
	lintMode    string
	server      bool
	exitCode    bool
	pruneFields bool
	noRecursive bool
}

const (
	pruneFlag  = "prune-fields"
	pruneUsage = "Reset the fields the server holds and the manifests omit (sent empty; makes the plan dangerous)"
)

func newDiffCmd(f *factory.Factory) *cobra.Command {
	opts := &diffOpts{}

	cmd := &cobra.Command{
		Use:   "diff",
		Short: "Show what apply would change",
		Long: `Show what apply would change, field by field (JSON pointers, secret paths masked).

Fields the server holds and a manifest omits are listed per item in "unmanaged" (APPLY-006):
apply leaves them unless --prune-fields resets them (see 'gctl ai apply --help'). --exit-code
returns 10 when changes exist, and also when the server keeps a security-relevant field the
manifests omit (a plan's selectionRule or security, a flow, a condition, TLS, CORS, resources,
payload logging): the gateway still enforces it, so a CI drift gate fails on it.

diff reads only: it never writes. With --server it also runs the server dry run (Automation
PUT ?dryRun=true, edge _validate) to collect findings; gctl-ro refuses --server.

diff plans every item even when some fail the client lint (see 'gctl ai apply --help') or cannot
be planned: each item lists its own lint findings and error, summary.blocked counts the items
with a lint error, and diff then exits 7 (lint) or with the first item's error. --lint=warn
reports lint errors as warnings, so the exit code reflects the changes only.`,
		Example: `gctl ai diff -f stack/ -o json
gctl ai diff -f stack/ --exit-code
gctl ai diff -f exported/ --lint=warn -o json`,
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runDiff(f, cmd, opts)
		},
	}

	addRecursiveFileFlags(cmd, &opts.files, &opts.noRecursive)

	// gctl-ro has no --server at all: it would send dry-run PUTs.
	if !f.ReadOnly {
		cmd.Flags().BoolVar(&opts.server, "server", false, "Also run the server dry run")
	}

	cmd.Flags().BoolVar(&opts.exitCode, "exit-code", false,
		"Exit 10 when changes exist or the server keeps security-relevant fields the manifests omit")
	cmd.Flags().BoolVar(&opts.pruneFields, pruneFlag, false, "Show the diff of apply --prune-fields")
	addLintFlag(cmd, &opts.lintMode, diffLintUsage)
	_ = cmd.MarkFlagRequired("filename")

	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceAutomation, cmdmeta.SurfaceGamma, cmdmeta.SurfaceManagement)

	return cmd
}

func runDiff(f *factory.Factory, cmd *cobra.Command, opts *diffOpts) error {
	warn, err := lintWarn(opts.lintMode)
	if err != nil {
		return err
	}

	eng, res, err := planSet(f, cmd, opts.files, planOpts{pruneFields: opts.pruneFields, keepGoing: true, noRecursive: opts.noRecursive,
		lint: apply.LintOptions{Protected: aicmd.TargetOf(f).Protected, Warn: warn}})
	if err != nil {
		return err
	}

	res.DryRun = true

	if opts.server {
		if err := eng.ServerDryRun(res); err != nil {
			return err
		}
	}

	if err := printResult(f, res); err != nil {
		return err
	}

	return outcome(res, opts.exitCode, res.FirstError())
}

// waitGateways adds a gateway sync report per changed API and prints a
// hint on stderr for each one that cannot be confirmed.
func waitGateways(f *factory.Factory, res *apply.Result, opts *applyOpts) {
	w := syncClock
	w.Timeout, w.Margin = opts.timeout, opts.margin

	for _, id := range res.DeployedAPIs() {
		rep := w.WaitDeployed(f.APIM(), id)
		res.GatewaySync = append(res.GatewaySync, rep)

		if h := apim.SyncHint(rep); h != "" {
			aicmd.NewPrinter(f).Hint("%s", h)
		}
	}
}
