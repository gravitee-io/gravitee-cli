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

//go:build e2e_gamma

package aie2e

import "testing"

// Route words registered by more than one area keep every area's identity
// pointers (integration amendment 2026-12-15): before the merge the later
// init() replaced the earlier one, so the authz entity import (`_import`,
// /content/*/entityId) was fenced with the MCP import pointer and refused.
func TestFenceMergesSharedCollectionWords(t *testing.T) {
	const prefix = "dr-e2e-0a1b2c3d-"

	for name, c := range map[string]struct {
		word string
		doc  any
		want bool
	}{
		"authz import, mine":       {"_import", map[string]any{"content": []any{map[string]any{"entityId": prefix + "a"}}}, true},
		"authz import, foreign":    {"_import", map[string]any{"content": []any{map[string]any{"entityId": "demo"}}}, false},
		"mcp import, mine":         {"_import", map[string]any{"definition": map[string]any{"serverInfo": map[string]any{"name": prefix + "s"}}}, true},
		"mcp import, foreign":      {"_import", map[string]any{"definition": map[string]any{"serverInfo": map[string]any{"name": "demo"}}}, false},
		"esm connection, no slug":  {"connections", map[string]any{"name": prefix + "c"}, true},
		"scim connection, foreign": {"connections", map[string]any{"name": prefix + "c", "slug": "demo"}, false},
		"duplicate, foreign name":  {"_duplicate", map[string]any{"name": "demo", "contextPath": prefix + "d"}, false},
		"duplicate, mine":          {"_duplicate", map[string]any{"name": prefix + "d"}, true},
	} {
		if got := identityIsThisRuns(c.doc, createCollections[c.word], prefix); got != c.want {
			t.Errorf("%s: %v, want %v (pointers %v)", name, got, c.want, createCollections[c.word])
		}
	}
}
