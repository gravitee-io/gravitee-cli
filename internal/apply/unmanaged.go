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
	"fmt"
	"strings"

	"gravitee.io/gctl/internal/redact"
)

// Unmanaged fields (FB-26): the diff compares only what a manifest
// declares (GKO-compatible manifests; the server fills defaults), so a
// field deleted from the manifest is not a change, and an Automation upsert
// keeps some omitted fields (a plan's selectionRule, live 4.14.3). The plan
// reports every non-empty field the server holds and the manifest omits;
// --prune-fields resets them.

// serverManaged are keys the server sets itself: never reported or pruned.
var serverManaged = map[string]bool{
	"id": true, "crossId": true, "hrid": true, "environmentId": true, "organizationId": true, "errors": true,
	"primaryOwner": true, "startingAt": true, "createdAt": true, "updatedAt": true, "deployedAt": true,
	"publishedAt": true, "closedAt": true, "needRedeployAt": true, "apiId": true, "definitionVersion": true,
	"definitionContext": true, "deploymentState": true, "order": true,
	// An ApiV4Definition without state keeps its state (documented in
	// apply --help; ai export warns about it).
	"state": true,
}

// serverDefaults are paths ("*" = any list index) the server fills with a
// default on every API (live 4.14.3, FB-26 run 04fa0b1d): a manifest that
// leaves them out is normal, so they are neither reported nor pruned (an
// empty enum is refused: "plans[0].type: Unexpected value ”").
var serverDefaults = []string{
	"/analytics", "/flowExecution", "/metadata", "/notifyMembers", "/visibility", "/lifecycleState", "/type",
	"/plans/*/type", "/plans/*/mode", "/plans/*/validation", "/plans/*/definitionVersion",
	"/endpointGroups/*/loadBalancer", "/endpointGroups/*/sharedConfiguration",
	"/endpointGroups/*/endpoints/*/weight", "/endpointGroups/*/endpoints/*/inheritConfiguration",
	"/endpointGroups/*/endpoints/*/secondary", "/listeners/*/entrypoints/*/qos",
}

// isServerDefault matches path against serverDefaults.
func isServerDefault(path string) bool {
	segs := strings.Split(path, "/")

	for _, pat := range serverDefaults {
		ps := strings.Split(pat, "/")
		if len(ps) != len(segs) {
			continue
		}

		match := true

		for i := range ps {
			if ps[i] != segs[i] && (ps[i] != "*" || atoiOr(segs[i], -1) < 0) {
				match = false

				break
			}
		}

		if match {
			return true
		}
	}

	return false
}

// field is one unmanaged field: its pointer in the manifest's terms and
// the server's value.
type field struct {
	Value any
	Path  string
}

// unmanaged returns the JSON pointers of the non-empty fields the server
// holds (in its compare view) that the manifest omits, topmost first. Owned
// fields (replaced whole by the upsert) are not walked: an omitted owned
// field is already a removal in the diff, and the upsert replaces the
// content of a declared one. Plans are matched by their key, and each
// plan's own fields are walked (its flows are owned).
func unmanaged(kind string, desired, current map[string]any) []field {
	var out []field

	owned := ownedFields[kind]

	for _, k := range sortedKeys(current) {
		if serverManaged[k] || !meaningful(current[k]) {
			continue
		}

		p := "/" + escapePointer(k)

		dv, declared := desired[k]

		switch {
		case !declared:
			if !contains(owned, k) {
				out = append(out, field{Path: p, Value: current[k]})
			}
		case k == "plans":
			out = append(out, unmanagedPlans(dv, current[k])...)
		case !contains(owned, k):
			out = append(out, unmanagedIn(dv, current[k], p)...)
		}
	}

	kept := out[:0]

	for _, f := range out {
		if !isServerDefault(f.Path) {
			kept = append(kept, f)
		}
	}

	return kept
}

func unmanagedPlans(desired, current any) []field {
	var out []field

	list, _ := desired.([]any)
	have := plansByHrid(map[string]any{"plans": current})

	for i, p := range list {
		pm, _ := p.(map[string]any)

		prev, ok := have[planKey(pm)]
		if !ok || pm == nil {
			continue
		}

		for _, k := range sortedKeys(prev) {
			if serverManaged[k] || contains(planOwnedFields, k) || k == "status" || !meaningful(prev[k]) {
				continue
			}

			path := "/plans/" + itoa(i) + "/" + escapePointer(k)

			if dv, declared := pm[k]; declared {
				out = append(out, unmanagedIn(dv, prev[k], path)...)
			} else {
				out = append(out, field{Path: path, Value: prev[k]})
			}
		}
	}

	return out
}

