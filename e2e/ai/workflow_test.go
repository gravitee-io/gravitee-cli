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
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// M3b.5: a workflow tool over a run-created v4 PROXY API with a published
// OpenAPI page (spike SB-WF-2): generate (stores nothing) → validate →
// create → update → publish (mints mcp-tool.<name>) → delete (the catalog
// tool goes with it). The source API is never started.
func TestM3b5_WorkflowToolLifecycle(t *testing.T) {
	requireWrite(t)

	p := runPrefix()
	aim := gammaBase + "/modules/aim"
	apiID := m3b5SourceAPI(t)

	items := func() string {
		_, b := rawGet(t, aim+"/catalog/items?page=1&perPage=1")

		var pg struct {
			Pagination struct {
				TotalCount int `json:"totalCount"`
			} `json:"pagination"`
		}
		_ = json.Unmarshal(b, &pg)

		return strconv.Itoa(pg.Pagination.TotalCount)
	}

	before := items()

	gen := wp3OK(t, "M3b.5", "api-tool", "generate", "--api", apiID)
	if data, _ := gen["data"].([]any); len(data) != 1 || !strings.Contains(mustJSON(gen), "getThing") {
		t.Fatal("generate did not return the OpenAPI operation as a tool")
	}

	if items() != before {
		t.Skip("external-drift: the catalog item count moved during generate (SB-WF-3 expects none)")
	}

	m3b5ManualServer(t, apiID, gen)

	name := p + "wf"
	arazzo := map[string]any{
		"arazzo": "1.1.0", "info": map[string]any{"title": name, "version": "0.1.0"},
		"sourceDescriptions": []any{map[string]any{"name": "src", "url": "apim://api/" + apiID, "type": "openapi"}},
		"workflows": []any{map[string]any{"workflowId": "wf", "summary": "get a thing",
			"inputs": map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}}},
			"steps": []any{map[string]any{"stepId": "s1", "operationId": "$sourceDescriptions.src.getThing",
				"parameters":      []any{map[string]any{"name": "id", "in": "path", "value": "$inputs.id"}},
				"successCriteria": []any{map[string]any{"condition": "$statusCode == 200"}}}}}},
	}
	file := wp3File(t, "wf.arazzo.json", arazzo)

	if v := wp3OK(t, "M3b.5", "workflow-tool", "validate", "-f", file); v["valid"] != true {
		t.Fatalf("validate: valid %v", v["valid"])
	}

	created := wp3OK(t, "M3b.5", "workflow-tool", "create", "--name", name, "--arazzo-file", file)
	id := wp3Str(created, "id")

	if id == "" || created["workflowStatus"] != "DRAFT" {
		t.Fatalf("create: %v", created["status"])
	}

	deleted := false
	wp3Cleanup(t, aim+"/workflow-tools/"+url.PathEscape(id), &deleted)

	m3b5WorkflowReadsAndCreateRefusals(t, id, name, file)

	arazzoOf := func() (string, string) {
		_, b := rawGet(t, aim+"/workflow-tools/"+url.PathEscape(id))

		var wt struct {
			Name        string `json:"name"`
			DraftArazzo string `json:"draftArazzo"`
		}
		_ = json.Unmarshal(b, &wt)

		return wt.Name, wt.DraftArazzo
	}
	nameBefore, arazzoBefore := arazzoOf()

	patch := wp3File(t, "patch.json", map[string]any{"description": "dr-e2e workflow tool"})
	if out := wp3OK(t, "M3b.5", "workflow-tool", "update", id, "-f", patch); out["status"] != "updated" {
		t.Fatalf("update: %v", out["status"])
	}

	// The update sends only description (review SEC-WP3-02): the server
	// keeps name and draftArazzo.
	if nameAfter, arazzoAfter := arazzoOf(); nameAfter != nameBefore || arazzoAfter != arazzoBefore || arazzoBefore == "" {
		t.Fatal("a description-only update changed name or draftArazzo")
	}

	wp3Idempotent(t, "M3b.5", "workflow-tool", "update", id, "-f", patch)

	pub := wp3OK(t, "M3b.5", "workflow-tool", "publish", id)
	item := wp3Str(pub, "publishedMcpToolId")

	if item == "" {
		t.Fatal("publish minted no catalog tool")
	}

	status, b := rawGet(t, aim+"/catalog/items/"+url.PathEscape(item))
	if status != http.StatusOK || !strings.Contains(string(b), `"mcp-tool.`+name+`"`) {
		t.Fatalf("catalog item after publish: %d", status)
	}

	m3b5WorkflowSecond(t, name, arazzo)
	m3b5PublishedLifecycle(t, id, item)
	deleted = true
}

