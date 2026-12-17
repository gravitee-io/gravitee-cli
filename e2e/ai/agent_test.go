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
	"strconv"
	"strings"
	"testing"
	"time"
)

// live tests: agents, the kill switch, card parse and the agent and
// catalog reads (K5.1–K5.3, K5.5, K5b.1, K5b.4, K5b.5).

// K5.1: agent list equals the raw list (sandwich), across pages.
func TestK51_AgentListMatchesRaw(t *testing.T) {
	requireLive(t)

	raw := func() string {
		return strconv.Itoa(totalCount(t, gammaBase+"/modules/aim/catalog/agents?page=1&perPage=1"))
	}
	cli := func() string {
		out := agentRun(t, "K5.1", "agent", "list", "--all", "--per-page", "2")
		data, _ := out["data"].([]any)

		return strconv.Itoa(len(data))
	}

	sandwich(t, raw, cli)
}

// K5.2: the server answers an unknown kind with 200 and no item, so the
// client is the only guard: the CLI refuses it with exit 2 and no request.
func TestK52_ItemKindValidatedOnTheClient(t *testing.T) {
	requireLive(t)

	status, body := rawGet(t, gammaBase+"/modules/aim/catalog/items?kind=RESOURCE&page=1&perPage=1")

	var env struct {
		Data []json.RawMessage `json:"data"`
	}

	if status != http.StatusOK || json.Unmarshal(body, &env) != nil || len(env.Data) != 0 {
		t.Fatalf("raw items?kind=RESOURCE: %d with %d item(s); the server behaviour changed", status, len(env.Data))
	}

	before := len(requestsOf(t))
	if code := agentCode(t, "K5.2", "catalog", "item", "list", "--kind", "RESOURCE"); code != 2 {
		t.Fatalf("exit %d, want 2", code)
	}

	if n := len(requestsOf(t)) - before; n != 0 {
		t.Fatalf("the refused kind sent %d request(s)", n)
	}

	raw := func() string {
		return strconv.Itoa(totalCount(t, gammaBase+"/modules/aim/catalog/items?kind=mcp-tool&page=1&perPage=1"))
	}
	cli := func() string {
		out := agentRun(t, "K5.2", "catalog", "item", "list", "--kind", "mcp-tool", "--per-page", "1")
		pg, _ := out["pagination"].(map[string]any)
		n, _ := pg["totalCount"].(float64)

		return strconv.Itoa(int(n))
	}

	sandwich(t, raw, cli)
}

// K5.3: catalog source list / get and sync-run list agree with raw GETs.
func TestK53_SourcesAndSyncRuns(t *testing.T) {
	requireLive(t)

	raw := func() string {
		return strconv.Itoa(totalCount(t, gammaBase+"/modules/aim/catalog/sources?page=1&perPage=1"))
	}
	cli := func() string {
		out := agentRun(t, "K5.3", "catalog", "source", "list", "--all")
		data, _ := out["data"].([]any)

		return strconv.Itoa(len(data))
	}

	sandwich(t, raw, cli)

	list := agentRun(t, "K5.3", "catalog", "source", "list", "--per-page", "1")
	if data, _ := list["data"].([]any); len(data) == 1 {
		first, _ := data[0].(map[string]any)
		id := str(first, "id")
		got := agentRun(t, "K5.3", "catalog", "source", "get", id)

		if str(got, "id") != id || str(got, "sourceKind") != str(rawJSON(t, gammaBase+"/modules/aim/catalog/sources/"+url.PathEscape(id)), "sourceKind") {
			t.Fatal("source get differs from the raw source")
		}
	}

	agentRun(t, "K5.3", "catalog", "sync-run", "list")
}

// K5.5 / K5b.5: the read leaves on live data (read-only).
func TestK5b5_ReadLeaves(t *testing.T) {
	requireLive(t)

	agentRun(t, "K5b.5", "agent", "filter-values")
	agentRun(t, "K5b.5", "catalog", "source", "templates")
	agentRun(t, "K5b.5", "catalog", "source", "settings")
	agentRun(t, "K5b.5", "catalog", "price-list", "list")
	agentRun(t, "K5b.5", "catalog", "model", "list", "--all-providers", "--per-page", "5")
	agentRun(t, "K5b.5", "catalog", "model", "list", "--providers")
	agentRun(t, "K5b.5", "catalog", "skill", "list")
	agentRun(t, "K5b.5", "catalog", "knowledge", "list")
	agentRun(t, "K5b.5", "a2a-proxy", "agent-options")
	agentRun(t, "K5b.5", "a2a-proxy", "list", "--all")

	agents := agentRun(t, "K5b.5", "agent", "list", "--per-page", "1")
	if data, _ := agents["data"].([]any); len(data) == 1 {
		first, _ := data[0].(map[string]any)
		id := str(first, "id")

		agentRun(t, "K5b.5", "agent", "get", id)
		agentRun(t, "K5b.5", "agent", "switch", id)
		agentRun(t, "K5b.5", "agent", "subscriptions", id)
		agentRun(t, "K5b.5", "agent", "identity", "get", id)
		agentRun(t, "K5b.5", "agent", "identity", "suggest", id)
		k5b5AMClientIDs(t, id)

		// A fixed window that ended well in the past.
		to := time.Now().Add(-24 * time.Hour).Truncate(time.Hour)
		agentRun(t, "K5b.5", "agent", "lineage", id, "--from", strconv.FormatInt(to.Add(-7*24*time.Hour).UnixMilli(), 10),
			"--to", strconv.FormatInt(to.UnixMilli(), 10))
	}

	// A sync run and the discovered agents of a pre-existing agent-provider
	// source, when the stack has them (reads only).
	runs := agentRun(t, "K5b.5", "catalog", "sync-run", "list", "--per-page", "1")
	if data, _ := runs["data"].([]any); len(data) == 1 {
		first, _ := data[0].(map[string]any)
		if got := agentRun(t, "K5b.5", "catalog", "sync-run", "get", str(first, "sourceId"), str(first, "id")); str(got, "id") != str(first, "id") {
			t.Fatalf("sync-run get answered another run")
		}
	}

	sources := agentRun(t, "K5b.5", "catalog", "source", "list", "--all")
	data, _ := sources["data"].([]any)

	for _, d := range data {
		if src, _ := d.(map[string]any); strings.HasPrefix(str(src, "sourceKind"), "agent.provider.") {
			agentRun(t, "K5b.5", "catalog", "source", "discovered-agents", str(src, "id"), "--per-page", "5")
			k5b5Suggestion(t, str(src, "id"))

			break
		}
	}

	for _, r := range requestsOf(t) {
		if r.Method != http.MethodGet {
			t.Fatalf("a read leaf sent %s %s", r.Method, r.Path)
		}
	}
}

