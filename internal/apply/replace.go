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

import "strconv"

// ownedFields are the top-level fields an Automation PUT replaces whole:
// a field the manifest leaves out is reset to empty, not kept. The subset
// compare ignores an omitted field, so these are compared explicitly
// (review V-01/V-02). Evidence: ApiV4Definition and SharedPolicyGroup from
// live runs on 4.14.3 (spikes.md WP6-fix); McpProxy from the aim automation
// spec ("a flow the declaration no longer carries is removed", "a plan the
// declaration no longer carries is closed"); AuthzEntity from the authz
// automation spec ("parents … replaced whole on every apply").
var ownedFields = map[string][]string{
	"ApiV4Definition":   {"flows", "plans", "properties", "responseTemplates", "labels"},
	"McpProxy":          {"flows", "plans"},
	"SharedPolicyGroup": {"steps"},
	"AuthzEntity":       {"parents", "attributes"},
}

// defaulted is a field an Automation PUT sets to its default when the
// manifest leaves it out. Under is the object that must be declared for the
// default to apply ("" for a top-level field).
type defaulted struct {
	Value any
	Under string
	Field string
}

// defaultedFields: the aim automation spec gives an McpProxy `state`
// default STARTED and a studio's enableFGA and filterToolsList default
// false; a PUT converges to the declaration, so an omitted field is reset
// (review SR-WP6-01, SR-WP6-02).
var defaultedFields = map[string][]defaulted{
	"McpProxy": {
		{Field: "state", Value: "STARTED"},
		{Under: "studio", Field: "enableFGA", Value: false},
		{Under: "studio", Field: "filterToolsList", Value: false},
	},
}

// holder returns the object of m that holds a defaulted field, or nil.
func (f defaulted) holder(m map[string]any) map[string]any {
	if f.Under == "" {
		return m
	}

	h, _ := m[f.Under].(map[string]any)

	return h
}

func (f defaulted) path() string {
	if f.Under == "" {
		return "/" + f.Field
	}

	return "/" + f.Under + "/" + f.Field
}

// planOwnedFields are the fields of a declared plan that its PUT replaces
// whole (each declared plan's flows, aim automation spec).
var planOwnedFields = []string{"flows"}

// effectiveBody returns the body as the server will hold it after the PUT:
// every owned field the manifest omits is empty, and so is every owned
// field of a declared plan; every defaulted field it omits has its
// default. The body that is sent is unchanged.
func effectiveBody(d *Doc, body map[string]any) map[string]any {
	owned := ownedFields[d.Kind]
	if (len(owned) == 0 && len(defaultedFields[d.Kind]) == 0) || body == nil {
		return body
	}

	out := copyMap(body)

	for _, k := range owned {
		if _, ok := out[k]; !ok {
			out[k] = emptyOf(k)
		}
	}

	for _, f := range defaultedFields[d.Kind] {
		f.fill(out)
	}

	if plans, ok := out["plans"].([]any); ok {
		out["plans"] = fillPlans(plans)
	}

	return out
}

func copyMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m)+1)
	for k, v := range m {
		out[k] = v
	}

	return out
}

// fill sets the default in out (a copy) when the holder is declared and
// the field is not; a nested holder is copied first.
func (f defaulted) fill(out map[string]any) {
	h := f.holder(out)
	if h == nil {
		return
	}

	if _, set := h[f.Field]; set {
		return
	}

	if f.Under != "" {
		h = copyMap(h)
		out[f.Under] = h
	}

	h[f.Field] = f.Value
}

// fillPlans returns copies of the declared plans with their omitted owned
// fields empty.
func fillPlans(plans []any) []any {
	filled := make([]any, len(plans))

	for i, p := range plans {
		pm, isMap := p.(map[string]any)
		if !isMap {
			filled[i] = p

			continue
		}

		c := copyMap(pm)

		for _, k := range planOwnedFields {
			if _, has := c[k]; !has {
				c[k] = []any{}
			}
		}

		filled[i] = c
	}

	return filled
}

// emptyOf is the empty value of an owned field: maps for the fields the
// server holds as objects, lists otherwise.
func emptyOf(field string) any {
	if field == "responseTemplates" || field == "attributes" {
		return map[string]any{}
	}

	return []any{}
}

// removals lists the owned fields (and declared plans' owned fields) that
// the server holds and the manifest omits, and the defaulted fields the
// manifest omits whose server value is not the default: the PUT resets
// them, so the diff shows them going to empty or to the default.
func removals(d *Doc, body, current map[string]any) []Change {
	if current == nil {
		return nil
	}

	var out []Change

	for _, k := range ownedFields[d.Kind] {
		if _, ok := body[k]; !ok && nonEmpty(current[k]) {
			out = append(out, Change{Path: "/" + escapePointer(k), From: current[k], To: emptyOf(k)})
		}
	}

	for _, f := range defaultedFields[d.Kind] {
		if c, ok := f.reset(body, current); ok {
			out = append(out, c)
		}
	}

	return append(out, planRemovals(body, current)...)
}

// reset is the change of a defaulted field the body omits while the server
// holds another value.
func (f defaulted) reset(body, current map[string]any) (Change, bool) {
	h, ch := f.holder(body), f.holder(current)
	if h == nil || ch == nil {
		return Change{}, false
	}

	if _, set := h[f.Field]; set || ch[f.Field] == nil || ch[f.Field] == f.Value {
		return Change{}, false
	}

	return Change{Path: f.path(), From: ch[f.Field], To: f.Value}, true
}

// planRemovals: the owned fields of a declared plan that the server's plan
// holds and the manifest's plan omits.
func planRemovals(body, current map[string]any) []Change {
	var out []Change

	plans, _ := body["plans"].([]any)
	have := plansByHrid(current)

	for i, p := range plans {
		pm, _ := p.(map[string]any)

		prev, ok := have[planKey(pm)]
		if !ok {
			continue
		}

		for _, k := range planOwnedFields {
			if _, set := pm[k]; !set && nonEmpty(prev[k]) {
				out = append(out, Change{Path: "/plans/" + strconv.Itoa(i) + "/" + k, From: prev[k], To: []any{}})
			}
		}
	}

	return out
}

func nonEmpty(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case []any:
		return len(t) > 0
	case map[string]any:
		return len(t) > 0
	case string:
		return t != ""
	}

	return true
}
