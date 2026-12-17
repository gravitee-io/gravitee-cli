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
	"net/http"
	"testing"
)

// WP2 fence entries (07 §6.2). Creates are allowed only when every identity
// field carries this run's prefix: entities by entityId, PDPs by name and
// targetPdpId, schemas by name and every target, SCIM connections by name
// and slug, PDP endpoints by name (under a PDP of this run), and the bulk
// routes by every entityId in the body.
func init() {
	registerCreateCollection("entities", "/entityId")
	registerCreateCollection("pdps", "/name", "/targetPdpId")
	registerCreateCollection("schemas", "/name", "/targets/*")
	registerCreateCollection("connections", "/name", "/slug")
	registerCreateCollection("endpoints", "/name")
	registerCreateCollection("_bulk", "/entities/*/entityId")
	registerCreateCollection("_bulk-delete", "/entityIds/*")
	registerCreateCollection("_bulk-active", "/entityIds/*")
	registerCreateCollection("_import", "/content/*/entityId")

	// Non-persisting POSTs (spikes SB-AZ-3, SEC-S2 evidence in spikes.md).
	registerNonpersist(http.MethodPost, `^/gamma/organizations/[^/]+/environments/[^/]+/modules/authz/schema/validate$`)
	registerNonpersist(http.MethodPost, `^/gamma/organizations/[^/]+/environments/[^/]+/modules/authz/schemas/impact$`)

	// SCIM probes of a draft URL (A2b.8): the server calls the directory and
	// stores nothing (spikes.md WP2-R1 SEC-S2 line: /scim/connections and
	// /scim/syncs/runs unchanged). With a connectionId, _test refreshes that
	// connection's stored capabilities (a write), so the fence lets it
	// through only for a connection of this run.
	registerNonpersist(http.MethodPost, `^/gamma/organizations/[^/]+/environments/[^/]+/modules/authz/scim/connections/_discover$`)
	registerNonpersistBody(http.MethodPost, `^/gamma/organizations/[^/]+/environments/[^/]+/modules/authz/scim/connections/_test$`, scimTestBodyAllowed)
}

// scimTestBodyAllowed admits a draft probe (no connectionId) or a probe of a
// connection this run created; any other connectionId value is refused.
func scimTestBodyAllowed(doc any, owned func(string) bool) bool {
	m, ok := doc.(map[string]any)
	if !ok {
		return false
	}

	v, present := m["connectionId"]
	if !present || v == nil {
		return true
	}

	id, isStr := v.(string)

	return isStr && id != "" && owned(id)
}

// The wildcard identity pointers refuse a bulk body that carries one
// foreign entity among this run's.
func TestWP2FenceBulkIdentity(t *testing.T) {
	const prefix = "dr-e2e-0a1b2c3d-"

	mine := map[string]any{"entityIds": []any{prefix + "a", prefix + "b"}}
	mixed := map[string]any{"entityIds": []any{prefix + "a", "demo-tool"}}
	entities := map[string]any{"entities": []any{map[string]any{"entityId": prefix + "a"}, map[string]any{"entityType": "T"}}}
	content := map[string]any{"content": []any{map[string]any{"entityId": prefix + "a"}}}

	for name, c := range map[string]struct {
		doc  any
		ptrs []string
		want bool
	}{
		"all mine":              {mine, []string{"/entityIds/*"}, true},
		"one foreign":           {mixed, []string{"/entityIds/*"}, false},
		"element without field": {entities, []string{"/entities/*/entityId"}, false},
		"import content":        {content, []string{"/content/*/entityId"}, true},
		"empty list names none": {map[string]any{"entityIds": []any{}}, []string{"/entityIds/*"}, false},
		"not a list":            {map[string]any{"entityIds": prefix + "a"}, []string{"/entityIds/*"}, false},
		"schema targets":        {map[string]any{"name": prefix + "s", "targets": []any{"default"}}, []string{"/name", "/targets/*"}, false},
	} {
		if got := identityIsThisRuns(c.doc, c.ptrs, prefix); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// A SCIM _test passes the fence only as a draft probe or for a connection
// of this run: a connectionId of a pre-existing connection would refresh its
// stored capabilities (review F4).
func TestWP2FenceScimTestNeedsOwnConnection(t *testing.T) {
	const (
		scim  = tGamma + "/modules/authz/scim/connections/"
		mine  = "11111111-2222-4333-8444-555555555555"
		other = "99999999-2222-4333-8444-555555555555"
	)

	up, hits := fenceUpstream(t)
	p := writeProxy(t, up.URL)
	p.Register(mine)

	for _, c := range []struct {
		path, body string
		want       int
	}{
		{scim + "_test", `{"baseUrl":"https://example.com/scim"}`, 200},
		{scim + "_test", `{"connectionId":null,"baseUrl":"https://example.com/scim"}`, 200},
		{scim + "_test", `{"connectionId":"` + mine + `"}`, 200},
		{scim + "_discover", `{"baseUrl":"https://example.com/scim"}`, 200},
		{scim + "_test", `{"connectionId":"` + other + `"}`, 403},
		{scim + "_test", `{"connectionId":""}`, 403},
		{scim + "_test", `{"connectionId":["` + mine + `"]}`, 403},
		{scim + "_test", `[]`, 403},
		{scim + "_test", `not json`, 403},
	} {
		if code := send(t, p, http.MethodPost, c.path, c.body); code != c.want {
			t.Errorf("POST %s %s: %d, want %d", c.path, c.body, code, c.want)
		}
	}

	if hits.Load() != 4 {
		t.Fatalf("upstream hits = %d, want 4", hits.Load())
	}
}