// k5b5AMClientIDs: am-clients -o id prints exactly the identityIds of the
// raw list (sorted, sandwich; live items carry no id key), and the table
// has the NAME, IDENTITY-ID, DESCRIPTION columns. GET only; no name or id
// is logged.
func k5b5AMClientIDs(t *testing.T, agentID string) {
	t.Helper()

	path := gammaBase + "/modules/aim/catalog/agents/" + url.PathEscape(agentID) + "/identity/access-management/clients"

	sandwich(t, func() string {
		status, body := rawGet(t, path)

		var items []map[string]any
		if status != http.StatusOK || json.Unmarshal(body, &items) != nil {
			t.Fatalf("raw am-clients: %d", status)
		}

		ids := make([]string, 0, len(items))
		for _, it := range items {
			if id := str(it, "identityId"); id != "" {
				ids = append(ids, id)
			}
		}

		slices.Sort(ids)

		return strings.Join(ids, ",")
	}, func() string {
		r := runCLI(t, "K5b.5", CLIOpts{}, "gctl", "ai", "agent", "identity", "am-clients", agentID, "-o", "id")
		if agentNoSecretText(t, r.Stdout, r.Stderr); r.Code != 0 {
			t.Fatalf("am-clients -o id: exit %d", r.Code)
		}

		ids := strings.Fields(r.Stdout)
		slices.Sort(ids)

		return strings.Join(ids, ",")
	})

	r := runCLI(t, "K5b.5", CLIOpts{}, "gctl", "ai", "agent", "identity", "am-clients", agentID, "-o", "table")
	first, _, _ := strings.Cut(r.Stdout, "\n")
	header := strings.Join(strings.Fields(first), " ") == "NAME IDENTITY-ID DESCRIPTION"

	if r.Code != 0 || (!header && strings.TrimSpace(r.Stdout) != "No results found.") {
		t.Fatalf("am-clients table: exit %d, unexpected header", r.Code)
	}
}

// k5b5Suggestion reads the identity suggestion of the agents an
// agent-provider source imported (pre-existing, GET only): the CLI prints
// the raw document (same keys and client id; spec: clientId, issuerUrl,
// blueprintId, provider) or {} on the raw 204. Logs how many had a body.
func k5b5Suggestion(t *testing.T, sourceID string) {
	t.Helper()

	agents := agentRun(t, "K5b.5", "agent", "list", "--source", sourceID, "--per-page", "10")
	data, _ := agents["data"].([]any)
	bodies := 0

	for _, d := range data {
		a, _ := d.(map[string]any)
		id := str(a, "id")
		out := agentRun(t, "K5b.5", "agent", "identity", "suggest", id)

		status, body := rawGet(t, gammaBase+"/modules/aim/catalog/agents/"+url.PathEscape(id)+"/identity/suggestion")
		if status == http.StatusNoContent {
			if len(out) != 0 {
				t.Fatalf("suggest on a raw 204 printed %d key(s)", len(out))
			}

			continue
		}

		var raw map[string]any
		if status != http.StatusOK || json.Unmarshal(body, &raw) != nil {
			t.Fatalf("raw suggestion: %d", status)
		}

		if str(out, "clientId") == "" || str(out, "clientId") != str(raw, "clientId") || len(out) != len(raw) {
			t.Fatalf("suggest: %d key(s) and the client id differ from the raw document (%d)", len(out), len(raw))
		}

		bodies++
	}

	t.Logf("K5b.5 identity suggest: %d of %d imported agent(s) answered a suggestion", bodies, len(data))
}

// K5b.4 (G0-nonpersist): card parse is a POST that stores
// nothing: the agent count is the same before and after.
func TestK5b4_CardParseDoesNotPersist(t *testing.T) {
	requireLive(t)

	if proxy.mode == modeReadonly {
		t.Skip("pending G0-nonpersist: run with E2E_MODE=nonpersist or write")
	}

	count := func() int { return totalCount(t, gammaBase+"/modules/aim/catalog/agents?page=1&perPage=1") }
	before := count()

	card := agentFile(t, "card.json", fmt.Sprintf(`{"name":"%scard","description":"synthetic","version":"1.0.0","url":"https://agents.example.com/%s","preferredTransport":"JSONRPC","capabilities":{},"defaultInputModes":["text"],"defaultOutputModes":["text"],"skills":[]}`, runPrefix(), runID))

	out := agentRun(t, "K5b.4", "agent", "card", "parse", "-f", card)
	if eps, _ := out["entrypoints"].([]any); len(eps) != 1 {
		t.Fatalf("parse answered %d entrypoint(s), want 1", len(eps))
	}

	if after := count(); after != before {
		t.Skipf("external-drift: the agent count moved %d -> %d during the parse (other writers on the stack)", before, after)
	}
}

