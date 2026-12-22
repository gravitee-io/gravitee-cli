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

package guardrail

import (
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/redact"
)

// DefaultDeployLabel labels deployments made by gctl.
const DefaultDeployLabel = "gctl ai guardrail deploy"

func newDeployCmd(f *factory.Factory) *cobra.Command {
	var (
		label   string
		confirm aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "deploy <id>",
		Short: "Deploy a guardrail to the APIs that reference it",
		Long: "Deploy the current version of a guardrail. The plan lists every API it reaches (the APIs that reference " +
			"it) and compares the version with the deployed revision: removing, disabling or reconfiguring an enabled " +
			"policy, or changing the phase, API types or resources, is dangerous and needs --confirm (so is a deployed " +
			"revision that cannot be read). When the deployed revision already matches the current guardrail, nothing " +
			"is sent.",
		Example: "  gctl ai guardrail deploy " + exampleID + " --dry-run -o json\n  gctl ai guardrail deploy " + exampleID,
		Args:    aicmd.ExactArgs("id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDeploy(f, cmd, args[0], label, confirm)
		},
	}

	cmd.Flags().StringVar(&label, "label", DefaultDeployLabel, "Deployment label (at most 256 characters)")
	writeLeaf(cmd, &confirm, cmdmeta.TierWrite, cmdmeta.TierDangerous, true)
	cmdmeta.SecurityRelevant(cmd)

	return cmd
}

// deployedFields are the parts of a guardrail a deployment carries.
var deployedFields = []string{"name", "phase", "apiTypes", "policies", "resources"}

// deployedRevision reads the revision that is live. It returns nil, nil
// when nothing is live (UNDEPLOYED); a live guardrail whose revision cannot
// be read is an error, so the caller fails closed.
func deployedRevision(f *factory.Factory, g *guardrail) (map[string]any, error) {
	if g.state() == stateUndeployed {
		return nil, nil
	}

	rev := aiop.Str(g.m, "deployedRevisionId")
	if rev == "" {
		return nil, clierr.Invalid("guardrail %q is %s without a deployed revision", clierr.Sanitize(g.id), clierr.Sanitize(g.state()))
	}

	data, err := f.AI().GuardrailDeployment(g.id, rev)
	if err != nil {
		return nil, err
	}

	return aiop.Decode(data)
}

func runDeploy(f *factory.Factory, cmd *cobra.Command, id, label string, confirm aicmd.ConfirmOpts) error {
	if n := utf8.RuneCountInString(label); n > gamma.MaxGuardrailLabel {
		return clierr.Usage("--label has %d characters: at most %d", n, gamma.MaxGuardrailLabel)
	}

	g, err := load(f, id)
	if err != nil {
		return err
	}

	w := &aiop.Write{
		F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierWrite,
		Unchanged: aicmd.Action{ID: id, Status: "unchanged", Fields: fields(g.m)},
	}

	cur := map[string]any{}
	for _, k := range deployedFields {
		cur[k] = g.m[k]
	}

	dep, derr := deployedRevision(f, g)

	switch {
	case derr != nil:
		// Fail closed: what goes live cannot be compared with what is live.
		w.Tier = cmdmeta.TierDangerous
		w.Notes = append(w.Notes, "the deployed revision could not be read, so the change cannot be checked: treated as weakening")
	case dep != nil && g.state() == stateDeployed && same(dep, cur):
		return w.Run(nil)
	case dep != nil:
		if lost := weakenings(dep, g.m); len(lost) > 0 {
			w.Tier = cmdmeta.TierDangerous
			w.Notes = append(w.Notes, "compared with the deployed revision: "+strings.Join(lost, "; "))
		}
	}

	notes, err := reachNotes(f, id, "deploying")
	if err != nil {
		return err
	}

	body := map[string]string{"deploymentLabel": label}
	w.Notes = append(w.Notes, notes...)
	w.Items = []aicmd.PlanItem{{
		Action: "deploy", Method: http.MethodPost, Path: path(id, "_deploy"), Kind: "Guardrail", ID: id,
		BeforeDigest: aicmd.BeforeDigest(g.raw), BodyDigest: aicmd.BodyDigest(body),
	}}

	return w.Run(func() (aicmd.Action, error) {
		if _, err := f.AI().DeployGuardrail(id, label); err != nil {
			return aicmd.Action{}, err
		}

		after, err := load(f, id)
		if err != nil {
			return aicmd.Action{}, err
		}

		if after.state() != stateDeployed {
			return aicmd.Action{}, aiop.Mismatch("lifecycleState", stateDeployed, after.state())
		}

		// Every deployment is a new revision: the same revision id as
		// before means the deploy did not happen.
		rev := aiop.Str(after.m, "deployedRevisionId")
		if before := aiop.Str(g.m, "deployedRevisionId"); rev == "" || rev == before {
			return aicmd.Action{}, aiop.Mismatch("deployedRevisionId", "a new revision", rev)
		}

		out := fields(after.m)
		out["deployedRevisionId"] = rev

		return aicmd.Action{ID: id, Status: "deployed", Fields: out}, nil
	})
}

