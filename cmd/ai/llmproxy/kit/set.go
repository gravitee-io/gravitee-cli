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

package kit

import (
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/redact"
)

// Section is one PUT-able sub-resource behind a `set --section` leaf.
type Section struct {
	// Read GETs the current state.
	Read func() ([]byte, error)
	// Project maps the GET document onto the PUT body shape.
	Project func(cur any) (any, error)
	// Normalize maps a -f body (either the GET or the PUT shape) onto the
	// PUT shape. nil keeps the body.
	Normalize func(body any) (any, error)
	// Check refuses a -f body that asks for what the section cannot write
	// (nil: no check). It sees the stored document and the body as given.
	Check func(stored, body any) error
	// Complete fills what the body leaves out from the stored state, so the
	// PUT never depends on a server default (nil: the body as normalized).
	Complete func(before, want any) any
	// Write PUTs the body.
	Write func(body any) ([]byte, error)
	// Escalate returns the reasons the change is dangerous, if any.
	Escalate func(before, after any) []string
	// Path is the display path of the PUT.
	Path string
	Name string
	// BaseTier is the tier of the section without escalation.
	BaseTier string
	// ServerKeys are keys the server adds to what it stores (a flow's id);
	// their presence alone is not a difference.
	ServerKeys map[string]bool
	// Notes are added to the plan (and so bound by its confirm token).
	Notes []string
	// Status is the result status of a write ("updated" when empty).
	Status string
}

// status is the result status of a write: Status, "updated" when empty.
func (s Section) status() string {
	if s.Status == "" {
		return "updated"
	}

	return s.Status
}

// SetResult is what a confirmed section write did.
type SetResult struct {
	Before, After any
	Changed       bool
}

// RunSet plans and runs a section write: a body equal to the stored state
// makes no PUT (idempotent); the plan is dangerous when the section is, or
// when Escalate finds a reason; the read-back must contain the request.
// after runs once the PUT is read back (deploy), and may add fields.
func RunSet(f *factory.Factory, cmd *cobra.Command, opts aicmd.ConfirmOpts, id string, sec Section, body any,
	extra []aicmd.PlanItem, after func(fields map[string]any) error) error {
	raw, before, err := readSection(sec)
	if err != nil {
		return err
	}

	if err = checkBody(sec, raw, body); err != nil {
		return err
	}

	want := body
	if sec.Normalize != nil {
		if want, err = sec.Normalize(body); err != nil {
			return err
		}
	}

	if sec.Complete != nil {
		want = sec.Complete(before, want)
	}

	plan := sectionPlan(f, cmd, sec, before, want)

	if SameAs(want, before, sec.ServerKeys) {
		return Unchanged(f, opts, plan, id, map[string]any{"section": sec.Name})
	}

	plan.Add(Before(Mutation("set", "PUT", sec.Path, "Section", sec.Name, "replace the "+sec.Name+" section", want), raw))

	for _, it := range extra {
		plan.Add(it)
	}

	return Exec(f, opts, plan, func() (Outcome, error) {
		if _, err := sec.Write(want); err != nil {
			return Outcome{}, err
		}

		_, projected, err := readSection(sec)
		if err != nil {
			return Outcome{}, err
		}

		if !ReadBackHolds(want, projected) {
			return Outcome{}, ReadBackMismatch("the " + sec.Name + " section read back differs from the request")
		}

		fields := map[string]any{"section": sec.Name}
		if after != nil {
			if err := after(fields); err != nil {
				return Outcome{}, err
			}
		}

		return Outcome{ID: id, Status: sec.status(), Fields: fields}, nil
	})
}

// checkBody runs the section's Check on the stored document and the body.
func checkBody(sec Section, raw []byte, body any) error {
	if sec.Check == nil {
		return nil
	}

	stored, err := Decode(raw)
	if err != nil {
		return err
	}

	return sec.Check(stored, body)
}

// sectionPlan is the plan of a section write: the section's base tier,
// dangerous when Escalate finds a reason (each one a "dangerous:" note),
// with the section's own notes.
func sectionPlan(f *factory.Factory, cmd *cobra.Command, sec Section, before, want any) *aicmd.Plan {
	tier := sec.BaseTier

	var reasons []string
	if sec.Escalate != nil {
		reasons = sec.Escalate(before, want)
	}

	if len(reasons) > 0 {
		tier = cmdmeta.TierDangerous
	}

	plan := NewPlan(f, cmd, tier)

	for _, r := range reasons {
		plan.Note("dangerous: " + r)
	}

	for _, n := range sec.Notes {
		plan.Note(n)
	}

	return plan
}

// readSection GETs a section and projects it onto the PUT shape.
func readSection(sec Section) ([]byte, any, error) {
	raw, err := sec.Read()
	if err != nil {
		return nil, nil, err
	}

	cur, err := Decode(raw)
	if err != nil {
		return nil, nil, err
	}

	projected, err := sec.Project(cur)

	return raw, projected, err
}

