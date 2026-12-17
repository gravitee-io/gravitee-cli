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

package sharedpolicygroup

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
)

// updatable are the fields PUT accepts; apiType and phase are fixed at
// creation.
var updatable = []string{"name", "description", "prerequisiteMessage", "steps"}

const updateLong = `Change the name, description or steps of a shared policy group (apiType and
phase are fixed at creation). -f takes a body like 'get -o json' prints; flags
change one field. A change that leaves the group as it is sends nothing
("unchanged"). A deployed group reads PENDING until it is deployed again.

On a DEPLOYED or PENDING group, a change that removes, disables, edits or
reorders a step is dangerous (the flows that call the group would lose or
change a check once it is deployed): gctl prints the plan with the steps
involved and refuses (exit 2, nothing sent) until confirmed with --confirm
<token> from --dry-run, or --yes on a terminal. Adding steps at the end, or
changing the name or description, stays a write.`

func newUpdateCmd(f *factory.Factory) *cobra.Command {
	var (
		file, name, description, steps string
		opts                           aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "update <id> (-f <file> | --name | --description | --steps)",
		Short: "Change a shared policy group",
		Long:  updateLong,
		Example: `  gctl apim shared-policy-group update 8a7b3c4d-1234-5678-abcd-ef0123456789 --description "v2"
  gctl apim shared-policy-group update 8a7b3c4d-1234-5678-abcd-ef0123456789 -f group.json`,
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			id := args[0]

			curRaw, err := getGroup(f, id)
			if err != nil {
				return err
			}

			current, err := aiop.Decode(curRaw)
			if err != nil {
				return err
			}

			next, err := updateBody(f, c, current, file, name, description, steps)
			if err != nil {
				return err
			}

			w := &aiop.Write{F: f, Cmd: c, Opts: opts, Tier: cmdmeta.TierWrite}
			w.Unchanged = aicmd.Action{ID: id, Status: "unchanged"}

			if !sameFields(current, next) {
				planUpdate(w, groupPath(f, id), id, curRaw, current, next)
			}

			return w.Run(func() (aicmd.Action, error) {
				raw, _ := json.Marshal(next)
				if _, err := f.APIM().UpdateSharedPolicyGroup(id, raw); err != nil {
					return aicmd.Action{}, err
				}

				back, err := f.APIM().GetSharedPolicyGroup(id)
				if err != nil {
					return aicmd.Action{}, err
				}

				bm, _ := aiop.Decode(back)
				if !sameFields(bm, next) {
					return aicmd.Action{}, clierr.Conflict("the group read back differs from the update sent")
				}

				return aicmd.Action{ID: id, Status: "updated", Fields: map[string]any{"lifecycleState": aiop.Str(bm, "lifecycleState")}}, nil
			})
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "JSON body file (- reads stdin)")
	cmd.Flags().StringVar(&name, "name", "", "New name")
	cmd.Flags().StringVar(&description, "description", "", "New description")
	cmd.Flags().StringVar(&steps, "steps", "", "New steps as a JSON array")
	aicmd.AddConfirmFlags(cmd, &opts)

	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	return cmd
}

// planUpdate plans the PUT; on a live group, a change that loses or alters
// a check is dangerous and the plan names the steps (SEC-06).
func planUpdate(w *aiop.Write, path, id string, curRaw []byte, current, next map[string]any) {
	w.Items = []aicmd.PlanItem{{Action: "update", Method: http.MethodPut, Path: path, Kind: "SharedPolicyGroup",
		ID: id, BeforeDigest: aicmd.BeforeDigest(curRaw), BodyDigest: aicmd.BodyDigest(next)}}
	w.Notes = []string{"a deployed group reads PENDING until it is deployed again"}

	if !live(current) {
		return
	}

	if reasons := weakenedSteps(current["steps"], next["steps"]); len(reasons) > 0 {
		w.Tier = cmdmeta.TierDangerous
		w.Notes = append(w.Notes, reasons...)
		w.Notes = append(w.Notes, "the flows that call this group lose or change these checks once it is deployed")
	}
}

// live reports whether the gateways run the group's steps (DEPLOYED) or ran
// an earlier version of them (PENDING).
func live(group map[string]any) bool {
	switch aiop.Str(group, "lifecycleState") {
	case "DEPLOYED", "PENDING":
		return true
	}

	return false
}

// stepKey is what a step does on the gateway; its name and description are
// labels only.
func stepKey(step map[string]any) string {
	b, _ := json.Marshal(map[string]any{
		"policy": step["policy"], "configuration": step["configuration"], "condition": step["condition"],
		"messageCondition": step["messageCondition"],
	})

	return string(b)
}

func enabled(step map[string]any) bool {
	e, isBool := step["enabled"].(bool)

	return !isBool || e
}

