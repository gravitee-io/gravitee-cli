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
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// TestAgentModelRulesFollowTheSlug pins the answers recorded live in a live
// probe: model slugs, the per-source queryName rules of POST and PUT,
// add-models, the template import candidates and imports (an unknown
// candidate counted as skipped), and the source delete cascading its models.
func TestAgentModelRulesFollowTheSlug(t *testing.T) { //nolint:funlen,cyclop // one scenario, step by step
	s := New(t)
	cat := s.URL + "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim/catalog"

	do := func(method, path string, body any) (int, map[string]any) {
		t.Helper()

		b, _ := json.Marshal(body)
		if body == nil {
			b = nil
		}

		req, _ := http.NewRequest(method, cat+path, bytes.NewReader(b)) //nolint:noctx // local test server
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

	join := func(v ...any) string { return strings.TrimSpace(fmt.Sprintln(v...)) }

	want := func(what string, got, wantV any) {
		t.Helper()

		if fmt.Sprint(got) != fmt.Sprint(wantV) {
			t.Fatalf("%s = %v, want %v", what, got, wantV)
		}
	}

	source := func(kind, name string) string {
		t.Helper()

		status, m := do(http.MethodPost, "/sources", map[string]any{"sourceKind": kind, "definition": map[string]any{"type": "llm-provider", "name": name}})
		want(name+" create", status, http.StatusCreated)

		return sOf(m["id"])
	}

	model := func(sid, q string) map[string]any {
		return map[string]any{"sourceId": sid, "definition": map[string]any{"name": q, "queryName": q, "provider": "custom"}}
	}

	a, b := source("llm.provider.custom", "SrcA"), source("llm.provider.custom", "srcb")
	_, src := do(http.MethodGet, "/sources/"+a, nil)
	want("source slug", agentDef(src, "slug"), "srca")

	status, m1 := do(http.MethodPost, "/models", model(a, "Gpt.1"))
	want("model POST", status, http.StatusCreated)
	want("model slug", m1["slug"], "srca.gpt-1")

	for _, c := range []struct {
		body       map[string]any
		status     int
		code, http any
	}{
		{model(a, "Gpt.1"), http.StatusConflict, "model.query_name_taken", nil},
		{model(a, "gpt.1"), http.StatusConflict, "model.slug_taken", nil},
		{model(b, "Gpt.1"), http.StatusCreated, nil, nil},
		{model("unheld-1", "x"), http.StatusCreated, nil, nil},
		{model("unheld-2", "X"), http.StatusInternalServerError, nil, float64(500)},
	} {
		got, e := do(http.MethodPost, "/models", c.body)
		want(fmt.Sprint(c.body), got, c.status)
		want("code", e["code"], c.code)
		want("http_status", e["http_status"], c.http)
	}

	id := sOf(m1["id"])

	_, m2 := do(http.MethodPost, "/models", model(a, "q2"))
	status, e := do(http.MethodPut, "/models/"+sOf(m2["id"]), model(a, "Gpt.1"))
	want("PUT taken", status, http.StatusConflict)
	want("PUT taken code", e["code"], "model.query_name_taken")

	status, put := do(http.MethodPut, "/models/"+sOf(m2["id"]), model(a, "GPT.1"))
	want("PUT other case", status, http.StatusOK)
	want("PUT keeps the slug", put["slug"], "srca.q2")

	status, e = do(http.MethodPut, "/models/"+id, model(b, "Gpt.1"))
	want("PUT move onto a holder", status, http.StatusConflict)
	want("code", e["code"], "model.query_name_taken")

	status, moved := do(http.MethodPut, "/models/"+id, model(b, "other"))
	want("PUT move", status, http.StatusOK)
	want("moved slug", moved["slug"], "srcb.other")

	// add-models
	status, e = do(http.MethodPost, "/sources/"+a+"/models", map[string]any{"models": []any{}})
	want("add empty", join(status, e["code"]), "400 model.input.invalid")

	many := []any{}
	for i := range 101 {
		many = append(many, map[string]any{"name": "m", "queryName": fmt.Sprint("m", i)})
	}

	status, e = do(http.MethodPost, "/sources/"+a+"/models", map[string]any{"models": many})
	want("add 101", join(status, e["code"]), "400 model.input.too_many")

	status, e = do(http.MethodPost, "/sources/"+a+"/models", map[string]any{"models": []any{"x"}})
	want("add non-object", join(status, e["http_status"]), "400 400")

	body := map[string]any{"models": []any{
		map[string]any{"name": "n"}, map[string]any{"queryName": "k1"}, map[string]any{"queryName": "k1"}, map[string]any{"queryName": "q2"},
	}}
	status, added := do(http.MethodPost, "/sources/"+a+"/models", body)
	want("add", status, http.StatusOK)
	want("created", len(lOf(added["created"])), 1)

	errs, _ := added["errors"].([]any)
	codes := []any{}

	for _, x := range errs {
		codes = append(codes, mOf(x)["code"])
	}

	want("errors", codes, []any{"model.query_name.required", "model.query_name_taken", "model.query_name_taken"})

	status, _ = do(http.MethodPost, "/sources/unheld-1/models", body)
	want("add to an unheld source", status, http.StatusNotFound)

	_, mcp := do(http.MethodPost, "/sources", map[string]any{"sourceKind": "mcp.server", "definition": map[string]any{"type": "mcp-gateway", "name": "m"}})
	status, e = do(http.MethodPost, "/sources/"+sOf(mcp["id"])+"/models", body)
	want("add to mcp", join(status, e["code"]), "400 source.not_custom")

	// template imports
	tmpl := source("llm.provider.openai", "oai")

	status, cands := do(http.MethodPost, "/sources/"+tmpl+"/import-candidates", map[string]any{})
	want("candidates", join(status, len(lOf(cands["data"]))), join(200, len(AgentTemplateCandidates)))

	status, imp := do(http.MethodPost, "/sources/"+tmpl+"/imports/models", map[string]any{"candidateIds": []any{AgentTemplateCandidates[0], "nope"}})
	want("import", join(status, imp["imported"], imp["skipped"]), "200 1 1")

	_, cands = do(http.MethodPost, "/sources/"+tmpl+"/import-candidates", map[string]any{})
	want("alreadyImported", mOf(lOf(cands["data"])[0])["alreadyImported"], true)

	_, imp = do(http.MethodPost, "/sources/"+tmpl+"/imports/models", map[string]any{"candidateIds": []any{AgentTemplateCandidates[0]}})
	want("import again", join(imp["imported"], imp["skipped"]), "0 1")

	status, e = do(http.MethodPost, "/sources/"+tmpl+"/imports/models", map[string]any{"candidateIds": []any{}})
	want("import none", join(status, e["code"]), "400 import.input.invalid")

	status, _ = do(http.MethodPost, "/sources/"+a+"/import-candidates", map[string]any{})
	want("candidates of a custom provider", status, http.StatusInternalServerError)

	// The source delete takes its models.
	status, _ = do(http.MethodDelete, "/sources/"+tmpl, nil)
	want("source delete", status, http.StatusNoContent)

	_, pg := do(http.MethodGet, "/models?sourceId="+tmpl, nil)
	want("models of the deleted source", mOf(pg["pagination"])["totalCount"], 0)

	status, _ = do(http.MethodPost, "/sources/"+tmpl+"/imports/models", map[string]any{"candidateIds": []any{"x"}})
	want("import into a deleted source", status, http.StatusNotFound)
}

func sOf(v any) string {
	s, _ := v.(string)

	return s
}

func lOf(v any) []any {
	l, _ := v.([]any)

	return l
}

func mOf(v any) map[string]any {
	m, _ := v.(map[string]any)

	return m
}
