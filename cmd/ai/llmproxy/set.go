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

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

type setFlags struct {
	section, file string
	noDeploy      bool
	confirm       aicmd.ConfirmOpts
}

func newSetCmd(f *factory.Factory) *cobra.Command {
	var fl setFlags

	cmd := &cobra.Command{
		Use:   "set <apiId>",
		Short: "Replace one section of an LLM proxy, then deploy it",
		Long: "Replace one section with the -f body (the GET shape or the PUT shape both work): providers, " +
			"endpoint-group:<name>, entrypoints, flows or guardrails; 'get --section <same name>' prints a body " +
			"this takes back. A body equal to the stored section makes no PUT. The plan is dangerous (confirm " +
			"token) when the change removes or changes an enabled policy step " +
			"(an authorization PEP included) or the selectors or condition of the flow that holds it, changes the " +
			"flow execution, adds or enables a step that can send request data to another host or set identity " +
			"(http-callout, dynamic-routing, groovy, javascript, policy-assign-attributes, or a transform-headers " +
			"step on Authorization), removes a guardrail, turns enforceUsage off, or sets, replaces or detaches a provider " +
			"credential (or moves a credentialed provider to another target), or, in an endpoint group, turns " +
			"TLS checks off (trustAll, hostnameVerifier), enables or moves an upstream proxy, changes the key or " +
			"trust store, or changes the upstream headers. A flows body without flowExecution " +
			"keeps the stored one; plan flows are not set here (use 'gctl ai plan update'). Guardrail effects are " +
			"read-only on this route: a guardrails body that changes them is refused (exit 2). The proxy is deployed " +
			"afterwards only when it was DEPLOYED before the change (so no earlier pending change is published " +
			"with it), unless --no-deploy.",
		Example: `  gctl ai llm-proxy get 9f0a… --section flows -o json > flows.json
  gctl ai llm-proxy set 9f0a… --section flows -f flows.json --dry-run -o json
  gctl ai llm-proxy get 9f0a… --section endpoint-group:llm-proxy.team-llm -o json > group.json
  gctl ai llm-proxy set 9f0a… --section endpoint-group:llm-proxy.team-llm -f group.json`,
		Args: kit.IDArgs("api id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSet(f, cmd, args[0], &fl)
		},
	}

	cmd.Flags().StringVar(&fl.section, "section", "", "providers | endpoint-group:<name> | entrypoints | flows | guardrails")
	cmd.Flags().StringVarP(&fl.file, "file", "f", "", "Section body (JSON or YAML; - for stdin)")
	cmd.Flags().BoolVar(&fl.noDeploy, "no-deploy", false, "Leave the change undeployed (NEED_REDEPLOY)")
	kit.AddWriteFlags(cmd, &fl.confirm)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.SecurityRelevant(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma, cmdmeta.SurfaceManagement)

	return cmd
}

func runSet(f *factory.Factory, cmd *cobra.Command, id string, fl *setFlags) error {
	sec, err := section(f, id, fl.section)
	if err != nil {
		return err
	}

	body, err := kit.ReadBody(f, fl.file)
	if err != nil {
		return err
	}

	// the deploy after the PUT publishes whatever is pending, so it
	// runs only when nothing was pending before this change.
	pre, err := f.AI().DeploymentState(id)
	if err != nil {
		return err
	}

	deployAfter := !fl.noDeploy && pre == "DEPLOYED"
	sec.Notes = append(sec.Notes, "deploymentState before the change: "+pre)

	var extra []aicmd.PlanItem

	switch {
	case deployAfter:
		extra = append(extra, kit.Mutation("deploy", "POST", "{V2}/apis/"+id+"/deployments", "LLMProxy", id,
			"deploy when the change leaves the proxy NEED_REDEPLOY", nil))
	case !fl.noDeploy:
		sec.Notes = append(sec.Notes, "not deployed afterwards: the proxy was "+pre+" before this change, and a deploy "+
			"would also publish the earlier pending change; review it, then run 'gctl ai llm-proxy deploy "+id+"'")
	}

	return kit.RunSet(f, cmd, fl.confirm, id, sec, body, extra, func(fields map[string]any) error {
		state, err := f.AI().DeploymentState(id)
		if err != nil {
			return err
		}

		if state == "NEED_REDEPLOY" && deployAfter {
			out, err := deploy(f, id, "gctl ai llm-proxy set "+sec.Name)
			if err != nil {
				return err
			}

			state = fmt.Sprint(out.Fields["deploymentState"])
		}

		fields["deploymentState"] = state

		return nil
	})
}