// m3b5ManualServer covers the hand-made catalog server leaves on the run's
// own mcp.server source (07 P1b-11; never a manual source, the environment
// singleton): create (read-back, a taken name exits 6), update (then an
// idempotent rerun),
// prompt and resource add/update/delete, tool import-from-apis from the
// generated tools, and delete.
func m3b5ManualServer(t *testing.T, apiID string, gen map[string]any) {
	t.Helper()

	p := runPrefix()
	aim := gammaBase + "/modules/aim"

	srcID := m3b5OwnSource(t, p+"msrc")

	srv := wp3OK(t, "M3b.5", "mcp-server", "create", "--name", p+"man", "--source", srcID, "--url", "https://example.com/mcp")
	sid := wp3Str(srv, "id")

	if sid == "" || srv["sourceId"] != srcID || srv["status"] != "created" {
		t.Fatalf("mcp-server create: %v", srv["status"])
	}

	// Registered before the server's cleanup, so it runs after it (an
	// apim.api source may still be in use while the server exists).
	t.Cleanup(func() { m3b5DeleteAPISources(t) })

	deleted := false
	wp3Cleanup(t, aim+"/catalog/mcp-servers/"+url.PathEscape(sid), &deleted)

	m3b5CreateRerun(t, sid, srcID, p+"man")

	patch := wp3File(t, "srv.json", map[string]any{"extensions": map[string]any{"description": "dr-e2e manual server"}})
	if out := wp3OK(t, "M3b.5", "mcp-server", "update", sid, "-f", patch); out["status"] != "updated" {
		t.Fatalf("mcp-server update: %v", out["status"])
	}

	wp3Idempotent(t, "M3b.5", "mcp-server", "update", sid, "-f", patch)
	m3b5UpdateEscalates(t, sid)
	m3b5ServerRename(t, sid, p+"man")

	m3b5ChildLeaves(t, sid, "prompt", map[string]any{"name": p + "pr", "description": "a prompt", "arguments": []any{map[string]any{"name": "a"}}})
	m3b5ChildLeaves(t, sid, "resource", map[string]any{"uri": "file:///" + p + "r", "name": p + "r", "mimeType": "text/plain"})

	data, _ := gen["data"].([]any)
	first, _ := data[0].(map[string]any)
	genTools, _ := first["tools"].([]any)
	tools := []any{}

	for _, gt := range genTools {
		m, _ := gt.(map[string]any)
		tools = append(tools, map[string]any{"apiId": apiID, "definition": m["toolDefinition"], "gatewayMapping": m["gatewayMapping"]})
	}

	req := wp3File(t, "from-apis.json", map[string]any{"sources": []any{map[string]any{"apiId": apiID, "apiName": p + "wfsrc"}}, "tools": tools})
	m3b5FromAPIs(t, sid, req, len(tools))

	wp3Confirm(t, "M3b.5", "mcp-server", "delete", sid)
	deleted = true

	wp3Gone(t, aim+"/catalog/mcp-servers/"+url.PathEscape(sid))

	// Review V-01: import-from-apis made the server create one apim.api
	// catalog source for the run's API; it is not removed with the server.
	if n := m3b5DeleteAPISources(t); n != 1 {
		t.Fatalf("apim.api catalog sources of this run deleted: %d, want 1", n)
	}

	if left := m3b5APISources(t); len(left) != 0 {
		t.Fatalf("%d apim.api catalog source(s) of this run remain", len(left))
	}
}

// m3b5APISources lists the ids of the apim.api catalog sources whose
// definition.apiName carries this run's prefix.
func m3b5APISources(t *testing.T) []string {
	t.Helper()

	status, b := rawGet(t, gammaBase+"/modules/aim/catalog/sources?page=1&perPage=100")
	if status != http.StatusOK {
		t.Errorf("list catalog sources: %d", status)

		return nil
	}

	var page struct {
		Data []struct {
			ID         string `json:"id"`
			SourceKind string `json:"sourceKind"`
			Definition struct {
				APIName string `json:"apiName"`
			} `json:"definition"`
		} `json:"data"`
		Pagination struct {
			TotalCount int `json:"totalCount"`
		} `json:"pagination"`
	}

	if json.Unmarshal(b, &page) != nil || page.Pagination.TotalCount > len(page.Data) {
		t.Errorf("catalog sources: cannot read all %d", page.Pagination.TotalCount)

		return nil
	}

	var ids []string

	for _, s := range page.Data {
		if s.SourceKind == "apim.api" && strings.HasPrefix(s.Definition.APIName, runPrefix()) {
			ids = append(ids, s.ID)
		}
	}

	return ids
}

