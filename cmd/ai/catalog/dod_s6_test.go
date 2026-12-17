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
	"encoding/json"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	kt "gravitee.io/gctl/cmd/ai/agent/leafkit/leafkittest"
)

// Per-leaf DoD classes (05 §4.2) of catalog source templates|settings|
// discovered-agents|test|discover-agents|import-agents|azure-deployments
// (completion r1 session 6). Live shapes: spikes WP5-R6.

// templates (a bare array, not paged) and settings (one document): one GET,
// json == yaml == the server's data, table prints, HTTP errors to 05 §7.3.
func TestS6TemplatesAndSettings(t *testing.T) {
	templates := `[{"id":"openai","name":"OpenAI","sourceKind":"llm.provider.openai","authType":"BEARER","models":[{"id":"m"}]},` +
		`{"id":"anthropic","name":"Anthropic","sourceKind":"llm.provider.anthropic","authType":"API_KEY","models":[]}]`

	for _, c := range []struct {
		args        []string
		route, body string
		data        func(doc map[string]any) any
	}{
		{[]string{"catalog", "source", "templates"}, sources + "/templates", templates, func(doc map[string]any) any { return doc["data"] }},
		{[]string{"catalog", "source", "settings"}, sources + "/_settings", `{"remoteEnabled":true}`, func(doc map[string]any) any { return doc }},
	} {
		setup := func() *kt.Fake { return kt.New().On("GET", c.route, kt.OK(c.body)) }

		fk := setup()
		j := kt.Run(t, fk, kt.Opts{}, append(c.args, "-o", "json")...)
		y := kt.Run(t, setup(), kt.Opts{}, append(c.args, "-o", "yaml")...)

		var fromJSON, fromYAML map[string]any
		if j.Err != nil || y.Err != nil || json.Unmarshal([]byte(j.Out), &fromJSON) != nil || yaml.Unmarshal([]byte(y.Out), &fromYAML) != nil {
			t.Fatalf("%v: json %v, yaml %v", c.args, j.Err, y.Err)
		}

		kt.WantCalls(t, fk, "GET "+c.route)

		var want any
		_ = json.Unmarshal([]byte(c.body), &want)
		jb, _ := json.Marshal(c.data(fromJSON))
		yb, _ := json.Marshal(c.data(fromYAML))
		wb, _ := json.Marshal(want)

		if string(jb) != string(wb) || string(yb) != string(wb) {
			t.Fatalf("%v: json, yaml and the server's data differ\n%s\n%s\n%s", c.args, jb, yb, wb)
		}

		if res := kt.Run(t, setup(), kt.Opts{}, append(c.args, "-o", "table")...); res.Err != nil || res.Out == "" {
			t.Fatalf("%v -o table: %v", c.args, res.Err)
		}

		for status, code := range map[int]int{401: 3, 403: 4, 404: 5, 500: 9} {
			fk := kt.New().On("GET", c.route, kt.Status(status, `{"http_status":0,"message":"m"}`))
			if res := kt.Run(t, fk, kt.Opts{}, c.args...); res.Code != code || !strings.Contains(res.Stderr, `"error"`) {
				t.Fatalf("%v on HTTP %d: exit %d, want %d", c.args, status, res.Code, code)
			}
		}
	}

	pg := kt.Doc(t, kt.Run(t, kt.New().On("GET", sources+"/templates", kt.OK(templates)), kt.Opts{}, "catalog", "source", "templates").Out)["pagination"]
	if p, _ := pg.(map[string]any); p["totalCount"] != float64(2) {
		t.Fatalf("templates pagination = %v", pg)
	}
}