// section resolves a --section word to its read, projection, write and
// escalation rules (shapes).
func section(f *factory.Factory, id, name string) (kit.Section, error) {
	sec := kit.Section{Name: name, BaseTier: cmdmeta.TierWrite, Path: Path(id) + "/" + name,
		ServerKeys: map[string]bool{"id": true, "entityId": true}}
	write := func(s, group string) func(any) ([]byte, error) {
		return func(b any) ([]byte, error) { return f.AI().UpdateLLMProxySection(id, s, group, b) }
	}

	switch {
	case name == "providers":
		sec.Read = func() ([]byte, error) { return f.AI().GetLLMProxy(id) }
		sec.Project = projectProviders
		sec.Normalize = normalizeProviders
		sec.Write = write("providers", "")
		sec.Escalate = escalateProviders
	case strings.HasPrefix(name, "endpoint-group:"):
		group := strings.TrimPrefix(name, "endpoint-group:")
		if group == "" {
			return sec, clierr.Usage("--section endpoint-group:<name> needs the group name (see get --section endpoint-groups)")
		}

		sec.Path = Path(id) + "/endpoint-groups/" + group
		sec.Read = func() ([]byte, error) { return f.AI().LLMProxySection(id, "endpoint-groups") }
		sec.Project = projectGroup(group)
		sec.Normalize = keep("name", "sharedConfiguration")
		sec.Write = write("endpoint-groups", group)
		sec.Escalate = escalateEndpointGroup
	case name == "entrypoints":
		sec.Read = func() ([]byte, error) { return f.AI().LLMProxySection(id, "entrypoints") }
		sec.Project = keep("paths", "enforceUsage", "injectTokenHeaders", "options")
		sec.Normalize = sec.Project
		sec.Write = write("entrypoints", "")
		sec.Escalate = kit.EnforceUsageOff
	case name == "flows":
		sec.Read = func() ([]byte, error) { return f.AI().LLMProxySection(id, "flows") }
		sec.Project = projectFlows
		sec.Normalize = normalizeFlows
		sec.Complete = completeFlows
		sec.Write = write("flows", "")
		sec.Escalate = escalateFlows
	case name == "guardrails":
		sec.Read = func() ([]byte, error) { return f.AI().LLMProxySection(id, "guardrails") }
		sec.Project = guardrailIDs
		sec.Normalize = guardrailIDs
		sec.Check = effectsUnchanged
		sec.Write = write("guardrails", "")
		sec.Escalate = escalateGuardrails
	default:
		return sec, clierr.Usage("--section must be providers, endpoint-group:<name>, entrypoints, flows or guardrails")
	}

	return sec, nil
}

func obj(v any) (map[string]any, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, clierr.Usage("the section body must be a JSON object")
	}

	return m, nil
}

// keep projects an object onto some of its keys.
func keep(keys ...string) func(any) (any, error) {
	return func(v any) (any, error) {
		m, err := obj(v)
		if err != nil {
			return nil, err
		}

		out := map[string]any{}

		for _, k := range keys {
			if x, ok := m[k]; ok {
				out[k] = x
			}
		}

		return out, nil
	}
}

// providerReadOnly are provider keys the server derives (never sent back).
var providerReadOnly = map[string]bool{"routingName": true}

func cleanProviders(list []any) []any {
	out := make([]any, 0, len(list))

	for _, p := range list {
		pm, _ := p.(map[string]any)
		if pm == nil {
			continue
		}

		c := map[string]any{}

		for k, v := range pm {
			if !providerReadOnly[k] {
				c[k] = v
			}
		}

		out = append(out, c)
	}

	return out
}

func projectProviders(v any) (any, error) {
	m, err := obj(v)
	if err != nil {
		return nil, err
	}

	return map[string]any{"providers": cleanProviders(asList(m["providers"]))}, nil
}

func normalizeProviders(v any) (any, error) {
	if l, ok := v.([]any); ok {
		return map[string]any{"providers": cleanProviders(l)}, nil
	}

	return projectProviders(v)
}

func projectGroup(group string) func(any) (any, error) {
	return func(v any) (any, error) {
		for _, g := range asList(v) {
			if gm, _ := g.(map[string]any); gm != nil && kit.Str(gm, "name") == group {
				return map[string]any{"name": gm["name"], "sharedConfiguration": gm["sharedConfiguration"]}, nil
			}
		}

		return nil, clierr.NotFound("the proxy has no endpoint group %q", clierr.Sanitize(group))
	}
}

func projectFlows(v any) (any, error) {
	m, err := obj(v)
	if err != nil {
		return nil, err
	}

	flows := m["flows"]
	if flows == nil {
		flows = []any{}
	}

	return map[string]any{"commonFlows": flows, "flowExecution": m["flowExecution"]}, nil
}

// normalizeFlows accepts the GET shape ({flows, flowExecution}) or the PUT
// shape ({commonFlows, flowExecution}). Plan flows (a "plans" key) are
// refused: the flows GET does not read them back, so a change to them could
// neither be compared nor verified.
func normalizeFlows(v any) (any, error) {
	m, err := obj(v)
	if err != nil {
		return nil, err
	}

	if _, ok := m["plans"]; ok {
		return nil, clierr.Usage("a flows body cannot carry plans: plan flows are not read back or checked by this leaf").
			WithHint("drop the plans key; change a plan's flows with 'gctl ai plan update --api <apiId> <planId> -f'")
	}

	if _, ok := m["commonFlows"]; !ok {
		return projectFlows(m)
	}

	return map[string]any{"commonFlows": m["commonFlows"], "flowExecution": m["flowExecution"]}, nil
}

