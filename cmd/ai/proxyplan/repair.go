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
	"slices"
	"strings"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
)

// repairedVia is fields.repairedVia of a plan write that management v2
// completed.
const repairedVia = "management-v2"

// repairNote is the plan note of a plan create or update: what gctl does
// when the AIM plan route drops keys (live 4.14: a JWT plan's userClaim and
// useSystemProxy, and more keys the JWT schema lists).
const repairNote = "when the AIM plan route drops security configuration keys or the selection rule, gctl sets " +
	"them through management v2 (PUT {V2}/apis/<api>/plans/<plan>, the plan sent back as read) and reads them back"

// repairable reports whether management v2 can set a path the AIM route
// dropped: the security configuration and the selection rule.
func repairable(path string) bool {
	return strings.HasPrefix(path, "security.configuration.") || path == "selectionRule"
}

// repairPlan sets the paths the AIM route did not store (dropped or stored
// differently) through a management v2 PUT of the plan, with the values of
// the request, and reads them back through v2 (the AIM read does not show
// every key it does not store). It returns the paths it set and the paths
// still missing; a path it cannot set is missing.
func repairPlan(f *factory.Factory, apiID, planID string, want map[string]any, paths []string) (fixed, missing []string, err error) {
	var todo []string

	for _, p := range paths {
		if repairable(p) {
			todo = append(todo, p)
		} else {
			missing = append(missing, p)
		}
	}

	if len(todo) == 0 {
		return nil, missing, nil
	}

	got, err := kit.UpdateV2Plan(f, apiID, planID, func(plan map[string]any) {
		for _, p := range todo {
			if v, ok := lookup(want, p); ok {
				set(plan, p, v)
			}
		}
	})
	if err != nil {
		return nil, append(missing, todo...), err
	}

	for _, p := range todo {
		w, _ := lookup(want, p)
		if g, ok := lookup(got, p); ok && kit.Equal(w, g) {
			fixed = append(fixed, p)
		} else {
			missing = append(missing, p)
		}
	}

	return fixed, missing, nil
}

// lookup reads a dotted path of a JSON object.
func lookup(m map[string]any, path string) (any, bool) {
	var cur any = m

	for _, k := range strings.Split(path, ".") {
		o, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}

		if cur, ok = o[k]; !ok {
			return nil, false
		}
	}

	return cur, true
}

// set writes a dotted path of a JSON object, creating the objects on the way.
func set(m map[string]any, path string, v any) {
	keys := strings.Split(path, ".")
	cur := m

	for _, k := range keys[:len(keys)-1] {
		next, ok := cur[k].(map[string]any)
		if !ok {
			next = map[string]any{}
			cur[k] = next
		}

		cur = next
	}

	cur[keys[len(keys)-1]] = v
}

// readBackOrRepair checks a plan write: every value of want must read back
// on the plan (AIM read; a masked secret matches). What the AIM route
// dropped or changed under the security configuration or the selection
// rule is set through management v2. It returns the fields to add to the
// result, or the read-back error built by fail with the paths that still
// differ.
func readBackOrRepair(f *factory.Factory, apiID, planID string, want, plan map[string]any,
	fail func(dropped, changed []string, cause error) error) (map[string]any, error) {
	dropped, changed := aiop.SubsetDiff(want, plan)
	if len(dropped)+len(changed) == 0 {
		return nil, nil
	}

	fixed, missing, err := repairPlan(f, apiID, planID, want, append(append([]string{}, dropped...), changed...))
	if err != nil || len(missing) > 0 {
		var d, c []string

		for _, p := range missing {
			if slices.Contains(dropped, p) {
				d = append(d, p)
			} else {
				c = append(c, p)
			}
		}

		return nil, fail(d, c, err)
	}

	return map[string]any{"repairedVia": repairedVia, "repaired": fixed}, nil
}

// notStoredHint says why keys are missing: the AIM plan route stores fewer
// keys than the plugin schema lists, and management v2 either failed or did
// not store them (or the key is not one gctl sets through v2).
func notStoredHint(secType string, cause error) string {
	why := "this plan route stores fewer keys than 'gctl apim plugin schema " +
		strings.ToLower(strings.ReplaceAll(secType, "_", "-")) + "' lists"
	if cause != nil {
		return why + ", and setting them through management v2 failed (" + clierr.Classify(cause).Message + ")"
	}

	return why + ", and management v2 did not store them either (or gctl does not set such a key through it)"
}

// v2Hint is the hint of a plan the AIM route and management v2 could not
// complete.
func v2Hint(apiID, planID string) string {
	return "management v2 stores every key the plugin schema lists: read the plan with 'gctl apim plan get " + planID +
		" --api " + apiID + " -o json', put the missing keys in it and send it with 'gctl apim plan update " + planID +
		" --api " + apiID + " -f plan.json'"
}

// withFields adds fields to an action.
func withFields(a aicmd.Action, fields map[string]any) aicmd.Action {
	for k, v := range fields {
		a.Fields[k] = v
	}

	return a
}