// K5b.1 (G0-write +): source → agent → update (twice: the second sends
// nothing) → publish / unpublish → front it with an A2A proxy → stop →
// switch → start → retire → delete, all on this run's objects. The kill
// switch is proved without touching any other object (S8 resolved, no G2).
func TestK5b1_AgentLifecycleAndKillSwitch(t *testing.T) { //nolint:cyclop // one live scenario, checked step by step
	requireWrite(t)

	p := runPrefix()
	agentBase := gammaBase + "/modules/aim/catalog/agents/"

	def := agentFile(t, "source.yaml", "type: mcp-gateway\nname: "+p+"src1\n")
	src := agentRun(t, "K5b.1", "catalog", "source", "create", "--kind", "mcp.server", "--definition-file", def)

	// Only a source this run created (status "created", run-prefixed name)
	// may be torn down: an "exists" answer is someone else's.
	sourceID := str(src, "id")
	if str(src, "status") != "created" || sourceID == "" || !strings.HasPrefix(str(src, "name"), p) {
		t.Fatalf("source create: status %q, run-prefixed name %t", str(src, "status"), strings.HasPrefix(str(src, "name"), p))
	}

	t.Cleanup(func() {
		if agentCode(t, "K5b.1", "catalog", "source", "delete", sourceID, "--confirm", agentToken(t, "catalog", "source", "delete", sourceID)) == 0 {
			agentGone(t, gammaBase+"/modules/aim/catalog/sources/"+url.PathEscape(sourceID))
		}
	})

	// filter-values lists a source only while one of its agents exists:
	// absent now, present after the agent create, absent after its delete
	// (below).
	k5b1FilterSource(t, sourceID, "")

	agent := agentRun(t, "K5b.1", "agent", "create", "--source", sourceID, "--name", p+"ag1", "--description", "gctl e2e agent")
	agentID := str(agent, "id")

	if str(agent, "status") != "created" || str(agent, "catalogState") != "REGISTERED" {
		t.Fatalf("agent create: %v", agent["status"])
	}

	t.Cleanup(func() {
		if agentCode(t, "K5b.1", "agent", "get", agentID) == 0 {
			_ = agentCode(t, "K5b.1", "agent", "delete", agentID, "--confirm", agentToken(t, "agent", "delete", agentID))
		}
	})

	k5b1FilterSource(t, sourceID, p+"src1")

	if raw := rawJSON(t, agentBase+url.PathEscape(agentID)); str(raw, "catalogState") != "REGISTERED" {
		t.Fatal("the raw agent differs from the create read-back")
	}

	// The reads on this run's agent: list finds it by name (and only it),
	// the switch has no lever yet, lineage and subscriptions answer.
	k5b1Listed(t, p+"ag1", agentID)
	k5b1Reads(t, agentID, "NO_LEVER", 0)

	patch := agentFile(t, "patch.yaml", "definition:\n  description: gctl e2e agent v2\n  entrypoints:\n  - protocol: A2A\n    transport: JSONRPC\n    url: https://agents.example.com/"+p+"ag1\n")
	if up := agentConfirmed(t, "K5b.1", 0, "agent", "update", agentID, "-f", patch); str(up, "status") != "updated" {
		t.Fatalf("update: %v", up["status"])
	}

	if raw := rawJSON(t, agentBase+url.PathEscape(agentID)); k5bEntrypoints(raw) != 1 {
		t.Fatal("update: the raw agent does not carry the patched entrypoint")
	}

	if again := agentUnchanged(t, "K5b.1", "agent", "update", agentID, "-f", patch); str(again, "status") != "unchanged" {
		t.Fatalf("second update: %v", again["status"])
	}

	if pub := agentRun(t, "K5b.1", "agent", "publish", agentID); str(pub, "catalogState") != "PUBLISHED" {
		t.Fatalf("publish read-back: %v", pub["catalogState"])
	}

	agentUnchanged(t, "K5b.1", "agent", "publish", agentID)
	k5b1Listed(t, p+"ag1", agentID, "--catalog-state", "PUBLISHED")

	if unpub := agentRun(t, "K5b.1", "agent", "unpublish", agentID); str(unpub, "catalogState") != "REGISTERED" {
		t.Fatalf("unpublish read-back: %v", unpub["catalogState"])
	}

	if again := agentUnchanged(t, "K5b.1", "agent", "unpublish", agentID); str(again, "status") != "unchanged" {
		t.Fatalf("second unpublish: %v", again["status"])
	}

	if str(rawJSON(t, agentBase+url.PathEscape(agentID)), "catalogState") != "REGISTERED" {
		t.Fatal("unpublish: the raw agent is not REGISTERED")
	}

	// Without a front the kill switch cannot reach the agent: exit 8, nothing sent.
	before := len(requestsOf(t))
	if code := agentCode(t, "K5b.1", "agent", "stop", agentID, "--yes"); code != 8 || nonGET(t, before) != 0 {
		t.Fatalf("stop with canStop=false: exit %d", code)
	}

	front := agentRun(t, "K5b.1", "a2a-proxy", "create", "--name", p+"front1", "--context-path", "/"+p+"front1", "--agent", agentID, "--target-url", "https://agents.example.com/"+p+"ag1")
	proxyID := str(front, "id")

	t.Cleanup(func() {
		if agentCode(t, "K5b.1", "a2a-proxy", "delete", proxyID, "--confirm", agentToken(t, "a2a-proxy", "delete", proxyID)) == 0 {
			agentGone(t, gammaBase+"/modules/aim/a2a-proxies/"+url.PathEscape(proxyID))
		}
	})

	if got := agentRun(t, "K5b.1", "agent", "get", agentID); got["canStop"] != true {
		t.Fatal("an agent fronted by an A2A proxy must be stoppable")
	}

	// the target of an agent-fronted proxy cannot move; gctl refuses it
	// before any call (exit 2), like the server.
	before = len(requestsOf(t))
	moved := agentFile(t, "moved.yaml", "targetUrl: https://agents.example.com/"+p+"elsewhere\n")

	if code := agentCode(t, "K5b.1", "a2a-proxy", "set-connection", proxyID, "-f", moved, "--dry-run"); code != 2 || nonGET(t, before) != 0 {
		t.Fatalf("set-connection moving an agent-fronted target: exit %d", code)
	}

	// Cleanup always restarts the agent (K5.4): RESTORE-FAILED otherwise.
	t.Cleanup(func() {
		status, body := rawGet(t, agentBase+url.PathEscape(agentID)+"/switch")
		if status == http.StatusNotFound {
			return // the agent is deleted: nothing to restore
		}

		var sw map[string]any

		_ = json.Unmarshal(body, &sw)

		if str(sw, "stored") == "STOPPED" {
			_ = agentCode(t, "K5b.1", "agent", "start", agentID, "--confirm", agentToken(t, "agent", "start", agentID))

			if str(rawJSON(t, agentBase+url.PathEscape(agentID)+"/switch"), "stored") != "RUNNING" {
				t.Errorf("RESTORE-FAILED: agent %s stays stopped", agentID)
			}
		}
	})

	k5b1Reads(t, agentID, "RUNNING", 0)

	before = len(requestsOf(t))
	if code := agentCode(t, "K5b.1", "agent", "stop", agentID); code != 2 || nonGET(t, before) != 0 {
		t.Fatalf("stop without a token: exit %d, %d non-GET; want 2 and none", code, nonGET(t, before))
	}

	stopped := agentConfirmed(t, "K5b.1", 0, "agent", "stop", agentID)
	sw, _ := stopped["switch"].(map[string]any)

	if str(stopped, "status") != "stopped" || str(sw, "stored") != "STOPPED" {
		t.Fatalf("stop: status %v, observed switch %v", stopped["status"], sw["stored"])
	}

	if again := agentUnchanged(t, "K5b.1", "agent", "stop", agentID); again["changed"] != false {
		t.Fatalf("second stop: %v", again["status"])
	}

	if live := agentRun(t, "K5b.1", "agent", "switch", agentID); str(live, "stored") != "STOPPED" {
		t.Fatalf("switch after stop: %v", live["stored"])
	}

	if str(rawJSON(t, gammaBase+"/modules/aim/a2a-proxies/"+url.PathEscape(proxyID)), "status") != "STOPPED" {
		t.Fatal("the A2A_PROXY lever did not stop the fronting proxy")
	}

	// A new front for the stopped agent would expose it again (the
	// server accepts one once the old front is gone): gctl refuses it
	// with exit 6 before any POST.
	before = len(requestsOf(t))
	if code := agentCode(t, "K5b.1", "a2a-proxy", "create", "--name", p+"front2", "--context-path", "/"+p+"front2", "--agent", agentID, "--dry-run"); code != 6 || nonGET(t, before) != 0 {
		t.Fatalf("a2a-proxy create for a stopped agent: exit %d, non-GET %d; want 6 and none", code, nonGET(t, before))
	}

	started := agentConfirmed(t, "K5b.1", 0, "agent", "start", agentID)
	if sw, _ = started["switch"].(map[string]any); str(started, "status") != "started" || str(sw, "stored") != "RUNNING" {
		t.Fatalf("start: status %v, observed switch %v", started["status"], sw["stored"])
	}

	if again := agentUnchanged(t, "K5b.1", "agent", "start", agentID); again["changed"] != false {
		t.Fatalf("second start: %v", again["status"])
	}

	if str(rawJSON(t, gammaBase+"/modules/aim/a2a-proxies/"+url.PathEscape(proxyID)), "status") != "RUNNING" {
		t.Fatal("start did not release the A2A_PROXY lever")
	}

	before = len(requestsOf(t))
	if code := agentCode(t, "K5b.1", "agent", "retire", agentID); code != 2 || nonGET(t, before) != 0 {
		t.Fatalf("retire without a token: exit %d, %d non-GET; want 2 and none", code, nonGET(t, before))
	}

	if retired := agentConfirmed(t, "K5b.1", 0, "agent", "retire", agentID); str(retired, "catalogState") != "RETIRED" {
		t.Fatalf("retire read-back: %v", retired["catalogState"])
	}

	if again := agentUnchanged(t, "K5b.1", "agent", "retire", agentID); str(again, "status") != "unchanged" {
		t.Fatalf("second retire: %v", again["status"])
	}

	// A retired agent is final (live: 409 agent.retired / transition not
	// allowed): gctl refuses every change before any write.
	before = len(requestsOf(t))
	for _, args := range [][]string{
		{"agent", "update", agentID, "-f", agentFile(t, "p2.yaml", "definition:\n  description: after retire\n")},
		{"agent", "publish", agentID}, {"agent", "unpublish", agentID},
	} {
		if code := agentCode(t, "K5b.1", args...); code != 6 || nonGET(t, before) != 0 {
			t.Fatalf("%s of a retired agent: exit %d, %d non-GET; want 6 and none", args[1], code, nonGET(t, before))
		}
	}

	if del := agentConfirmed(t, "K5b.1", 0, "agent", "delete", agentID); str(del, "status") != "deleted" {
		t.Fatalf("delete: %v", del["status"])
	}

	agentGone(t, agentBase+url.PathEscape(agentID))
	k5b1FilterSource(t, sourceID, "")
}

