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
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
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

const (
	stateDeployed   = "DEPLOYED"
	stateUndeployed = "UNDEPLOYED"
)

// editable are the fields of the create and update bodies.
var editable = []string{"name", "description", "phase", "apiTypes", "policies", "resources"}

// maxReachNotes caps the APIs named in a plan; the count is always given.
const maxReachNotes = 50

// guardrail is one guardrail read before a write.
type guardrail struct {
	m       map[string]any
	id      string
	raw     []byte
	version int
}

func load(f *factory.Factory, id string) (*guardrail, error) {
	data, err := f.AI().GetGuardrail(id)
	if err != nil {
		return nil, err
	}

	m, err := aiop.Decode(data)
	if err != nil {
		return nil, err
	}

	v, _ := strconv.Atoi(aiop.Str(m, "version"))

	return &guardrail{m: m, id: id, raw: data, version: v}, nil
}

func (g *guardrail) state() string { return aiop.Str(g.m, "lifecycleState") }

// live reports whether a revision of the guardrail is deployed: DEPLOYED,
// or PENDING (deployed, with a draft that differs; spikes.md WP11-C4).
func (g *guardrail) live() bool { return g.state() != stateUndeployed && g.state() != "" }

func fields(m map[string]any) map[string]any {
	return map[string]any{
		"name": aiop.Str(m, "name"), "phase": aiop.Str(m, "phase"), "state": aiop.Str(m, "lifecycleState"),
		"version": aiop.Str(m, "version"),
	}
}

func path(segs ...string) string {
	return aiop.P(aiop.GAMMA, append([]string{"guardrails"}, segs...)...)
}

// reachNotes lists every API the guardrail reaches, for deploy and
// undeploy plans (07 §12.1: the plan lists the reach).
func reachNotes(f *factory.Factory, id, verb string) ([]string, error) {
	p, err := f.AI().GuardrailAPIs(id)
	if err != nil {
		return nil, err
	}

	notes := []string{fmt.Sprintf("%s reaches %d API(s) that reference this guardrail", verb, len(p.Items))}

	for i, raw := range p.Items {
		if i == maxReachNotes {
			notes = append(notes, fmt.Sprintf("… and %d more (see 'gctl ai guardrail apis %s')", len(p.Items)-i, id))

			break
		}

		m, err := aiop.Decode(raw)
		if err != nil {
			return nil, err
		}

		notes = append(notes, "API "+aiop.Str(m, "id")+" ("+aiop.Str(m, "name")+")")
	}

	return notes, nil
}

func writeLeaf(cmd *cobra.Command, confirm *aicmd.ConfirmOpts, tier, maxTier string, idempotent bool) {
	aiop.AddFlags(cmd, confirm)

	if tier == cmdmeta.TierDangerous {
		cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	} else {
		cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	}

	cmdmeta.MaxTier(cmd, maxTier)
	cmdmeta.Idempotent(cmd, idempotent)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)
}

type createOpts struct {
	confirm                aicmd.ConfirmOpts
	file, name, desc       string
	phase, policyFile, res string
	apiTypes               []string
}

func newCreateCmd(f *factory.Factory) *cobra.Command {
	var o createOpts

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a guardrail",
		Long: "Create a guardrail (UNDEPLOYED) from a JSON body (-f) or from flags. --policy-file holds the policy " +
			"steps as a JSON array ([{\"name\",\"policy\",\"enabled\",\"configuration\"}]). A guardrail with the same name " +
			"already exists: nothing is sent (status \"exists\"). Creating reaches no API: APIs opt in by referencing it. " +
			"APIM 4.14 supports llm-proxy guardrails only: the server refuses mcp-proxy and a2a-proxy (exit 7).",
		Example: `  gctl ai guardrail create --name prompt-guard --phase REQUEST --api-type llm-proxy --policy-file policies.json
  gctl ai guardrail create -f guardrail.json --dry-run -o json`,
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runCreate(f, cmd, o)
		},
	}

	fl := cmd.Flags()
	fl.StringVarP(&o.file, "file", "f", "", "JSON body of the guardrail; - reads stdin")
	fl.StringVar(&o.name, "name", "", "Name (without -f)")
	fl.StringVar(&o.desc, "description", "", "Description (without -f)")
	fl.StringVar(&o.phase, "phase", "", "REQUEST or RESPONSE (without -f)")
	fl.StringSliceVar(&o.apiTypes, "api-type", nil, "API type the guardrail applies to, repeatable: llm-proxy, mcp-proxy, a2a-proxy (APIM 4.14 accepts only llm-proxy)")
	fl.StringVar(&o.policyFile, "policy-file", "", "JSON array of policy steps (without -f)")
	fl.StringVar(&o.res, "resource-file", "", "JSON array of resources (without -f)")
	cmdmeta.FlagEnum(cmd, "phase", "REQUEST", "RESPONSE")
	writeLeaf(cmd, &o.confirm, cmdmeta.TierWrite, cmdmeta.TierWrite, true)

	return cmd
}

