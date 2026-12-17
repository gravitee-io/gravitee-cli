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

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A2b.13: the entity D leaves on content, not only on presence. bulk
// upsert with attributes and a parent (refused without a token, created,
// read back raw), a replace that skips the unchanged entity, a token made
// stale by a newer write (exit 6, no write), import NEW + REPLACE read back,
// set-active both ways, and a bulk delete whose plan names the cascade and
// whose child goes with its parent. Every rerun sends nothing.
func TestA2b_13_EntityBulkLeaves(t *testing.T) {
	requireWrite(t)

	p := runPrefix() + "eb"
	ids := []string{p + "1", p + "2", p + "3"}

	t.Cleanup(func() {
		l := make([]any, len(ids))
		for i, id := range ids {
			l[i] = id
		}

		code, _ := rawDoJSON(t, http.MethodPost, authzBase()+"/entities/_bulk-delete", map[string]any{"entityIds": l})
		t.Logf("cleanup bulk delete: %d", code)
	})

	a213Upsert(t, ids)
	a213Import(t, ids)
	a213SetActive(t, ids)
	a213Delete(t, ids)
}

// a213File writes entities (entities API format) for the leaves' -f.
func a213File(t *testing.T, entities ...map[string]any) string {
	t.Helper()

	b, _ := json.Marshal(map[string]any{"entities": entities})
	f := filepath.Join(t.TempDir(), fmt.Sprintf("entities-%d.json", len(entities)))

	if err := os.WriteFile(f, b, 0o600); err != nil {
		t.Fatal(err)
	}

	return f
}

func a213Tool(id string, attrs map[string]any, parents ...string) map[string]any {
	e := map[string]any{"entityId": id, "entityType": "MCPTool", "kind": "RESOURCE"}
	if attrs != nil {
		e["attributes"] = attrs
	}

	if len(parents) > 0 {
		refs := make([]any, len(parents))
		for i, pid := range parents {
			refs[i] = map[string]any{"entityType": "MCPTool", "entityId": pid}
		}

		e["parents"] = refs
	}

	return e
}

// a213Stored reads one entity raw (through the proxy); nil when absent.
func a213Stored(t *testing.T, id string) map[string]any {
	t.Helper()

	code, body := rawGet(t, authzBase()+"/entities/"+url.PathEscape(id))
	if code == http.StatusNotFound {
		return nil
	}

	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil || code != http.StatusOK {
		t.Fatalf("GET entity %s: %d", id, code)
	}

	return m
}

func a213Team(t *testing.T, id string) any {
	t.Helper()

	e := a213Stored(t, id)
	if e == nil {
		t.Fatalf("%s is not stored", id)
	}

	attrs, _ := e["attributes"].(map[string]any)

	return attrs["team"]
}

func a213Upsert(t *testing.T, ids []string) {
	t.Helper()

	first := a213File(t, a213Tool(ids[0], map[string]any{"team": "a", "n": 1}), a213Tool(ids[1], nil, ids[0]))
	refusedAndUnchanged(t, "A2b.13", "ai", "authz", "entity", "bulk", "upsert", "-f", first)

	if out := authzConfirmed(t, "A2b.13", "ai", "authz", "entity", "bulk", "upsert", "-f", first); out["created"] != float64(2) {
		t.Fatalf("upsert: created %v", out["created"])
	}

	if team := a213Team(t, ids[0]); team != "a" {
		t.Fatalf("team read back %v", team)
	}

	if parents, _ := a213Stored(t, ids[1])["parents"].([]any); len(parents) != 1 || field(parents[0], "entityId") != ids[0] {
		t.Fatalf("parents read back %v", parents)
	}

	// A replace of one entity: the other is unchanged and not sent.
	second := a213File(t, a213Tool(ids[0], map[string]any{"team": "b", "n": 1}), a213Tool(ids[1], nil, ids[0]))

	_, plan := jsonOut(t, "A2b.13", "ai", "authz", "entity", "bulk", "upsert", "-f", second, "--dry-run")
	notes, _ := json.Marshal(plan["notes"])

	if items, _ := plan["items"].([]any); len(items) != 1 || field(items[0], "description") != "create 0, replace 1" ||
		!strings.Contains(string(notes), "1 entities are unchanged") {
		t.Fatalf("replace plan: %v %s", plan["items"], notes)
	}

	// A token made stale by a newer write: refused (exit 6), nothing sent.
	_, stale := jsonOut(t, "A2b.13", "ai", "authz", "entity", "bulk", "upsert", "-f", second, "--dry-run")

	third := a213File(t, a213Tool(ids[0], map[string]any{"team": "c", "n": 1}))
	if out := authzConfirmed(t, "A2b.13", "ai", "authz", "entity", "bulk", "upsert", "-f", third); out["replaced"] != float64(1) {
		t.Fatalf("replace: %v", out)
	}

	zeroWrites(t, "upsert with a stale token", func() {
		tok, _ := stale["confirmToken"].(string)
		if r, _ := jsonOut(t, "A2b.13", "ai", "authz", "entity", "bulk", "upsert", "-f", second, "--confirm", tok); r.Code != 6 {
			t.Fatalf("stale token: exit %d, want 6", r.Code)
		}
	})

	if team := a213Team(t, ids[0]); team != "c" {
		t.Fatalf("team after the refused stale token: %v", team)
	}

	authzConfirmed(t, "A2b.13", "ai", "authz", "entity", "bulk", "upsert", "-f", second)

	if team := a213Team(t, ids[0]); team != "b" {
		t.Fatalf("team read back %v, want b", team)
	}

	rerunUnchanged(t, "A2b.13", "ai", "authz", "entity", "bulk", "upsert", "-f", second)
}