// Subset reports whether every value in want is present in got: objects
// key by key (got may carry more keys, such as ids or defaults the server
// adds), arrays element by element with the same length, scalars by their
// canonical JSON. A redacted got value matches only the same masked value,
// so Subset never takes a new secret for a stored one (idempotence checks).
func Subset(want, got any) bool {
	return subset(want, got, false)
}

// ReadBackHolds is Subset for a read-back after a write: a got value that is
// redacted (it carries the mask) matches any non-empty wanted value. The
// read-back of a secret is always masked, so it cannot be compared, and a
// secret write that succeeded must not read as a mismatch (exit 6), which
// would invite a repeat of the credential write.
func ReadBackHolds(want, got any) bool {
	return subset(want, got, true)
}

func subset(want, got any, masked bool) bool {
	if g, ok := got.(string); masked && ok && redact.ContainsMask(g) && !isEmpty(want) {
		return true
	}

	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)

		return ok && subsetMap(w, g, masked)
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			return false
		}

		for i := range w {
			if !subset(w[i], g[i], masked) {
				return false
			}
		}

		return true
	default:
		return Equal(want, got)
	}
}

func subsetMap(w, g map[string]any, masked bool) bool {
	for k, v := range w {
		if v != nil && !subset(v, g[k], masked) {
			return false
		}
	}

	return true
}

// SameAs reports whether the stored value already is the wanted one: every
// wanted value is stored, and every stored key the request leaves out is
// either a server key or empty (null, "", [], {}), which is what the server
// fills in by default (a flow's id, empty publish/subscribe phases). A
// stored key with a real value that the request drops is a difference, so
// removing a field still writes.
func SameAs(want, stored any, serverKeys map[string]bool) bool {
	switch w := want.(type) {
	case map[string]any:
		s, ok := stored.(map[string]any)

		return ok && sameMap(w, s, serverKeys)
	case []any:
		s, ok := stored.([]any)
		if !ok || len(s) != len(w) {
			return false
		}

		for i := range w {
			if !SameAs(w[i], s[i], serverKeys) {
				return false
			}
		}

		return true
	case nil:
		return isEmpty(stored)
	default:
		return Equal(want, stored)
	}
}

func sameMap(w, s map[string]any, serverKeys map[string]bool) bool {
	for k, v := range w {
		if !SameAs(v, s[k], serverKeys) {
			return false
		}
	}

	for k, v := range s {
		if _, asked := w[k]; !asked && !serverKeys[k] && !isEmpty(v) {
			return false
		}
	}

	return true
}

func isEmpty(v any) bool {
	switch n := v.(type) {
	case nil:
		return true
	case string:
		return n == ""
	case []any:
		return len(n) == 0
	case map[string]any:
		return len(n) == 0
	}

	return false
}

// EnforceUsageOff is the T7 rule of an entrypoints section: turning
// enforceUsage from true to anything else is dangerous.
func EnforceUsageOff(before, after any) []string {
	b, _ := before.(map[string]any)
	a, _ := after.(map[string]any)

	if b["enforceUsage"] == true && a["enforceUsage"] != true {
		return []string{"enforceUsage is turned off (token usage is no longer enforced)"}
	}

	return nil
}

// HasCredential reports whether a provider (inline or catalog) carries or
// names a credential: an authentication other than NONE, inline
// credentials, or a stored credential id.
func HasCredential(p map[string]any) bool {
	if auth, _ := p["authentication"].(map[string]any); auth != nil {
		if t := Str(auth, "type"); t != "" && t != "NONE" {
			return true
		}
	}

	if c, _ := p["credentials"].(map[string]any); len(c) > 0 {
		return true
	}

	return Str(p, "credentialId") != ""
}

// Host is the host of a URL for a plan note ("(none)" when it has none).
func Host(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return clierr.Sanitize(u.Host)
	}

	if raw == "" {
		return "(none)"
	}

	return clierr.Sanitize(raw)
}

// Step is one policy step of a flow phase, for escalation checks.
type Step struct {
	Where   string
	Policy  string
	Canon   string
	Enabled bool
	// Risk says why adding the step is dangerous ("" when it is not).
	Risk string
}

// riskyPolicies are the policies whose new step can send request data
// (credentials included) to another host, run code on the request, or set
// what later policies take as the caller's identity.
var riskyPolicies = map[string]string{
	"http-callout":             "it can send request data, credentials included, to another host",
	"dynamic-routing":          "it can route the request, credentials included, to another host",
	"groovy":                   "it runs a script that can read and change the request",
	"javascript":               "it runs a script that can read and change the request",
	"policy-assign-attributes": "it sets attributes that later policies can take as the caller's identity",
}