func stepMaps(v any) []map[string]any {
	items, _ := v.([]any)
	out := make([]map[string]any, 0, len(items))

	for _, it := range items {
		m, _ := it.(map[string]any)
		if m == nil {
			m = map[string]any{}
		}

		out = append(out, m)
	}

	return out
}

// weakenedSteps lists the enabled steps of cur that next no longer runs as
// they are, in the same order: removed, disabled, edited (policy,
// configuration or condition) or moved before another step. Steps added
// after them are not listed. Each reason is a plan note with the step's
// name and policy, sanitised (SEC-10).
func weakenedSteps(cur, next any) []string {
	after := stepMaps(next)
	pos := 0

	var reasons []string

	for i, step := range stepMaps(cur) {
		if !enabled(step) {
			continue
		}

		matched := false

		for j := pos; j < len(after); j++ {
			if enabled(after[j]) && stepKey(after[j]) == stepKey(step) {
				pos, matched = j+1, true

				break
			}
		}

		if !matched {
			reasons = append(reasons, fmt.Sprintf("step %d %s is removed, disabled, edited or moved", i+1, stepLabel(step)))
		}
	}

	return reasons
}

func stepLabel(step map[string]any) string {
	return fmt.Sprintf("%q (%s)", aicmd.Cell(aiop.Str(step, "name")), aicmd.Cell(aiop.Str(step, "policy")))
}

// stepNotes lists the steps a deploy publishes.
func stepNotes(group map[string]any) []string {
	steps := stepMaps(group["steps"])
	if len(steps) == 0 {
		return []string{"the group has no steps: the flows that call it run nothing for it"}
	}

	notes := make([]string, 0, len(steps))

	for i, step := range steps {
		n := fmt.Sprintf("step %d: %s", i+1, stepLabel(step))
		if !enabled(step) {
			n += ", disabled"
		}

		notes = append(notes, n)
	}

	return notes
}

func updateBody(f *factory.Factory, c *cobra.Command, current map[string]any, file, name, description, steps string) (map[string]any, error) {
	next := map[string]any{}
	for _, k := range updatable {
		if v, ok := current[k]; ok {
			next[k] = v
		}
	}

	flagForm := c.Flags().Changed("name") || c.Flags().Changed("description") || c.Flags().Changed("steps")

	switch {
	case file != "" && flagForm:
		return nil, clierr.Usage("-f cannot be combined with --name, --description or --steps")
	case file != "":
		body, err := aiop.ReadObject(file, f.IOStreams.In)
		if err != nil {
			return nil, err
		}

		for _, k := range updatable {
			if v, ok := body[k]; ok {
				next[k] = v
			}
		}
	case !flagForm:
		return nil, clierr.Usage("nothing to change: give -f, --name, --description or --steps")
	}

	if c.Flags().Changed("name") {
		next["name"] = name
	}

	if c.Flags().Changed("description") {
		next["description"] = description
	}

	if c.Flags().Changed("steps") {
		var list []any
		if err := json.Unmarshal([]byte(steps), &list); err != nil {
			return nil, clierr.Usage("--steps must be a JSON array of steps")
		}

		aiop.RegisterSecrets(list)
		next["steps"] = list
	}

	return next, nil
}

func sameFields(current, next map[string]any) bool {
	for _, k := range updatable {
		a, _ := json.Marshal(current[k])
		b, _ := json.Marshal(next[k])

		if string(a) != string(b) {
			return false
		}
	}

	return true
}

// lifecycleCmd builds deploy and undeploy: read the group, send nothing when
// it is already in the wanted state, else plan and POST the action.
func lifecycleCmd(f *factory.Factory, verb, action, wanted, tier, long string, notes []string,
	call func(id string) (json.RawMessage, error),
) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:     verb + " <id>",
		Short:   map[string]string{"deploy": "Deploy a shared policy group to the gateways", "undeploy": "Remove a shared policy group from the gateways"}[verb],
		Long:    long,
		Example: "  gctl apim shared-policy-group " + verb + " 8a7b3c4d-1234-5678-abcd-ef0123456789",
		Args:    cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			id := args[0]

			curRaw, err := getGroup(f, id)
			if err != nil {
				return err
			}

			cur, err := aiop.Decode(curRaw)
			if err != nil {
				return err
			}

			w := &aiop.Write{F: f, Cmd: c, Opts: opts, Tier: tier, Notes: append([]string{}, notes...)}
			w.Unchanged = aicmd.Action{ID: id, Status: "unchanged", Fields: map[string]any{"lifecycleState": aiop.Str(cur, "lifecycleState")}}

			if aiop.Str(cur, "lifecycleState") != wanted {
				w.Items = []aicmd.PlanItem{{Action: verb, Method: http.MethodPost, Path: groupPath(f, id, action), Kind: "SharedPolicyGroup",
					ID: id, Description: aiop.Str(cur, "lifecycleState") + " -> " + wanted, BeforeDigest: aicmd.BeforeDigest(curRaw)}}

				if verb == "deploy" {
					deployPlan(w, cur)
				}
			}

			return w.Run(func() (aicmd.Action, error) {
				if _, err := call(id); err != nil {
					return aicmd.Action{}, err
				}

				back, err := f.APIM().GetSharedPolicyGroup(id)
				if err != nil {
					return aicmd.Action{}, err
				}

				bm, _ := aiop.Decode(back)

				return aicmd.Action{ID: id, Status: verb + "ed", Fields: map[string]any{"lifecycleState": aiop.Str(bm, "lifecycleState")}}, nil
			})
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)

	if tier == cmdmeta.TierDangerous {
		cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	} else {
		cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
		cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	}

	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	return cmd
}