// completeFlows keeps the stored flowExecution when the body has none, so
// the PUT never relies on a server default for the mode.
func completeFlows(before, want any) any {
	w, _ := want.(map[string]any)
	b, _ := before.(map[string]any)

	if w != nil && w["flowExecution"] == nil && b["flowExecution"] != nil {
		w["flowExecution"] = b["flowExecution"]
	}

	return want
}

func guardrailIDs(v any) (any, error) {
	m, err := obj(v)
	if err != nil {
		return nil, err
	}

	out := map[string]any{}

	for _, phase := range []string{"request", "response"} {
		ids := []any{}

		for _, g := range asList(m[phase]) {
			switch x := g.(type) {
			case string:
				ids = append(ids, x)
			case map[string]any:
				ids = append(ids, x["guardrailId"])
			}
		}

		out[phase] = ids
	}

	return out, nil
}

// effectsUnchanged refuses a guardrails body whose effects differ from the
// stored ones: the route takes guardrail ids only, so effects cannot be
// set here, and a body that changes them would otherwise report
// "unchanged" while the change was dropped.
func effectsUnchanged(stored, body any) error {
	st, _ := stored.(map[string]any)
	b, _ := body.(map[string]any)

	for _, phase := range []string{"request", "response"} {
		storedEffects := map[string]any{}

		for _, g := range asList(st[phase]) {
			if gm, _ := g.(map[string]any); gm != nil {
				storedEffects[fmt.Sprint(gm["guardrailId"])] = gm["effects"]
			}
		}

		for _, g := range asList(b[phase]) {
			gm, _ := g.(map[string]any)
			if gm == nil {
				continue
			}

			effects, given := gm["effects"]
			if !given {
				continue
			}

			id := fmt.Sprint(gm["guardrailId"])
			if !sameEffects(effects, storedEffects[id]) {
				return clierr.Usage("guardrail %s (%s phase): effects are read-only on this route; nothing was sent",
					clierr.Sanitize(id), phase).
					WithHint("send the guardrail ids only (or the effects as stored); this route attaches and " +
						"detaches guardrails, it does not set their effects")
			}
		}
	}

	return nil
}

// sameEffects compares two effects lists; missing, null and [] are the same.
func sameEffects(a, b any) bool {
	if len(asList(a)) == 0 && len(asList(b)) == 0 {
		return true
	}

	return kit.Equal(a, b)
}

// escalateProviders is T4 for the providers section: a provider credential
// set, replaced or detached, or a credentialed provider sent to another
// target (the stored credential would go to the new host).
func escalateProviders(before, after any) []string {
	stored := map[string]map[string]any{}

	b, _ := before.(map[string]any)
	for _, p := range asList(b["providers"]) {
		if pm, _ := p.(map[string]any); pm != nil {
			stored[kit.Str(pm, "name")] = pm
		}
	}

	a, _ := after.(map[string]any)

	var reasons []string

	for _, p := range asList(a["providers"]) {
		pm, _ := p.(map[string]any)
		if pm == nil {
			continue
		}

		name := kit.Str(pm, "name")
		old := stored[name]

		switch {
		case old == nil:
			if kit.HasCredential(pm) {
				reasons = append(reasons, fmt.Sprintf("provider %q is added with a credential", name))
			}
		case !sameCredential(old, pm):
			reasons = append(reasons, fmt.Sprintf("provider %q: its credential is set, replaced or detached", name))
		case kit.HasCredential(old) && (!kit.Equal(old["target"], pm["target"]) || !kit.Equal(old["catalogSourceId"], pm["catalogSourceId"])):
			reasons = append(reasons, fmt.Sprintf("provider %q: its target changes while a credential is attached (the credential goes to %s)",
				name, kit.Host(kit.Str(pm, "target"))))
		}
	}

	return reasons
}

// credentialKeys are the provider keys that carry or name a credential.
var credentialKeys = []string{"authentication", "credentials", "credentialId"}

func sameCredential(a, b map[string]any) bool {
	for _, k := range credentialKeys {
		if !kit.Equal(kit.Prune(a[k]), kit.Prune(b[k])) {
			return false
		}
	}

	return true
}

func escalateFlows(before, after any) []string {
	b, _ := before.(map[string]any)
	a, _ := after.(map[string]any)

	reasons := kit.FlowStepReasons(b["commonFlows"], a["commonFlows"])

	if a["flowExecution"] != nil && !kit.Equal(a["flowExecution"], b["flowExecution"]) {
		reasons = append(reasons, "the flow execution mode changes (it decides which flows run)")
	}

	return reasons
}

func escalateGuardrails(before, after any) []string {
	b, _ := before.(map[string]any)
	a, _ := after.(map[string]any)

	var reasons []string

	for _, phase := range []string{"request", "response"} {
		kept := map[string]bool{}
		for _, id := range asList(a[phase]) {
			kept[fmt.Sprint(id)] = true
		}

		for _, id := range asList(b[phase]) {
			if !kept[fmt.Sprint(id)] {
				reasons = append(reasons, fmt.Sprintf("guardrail %v is removed from the %s phase", id, phase))
			}
		}
	}

	return reasons
}
