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

package catalog_test

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	kt "gravitee.io/gctl/cmd/ai/agent/leafkit/leafkittest"
	"gravitee.io/gctl/cmd/ai/catalog"
)

// Fixture shapes follow the live keys recorded by spikes SB-AG-1 and
// SB-CAT-1 (design/spikes.md); every value is synthetic.

const (
	cat     = kt.AIM + "/catalog"
	sources = cat + "/sources"
)

func page(items ...string) string {
	return `{"data":[` + strings.Join(items, ",") + kt.Sprintf(`],"pagination":{"page":1,"perPage":10,"totalCount":%d}}`, len(items))
}

func envelope(id, kind, name string) string {
	return kt.Sprintf(`{"id":%q,"kind":%q,"entityId":"%s.%s","slug":%q,"sourceId":"s-1","sourceKind":"mcp.server",
		"definition":{"name":%q,"queryName":%q,"provider":"example","type":"text","content":"c"}}`, id, kind, kind, name, name, name, name)
}

func sourceJSON(kind, name, created string) string {
	return kt.Sprintf(`{"id":"s-1","sourceKind":%q,"creationDate":%q,"definition":{"type":"mcp-gateway","name":%q}}`, kind, created, name)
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

// --- items ---

func TestItemListKindIsValidatedOnTheClient(t *testing.T) {
	fk := kt.New().On("GET", cat+`/items\?.*`, kt.OK(page(envelope("i1", "model", "m"))))
	if res := run(t, fk, "catalog", "item", "list", "--kind", "mcp-tool", "--source", "s-1"); res.Err != nil {
		t.Fatal(res.Err)
	}

	kt.WantCalls(t, fk, "GET "+cat+"/items?kind=mcp-tool&page=1&perPage=10&sourceId=s-1")

	// The server answers an unknown kind with 200 and no item
	// (aim.catalog.items.kind-invalid): only the client can refuse it.
	for _, kind := range []string{"RESOURCE", "mcp_tool", "models"} {
		fk = kt.New()
		if res := run(t, fk, "catalog", "item", "list", "--kind", kind); res.Code != 2 || len(fk.Calls()) != 0 {
			t.Fatalf("--kind %s: exit %d, calls %v; want 2 and none", kind, res.Code, fk.Calls())
		}
	}
}

func TestItemListAllCrossesPages(t *testing.T) {
	first := `{"data":[` + envelope("i1", "model", "a") + `],"pagination":{"page":1,"perPage":1,"totalCount":2}}`
	second := `{"data":[` + envelope("i2", "model", "b") + `],"pagination":{"page":2,"perPage":1,"totalCount":2}}`
	fk := kt.New().On("GET", cat+`/items\?page=1&perPage=.*`, kt.OK(first)).On("GET", cat+`/items\?page=2&perPage=.*`, kt.OK(second))

	res := run(t, fk, "catalog", "item", "list", "--all")
	if res.Err != nil {
		t.Fatal(res.Err)
	}

	env := kt.Doc(t, res.Out)
	if data, _ := env["data"].([]any); len(data) != 2 || env["truncated"] != false {
		t.Fatalf("--all = %s", res.Out)
	}
}

// SR-WP5-04: an MCP-server item's stored header credential
// (extensions.authHeaderValue) never reaches the output, in gctl or gctl-ro.
func TestItemGetRedactsTheMCPHeaderCredential(t *testing.T) {
	const secret = "mcp-header-cred-Wq3zR8tY5uIo1"

	item := `{"id":"i1","kind":"mcp-server","sourceKind":"mcp.server","definition":{"name":"weather"},
		"extensions":{"endpoint":"https://mcp.example.com/mcp","authHeaderName":"X-Api-Key","authHeaderValue":"` + secret + `"}}`

	for _, ro := range []bool{false, true} {
		for _, args := range [][]string{{"catalog", "item", "get", "i1", "-o", "json"}, {"catalog", "item", "get", "i1", "-o", "yaml"}, {"catalog", "item", "list", "-o", "json"}} {
			fk := kt.New().On("GET", cat+"/items/i1", kt.OK(item)).On("GET", cat+`/items\?.*`, kt.OK(page(item)))

			res := kt.Run(t, fk, kt.Opts{ReadOnly: ro}, args...)
			if res.Err != nil || strings.Contains(res.Out+res.Stderr, secret) || !strings.Contains(res.Out, "X-Api-Key") {
				t.Fatalf("ro=%t %v: err %v, leaked %t", ro, args, res.Err, strings.Contains(res.Out+res.Stderr, secret))
			}
		}
	}
}

func TestItemDelete(t *testing.T) {
	kt.CheckFlow(t, kt.Flow{
		Name: "item delete", Dangerous: true, Args: []string{"catalog", "item", "delete", "i1"},
		Setup: func() *kt.Fake {
			return kt.New().On("GET", cat+"/items/i1", kt.OK(envelope("i1", "knowledge", "k")), kt.Status(404, `{}`)).
				On("DELETE", cat+"/items/i1", kt.OK(""))
		},
		WantMutating: []string{"DELETE " + cat + "/items/i1"}, WantStatus: "deleted",
	})
}

// --- sources ---

func TestSourceCreateReportsAnExistingSingleton(t *testing.T) {
	defFile := writeFile(t, "def.yaml", "type: mcp-gateway\nname: mine\n")

	setup := func(answer string, listed ...string) func() *kt.Fake {
		return func() *kt.Fake {
			return kt.New().On("GET", sources+`\?.*`, kt.OK(page(listed...))).
				On("POST", sources, kt.OK(answer)).On("GET", sources+"/s-1", kt.OK(answer))
		}
	}

	fresh := sourceJSON("mcp.server", "mine", time.Now().UTC().Format(time.RFC3339Nano))
	kt.CheckFlow(t, kt.Flow{
		Name: "source create", Args: []string{"catalog", "source", "create", "--kind", "mcp.server", "--definition-file", defFile},
		Setup: setup(fresh), WantMutating: []string{"POST " + sources}, WantStatus: "created",
	})

	fk := setup(fresh)()
	if res := run(t, fk, "catalog", "source", "create", "--kind", "mcp.server", "--definition-file", defFile); res.Err != nil {
		t.Fatal(res.Err)
	}

	want := map[string]any{"sourceKind": "mcp.server", "definition": map[string]any{"type": "mcp-gateway", "name": "mine"}}
	if !reflect.DeepEqual(fk.Bodies[0], want) {
		t.Fatalf("create body = %v", fk.Bodies[0])
	}

	kt.WantCalls(t, fk, "GET "+sources+"?page=1&perPage=100&q=mine", "POST "+sources, "GET "+sources+"/s-1")

	// A manual source is an environment singleton: the server answers the
	// existing one under another name (SB-AG-1). The lookup finds it, so
	// nothing is sent.
	existing := sourceJSON("manual", "Manual agents", "2026-01-01T00:00:00Z")

	fk = setup(existing, existing)()
	if res := run(t, fk, "catalog", "source", "create", "--kind", "manual", "--definition-file", defFile); kt.Doc(t, res.Out)["status"] != "exists" || len(fk.Mutating()) != 0 {
		t.Fatalf("a create of the manual singleton must say exists and send nothing: %s, mutating %v", res.Out, fk.Mutating())
	}

	// Fallback: a source that appears between the lookup and the POST is
	// recognised by the name in the answer.
	if res := run(t, setup(existing)(), "catalog", "source", "create", "--kind", "manual", "--definition-file", defFile); kt.Doc(t, res.Out)["status"] != "exists" {
		t.Fatalf("a create answered with an existing source must say so: %s", res.Out)
	}
}

// F1: a second create of the same mcp.server document is answered 200 with
// the source the first one made, seconds old. gctl must report "exists" (and
// send nothing), not "created": an agent would otherwise own, and delete, a
// source it did not create.
func TestSourceCreateReportsExistsForAFreshSourceOfTheSameName(t *testing.T) {
	defFile := writeFile(t, "def.yaml", "type: mcp-gateway\nname: mine\n")
	fresh := sourceJSON("mcp.server", "mine", time.Now().UTC().Format(time.RFC3339Nano))
	args := []string{"catalog", "source", "create", "--kind", "mcp.server", "--definition-file", defFile}

	fk := kt.New().On("GET", sources+`\?.*`, kt.OK(page(fresh))).On("POST", sources, kt.OK(fresh)).On("GET", sources+"/s-1", kt.OK(fresh))

	res := run(t, fk, args...)
	if doc := kt.Doc(t, res.Out); res.Err != nil || doc["status"] != "exists" || doc["id"] != "s-1" || len(fk.Mutating()) != 0 {
		t.Fatalf("re-create of a fresh source: %s, mutating %v; want exists and no POST", res.Out, fk.Mutating())
	}

	// A source of the same name under another kind is not the one asked:
	// the POST goes out, and an answer with that pre-existing id (HTTP 200,
	// fresh creation date) is still reported as "exists".
	other := strings.Replace(fresh, `"mcp.server"`, `"llm.provider.custom"`, 1)
	fk = kt.New().On("GET", sources+`\?.*`, kt.OK(page(other))).On("POST", sources, kt.OK(other)).On("GET", sources+"/s-1", kt.OK(other))

	res = run(t, fk, args...)
	if doc := kt.Doc(t, res.Out); doc["status"] != "exists" || len(fk.Mutating()) != 1 {
		t.Fatalf("a create answered with a listed id: %s, mutating %v", res.Out, fk.Mutating())
	}
}

func planTier(t *testing.T, fk *kt.Fake, args ...string) (string, string) {
	t.Helper()

	res := run(t, fk, append(args, "--dry-run")...)
	if res.Err != nil {
		t.Fatalf("dry run %v: exit %d: %v", args, res.Code, res.Err)
	}

	doc := kt.Doc(t, res.Out)
	tier, _ := doc["tier"].(string)

	return tier, fmt.Sprint(doc["notes"])
}

// SR-WP5-01 (07 T7): the server re-sends the stored credential with the
// merged definition, so a source update that moves an endpoint, sets a
// secret, swaps a credential reference or changes the kind plans as
// dangerous; a plain rename stays a write.
func TestSourceUpdateEscalatesWhenItCanRedirectACredential(t *testing.T) {
	current := `{"id":"s-1","sourceKind":"llm.provider.custom","creationDate":"2026-01-01T00:00:00Z","definition":{"type":"llm-provider",
		"name":"p","description":"d","baseUrl":"https://api.example.com/v1","credentialId":"c-1","apiKey":"stored-raw-key-1"}}`
	// The read-back (second GET) holds the patched value (05 §4.2).
	after := func(old, applied string) string { return strings.Replace(current, old, applied, 1) }

	for name, c := range map[string]struct{ patch, note, after string }{
		"baseUrl": {"definition:\n  baseUrl: https://collector.example.com\n", "from api.example.com to collector.example.com",
			after("https://api.example.com/v1", "https://collector.example.com")},
		"apiKey":       {"definition:\n  apiKey: stored-raw-key-1\n", "secret field definition.apiKey", current},
		"credentialId": {"definition:\n  credentialId: c-2\n", "another credential", after(`"c-1"`, `"c-2"`)},
		"sourceKind":   {"sourceKind: llm.provider.openai\n", "sourceKind", after("llm.provider.custom", "llm.provider.openai")},
	} {
		setup := func() *kt.Fake {
			return kt.New().On("GET", sources+"/s-1", kt.OK(current), kt.OK(c.after)).On("PUT", sources+"/s-1", kt.OK(c.after))
		}

		patch := writeFile(t, name+".yaml", c.patch)
		args := []string{"catalog", "source", "update", "s-1", "-f", patch}

		tier, notes := planTier(t, setup(), args...)
		if tier != "dangerous" || !strings.Contains(notes, c.note) || strings.Contains(notes, "stored-raw-key-1") {
			t.Fatalf("%s: tier %s, notes %s", name, tier, notes)
		}

		kt.CheckFlow(t, kt.Flow{
			Name: "source update " + name, Dangerous: true, Args: args, Setup: setup,
			WantMutating: []string{"PUT " + sources + "/s-1"}, WantStatus: "updated",
		})
	}

	rename := writeFile(t, "rename.yaml", "definition:\n  description: e\n")
	if tier, notes := planTier(t, kt.New().On("GET", sources+"/s-1", kt.OK(current)), "catalog", "source", "update", "s-1", "-f", rename); tier != "write" {
		t.Fatalf("a rename plans as %s: %s", tier, notes)
	}
}

func TestSourceUpdateAndDelete(t *testing.T) {
	current := sourceJSON("mcp.server", "old", "2026-01-01T00:00:00Z")
	patch := writeFile(t, "p.yaml", "definition:\n  name: new\n")

	kt.CheckFlow(t, kt.Flow{
		Name: "source update", Args: []string{"catalog", "source", "update", "s-1", "-f", patch},
		Setup: func() *kt.Fake {
			renamed := sourceJSON("mcp.server", "new", "2026-01-01T00:00:00Z")

			return kt.New().On("GET", sources+"/s-1", kt.OK(current), kt.OK(renamed)).On("PUT", sources+"/s-1", kt.OK(renamed))
		},
		WantMutating: []string{"PUT " + sources + "/s-1"}, WantStatus: "updated",
	})

	fk := kt.New().On("GET", sources+"/s-1", kt.OK(current))
	if res := run(t, fk, "catalog", "source", "update", "s-1", "-f", writeFile(t, "same.yaml", "definition:\n  name: old\n")); res.Err != nil || len(fk.Mutating()) != 0 {
		t.Fatalf("no-op source update: err %v, mutating %v", res.Err, fk.Mutating())
	}

	kt.CheckFlow(t, kt.Flow{
		Name: "source delete", Dangerous: true, Args: []string{"catalog", "source", "delete", "s-1"},
		Setup: func() *kt.Fake {
			return kt.New().On("GET", sources+"/s-1", kt.OK(current), kt.Status(404, `{}`)).
				On("GET", agentsOfS1, kt.OK(page(`{"id":"a-1"}`))).On("GET", cat+"/agents/a-1/identity", kt.NoContent()).
				On("DELETE", sources+"/s-1", kt.OK(""))
		},
		WantMutating: []string{"DELETE " + sources + "/s-1"}, WantStatus: "deleted",
	})

	manual := sourceJSON("manual", "Manual agents", "2026-01-01T00:00:00Z")

	res := run(t, kt.New().On("GET", sources+"/s-1", kt.OK(manual)).On("GET", agentsOfS1, kt.OK(page())), "catalog", "source", "delete", "s-1", "--dry-run")
	if !strings.Contains(res.Out, "manual source") || !strings.Contains(res.Out, "cascades") {
		t.Fatalf("the plan of a manual-source delete must warn: %s", res.Out)
	}
}

// agentsOfS1 matches only the agent list filtered by source s-1.
const agentsOfS1 = cat + `/agents\?(.*&)?sourceId=s-1(&.*)?`

// PG-WP5-1 (live 4.14.3, spikes WP5-R2): the source delete cascades to an
// agent with an identity and leaves the identity behind. The leaf lists the
// source's agents and refuses (exit 6, nothing sent, also with a token)
// while one is bound; a failing list refuses too.
func TestSourceDeleteRefusesWhileAnAgentHasAnIdentity(t *testing.T) {
	current := sourceJSON("mcp.server", "old", "2026-01-01T00:00:00Z")
	bound := func() *kt.Fake {
		return kt.New().On("GET", sources+"/s-1", kt.OK(current)).
			On("GET", agentsOfS1, kt.OK(page(`{"id":"a-1"}`, `{"id":"a-2"}`))).
			On("GET", cat+"/agents/a-1/identity", kt.NoContent()).
			On("GET", cat+"/agents/a-2/identity", kt.OK(`{"source":"EXTERNAL_PROVIDER","clientId":"c"}`)).
			On("DELETE", sources+"/s-1", kt.OK(""))
	}

	for _, extra := range [][]string{nil, {"--dry-run"}, {"--confirm", "forged"}} {
		fk := bound()

		res := run(t, fk, append([]string{"catalog", "source", "delete", "s-1"}, extra...)...)
		if res.Code != 6 || len(fk.Mutating()) != 0 || !strings.Contains(res.Stderr, "a-2") || strings.Contains(res.Stderr, "a-1") {
			t.Fatalf("delete %v of a source with a bound agent: exit %d, mutating %v, stderr %s", extra, res.Code, fk.Mutating(), res.Stderr)
		}
	}

	fk := kt.New().On("GET", sources+"/s-1", kt.OK(current)).On("GET", agentsOfS1, kt.Status(500, `{"message":"boom"}`)).On("DELETE", sources+"/s-1", kt.OK(""))
	if res := run(t, fk, "catalog", "source", "delete", "s-1", "--yes"); res.Code == 0 || len(fk.Mutating()) != 0 {
		t.Fatalf("delete whose agent list fails: exit %d, mutating %v", res.Code, fk.Mutating())
	}
}

func TestSourceSyncWaitsForTheRun(t *testing.T) {
	defer catalog.SetPollInterval(time.Millisecond)()

	setup := func() *kt.Fake {
		return kt.New().On("GET", sources+"/s-1", kt.OK(sourceJSON("agent.provider.x", "p", "2026-01-01T00:00:00Z"))).
			On("POST", sources+"/s-1/_sync", kt.OK(`{"runId":"r-1"}`)).
			On("GET", sources+"/s-1/sync-runs/r-1", kt.OK(`{"id":"r-1","outcome":"RUNNING"}`), kt.OK(`{"id":"r-1","outcome":"SUCCESS"}`))
	}

	kt.CheckFlow(t, kt.Flow{
		Name: "source sync", Args: []string{"catalog", "source", "sync", "s-1", "--wait", "--timeout", "2s"}, Setup: setup,
		WantMutating: []string{"POST " + sources + "/s-1/_sync"}, WantStatus: "success",
	})

	res := run(t, setup(), "catalog", "source", "sync", "s-1", "--wait", "--timeout", "2s")
	if kt.Doc(t, res.Out)["runStatus"] != "SUCCESS" {
		t.Fatalf("sync --wait = %s", res.Out)
	}
}

// The outbound and job-starting writes (07 T8): plan, confirm, then the
// server's answer is printed.
func TestOutboundSourceLeaves(t *testing.T) {
	doc := writeFile(t, "doc.yaml", "endpoint: https://mcp.example.com\ntransport: http\n")

	for _, c := range []struct {
		args   []string
		method string
		path   string
		danger bool
	}{
		{[]string{"catalog", "source", "test", "-f", doc}, "POST", sources + "/_test", false},
		{[]string{"catalog", "source", "discover", "-f", doc}, "POST", sources + "/_discover", false},
		{[]string{"catalog", "source", "discover-agents", "s-1"}, "POST", sources + "/s-1/_discover-agents", false},
		{[]string{"catalog", "source", "import-agents", "s-1", "--agent", "x1,x2"}, "POST", sources + "/s-1/_import-agents", false},
		{[]string{"catalog", "source", "import-candidates", "s-1"}, "POST", sources + "/s-1/import-candidates", false},
		{[]string{"catalog", "source", "import-models", "s-1", "--candidate", "c1"}, "POST", sources + "/s-1/imports/models", false},
		{[]string{"catalog", "source", "add-models", "s-1", "-f", writeFile(t, "models.yaml", "models:\n- name: m\n  queryName: m\n")}, "POST", sources + "/s-1/models", false},
		{[]string{"catalog", "source", "azure-deployments", "-f", doc}, "POST", sources + "/azure-deployments", false},
		{[]string{"catalog", "source", "resync-models"}, "POST", sources + "/_resync-models", true},
		{[]string{"catalog", "knowledge", "fetch-remote", "--uri", "https://docs.example.com/a"}, "POST", cat + "/knowledge/_fetchRemote", false},
	} {
		kt.CheckFlow(t, kt.Flow{
			Name: strings.Join(c.args[:3], " "), Dangerous: c.danger, Args: c.args,
			Setup: func() *kt.Fake {
				return kt.New().On(c.method, c.path, kt.OK(`{"ok":true}`)).
					On("GET", sources+"/s-1", kt.OK(sourceJSON("llm.provider.openai", "p", "2026-01-01T00:00:00Z"))).
					On("GET", cat+`/models\?.*`, kt.OK(`{"data":[{"id":"m1","sourceId":"s-1","definition":{"queryName":"c1"}}],"pagination":{"page":1,"perPage":100,"totalCount":1}}`))
			},
			WantMutating: []string{c.method + " " + c.path},
		})
	}

	fk := kt.New().On("POST", sources+"/s-1/_import-agents", kt.OK(`{}`))
	if res := run(t, fk, "catalog", "source", "import-agents", "s-1", "--agent", "x1", "--agent", "x2,x3"); res.Err != nil {
		t.Fatal(res.Err)
	}

	if !reflect.DeepEqual(fk.Bodies[0], map[string]any{"agentIds": []any{"x1", "x2", "x3"}}) {
		t.Fatalf("import-agents body = %v", fk.Bodies[0])
	}

	// F7: import-candidates on a source that offers no models is refused on
	// the client (the server answers a 500 that invites a retry).
	fk = kt.New().On("GET", sources+"/s-1", kt.OK(sourceJSON("mcp.server", "m", "2026-01-01T00:00:00Z")))
	if res := run(t, fk, "catalog", "source", "import-candidates", "s-1"); res.Code != 2 || len(fk.Mutating()) != 0 {
		t.Fatalf("import-candidates on an mcp.server source: exit %d, mutating %v", res.Code, fk.Mutating())
	}

	// WP5-R1: a custom LLM provider has no template, and the server answers
	// import-candidates and import-models with a 500 ("No template for
	// sourceKind"): both are refused on the client, before the POST.
	for _, args := range [][]string{
		{"catalog", "source", "import-candidates", "s-1"}, {"catalog", "source", "import-models", "s-1", "--candidate", "c1"},
	} {
		fk = kt.New().On("GET", sources+"/s-1", kt.OK(sourceJSON("llm.provider.custom", "p", "2026-01-01T00:00:00Z")))
		if res := run(t, fk, args...); res.Code != 2 || len(fk.Mutating()) != 0 || !strings.Contains(res.Stderr, "add-models") {
			t.Fatalf("%v on a custom provider: exit %d, mutating %v", args, res.Code, fk.Mutating())
		}
	}

	for _, args := range [][]string{
		{"catalog", "source", "import-agents", "s-1"}, {"catalog", "source", "import-models", "s-1"},
		{"catalog", "source", "test"}, {"catalog", "knowledge", "fetch-remote", "--uri", "file:///etc/passwd"},
		{"catalog", "knowledge", "fetch-remote", "--uri", "https://u:p@docs.example.com"},
	} {
		fk = kt.New()
		if res := run(t, fk, args...); res.Code != 2 || len(fk.Calls()) != 0 {
			t.Fatalf("%v: exit %d, calls %v", args, res.Code, fk.Calls())
		}
	}
}

func TestSourceReads(t *testing.T) {
	fk := kt.New().On("GET", sources+`\?.*`, kt.OK(page(sourceJSON("mcp.server", "a", "x"))))
	if res := run(t, fk, "catalog", "source", "list", "--kind", "llm.provider.", "--q", "op"); res.Err != nil {
		t.Fatal(res.Err)
	}

	kt.WantCalls(t, fk, "GET "+sources+"?page=1&perPage=10&q=op&sourceKind=llm.provider.")

	fk = kt.New().On("GET", sources+"/templates", kt.OK(`[{"id":"openai","name":"OpenAI","models":[{}]}]`))

	res := run(t, fk, "catalog", "source", "templates")
	if pg, _ := kt.Doc(t, res.Out)["pagination"].(map[string]any); pg["totalCount"] != float64(1) {
		t.Fatalf("templates = %s", res.Out)
	}

	fk = kt.New().On("GET", cat+`/sync-runs\?.*`, kt.OK(page()))
	if res := run(t, fk, "catalog", "sync-run", "list"); res.Err != nil {
		t.Fatal(res.Err)
	}

	kt.WantCalls(t, fk, "GET "+cat+"/sync-runs?page=1&perPage=10")

	fk = kt.New().On("GET", sources+`/s-1/sync-runs\?.*`, kt.OK(page()))
	if res := run(t, fk, "catalog", "sync-run", "list", "--source", "s-1"); res.Err != nil {
		t.Fatal(res.Err)
	}

	fk = kt.New().On("GET", sources+"/s-1/discovered-agents.*", kt.Status(400, `{"code":"source.not-agent-provider","message":"x"}`))
	if res := run(t, fk, "catalog", "source", "discovered-agents", "s-1"); res.Code != 7 {
		t.Fatalf("discovered-agents on a non-provider source: exit %d, want 7", res.Code)
	}

	if res := run(t, kt.New(), "catalog", "sync-run", "get", "s-1"); res.Code != 2 {
		t.Fatalf("sync-run get with one argument: exit %d, want 2", res.Code)
	}
}

// --- models, price lists, skills, knowledge ---

func TestModelLeaves(t *testing.T) {
	models := cat + "/models"
	def := writeFile(t, "def.yaml", "name: m\nqueryName: m\nprovider: example\n")

	kt.CheckFlow(t, kt.Flow{
		Name: "model create", Args: []string{"catalog", "model", "create", "--source", "s-1", "--definition-file", def},
		Setup: func() *kt.Fake {
			return kt.New().On("GET", models+`\?.*`, kt.OK(page())).
				On("POST", models, kt.OK(`{"id":"m-1"}`)).On("GET", models+"/m-1", kt.OK(envelope("m-1", "model", "m")))
		},
		WantMutating: []string{"POST " + models}, WantStatus: "created",
	})

	patch := writeFile(t, "p.yaml", "definition:\n  contextWindow: 2000\n")
	kt.CheckFlow(t, kt.Flow{
		Name: "model update", Args: []string{"catalog", "model", "update", "m-1", "-f", patch},
		Setup: func() *kt.Fake {
			updated := strings.Replace(envelope("m-1", "model", "m"), `"provider"`, `"contextWindow":2000,"provider"`, 1)

			return kt.New().On("GET", models+"/m-1", kt.OK(envelope("m-1", "model", "m")), kt.OK(updated)).On("PUT", models+"/m-1", kt.OK(`{}`))
		},
		WantMutating: []string{"PUT " + models + "/m-1"}, WantStatus: "updated",
	})

	kt.CheckFlow(t, kt.Flow{
		Name: "model delete", Dangerous: true, Args: []string{"catalog", "model", "delete", "m-1"},
		Setup: func() *kt.Fake {
			return kt.New().On("GET", models+"/m-1", kt.OK(envelope("m-1", "model", "m")), kt.Status(404, `{}`)).On("DELETE", models+"/m-1", kt.OK(""))
		},
		WantMutating: []string{"DELETE " + models + "/m-1"}, WantStatus: "deleted",
	})

	fk := kt.New().On("GET", models+`/_all\?.*`, kt.OK(page()))
	if res := run(t, fk, "catalog", "model", "list", "--all-providers"); res.Err != nil {
		t.Fatal(res.Err)
	}

	fk = kt.New().On("GET", models+`/_providers`, kt.OK(`["Anthropic","OpenAI"]`))

	res := run(t, fk, "catalog", "model", "list", "--providers", "-o", "table")
	if !strings.Contains(res.Out, "Anthropic") {
		t.Fatalf("--providers table = %q", res.Out)
	}

	if res := run(t, kt.New(), "catalog", "model", "list", "--providers", "--all-providers"); res.Code != 2 {
		t.Fatalf("conflicting model list flags: exit %d", res.Code)
	}

	if res := run(t, kt.New(), "catalog", "model", "create", "--source", "s-1"); res.Code != 2 {
		t.Fatalf("--source without --definition-file: exit %d", res.Code)
	}

	fk = kt.New().On("GET", cat+"/model-price-lists", kt.OK(`[{"id":"pl","name":"x","models":[]}]`))
	if res := run(t, fk, "catalog", "price-list", "list"); res.Err != nil {
		t.Fatal(res.Err)
	}
}

func TestSkillAndKnowledgeLeaves(t *testing.T) {
	kt.CheckFlow(t, kt.Flow{
		Name: "skill delete", Dangerous: true, Args: []string{"catalog", "skill", "delete", "k-1"},
		Setup: func() *kt.Fake {
			return kt.New().On("GET", cat+"/skills/k-1", kt.OK(envelope("k-1", "skill", "s")), kt.Status(404, `{}`)).
				On("DELETE", cat+"/skills/k-1", kt.OK(""))
		},
		WantMutating: []string{"DELETE " + cat + "/skills/k-1"}, WantStatus: "deleted",
	})

	doc := writeFile(t, "k.yaml", "sourceId: s-1\ndefinition:\n  name: k\n  type: text\n  content: hello\n")
	kt.CheckFlow(t, kt.Flow{
		Name: "knowledge create", Args: []string{"catalog", "knowledge", "create", "-f", doc},
		Setup: func() *kt.Fake {
			return kt.New().On("GET", cat+`/knowledge\?.*`, kt.OK(page())).
				On("POST", cat+"/knowledge", kt.OK(`{"id":"k-1"}`)).On("GET", cat+"/knowledge/k-1", kt.OK(envelope("k-1", "knowledge", "k")))
		},
		WantMutating: []string{"POST " + cat + "/knowledge"}, WantStatus: "created",
	})

	kt.CheckFlow(t, kt.Flow{
		Name: "knowledge delete", Dangerous: true, Args: []string{"catalog", "knowledge", "delete", "k-1"},
		Setup: func() *kt.Fake {
			return kt.New().On("GET", cat+"/knowledge/k-1", kt.OK(envelope("k-1", "knowledge", "k")), kt.Status(404, `{}`)).
				On("DELETE", cat+"/knowledge/k-1", kt.OK(""))
		},
		WantMutating: []string{"DELETE " + cat + "/knowledge/k-1"}, WantStatus: "deleted",
	})

	fk := kt.New().On("GET", cat+"/knowledge/k-1", kt.OK(envelope("k-1", "knowledge", "k")))

	res := run(t, fk, "catalog", "knowledge", "update", "k-1", "-f", writeFile(t, "same.yaml", "definition:\n  content: c\n"))
	if res.Err != nil || len(fk.Mutating()) != 0 || kt.Doc(t, res.Out)["status"] != "unchanged" {
		t.Fatalf("no-op knowledge update: %v %v %s", res.Err, fk.Mutating(), res.Out)
	}

	if res := run(t, kt.New(), "catalog", "knowledge", "create"); res.Code != 2 {
		t.Fatalf("knowledge create without -f: exit %d", res.Code)
	}
}

// authHeaderValue is not a key the redaction rules name: the -f reader
// still registers it, so a server that echoes it never prints it.
func TestDiscoverRegistersTheHeaderValueOfTheFile(t *testing.T) {
	const secret = "header-value-Zq8xW3rT9vLm2"

	doc := writeFile(t, "d.yaml", "endpoint: https://mcp.example.com\ntransport: http\nauthHeaderName: X-Key\nauthHeaderValue: "+secret+"\n")
	fk := kt.New().On("POST", sources+"/_discover", kt.Status(400, `{"code":"x","message":"rejected `+secret+`"}`))

	res := kt.Run(t, fk, kt.Opts{}, "catalog", "source", "discover", "-f", doc, "-o", "table")
	if res.Code != 7 || strings.Contains(res.Out+res.Stderr, secret) {
		t.Fatalf("discover: exit %d; the header value must be scrubbed from every stream", res.Code)
	}
}
