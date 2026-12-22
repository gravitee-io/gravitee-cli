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

package a2aproxy_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/a2aproxy"
	kt "gravitee.io/gctl/cmd/ai/agent/leafkit/leafkittest"
	"gravitee.io/gctl/internal/clierr"
)

// Fixture shapes follow the live keys recorded by a live probe;
// every value is synthetic.

const (
	proxies = kt.AIM + "/a2a-proxies"
	general = kt.AIM + "/deployable/p-1/general"
	deploys = kt.V2 + "/apis/p-1/deployments"
)

func proxyJSON(id, target, status string) string {
	return kt.Sprintf(`{"id":%q,"name":"demo","contextPath":"/demo","targetUrl":%q,"status":%q,
		"connectionUrl":"https://gw.example.com/demo","upstreamAuth":{"type":"bearer","bearer":{"token":"stored-raw-token-1"}},
		"plans":[{"id":"pl-1","name":"Default Keyless Plan","security":{"type":"KEY_LESS"},"validation":"MANUAL","status":"PUBLISHED"}]}`,
		id, target, status)
}

func generalJSON(state string) string {
	return kt.Sprintf(`{"id":"p-1","deploymentState":%q,"lifecycleState":"CREATED"}`, state)
}

func writeFile(t *testing.T, name, content string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

func run(t *testing.T, fk *kt.Fake, args ...string) kt.Result {
	t.Helper()

	return kt.Run(t, fk, kt.Opts{}, args...)
}

func TestListIsZeroBasedOnTheServer(t *testing.T) {
	fk := kt.New().On("GET", proxies+`\?.*`, kt.OK(`{"content":[`+proxyJSON("p-1", "https://a.example.com", "RUNNING")+`],"pageElements":1,"pageNumber":0,"totalElements":1}`))
	if res := run(t, fk, "a2a-proxy", "list", "--page", "1", "--per-page", "5"); res.Err != nil {
		t.Fatal(res.Err)
	}

	kt.WantCalls(t, fk, "GET "+proxies+"?page=0&perPage=5")
}

func TestGetAndExportRedactTheUpstreamCredential(t *testing.T) {
	fk := kt.New().On("GET", proxies+"/p-1", kt.OK(proxyJSON("p-1", "https://a.example.com", "RUNNING")))

	res := run(t, fk, "a2a-proxy", "get", "p-1")
	if strings.Contains(res.Out, "stored-raw-token-1") {
		t.Fatal("get printed the upstream bearer token")
	}

	export := `{"api":{"endpointGroups":[{"endpoints":[{"configuration":{"target":"https://u:pw-123456@a.example.com","upstreamAuth":{"type":"bearer","bearer":{"token":"stored-raw-token-1"}}}}]}]}}`
	fk = kt.New().On("GET", proxies+"/p-1/_export", kt.OK(export))

	res = run(t, fk, "a2a-proxy", "export", "p-1")
	if strings.Contains(res.Out, "stored-raw-token-1") || strings.Contains(res.Out, "pw-123456") {
		t.Fatalf("export leaked a credential: %s", res.Out)
	}

	out := filepath.Join(t.TempDir(), "export.json")
	fk = kt.New().On("GET", proxies+"/p-1/_export", kt.OK(export))

	res = run(t, fk, "a2a-proxy", "export", "p-1", "-f", out)
	if res.Err != nil || kt.Doc(t, res.Out)["path"] != out {
		t.Fatalf("export -f: %v %s", res.Err, res.Out)
	}

	data, _ := os.ReadFile(out) //nolint:gosec // test file
	fi, _ := os.Stat(out)

	if strings.Contains(string(data), "stored-raw-token-1") || fi.Mode().Perm() != 0o600 {
		t.Fatalf("export file: mode %v, leak %t", fi.Mode().Perm(), strings.Contains(string(data), "stored-raw-token-1"))
	}

	if res := run(t, kt.New().On("GET", proxies+"/p-1/_export", kt.OK(export)), "a2a-proxy", "export", "p-1", "-f", out); res.Code != 2 {
		t.Fatalf("export over an existing file without --force: exit %d", res.Code)
	}
}

const agentSwitch = kt.AIM + "/catalog/agents/ag-1/switch"

func createFake() *kt.Fake {
	return createFakeWith(`{"state":"NO_LEVER","stored":"RUNNING","levers":[]}`)
}

func createFakeWith(switchJSON string) *kt.Fake {
	return kt.New().
		On("GET", agentSwitch, kt.OK(switchJSON)).
		On("GET", proxies+"/_agent-options", kt.OK(`[{"id":"ag-1","name":"billing","endpointUrls":["https://agents.example.com/billing"]}]`)).
		On("POST", proxies+"/_verify/paths", kt.OK(`{"ok":true}`)).
		On("POST", proxies, kt.OK(`{"id":"p-1"}`)).
		On("GET", proxies+"/p-1", kt.OK(proxyJSON("p-1", "https://agents.example.com/billing", "RUNNING"))).
		On("GET", general, kt.OK(generalJSON("DEPLOYED")))
}

func TestCreateFrontsAnAgentAfterThePathCheck(t *testing.T) {
	args := []string{"a2a-proxy", "create", "--name", "billing", "--context-path", "/billing", "--agent", "ag-1"}

	kt.CheckFlow(t, kt.Flow{
		Name: "create", Args: args, Setup: createFake, WantStatus: "created",
		// The path check is a POST that stores nothing; it runs while
		// planning, so a dry run makes it too.
		Preflight:    []string{"POST " + proxies + "/_verify/paths"},
		WantMutating: []string{"POST " + proxies + "/_verify/paths", "POST " + proxies},
	})

	fk := createFake()
	if res := run(t, fk, args...); res.Err != nil {
		t.Fatal(res.Err)
	}

	verify, create := fk.Bodies[0], fk.Bodies[1]
	if !reflect.DeepEqual(verify, map[string]any{"paths": []any{map[string]any{"path": "/billing"}}}) {
		t.Fatalf("verify body = %v", verify)
	}

	body, _ := create.(map[string]any)
	if body["agentId"] != "ag-1" || body["targetUrl"] != "https://agents.example.com/billing" || body["contextPath"] != "/billing" {
		t.Fatalf("create body = %v", body)
	}

	plans, _ := body["plans"].([]any)
	if len(plans) != 1 {
		t.Fatalf("create sends one default plan, got %v", body["plans"])
	}
}

func TestCreateRefusals(t *testing.T) {
	fk := kt.New().On("POST", proxies+"/_verify/paths", kt.OK(`{"ok":false}`))
	if res := run(t, fk, "a2a-proxy", "create", "--name", "x", "--context-path", "/x", "--target-url", "https://a.example.com"); res.Code != 6 ||
		strings.Join(fk.Mutating(), ",") != "POST "+proxies+"/_verify/paths" {
		t.Fatalf("a taken path: exit %d, mutating %v; want 6 and only the check", res.Code, fk.Mutating())
	}

	for _, args := range [][]string{
		{"--name", "x"},
		{"--name", "x", "--context-path", "x", "--target-url", "https://a.example.com"},
		{"--name", "x", "--context-path", "/x"},
		{"--name", "x", "--context-path", "/x", "--target-url", "ftp://a.example.com"},
		{"--name", "x", "--context-path", "/x", "--target-url", "https://u:p@a.example.com"},
		{"-f", writeFile(t, "c.yaml", "name: x\n"), "--name", "y"},
		// An id flag given empty (an unset shell variable) is refused, not
		// read as "no agent".
		{"--name", "x", "--context-path", "/x", "--target-url", "https://a.example.com", "--agent", ""},
		{"--name", "x", "--context-path", "/x", "--target-url", "https://a.example.com", "--agent", " "},
		{"--name", "", "--context-path", "/x", "--target-url", "https://a.example.com"},
	} {
		fk = kt.New()
		if res := run(t, fk, append([]string{"a2a-proxy", "create"}, args...)...); res.Code != 2 || len(fk.Calls()) != 0 {
			t.Fatalf("create %v: exit %d, calls %v", args, res.Code, fk.Calls())
		}
	}

	fk = createFake()
	if res := run(t, fk, "a2a-proxy", "create", "--name", "x", "--context-path", "/x", "--agent", "ag-unknown"); res.Code != 5 || len(fk.Mutating()) != 0 {
		t.Fatalf("an agent that cannot be fronted: exit %d, mutating %v", res.Code, fk.Mutating())
	}
}

func connFake(after, state string) func() *kt.Fake {
	const stored = "https://a.example.com"

	return func() *kt.Fake {
		return kt.New().
			On("GET", proxies+"/p-1", kt.OK(proxyJSON("p-1", stored, "RUNNING")), kt.OK(proxyJSON("p-1", after, "RUNNING"))).
			On("PUT", proxies+"/p-1/connection", kt.OK(proxyJSON("p-1", after, "RUNNING"))).
			On("POST", deploys, kt.OK("")).
			On("GET", general, kt.OK(generalJSON(state)))
	}
}

func TestSetConnectionIsDangerousDeploysAndReadsBack(t *testing.T) {
	doc := writeFile(t, "c.yaml", "targetUrl: https://b.example.com\nupstreamAuth:\n  type: bearer\n  bearer:\n    token: new-raw-token-2\n")

	kt.CheckFlow(t, kt.Flow{
		Name: "set-connection", Dangerous: true, Args: []string{"a2a-proxy", "set-connection", "p-1", "-f", doc},
		Setup:        connFake("https://b.example.com", "DEPLOYED"),
		WantMutating: []string{"PUT " + proxies + "/p-1/connection", "POST " + deploys}, WantStatus: "connection-set",
	})

	// --no-deploy sends the PUT only.
	setup := connFake("https://b.example.com", "NEED_REDEPLOY")
	token := kt.Token(t, setup(), kt.Opts{}, "a2a-proxy", "set-connection", "p-1", "-f", doc, "--no-deploy")
	fk := setup()

	res := run(t, fk, "a2a-proxy", "set-connection", "p-1", "-f", doc, "--no-deploy", "--confirm", token)
	if res.Err != nil || strings.Join(fk.Mutating(), ",") != "PUT "+proxies+"/p-1/connection" {
		t.Fatalf("--no-deploy: %v, mutating %v", res.Err, fk.Mutating())
	}

	if strings.Contains(res.Out+res.Stderr, "new-raw-token-2") {
		t.Fatal("the new credential reached the output")
	}

	// The same document as stored, secrets included, is still planned and
	// sent: "unchanged" must never tell that a guessed secret equals the
	// stored one.
	same := writeFile(t, "same.yaml", "targetUrl: https://a.example.com\nupstreamAuth:\n  type: bearer\n  bearer:\n    token: stored-raw-token-1\n")
	fk = connFake("", "DEPLOYED")()

	res = run(t, fk, "a2a-proxy", "set-connection", "p-1", "-f", same)
	if d, _ := clierr.Classify(res.Err).Details.(map[string]any); res.Code != 2 || len(fk.Mutating()) != 0 || d["reason"] != "confirmation-required" {
		t.Fatalf("a document with a secret equal to the stored one: exit %d, mutating %v; want a plan (exit 2)", res.Code, fk.Mutating())
	}

	// A document without a secret that equals the stored connection sends
	// nothing.
	plain := writeFile(t, "plain.yaml", "targetUrl: https://a.example.com\nupstreamAuth:\n  type: none\n")
	fk = kt.New().On("GET", proxies+"/p-1", kt.OK(kt.Sprintf(`{"id":"p-1","targetUrl":"https://a.example.com","upstreamAuth":{"type":"none"}}`)))

	if res := run(t, fk, "a2a-proxy", "set-connection", "p-1", "-f", plain); res.Err != nil || len(fk.Mutating()) != 0 || kt.Doc(t, res.Out)["status"] != "unchanged" {
		t.Fatalf("unchanged connection: err %v, mutating %v", res.Err, fk.Mutating())
	}

	// A read-back target that is not the one sent is exit 6.
	setup = connFake("https://a.example.com", "DEPLOYED")
	token = kt.Token(t, setup(), kt.Opts{}, "a2a-proxy", "set-connection", "p-1", "-f", doc)

	if res := run(t, setup(), "a2a-proxy", "set-connection", "p-1", "-f", doc, "--confirm", token); res.Code != 6 {
		t.Fatalf("read-back mismatch: exit %d, want 6", res.Code)
	}

	for _, content := range []string{
		"upstreamAuth:\n  type: bearer\n",
		"targetUrl: https://b.example.com\nname: other\n",
		"targetUrl: https://b.example.com\nupstreamAuth:\n  type: bearer\n  bearer:\n    token: '********'\n",
	} {
		fk = kt.New()
		if res := run(t, fk, "a2a-proxy", "set-connection", "p-1", "-f", writeFile(t, "bad.yaml", content), "--yes"); res.Code != 2 || len(fk.Mutating()) != 0 {
			t.Fatalf("bad connection %q: exit %d, mutating %v", content, res.Code, fk.Mutating())
		}
	}
}

func TestDeployReadsTheStateBack(t *testing.T) {
	defer a2aproxy.SetDeployWait(0)()

	setup := func() *kt.Fake {
		return kt.New().On("GET", proxies+"/p-1", kt.OK(proxyJSON("p-1", "https://a.example.com", "RUNNING"))).
			On("GET", general, kt.OK(generalJSON("NEED_REDEPLOY")), kt.OK(generalJSON("DEPLOYED"))).
			On("POST", deploys, kt.OK(""))
	}

	kt.CheckFlow(t, kt.Flow{
		Name: "deploy", Args: []string{"a2a-proxy", "deploy", "p-1"}, Setup: setup,
		WantMutating: []string{"POST " + deploys}, WantStatus: "deployed",
	})

	fk := setup()
	if res := run(t, fk, "a2a-proxy", "deploy", "p-1", "--label", strings.Repeat("x", 40)); res.Err != nil {
		t.Fatal(res.Err)
	}

	body, _ := fk.Bodies[0].(map[string]any)
	if label, _ := body["deploymentLabel"].(string); len(label) != 32 {
		t.Fatalf("label length %d, want 32", len(label))
	}

	fk = kt.New().On("GET", proxies+"/p-1", kt.OK(proxyJSON("p-1", "x", "RUNNING"))).On("GET", general, kt.OK(generalJSON("DEPLOYED")))
	if res := run(t, fk, "a2a-proxy", "deploy", "p-1"); res.Err != nil || len(fk.Mutating()) != 0 {
		t.Fatalf("deploy of a DEPLOYED proxy: err %v, mutating %v", res.Err, fk.Mutating())
	}

	stuck := func() *kt.Fake {
		return kt.New().On("GET", proxies+"/p-1", kt.OK(proxyJSON("p-1", "x", "RUNNING"))).
			On("GET", general, kt.OK(generalJSON("NEED_REDEPLOY"))).On("POST", deploys, kt.OK(""))
	}
	if res := run(t, stuck(), "a2a-proxy", "deploy", "p-1"); res.Code != 6 {
		t.Fatalf("deploy whose state stays NEED_REDEPLOY: exit %d, want 6", res.Code)
	}

	fk = kt.New().On("GET", proxies+"/p-9", kt.Status(404, `{}`))
	if res := run(t, fk, "a2a-proxy", "deploy", "p-9"); res.Code != 5 || len(fk.Mutating()) != 0 {
		t.Fatalf("deploy of an unknown A2A proxy: exit %d, mutating %v", res.Code, fk.Mutating())
	}
}

func TestDeleteImportReimportDuplicate(t *testing.T) {
	kt.CheckFlow(t, kt.Flow{
		Name: "delete", Dangerous: true, Args: []string{"a2a-proxy", "delete", "p-1"},
		Setup: func() *kt.Fake {
			return kt.New().On("GET", proxies+"/p-1", kt.OK(proxyJSON("p-1", "x", "RUNNING")), kt.Status(404, `{}`)).
				On("DELETE", proxies+"/p-1", kt.OK(""))
		},
		WantMutating: []string{"DELETE " + proxies + "/p-1"}, WantStatus: "deleted",
	})

	export := writeFile(t, "export.json", `{"api":{"name":"copy","listeners":[{"paths":[{"path":"/copy/"}]}]},"plans":[]}`)
	preview := `{"name":"copy","contextPath":"/copy","targetUrl":"https://a.example.com","plans":[],"upstreamAuthProvided":true}`

	kt.CheckFlow(t, kt.Flow{
		Name: "import", Args: []string{"a2a-proxy", "import", "-f", export},
		Setup: func() *kt.Fake {
			return kt.New().On("POST", proxies+"/_import/preview", kt.OK(preview)).
				On("POST", proxies+"/_import/definition", kt.OK(`{"id":"p-1"}`)).
				On("GET", proxies+"/p-1", kt.OK(proxyJSON("p-1", "x", "STOPPED"))).On("GET", general, kt.OK(generalJSON("DEPLOYED")))
		},
		Preflight:    []string{"POST " + proxies + "/_import/preview"},
		WantMutating: []string{"POST " + proxies + "/_import/preview", "POST " + proxies + "/_import/definition"}, WantStatus: "imported",
	})

	fk := kt.New().On("POST", proxies+"/_import/preview", kt.OK(preview))

	res := run(t, fk, "a2a-proxy", "import", "-f", export, "--dry-run")
	if sent, ok := fk.Bodies[0].(map[string]any); !ok || sent["api"] == nil {
		t.Fatalf("the preview must send the document as a JSON object, got %T", fk.Bodies[0])
	}

	if !strings.Contains(res.Out, "upstream credentials") {
		t.Fatalf("the import plan must summarise the preview: %s", res.Out)
	}

	kt.CheckFlow(t, kt.Flow{
		Name: "reimport", Dangerous: true, Args: []string{"a2a-proxy", "reimport", "p-1", "-f", export},
		Setup: func() *kt.Fake {
			return kt.New().On("GET", proxies+"/p-1", kt.OK(proxyJSON("p-1", "x", "RUNNING"))).
				On("POST", proxies+"/p-1/_import/preview", kt.OK(preview)).
				On("PUT", proxies+"/p-1/_import/definition", kt.OK(`{"id":"p-1"}`)).On("GET", general, kt.OK(generalJSON("NEED_REDEPLOY")))
		},
		Preflight:    []string{"POST " + proxies + "/p-1/_import/preview"},
		WantMutating: []string{"POST " + proxies + "/p-1/_import/preview", "PUT " + proxies + "/p-1/_import/definition"}, WantStatus: "reimported",
	})

	masked := writeFile(t, "masked.json", `{"api":{"endpointGroups":[{"endpoints":[{"configuration":{"upstreamAuth":{"bearer":{"token":"********"}}}}]}]}}`)
	for _, args := range [][]string{{"import", "-f", masked}, {"reimport", "p-1", "-f", masked}} {
		fk = kt.New()
		if res := run(t, fk, append([]string{"a2a-proxy"}, args...)...); res.Code != 2 || len(fk.Calls()) != 0 {
			t.Fatalf("%v with a masked secret: exit %d, calls %v", args, res.Code, fk.Calls())
		}
	}

	// The source proxy has a KEY_LESS plan: the copy is dangerous.
	kt.CheckFlow(t, kt.Flow{
		Name: "duplicate", Dangerous: true, Args: []string{"a2a-proxy", "duplicate", "p-1", "--context-path", "/copy"},
		Setup: func() *kt.Fake {
			return kt.New().On("GET", proxies+"/p-1", kt.OK(proxyJSON("p-1", "x", "RUNNING"))).
				On("POST", proxies+"/_verify/paths", kt.OK(`{"ok":true}`)).
				On("POST", proxies+"/p-1/_duplicate", kt.OK(`{"id":"p-2"}`)).
				On("GET", proxies+"/p-2", kt.OK(proxyJSON("p-2", "x", "STOPPED"))).
				On("GET", kt.AIM+"/deployable/p-2/general", kt.OK(generalJSON("NEED_REDEPLOY")))
		},
		Preflight:    []string{"POST " + proxies + "/_verify/paths"},
		WantMutating: []string{"POST " + proxies + "/_verify/paths", "POST " + proxies + "/p-1/_duplicate"}, WantStatus: "duplicated",
	})
}

func TestAgentOptionsIsAnUnpagedList(t *testing.T) {
	fk := kt.New().On("GET", proxies+"/_agent-options", kt.OK(`[{"id":"a","name":"x","endpointUrls":[]},{"id":"b","name":"y","endpointUrls":[]}]`))

	res := run(t, fk, "a2a-proxy", "agent-options")

	var env struct {
		Data       []json.RawMessage `json:"data"`
		Pagination struct {
			TotalCount int `json:"totalCount"`
		} `json:"pagination"`
	}

	if err := json.Unmarshal([]byte(res.Out), &env); err != nil || len(env.Data) != 2 || env.Pagination.TotalCount != 2 {
		t.Fatalf("agent-options = %s", res.Out)
	}

	if res := run(t, kt.New(), "a2a-proxy", "agent-options", "--page", "2"); res.Code != 2 {
		t.Fatalf("an unpaged list takes no --page: exit %d", res.Code)
	}
}

// planOf runs args with --dry-run and decodes the plan.
func planOf(t *testing.T, fk *kt.Fake, args ...string) map[string]any {
	t.Helper()

	res := run(t, fk, append(args, "--dry-run")...)
	if res.Err != nil {
		t.Fatalf("dry run %v: exit %d: %v", args, res.Code, res.Err)
	}

	return kt.Doc(t, res.Out)
}

func notes(plan map[string]any) string {
	return fmt.Sprint(plan["notes"])
}

// Without -f a create gets an API key plan and stays a write; --keyless,
// or a -f / import document with a KEY_LESS plan, plans as dangerous; a
// duplicate of an API key proxy stays a write.
func TestKeylessPlansAreDangerous(t *testing.T) {
	base := []string{"a2a-proxy", "create", "--name", "billing", "--context-path", "/billing", "--agent", "ag-1"}

	fk := createFake()
	if res := run(t, fk, base...); res.Err != nil {
		t.Fatal(res.Err)
	}

	body, _ := fk.Bodies[1].(map[string]any)
	plans, _ := body["plans"].([]any)
	plan, _ := plans[0].(map[string]any)

	if sec, _ := plan["security"].(map[string]any); len(plans) != 1 || sec["type"] != "API_KEY" {
		t.Fatalf("the default plan must be an API key plan, got %v", body["plans"])
	}

	if p := planOf(t, createFake(), base...); p["tier"] != "write" {
		t.Fatalf("default create plans as %v, want write", p["tier"])
	}

	kt.CheckFlow(t, kt.Flow{
		Name: "create --keyless", Dangerous: true, Args: append(append([]string{}, base...), "--keyless"), Setup: createFake,
		WantStatus:   "created",
		Preflight:    []string{"POST " + proxies + "/_verify/paths"},
		WantMutating: []string{"POST " + proxies + "/_verify/paths", "POST " + proxies},
	})

	if p := planOf(t, createFake(), append(base, "--keyless")...); p["tier"] != "dangerous" || !strings.Contains(notes(p), "KEY_LESS") {
		t.Fatalf("create --keyless plan: tier %v, notes %s", p["tier"], notes(p))
	}

	keylessDoc := writeFile(t, "k.yaml", "name: x\ncontextPath: /x\ntargetUrl: https://a.example.com\nplans:\n- name: open\n  security:\n    type: KEY_LESS\n")
	if p := planOf(t, createFake(), "a2a-proxy", "create", "-f", keylessDoc); p["tier"] != "dangerous" {
		t.Fatalf("create -f with a KEY_LESS plan: tier %v", p["tier"])
	}

	keyDoc := writeFile(t, "a.yaml", "name: x\ncontextPath: /x\ntargetUrl: https://a.example.com\nplans:\n- name: key\n  security:\n    type: API_KEY\n")
	if p := planOf(t, createFake(), "a2a-proxy", "create", "-f", keyDoc); p["tier"] != "write" {
		t.Fatalf("create -f with an API key plan: tier %v", p["tier"])
	}

	preview := `{"name":"copy","contextPath":"/copy","targetUrl":"https://a.example.com","plans":[]}`
	importDoc := writeFile(t, "export.json", `{"api":{"name":"copy"},"plans":[{"name":"open","security":{"type":"KEY_LESS"}}]}`)

	if p := planOf(t, kt.New().On("POST", proxies+"/_import/preview", kt.OK(preview)), "a2a-proxy", "import", "-f", importDoc); p["tier"] != "dangerous" {
		t.Fatalf("import of a KEY_LESS plan: tier %v", p["tier"])
	}

	keyed := strings.Replace(proxyJSON("p-1", "https://a.example.com", "RUNNING"), `"type":"KEY_LESS"`, `"type":"API_KEY"`, 1)
	dup := kt.New().On("GET", proxies+"/p-1", kt.OK(keyed)).On("POST", proxies+"/_verify/paths", kt.OK(`{"ok":true}`))

	if p := planOf(t, dup, "a2a-proxy", "duplicate", "p-1", "--context-path", "/copy"); p["tier"] != "write" {
		t.Fatalf("duplicate of an API key proxy: tier %v", p["tier"])
	}
}

// A create that fronts a stopped agent is refused before any mutating
// call (the server would accept it).
func TestCreateRefusesAStoppedAgent(t *testing.T) {
	for _, args := range [][]string{
		{"a2a-proxy", "create", "--name", "x", "--context-path", "/x", "--agent", "ag-1"},
		{"a2a-proxy", "create", "-f", writeFile(t, "c.yaml", "name: x\ncontextPath: /x\nagentId: ag-1\ntargetUrl: https://agents.example.com/billing\n")},
	} {
		fk := createFakeWith(`{"state":"STOPPED","stored":"STOPPED","levers":[{"lever":"A2A_PROXY","pulled":true}]}`)

		res := run(t, fk, args...)
		if res.Code != 6 || len(fk.Mutating()) != 0 || !strings.Contains(res.Stderr, "agent start") {
			t.Fatalf("%v on a stopped agent: exit %d, mutating %v, stderr %s", args, res.Code, fk.Mutating(), res.Stderr)
		}
	}
}

// the target of an agent-fronted proxy is one of the agent's endpoints,
// at create and afterwards (the server answers 400 otherwise).
func TestAgentFrontedTargetIsChecked(t *testing.T) {
	fk := createFake()
	if res := run(t, fk, "a2a-proxy", "create", "--name", "x", "--context-path", "/x", "--agent", "ag-1", "--target-url", "https://other.example.com/a2a"); res.Code != 2 || len(fk.Mutating()) != 0 {
		t.Fatalf("create with a target that is not an agent endpoint: exit %d, mutating %v", res.Code, fk.Mutating())
	}

	noEndpoint := kt.New().On("GET", agentSwitch, kt.OK(`{"stored":"RUNNING"}`)).
		On("GET", proxies+"/_agent-options", kt.OK(`[{"id":"ag-1","name":"billing","endpointUrls":[]}]`))
	if res := run(t, noEndpoint, "a2a-proxy", "create", "--name", "x", "--context-path", "/x", "--agent", "ag-1"); res.Code != 2 || len(noEndpoint.Mutating()) != 0 {
		t.Fatalf("create for an agent without an endpoint: exit %d", res.Code)
	}

	fronted := `{"id":"p-1","agentId":"ag-1","targetUrl":"https://agents.example.com/billing","upstreamAuth":{"type":"none"}}`
	moved := writeFile(t, "m.yaml", "targetUrl: https://other.example.com/a2a\n")

	fk = kt.New().On("GET", proxies+"/p-1", kt.OK(fronted))
	if res := run(t, fk, "a2a-proxy", "set-connection", "p-1", "-f", moved, "--dry-run"); res.Code != 2 || len(fk.Mutating()) != 0 || !strings.Contains(res.Stderr, "cannot change") {
		t.Fatalf("set-connection moving an agent-fronted target: exit %d, stderr %s", res.Code, res.Stderr)
	}
}

// The set-connection plan shows the target host before and after and the
// upstreamAuth type change, never a value.
func TestSetConnectionPlanShowsWhereCredentialsGo(t *testing.T) {
	doc := writeFile(t, "c.yaml", "targetUrl: https://user:pw@b.example.com/x\nupstreamAuth:\n  type: basic\n  basic:\n    password: new-raw-pass-3\n")

	p := planOf(t, connFake("", "DEPLOYED")(), "a2a-proxy", "set-connection", "p-1", "-f", doc)
	n := notes(p)

	if !strings.Contains(n, "target host: a.example.com -> b.example.com") || !strings.Contains(n, "upstreamAuth type: bearer -> basic") {
		t.Fatalf("set-connection notes: %s", n)
	}

	if strings.Contains(n, "user") || strings.Contains(n, "pw") || strings.Contains(n, "new-raw-pass-3") {
		t.Fatalf("the notes carry a credential: %s", n)
	}
}

// --force replaces the file with a new 0600 file (the old mode is not
// kept, the old content is gone) and a symbolic link is refused even with
// --force, so the export never writes through a planted link.
func TestExportForceReplacesTheFileAndRefusesALink(t *testing.T) {
	export := `{"api":{"name":"demo"}}`
	fake := func() *kt.Fake { return kt.New().On("GET", proxies+"/p-1/_export", kt.OK(export)) }

	dir := t.TempDir()
	out := filepath.Join(dir, "export.json")

	if err := os.WriteFile(out, []byte("old content that is longer than the export document"), 0o644); err != nil { //nolint:gosec // the test needs a wide mode
		t.Fatal(err)
	}

	if res := run(t, fake(), "a2a-proxy", "export", "p-1", "-f", out, "--force"); res.Err != nil {
		t.Fatalf("export --force: %v", res.Err)
	}

	data, _ := os.ReadFile(out) //nolint:gosec // test file
	fi, _ := os.Stat(out)

	if strings.Contains(string(data), "old content") || fi.Mode().Perm() != 0o600 {
		t.Fatalf("export --force kept the old file: mode %v, content %q", fi.Mode().Perm(), data)
	}

	target := filepath.Join(dir, "target.txt")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	if res := run(t, fake(), "a2a-proxy", "export", "p-1", "-f", link, "--force"); res.Code != 2 {
		t.Fatalf("export --force through a symlink: exit %d", res.Code)
	}

	if kept, _ := os.ReadFile(target); string(kept) != "keep" { //nolint:gosec // test file
		t.Fatalf("the symlink target was written: %q", kept)
	}

	if res := run(t, fake(), "a2a-proxy", "export", "p-1", "-f", dir, "--force"); res.Code != 2 {
		t.Fatalf("export --force onto a directory: exit %d", res.Code)
	}
}
