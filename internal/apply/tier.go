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

package apply

import (
	"encoding/json"
	"strings"

	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/gamma"
)

// pepPolicy is the authz enforcement step whose removal or change turns a
// write into a dangerous one.
const pepPolicy = "authz-pep"

// tierOf computes an item's tier: the kind's base tier, raised
// to dangerous by any security-reducing change. reasons names each
// escalation.
func tierOf(d *Doc, action string, current, body map[string]any) (string, []string) {
	if action == ActionDelete {
		return cmdmeta.TierDangerous, []string{"a delete is dangerous"}
	}

	if action == ActionNoop || action == ActionAbsent {
		return cmdmeta.TierWrite, nil
	}

	var reasons []string

	tier := cmdmeta.TierWrite

	if d.auto != nil && d.auto.Tier == cmdmeta.TierDangerous {
		reasons = append(reasons, d.Kind+" is always dangerous")
	}

	if d.rec != nil && d.rec.Tier == cmdmeta.TierDangerous {
		reasons = append(reasons, d.Kind+" replaces an environment-wide singleton")
	}

	if d.Kind == "EdgeConfiguration" && action == ActionCreate {
		reasons = append(reasons, edgeFirstSave)
	}

	reasons = append(reasons, escalations(d, current, body)...)

	if len(reasons) > 0 {
		tier = cmdmeta.TierDangerous
	}

	return tier, reasons
}

func escalations(d *Doc, current, body map[string]any) []string {
	var reasons []string

	switch d.Kind {
	case "McpProxy":
		reasons = append(reasons, studioEscalations(current, body)...)
	case "Provider":
		reasons = append(reasons, providerEscalations(current, body)...)
	case "Guardrail":
		if current != nil && policyDisabledOrRemoved(current, body) {
			reasons = append(reasons, "a guardrail policy is disabled or removed")
		}
	case "AuthzEntity":
		reasons = append(reasons, entityEscalations(current, body)...)
	}

	if restarted(d, current, body) {
		reasons = append(reasons, "state goes from STOPPED to STARTED: a stopped proxy starts serving again")
	}

	if pepChanged(current, body) {
		reasons = append(reasons, "an authz-pep step is removed, changed or its flow disabled")
	}

	reasons = append(reasons, planEscalations(current, body)...)
	reasons = append(reasons, validationEscalations(d, current, body)...)
	reasons = append(reasons, credentialEscalations(current, body)...)

	return reasons
}

// area is a part of an API whose change decides who can call it, what
// runs on a call or what is recorded: Path is a JSON pointer prefix ("*"
// matches a list index).
type area struct {
	Path string
	Name string
}

// changedAreas are the parts of an API whose change is dangerous on an
// update (the security review added resources, CORS and payload
// logging); one that changes only metadata (version, description, labels)
// stays write. Other listener settings (paths, entrypoints) stay write.
var changedAreas = map[string][]area{
	"ApiV4Definition": {
		{"/plans", "plans"}, {"/flows", "flows"}, {"/endpointGroups", "endpoints"}, {"/resources", "resources"},
		{"/listeners/*/cors", "CORS settings"}, {"/analytics/logging", "payload logging"},
	},
	"McpProxy": {{"/plans", "plans"}, {"/flows", "flows"}, {"/proxy", "upstream"}},
}

// underArea reports whether path is at or under the area's pointer.
func underArea(path string, a area) bool {
	segs := strings.Split(strings.TrimPrefix(path, "/"), "/")
	want := strings.Split(strings.TrimPrefix(a.Path, "/"), "/")

	if len(segs) < len(want) {
		return false
	}

	for i, w := range want {
		if w != segs[i] && (w != "*" || atoiOr(segs[i], -1) < 0) {
			return false
		}
	}

	return true
}

// areaEscalations names, once per area, the first changed path of an
// update under a security-relevant area of an API.
func areaEscalations(kind, action string, changes []Change) []string {
	if action != ActionUpdate {
		return nil
	}

	var reasons []string

	seen := map[string]bool{}

	for _, c := range changes {
		for _, a := range changedAreas[kind] {
			if seen[a.Path] || !underArea(c.Path, a) {
				continue
			}

			seen[a.Path] = true
			reasons = append(reasons, "the update changes the "+a.Name+" (first at "+c.Path+
				"): a plan, flow, endpoint, resource, CORS or payload logging change is dangerous")
		}
	}

	return reasons
}

// studioEscalations: turning off FGA or the tools list filter. The
// aim automation spec gives both `default: false` and a PUT converges to
// the declaration, so a studio that leaves either out turns it off.
func studioEscalations(current, body map[string]any) []string {
	var reasons []string

	for _, k := range []string{"enableFGA", "filterToolsList"} {
		if studioFlag(current, k) && !studioFlag(body, k) {
			reasons = append(reasons, "studio."+k+" goes from true to false")
		}
	}

	return reasons
}