// k5b1FilterSource requires that agent filter-values names the run's source
// as want ("" = not listed), the same as the raw _filterValues (sandwich),
// and, when listed, that the table has its row (FILTER sources, FLAG
// --source, VALUE name, ID). GET only.
func k5b1FilterSource(t *testing.T, sourceID, want string) {
	t.Helper()

	nameIn := func(doc map[string]any) string {
		srcs, _ := doc["sources"].([]any)
		for _, s := range srcs {
			if m, _ := s.(map[string]any); str(m, "id") == sourceID {
				return "listed:" + str(m, "name")
			}
		}

		return ""
	}

	before := len(requestsOf(t))
	path := gammaBase + "/modules/aim/catalog/agents/_filterValues"

	var cli string

	sandwich(t, func() string { return nameIn(rawJSON(t, path)) }, func() string {
		cli = nameIn(agentRun(t, "K5b.1", "agent", "filter-values"))

		return cli
	})

	if (want == "" && cli != "") || (want != "" && cli != "listed:"+want) {
		t.Fatalf("filter-values: run source %q, want %q", cli, want)
	}

	if want != "" {
		r := runCLI(t, "K5b.1", CLIOpts{}, "gctl", "ai", "agent", "filter-values", "-o", "table")
		agentNoSecretText(t, r.Stdout, r.Stderr)

		if r.Code != 0 || !k5b1TableRow(r.Stdout, "sources", "--source", want, sourceID) {
			t.Fatalf("filter-values table: exit %d, no row for the run source", r.Code)
		}
	}

	if nonGET(t, before) != 0 {
		t.Fatal("filter-values sent a non-GET request")
	}
}

// k5b1TableRow reports whether a table line has exactly these fields.
func k5b1TableRow(out string, fields ...string) bool {
	for _, line := range strings.Split(out, "\n") {
		if strings.Join(strings.Fields(line), " ") == strings.Join(fields, " ") {
			return true
		}
	}

	return false
}

// k5b1Listed requires that agent list --q name (with extra filters) lists
// exactly the run's agent, and that the raw list says the same (sandwich).
func k5b1Listed(t *testing.T, name, agentID string, extra ...string) {
	t.Helper()

	out := agentRun(t, "K5b.1", append([]string{"agent", "list", "--q", name, "--all"}, extra...)...)
	data, _ := out["data"].([]any)

	ids := map[string]bool{}
	for _, d := range data {
		if a, _ := d.(map[string]any); strings.HasPrefix(nested(a, "definition", "name"), name) {
			ids[str(a, "id")] = true
		}
	}

	if len(ids) != 1 || !ids[agentID] {
		t.Fatalf("agent list --q %s %v: %d run agent(s), want only this run's", name, extra, len(ids))
	}

	q := url.Values{"q": {name}, "page": {"1"}, "perPage": {"50"}}
	if len(extra) == 2 {
		q.Set("catalogState", extra[1])
	}

	if raw := totalCount(t, gammaBase+"/modules/aim/catalog/agents?"+q.Encode()); raw != len(data) {
		t.Fatalf("agent list --q %s: CLI %d, raw %d", name, len(data), raw)
	}
}

