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
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"gravitee.io/gctl/internal/testutil/mcpfake"
)

// Live tests of catalog skill get/list/delete on a
// run-owned skill, source discover against an in-test MCP upstream, source
// sync of a run-owned agent-provider source that fails before any outbound
// call, and the source create/get/list/delete reruns.

// agentStackHost is the host name the stack's containers use to reach this
// machine, where the in-test upstreams listen (E2E_STACK_HOST_ALIAS; the
// Docker Desktop name by default, as mcp's M3b.7).
func agentStackHost() string {
	if h := os.Getenv("E2E_STACK_HOST_ALIAS"); h != "" {
		return h
	}

	return "host.docker.internal"
}

// K5b.9: a run-owned skill, uploaded raw (multipart; gctl ships no upload)
// through the fence, which reads its name from the package's SKILL.md →
// skill list (sandwich, --q) → skill get = raw → item get kind skill →
// delete without a token exit 2 (no write) → confirmed → raw 404 → delete
// again exit 5 (no write) → get exit 5.
func TestK5b9_SkillGetListDelete(t *testing.T) {
	requireWrite(t)

	p := runPrefix()
	cat := gammaBase + "/modules/aim/catalog/"
	name := p + "skill1"

	status, body := rawUploadSkill(t, agentSkillPackage(t, name, "synthetic e2e skill", "Answer with the word synthetic."))

	var created map[string]any
	_ = json.Unmarshal(body, &created)

	id := str(created, "id")
	if status != http.StatusCreated || id == "" || nested(created, "definition", "name") != name {
		t.Fatalf("skill upload: %d, own name %t", status, nested(created, "definition", "name") == name)
	}

	t.Cleanup(func() {
		if agentCode(t, "K5b.9", "catalog", "skill", "get", id) == 0 {
			_ = agentCode(t, "K5b.9", "catalog", "skill", "delete", id, "--confirm", agentToken(t, "catalog", "skill", "delete", id))
		}
	})

	sandwich(t, func() string { return strconv.Itoa(totalCount(t, cat+"skills?page=1&perPage=1")) }, func() string {
		data, _ := agentRun(t, "K5b.9", "catalog", "skill", "list", "--all")["data"].([]any)

		return strconv.Itoa(len(data))
	})

	found, _ := agentRun(t, "K5b.9", "catalog", "skill", "list", "--q", strings.ToUpper(name), "--all")["data"].([]any)
	if first, _ := firstOf(found); len(found) != 1 || str(first, "id") != id {
		t.Fatalf("skill list --q: %d hit(s)", len(found))
	}

	got := agentRun(t, "K5b.9", "catalog", "skill", "get", id)
	raw := rawJSON(t, cat+"skills/"+url.PathEscape(id))

	if str(got, "id") != id || nested(got, "definition", "name") != name || nested(got, "definition", "content") != nested(raw, "definition", "content") ||
		!strings.Contains(nested(got, "definition", "content"), "synthetic") {
		t.Fatal("skill get differs from the raw skill")
	}

	if item := agentRun(t, "K5b.9", "catalog", "item", "get", id); str(item, "kind") != "skill" {
		t.Fatalf("item get of the skill: kind %q", str(item, "kind"))
	}

	before := len(requestsOf(t))
	if code := agentCode(t, "K5b.9", "catalog", "skill", "delete", id); code != 2 || nonGET(t, before) != 0 {
		t.Fatalf("skill delete without a token: exit %d, %d non-GET", code, nonGET(t, before))
	}

	if del := agentConfirmed(t, "K5b.9", 0, "catalog", "skill", "delete", id); str(del, "status") != "deleted" {
		t.Fatalf("skill delete: %v", del["status"])
	}

	agentGone(t, cat+"skills/"+url.PathEscape(id))

	before = len(requestsOf(t))
	if code := agentCode(t, "K5b.9", "catalog", "skill", "delete", id, "--dry-run"); code != 5 || nonGET(t, before) != 0 {
		t.Fatalf("skill delete again: exit %d, %d non-GET", code, nonGET(t, before))
	}

	if code := agentCode(t, "K5b.9", "catalog", "skill", "get", id); code != 5 {
		t.Fatalf("skill get after the delete: exit %d", code)
	}
}

