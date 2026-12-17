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
package agent_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	kt "gravitee.io/gctl/cmd/ai/agent/leafkit/leafkittest"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// TestWP5LeavesAgainstGammafake runs every wp5 read leaf (card parse
// included), the confirmed form of representative writes (set-connection
// through its deploy and DEPLOYED read-back included) and the whole identity
// cycle (link, link-am, create-am, unlink), over a real HTTP client against the
// gammafake replay server (recorded 4.14.3 fixtures plus the synthetic SB
// shapes in routes_{agent,catalog,a2a}.go): the routes, the bearer header and
// the response shapes line up end to end.
func TestWP5LeavesAgainstGammafake(t *testing.T) {
	srv := gammafake.New(t)
	c := client.NewHTTPClient(client.HTTPClientConfig{BaseURL: srv.URL, Token: gammafake.DefaultToken, Version: "test", Hardened: true})

	const (
		agentID  = "9a1c7e52-0000-4000-8000-000000000001"
		sourceID = "9a1c7e52-0000-4000-8000-0000000000aa"
		proxyID  = "9a1c7e52-0000-4000-8000-000000000003"
	)

	dir := t.TempDir()
	cardFile := filepath.Join(dir, "card.json")
	connFile := filepath.Join(dir, "conn.json")

	// The fixture proxy fronts an agent: set-connection keeps its target and
	// sets a bearer (a secret, so the document is always sent).
	for name, content := range map[string]string{
		cardFile: `{"name":"fake","description":"synthetic","version":"1.0.0","url":"https://agents.example.com/a","preferredTransport":"JSONRPC"}`,
		connFile: `{"targetUrl":"str-d019c7","upstreamAuth":{"type":"bearer","token":"synthetic-not-a-secret"}}`,
	} {
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	reads := [][]string{
		{"agent", "list"}, {"agent", "get", agentID}, {"agent", "switch", agentID}, {"agent", "filter-values"},
		{"agent", "lineage", agentID, "--since", "7d"}, {"agent", "subscriptions", agentID},
		{"agent", "identity", "get", agentID}, {"agent", "identity", "suggest", agentID}, {"agent", "identity", "am-clients", agentID},
		{"catalog", "item", "list", "--kind", "mcp-tool"}, {"catalog", "item", "get", agentID},
		{"catalog", "source", "list"}, {"catalog", "source", "get", sourceID}, {"catalog", "source", "templates"},
		{"catalog", "source", "settings"}, {"catalog", "source", "discovered-agents", sourceID},
		{"catalog", "sync-run", "list"}, {"catalog", "sync-run", "list", "--source", sourceID}, {"catalog", "sync-run", "get", sourceID, gammafake.WP5SyntheticRunID},
		{"catalog", "model", "list"}, {"catalog", "model", "list", "--all-providers"}, {"catalog", "model", "list", "--providers"},
		{"catalog", "model", "get", "m-1"}, {"catalog", "price-list", "list"}, {"catalog", "skill", "list"},
		{"catalog", "knowledge", "list"}, {"catalog", "knowledge", "get", "k-1"},
		{"a2a-proxy", "list"}, {"a2a-proxy", "get", proxyID}, {"a2a-proxy", "agent-options"}, {"a2a-proxy", "export", proxyID},
		{"agent", "card", "parse", "-f", cardFile},
	}

	for _, args := range reads {
		res := kt.RunClient(t, c, kt.Opts{}, args...)
		if res.Err != nil {
			t.Fatalf("%v: exit %d: %v", args, res.Code, res.Err)
		}

		if !json.Valid([]byte(res.Out)) {
			t.Fatalf("%v: stdout is not JSON", args)
		}
	}

	if res := kt.RunClient(t, c, kt.Opts{}, "catalog", "skill", "get", "missing"); res.Code != 5 {
		t.Fatalf("skill get of a missing skill: exit %d, want 5", res.Code)
	}

	for _, args := range [][]string{
		{"agent", "create", "--source", sourceID, "--name", "fake"},
		{"catalog", "knowledge", "fetch-remote", "--uri", "https://docs.example.com/a"},
		{"a2a-proxy", "create", "--name", "fake", "--context-path", "/fake", "--agent", agentID},
	} {
		res := kt.RunClient(t, c, kt.Opts{}, args...)
		if res.Err != nil {
			t.Fatalf("%v: exit %d: %v", args, res.Code, res.Err)
		}
	}

	identityCycleAgainstGammafake(t, c, agentID, filepath.Join(dir, "am.secret"))
	lifecycleAgainstGammafake(t, srv, c, agentID, filepath.Join(dir, "patch.yaml"))

	setConn := []string{"a2a-proxy", "set-connection", proxyID, "-f", connFile}
	if res := kt.RunClient(t, c, kt.Opts{}, append(setConn, "--confirm", kt.TokenClient(t, c, kt.Opts{}, setConn...))...); res.Err != nil {
		t.Fatalf("set-connection: exit %d: %v", res.Code, res.Err)
	} else if doc := kt.Doc(t, res.Out); doc["status"] != "connection-set" || doc["deploymentState"] != "DEPLOYED" {
		t.Fatalf("set-connection read-back: %s", res.Out)
	}

	for _, r := range srv.Requests() {
		if !r.HasAuth {
			t.Fatalf("%s was sent without the bearer", r)
		}
	}
}

// identityCycleAgainstGammafake drives every identity write over HTTP
// against the stateful identity routes of the fake (live 4.14.3 shapes,
// spikes WP5-R2): link, link-am and create-am bind and read back, a second
// bind and a delete of the bound agent exit 6 with nothing sent, unlink
// needs a token and is a no-op once unbound. The one-time secret of
// create-am reaches only its 0600 file.
func identityCycleAgainstGammafake(t *testing.T, c client.GraviteeClient, agentID, secretFile string) {
	t.Helper()

	run := func(want int, args ...string) map[string]any {
		t.Helper()

		res := kt.RunClient(t, c, kt.Opts{}, args...)
		if res.Code != want {
			t.Fatalf("%v: exit %d, want %d (%v)", args, res.Code, want, res.Err)
		}

		if strings.Contains(res.Out+res.Stderr, "fake-one-time-secret") {
			t.Fatalf("%v: the one-time secret reached a stream", args)
		}

		if want != 0 {
			return nil
		}

		return kt.Doc(t, res.Out)
	}

	unlink := func() {
		t.Helper()

		args := []string{"agent", "identity", "unlink", agentID}
		run(2, args...)

		if doc := run(0, append(args, "--confirm", kt.TokenClient(t, c, kt.Opts{}, args...))...); doc["status"] != "unlinked" {
			t.Fatalf("unlink: %v", doc)
		}

		if doc := run(0, args...); doc["status"] != "unchanged" {
			t.Fatalf("second unlink: %v", doc)
		}
	}

	if doc := run(0, "agent", "identity", "get", agentID); len(doc) != 0 {
		t.Fatalf("identity of an unbound agent: %v", doc)
	}

	link := []string{"agent", "identity", "link", agentID, "--provider", "idp-1", "--client-id", "client-1"}
	if doc := run(0, link...); doc["status"] != "linked" || doc["providerId"] != "idp-1" || doc["source"] != "EXTERNAL_PROVIDER" {
		t.Fatalf("link: %v", doc)
	}

	if doc := run(0, link...); doc["status"] != "unchanged" {
		t.Fatalf("the same link again: %v", doc)
	}

	run(6, "agent", "identity", "link", agentID, "--provider", "idp-1", "--client-id", "client-2")
	run(6, "agent", "delete", agentID, "--yes")
	unlink()

	if doc := run(0, "agent", "identity", "link-am", agentID, "--identity-id", "am-1"); doc["status"] != "linked" || doc["accessManagementClient"] != "LINKED" {
		t.Fatalf("link-am: %v", doc)
	}

	if doc := run(0, "agent", "identity", "link-am", agentID, "--identity-id", "am-1"); doc["status"] != "unchanged" {
		t.Fatalf("the same link-am again: %v", doc)
	}

	run(6, "agent", "identity", "link-am", agentID, "--identity-id", "am-2")

	unlink()

	createAM := []string{"agent", "identity", "create-am", agentID, "--agent-type", "AUTONOMOUS", "--secret-file", secretFile}
	if doc := run(0, createAM...); doc["status"] != "created" || doc["accessManagementClient"] != "CREATED" {
		t.Fatalf("create-am: %v", doc)
	}

	if data, err := os.ReadFile(secretFile); err != nil || !strings.Contains(string(data), "fake-one-time-secret") { //nolint:gosec // test file
		t.Fatalf("create-am wrote no secret file: %v", err)
	}

	if fi, err := os.Stat(secretFile); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("secret file mode: %v", err)
	}

	run(6, append(createAM, "--force")...)
	unlink()
}

