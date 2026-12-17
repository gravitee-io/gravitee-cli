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
	"sort"
	"strings"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
)

// envelopePaths are the context paths an export envelope listens on
// (api.listeners[].paths[].path), in order, without duplicates.
func envelopePaths(env map[string]any) []string {
	api, _ := env["api"].(map[string]any)
	seen := map[string]bool{}

	var out []string

	for _, l := range asList(api["listeners"]) {
		lm, _ := l.(map[string]any)
		for _, p := range asList(lm["paths"]) {
			pm, _ := p.(map[string]any)
			if path := kit.Str(pm, "path"); path != "" && !seen[path] {
				seen[path] = true
				out = append(out, path)
			}
		}
	}

	return out
}

// Keys the server writes itself on every import and export (spikes SB-LLM-5,
// WP4-C2): a request never sets them, so they are left out of the envelope
// comparison. Endpoint group names and the gamma entity id are derived from
// the proxy's own name; ids and timestamps are the server's.
var (
	envelopeTopServerKeys  = []string{"export"}
	envelopeAPIServerKeys  = []string{"id", "createdAt", "updatedAt", "deployedAt"}
	envelopePlanServerKeys = []string{"id", "apiId", "createdAt", "updatedAt", "publishedAt"}
)

// comparableEnvelope is a copy of an export envelope without the keys the
// server writes (see above), so a request and the stored export compare.
func comparableEnvelope(env map[string]any) map[string]any {
	out, _ := clone(env).(map[string]any)
	drop(out, envelopeTopServerKeys...)

	if api, _ := out["api"].(map[string]any); api != nil {
		drop(api, envelopeAPIServerKeys...)
		dropEach(api["flows"], "id")

		for _, g := range asList(api["endpointGroups"]) {
			if gm, _ := g.(map[string]any); gm != nil {
				drop(gm, "name")
			}
		}
	}

	for _, p := range asList(out["plans"]) {
		if pm, _ := p.(map[string]any); pm != nil {
			drop(pm, envelopePlanServerKeys...)
			dropEach(pm["flows"], "id")
		}
	}

	if g, _ := out["gamma"].(map[string]any); g != nil {
		drop(g, "entityId")
	}

	return out
}

// sameEnvelope reports whether the stored export already is the requested
// envelope (a reimport would change nothing). A stored secret reads masked,
// so an envelope carrying a secret never compares equal (the write runs).
func sameEnvelope(want, stored map[string]any) bool {
	return kit.SameAs(comparableEnvelope(want), comparableEnvelope(stored), nil)
}

// envelopeDiff names the top-level parts of the envelope (api, plans, …)
// that the read-back does not hold, sorted; empty when it holds.
func envelopeDiff(want, got map[string]any) []string {
	w, g := comparableEnvelope(want), comparableEnvelope(got)

	var out []string

	for k, v := range w {
		if !kit.ReadBackHolds(v, g[k]) {
			out = append(out, k)
		}
	}

	sort.Strings(out)

	return out
}

func drop(m map[string]any, keys ...string) {
	for _, k := range keys {
		delete(m, k)
	}
}

func dropEach(list any, keys ...string) {
	for _, x := range asList(list) {
		if m, _ := x.(map[string]any); m != nil {
			drop(m, keys...)
		}
	}
}

// clone deep-copies a decoded JSON value.
func clone(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = clone(x)
		}

		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = clone(x)
		}

		return out
	default:
		return v
	}
}

// isKeyless reports whether a plan lets anyone call the proxy: its security
// type is KEY_LESS (any case, with or without "_" or "-"), and it is not
// closed.
func isKeyless(plan map[string]any) bool {
	if strings.EqualFold(kit.Str(plan, "status"), "CLOSED") {
		return false
	}

	sec, _ := plan["security"].(map[string]any)
	t := strings.NewReplacer("_", "", "-", "").Replace(strings.ToUpper(kit.Str(sec, "type")))

	return t == "KEYLESS"
}