// k5b1Reads runs the agent's read leaves on the run's agent (GET only):
// switch (its state), lineage over a fixed past window, subscriptions (the
// number of gateway subscriptions).
func k5b1Reads(t *testing.T, agentID, state string, subs int) {
	t.Helper()

	before := len(requestsOf(t))

	if sw := agentRun(t, "K5b.1", "agent", "switch", agentID); str(sw, "state") != state {
		t.Fatalf("agent switch: state %q, want %s", str(sw, "state"), state)
	}

	to := time.Now().Add(-24 * time.Hour).Truncate(time.Hour)
	if lin := agentRun(t, "K5b.1", "agent", "lineage", agentID, "--from", strconv.FormatInt(to.Add(-24*time.Hour).UnixMilli(), 10),
		"--to", strconv.FormatInt(to.UnixMilli(), 10)); lin["nodes"] == nil {
		t.Fatal("agent lineage: no nodes")
	}

	sub := agentRun(t, "K5b.1", "agent", "subscriptions", agentID, "--type", "a2a")
	if got, _ := sub["subscriptions"].([]any); len(got) != subs {
		t.Fatalf("agent subscriptions: %d, want %d", len(got), subs)
	}

	if n := nonGET(t, before); n != 0 {
		t.Fatalf("the read leaves sent %d non-GET request(s)", n)
	}
}

// nested reads a string at a path of nested objects.
func nested(m map[string]any, path ...string) string {
	var v any = m
	for _, p := range path {
		mm, _ := v.(map[string]any)
		v = mm[p]
	}

	s, _ := v.(string)

	return s
}

// K5b.1b (G0-write): card set / remove on a CUSTOM agent of the manual
// source. The manual source is an environment singleton. When the stack has
// one, the run adds and deletes its own agent in it and never changes the
// source. When it has none (an earlier incident deleted the original), the run
// creates a run-named manual source, owns it only when gctl reports
// "created" with the run's name (a create that is answered with an
// existing source is never this run's), and deletes it at the end.
func TestK5b1b_AgentCardSetRemove(t *testing.T) { //nolint:cyclop // one live scenario, checked step by step
	requireWrite(t)

	p := runPrefix()

	manualID, owned := k5bManualSource(t, p)

	var sourceBefore map[string]any
	if !owned {
		sourceBefore = rawJSON(t, gammaBase+"/modules/aim/catalog/sources/"+url.PathEscape(manualID))
	}

	agent := agentRun(t, "K5b.1b", "agent", "create", "--source", manualID, "--origin", "CUSTOM", "--name", p+"ag2", "--description", "gctl e2e custom agent")
	agentID := str(agent, "id")

	t.Cleanup(func() {
		if agentCode(t, "K5b.1b", "agent", "get", agentID) == 0 {
			_ = agentCode(t, "K5b.1b", "agent", "delete", agentID, "--confirm", agentToken(t, "agent", "delete", agentID))
		}

		if owned {
			return
		}

		after := rawJSON(t, gammaBase+"/modules/aim/catalog/sources/"+url.PathEscape(manualID))
		if str(after, "updateDate") != str(sourceBefore, "updateDate") {
			t.Errorf("RESTORE-FAILED: the manual source changed")
		}
	})

	card := agentFile(t, "card.json", fmt.Sprintf(`{"name":"%sag2","description":"synthetic","version":"1.0.0","url":"https://agents.example.com/%s","preferredTransport":"JSONRPC","capabilities":{},"defaultInputModes":["text"],"defaultOutputModes":["text"],"skills":[]}`, p, runID))

	if set := agentRun(t, "K5b.1b", "agent", "card", "set", agentID, "-f", card); str(set, "status") != "card-set" || set["entrypoints"] != float64(1) {
		t.Fatalf("card set: %v with %v entrypoint(s)", set["status"], set["entrypoints"])
	}

	// Same card again: nothing is sent (idempotent re-run).
	if again := agentUnchanged(t, "K5b.1b", "agent", "card", "set", agentID, "-f", card); str(again, "status") != "unchanged" {
		t.Fatalf("card set re-run: %v", again["status"])
	}

	// card remove is D: without a token it refuses and sends nothing.
	before := len(requestsOf(t))
	if code := agentCode(t, "K5b.1b", "agent", "card", "remove", agentID); code != 2 || nonGET(t, before) != 0 {
		t.Fatalf("card remove without a token: exit %d, %d non-GET", code, nonGET(t, before))
	}

	if removed := agentConfirmed(t, "K5b.1b", 0, "agent", "card", "remove", agentID); str(removed, "status") != "card-removed" {
		t.Fatalf("card remove: %v", removed["status"])
	}

	if got := rawJSON(t, gammaBase+"/modules/aim/catalog/agents/"+url.PathEscape(agentID)); k5bEntrypoints(got) != 0 {
		t.Fatalf("raw read-back after card remove: %d entrypoint(s)", k5bEntrypoints(got))
	}

	agentUnchanged(t, "K5b.1b", "agent", "card", "remove", agentID)

	if del := agentConfirmed(t, "K5b.1b", 0, "agent", "delete", agentID); str(del, "status") != "deleted" {
		t.Fatalf("delete: %v", del["status"])
	}

	agentGone(t, gammaBase+"/modules/aim/catalog/agents/"+url.PathEscape(agentID))
}

// k5bManualSource returns the manual source to use and whether this run
// owns it (created it; its cleanup is registered here).
func k5bManualSource(t *testing.T, p string) (string, bool) {
	t.Helper()

	sources := agentRun(t, "K5b.1b", "catalog", "source", "list", "--kind", "manual", "--all")
	if data, _ := sources["data"].([]any); len(data) > 0 {
		manual, _ := data[0].(map[string]any)

		return str(manual, "id"), false
	}

	def := agentFile(t, "manual.yaml", "type: manual\nname: "+p+"manual\n")
	created := agentRun(t, "K5b.1b", "catalog", "source", "create", "--kind", "manual", "--definition-file", def)
	id := str(created, "id")

	if str(created, "status") != "created" || !strings.HasPrefix(str(created, "name"), p) {
		// Another manual source appeared between the list and the create:
		// it is not this run's, so it is used but never deleted.
		return id, false
	}

	t.Cleanup(func() {
		if agentCode(t, "K5b.1b", "catalog", "source", "get", id) != 0 {
			return
		}

		if code := agentCode(t, "K5b.1b", "catalog", "source", "delete", id, "--confirm", agentToken(t, "catalog", "source", "delete", id)); code != 0 {
			t.Errorf("RESTORE-FAILED: delete of the run's manual source: exit %d", code)
		}
	})

	return id, true
}

func k5bEntrypoints(agent map[string]any) int {
	def, _ := agent["definition"].(map[string]any)
	eps, _ := def["entrypoints"].([]any)

	return len(eps)
}