func runCreate(f *factory.Factory, cmd *cobra.Command, o createOpts) error {
	body, err := createBody(cmd, o)
	if err != nil {
		return err
	}

	name, _ := body["name"].(string)

	all, err := f.AI().ListGuardrails(gamma.ListOpts{All: true})
	if err != nil {
		return err
	}

	w := &aiop.Write{F: f, Cmd: cmd, Opts: o.confirm, Tier: cmdmeta.TierWrite}

	for _, raw := range all.Items {
		m, derr := aiop.Decode(raw)
		if derr != nil {
			return derr
		}

		if aiop.Str(m, "name") == name {
			w.Unchanged = aicmd.Action{ID: aiop.Str(m, "id"), Status: "exists", Fields: fields(m)}

			return w.Run(nil)
		}
	}

	w.Items = []aicmd.PlanItem{{
		Action: "create", Method: http.MethodPost, Path: path(), Kind: "Guardrail", Description: name,
		BodyDigest: aicmd.BodyDigest(body),
	}}
	w.Notes = []string{"a new guardrail is UNDEPLOYED and reaches no API until an API references it and it is deployed"}

	return w.Run(func() (aicmd.Action, error) {
		created, err := f.AI().CreateGuardrail(body)
		if err != nil {
			return aicmd.Action{}, err
		}

		m, err := aiop.Decode(created)
		if err != nil {
			return aicmd.Action{}, err
		}

		g, err := load(f, aiop.Str(m, "id"))
		if err != nil {
			return aicmd.Action{}, err
		}

		if got := aiop.Str(g.m, "name"); got != name {
			return aicmd.Action{}, aiop.Mismatch("name", name, got)
		}

		if !aiop.Subset(body, g.m) {
			return aicmd.Action{}, aiop.Mismatch("guardrail "+g.id, "the created document", "different values")
		}

		return aicmd.Action{ID: g.id, Status: "created", Fields: fields(g.m)}, nil
	})
}

func createBody(cmd *cobra.Command, o createOpts) (map[string]any, error) {
	if o.file != "" {
		return createFromFile(cmd, o.file)
	}

	if err := aiop.RequireFlag("name", o.name); err != nil {
		return nil, err
	}

	if err := aiop.OneOf("phase", strings.ToUpper(o.phase), "REQUEST", "RESPONSE"); err != nil {
		return nil, err
	}

	if len(o.apiTypes) == 0 {
		return nil, clierr.Usage("--api-type is required (llm-proxy, mcp-proxy or a2a-proxy)")
	}

	for _, t := range o.apiTypes {
		if err := aiop.OneOf("api-type", t, "llm-proxy", "mcp-proxy", "a2a-proxy"); err != nil {
			return nil, err
		}
	}

	policies, err := readArray(cmd, o.policyFile, "policy-file", true)
	if err != nil {
		return nil, err
	}

	resources, err := readArray(cmd, o.res, "resource-file", false)
	if err != nil {
		return nil, err
	}

	body := map[string]any{
		"name": o.name, "phase": strings.ToUpper(o.phase), "apiTypes": o.apiTypes, "policies": policies, "resources": resources,
	}
	if o.desc != "" {
		body["description"] = o.desc
	}

	return body, nil
}

func createFromFile(cmd *cobra.Command, file string) (map[string]any, error) {
	for _, n := range []string{"name", "description", "phase", "api-type", "policy-file", "resource-file"} {
		if cmd.Flags().Changed(n) {
			return nil, clierr.Usage("--%s cannot be combined with -f", n)
		}
	}

	body, err := aiop.ReadObject(file, cmd.InOrStdin())
	if err != nil {
		return nil, err
	}

	if err := checkKeys(body); err != nil {
		return nil, err
	}

	if name, _ := body["name"].(string); strings.TrimSpace(name) == "" {
		return nil, clierr.Usage("the guardrail body needs a name")
	}

	return body, nil
}

// readArray reads a JSON array file (secrets registered).
func readArray(cmd *cobra.Command, file, flag string, required bool) ([]any, error) {
	if file == "" {
		if required {
			return nil, clierr.Usage("--%s is required", flag)
		}

		return []any{}, nil
	}

	return aiop.ReadArray(file, cmd.InOrStdin())
}

func checkKeys(body map[string]any) error {
	allowed := map[string]bool{}
	for _, k := range editable {
		allowed[k] = true
	}

	for k := range body {
		if !allowed[k] {
			return clierr.Usage("field %q is not accepted (allowed: %s)", clierr.Sanitize(k), strings.Join(editable, ", "))
		}
	}

	return nil
}

