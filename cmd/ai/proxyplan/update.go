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

package proxyplan

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/redact"
)

// updatable are the plan fields the AIM update DTO accepts.
var updatable = []string{
	"name", "description", "security", "validation", "characteristics", "commentRequired", "commentMessage",
	"excludedGroups", "tags", "selectionRule",
}

func newUpdateCmd(f *factory.Factory) *cobra.Command {
	var (
		apiID, file string
		confirm     aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "update <planId>",
		Short: "Update a plan of an AI proxy",
		Long: "Update a plan from a JSON document (-f) holding only the fields to change (name, description, security, " +
			"validation, characteristics, commentRequired, commentMessage, excludedGroups, tags, selectionRule). The " +
			"current plan is read first and the document is merged over it; nothing is sent when nothing changes. " +
			"Changing the security type or the security configuration, making the plan keyless, or changing validation " +
			"from MANUAL to AUTO is dangerous and needs --confirm. Restrictions " +
			"cannot be changed here (the server refuses them).",
		Example: `  gctl ai plan update --api 91b4d8f1-2d72-59a9-8073-7ea05e0638d4 2d07ee29-bb88-5b31-a90f-fd80fd5c2555 -f changes.json`,
		Args:    aicmd.ExactArgs("planId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runUpdate(f, cmd, apiID, args[0], file, confirm)
		},
	}

	cmd.Flags().StringVar(&apiID, "api", "", "The API id of the LLM, MCP or A2A proxy (required)")
	cmd.Flags().StringVarP(&file, "file", "f", "", "JSON document with the fields to change (required); - reads stdin")
	aiop.AddFlags(cmd, &confirm)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement, cmdmeta.SurfaceGamma)

	return cmd
}

func runUpdate(f *factory.Factory, cmd *cobra.Command, apiID, planID, file string, confirm aicmd.ConfirmOpts) error {
	if err := aiop.RequireAPI(apiID); err != nil {
		return err
	}

	if file == "" {
		return clierr.Usage("-f <file> is required").WithHint("put the fields to change in a JSON document")
	}

	changes, err := aiop.ReadObject(file, cmd.InOrStdin())
	if err != nil {
		return err
	}

	gamma.RegisterPlanSharedKeys(changes)

	if cerr := checkChanges(changes); cerr != nil {
		return cerr
	}

	p, err := loadPlans(f, apiID)
	if err != nil {
		return err
	}

	if _, ok := changes["security"]; ok {
		if serr := p.t.CheckSecurityType(securityType(changes)); serr != nil {
			return serr
		}
	}

	current, raw, err := p.find(planID)
	if err != nil {
		return err
	}

	body, err := merge(current, changes)
	if err != nil {
		return err
	}

	w := &aiop.Write{
		F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierWrite,
		Unchanged: aicmd.Action{ID: planID, Status: "unchanged", Fields: planFields(apiID, current)},
	}

	if sameValues(current, body) {
		return w.Run(nil)
	}

	after := securityType(body)
	if notes := weakenings(current, body); len(notes) > 0 {
		w.Tier = cmdmeta.TierDangerous
		w.Notes = append(w.Notes, notes...)
	}

	w.Items = []aicmd.PlanItem{{
		Action: "update", Method: http.MethodPut, Path: p.path(planID), Kind: "Plan", ID: planID,
		BeforeDigest: aicmd.BeforeDigest(raw), BodyDigest: aicmd.BodyDigest(body),
	}}

	return w.Run(func() (aicmd.Action, error) {
		if _, err := f.AI().UpdateProxyPlan(p.t, apiID, planID, body); err != nil {
			return aicmd.Action{}, err
		}

		plan, err := reread(f, p, planID)
		if err != nil {
			return aicmd.Action{}, err
		}

		if err := verifyUpdate(plan, changes, after); err != nil {
			return aicmd.Action{}, err
		}

		return aicmd.Action{ID: planID, Status: "updated", Fields: planFields(apiID, plan)}, nil
	})
}

// merge lays the changes over the updatable fields of the current plan and
// refuses to send a masked secret back.
func merge(current, changes map[string]any) (map[string]any, error) {
	body := map[string]any{}

	for _, k := range updatable {
		if v, ok := current[k]; ok && v != nil {
			body[k] = v
		}
	}

	for k, v := range changes {
		body[k] = v
	}

	if containsMask(body) {
		return nil, clierr.Usage("the merged plan would send a masked value (%s) back to the server", redact.Mask).
			WithHint("the current security configuration holds a secret: pass the whole security block in -f")
	}

	return body, nil
}

