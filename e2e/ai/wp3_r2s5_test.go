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
	"strings"
	"testing"

	"gravitee.io/gctl/internal/testutil/mcpfake"
)

// Completion r2s5 (spike WP3-R2S5-1): a workflow tool with sourceAuth, end
// to end. AIM stores a sourceAuth whose sourceRef or auth profile is unknown
// and refuses it only at publish; it slugs and prefixes ANY given entityId;
// a studio copies the auth profile's secret, in clear, into the workflow
// endpoint's stepAuth, and set-upstream-auth on another server must leave it.

// wp3RawWorkflow reads a workflow tool raw.
func wp3RawWorkflow(t *testing.T, id string) map[string]any {
	t.Helper()

	return rawObject(t, gammaBase+"/modules/aim/workflow-tools/"+url.PathEscape(id))
}

// m12Arazzo is the run's Arazzo document over the source API, its source
// named ref.
func m12Arazzo(name, apiID, ref string) map[string]any {
	return map[string]any{
		"arazzo": "1.1.0", "info": map[string]any{"title": name, "version": "0.1.0"},
		"sourceDescriptions": []any{map[string]any{"name": ref, "url": "apim://api/" + apiID, "type": "openapi"}},
		"workflows": []any{map[string]any{"workflowId": "wf", "summary": "get a thing",
			"inputs": map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}}},
			"steps": []any{map[string]any{"stepId": "s1", "operationId": "$sourceDescriptions." + ref + ".getThing",
				"parameters":      []any{map[string]any{"name": "id", "in": "path", "value": "$inputs.id"}},
				"successCriteria": []any{map[string]any{"condition": "$statusCode == 200"}}}}}},
	}
}

func TestM3b12_WorkflowToolSourceAuth(t *testing.T) {
	requireWrite(t)

	p := runPrefix()
	aim := gammaBase + "/modules/aim"
	apiID := m3b5SourceAPI(t)
	secret := secretValue(t)

	ap := wp3StdinOK(t, "M3b.12", secret, "auth-profile", "create", "--name", p+"wfap", "--strategy", "BEARER", "--secret-stdin")
	apID := wp3Str(ap, "id")

	if apID == "" {
		t.Fatal("auth profile create: no id")
	}

	apGone := false
	wp3Cleanup(t, aim+"/auth-profiles/"+url.PathEscape(apID), &apGone)

	draft, _ := json.Marshal(m12Arazzo(p+"wfsa", apiID, "src"))
	entry := func(ref, profile string) map[string]any {
		return map[string]any{"sourceRef": ref, "apiEntityId": apiID, "authProfileId": profile}
	}
	body := func(name string, sa ...any) map[string]any {
		return map[string]any{"name": name, "draftArazzo": string(draft), "sourceAuth": sa}
	}

	// Refused before any write; AIM would store the first two (201) and
	// refuse them only at publish.
	wp3Refused(t, "M3b.12", 2, "workflow-tool", "create", "-f", wp3File(t, "r1.json", body(p+"wfr1", entry("nosuch", apID))))
	wp3Refused(t, "M3b.12", 2, "workflow-tool", "create", "-f", wp3File(t, "r2.json", body(p+"wfr2", entry("src", wp3MissingID))))
	wp3Refused(t, "M3b.12", 2, "workflow-tool", "create", "-f", wp3File(t, "r3.json", body(p+"wfr3", entry("src", "not-a-uuid"))))
	wp3Refused(t, "M3b.12", 2, "workflow-tool", "create", "-f", wp3File(t, "r4.json", body(p+"wfr4", map[string]any{"sourceRef": "src", "authProfileId": apID})))

	// Create with sourceAuth, a description and an entityId given in the
	// form a get shows: AIM stores it once prefixed, the CLI reads all back.
	doc := body(p+"wfsa", entry("src", apID))
	doc["description"] = "dr-e2e workflow tool with sourceAuth"
	doc["entityId"] = "workflow-tool." + p + "wfsa-x"
	file := wp3File(t, "wfsa.json", doc)

	plan := wp3OK(t, "M3b.12", "workflow-tool", "create", "-f", file, "--dry-run")
	if notes := wp3Notes(plan); !strings.Contains(notes, "auth profile "+apID) || !strings.Contains(notes, "entityId: workflow-tool."+p+"wfsa-x") {
		t.Fatalf("create plan notes: %s", notes)
	}

	created := wp3OK(t, "M3b.12", "workflow-tool", "create", "-f", file)
	id := wp3Str(created, "id")

	if id == "" || created["entityId"] != "workflow-tool."+p+"wfsa-x" {
		t.Fatalf("create: entityId %v", created["entityId"])
	}

	wfGone := false
	wp3Cleanup(t, aim+"/workflow-tools/"+url.PathEscape(id), &wfGone)

	raw := wp3RawWorkflow(t, id)
	if sa, _ := raw["sourceAuth"].([]any); len(sa) != 1 || !strings.Contains(mustJSON(sa), apID) || raw["entityId"] != "workflow-tool."+p+"wfsa-x" {
		t.Fatalf("raw: entityId %v, sourceAuth entries %d", raw["entityId"], len(sa))
	}

	wp3Refused(t, "M3b.12", 6, "workflow-tool", "create", "-f", file)

	m12Update(t, id, apiID)
	m12PublishAndServe(t, id, apID, secret)

	wp3Confirm(t, "M3b.12", "workflow-tool", "delete", id)
	wp3Gone(t, aim+"/workflow-tools/"+url.PathEscape(id))

	wfGone = true

	wp3Confirm(t, "M3b.12", "auth-profile", "delete", apID)
	wp3Gone(t, aim+"/auth-profiles/"+url.PathEscape(apID))

	apGone = true
}