// K5b.10: source discover (W, T8, stores nothing) against an in-test MCP
// upstream that needs a header credential: the dry run contacts nothing, the
// confirmed call lists the upstream's 3 tools and 1 prompt, the source count
// is unchanged, the credential is never printed and no Gravitee token reaches
// the upstream; an unreachable endpoint exits 7 (400 discover.failed).
func TestK5b10_SourceDiscover(t *testing.T) {
	requireWrite(t)

	p := runPrefix()
	key := "dr-e2e-synthetic-" + runID + "-upkey"

	up := mcpfake.New(mcpfake.Options{Name: p + "disc", Tools: 3, Prompts: 1, RequireHeader: "X-Api-Key", RequireValue: key})
	defer up.Close()

	endpoint := strings.Replace(up.URL, "127.0.0.1", agentStackHost(), 1) + "/mcp"
	doc := agentFile(t, "discover.yaml", "endpoint: "+endpoint+"\ntransport: http\nauthHeaderName: X-Api-Key\nauthHeaderValue: "+key+"\n")
	sources := gammaBase + "/modules/aim/catalog/sources?page=1&perPage=1"
	count := totalCount(t, sources)

	before := len(requestsOf(t))
	if plan := agentRun(t, "K5b.10", "catalog", "source", "discover", "-f", doc, "--dry-run"); plan["kind"] != "Plan" || nonGET(t, before) != 0 || len(up.Methods()) != 0 {
		t.Fatalf("discover --dry-run: kind %v, %d non-GET, %d upstream call(s)", plan["kind"], nonGET(t, before), len(up.Methods()))
	}

	r := runCLI(t, "K5b.10", CLIOpts{}, "gctl", "ai", "catalog", "source", "discover", "-f", doc, "-o", "json")
	if r.Code != 0 {
		t.Fatalf("discover: exit %d", r.Code)
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	var got map[string]any
	_ = json.Unmarshal([]byte(r.Stdout), &got)

	tools, _ := got["tools"].([]any)
	prompts, _ := got["prompts"].([]any)

	if len(tools) != 3 || len(prompts) != 1 || nested(got, "serverInfo", "name") != p+"disc" || !slices.Contains(up.Methods(), "tools/list") {
		t.Fatalf("discover: %d tools, %d prompts, upstream %v", len(tools), len(prompts), up.Methods())
	}

	if strings.Contains(r.Stdout+r.Stderr, key) {
		t.Fatal("the upstream credential was printed")
	}

	for _, h := range up.AuthorizationHeaders() {
		if liveToken != "" && strings.Contains(h, liveToken) {
			t.Fatal("the Gravitee PAT reached the upstream")
		}
	}

	if after := totalCount(t, sources); after != count {
		t.Fatalf("discover stored something: %d sources before, %d after", count, after)
	}

	bad := agentFile(t, "bad.yaml", "endpoint: http://"+agentStackHost()+":1/mcp\ntransport: http\n")
	if code := agentCode(t, "K5b.10", "catalog", "source", "discover", "-f", bad); code != 7 {
		t.Fatalf("discover of an unreachable endpoint: exit %d, want 7", code)
	}
}

// K5b.11: a run-owned agent-provider source (google-agent) whose service
// account key names a token endpoint on this machine. The plugin refuses
// any token_uri but Google's before it calls anything, so the sync fails
// deterministically with NO outbound call (the in-test token endpoint
// counts zero hits; nothing reaches Google). source create (masked key: a
// rerun is "exists", 0 non-GET; another projectId exits 6, 0 non-GET) →
// source get / list --kind --q → sync --dry-run (0 non-GET) → sync --wait:
// status failed, runStatus FAILED = raw outcome → sync-run list --source /
// get → K5b.13 (a second run, the sync-run filters) → sync of an MCP source
// exit 2 (0 non-GET) → source delete without a token exit 2 → confirmed →
// raw 404 → again exit 5.
func TestK5b11_AgentProviderSourceSync(t *testing.T) { //nolint:cyclop,funlen // one live scenario, checked step by step
	requireWrite(t)

	p := runPrefix()
	cat := gammaBase + "/modules/aim/catalog/"

	var hits atomic.Int32

	tok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer tok.Close()

	srcFile := func(project string) string {
		return agentFile(t, "gp-"+project+".yaml", k5b11SourceDoc(t, p+"gsrc", project, strings.Replace(tok.URL, "127.0.0.1", agentStackHost(), 1)+"/token"))
	}

	doc := srcFile(p + "proj")
	src := agentRun(t, "K5b.11", "catalog", "source", "create", "-f", doc)
	id := str(src, "id")

	if str(src, "status") != "created" || id == "" || str(src, "name") != p+"gsrc" || str(src, "sourceKind") != "agent.provider.google-agent" {
		t.Fatalf("source create: status %q, own name %t; refusing to own it", str(src, "status"), str(src, "name") == p+"gsrc")
	}

	t.Cleanup(func() {
		if agentCode(t, "K5b.11", "catalog", "source", "get", id) == 0 {
			_ = agentCode(t, "K5b.11", "catalog", "source", "delete", id, "--confirm", agentToken(t, "catalog", "source", "delete", id))
		}
	})

	if again := agentUnchanged(t, "K5b.11", "catalog", "source", "create", "-f", doc); str(again, "status") != "exists" || str(again, "id") != id {
		t.Fatalf("source create rerun: status %q, same id %t", str(again, "status"), str(again, "id") == id)
	} else if fields, _ := again["unverifiedSecretFields"].([]any); len(fields) == 0 || !strings.Contains(fmt.Sprint(fields), "serviceAccountKey") {
		// The key is stored masked, so "exists" says it was not compared.
		t.Fatalf("source create rerun: unverifiedSecretFields %v, want the service account key path", fields)
	}

	before := len(requestsOf(t))
	if code := agentCode(t, "K5b.11", "catalog", "source", "create", "-f", srcFile(p+"other")); code != 6 || nonGET(t, before) != 0 {
		t.Fatalf("source create with another projectId: exit %d, %d non-GET", code, nonGET(t, before))
	}

	if got := agentRun(t, "K5b.11", "catalog", "source", "get", id); str(got, "sourceKind") != str(rawJSON(t, cat+"sources/"+url.PathEscape(id)), "sourceKind") ||
		!strings.Contains(nested(got, "definition", "configuration"), "********") {
		t.Fatal("source get differs from the raw source or shows the key")
	}

	listed, _ := agentRun(t, "K5b.11", "catalog", "source", "list", "--kind", "agent.provider.", "--q", strings.ToUpper(p+"gsrc"), "--all")["data"].([]any)
	if first, _ := firstOf(listed); len(listed) != 1 || str(first, "id") != id {
		t.Fatalf("source list --kind --q: %d hit(s)", len(listed))
	}

	before = len(requestsOf(t))
	if plan := agentRun(t, "K5b.11", "catalog", "source", "sync", id, "--dry-run"); plan["kind"] != "Plan" || nonGET(t, before) != 0 {
		t.Fatalf("sync --dry-run: kind %v, %d non-GET", plan["kind"], nonGET(t, before))
	}

	synced := agentRun(t, "K5b.11", "catalog", "source", "sync", id, "--wait", "--timeout", "2m")
	syncRun := str(synced, "runId")
	raw := rawJSON(t, cat+"sources/"+url.PathEscape(id)+"/sync-runs/"+url.PathEscape(syncRun))

	if str(synced, "status") != "failed" || str(synced, "runStatus") != "FAILED" || str(raw, "outcome") != "FAILED" ||
		!strings.Contains(str(synced, "failureMessage"), "token_uri") {
		t.Fatalf("sync --wait: status %q, runStatus %q, raw outcome %q", str(synced, "status"), str(synced, "runStatus"), str(raw, "outcome"))
	}

	if hits.Load() != 0 {
		t.Fatalf("the control plane called the token endpoint %d time(s)", hits.Load())
	}

	runs, _ := agentRun(t, "K5b.11", "catalog", "sync-run", "list", "--source", id)["data"].([]any)
	if first, ok := firstOf(runs); !ok || str(first, "id") != syncRun {
		t.Fatal("sync-run list --source does not start with the run")
	}

	if got := agentRun(t, "K5b.11", "catalog", "sync-run", "get", id, syncRun); str(got, "id") != syncRun {
		t.Fatal("sync-run get answered another run")
	}

	k5b13SyncRunReads(t, p, id, syncRun)

	k5b11SyncRefusedOnMCP(t, p)

	before = len(requestsOf(t))
	if code := agentCode(t, "K5b.11", "catalog", "source", "delete", id); code != 2 || nonGET(t, before) != 0 {
		t.Fatalf("source delete without a token: exit %d, %d non-GET", code, nonGET(t, before))
	}

	if del := agentConfirmed(t, "K5b.11", 0, "catalog", "source", "delete", id); str(del, "status") != "deleted" {
		t.Fatalf("source delete: %v", del["status"])
	}

	agentGone(t, cat+"sources/"+url.PathEscape(id))

	before = len(requestsOf(t))
	if code := agentCode(t, "K5b.11", "catalog", "source", "delete", id, "--dry-run"); code != 5 || nonGET(t, before) != 0 {
		t.Fatalf("source delete again: exit %d, %d non-GET", code, nonGET(t, before))
	}
}

// k5b11SyncRefusedOnMCP: a run MCP source refuses a sync on the client.
func k5b11SyncRefusedOnMCP(t *testing.T, p string) {
	t.Helper()

	def := agentFile(t, "mcp.yaml", "type: mcp-gateway\nname: "+p+"src11\n")
	src := agentRun(t, "K5b.11", "catalog", "source", "create", "--kind", "mcp.server", "--definition-file", def)
	id := str(src, "id")

	if str(src, "status") != "created" || id == "" || str(src, "name") != p+"src11" {
		t.Fatalf("mcp source create: status %q; refusing to own it", str(src, "status"))
	}

	t.Cleanup(func() {
		if agentCode(t, "K5b.11", "catalog", "source", "get", id) == 0 {
			_ = agentCode(t, "K5b.11", "catalog", "source", "delete", id, "--confirm", agentToken(t, "catalog", "source", "delete", id))
		}
	})

	before := len(requestsOf(t))
	if code := agentCode(t, "K5b.11", "catalog", "source", "sync", id); code != 2 || nonGET(t, before) != 0 {
		t.Fatalf("sync of an MCP source: exit %d, %d non-GET", code, nonGET(t, before))
	}

	if del := agentConfirmed(t, "K5b.11", 0, "catalog", "source", "delete", id); str(del, "status") != "deleted" {
		t.Fatalf("mcp source delete: %v", del["status"])
	}
}

// k5b11SourceDoc is a google-agent CatalogSourceRequest whose service
// account key (a throwaway RSA key made now) names tokenURI.
func k5b11SourceDoc(t *testing.T, name, project, tokenURI string) string {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}

	der, _ := x509.MarshalPKCS8PrivateKey(key)
	sa, _ := json.Marshal(map[string]any{
		"type": "service_account", "project_id": project, "private_key_id": "0123456789abcdef",
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"client_email": "sa@example.com", "client_id": "1", "token_uri": tokenURI,
	})
	cfg, _ := json.Marshal(map[string]any{
		"authentication": map[string]any{"type": "SERVICE_ACCOUNT_KEY", "serviceAccountKey": string(sa)},
		"projectId":      project, "locations": []string{"us-central1"},
	})
	doc, _ := json.Marshal(map[string]any{
		"sourceKind": "agent.provider.google-agent",
		"definition": map[string]any{"type": "agent-provider", "name": name, "providerId": "google-agent", "configuration": string(cfg)},
	})

	return string(doc)
}

// firstOf returns the first element of a decoded list as an object.
func firstOf(list []any) (map[string]any, bool) {
	if len(list) == 0 {
		return nil, false
	}

	m, ok := list[0].(map[string]any)

	return m, ok
}