// K5b.6 (G0-write; T8, nothing stored): card fetch through the confirm flow.
// The control plane makes the outbound call; example.com serves no card,
// so the live answer is 502 agent.card.fetch_failed (exit 9, the cause in
// the hint). The fetch stores nothing (agent count unchanged) and a header
// credential read from stdin is sent but never echoed. The success path
// needs a public host that serves an A2A card (the server refuses private
// hosts): K5b.6b, with the card URL from the private e2e environment.
func TestK5b6_CardFetchCallsOutAndStoresNothing(t *testing.T) {
	requireWrite(t)

	agentsPath := gammaBase + "/modules/aim/catalog/agents?perPage=1"
	before := totalCount(t, agentsPath)
	args := []string{"agent", "card", "fetch", "--url", "https://example.com"}

	start := len(requestsOf(t))
	plan := agentRun(t, "K5b.6", append(args, "--dry-run")...)

	token, _ := plan["confirmToken"].(string)
	if token == "" || nonGET(t, start) != 0 || !strings.Contains(fmt.Sprint(plan), "example.com") {
		t.Fatalf("dry run: token %t, %d non-GET, plan names the host: %t", token != "", nonGET(t, start), strings.Contains(fmt.Sprint(plan), "example.com"))
	}

	start = len(requestsOf(t))
	r := runCLI(t, "K5b.6", CLIOpts{}, "gctl", append(append([]string{"ai"}, args...), "--confirm", token, "-o", "json")...)
	assertNoSecretsOnStderr(t, r.Stderr)

	if r.Code != 9 || !k5b6bGctlTransient(r.Code, r.Stderr) || nonGET(t, start) != 1 {
		first, _, _ := strings.Cut(r.Stderr, "\n")
		t.Fatalf("confirmed fetch: exit %d, %d non-GET (%s)", r.Code, nonGET(t, start), first)
	}

	const credential = "k5b6-synthetic-Zq8xW3rT9vLm2"

	start = len(requestsOf(t))
	r = runCLIStdin(t, "K5b.6", credential+"\n", append(append([]string{"ai"}, args...),
		"--auth-header-name", "X-Card-Token", "--auth-header-stdin", "-o", "json")...)

	if strings.Contains(r.Stdout+r.Stderr, credential) {
		t.Fatal("the stdin credential was echoed")
	}

	if r.Code != 9 || nonGET(t, start) != 1 {
		t.Fatalf("fetch with a stdin credential: exit %d, %d non-GET", r.Code, nonGET(t, start))
	}

	if after := totalCount(t, agentsPath); after != before {
		t.Skipf("external-drift: the agent count moved %d -> %d during the fetch (other writers on the stack)", before, after)
	}
}

// agentToken returns the confirm token of a dry run (for cleanups).
func agentToken(t *testing.T, args ...string) string {
	t.Helper()

	r := runCLI(t, "cleanup", CLIOpts{}, "gctl", append(append([]string{"ai"}, args...), "--dry-run", "-o", "json")...)

	var plan struct {
		ConfirmToken string `json:"confirmToken"`
	}

	_ = json.Unmarshal([]byte(r.Stdout), &plan)

	return plan.ConfirmToken
}