// m12Update: a get, edited and sent back, sends only the edit (the
// entityId is not prefixed again); an entityId in get form moves it once; a
// draft that drops the source the sourceAuth names is refused.
func m12Update(t *testing.T, id, apiID string) {
	t.Helper()

	p := runPrefix()

	got := wp3OK(t, "M3b.12", "workflow-tool", "get", id)
	for _, k := range []string{"status", "createdAt", "updatedAt", "id", "publishedMcpToolId"} {
		delete(got, k)
	}

	got["description"] = "dr-e2e edited from a get"
	edited := wp3File(t, "edited.json", got)

	_, mark := wp3Writes(t, 0)

	if out := wp3OK(t, "M3b.12", "workflow-tool", "update", id, "-f", edited); out["status"] != "updated" || out["entityId"] != "workflow-tool."+p+"wfsa-x" {
		t.Fatalf("update from a get: %v %v", out["status"], out["entityId"])
	}

	if n, _ := wp3Writes(t, mark); n != 1 {
		t.Fatalf("update from a get forwarded %d writes, want the one PUT", n)
	}

	if raw := wp3RawWorkflow(t, id); raw["entityId"] != "workflow-tool."+p+"wfsa-x" || raw["description"] != "dr-e2e edited from a get" {
		t.Fatalf("raw after the update from a get: entityId %v", raw["entityId"])
	}

	wp3Idempotent(t, "M3b.12", "workflow-tool", "update", id, "-f", edited)

	move := wp3File(t, "move.json", map[string]any{"entityId": "workflow-tool." + p + "wfsa-y"})
	if out := wp3OK(t, "M3b.12", "workflow-tool", "update", id, "-f", move); out["entityId"] != "workflow-tool."+p+"wfsa-y" {
		t.Fatalf("entityId update: %v", out["entityId"])
	}

	if raw := wp3RawWorkflow(t, id); raw["entityId"] != "workflow-tool."+p+"wfsa-y" {
		t.Fatalf("raw entityId %v", raw["entityId"])
	}

	wp3Idempotent(t, "M3b.12", "workflow-tool", "update", id, "-f", move)

	renamed, _ := json.Marshal(m12Arazzo(p+"wfsa", apiID, "renamed"))
	wp3Refused(t, "M3b.12", 2, "workflow-tool", "update", id, "--arazzo-file", wp3File(t, "renamed.json", json.RawMessage(renamed)))
}

// m12PublishAndServe: publish (the plan names the studio credential copy),
// a studio over the tool and a catalog MCP server: the raw studio holds the
// copied secret in stepAuth, gctl never prints it, set-upstream-auth on the
// MCP server keeps it (read-back), and the workflow source is not a server.
func m12PublishAndServe(t *testing.T, id, apID, secret string) {
	t.Helper()

	p := runPrefix()
	aim := gammaBase + "/modules/aim"

	if plan := wp3OK(t, "M3b.12", "workflow-tool", "publish", id, "--dry-run"); !strings.Contains(wp3Notes(plan), "until it is saved again") {
		t.Fatalf("publish plan: %s", wp3Notes(plan))
	}

	item := wp3Str(wp3OK(t, "M3b.12", "workflow-tool", "publish", id), "publishedMcpToolId")
	if item == "" {
		t.Fatal("publish: no catalog tool")
	}

	itm := rawObject(t, aim+"/catalog/items/"+url.PathEscape(item))
	sid, ids := m11Server(t, p+"wfsrv", mcpfake.Options{Tools: 1})

	st := wp3OK(t, "M3b.12", "mcp-studio", "create", "--name", p+"wfsast", "--context-path", "/"+p+"wfsast", "--tool", item, "--tool", ids["tools"][0])
	stID := wp3Str(st, "id")

	stGone := false
	wp3Cleanup(t, aim+"/mcp-proxies/"+url.PathEscape(stID), &stGone)

	if _, b := rawGet(t, aim+"/mcp-proxies/"+url.PathEscape(stID)); !strings.Contains(string(b), secret) {
		t.Fatal("the studio does not hold the copied auth profile secret (WP3-R2S5-1 changed?)")
	}

	if r := wp3Run(t, "M3b.12", "mcp-proxy", "get", stID); r.Code != 0 || strings.Contains(r.Stdout+r.Stderr, secret) {
		t.Fatalf("mcp-proxy get: exit %d or the copied secret printed", r.Code)
	}

	file := wp3File(t, "bearer.json", map[string]any{"type": "bearer", "token": wp3Synthetic("wfsa")})
	out := wp3Confirm(t, "M3b.12", "mcp-studio", "set-upstream-auth", stID, "--server", sid, "-f", file, "--no-deploy")

	if out["otherEndpointsKept"] != float64(1) {
		t.Fatalf("set-upstream-auth: otherEndpointsKept %v", out["otherEndpointsKept"])
	}

	if _, b := rawGet(t, aim+"/mcp-proxies/"+url.PathEscape(stID)); !strings.Contains(string(b), secret) {
		t.Fatal("set-upstream-auth on the MCP server dropped the workflow endpoint's credential")
	}

	r := wp3Run(t, "M3b.12", "mcp-studio", "set-upstream-auth", stID, "--server", wp3Str(itm, "sourceId"), "-f", file, "--dry-run")
	if r.Code != 2 || !strings.Contains(r.Stderr, "workflow-tool update") {
		t.Fatalf("set-upstream-auth on the workflow source: exit %d", r.Code)
	}

	wp3Confirm(t, "M3b.12", "mcp-proxy", "delete", stID)

	stGone = true

	if status, _ := rawGet(t, aim+"/auth-profiles/"+url.PathEscape(apID)); status != http.StatusOK {
		t.Fatalf("auth profile read: %d", status)
	}
}