// unmanagedIn walks a declared value: map keys the server holds and the
// manifest omits, and list elements position by position when both lists
// have the same length.
func unmanagedIn(desired, current any, path string) []field {
	var out []field

	switch c := current.(type) {
	case map[string]any:
		d, ok := desired.(map[string]any)
		if !ok {
			return nil
		}

		for _, k := range sortedKeys(c) {
			if serverManaged[k] || !meaningful(c[k]) {
				continue
			}

			p := path + "/" + escapePointer(k)
			if dv, declared := d[k]; declared {
				out = append(out, unmanagedIn(dv, c[k], p)...)
			} else {
				out = append(out, field{Path: p, Value: c[k]})
			}
		}
	case []any:
		d, ok := desired.([]any)
		if !ok || len(d) != len(c) {
			return nil
		}

		for i := range c {
			out = append(out, unmanagedIn(d[i], c[i], path+"/"+itoa(i))...)
		}
	}

	return out
}

// meaningful is false for the values a reset leaves: nil, "", false, 0,
// and empty lists and maps.
func meaningful(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case float64:
		return t != 0
	}

	return nonEmpty(v)
}

// securityRelevant names the unmanaged paths that decide who can call an
// API, what runs on a call or how it is protected (planner, FB-26;
// security review SEC-3): a plan's security or selection rule, flows,
// steps, any condition, TLS settings (ssl, trustAll, hostnameVerifier),
// CORS and virtual hosts, an omitted listeners list, resources (the OAuth2
// and JWKS resources plans use) and payload logging.
func securityRelevant(path string) bool {
	segs := strings.Split(strings.TrimPrefix(path, "/"), "/")

	switch {
	case segs[0] == "flows" || segs[0] == "steps" || segs[0] == "resources":
		return true
	case path == "/listeners":
		return true
	case len(segs) > 1 && segs[0] == "analytics" && segs[1] == "logging":
		return true
	}

	for _, s := range segs {
		if securitySegments[s] {
			return true
		}
	}

	return false
}

// securitySegments are the keys that make any path under them
// security-relevant.
var securitySegments = map[string]bool{
	"selectionRule": true, "security": true, "condition": true, "flows": true, "ssl": true, "trustAll": true,
	"hostnameVerifier": true, "cors": true, "virtualHosts": true,
}

// pointerAt returns the value at a JSON pointer of v.
func pointerAt(v any, path string) any {
	cur := v

	for _, seg := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		seg = strings.ReplaceAll(strings.ReplaceAll(seg, "~1", "/"), "~0", "~")

		switch t := cur.(type) {
		case map[string]any:
			cur = t[seg]
		case []any:
			i := atoiOr(seg, -1)
			if i < 0 || i >= len(t) {
				return nil
			}

			cur = t[i]
		default:
			return nil
		}
	}

	return cur
}

func atoiOr(s string, def int) int {
	n := 0

	if s == "" {
		return def
	}

	for _, r := range s {
		if r < '0' || r > '9' {
			return def
		}

		n = n*10 + int(r-'0')
	}

	return n
}

// resetValue is the value --prune-fields sends for a server value: the
// empty value of its type. A number has no safe empty value, and a boolean
// that is true may be the secure setting (an SSL hostnameVerifier): neither
// is pruned (ok false; security review SEC-3). A false boolean is never
// reported (meaningful), so no boolean is ever sent by a prune.
func resetValue(v any) (any, bool) {
	switch v.(type) {
	case string:
		return "", true
	case []any:
		return []any{}, true
	case map[string]any:
		return map[string]any{}, true
	}

	return nil, false
}

// requiredTop are top-level fields an API cannot be without: an omitted
// one is reported, never pruned (an empty listeners list would leave the
// API with no entrypoint).
var requiredTop = map[string]bool{
	"listeners": true, "endpointGroups": true, "name": true, "type": true, "apiVersion": true, "proxy": true,
	"studio": true,
}

// prunable reports whether --prune-fields may reset f, and the value it
// sends.
func prunable(f field) (any, bool) {
	if requiredTop[strings.TrimPrefix(f.Path, "/")] {
		return nil, false
	}

	return resetValue(f.Value)
}

// deepCopy copies a JSON body.
func deepCopy(m map[string]any) map[string]any {
	b, err := json.Marshal(m)
	if err != nil {
		return m
	}

	var out map[string]any
	if json.Unmarshal(b, &out) != nil {
		return m
	}

	return out
}

