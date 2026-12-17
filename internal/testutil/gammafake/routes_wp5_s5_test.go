// Copyright (C) 2015 The Gravitee team (http://gravitee.io)
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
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

// TestWP5SourcesSyncAndSkillsKeepTheLiveRules pins the rules the fake
// keeps for catalog sources, sync runs and skills (spikes SB-CAT-1,
// WP5-R1, WP5-R5).
func TestWP5SourcesSyncAndSkillsKeepTheLiveRules(t *testing.T) { //nolint:funlen // one scenario, step by step
	s := New(t)
	cat := s.URL + "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim/catalog"

	send := func(method, url, contentType string, body []byte) (int, map[string]any) {
		t.Helper()

		req, _ := http.NewRequest(method, url, bytes.NewReader(body)) //nolint:noctx // local test server
		req.Header.Set("Authorization", "Bearer "+DefaultToken)
		req.Header.Set("Content-Type", contentType)

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()

		var m map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&m)

		return resp.StatusCode, m
	}

	do := func(method, url string, body any) (int, map[string]any) {
		t.Helper()

		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}

		return send(method, url, "application/json", b)
	}

	want := func(what string, got, exp any) {
		t.Helper()

		if got != exp {
			t.Fatalf("%s: got %v, want %v", what, got, exp)
		}
	}

	total := func(url string) any {
		t.Helper()

		_, m := do(http.MethodGet, url, nil)
		pg, _ := m["pagination"].(map[string]any)

		return pg["totalCount"]
	}

	recorded, _ := total(cat + "/sources").(float64)

	for _, body := range []any{
		map[string]any{"sourceKind": "mcp.server", "definition": map[string]any{"name": "fake-no-type"}},
		map[string]any{"definition": map[string]any{"type": "manual", "name": "fake-no-kind"}},
	} {
		code, m := do(http.MethodPost, cat+"/sources", body)
		want("create without kind or type", code, http.StatusBadRequest)
		want("its code", m["code"], "source.input.invalid")
	}

	mcp := map[string]any{"sourceKind": "mcp.server", "definition": map[string]any{"type": "mcp-gateway", "name": "fake-src"}}
	status, src := do(http.MethodPost, cat+"/sources", mcp)
	want("source POST", status, http.StatusCreated)

	id, _ := src["id"].(string)

	status, again := do(http.MethodPost, cat+"/sources", mcp)
	want("same name again", status, http.StatusOK)
	want("same name answers that source", again["id"], id)
	want("list grows by one", total(cat+"/sources"), recorded+1)
	want("q ignores case", total(cat+"/sources?q=FAKE-SRC"), float64(1))

	status, e := do(http.MethodPost, cat+"/sources/"+id+"/_sync", nil)
	want("sync of an mcp.server source", status, http.StatusBadRequest)
	want("sync refusal code", e["code"], "source.not-agent-provider")

	agentSrc := map[string]any{"sourceKind": "agent.provider.google-agent", "definition": map[string]any{"type": "agent-provider", "name": "fake-gp", "providerId": "google-agent"}}
	_, ap := do(http.MethodPost, cat+"/sources", agentSrc)
	apID, _ := ap["id"].(string)

	want("sourceKind prefix", total(cat+"/sources?sourceKind=agent.provider.&q=fake"), float64(1))

	status, started := do(http.MethodPost, cat+"/sources/"+apID+"/_sync", nil)
	want("sync", status, http.StatusAccepted)

	runID, _ := started["runId"].(string)

	status, run := do(http.MethodGet, cat+"/sources/"+apID+"/sync-runs/"+runID, nil)
	want("run read", status, http.StatusOK)
	want("run outcome", run["outcome"], "FAILED")
	want("no status key", run["status"], nil)
	want("runs of the source", total(cat+"/sources/"+apID+"/sync-runs"), float64(1))

	for _, sid := range []string{id, apID} {
		status, _ = do(http.MethodDelete, cat+"/sources/"+sid, nil)
		want("source DELETE", status, http.StatusNoContent)

		status, _ = do(http.MethodGet, cat+"/sources/"+sid, nil)
		want("source GET after delete", status, http.StatusNotFound)

		status, _ = do(http.MethodDelete, cat+"/sources/"+sid, nil)
		want("source DELETE again", status, http.StatusNotFound)
	}

	ct, payload := SkillUpload("fake-skill", "synthetic", "Do it.")
	status, sk := send(http.MethodPost, cat+"/skills", ct, payload)
	want("skill upload", status, http.StatusCreated)

	skID, _ := sk["id"].(string)
	def, _ := sk["definition"].(map[string]any)
	want("skill name from SKILL.md", def["name"], "fake-skill")
	want("skill content", def["content"], "Do it.")

	status, _ = send(http.MethodPost, cat+"/skills", ct, payload)
	want("same skill name", status, http.StatusInternalServerError)

	status, _ = send(http.MethodPost, cat+"/skills", "application/json", []byte(`{}`))
	want("upload that is no package", status, http.StatusBadRequest)

	_, item := do(http.MethodGet, cat+"/items/"+skID, nil)
	want("item kind", item["kind"], "skill")
	want("skills?q", total(cat+"/skills?q=FAKE"), float64(1))

	status, _ = do(http.MethodGet, cat+"/skills/unknown", nil)
	want("unknown skill", status, http.StatusNotFound)

	status, _ = do(http.MethodDelete, cat+"/skills/unknown", nil)
	want("unknown skill DELETE", status, http.StatusNotFound)

	status, _ = do(http.MethodDelete, cat+"/skills/"+skID, nil)
	want("skill DELETE", status, http.StatusNoContent)

	status, _ = do(http.MethodGet, cat+"/skills/"+skID, nil)
	want("skill after delete", status, http.StatusNotFound)
}
