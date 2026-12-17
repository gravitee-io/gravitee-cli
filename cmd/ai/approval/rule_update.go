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

package approval

import (
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/observe/leaf"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// ruleRequestFields are the fields of ApprovalRuleRequest (spec).
var ruleRequestFields = []string{
	"name", "description", "enabled", "toolPattern", "toolIds", "argumentConditions", "approvers", "ruleAccess",
	"timeToDecideSeconds", "timeToRunSeconds", "priority", "notifications",
}

// ruleReadOnlyFields are the other fields of ApprovalRule (spec): a patch
// copied from `rule get` may carry them; they are ignored.
var ruleReadOnlyFields = []string{"id", "tools", "version", "createdAt", "updatedAt", "canManage", "published", "unpublishedSince"}

// ruleMaskOK is where a masked value keeps the stored one (spec: a rule
// destination's webhook target is read masked and kept when sent back so).
var ruleMaskOK = []string{"notifications.destinations[].target"}

// RuleRequest turns a rule as read (GET) into the body of a PUT: the
// request fields only, approvers and rule access as {type,id}, and the
// notifications without their read-only details.
func RuleRequest(rule map[string]any) map[string]any {
	req := leaf.Pick(rule, ruleRequestFields...)

	for _, k := range []string{"approvers", "ruleAccess"} {
		list, ok := req[k].([]any)
		if !ok {
			continue
		}

		out := make([]any, 0, len(list))

		for _, x := range list {
			if m, ok := x.(map[string]any); ok {
				out = append(out, leaf.Pick(m, "type", "id"))
			}
		}

		req[k] = out
	}

	if n, ok := req["notifications"].(map[string]any); ok {
		req["notifications"] = leaf.Pick(n, "mode", "destinationIds", "destinations", "reminderIntervalMinutes")
	}

	return req
}

// RuleEscalations lists why an update removes protection (07 T7: a rule
// disabled, a tool removed, the pattern changed or narrowed, or conditions
// changed so fewer calls are held) or widens who controls it (04 §2.4: an
// approver added can release held calls, a rule-access entry added can
// reconfigure the rule). Any reason makes the plan dangerous.
func RuleEscalations(before, after map[string]any) []string {
	var reasons []string

	if before["enabled"] == true && after["enabled"] != true {
		reasons = append(reasons, "the rule is disabled: its tool calls stop waiting for approval")
	}

	if removed(before["toolIds"], after["toolIds"]) {
		reasons = append(reasons, "catalog tools are removed from the rule")
	}

	if !leaf.Same(before["toolPattern"], after["toolPattern"]) && before["toolPattern"] != nil {
		reasons = append(reasons, "the tool pattern changes: it may hold fewer calls")
	}

	if !leaf.Same(before["argumentConditions"], after["argumentConditions"]) {
		reasons = append(reasons, "the argument conditions change: they may hold fewer calls")
	}

	if added(before["approvers"], after["approvers"]) {
		reasons = append(reasons, "approvers are added: more people can release held calls")
	}

	if added(before["ruleAccess"], after["ruleAccess"]) {
		reasons = append(reasons, "rule access is widened: more people can change or delete the rule")
	}

	return reasons
}

// added reports an {type,id} entry of after that before does not have.
func added(before, after any) bool {
	key := func(x any) string {
		m, _ := x.(map[string]any)

		return fmt.Sprint(m["type"], "\x00", m["id"])
	}

	b, _ := before.([]any)
	a, _ := after.([]any)

	had := map[string]bool{}
	for _, x := range b {
		had[key(x)] = true
	}

	for _, x := range a {
		if !had[key(x)] {
			return true
		}
	}

	return false
}

func removed(before, after any) bool {
	b, _ := before.([]any)
	a, _ := after.([]any)

	keep := map[string]bool{}
	for _, x := range a {
		keep[fmt.Sprint(x)] = true
	}

	for _, x := range b {
		if !keep[fmt.Sprint(x)] {
			return true
		}
	}

	return false
}

func newRuleUpdateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		file string
	)

	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update an approval rule",
		Long: "Update an approval rule: the file's top-level fields replace the current ones (GET, merge, PUT with " +
			"the current version). The plan is dangerous when the change can remove protection or widen control: " +
			"the rule is disabled, a tool is removed, the tool pattern or the argument conditions change, an " +
			"approver or a rule-access entry is added. An unknown field, or a masked value other than a webhook " +
			"destination's target, is refused before any change (exit 2). Nothing is sent when the merge changes " +
			"nothing.",
		Example: `  gctl ai approval rule update <id> -f patch.json --dry-run
  echo '{"enabled": false}' | gctl ai approval rule update <id> -f - --confirm <token>`,
		Args: aicmd.ExactArgs("id"),
		RunE: func(c *cobra.Command, args []string) error {
			return runRuleUpdate(f, c, opts, args[0], file)
		},
	}

	leaf.FileFlag(cmd, &file, "Fields to change (JSON or YAML, - for stdin)")
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)
	cmdmeta.SecurityRelevant(cmd)
	cmdmeta.Idempotent(cmd, true)

	return leaf.MarkWrite(cmd, cmdmeta.TierDangerous, &opts)
}

func runRuleUpdate(f *factory.Factory, c *cobra.Command, opts aicmd.ConfirmOpts, id, file string) error {
	patch, err := leaf.ReadBody(f, file)
	if err != nil {
		return err
	}

	if err = leaf.RefuseUnknown(patch, ruleRequestFields, ruleReadOnlyFields); err != nil {
		return err
	}

	before, err := f.AI().GetApprovalRule(id)
	if err != nil {
		return err
	}

	doc, err := leaf.Decode(before)
	if err != nil {
		return err
	}

	rule, _ := doc.(map[string]any)
	current := RuleRequest(rule)
	desired := leaf.Merge(current, leaf.Pick(patch, ruleRequestFields...))

	tier, notes := cmdmeta.TierWrite, RuleEscalations(current, desired)
	if len(notes) > 0 {
		tier = cmdmeta.TierDangerous
	}

	body := leaf.Merge(desired, map[string]any{"version": rule["version"]})

	m := leaf.Mutation{
		Cmd: c, Opts: opts, Tier: tier, Notes: notes, Body: body, MaskOK: ruleMaskOK,
		Items: []aicmd.PlanItem{leaf.Item("update", http.MethodPut, rulesPath+"/"+id, "approval-rule", id, body, before)},
		Do: func() (aicmd.Action, error) {
			if _, err := f.AI().UpdateApprovalRule(id, body); err != nil {
				return aicmd.Action{}, err
			}

			return ruleReadBack(f, id, desired, "updated")
		},
	}

	if leaf.Same(current, desired) {
		return leaf.Unchanged(f, m, aicmd.Action{ID: id, Fields: leaf.Pick(rule, "name", "enabled", "version")})
	}

	return leaf.Run(f, m)
}