// K5b.7 (G0-write + N2): the whole identity surface on this run's agent:
// identity get (unbound), am-clients, link to a run-owned Agent Identity
// Provider, the refusals while bound (second link, agent delete, source
// delete:), unlink (D), link-am to a run-owned AM agent (which stays in AM
// after the unlink), create-am (whose client the unlink deletes).
//
// Every binding makes a gateway application named after the agent and every
// unlink ARCHIVES it; APIM has no route to purge an archived application, so
// each run leaves three archived dr-e2e-<run>- applications (disclosed
// residue, like the archived applications and users of declarative/platform;
// the owner's G-archive to
// confirm). E2E_SKIP_ARCHIVE_RESIDUE=1 skips the test.
func TestK5b7_IdentityLifecycle(t *testing.T) { //nolint:cyclop,funlen // one live scenario, checked step by step
	requireWrite(t)

	if getenv("E2E_SKIP_ARCHIVE_RESIDUE") == "1" {
		t.Skip("E2E_SKIP_ARCHIVE_RESIDUE=1: every unlink leaves an archived dr-e2e application")
	}

	p := runPrefix()
	agentBase := gammaBase + "/modules/aim/catalog/agents/"

	src := agentRun(t, "K5b.7", "catalog", "source", "create", "--kind", "mcp.server",
		"--definition-file", agentFile(t, "source.yaml", "type: mcp-gateway\nname: "+p+"src7\n"))
	sourceID := str(src, "id")

	if str(src, "status") != "created" || str(src, "name") != p+"src7" {
		t.Fatalf("source create: status %q; refusing to own it", str(src, "status"))
	}

	t.Cleanup(func() {
		if agentCode(t, "K5b.7", "catalog", "source", "get", sourceID) == 0 {
			_ = agentCode(t, "K5b.7", "catalog", "source", "delete", sourceID, "--confirm", agentToken(t, "catalog", "source", "delete", sourceID))
		}
	})

	agentID := str(agentRun(t, "K5b.7", "agent", "create", "--source", sourceID, "--name", p+"am1", "--description", "gctl e2e identity"), "id")

	// Runs before the source cleanup (LIFO): unlink, then delete the agent.
	t.Cleanup(func() {
		if status, _ := rawGet(t, agentBase+url.PathEscape(agentID)+"/identity"); status == http.StatusOK {
			_ = agentCode(t, "K5b.7", "agent", "identity", "unlink", agentID, "--confirm", agentToken(t, "agent", "identity", "unlink", agentID))
		}

		if agentCode(t, "K5b.7", "agent", "get", agentID) == 0 {
			_ = agentCode(t, "K5b.7", "agent", "delete", agentID, "--confirm", agentToken(t, "agent", "delete", agentID))
		}
	})

	provID := k5b7Provider(t, p)
	amAgentID, amScope := k5b7AMAgent(t, p)

	// Unbound: get exits 0 on the 204; am-clients lists the run's AM agent;
	// suggest answers 204 (no import found an identity): {}.
	agentRun(t, "K5b.7", "agent", "identity", "get", agentID)
	k5b7NoSuggestion(t, agentID)

	if status, _ := rawGet(t, agentBase+url.PathEscape(agentID)+"/identity"); status != http.StatusNoContent {
		t.Fatalf("raw identity before any link: %d, want 204", status)
	}

	if got := k5b7AMClient(t, agentID, p+"amag"); got != amAgentID {
		t.Fatalf("am-clients: the run's AM agent has identityId %q, want its id", got)
	}

	var apps []string

	// link → read back → refusals while bound → unlink.
	linked := agentConfirmed(t, "K5b.7", 0, "agent", "identity", "link", agentID, "--provider", provID, "--client-id", p+"cid7")
	if str(linked, "status") != "linked" || str(linked, "source") != "EXTERNAL_PROVIDER" || str(linked, "providerId") != provID ||
		str(linked, "clientId") != p+"cid7" {
		t.Fatalf("link: status %q source %q", str(linked, "status"), str(linked, "source"))
	}

	apps = append(apps, k5b7App(t, linked, p+"am1", "ACTIVE"))

	// The same link again sends nothing (the server would answer 409
	// agent.identity.exists); while bound, the kill switch's GATEWAY
	// lever follows the binding's application and suggest is 204.
	if again := agentUnchanged(t, "K5b.7", "agent", "identity", "link", agentID, "--provider", provID, "--client-id", p+"cid7"); str(again, "status") != "unchanged" {
		t.Fatalf("second link: %v", again["status"])
	}

	k5b7Gateway(t, agentID, apps[0])
	k5b7NoSuggestion(t, agentID)

	before := len(requestsOf(t))
	for _, args := range [][]string{
		{"agent", "identity", "link", agentID, "--provider", provID, "--client-id", p + "cid7b"},
		{"agent", "identity", "create-am", agentID, "--agent-type", "AUTONOMOUS", "--secret-file", filepath.Join(t.TempDir(), "x")},
		{"agent", "delete", agentID, "--yes"},
		{"catalog", "item", "delete", agentID, "--yes"},
		{"catalog", "source", "delete", sourceID, "--yes"},
	} {
		if code := agentCode(t, "K5b.7", args...); code != 6 || nonGET(t, before) != 0 {
			t.Fatalf("%s %s on a bound agent: exit %d, %d non-GET; want 6 and none", args[0], args[1], code, nonGET(t, before))
		}
	}

	k5b7Unlink(t, agentID)
	k5b7AppStatus(t, apps[0], "ARCHIVED")

	// link-am to the run's AM agent; unlink keeps the AM agent.
	am := agentConfirmed(t, "K5b.7", 0, "agent", "identity", "link-am", agentID, "--identity-id", amAgentID)
	if str(am, "status") != "linked" || str(am, "source") != "ACCESS_MANAGEMENT" || str(am, "accessManagementClient") != "LINKED" {
		t.Fatalf("link-am: status %q source %q client %q", str(am, "status"), str(am, "source"), str(am, "accessManagementClient"))
	}

	apps = append(apps, k5b7App(t, am, p+"am1", "ACTIVE"))

	if again := agentUnchanged(t, "K5b.7", "agent", "identity", "link-am", agentID, "--identity-id", amAgentID); str(again, "status") != "unchanged" {
		t.Fatalf("second link-am: %v", again["status"])
	}

	if raw := rawJSON(t, agentBase+url.PathEscape(agentID)+"/identity"); str(raw, "accessManagementIdentityId") != amAgentID ||
		str(raw, "accessManagementClient") != "LINKED" {
		t.Fatalf("raw identity after link-am: client %q, identity ours %t", str(raw, "accessManagementClient"), str(raw, "accessManagementIdentityId") == amAgentID)
	}

	k5b7Gateway(t, agentID, apps[1])
	k5b7Unlink(t, agentID)
	k5b7AppStatus(t, apps[1], "ARCHIVED")

	if k5b7AMClient(t, agentID, p+"amag") != amAgentID {
		t.Fatal("the unlink of a linked AM client removed it from Access Management")
	}

	// create-am: the one-time secret goes to the file only; unlink deletes
	// the AM client it created.
	secretFile := filepath.Join(t.TempDir(), "am.secret")
	args := []string{"agent", "identity", "create-am", agentID, "--agent-type", "AUTONOMOUS", "--secret-file", secretFile}
	created := agentConfirmed(t, "K5b.7", 0, args...)

	secret, err := os.ReadFile(secretFile) //nolint:gosec // the test's own temp file
	fi, _ := os.Stat(secretFile)

	if str(created, "status") != "created" || str(created, "source") != "ACCESS_MANAGEMENT" || err != nil || fi.Mode().Perm() != 0o600 || len(secret) == 0 {
		t.Fatalf("create-am: status %q, source %q, secret file err %v", str(created, "status"), str(created, "source"), err)
	}

	value := strings.TrimSpace(string(secret))
	for _, r := range requestsOf(t) {
		if strings.Contains(r.Path+r.Query, value) {
			t.Fatal("the client secret is in the request log")
		}
	}

	raw := rawJSON(t, agentBase+url.PathEscape(agentID)+"/identity")
	if str(raw, "source") != "ACCESS_MANAGEMENT" || str(raw, "accessManagementClient") != "CREATED" {
		t.Fatalf("raw identity read-back: source %q, client %q", str(raw, "source"), str(raw, "accessManagementClient"))
	}

	apps = append(apps, k5b7App(t, created, p+"am1", "ACTIVE"))

	if !k5b7AMAgentNamed(t, amScope, p+"am1") {
		t.Fatal("create-am: no AM agent named after the agent")
	}

	before = len(requestsOf(t))
	if code := agentCode(t, "K5b.7", append(args, "--force")...); code != 6 || nonGET(t, before) != 0 {
		t.Fatalf("create-am on a bound agent: exit %d, %d non-GET", code, nonGET(t, before))
	}

	k5b7Unlink(t, agentID)
	k5b7AppStatus(t, apps[2], "ARCHIVED")

	if k5b7AMAgentNamed(t, amScope, p+"am1") {
		t.Fatal("the unlink of a created AM client left it in Access Management")
	}

	t.Logf("K5b.7 disclosed residue: %d archived dr-e2e application(s) named %s (no purge route)", len(apps), p+"am1")
}

// k5b7Provider creates a run-owned Agent Identity Provider with the
// discovery leaf and deletes it at the end (after the agent's unlink: LIFO).
func k5b7Provider(t *testing.T, p string) string {
	t.Helper()

	prov := agentRun(t, "K5b.7", "identity", "provider", "create", "--name", p+"idp7", "--issuer-url", "https://example.com/"+p+"idp7")

	id := str(prov, "id")
	if id == "" || str(prov, "name") != p+"idp7" {
		t.Fatal("provider create: no run-owned provider")
	}

	t.Cleanup(func() {
		if agentCode(t, "K5b.7", "identity", "provider", "get", id) == 0 {
			_ = agentCode(t, "K5b.7", "identity", "provider", "delete", id, "--confirm", agentToken(t, "identity", "provider", "delete", id))
		}
	})

	return id
}