func newUndeployCmd(f *factory.Factory) *cobra.Command {
	var confirm aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "undeploy <id>",
		Short: "Undeploy a guardrail",
		Long: "Withdraw a guardrail that no API references any more. The server refuses to undeploy a guardrail " +
			"an API still runs (409), so while 'gctl ai guardrail apis <id>' lists any API, gctl refuses at plan " +
			"time (exit 6, no token), names the APIs and the command that detaches it from each LLM proxy " +
			"('gctl ai llm-proxy set <apiId> --section guardrails'). Dangerous (a protection is turned off). " +
			"Already undeployed: nothing is sent.",
		Example: "  gctl ai guardrail apis " + exampleUnref + " -o json\n" +
			"  gctl ai guardrail undeploy " + exampleUnref + " --dry-run -o json",
		Args: aicmd.ExactArgs("id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			g, err := load(f, args[0])
			if err != nil {
				return err
			}

			w := &aiop.Write{
				F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierDangerous,
				Unchanged: aicmd.Action{ID: g.id, Status: "unchanged", Fields: fields(g.m)},
			}

			if g.state() == stateUndeployed {
				return w.Run(nil)
			}

			if err := refuseWhileReferenced(f, g.id); err != nil {
				return err
			}

			w.Notes = []string{"no API references the guardrail"}
			w.Items = []aicmd.PlanItem{{
				Action: "undeploy", Method: http.MethodPost, Path: path(g.id, "_undeploy"), Kind: "Guardrail", ID: g.id,
				BeforeDigest: aicmd.BeforeDigest(g.raw),
			}}

			return w.Run(func() (aicmd.Action, error) {
				return stateChange(f, g.id, "undeployed", func() error {
					_, err := f.AI().UndeployGuardrail(g.id)

					return err
				}, func(after *guardrail) error {
					if after.state() != stateUndeployed {
						return aiop.Mismatch("lifecycleState", stateUndeployed, after.state())
					}

					return nil
				})
			})
		},
	}

	writeLeaf(cmd, &confirm, cmdmeta.TierDangerous, cmdmeta.TierDangerous, true)

	return cmd
}

// refuseWhileReferenced is the exit-6 refusal of an undeploy while APIs
// still reference the guardrail: the server answers 409 "cannot be
// undeployed while N API runs it", so a plan that promised "these APIs stop
// applying it" could never be confirmed.
func refuseWhileReferenced(f *factory.Factory, id string) error {
	p, err := f.AI().GuardrailAPIs(id)
	if err != nil {
		return err
	}

	if len(p.Items) == 0 {
		return nil
	}

	apis := make([]string, 0, len(p.Items))
	first := "<apiId>"

	for i, raw := range p.Items {
		m, err := aiop.Decode(raw)
		if err != nil {
			return err
		}

		apiID := aiop.Str(m, "id")
		if i == 0 && client.ValidatePrintableID(apiID) == nil {
			first = apiID
		}

		if i < maxReachNotes {
			apis = append(apis, apiID+" ("+aiop.Str(m, "name")+")")
		}
	}

	if len(p.Items) > maxReachNotes {
		apis = append(apis, fmt.Sprintf("and %d more", len(p.Items)-maxReachNotes))
	}

	return clierr.Conflict("guardrail %s cannot be undeployed: %d API(s) still reference it: %s",
		clierr.Sanitize(id), len(p.Items), clierr.Sanitize(strings.Join(apis, ", "))).
		WithHint(fmt.Sprintf("detach it from each API first: 'gctl ai llm-proxy get %s --section guardrails -o json "+
			"> g.json', remove %s from g.json, then 'gctl ai llm-proxy set %s --section guardrails -f g.json'; "+
			"nothing was sent", first, clierr.Sanitize(id), first)).
		WithDetails(map[string]any{"apis": len(p.Items)})
}