// deployPlan lists the steps a deploy publishes and escalates a PENDING
// group to dangerous. A PENDING group was deployed before and changed
// since, possibly by another writer; the server does not show the deployed
// steps next to the pending ones, so gctl cannot prove the change keeps
// every check, and fails closed (SEC-06: deploy publishes whatever is
// pending, someone else's change included).
func deployPlan(w *aiop.Write, cur map[string]any) {
	w.Notes = append(w.Notes, stepNotes(cur)...)

	if aiop.Str(cur, "lifecycleState") == "PENDING" {
		w.Tier = cmdmeta.TierDangerous
		w.Notes = append(w.Notes,
			"the group is PENDING: the deploy publishes the steps above in place of the deployed ones, including changes made by another writer",
			"the flows of running APIs that call it run the steps above at once")
	}
}

func newDeployCmd(f *factory.Factory) *cobra.Command {
	return lifecycleCmd(f, "deploy", "_deploy", "DEPLOYED", cmdmeta.TierWrite,
		`Deploy a shared policy group: the gateways run its current steps in every flow
that calls it. A group already DEPLOYED (no pending change) sends nothing.

The plan lists the steps the deploy publishes. Deploying an UNDEPLOYED group is
a write. Deploying a PENDING group (deployed before, changed since, possibly by
another writer) is dangerous: it replaces the steps the gateways run, and gctl
cannot read the deployed steps to prove no check is lost. gctl prints the plan
and refuses (exit 2, nothing sent) until confirmed with --confirm <token> from
--dry-run, or --yes on a terminal.`,
		nil, func(id string) (json.RawMessage, error) { return f.APIM().DeploySharedPolicyGroup(id) })
}

func newUndeployCmd(f *factory.Factory) *cobra.Command {
	return lifecycleCmd(f, "undeploy", "_undeploy", "UNDEPLOYED", cmdmeta.TierDangerous,
		`Undeploy a shared policy group. Dangerous: the flows of running APIs that call it
stop running its steps (for example the headers or checks it adds). gctl prints
the plan and refuses (exit 2) until confirmed with --confirm <token> from
--dry-run, or --yes on a terminal. An UNDEPLOYED group sends nothing.`,
		[]string{"flows of running APIs that call this group stop running its steps"},
		func(id string) (json.RawMessage, error) { return f.APIM().UndeploySharedPolicyGroup(id) })
}

func newDeleteCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a shared policy group",
		Long: `Delete a shared policy group, deployed or not (the server allows both).
Dangerous: flows that call it lose its steps. gctl reads the group, prints the
plan and refuses (exit 2) until confirmed with --confirm <token> from --dry-run,
or --yes on a terminal; it reads the group back to prove it is gone.`,
		Example: `  gctl apim shared-policy-group delete 8a7b3c4d-1234-5678-abcd-ef0123456789 --dry-run -o json
  gctl apim shared-policy-group delete 8a7b3c4d-1234-5678-abcd-ef0123456789 --confirm <token>`,
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			id := args[0]

			curRaw, err := getGroup(f, id)
			if err != nil {
				return err
			}

			cur, _ := aiop.Decode(curRaw)

			w := &aiop.Write{F: f, Cmd: c, Opts: opts, Tier: cmdmeta.TierDangerous}
			w.Items = []aicmd.PlanItem{{Action: "delete", Method: http.MethodDelete, Path: groupPath(f, id), Kind: "SharedPolicyGroup",
				ID: id, Description: aiop.Str(cur, "name") + " (" + aiop.Str(cur, "lifecycleState") + ")", BeforeDigest: aicmd.BeforeDigest(curRaw)}}
			w.Notes = []string{"flows of APIs that call this group lose its steps"}

			return w.Run(func() (aicmd.Action, error) {
				if err := f.APIM().DeleteSharedPolicyGroup(id); err != nil {
					return aicmd.Action{}, err
				}

				if _, err := f.APIM().GetSharedPolicyGroup(id); err == nil || clierr.Classify(err).Code != clierr.CodeNotFound {
					return aicmd.Action{}, clierr.Conflict("the group can still be read after the delete")
				}

				return aicmd.Action{ID: id, Status: "deleted"}, nil
			})
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	return cmd
}