// lifecycleAgainstGammafake drives the catalog lifecycle and the kill switch
// of a fronted agent over HTTP (the fake keeps the live state rules): every
// W/D leaf reads its change back, and its re-run sends nothing.
func lifecycleAgainstGammafake(t *testing.T, srv *gammafake.Server, c client.GraviteeClient, agentID, patchFile string) { //nolint:cyclop,funlen // one scenario, step by step
	t.Helper()

	run := func(want int, args ...string) map[string]any {
		t.Helper()

		res := kt.RunClient(t, c, kt.Opts{}, args...)
		if res.Code != want {
			t.Fatalf("%v: exit %d, want %d (%v)", args, res.Code, want, res.Err)
		}

		if want != 0 {
			return nil
		}

		return kt.Doc(t, res.Out)
	}

	// silent runs args and requires that it sends no write.
	silent := func(want int, args ...string) map[string]any {
		t.Helper()

		before := len(srv.MutatingRequests())
		out := run(want, args...)

		if n := len(srv.MutatingRequests()) - before; n != 0 {
			t.Fatalf("%v sent %d write(s), want none", args, n)
		}

		return out
	}

	confirmed := func(args ...string) map[string]any {
		t.Helper()

		silent(2, args...)

		return run(0, append(args, "--confirm", kt.TokenClient(t, c, kt.Opts{}, args...))...)
	}

	field := func(m map[string]any, path ...string) any {
		var v any = m
		for _, p := range path {
			mm, _ := v.(map[string]any)
			v = mm[p]
		}

		return v
	}

	if err := os.WriteFile(patchFile, []byte("definition:\n  description: v2\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// A proxy created for the agent (the writes above) fronts it.
	if sw := run(0, "agent", "switch", agentID); sw["state"] != "RUNNING" || sw["stored"] != "RUNNING" {
		t.Fatalf("switch of a fronted agent: %v", sw)
	}

	if doc := run(0, "agent", "update", agentID, "-f", patchFile); doc["status"] != "updated" {
		t.Fatalf("update: %v", doc)
	}

	if doc := silent(0, "agent", "update", agentID, "-f", patchFile); doc["status"] != "unchanged" {
		t.Fatalf("second update: %v", doc)
	}

	if got := run(0, "agent", "get", agentID); field(got, "definition", "description") != "v2" {
		t.Fatalf("update read-back: %v", got["definition"])
	}

	for _, step := range []struct{ verb, state, status string }{
		{"publish", "PUBLISHED", "published"}, {"unpublish", "REGISTERED", "unpublished"},
	} {
		if doc := run(0, "agent", step.verb, agentID); doc["status"] != step.status || doc["catalogState"] != step.state {
			t.Fatalf("%s: %v", step.verb, doc)
		}

		if doc := silent(0, "agent", step.verb, agentID); doc["status"] != "unchanged" {
			t.Fatalf("second %s: %v", step.verb, doc)
		}
	}

	if doc := confirmed("agent", "stop", agentID); doc["status"] != "stopped" || field(doc, "switch", "stored") != "STOPPED" {
		t.Fatalf("stop: %v", doc)
	}

	if doc := silent(0, "agent", "stop", agentID); doc["changed"] != false {
		t.Fatalf("second stop: %v", doc)
	}

	if sw := run(0, "agent", "switch", agentID); sw["state"] != "STOPPED" {
		t.Fatalf("switch after stop: %v", sw)
	}

	if doc := confirmed("agent", "start", agentID); doc["status"] != "started" || field(doc, "switch", "stored") != "RUNNING" {
		t.Fatalf("start: %v", doc)
	}

	if doc := silent(0, "agent", "start", agentID); doc["changed"] != false {
		t.Fatalf("second start: %v", doc)
	}

	run(0, "agent", "publish", agentID)

	if doc := confirmed("agent", "retire", agentID); doc["status"] != "retired" || doc["catalogState"] != "RETIRED" {
		t.Fatalf("retire: %v", doc)
	}

	if doc := silent(0, "agent", "retire", agentID); doc["status"] != "unchanged" {
		t.Fatalf("second retire: %v", doc)
	}

	// A retired agent is final: every change exits 6 before any write.
	if err := os.WriteFile(patchFile, []byte("definition:\n  description: v3\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	silent(6, "agent", "publish", agentID)
	silent(6, "agent", "unpublish", agentID)
	silent(6, "agent", "update", agentID, "-f", patchFile)

	// The identity suggestion of an imported agent, and the 204 of others.
	if doc := run(0, "agent", "identity", "suggest", gammafake.WP5SuggestedAgent); doc["clientId"] != "client-5" || field(doc, "provider", "id") != "idp-5" {
		t.Fatalf("suggest: %v", doc)
	}

	if doc := run(0, "agent", "identity", "suggest", agentID); len(doc) != 0 {
		t.Fatalf("suggest without an import: %v", doc)
	}

	if doc := confirmed("agent", "delete", agentID); doc["status"] != "deleted" {
		t.Fatalf("delete: %v", doc)
	}

	run(5, "agent", "get", agentID)
}

// TestAgentItemsAgainstGammafake (V-WP5R1-06): the fake answers an agent on
// the generic item route as the live server does (kind agent, same id,
// K5b.7), a created agent reads back the sourceId asked for, and the item
// delete guard on a bound agent runs over HTTP: exit 6, nothing sent, also
// on --dry-run; once unbound the item delete plans the agent.
func TestAgentItemsAgainstGammafake(t *testing.T) {
	srv := gammafake.New(t)
	c := client.NewHTTPClient(client.HTTPClientConfig{BaseURL: srv.URL, Token: gammafake.DefaultToken, Version: "test", Hardened: true})

	const sourceID = "9a1c7e52-0000-4000-8000-0000000000bb"

	created := kt.RunClient(t, c, kt.Opts{}, "agent", "create", "--source", sourceID, "--name", "items")
	if created.Err != nil || kt.Doc(t, created.Out)["sourceId"] != sourceID {
		t.Fatalf("agent create read-back: %v %s", created.Err, created.Out)
	}

	id, _ := kt.Doc(t, created.Out)["id"].(string)

	item := kt.RunClient(t, c, kt.Opts{}, "catalog", "item", "get", id)
	if doc := kt.Doc(t, item.Out); item.Err != nil || doc["id"] != id || doc["kind"] != "agent" || doc["sourceId"] != sourceID {
		t.Fatalf("item get of the agent: %v %s", item.Err, item.Out)
	}

	link := []string{"agent", "identity", "link", id, "--provider", "idp-1", "--client-id", "client-1"}
	if res := kt.RunClient(t, c, kt.Opts{}, link...); res.Err != nil {
		t.Fatalf("link: %v", res.Err)
	}

	before := len(srv.MutatingRequests())

	for _, args := range [][]string{
		{"catalog", "item", "delete", id, "--dry-run"}, {"catalog", "item", "delete", id, "--yes"},
	} {
		if res := kt.RunClient(t, c, kt.Opts{}, args...); res.Code != 6 {
			t.Fatalf("%v on a bound agent: exit %d, want 6 (%v)", args, res.Code, res.Err)
		}
	}

	if n := len(srv.MutatingRequests()) - before; n != 0 {
		t.Fatalf("the refused item delete sent %d write(s)", n)
	}

	unlink := []string{"agent", "identity", "unlink", id}
	if res := kt.RunClient(t, c, kt.Opts{}, append(unlink, "--confirm", kt.TokenClient(t, c, kt.Opts{}, unlink...))...); res.Err != nil {
		t.Fatalf("unlink: %v", res.Err)
	}

	if res := kt.RunClient(t, c, kt.Opts{}, "catalog", "item", "delete", id, "--dry-run"); res.Err != nil {
		t.Fatalf("item delete of the unbound agent: exit %d: %v", res.Code, res.Err)
	}
}
