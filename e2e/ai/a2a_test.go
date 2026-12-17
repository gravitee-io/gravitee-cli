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
	"net/url"
	"strings"
	"testing"
)

// K5b.2 (G0-write +): create → get → set-connection (twice: the second
// sends nothing) → DEPLOYED → deploy (no-op) → export (redacted) →
// duplicate → import / reimport from the export → delete everything.
func TestK5b2_A2AProxyLifecycle(t *testing.T) { //nolint:cyclop // one live scenario, checked step by step
	requireWrite(t)

	p := runPrefix()
	base := gammaBase + "/modules/aim/a2a-proxies/"

	created := agentRun(t, "K5b.2", "a2a-proxy", "create", "--name", p+"a2a1", "--context-path", "/"+p+"a2a1",
		"--target-url", "https://example.com/.well-known/agent-card.json")
	id := str(created, "id")

	if str(created, "status") != "created" || str(created, "contextPath") != "/"+p+"a2a1" {
		t.Fatalf("create: %v %v", created["status"], created["contextPath"])
	}

	t.Cleanup(func() { agentDeleteProxy(t, id) })

	got := agentRun(t, "K5b.2", "a2a-proxy", "get", id)
	if str(got, "name") != p+"a2a1" {
		t.Fatal("get")
	}

	// Without -f the proxy gets an API key plan, never a keyless one.
	for _, pl := range asSlice(got["plans"]) {
		if m, _ := pl.(map[string]any); m != nil {
			if sec, _ := m["security"].(map[string]any); str(sec, "type") != "API_KEY" {
				t.Fatalf("default plan security %q, want API_KEY", str(sec, "type"))
			}
		}
	}

	// A synthetic credential: it must never come back in any output.
	const secret = "dr-e2e-synthetic-upstream-token"

	conn := agentFile(t, "conn.yaml", "targetUrl: https://example.com/a2a/"+p+"v2\nupstreamAuth:\n  type: bearer\n  bearer:\n    token: "+secret+"\n")
	set := agentConfirmed(t, "K5b.2", 0, "a2a-proxy", "set-connection", id, "-f", conn)

	if str(set, "status") != "connection-set" || str(set, "deploymentState") != "DEPLOYED" || str(set, "upstreamAuthType") != "bearer" {
		t.Fatalf("set-connection read-back: %v %v %v", set["status"], set["deploymentState"], set["upstreamAuthType"])
	}

	// The same document again carries a secret: it is planned again (never
	// "unchanged"), so without a token it exits 2 and sends nothing.
	before := len(requestsOf(t))
	if code := agentCode(t, "K5b.2", "a2a-proxy", "set-connection", id, "-f", conn); code != 2 || nonGET(t, before) != 0 {
		t.Fatalf("set-connection re-run with a secret: exit %d, non-GET %d; want 2 and none", code, nonGET(t, before))
	}

	agentUnchanged(t, "K5b.2", "a2a-proxy", "deploy", id)

	exported := runCLI(t, "K5b.2", CLIOpts{}, "gctl", "ai", "a2a-proxy", "export", id, "-o", "json")
	if exported.Code != 0 || strings.Contains(exported.Stdout, secret) || !strings.Contains(exported.Stdout, "********") {
		t.Fatalf("export: exit %d; the upstream token must be masked", exported.Code)
	}

	assertNoSecrets(t, exported.Stdout, exported.Stderr)

	// The masked export cannot be re-imported as is (exit 2, nothing sent).
	maskedFile := agentFile(t, "masked.json", exported.Stdout)
	before = len(requestsOf(t))

	if code := agentCode(t, "K5b.2", "a2a-proxy", "import", "-f", maskedFile); code != 2 || len(requestsOf(t)) != before {
		t.Fatalf("import of a masked export: exit %d", code)
	}

	// Import a copy: the export, renamed, under a new path, without the
	// (masked) upstream credential.
	var doc map[string]any
	if err := json.Unmarshal([]byte(exported.Stdout), &doc); err != nil {
		t.Fatal("export is not JSON")
	}

	api, _ := doc["api"].(map[string]any)
	api["name"] = p + "a2a3"
	delete(api, "id")

	listeners, _ := api["listeners"].([]any)
	l0, _ := listeners[0].(map[string]any)
	paths, _ := l0["paths"].([]any)
	path0, _ := paths[0].(map[string]any)
	path0["path"] = "/" + p + "a2a3/"

	groups, _ := api["endpointGroups"].([]any)
	g0, _ := groups[0].(map[string]any)
	eps, _ := g0["endpoints"].([]any)
	e0, _ := eps[0].(map[string]any)
	cfg, _ := e0["configuration"].(map[string]any)
	delete(cfg, "upstreamAuth")

	doc["gamma"] = map[string]any{"entityId": "a2a-proxy." + p + "a2a3"}

	for _, pl := range asSlice(doc["plans"]) {
		if m, ok := pl.(map[string]any); ok {
			delete(m, "id")
			delete(m, "apiId")
		}
	}

	importDoc, _ := json.Marshal(doc)
	importFile := agentFile(t, "import.json", string(importDoc))

	imported := agentConfirmed(t, "K5b.2", 1, "a2a-proxy", "import", "-f", importFile)
	importedID := str(imported, "id")

	if str(imported, "status") != "imported" || str(imported, "name") != p+"a2a3" {
		t.Fatalf("import: %v %v", imported["status"], imported["name"])
	}

	t.Cleanup(func() { agentDeleteProxy(t, importedID) })

	cfg["target"] = "https://example.com/a2a/" + p + "reimported"
	reimportDoc, _ := json.Marshal(doc)
	reimportFile := agentFile(t, "reimport.json", string(reimportDoc))

	re := agentConfirmed(t, "K5b.2", 1, "a2a-proxy", "reimport", importedID, "-f", reimportFile)
	if str(re, "status") != "reimported" || str(re, "targetUrl") != "https://example.com/a2a/"+p+"reimported" {
		t.Fatalf("reimport read-back: %v %v", re["status"], re["targetUrl"])
	}

	dup := agentConfirmed(t, "K5b.2", 1, "a2a-proxy", "duplicate", id, "--context-path", "/"+p+"a2a1dup")
	dupID := str(dup, "id")

	// The copy is this run's (it keeps the source's prefixed name): let the
	// fence know its id before it is deleted.
	if !strings.HasPrefix(str(dup, "name"), p) {
		t.Fatalf("the duplicate is not named with the run prefix")
	}

	proxy.Register(dupID)
	t.Cleanup(func() { agentDeleteProxy(t, dupID) })

	for _, pid := range []string{dupID, importedID, id} {
		if del := agentConfirmed(t, "K5b.2", 0, "a2a-proxy", "delete", pid); str(del, "status") != "deleted" {
			t.Fatalf("delete: %v", del["status"])
		}

		agentGone(t, base+url.PathEscape(pid))
	}
}

func asSlice(v any) []any {
	s, _ := v.([]any)

	return s
}

// agentDeleteProxy is a cleanup: deletes the proxy when it still exists.
func agentDeleteProxy(t *testing.T, id string) {
	t.Helper()

	if id == "" || agentCode(t, "cleanup", "a2a-proxy", "get", id) != 0 {
		return
	}

	_ = agentCode(t, "cleanup", "a2a-proxy", "delete", id, "--confirm", agentToken(t, "a2a-proxy", "delete", id))
}