// stateChange runs one write, reads the guardrail back and checks it.
func stateChange(f *factory.Factory, id, verb string, write func() error, check func(*guardrail) error) (aicmd.Action, error) {
	if err := write(); err != nil {
		return aicmd.Action{}, err
	}

	after, err := load(f, id)
	if err != nil {
		return aicmd.Action{}, err
	}

	if err := check(after); err != nil {
		return aicmd.Action{}, err
	}

	return aicmd.Action{ID: id, Status: verb, Fields: fields(after.m)}, nil
}

func newRollbackCmd(f *factory.Factory) *cobra.Command {
	var confirm aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "rollback <id> <deploymentId>",
		Short: "Roll a guardrail back to a previous deployment",
		Long: "Restore the phase, API types, policies and resources of a previous deployment (list them with 'gctl ai " +
			"guardrail deployments') as the guardrail's current version. Dangerous: it can remove protections added " +
			"since; the plan names what the current version loses. On a deployed guardrail the restored version is a " +
			"draft (state PENDING) until 'gctl ai guardrail deploy'. Already equal to that deployment: nothing is sent.",
		Example: "  gctl ai guardrail rollback " + exampleID + " " + exampleDep + " --dry-run -o json",
		Args:    aicmd.ExactArgs("id", "deploymentId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRollback(f, cmd, args[0], args[1], confirm)
		},
	}

	writeLeaf(cmd, &confirm, cmdmeta.TierDangerous, cmdmeta.TierDangerous, true)

	return cmd
}

// contentFields are what a rollback restores.
var contentFields = []string{"phase", "apiTypes", "policies", "resources"}

// sameContent compares the restorable fields of two guardrail documents; a
// missing list and an empty one are equal (the server omits empty lists). A
// leaf holding the redaction mask on either side was redacted on the way
// in, so it cannot be compared: it is skipped, and masked reports that one
// was (a rollback that only restores a secret must not look "unchanged").
func sameContent(a, b map[string]any) (same, masked bool) {
	same = true

	for _, k := range contentFields {
		x, y := normal(a[k]), normal(b[k])
		if l, ok := x.([]any); ok && len(l) == 0 {
			x = nil
		}

		if l, ok := y.([]any); ok && len(l) == 0 {
			y = nil
		}

		if !equalUnmasked(x, y, &masked) {
			same = false
		}
	}

	return same, masked
}

// equalUnmasked is reflect.DeepEqual over decoded JSON, except that a string
// holding the redaction mask equals anything (and sets *masked).
func equalUnmasked(x, y any, masked *bool) bool {
	for _, v := range []any{x, y} {
		if s, ok := v.(string); ok && redact.ContainsMask(s) {
			*masked = true

			return true
		}
	}

	switch xv := x.(type) {
	case map[string]any:
		yv, ok := y.(map[string]any)

		return ok && equalMaps(xv, yv, masked)
	case []any:
		yv, ok := y.([]any)
		if !ok || len(xv) != len(yv) {
			return false
		}

		eq := true
		for i := range xv {
			eq = equalUnmasked(xv[i], yv[i], masked) && eq
		}

		return eq
	}

	return reflect.DeepEqual(x, y)
}

// equalMaps compares every key of x and y with equalUnmasked (a key on one
// side only compares with nil). Every key is visited, so *masked is set
// whatever the first difference.
func equalMaps(x, y map[string]any, masked *bool) bool {
	eq := true

	for k := range x {
		eq = equalUnmasked(x[k], y[k], masked) && eq
	}

	for k := range y {
		if _, seen := x[k]; !seen {
			eq = equalUnmasked(nil, y[k], masked) && eq
		}
	}

	return eq
}