// setPointer sets the field at path in m (its parent must exist); it
// reports whether it did.
func setPointer(m map[string]any, path string, v any) bool {
	i := strings.LastIndex(path, "/")
	parent := pointerAt(m, path[:i])

	if path[:i] == "" {
		parent = m
	}

	pm, ok := parent.(map[string]any)
	if !ok {
		return false
	}

	pm[strings.ReplaceAll(strings.ReplaceAll(path[i+1:], "~1", "/"), "~0", "~")] = v

	return true
}

// prune returns a copy of body whose unmanaged fields hold their reset
// value, the changes that makes, and the paths it could not reset.
func prune(body map[string]any, fields []field) (map[string]any, []Change, []string) {
	out := deepCopy(body)

	var (
		changes []Change
		skipped []string
	)

	for _, f := range fields {
		to, ok := prunable(f)
		if !ok || !setPointer(out, f.Path, to) {
			skipped = append(skipped, f.Path)

			continue
		}

		changes = append(changes, Change{Path: f.Path, From: f.Value, To: to})
	}

	return out, changes, skipped
}

// maxListed caps the paths a message names.
const maxListed = 10

// unmanagedFields records the item's unmanaged fields (Automation kinds
// only: a client-reconcile kind's write is not an upsert) and, with
// --prune-fields, returns the body that resets them and the changes that
// makes. The planned body (it.body) is the pruned one, so the confirm token
// binds the reset.
func (e *Engine) unmanagedFields(it *Item, body, current map[string]any) (map[string]any, []Change) {
	d := it.doc
	if d.rec != nil {
		return body, nil
	}

	fields := unmanaged(d.Kind, compareBody(d, body), e.compareView(d, current))
	if len(fields) == 0 {
		return body, nil
	}

	var pruned []Change

	if e.PruneFields {
		var skipped []string

		body, pruned, skipped = prune(body, fields)
		it.body = body

		for _, c := range pruned {
			it.Pruned = append(it.Pruned, c.Path)
		}

		it.Unmanaged = skipped
	} else {
		for _, f := range fields {
			it.Unmanaged = append(it.Unmanaged, f.Path)
		}
	}

	if len(it.Unmanaged) > 0 {
		hint := "declare them, or re-run with --prune-fields to reset them"
		if e.PruneFields {
			hint = "--prune-fields never resets a number, a true boolean or a required field; declare them"
		}

		it.Lint = append(it.Lint, Finding{Rule: "APPLY-006", Severity: SeverityWarning, Source: it.Source,
			Message: fmt.Sprintf("the server holds %d field(s) this manifest omits; apply leaves them on the server "+
				"(an upsert keeps some, such as a plan's selectionRule): %s; %s", len(it.Unmanaged), listPaths(it.Unmanaged), hint)})
	}

	return body, pruned
}

func listPaths(paths []string) string {
	shown := paths
	if len(shown) > maxListed {
		shown = shown[:maxListed]
	}

	out := redact.Sanitize(strings.Join(shown, ", "))
	if len(paths) > maxListed {
		out += fmt.Sprintf(" and %d more", len(paths)-maxListed)
	}

	return out
}

func securityPaths(paths []string) []string {
	var out []string

	for _, p := range paths {
		if securityRelevant(p) {
			out = append(out, p)
		}
	}

	return out
}

// unmanagedEscalations: an update that keeps a security-relevant field the
// manifest omits, or that resets fields with --prune-fields, is dangerous
// (planner, FB-26).
func unmanagedEscalations(it *Item) []string {
	if it.Action != ActionUpdate {
		return nil
	}

	var out []string

	if sec := securityPaths(it.Unmanaged); len(sec) > 0 {
		out = append(out, "the server keeps security-relevant field(s) the manifest omits: "+listPaths(sec)+
			" (declare them or use --prune-fields)")
	}

	if len(it.Pruned) > 0 {
		out = append(out, "--prune-fields resets "+itoa(len(it.Pruned))+" field(s) the manifest omits: "+listPaths(it.Pruned))
	}

	return out
}

// unmanagedNotes: a result note for every item, changed or not, that keeps
// a security-relevant field the manifest omits, so a diff that is a noop
// still says the server enforces more than the manifest declares.
func unmanagedNotes(it *Item) []string {
	sec := securityPaths(it.Unmanaged)
	if len(sec) == 0 {
		return nil
	}

	return []string{it.Kind + "/" + it.Hrid + ": the server keeps security-relevant field(s) this manifest omits: " +
		listPaths(sec) + "; the gateway still enforces them (declare them, or apply --prune-fields)"}
}

// missing returns the changes of extra whose path is not in changes.
func missing(changes, extra []Change) []Change {
	have := map[string]bool{}
	for _, c := range changes {
		have[c.Path] = true
	}

	var out []Change

	for _, c := range extra {
		if !have[c.Path] {
			out = append(out, c)
		}
	}

	return out
}
