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

package apim

import (
	"encoding/json"
	"sort"

	"gravitee.io/gctl/internal/clierr"
)

// SharedPolicyGroupPolicy is the policy of a flow step that calls a shared
// policy group; its configuration names the group in sharedPolicyGroupId.
const SharedPolicyGroupPolicy = "shared-policy-group-policy"

// SharedPolicyGroupRefs returns the sharedPolicyGroupId of every
// shared-policy-group-policy step anywhere in doc, sorted and unique.
func SharedPolicyGroupRefs(doc any) []string {
	seen := map[string]bool{}
	walkSPGRefs(doc, seen)

	refs := make([]string, 0, len(seen))
	for id := range seen {
		refs = append(refs, id)
	}

	sort.Strings(refs)

	return refs
}

func walkSPGRefs(v any, seen map[string]bool) {
	switch t := v.(type) {
	case map[string]any:
		if id := spgStepRef(t); id != "" {
			seen[id] = true
		}

		for _, child := range t {
			walkSPGRefs(child, seen)
		}
	case []any:
		for _, child := range t {
			walkSPGRefs(child, seen)
		}
	}
}

// spgStepRef is the sharedPolicyGroupId of a shared policy group step, ""
// for any other object.
func spgStepRef(step map[string]any) string {
	if step["policy"] != SharedPolicyGroupPolicy {
		return ""
	}

	c, _ := step["configuration"].(map[string]any)
	id, _ := c["sharedPolicyGroupId"].(string)

	return id
}

// CheckSharedPolicyGroupRefs checks, before a write, that every shared policy
// group step of doc names an existing group by its crossId: the gateway looks
// groups up by crossId and skips a step whose group it does not find, with
// only a warning in its own log. A step naming a group by its id exits 2 with
// the crossId to use; an unknown value exits 5. No step means no call. When
// the group list cannot be read, nothing is checked (the write goes on).
func CheckSharedPolicyGroupRefs(svc Service, doc any) error {
	refs := SharedPolicyGroupRefs(doc)
	if len(refs) == 0 {
		return nil
	}

	items, err := FetchAllPages(func(pg int) (*PaginatedResponse, error) {
		return svc.ListSharedPolicyGroups("", pg, 100)
	})
	if err != nil {
		return nil //nolint:nilerr // best effort: the server still accepts the write
	}

	byCross := map[string]bool{}
	crossOfID := map[string]string{}

	for _, it := range items {
		var g struct {
			ID      string `json:"id"`
			CrossID string `json:"crossId"`
		}

		if json.Unmarshal(it, &g) != nil {
			continue
		}

		byCross[g.CrossID] = true
		crossOfID[g.ID] = g.CrossID
	}

	for _, ref := range refs {
		if byCross[ref] {
			continue
		}

		if cross, ok := crossOfID[ref]; ok && cross != "" {
			return clierr.Usage("a shared-policy-group-policy step names shared policy group %s by its id; the gateway "+
				"looks groups up by crossId and would skip the step", clierr.Sanitize(ref)).
				WithHint("set sharedPolicyGroupId to the group's crossId (error.details.crossId); nothing was sent").
				WithDetails(map[string]any{"id": ref, "crossId": cross})
		}

		return clierr.NotFound("a shared-policy-group-policy step names shared policy group %q, which is not the "+
			"crossId of any group of this environment", clierr.Sanitize(ref)).
			WithHint("list the crossIds with 'gctl apim shared-policy-group list -o json'; nothing was sent")
	}

	return nil
}