// stepRisk says why adding a step of policy with configuration is
// dangerous: a risky policy, or a header transform that touches the
// Authorization header.
func stepRisk(policy string, configuration any) string {
	if r, ok := riskyPolicies[policy]; ok {
		return r
	}

	if policy == "transform-headers" && strings.Contains(strings.ToLower(Canonical(configuration)), "authorization") {
		return "it sets or removes the Authorization header"
	}

	return ""
}

// Steps lists the policy steps of flows (V4 flow objects): for every flow
// and phase (request, response, subscribe, publish, connect, interact). A
// step's identity (Canon) holds its policy, configuration and condition and
// the scope of its flow (the flow's selectors and condition): a step kept
// byte for byte under a flow whose selectors no longer match is not the same
// step (it never runs).
func Steps(flows any) []Step {
	var out []Step

	for i, raw := range asSlice(flows) {
		flow, _ := raw.(map[string]any)
		if flow == nil {
			continue
		}

		flowName := Str(flow, "name")
		if flowName == "" {
			flowName = fmt.Sprintf("#%d", i)
		}

		flowOn := flow["enabled"] != false
		scope := Prune(map[string]any{"selectors": flow["selectors"], "condition": flow["condition"]})

		for _, phase := range []string{"request", "response", "subscribe", "publish", "connect", "interact"} {
			for _, s := range asSlice(flow[phase]) {
				st, _ := s.(map[string]any)
				if st == nil {
					continue
				}

				out = append(out, Step{
					Where:   flowName + "/" + phase,
					Policy:  Str(st, "policy"),
					Enabled: flowOn && st["enabled"] != false,
					Risk:    stepRisk(Str(st, "policy"), st["configuration"]),
					Canon: Canonical(map[string]any{
						"policy": st["policy"], "configuration": st["configuration"], "condition": st["condition"], "scope": scope,
					}),
				})
			}
		}
	}

	return out
}

// RemovedSteps returns a reason for every enabled step of before that has
// no identical enabled step in after (removed, disabled or changed).
func RemovedSteps(before, after []Step) []string {
	left := map[string]int{}

	for _, s := range after {
		if s.Enabled {
			left[s.Canon]++
		}
	}

	var reasons []string

	for _, s := range before {
		if !s.Enabled {
			continue
		}

		if left[s.Canon] > 0 {
			left[s.Canon]--

			continue
		}

		reasons = append(reasons, fmt.Sprintf("policy step %q in %s is removed, disabled or changed", s.Policy, s.Where))
	}

	sort.Strings(reasons)

	return reasons
}

// AddedRiskySteps returns a reason for every enabled step of after with a
// Risk that has no identical enabled step in before (added, enabled or
// changed): a new step of such a policy needs a confirm token.
func AddedRiskySteps(before, after []Step) []string {
	return addedSteps(before, after, false)
}

// AddedSteps returns a reason for every enabled step of after that has no
// identical enabled step in before (added, enabled or changed), whatever
// its policy; a step with a Risk names it.
func AddedSteps(before, after []Step) []string {
	return addedSteps(before, after, true)
}

// addedSteps lists the enabled steps of after with no identical enabled
// step in before: every one when all, else only the risky ones.
func addedSteps(before, after []Step, all bool) []string {
	had := map[string]int{}

	for _, s := range before {
		if s.Enabled {
			had[s.Canon]++
		}
	}

	var reasons []string

	for _, s := range after {
		if !s.Enabled || (!all && s.Risk == "") {
			continue
		}

		if had[s.Canon] > 0 {
			had[s.Canon]--

			continue
		}

		reasons = append(reasons, addedReason(s))
	}

	sort.Strings(reasons)

	return reasons
}

// addedReason is the plan note of a step that is added, enabled or changed.
func addedReason(s Step) string {
	if s.Risk == "" {
		return fmt.Sprintf("policy step %q in %s is added, enabled or changed: it runs on every matching call", s.Policy, s.Where)
	}

	return fmt.Sprintf("policy step %q in %s is added, enabled or changed: %s", s.Policy, s.Where, s.Risk)
}

// FlowStepReasons are the step reasons of a flows change: enabled steps
// removed, disabled or changed, and risky steps added or enabled.
func FlowStepReasons(before, after any) []string {
	b, a := Steps(before), Steps(after)

	return append(RemovedSteps(b, a), AddedRiskySteps(b, a)...)
}

// Prune drops empty values (null, "", [], {}) from objects, recursively, so
// a key the server fills with an empty default compares equal to one the
// request leaves out.
func Prune(v any) any {
	switch n := v.(type) {
	case map[string]any:
		out := map[string]any{}

		for k, c := range n {
			if p := Prune(c); !isEmpty(p) {
				out[k] = p
			}
		}

		return out
	case []any:
		out := make([]any, 0, len(n))
		for _, c := range n {
			out = append(out, Prune(c))
		}

		return out
	}

	return v
}

func asSlice(v any) []any {
	l, _ := v.([]any)

	return l
}