// k5b7AMAgent creates a run-owned AM agent in the default domain with the
// discovery leaf and deletes it at the end. It returns the id and
// the --am-env/--domain flags of the domain.
func k5b7AMAgent(t *testing.T, p string) (string, []string) {
	t.Helper()

	amEnv, dom := w1AMScope(t)
	w1AllowSegment(t, amEnv)
	w1AllowSegment(t, dom)
	w1RegisterAMAgentSweep(amEnv, dom)

	scope := []string{"--am-env", amEnv, "--domain", dom}
	out := agentRun(t, "K5b.7", append([]string{"identity", "am-agent", "create", "--name", p + "amag", "--agent-type", "AUTONOMOUS",
		"--secret-file", filepath.Join(t.TempDir(), "amag.secret")}, scope...)...)

	id := str(out, "id")
	if id == "" {
		t.Fatal("am-agent create: no id")
	}

	t.Cleanup(func() {
		get := append([]string{"identity", "am-agent", "get", id}, scope...)
		if agentCode(t, "K5b.7", get...) == 0 {
			del := append([]string{"identity", "am-agent", "delete", id}, scope...)
			_ = agentCode(t, "K5b.7", append(del, "--confirm", agentToken(t, del...))...)
		}
	})

	return id, scope
}

// k5b7AMAgentNamed reports whether the AM domain holds an agent named name
// (create-am names the client after the agent; am-clients does not list a
// client bound to an agent).
func k5b7AMAgentNamed(t *testing.T, scope []string, name string) bool {
	t.Helper()

	out := agentRun(t, "K5b.7", append([]string{"identity", "am-agent", "list", "--all"}, scope...)...)
	data, _ := out["data"].([]any)

	for _, d := range data {
		if c, _ := d.(map[string]any); str(c, "name") == name {
			return true
		}
	}

	return false
}

// k5b7AMClient returns the identityId am-clients lists for name ("" when
// absent).
func k5b7AMClient(t *testing.T, agentID, name string) string {
	t.Helper()

	out := agentRun(t, "K5b.7", "agent", "identity", "am-clients", agentID)
	data, _ := out["data"].([]any)

	for _, d := range data {
		if c, _ := d.(map[string]any); str(c, "name") == name {
			id := str(c, "identityId")

			// -o id prints the identityIds (what link-am --identity-id takes).
			r := runCLI(t, "K5b.7", CLIOpts{}, "gctl", "ai", "agent", "identity", "am-clients", agentID, "-o", "id")
			if agentNoSecretText(t, r.Stdout, r.Stderr); r.Code != 0 || !slices.Contains(strings.Fields(r.Stdout), id) {
				t.Fatalf("am-clients -o id: exit %d, the identityId of %s not printed", r.Code, name)
			}

			return id
		}
	}

	return ""
}

// k5b7Unlink runs the dangerous unlink the way an agent does: refused
// without a token (exit 2, nothing sent), confirmed, read back (raw 204),
// then a no-op.
func k5b7Unlink(t *testing.T, agentID string) {
	t.Helper()

	before := len(requestsOf(t))
	if code := agentCode(t, "K5b.7", "agent", "identity", "unlink", agentID); code != 2 || nonGET(t, before) != 0 {
		t.Fatalf("unlink without a token: exit %d, %d non-GET", code, nonGET(t, before))
	}

	if un := agentConfirmed(t, "K5b.7", 0, "agent", "identity", "unlink", agentID); str(un, "status") != "unlinked" {
		t.Fatalf("unlink: %v", un["status"])
	}

	if status, _ := rawGet(t, gammaBase+"/modules/aim/catalog/agents/"+url.PathEscape(agentID)+"/identity"); status != http.StatusNoContent {
		t.Fatalf("raw identity after unlink: %d, want 204", status)
	}

	if again := agentUnchanged(t, "K5b.7", "agent", "identity", "unlink", agentID); str(again, "status") != "unchanged" {
		t.Fatalf("second unlink: %v", again["status"])
	}
}

// k5b7NoSuggestion: suggest on the run's agent (no import) is the raw 204,
// printed as {} (GET only).
func k5b7NoSuggestion(t *testing.T, agentID string) {
	t.Helper()

	if status, _ := rawGet(t, gammaBase+"/modules/aim/catalog/agents/"+url.PathEscape(agentID)+"/identity/suggestion"); status != http.StatusNoContent {
		t.Fatalf("raw suggestion: %d, want 204", status)
	}

	if out := agentRun(t, "K5b.7", "agent", "identity", "suggest", agentID); len(out) != 0 {
		t.Fatalf("suggest on a 204: %d key(s), want none", len(out))
	}
}

// k5b7Gateway: while the agent is bound, agent subscriptions names the
// binding's application (no subscription) and the switch's GATEWAY lever
// targets it (raw: applicationId; CLI: reason NO_SUBSCRIPTIONS).
func k5b7Gateway(t *testing.T, agentID, appID string) {
	t.Helper()

	before := len(requestsOf(t))

	subs := agentRun(t, "K5b.7", "agent", "subscriptions", agentID)
	if app, _ := subs["application"].(map[string]any); str(app, "id") != appID {
		t.Fatal("agent subscriptions: not the binding's application")
	}

	sw := agentRun(t, "K5b.7", "agent", "switch", agentID)
	levers, _ := sw["levers"].([]any)

	var reason string

	for _, l := range levers {
		if lm, _ := l.(map[string]any); str(lm, "lever") == "GATEWAY" {
			reason = str(lm, "reason")
		}
	}

	raw := rawJSON(t, gammaBase+"/modules/aim/catalog/agents/"+url.PathEscape(agentID)+"/switch")
	rawLevers, _ := raw["levers"].([]any)

	var rawApp string

	for _, l := range rawLevers {
		if lm, _ := l.(map[string]any); str(lm, "lever") == "GATEWAY" {
			rawApp = str(lm, "applicationId")
		}
	}

	if reason != "NO_SUBSCRIPTIONS" || rawApp != appID {
		t.Fatalf("switch while bound: GATEWAY reason %q, application ours %t", reason, rawApp == appID)
	}

	if n := nonGET(t, before); n != 0 {
		t.Fatalf("the read leaves sent %d non-GET request(s)", n)
	}
}

// k5b7App checks the gateway application a binding reports: named after
// the agent, in the wanted state. It returns the application id.
func k5b7App(t *testing.T, action map[string]any, name, status string) string {
	t.Helper()

	id := str(action, "applicationId")
	if id == "" {
		t.Fatal("the binding reports no gateway application")
	}

	app := rawJSON(t, v1Base()+"/applications/"+url.PathEscape(id))
	if str(app, "name") != name || str(app, "status") != status {
		t.Fatalf("gateway application: name ours %v, status %q; want %s", str(app, "name") == name, str(app, "status"), status)
	}

	return id
}

func k5b7AppStatus(t *testing.T, id, status string) {
	t.Helper()

	if got := str(rawJSON(t, v1Base()+"/applications/"+url.PathEscape(id)), "status"); got != status {
		t.Fatalf("gateway application after unlink: %q, want %s", got, status)
	}
}