func a213Import(t *testing.T, ids []string) {
	t.Helper()

	file := a213File(t, a213Tool(ids[0], map[string]any{"team": "i", "n": 1}), a213Tool(ids[2], map[string]any{"team": "i"}))
	refusedWithPreviewsOnly(t, "A2b.13", "ai", "authz", "entity", "import", "-f", file)

	out := authzConfirmed(t, "A2b.13", "ai", "authz", "entity", "import", "-f", file)
	if out["status"] != "imported" || out["created"] != float64(1) || out["replaced"] != float64(1) {
		t.Fatalf("import: %v", out)
	}

	for _, id := range []string{ids[0], ids[2]} {
		if team := a213Team(t, id); team != "i" {
			t.Fatalf("%s team read back %v", id, team)
		}
	}

	rerunUnchanged(t, "A2b.13", "ai", "authz", "entity", "import", "-f", file)
}

func a213SetActive(t *testing.T, ids []string) {
	t.Helper()

	withIDs := func(args ...string) []string {
		for _, id := range ids {
			args = append(args, "--entity-id", id)
		}

		return args
	}

	off := withIDs("ai", "authz", "entity", "bulk", "set-active", "--active=false")
	refusedAndUnchanged(t, "A2b.13", off...)

	if out := authzConfirmed(t, "A2b.13", off...); out["updated"] != float64(3) {
		t.Fatalf("set-active false: %v", out)
	}

	for _, id := range ids {
		if a213Stored(t, id)["active"] != false {
			t.Fatalf("%s still active", id)
		}
	}

	rerunUnchanged(t, "A2b.13", off...)

	on := []string{"ai", "authz", "entity", "bulk", "set-active", "--active=true", "--entity-id", ids[0]}
	if out := authzConfirmed(t, "A2b.13", on...); out["updated"] != float64(1) || a213Stored(t, ids[0])["active"] != true {
		t.Fatalf("set-active true: %v", out)
	}

	rerunUnchanged(t, "A2b.13", on...)
}

func a213Delete(t *testing.T, ids []string) {
	t.Helper()

	parent := []string{"ai", "authz", "entity", "bulk", "delete", "--entity-id", ids[0]}

	_, plan := jsonOut(t, "A2b.13", append(parent, "--dry-run")...)
	if notes, _ := json.Marshal(plan["notes"]); !strings.Contains(string(notes), ids[0]+" has children (MCPTool x1)") {
		t.Fatalf("cascade note missing: %s", notes)
	}

	refusedAndUnchanged(t, "A2b.13", parent...)

	if out := authzConfirmed(t, "A2b.13", parent...); out["deleted"] != float64(1) {
		t.Fatalf("delete parent: %v", out)
	}

	if a213Stored(t, ids[1]) != nil {
		t.Fatalf("the child with no other parent is still stored (no cascade)")
	}

	rest := []string{"ai", "authz", "entity", "bulk", "delete", "--entity-id", ids[1], "--entity-id", ids[2]}
	if out := authzConfirmed(t, "A2b.13", rest...); out["deleted"] != float64(1) || out["notFound"] != float64(1) {
		t.Fatalf("delete rest: %v", out)
	}

	rerunUnchanged(t, "A2b.13", rest...)

	out := authzMustJSON(t, "A2b.13", "ai", "authz", "entity", "list", "--prefix", runPrefix()+"eb")
	if d, _ := out["data"].([]any); len(d) != 0 || slices.ContainsFunc(ids, func(id string) bool { return a213Stored(t, id) != nil }) {
		t.Fatalf("%d entities left", len(d))
	}
}
