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

package gammafake

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
)

// TestWP5AgentLifecycleIsStateful pins the live rules the fake keeps per
// agent (spikes SB-AG-1, WP5-R3): PUT replaces the editable fields, the
// catalog transitions answer 409 transition_not_allowed outside their
// start states, a retired agent refuses a PUT (409 agent.retired), an A2A
// proxy created for the agent fronts it (canStop, lever A2A_PROXY), the
// GATEWAY lever follows the identity's application, a delete forgets the
// agent and a bound agent is not deleted.
func TestWP5AgentLifecycleIsStateful(t *testing.T) { //nolint:funlen // one scenario, step by step
	s := New(t)
	base := s.URL + "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim"
	agent := base + "/catalog/agents/ag-1"

	do := func(method, url string, body any) (int, map[string]any) {
		t.Helper()

		var rd *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		} else {
			rd = bytes.NewReader(nil)
		}

		req, _ := http.NewRequest(method, url, rd) //nolint:noctx // local test server
		req.Header.Set("Authorization", "Bearer "+DefaultToken)
		req.Header.Set("Content-Type", "application/json")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()

		var m map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&m)

		return resp.StatusCode, m
	}

	want := func(what string, got, wantV any) {
		t.Helper()

		if got != wantV {
			t.Fatalf("%s = %v, want %v", what, got, wantV)
		}
	}

	_, a := do(http.MethodGet, agent, nil)
	want("id", a["id"], "ag-1")
	want("catalogState", a["catalogState"], "REGISTERED")
	want("canStop", a["canStop"], false)

	_, sw := do(http.MethodGet, agent+"/switch", nil)
	want("switch state", sw["state"], "NO_LEVER")

	status, a := do(http.MethodPut, agent, map[string]any{"sourceId": "s-1", "definition": map[string]any{"name": "n", "description": "v2"}, "ignored": true})
	want("PUT", status, http.StatusOK)

	def, _ := a["definition"].(map[string]any)
	want("description", def["description"], "v2")

	if _, ok := a["ownerId"]; ok {
		t.Fatal("a PUT without ownerId must clear it (SB-AG-1)")
	}

	status, m := do(http.MethodPost, agent+"/_unpublish", nil)
	want("unpublish of a registered agent", status, http.StatusConflict)
	want("code", m["code"], "agent.catalog_state.transition_not_allowed")

	_, a = do(http.MethodPost, agent+"/_publish", nil)
	want("publish", a["catalogState"], "PUBLISHED")

	status, _ = do(http.MethodPost, base+"/a2a-proxies", map[string]any{"agentId": "ag-1", "name": "f"})
	want("a2a create", status, http.StatusCreated)

	_, a = do(http.MethodGet, agent, nil)
	want("canStop when fronted", a["canStop"], true)

	_, m = do(http.MethodPost, agent+"/_stop", nil)
	want("stop outcome", m["outcome"], "APPLIED")

	_, sw = do(http.MethodGet, agent+"/switch", nil)
	want("switch after stop", sw["state"], "STOPPED")

	_, m = do(http.MethodPost, agent+"/_start", nil)
	want("start action", m["action"], "START")

	_, sw = do(http.MethodGet, agent+"/switch", nil)
	want("switch after start", sw["stored"], "RUNNING")

	_, a = do(http.MethodPost, agent+"/_retire", nil)
	want("retire", a["catalogState"], "RETIRED")

	status, m = do(http.MethodPut, agent, map[string]any{"sourceId": "s-1"})
	want("PUT after retire", status, http.StatusConflict)
	want("code", m["code"], "agent.retired")

	status, _ = do(http.MethodPost, agent+"/_retire", nil)
	want("retire of a retired agent", status, http.StatusConflict)

	// The GATEWAY lever follows the identity's application.
	status, _ = do(http.MethodPost, agent+"/identity/access-management/_link", map[string]any{"identityId": "am-1"})
	want("link-am", status, http.StatusCreated)

	_, sw = do(http.MethodGet, agent+"/switch", nil)
	levers, _ := sw["levers"].([]any)
	gw, _ := levers[0].(map[string]any)
	want("GATEWAY reason", gw["reason"], "NO_SUBSCRIPTIONS")
	want("GATEWAY application", gw["applicationId"], "app-ag-1")

	status, _ = do(http.MethodGet, agent+"/identity/suggestion", nil)
	want("suggestion of a bound agent", status, http.StatusNoContent)

	status, _ = do(http.MethodDelete, agent, nil)
	want("delete of a bound agent", status, http.StatusConflict)

	status, _ = do(http.MethodDelete, agent+"/identity", nil)
	want("unlink", status, http.StatusNoContent)

	status, _ = do(http.MethodDelete, agent, nil)
	want("delete", status, http.StatusNoContent)

	for _, r := range []struct{ method, path string }{
		{http.MethodGet, ""}, {http.MethodPut, ""}, {http.MethodDelete, ""}, {http.MethodGet, "/switch"},
		{http.MethodPost, "/_publish"}, {http.MethodPost, "/_stop"},
	} {
		if got, _ := do(r.method, agent+r.path, map[string]any{}); got != http.StatusNotFound {
			t.Fatalf("%s %s of a deleted agent: %d, want 404", r.method, r.path, got)
		}
	}

	status, m = do(http.MethodGet, base+"/catalog/agents/"+WP5SuggestedAgent+"/identity/suggestion", nil)
	want("suggestion", status, http.StatusOK)
	want("suggestion clientId", m["clientId"], "client-5")
}