func studioFlag(m map[string]any, key string) bool {
	studio, _ := m["studio"].(map[string]any)
	v, _ := studio[key].(bool)

	return v
}

// restarted: a kill switch reversed. An McpProxy without state is
// STARTED (aim automation spec default); an ApiV4Definition without state
// keeps its state (live run).
func restarted(d *Doc, current, body map[string]any) bool {
	if current == nil || (d.Kind != "McpProxy" && d.Kind != "ApiV4Definition") {
		return false
	}

	was, _ := current["state"].(string)
	if was != "STOPPED" {
		return false
	}

	want, set := body["state"].(string)
	if !set && d.Kind == "McpProxy" {
		want = "STARTED"
	}

	return want == "STARTED"
}

// entityEscalations: an authorization entity whose parents or active flag
// change: parents grant every permission of the parent, and active
// publishes the entity. Both apply exactly as declared (authz automation
// spec): parents absent are none, active absent is true.
func entityEscalations(current, body map[string]any) []string {
	if current == nil {
		return nil
	}

	var reasons []string

	if !sameSet(current["parents"], body["parents"]) {
		reasons = append(reasons, "the entity's parents change")
	}

	if activeOf(current) != activeOf(body) {
		reasons = append(reasons, "the entity's active flag changes")
	}

	return reasons
}

func activeOf(m map[string]any) bool {
	v, set := m["active"].(bool)

	return !set || v
}

// sameSet compares two lists as sets of canonical JSON elements; absent
// equals empty.
func sameSet(a, b any) bool {
	sa, sb := canonicalSet(a), canonicalSet(b)
	if len(sa) != len(sb) {
		return false
	}

	for k := range sa {
		if !sb[k] {
			return false
		}
	}

	return true
}

func canonicalSet(v any) map[string]bool {
	out := map[string]bool{}

	list, _ := v.([]any)
	for _, e := range list {
		b, _ := json.Marshal(e)
		out[string(b)] = true
	}

	return out
}

func hasPath(m map[string]any, keys ...string) bool {
	var cur any = m

	for _, k := range keys {
		mm, ok := cur.(map[string]any)
		if !ok {
			return false
		}

		if cur, ok = mm[k]; !ok {
			return false
		}
	}

	return true
}

// pepSteps collects every step whose policy is authz-pep, as canonical
// JSON prefixed by the context of the objects that hold it (a flow's
// enabled flag, condition and selectors), anywhere in the document (flows,
// plan flows, shared-policy-group steps): disabling the flow that holds a
// step changes its fingerprint. Defaults (enabled true, empty condition or
// selectors) are left out so an omitted default is not a change.
func pepSteps(v any, ctx string, out map[string]bool) {
	switch t := v.(type) {
	case map[string]any:
		if p, _ := t["policy"].(string); p == pepPolicy {
			b, _ := json.Marshal(withoutDefaults(t))
			out[ctx+string(b)] = true

			return
		}

		next := ctx + flowContext(t)

		for _, k := range sortedKeys(t) {
			pepSteps(t[k], next, out)
		}
	case []any:
		for _, c := range t {
			pepSteps(c, ctx, out)
		}
	}
}

// flowContext is the part of an enclosing object that decides whether its
// steps run: enabled false, a condition, selectors.
func flowContext(m map[string]any) string {
	c := map[string]any{}

	if v, ok := m["enabled"].(bool); ok && !v {
		c["enabled"] = false
	}

	for _, k := range []string{"condition", "selectors"} {
		if nonEmpty(m[k]) {
			c[k] = m[k]
		}
	}

	if len(c) == 0 {
		return ""
	}

	b, _ := json.Marshal(c)

	return string(b) + ">"
}

func withoutDefaults(step map[string]any) map[string]any {
	out := map[string]any{}

	for k, v := range step {
		if b, ok := v.(bool); ok && k == "enabled" && b {
			continue
		}

		if !nonEmpty(v) {
			if _, isBool := v.(bool); !isBool {
				continue
			}
		}

		out[k] = v
	}

	return out
}

// pepChanged holds when the server has an authz-pep step the manifest no
// longer has unchanged. The body is the effective body (effectiveBody):
// for a kind whose PUT replaces its flows, omitted flows are empty. A kind
// whose replace semantics are unknown and whose manifest declares no flows,
// plans or steps leaves them as they are.
func pepChanged(current, body map[string]any) bool {
	if current == nil || (!hasPath(body, "flows") && !hasPath(body, "plans") && !hasPath(body, "steps")) {
		return false
	}

	have, want := map[string]bool{}, map[string]bool{}
	pepSteps(current, "", have)
	pepSteps(body, "", want)

	for step := range have {
		if !want[step] {
			return true
		}
	}

	return false
}

// planKey is a plan's natural key: hrid, else name.
func planKey(pm map[string]any) string {
	key, _ := pm["hrid"].(string)
	if key == "" {
		key, _ = pm["name"].(string)
	}

	return key
}