// discovered-agents: --q and --job reach the route as q and jobId, paging
// is checked before any call, every format prints the page, a source that
// is not an agent provider (400) exits 7 and an absent one (404) exits 5.
func TestS6DiscoveredAgentsFiltersAndErrors(t *testing.T) {
	two := page(`{"agentId":"a1","id":"d1","name":"One","alreadyImported":false}`, `{"agentId":"a2","id":"d2","name":"Two","alreadyImported":true}`)
	setup := func() *kt.Fake { return kt.New().On("GET", sources+`/s-1/discovered-agents.*`, kt.OK(two)) }

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"s-1"}, "GET " + sources + "/s-1/discovered-agents?page=1&perPage=10"},
		{[]string{"s-1", "--q", "One", "--job", "j-1", "--per-page", "5"}, "GET " + sources + "/s-1/discovered-agents?jobId=j-1&page=1&perPage=5&q=One"},
	} {
		fk := setup()
		if res := kt.Run(t, fk, kt.Opts{}, append([]string{"catalog", "source", "discovered-agents"}, c.args...)...); res.Err != nil {
			t.Fatal(res.Err)
		}

		kt.WantCalls(t, fk, c.want)
	}

	args := []string{"catalog", "source", "discovered-agents", "s-1"}

	if res := kt.Run(t, setup(), kt.Opts{}, append(args, "-o", "table")...); res.Err != nil || !strings.Contains(res.Out, "a2") || !strings.Contains(res.Out, "AGENT-ID") {
		t.Fatalf("discovered-agents -o table: %v %q", res.Err, res.Out)
	}

	if res := kt.Run(t, setup(), kt.Opts{}, append(args, "-o", "yaml")...); res.Err != nil || !strings.Contains(res.Out, "agentId: a1") {
		t.Fatalf("discovered-agents -o yaml: %v %q", res.Err, res.Out)
	}

	for _, bad := range [][]string{{"--page", "0"}, {"--per-page", "0"}, {}} {
		fk := kt.New()

		a := append([]string{"catalog", "source", "discovered-agents"}, bad...)
		if len(bad) > 0 {
			a = append(a, "s-1")
		}

		if res := kt.Run(t, fk, kt.Opts{}, a...); res.Code != 2 || len(fk.Calls()) != 0 {
			t.Fatalf("discovered-agents %v: exit %d, calls %v", bad, res.Code, fk.Calls())
		}
	}

	for status, code := range map[int]int{400: 7, 404: 5} {
		fk := kt.New().On("GET", sources+`/s-1/discovered-agents.*`, kt.Status(status, `{"code":"source.not-agent-provider","message":"m"}`))
		if res := kt.Run(t, fk, kt.Opts{}, args...); res.Code != code {
			t.Fatalf("discovered-agents on HTTP %d: exit %d, want %d", status, res.Code, code)
		}
	}
}