func runRollback(f *factory.Factory, cmd *cobra.Command, id, depID string, confirm aicmd.ConfirmOpts) error {
	// Both ids are checked before the first read (a malformed deployment id
	// costs no call).
	for name, v := range map[string]string{"id": id, "deploymentId": depID} {
		if err := client.ValidateID(v); err != nil {
			return clierr.Usage("<%s>: %s", name, err.Error())
		}
	}

	g, err := load(f, id)
	if err != nil {
		return err
	}

	data, err := f.AI().GuardrailDeployment(id, depID)
	if err != nil {
		return err
	}

	dep, err := aiop.Decode(data)
	if err != nil {
		return err
	}

	w := &aiop.Write{
		F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierDangerous,
		Unchanged: aicmd.Action{ID: id, Status: "unchanged", Fields: fields(g.m)},
	}

	same, masked := sameContent(dep, g.m)
	if same && !masked {
		return w.Run(nil)
	}

	note := "the guardrail returns to the phase, API types, policies and resources of deployment " + depID
	if at := aiop.Str(dep, "deployedAt"); at != "" {
		note += " (deployed " + at + ", label " + strconv.Quote(aiop.Str(dep, "label")) + ")"
	}

	w.Notes = []string{note}

	if masked {
		w.Notes = append(w.Notes, "secret values are redacted on both sides and cannot be compared: the rollback is "+
			"planned even if they are the only difference, and they are not checked after it")
	}

	if lost := weakenings(g.m, dep); len(lost) > 0 {
		w.Notes = append(w.Notes, "compared with the current version: "+strings.Join(lost, "; "))
	}

	if g.live() {
		w.Notes = append(w.Notes, "the restored version is a draft: the APIs keep the deployed revision until 'gctl ai guardrail deploy'")
	}

	w.Items = []aicmd.PlanItem{{
		Action: "rollback", Method: http.MethodPost, Path: path(g.id, "deployments", depID, "_rollback"),
		Kind: "Guardrail", ID: g.id, BeforeDigest: aicmd.BeforeDigest(append(append([]byte{}, g.raw...), data...)),
	}}

	return w.Run(func() (aicmd.Action, error) {
		act, err := stateChange(f, g.id, "rolled-back", func() error {
			_, err := f.AI().RollbackGuardrail(g.id, depID)

			return err
		}, func(after *guardrail) error {
			if after.version <= g.version {
				return aiop.Mismatch("version", "> "+aiop.Str(g.m, "version"), aiop.Str(after.m, "version"))
			}

			if same, _ := sameContent(dep, after.m); !same {
				return aiop.Mismatch("guardrail "+g.id, "the content of deployment "+depID, "different values")
			}

			return nil
		})
		if err == nil {
			act.Fields["restoredFrom"] = depID
		}

		return act, err
	})
}

func newDeleteCmd(f *factory.Factory) *cobra.Command {
	var confirm aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a guardrail",
		Long: "Delete a guardrail. The plan shows its lifecycle state and the APIs that reference it. It cannot be " +
			"undone. Already gone: exit 5.",
		Example: "  gctl ai guardrail delete " + exampleID + " --dry-run -o json",
		Args:    aicmd.ExactArgs("id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			g, err := load(f, args[0])
			if err != nil {
				return err
			}

			notes, err := reachNotes(f, g.id, "the guardrail")
			if err != nil {
				return err
			}

			w := &aiop.Write{F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierDangerous}
			w.Notes = append([]string{"lifecycle state " + g.state() + "; deletion cannot be undone"}, notes...)
			w.Items = []aicmd.PlanItem{{
				Action: "delete", Method: http.MethodDelete, Path: path(g.id), Kind: "Guardrail", ID: g.id,
				Description: aiop.Str(g.m, "name"), BeforeDigest: aicmd.BeforeDigest(g.raw),
			}}

			return w.Run(func() (aicmd.Action, error) {
				if err := f.AI().DeleteGuardrail(g.id); err != nil {
					return aicmd.Action{}, err
				}

				if _, err := f.AI().GetGuardrail(g.id); err == nil {
					return aicmd.Action{}, aiop.Mismatch("guardrail "+g.id, "deleted", "still present")
				} else if ce := clierr.Classify(err); ce.Code != clierr.CodeNotFound {
					return aicmd.Action{}, err
				}

				return aicmd.Action{ID: g.id, Status: "deleted", Fields: map[string]any{"name": aiop.Str(g.m, "name")}}, nil
			})
		},
	}

	writeLeaf(cmd, &confirm, cmdmeta.TierDangerous, cmdmeta.TierDangerous, false)

	return cmd
}
