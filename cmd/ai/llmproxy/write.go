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

package llmproxy

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// nowFunc is the clock of the analytics window (tests replace it).
var nowFunc = time.Now

func newDeployCmd(f *factory.Factory) *cobra.Command {
	var (
		label   string
		confirm aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "deploy <apiId>",
		Short: "Deploy the pending changes of an LLM proxy",
		Long: "Deploy whatever is pending on the proxy (NEED_REDEPLOY), including changes made by someone else: the " +
			"plan shows the deploymentState and binds the confirm token to the stored definition, so a change made " +
			"after the dry run needs a new plan. A DEPLOYED proxy makes no call. A deploy publishes the definition " +
			"but does not start a STOPPED API: only 'create --deploy' starts one (or 'gctl ai deployable start').",
		Example: `  gctl ai llm-proxy deploy 9f0a1b2c-3d4e-4f50-8a6b-7c8d9e0f1a2b --dry-run -o json
  gctl ai llm-proxy deploy 9f0a1b2c-3d4e-4f50-8a6b-7c8d9e0f1a2b --label "routing change"`,
		Args: kit.IDArgs("api id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDeploy(f, cmd, args[0], label, confirm)
		},
	}

	cmd.Flags().StringVar(&label, "label", "gctl ai llm-proxy deploy", "Deployment label (cut to 32 characters)")
	kit.AddWriteFlags(cmd, &confirm)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement, cmdmeta.SurfaceGamma)

	return cmd
}

// runDeploy plans a deploy from the observed state: the pending
// deploymentState is a plan note and the v2 definition the before digest,
// both bound by the confirm token; a DEPLOYED proxy is left alone.
func runDeploy(f *factory.Factory, cmd *cobra.Command, id, label string, confirm aicmd.ConfirmOpts) error {
	state, err := f.AI().DeploymentState(id)
	if err != nil {
		return err
	}

	def, err := f.AI().APIDefinition(id)
	if err != nil {
		return err
	}

	apiState := ""
	if v, perr := kit.Object(def); perr == nil {
		apiState = kit.Str(v, "state")
	}

	plan := kit.NewPlan(f, cmd, cmdmeta.TierWrite)
	plan.Note("deploymentState before the deploy: " + state)

	if apiState == "STOPPED" {
		plan.Note("the API is STOPPED: the deploy publishes the definition but the gateway serves nothing until it is " +
			"started ('gctl ai deployable start')")
	}

	if state == "DEPLOYED" {
		return kit.Unchanged(f, confirm, plan, id, map[string]any{"deploymentState": state, "state": apiState})
	}

	plan.Add(kit.Before(kit.Mutation("deploy", "POST", "{V2}/apis/"+id+"/deployments", "LLMProxy", id,
		"deploy the pending changes (all of them, whoever made them)", nil), def))

	return kit.Exec(f, confirm, plan, func() (kit.Outcome, error) {
		out, err := deploy(f, id, label)
		if err == nil {
			out.Fields["state"] = apiState
		}

		return out, err
	})
}

// deploy deploys and reports the observed deploymentState.
func deploy(f *factory.Factory, id, label string) (kit.Outcome, error) {
	if _, err := f.AI().DeployAPI(id, label); err != nil {
		return kit.Outcome{}, err
	}

	state, err := f.AI().DeploymentState(id)
	if err != nil {
		return kit.Outcome{}, err
	}

	if state != "DEPLOYED" {
		return kit.Outcome{}, kit.ReadBackMismatch("deploymentState is " + state + ", not DEPLOYED")
	}

	return kit.Outcome{ID: id, Status: "deployed", Fields: map[string]any{"deploymentState": state}}, nil
}

type createFlags struct {
	file, name, contextPath, version, description, target, format, providerName, plan string
	models                                                                            []string
	deploy                                                                            bool
	confirm                                                                           aicmd.ConfirmOpts
}

var formats = []string{"OPEN_AI_COMPATIBLE", "OPEN_AI", "ANTHROPIC", "GEMINI", "BEDROCK", "VERTEX_AI"}