// The outbound leaves print the server's answer: a connection test that
// fails at the provider is a 200 {success:false} (exit 0, the reason
// printed); the server's refusals map to 05 §7.3 after exactly one POST
// (WP5-R6 codes); the secrets of -f (a service account key in the
// configuration string, an azureToken) appear in no plan, output or
// error stream.
func TestS6OutboundAnswersRefusalsAndSecrets(t *testing.T) {
	const (
		key   = "-----BEGIN PRIVATE KEY-----\nMIIsyntheticKEYbody1234567890\n-----END PRIVATE KEY-----\n"
		token = "eyJ0eXAiOiJKV1QiLCJzeW50aGV0aWMiOnRydWV9.c2lnbmF0dXJl"
	)

	cfg, _ := json.Marshal(map[string]any{"authentication": map[string]any{"type": "SERVICE_ACCOUNT_KEY",
		"serviceAccountKey": `{"type":"service_account","private_key":"` + strings.ReplaceAll(key, "\n", `\n`) + `"}`}, "locations": []string{"us"}})
	testDoc, _ := json.Marshal(map[string]any{"providerId": "google-agent", "configuration": string(cfg)})
	testFile := writeFile(t, "test.json", string(testDoc))
	azureFile := writeFile(t, "azure.yaml", "subscriptionId: sub\nresourceGroup: rg\naccountName: acct\nazureToken: "+token+"\n")

	failed := `{"success":false,"message":"Invalid Google service account key: its token_uri must be Google's","elapsedMillis":2}`
	fk := kt.New().On("POST", sources+"/_test", kt.OK(failed)).On("POST", sources+"/azure-deployments", kt.OK(`[]`))

	for _, args := range [][]string{
		{"catalog", "source", "test", "-f", testFile}, {"catalog", "source", "azure-deployments", "-f", azureFile},
	} {
		plan := kt.Run(t, fk, kt.Opts{}, append(args, "--dry-run", "-o", "json")...)
		res := kt.Run(t, fk, kt.Opts{}, append(args, "--confirm", kt.Token(t, fk, kt.Opts{}, args...), "-o", "json")...)

		if plan.Err != nil || res.Err != nil {
			t.Fatalf("%v: plan %v, run %v", args, plan.Err, res.Err)
		}

		for _, out := range []string{plan.Out, plan.Stderr, res.Out, res.Stderr} {
			if strings.Contains(out, "MIIsyntheticKEYbody") || strings.Contains(out, token) {
				t.Fatalf("%v printed a secret of -f", args)
			}
		}
	}

	doc := kt.Doc(t, kt.Run(t, fk, kt.Opts{}, "catalog", "source", "test", "-f", testFile, "--confirm",
		kt.Token(t, fk, kt.Opts{}, "catalog", "source", "test", "-f", testFile)).Out)
	if msg, _ := doc["message"].(string); doc["success"] != false || !strings.Contains(msg, "token_uri") {
		t.Fatalf("source test of an unreachable provider: %v", doc)
	}

	for _, c := range []struct {
		name, route, code string
		status, exit      int
		args              []string
	}{
		{"test without providerId", "/_test", "source.input.invalid", 400, 7, []string{"catalog", "source", "test", "-f", testFile}},
		{"test of an undeployed plugin", "/_test", "agent-provider.not-found", 400, 7, []string{"catalog", "source", "test", "-f", testFile}},
		{"test of a refused configuration", "/_test", "agent-provider.configuration.invalid", 400, 7, []string{"catalog", "source", "test", "-f", testFile}},
		{"azure without coordinates", "/azure-deployments", "source.input.invalid", 400, 7, []string{"catalog", "source", "azure-deployments", "-f", azureFile}},
		{"azure without a token", "/azure-deployments", "llm-provider.azure-token-required", 400, 7, []string{"catalog", "source", "azure-deployments", "-f", azureFile}},
		{"azure unknown credential", "/azure-deployments", "llm-provider.credential.not-found", 400, 7, []string{"catalog", "source", "azure-deployments", "-f", azureFile}},
		{"discover-agents of an LLM source", "/s-1/_discover-agents", "source.not-agent-provider", 400, 7, []string{"catalog", "source", "discover-agents", "s-1"}},
		{"discover-agents of a deleted source", "/s-1/_discover-agents", "not-found", 404, 5, []string{"catalog", "source", "discover-agents", "s-1"}},
		{"discover-agents, node stopping", "/s-1/_discover-agents", "x", 503, 9, []string{"catalog", "source", "discover-agents", "s-1"}},
		{"import-agents while a job runs", "/s-1/_import-agents", "source.job-running", 409, 6, []string{"catalog", "source", "import-agents", "s-1", "--agent", "a1"}},
		{"import-agents, nothing discovered", "/s-1/_import-agents", "source.no-agent-discovered", 400, 7, []string{"catalog", "source", "import-agents", "s-1", "--agent", "a1"}},
	} {
		refusing := kt.New().On("POST", sources+c.route, kt.Status(c.status, `{"code":"`+c.code+`","message":"m"}`))

		res := kt.Run(t, refusing, kt.Opts{}, append(c.args, "--confirm", kt.Token(t, refusing, kt.Opts{}, c.args...))...)
		if res.Code != c.exit || len(refusing.Mutating()) != 1 || !strings.Contains(res.Stderr, c.code) {
			t.Fatalf("%s: exit %d (want %d), mutating %v", c.name, res.Code, c.exit, refusing.Mutating())
		}

		for _, out := range []string{res.Out, res.Stderr} {
			if strings.Contains(out, token) || strings.Contains(out, "MIIsyntheticKEYbody") {
				t.Fatalf("%s printed a secret of -f", c.name)
			}
		}
	}

	// The job leaves print the job the server answers (202).
	fk = kt.New().On("POST", sources+"/s-1/_discover-agents", kt.Status(202, `{"jobId":"j-9"}`)).
		On("POST", sources+"/s-1/_import-agents", kt.Status(202, `{"jobId":"j-10"}`))

	for _, c := range []struct {
		args []string
		job  string
	}{
		{[]string{"catalog", "source", "discover-agents", "s-1"}, "j-9"},
		{[]string{"catalog", "source", "import-agents", "s-1", "--agent", "a1"}, "j-10"},
	} {
		res := kt.Run(t, fk, kt.Opts{}, append(c.args, "--confirm", kt.Token(t, fk, kt.Opts{}, c.args...), "-o", "json")...)
		if doc := kt.Doc(t, res.Out); doc["jobId"] != c.job {
			t.Fatalf("%v: %v", c.args, doc)
		}
	}
}