// weakenings lists the changes of an update that can widen access, each of
// which makes the update dangerous (SEC-06, T7): a new security type, any
// other change of the security block (its configuration decides who can
// authenticate, e.g. a JWT key or resolver), and subscription validation
// going from MANUAL to AUTO (the human review is removed).
func weakenings(current, body map[string]any) []string {
	var out []string

	before, after := aiop.Str(current, "security.type"), securityType(body)

	switch {
	case before != after:
		out = append(out, "the security type changes from "+before+" to "+after)
	case !reflect.DeepEqual(normal(current["security"]), normal(body["security"])):
		out = append(out, "the "+after+" security configuration changes: it decides who can authenticate to the API")
	}

	if gamma.IsKeyless(after) && !gamma.IsKeyless(before) {
		out = append(out, "keyless plan: once published, anyone can call the API without credentials")
	}

	if strings.EqualFold(aiop.Str(current, "validation"), "MANUAL") && strings.EqualFold(aiop.Str(body, "validation"), "AUTO") {
		out = append(out, "subscription validation changes from MANUAL to AUTO: new subscriptions are accepted without review")
	}

	return out
}

// verifyUpdate compares the read-back with the requested changes.
func verifyUpdate(plan, changes map[string]any, securityType string) error {
	for _, k := range []string{"name", "description", "validation"} {
		if want, ok := changes[k].(string); ok && aiop.Str(plan, k) != want {
			return aiop.Mismatch(k, want, aiop.Str(plan, k))
		}
	}

	if got := aiop.Str(plan, "security.type"); got != securityType {
		return aiop.Mismatch("security.type", securityType, got)
	}

	// Every other changed field (security configuration, characteristics,
	// tags, …) is read back too; a masked secret matches.
	if dropped, changed := aiop.SubsetDiff(changes, plan); len(dropped)+len(changed) > 0 {
		return aiop.ReadbackDiff("plan "+aiop.Str(plan, "id"), dropped, changed,
			"the update was sent: read the plan again ('gctl apim plan get <planId> --api <apiId>'); this plan "+
				"route stores fewer keys than 'gctl apim plugin schema <type>' lists, so a key the schema lists can "+
				"still be dropped")
	}

	return nil
}

func checkChanges(changes map[string]any) error {
	allowed := map[string]bool{}
	for _, k := range updatable {
		allowed[k] = true
	}

	for k := range changes {
		if !allowed[k] {
			return clierr.Usage("field %q cannot be updated here", clierr.Sanitize(k)).
				WithHint("updatable fields: " + strings.Join(updatable, ", "))
		}
	}

	if sec, ok := changes["security"]; ok {
		if m, isMap := sec.(map[string]any); !isMap || m["type"] == nil {
			return clierr.Usage("security must be an object with a type")
		}
	}

	return nil
}

// sameValues reports whether every field of body is already in the current
// plan (JSON-normalised), so an idempotent re-run sends nothing. Objects may
// hold more keys than the body: the server adds defaults to a security
// configuration (apiKeyHeaderPresentWhenCustomEnabled, spikes.md WP11-C4).
// Strings compare exactly, so a new secret never matches a masked one.
func sameValues(current, body map[string]any) bool {
	for k, v := range body {
		if !holds(normal(current[k]), normal(v)) {
			return false
		}
	}

	return true
}

// holds reports whether got holds every value of want: objects key by key
// (got may have more keys), arrays element by element with the same length,
// anything else by equality.
func holds(got, want any) bool {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return false
		}

		for k, v := range w {
			if !holds(g[k], v) {
				return false
			}
		}

		return true
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			return false
		}

		for i := range w {
			if !holds(g[i], w[i]) {
				return false
			}
		}

		return true
	}

	return reflect.DeepEqual(got, want)
}

func normal(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return v
	}

	var out any

	_ = json.Unmarshal(b, &out)

	return out
}

func containsMask(v any) bool {
	switch n := v.(type) {
	case map[string]any:
		for _, c := range n {
			if containsMask(c) {
				return true
			}
		}
	case []any:
		for _, c := range n {
			if containsMask(c) {
				return true
			}
		}
	case string:
		return redact.ContainsMask(n)
	}

	return false
}