// TestWP5CatalogStoreKeepsTheLiveRules pins the catalog model / knowledge
// rules the fake keeps (spikes WP5-R4): a taken queryName is a 500 {http_status,
// message} and a taken knowledge name a 409 knowledge.already-exists, both in
// any case and on any source; a knowledge definition needs a type (400);
// PUT replaces the definition; the item routes see the objects; a delete
// answers 404 on every route afterwards; lists filter by q, type, sourceId and
// kind; an id never created answers the synthetic envelope.
func TestWP5CatalogStoreKeepsTheLiveRules(t *testing.T) { //nolint:funlen // one scenario, step by step
	s := New(t)
	cat := s.URL + "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim/catalog"

	do := func(method, url string, body any) (int, map[string]any) {
		t.Helper()

		b, _ := json.Marshal(body)
		if body == nil {
			b = nil
		}

		req, _ := http.NewRequest(method, url, bytes.NewReader(b)) //nolint:noctx // local test server
		req.Header.Set("Authorization", "Bearer "+DefaultToken)
		req.Header.Set("Content-Type", "application/json")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()

		var m map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&m)

		return resp.StatusCode, m
	}

	total := func(url string) any {
		t.Helper()

		_, m := do(http.MethodGet, url, nil)
		pg, _ := m["pagination"].(map[string]any)

		return pg["totalCount"]
	}

	want := func(what string, got, wantV any) {
		t.Helper()

		if got != wantV {
			t.Fatalf("%s = %v, want %v", what, got, wantV)
		}
	}

	status, unknown := do(http.MethodGet, cat+"/models/never-created", nil)
	want("unknown model", status, http.StatusOK)
	want("unknown model id", unknown["id"], "9a1c7e52-0000-4000-8000-000000000002")
	want("recorded model page", total(cat+"/models"), float64(1))

	model := map[string]any{"sourceId": "s-1", "definition": map[string]any{"name": "m", "queryName": "q", "provider": "example"}}
	status, m := do(http.MethodPost, cat+"/models", model)
	want("model POST", status, http.StatusCreated)

	id, _ := m["id"].(string)

	for _, body := range []map[string]any{
		model,
		{"sourceId": "s-2", "definition": map[string]any{"name": "other", "queryName": "Q"}},
	} {
		code, e := do(http.MethodPost, cat+"/models", body)
		want("taken queryName", code, http.StatusInternalServerError)
		want("taken queryName keys", e["http_status"], float64(500))
	}

	status, _ = do(http.MethodPost, cat+"/models", map[string]any{"sourceId": "s-1", "definition": map[string]any{"name": "m"}})
	want("model without queryName", status, http.StatusCreated)

	status, m = do(http.MethodPut, cat+"/models/"+id, map[string]any{"sourceId": "s-1", "definition": map[string]any{"name": "m", "queryName": "q", "contextWindow": 5}})
	want("model PUT", status, http.StatusOK)
	def, _ := m["definition"].(map[string]any)
	want("PUT read back", def["contextWindow"], float64(5))

	_, item := do(http.MethodGet, cat+"/items/"+id, nil)
	want("item kind", item["kind"], "model")
	want("models?q=Q", total(cat+"/models?q=Q"), float64(1))
	want("items?sourceId", total(cat+"/items?sourceId=s-1&kind=model"), float64(2))

	knowledge := map[string]any{"sourceId": "s-1", "definition": map[string]any{"name": "k", "type": "text", "content": "c"}}
	status, k := do(http.MethodPost, cat+"/knowledge", knowledge)
	want("knowledge POST", status, http.StatusCreated)

	kID, _ := k["id"].(string)

	status, e := do(http.MethodPost, cat+"/knowledge", map[string]any{"sourceId": "s-2", "definition": map[string]any{"name": "K", "type": "text", "content": "x"}})
	want("taken name", status, http.StatusConflict)
	want("taken name code", e["code"], "knowledge.already-exists")

	status, e = do(http.MethodPost, cat+"/knowledge", map[string]any{"sourceId": "s-1", "definition": map[string]any{"name": "k2"}})
	want("knowledge without type", status, http.StatusBadRequest)
	want("knowledge without type code", e["code"], "knowledge.definition.shape")
	want("knowledge?type=text", total(cat+"/knowledge?type=text"), float64(1))
	want("knowledge?type=markdown", total(cat+"/knowledge?type=markdown"), float64(0))

	status, _ = do(http.MethodDelete, cat+"/models/"+kID, nil)
	want("model DELETE of a knowledge id", status, http.StatusNotFound)

	status, _ = do(http.MethodDelete, cat+"/items/"+id, nil)
	want("item DELETE", status, http.StatusNoContent)

	for _, url := range []string{cat + "/models/" + id, cat + "/items/" + id} {
		status, _ = do(http.MethodGet, url, nil)
		want("GET after delete", status, http.StatusNotFound)
	}

	status, _ = do(http.MethodPut, cat+"/models/"+id, model)
	want("PUT after delete", status, http.StatusNotFound)

	status, _ = do(http.MethodDelete, cat+"/models/"+id, nil)
	want("DELETE again", status, http.StatusNotFound)

	status, _ = do(http.MethodDelete, cat+"/knowledge/"+kID, nil)
	want("knowledge DELETE", status, http.StatusNoContent)

	status, _ = do(http.MethodGet, cat+"/knowledge/"+kID, nil)
	want("knowledge after delete", status, http.StatusNotFound)
}