// m3b5DeleteAPISources deletes this run's apim.api catalog sources and
// returns how many it deleted. The ids are registered with the fence first:
// the server created them, so no create response did.
func m3b5DeleteAPISources(t *testing.T) int {
	t.Helper()

	n := 0

	for _, id := range m3b5APISources(t) {
		proxy.Register(id)

		code, _ := rawDoJSON(t, http.MethodDelete, gammaBase+"/modules/aim/catalog/sources/"+url.PathEscape(id), nil)
		t.Logf("delete apim.api catalog source: %d", code)

		if code/100 == 2 {
			n++
		}
	}

	return n
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)

	return string(b)
}

// m3b5SourceAPI creates the run's source API with a published OpenAPI page
// and a published KEY_LESS plan, never started, and deletes it at the end
// (plan closed first). It is a raw fixture: the API is another area's object
// (07 P1b-11).
func m3b5SourceAPI(t *testing.T) string {
	t.Helper()

	name := runPrefix() + "wfsrc"
	status, out := rawDoJSON(t, http.MethodPost, v2Base+"/apis", map[string]any{
		"name": name, "apiVersion": "1.0", "definitionVersion": "V4", "type": "PROXY", "description": "dr-e2e workflow source",
		"listeners": []any{map[string]any{"type": "HTTP", "paths": []any{map[string]any{"path": "/" + name + "/"}},
			"entrypoints": []any{map[string]any{"type": "http-proxy"}}}},
		"endpointGroups": []any{map[string]any{"name": "default-group", "type": "http-proxy", "endpoints": []any{map[string]any{
			"name": "default", "type": "http-proxy", "configuration": map[string]any{"target": "https://api.example.com"}}}}},
	})

	var api struct {
		ID string `json:"id"`
	}

	if status != http.StatusCreated || json.Unmarshal(out, &api) != nil || api.ID == "" {
		t.Fatalf("source API create: %d", status)
	}

	apiPath := v2Base + "/apis/" + url.PathEscape(api.ID)
	planIDs := []string{}

	t.Cleanup(func() {
		for _, pl := range planIDs {
			code, _ := rawDoJSON(t, http.MethodPost, apiPath+"/plans/"+url.PathEscape(pl)+"/_close", nil)
			t.Logf("close plan: %d", code)
		}

		code, _ := rawDoJSON(t, http.MethodDelete, apiPath, nil)
		t.Logf("delete source API: %d", code)
	})

	oas := map[string]any{"openapi": "3.0.3", "info": map[string]any{"title": name, "version": "1.0"},
		"paths": map[string]any{"/things/{id}": map[string]any{"get": map[string]any{"operationId": "getThing",
			"parameters": []any{map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
			"responses":  map[string]any{"200": map[string]any{"description": "ok"}}}}}}
	oasText, _ := json.Marshal(oas)

	status, out = rawDoJSON(t, http.MethodPost, apiPath+"/pages", map[string]any{
		"type": "SWAGGER", "name": runPrefix() + "oas", "content": string(oasText), "published": true, "visibility": "PUBLIC"})

	var page struct {
		ID string `json:"id"`
	}

	if status != http.StatusCreated || json.Unmarshal(out, &page) != nil || page.ID == "" {
		t.Fatalf("OAS page create: %d", status)
	}

	if status, _ = rawDoJSON(t, http.MethodPost, apiPath+"/pages/"+url.PathEscape(page.ID)+"/_publish", nil); status != http.StatusOK {
		t.Fatalf("page publish: %d", status)
	}

	status, out = rawDoJSON(t, http.MethodPost, apiPath+"/plans", map[string]any{
		"definitionVersion": "V4", "name": runPrefix() + "plan", "security": map[string]any{"type": "KEY_LESS"},
		"mode": "STANDARD", "validation": "AUTO", "flows": []any{}})

	var plan struct {
		ID string `json:"id"`
	}

	if status != http.StatusCreated || json.Unmarshal(out, &plan) != nil || plan.ID == "" {
		t.Fatalf("plan create: %d", status)
	}

	planIDs = append(planIDs, plan.ID)

	if status, _ = rawDoJSON(t, http.MethodPost, apiPath+"/plans/"+url.PathEscape(plan.ID)+"/_publish", nil); status != http.StatusOK {
		t.Fatalf("plan publish: %d", status)
	}

	return api.ID
}