func newCreateCmd(f *factory.Factory) *cobra.Command {
	var fl createFlags

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an LLM proxy",
		Long: "Create an LLM proxy (universal type) with one inline provider and one plan, or from a full -f body " +
			"(the console's CreateLlmProxyRequest: providers may be inline or catalog-backed). Inline providers are " +
			"checked against the connector schema (GET …/_schema); the context path and the name are verified free " +
			"(_verify/paths, _verify/entity-id) right before the create. The flags create a provider without " +
			"authentication: give credentials with -f, never as a flag. The AIM create drops some keys of a JWT plan " +
			"(extractClaims, propagateAuthHeader and userClaim on 4.14): gctl sets them through management v2, reads them " +
			"back, redeploys and reports planRepaired; a key that does not read back is exit 6. A KEY_LESS plan (--plan keyless, or in -f) " +
			"lets anyone call the proxy, so the plan is dangerous then (confirm token).",
		Example: `  gctl ai llm-proxy create --name team-llm --target https://llm.example.com/v1 --model gpt-4o-mini
  gctl ai llm-proxy create -f proxy.json --dry-run -o json`,
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runCreate(f, cmd, &fl)
		},
	}

	cmd.Flags().StringVarP(&fl.file, "file", "f", "", "CreateLlmProxyRequest body (JSON or YAML; - for stdin)")
	cmd.Flags().StringVar(&fl.name, "name", "", "Proxy name")
	cmd.Flags().StringVar(&fl.contextPath, "context-path", "", "Context path (default /<name>; no trailing slash)")
	cmd.Flags().StringVar(&fl.version, "version", "1.0", "API version")
	cmd.Flags().StringVar(&fl.description, "description", "", "Description")
	cmd.Flags().StringVar(&fl.target, "target", "", "Inline provider: base URL of the LLM service")
	cmd.Flags().StringVar(&fl.format, "format", "OPEN_AI_COMPATIBLE", "Inline provider: request format")
	cmd.Flags().StringVar(&fl.providerName, "provider-name", "", "Inline provider: name (default <name>-provider)")
	cmd.Flags().StringArrayVar(&fl.models, "model", nil, "Inline provider: model name (repeatable, at least one)")
	cmd.Flags().StringVar(&fl.plan, "plan", "api-key", "Security of the plan created with the proxy")
	cmd.Flags().BoolVar(&fl.deploy, "deploy", false, "Start and deploy the proxy right after creating it")
	cmdmeta.FlagEnum(cmd, "format", formats...)
	cmdmeta.FlagEnum(cmd, "plan", "api-key", "keyless")
	kit.AddWriteFlags(cmd, &fl.confirm)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.SecurityRelevant(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func runCreate(f *factory.Factory, cmd *cobra.Command, fl *createFlags) error {
	body, err := createBody(f, cmd, fl)
	if err != nil {
		return err
	}

	if err := validateProviders(f, body); err != nil {
		return err
	}

	name := kit.Str(body, "name")
	ep, _ := body["entrypointConfig"].(map[string]any)
	ctx := kit.Str(ep, "contextPath")

	tier, reasons := cmdmeta.TierWrite, keylessPlans(body)
	if len(reasons) > 0 {
		tier = cmdmeta.TierDangerous
	}

	plan := kit.NewPlan(f, cmd, tier)
	for _, r := range reasons {
		plan.Note("dangerous: " + r)
	}

	plan.Add(kit.Mutation("verify", "POST", "{AIM}/llm-proxies/_verify/paths", "LLMProxy", ctx, "the context path must be free (persists nothing)", nil))
	plan.Add(kit.Mutation("verify", "POST", "{AIM}/llm-proxies/_verify/entity-id", "LLMProxy", name, "the name must be free (persists nothing)", nil))
	plan.Add(kit.Mutation("create", "POST", "{AIM}/llm-proxies", "LLMProxy", name, "create the proxy and its plans", body))

	items, notes := kit.CreatePlanItems(body)
	for _, it := range items {
		plan.Add(it)
	}

	for _, n := range notes {
		plan.Note(n)
	}

	if body["deploy"] == true {
		plan.Note("deploy is true: the proxy starts serving on the gateway at once")
	}

	return kit.Exec(f, fl.confirm, plan, func() (kit.Outcome, error) {
		if err := verifyFree(f, name, ctx); err != nil {
			return kit.Outcome{}, err
		}

		raw, err := f.AI().CreateLLMProxy(body)
		if err != nil {
			return kit.Outcome{}, err
		}

		c, err := kit.Object(raw)
		if err != nil {
			return kit.Outcome{}, err
		}

		return createdReadBack(f, kit.Str(c, "id"), body)
	})
}

// createdReadBack sets the plan keys the AIM create dropped, redeploys when
// the create deployed the proxy, and reads the proxy back.
func createdReadBack(f *factory.Factory, id string, body map[string]any) (kit.Outcome, error) {
	if id == "" {
		return readBack(f, id, "created")
	}

	repaired, err := kit.RepairCreatedPlans(f, id, body, "LLM proxy", "llm-proxy")
	if err != nil {
		return kit.Outcome{}, err
	}

	if len(repaired) > 0 && body["deploy"] == true {
		if _, err = deploy(f, id, ""); err != nil {
			return kit.Outcome{}, err
		}
	}

	out, err := readBack(f, id, "created")
	if err == nil && len(repaired) > 0 {
		for k, v := range kit.RepairedFields(repaired) {
			out.Fields[k] = v
		}
	}

	return out, err
}

// keylessPlans is T7 for create, import and duplicate: a KEY_LESS plan lets
// anyone call the proxy (makes a KEY_LESS plan create dangerous). It takes
// a body with a "plans" list or a bare plan list (the plans section).
func keylessPlans(body any) []string {
	plans := asList(body)
	if m, ok := body.(map[string]any); ok {
		plans = asList(m["plans"])
	}

	var reasons []string

	for _, p := range plans {
		if pm, _ := p.(map[string]any); pm != nil && isKeyless(pm) {
			reasons = append(reasons, fmt.Sprintf("plan %q is KEY_LESS: anyone can call the proxy", clierr.Sanitize(kit.Str(pm, "name"))))
		}
	}

	return reasons
}

func createBody(f *factory.Factory, cmd *cobra.Command, fl *createFlags) (map[string]any, error) {
	if fl.file != "" {
		for _, n := range []string{"name", "context-path", "target", "model", "plan", "deploy", "format"} {
			if cmd.Flags().Changed(n) {
				return nil, clierr.Usage("-f cannot be combined with --%s", n)
			}
		}

		v, err := kit.ReadBody(f, fl.file)
		if err != nil {
			return nil, err
		}

		m, ok := v.(map[string]any)
		if !ok || kit.Str(m, "name") == "" {
			return nil, clierr.Usage("the body must be a CreateLlmProxyRequest object with a name")
		}

		return m, nil
	}

	if fl.name == "" || fl.target == "" || len(fl.models) == 0 {
		return nil, clierr.Usage("--name, --target and at least one --model are required (or -f <file>)")
	}

	ctx := fl.contextPath
	if ctx == "" {
		ctx = "/" + fl.name
	}

	if fl.providerName == "" {
		fl.providerName = fl.name + "-provider"
	}

	models := make([]any, 0, len(fl.models))
	for _, m := range fl.models {
		models = append(models, map[string]any{"name": m})
	}

	security := map[string]any{"type": "API_KEY", "configuration": map[string]any{
		"source": "HEADER", "enableCustomApiKeyHeader": false, "propagateApiKey": false,
	}}
	if fl.plan == "keyless" {
		security = map[string]any{"type": "KEY_LESS"}
	}

	body := map[string]any{
		"name": fl.name, "version": fl.version, "type": "universal", "deploy": fl.deploy,
		"providers": []any{map[string]any{
			"kind": "inline", "name": fl.providerName, "provider": fl.format, "target": fl.target,
			"authentication": map[string]any{"type": "NONE"}, "models": models,
		}},
		"entrypointConfig": map[string]any{"contextPath": ctx, "enforceUsage": true, "injectTokenHeaders": false},
		"plans": []any{map[string]any{
			"name": fl.name + "-" + fl.plan, "validation": "AUTO", "commentRequired": false, "security": security,
		}},
	}

	if fl.description != "" {
		body["description"] = fl.description
	}

	return body, nil
}

// validateProviders checks every inline provider against the connector
// schema (GET …/_schema): its required keys are present and its request
// format is one the connector knows. A refusal (exit 7) makes no write.
func validateProviders(f *factory.Factory, body map[string]any) error {
	raw, err := f.AI().LLMProxySchema("")
	if err != nil {
		return err
	}

	s, err := kit.Object(raw)
	if err != nil {
		return err
	}

	prov, _ := s["provider"].(map[string]any)
	props, _ := prov["properties"].(map[string]any)
	format, _ := props["provider"].(map[string]any)
	known := map[string]bool{}

	for _, v := range asList(format["enum"]) {
		if str, ok := v.(string); ok {
			known[str] = true
		}
	}

	providers := asList(body["providers"])
	if len(providers) == 0 {
		return clierr.Invalid("an LLM proxy needs at least one provider")
	}

	for i, p := range providers {
		pm, _ := p.(map[string]any)
		if pm == nil || kit.Str(pm, "kind") != "inline" {
			continue
		}

		for _, r := range asList(prov["required"]) {
			if k, _ := r.(string); k != "" && pm[k] == nil {
				return clierr.Invalid("provider %d misses %q, which the connector schema requires", i, k)
			}
		}

		if len(known) > 0 && !known[kit.Str(pm, "provider")] {
			return clierr.Invalid("provider %d: format %q is not one the connector knows", i, clierr.Sanitize(kit.Str(pm, "provider")))
		}
	}

	return nil
}

// verifyFree runs the two pre-flight checks (they persist nothing): every
// context path given must be free, and so must the name's entity id.
func verifyFree(f *factory.Factory, name string, paths ...string) error {
	var list []any

	for _, p := range paths {
		if p != "" {
			list = append(list, map[string]any{"path": p})
		}
	}

	if len(list) > 0 {
		raw, err := f.AI().VerifyLLMProxy("paths", map[string]any{"paths": list})
		if err != nil {
			return err
		}

		if v, err := kit.Object(raw); err != nil || v["ok"] != true {
			return clierr.Conflict("the context path %s is not available", quoted(paths))
		}
	}

	raw, err := f.AI().VerifyLLMProxy("entity-id", map[string]any{"name": name})
	if err != nil {
		return err
	}

	if v, err := kit.Object(raw); err != nil || v["available"] != true {
		return clierr.Conflict("the name %q is not available (its entity id is taken)", clierr.Sanitize(name))
	}

	return nil
}

func readBack(f *factory.Factory, id, status string) (kit.Outcome, error) {
	if id == "" {
		return kit.Outcome{}, clierr.Invalid("the server answered without an id")
	}

	raw, err := f.AI().GetLLMProxy(id)
	if err != nil {
		return kit.Outcome{}, err
	}

	p, err := kit.Object(raw)
	if err != nil {
		return kit.Outcome{}, err
	}

	fields := map[string]any{
		"name": p["name"], "contextPath": p["contextPath"], "entityId": p["entityId"],
		"providers": len(asList(p["providers"])), "modelCount": p["modelCount"],
	}

	if state, err := f.AI().DeploymentState(id); err == nil {
		fields["deploymentState"] = state
	}

	return kit.Outcome{ID: id, Status: status, Fields: fields}, nil
}

func asList(v any) []any {
	l, _ := v.([]any)

	return l
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, word)
	}

	return fmt.Sprintf("%d %ss", n, word)
}

// quoted lists paths for a message, each quoted and sanitized.
func quoted(paths []string) string {
	q := make([]string, 0, len(paths))
	for _, p := range paths {
		if p != "" {
			q = append(q, fmt.Sprintf("%q", clierr.Sanitize(p)))
		}
	}

	return strings.Join(q, ", ")
}