func newUpdateCmd(f *factory.Factory) *cobra.Command {
	var (
		file    string
		confirm aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update a guardrail",
		Long: "Update a guardrail from a JSON document (-f) holding only the fields to change (name, description, phase, " +
			"apiTypes, policies, resources); it is merged over the current guardrail and sent with the version read " +
			"(If-Match), so a concurrent change fails instead of being overwritten. Nothing changes: nothing is sent. " +
			"On a DEPLOYED or PENDING guardrail, removing, disabling or changing an enabled policy, or changing the phase, API " +
			"types or resources, is dangerous and needs --confirm; 'gctl ai guardrail deploy' makes the same check " +
			"against the deployed revision. The change is a draft until 'gctl ai guardrail deploy'.",
		Example: "  gctl ai guardrail update " + exampleID + " -f changes.json",
		Args:    aicmd.ExactArgs("id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runUpdate(f, cmd, args[0], file, confirm)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "JSON document with the fields to change (required); - reads stdin")
	writeLeaf(cmd, &confirm, cmdmeta.TierWrite, cmdmeta.TierDangerous, true)

	return cmd
}

func runUpdate(f *factory.Factory, cmd *cobra.Command, id, file string, confirm aicmd.ConfirmOpts) error {
	if err := aiop.RequireFlag("file", file); err != nil {
		return err
	}

	changes, err := aiop.ReadObject(file, cmd.InOrStdin())
	if err != nil {
		return err
	}

	if cerr := checkKeys(changes); cerr != nil {
		return cerr
	}

	g, err := load(f, id)
	if err != nil {
		return err
	}

	body := map[string]any{}

	for _, k := range editable {
		if v, ok := g.m[k]; ok && v != nil {
			body[k] = v
		}
	}

	for k, v := range changes {
		body[k] = v
	}

	if containsMask(body) {
		return clierr.Usage("the merged guardrail would send a masked value (%s) back to the server", redact.Mask).
			WithHint("a current policy or resource holds a secret: pass the whole policies or resources array in -f")
	}

	w := &aiop.Write{
		F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierWrite,
		Unchanged: aicmd.Action{ID: id, Status: "unchanged", Fields: fields(g.m)},
	}

	if same(g.m, body) {
		return w.Run(nil)
	}

	if g.live() {
		if lost := weakenings(g.m, body); len(lost) > 0 {
			w.Tier = cmdmeta.TierDangerous
			w.Notes = append(w.Notes, "the deployed guardrail is weakened: "+strings.Join(lost, "; "))
		}
	}

	w.Notes = append(w.Notes, "the change is a draft until the guardrail is deployed again")
	w.Items = []aicmd.PlanItem{{
		Action: "update", Method: http.MethodPut, Path: path(id), Kind: "Guardrail", ID: id,
		Description: "If-Match version " + strconv.Itoa(g.version), BeforeDigest: aicmd.BeforeDigest(g.raw),
		BodyDigest: aicmd.BodyDigest(body),
	}}

	return w.Run(func() (aicmd.Action, error) {
		if _, err := f.AI().UpdateGuardrail(id, body, g.version); err != nil {
			return aicmd.Action{}, err
		}

		after, err := load(f, id)
		if err != nil {
			return aicmd.Action{}, err
		}

		if !same(after.m, changes) {
			return aicmd.Action{}, aiop.Mismatch("guardrail "+id, "the requested fields", "different values")
		}

		return aicmd.Action{ID: id, Status: "updated", Fields: fields(after.m)}, nil
	})
}

// weakenings lists the changes from before to after that can weaken a
// guardrail (WP11-SEC-03): an enabled policy removed, disabled or changed in
// any way (its configuration decides what is caught: BLOCK to LOG, a pattern
// that matches nothing), and any change of phase, API types or resources.
// Policies are matched by policy and name; adding a policy is not listed.
func weakenings(before, after map[string]any) []string {
	key := func(p map[string]any) string { return aiop.Str(p, "policy") + "/" + aiop.Str(p, "name") }
	enabled := func(p map[string]any) bool { return aiop.Str(p, "enabled") != "false" }

	now := map[string]map[string]any{}

	for _, it := range asList(after["policies"]) {
		if p, ok := it.(map[string]any); ok {
			now[key(p)] = p
		}
	}

	var out []string

	for _, it := range asList(before["policies"]) {
		p, ok := it.(map[string]any)
		if !ok || !enabled(p) {
			continue
		}

		switch n, found := now[key(p)]; {
		case !found:
			out = append(out, "policy "+key(p)+" is removed")
		case !enabled(n):
			out = append(out, "policy "+key(p)+" is disabled")
		case !reflect.DeepEqual(normal(p), normal(n)):
			out = append(out, "policy "+key(p)+" changes (configuration, phase or condition)")
		}
	}

	for _, k := range []string{"phase", "apiTypes", "resources"} {
		if !reflect.DeepEqual(normal(before[k]), normal(after[k])) {
			out = append(out, k+" changes")
		}
	}

	return out
}

func asList(v any) []any {
	l, _ := v.([]any)

	return l
}

func same(current, body map[string]any) bool {
	for k, v := range body {
		if !reflect.DeepEqual(normal(current[k]), normal(v)) {
			return false
		}
	}

	return true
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
	b, err := json.Marshal(v)

	return err == nil && redact.ContainsMask(string(b))
}