func plansByHrid(m map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}

	plans, _ := m["plans"].([]any)
	for _, p := range plans {
		pm, _ := p.(map[string]any)
		out[planKey(pm)] = pm
	}

	return out
}

func securityType(plan map[string]any) string {
	sec, _ := plan["security"].(map[string]any)
	t, _ := sec["type"].(string)

	return t
}

// planEscalations: a KEY_LESS plan, a plan whose security type changes,
// and a plan the manifest no longer carries, which the PUT
// closes, terminating its subscriptions. The body is the effective
// body: omitted plans are none.
func planEscalations(current, body map[string]any) []string {
	var reasons []string

	have := plansByHrid(current)
	want := plansByHrid(body)

	for key, w := range want {
		wt := securityType(w)
		if wt == "KEY_LESS" {
			// Diff-aware: an unchanged keyless plan is no new
			// exposure; a new one, or one that becomes keyless, is.
			if prev, ok := have[key]; !ok || securityType(prev) != "KEY_LESS" {
				reasons = append(reasons, "plan "+key+" is KEY_LESS: anyone can call the API")
			}

			continue
		}

		if prev, ok := have[key]; ok && wt != "" && securityType(prev) != "" && securityType(prev) != wt {
			reasons = append(reasons, "plan "+key+" changes its security type")
		}
	}

	if _, declared := body["plans"]; declared {
		for key, prev := range have {
			if _, kept := want[key]; !kept && prev["status"] != "CLOSED" {
				reasons = append(reasons, "plan "+key+" will be closed; its subscriptions are terminated")
			}
		}
	}

	return sortedStrings(reasons)
}

// credentialEscalations: an update that sends a credential or changes an
// authentication type or strategy. A stored credential is never read
// back in clear, so sending one is treated as replacing it.
func credentialEscalations(current, body map[string]any) []string {
	if current == nil {
		return nil
	}

	var reasons []string

	seen := map[string]bool{}

	walkStrings(body, "", func(path, v string) {
		key := lastSegment(path)

		switch {
		case (key == "type" || key == "strategy") && authPath(path):
			if prev, ok := fieldOf(current, path).(string); ok && prev != v {
				reasons = appendOnce(reasons, seen, "the authentication "+key+" at "+path+" changes")
			}
		case v != "" && !discriminators[key] && secretPath(path):
			if prev, ok := fieldOf(current, path).(string); !ok || prev != v {
				reasons = appendOnce(reasons, seen, "a credential at "+path+" is replaced")
			}
		}
	})

	return reasons
}

func appendOnce(list []string, seen map[string]bool, s string) []string {
	if seen[s] {
		return list
	}

	seen[s] = true

	return append(list, s)
}

func lastSegment(path string) string {
	i := strings.LastIndex(path, "/")

	return strings.ReplaceAll(strings.ReplaceAll(path[i+1:], "~1", "/"), "~0", "~")
}

// authPath holds when a segment of path names authentication (auth,
// upstreamAuth, authentication, …), not authorization.
func authPath(path string) bool {
	for _, seg := range strings.Split(strings.ToLower(path), "/") {
		if strings.Contains(seg, "auth") && !strings.Contains(seg, "authz") && !strings.Contains(seg, "authoriz") {
			return true
		}
	}

	return false
}

func providerEscalations(current, body map[string]any) []string {
	var reasons []string

	if current != nil {
		// Compare the connections in one shape (an anthropic version is
		// read back as apiVersion and written as anthropicVersion).
		current, body = gamma.ProviderWriteShape(current), gamma.ProviderWriteShape(body)

		for _, k := range []string{"connection", "authProfileId"} {
			if v, ok := body[k]; ok && Subset(v, current[k]) != nil {
				reasons = append(reasons, "the provider "+k+" is replaced")
			}
		}
	}

	models, _ := body["models"].([]any)
	for _, mv := range models {
		m, _ := mv.(map[string]any)

		po, ok := m["pricingOverride"].(map[string]any)
		if !ok {
			continue
		}

		in, _ := po["inputPer1M"].(float64)
		out, _ := po["outputPer1M"].(float64)

		if in == 0 && out == 0 {
			reasons = append(reasons, "model "+nameOf(m)+" is priced at 0")
		}
	}

	return reasons
}

func byName(list any) map[string]map[string]any {
	out := map[string]map[string]any{}

	items, _ := list.([]any)
	for _, it := range items {
		m, _ := it.(map[string]any)
		out[nameOf(m)] = m
	}

	return out
}

func policyDisabledOrRemoved(current, body map[string]any) bool {
	if !hasPath(body, "policies") {
		return false
	}

	want := byName(body["policies"])

	for name, have := range byName(current["policies"]) {
		w, ok := want[name]
		if !ok {
			return true
		}

		if hv, _ := have["enabled"].(bool); hv {
			if wv, set := w["enabled"].(bool); set && !wv {
				return true
			}
		}
	}

	return false
}
