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

package llmproxy_test

import (
	"encoding/json"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit/kittest"
)

const (
	id   = "b7639b7f-2ce1-5bed-a472-3d83ff59ccd6"
	lp   = kittest.AIM + "/llm-proxies"
	pxy  = lp + "/" + id
	v2   = kittest.V2 + "/apis"
	dep  = kittest.AIM + "/deployable/" + id
	page = `{"content":[{"id":"` + id + `","name":"p1","status":"running","routing":"RANDOM","modelCount":1,"contextPath":"/p1"},` +
		`{"id":"b02e6e27-40d8-57d7-a2cb-a0f59f3175fc","name":"p2","status":"running","routing":"RANDOM","modelCount":3,"contextPath":"/p2"}],` +
		`"pageElements":2,"pageNumber":0,"totalElements":9}`
)

func v2Apis(llm int) string {
	items := []string{}
	for range llm {
		items = append(items, `{"id":"x","type":"LLM_PROXY"}`)
	}

	items = append(items, `{"id":"y","type":"PROXY"}`)

	return `{"data":[` + strings.Join(items, ",") + `],"pagination":{"totalCount":` + itoa(len(items)) + `}}`
}

func itoa(n int) string {
	b, _ := json.Marshal(n)

	return string(b)
}

// Route + Page base: --page 1 is the server's page 0; --page 0 is refused
// before any call.
func TestListPageBaseAndRoute(t *testing.T) {
	fk := kittest.New().On("GET", lp, 200, page).On("GET", v2, 200, v2Apis(9))

	kittest.Run(t, fk, "llm-proxy", "list", "--per-page", "2").WantCode(t, 0)
	kittest.AssertCalls(t, fk, "GET "+lp+"?page=0&perPage=2", "GET "+v2+"?page=1&perPage=100")

	fk.Reset()
	kittest.Run(t, fk, "llm-proxy", "list", "--page", "0").WantCode(t, 2)
	kittest.AssertNoCalls(t, fk)
}

// 400 pagination.invalid past the end is the end of data: an explicit
// --page past the end is an empty page with exit 0, and --all stops.
func TestListPastTheEnd(t *testing.T) {
	fk := kittest.New().
		Handle("GET", lp, func(c kittest.Call) (int, string) {
			if strings.Contains(c.Query, "page=0&") || strings.HasPrefix(c.Query, "page=0") {
				return 200, page
			}

			return 400, kittest.Fixture(t, "aim.llm-proxies.past-end-400")
		}).On("GET", v2, 200, v2Apis(9))

	r := kittest.Run(t, fk, "llm-proxy", "list", "--page", "7").WantCode(t, 0)

	m := r.JSON(t)
	if data, _ := m["data"].([]any); len(data) != 0 {
		t.Fatalf("data = %v, want empty", data)
	}

	r = kittest.Run(t, fk, "llm-proxy", "list", "--all").WantCode(t, 0)
	if data, _ := r.JSON(t)["data"].([]any); len(data) != 2 {
		t.Fatalf("--all data = %d items, want 2", len(data))
	}
}

// The v2-vs-AIM hint appears iff v2 lists more LLM_PROXY APIs than AIM.
func TestListHiddenHint(t *testing.T) {
	for _, tc := range []struct {
		v2   int
		hint bool
	}{{12, true}, {9, false}, {3, false}} {
		fk := kittest.New().On("GET", lp, 200, page).On("GET", v2, 200, v2Apis(tc.v2))
		r := kittest.Run(t, fk, "llm-proxy", "list").WantCode(t, 0)

		if got := strings.Contains(r.Stderr, "AIM hides"); got != tc.hint {
			t.Errorf("v2=%d: hint=%v, want %v (stderr %q)", tc.v2, got, tc.hint, r.Stderr)
		}
	}
}

// Output: json and yaml carry equal data; -o id prints one id per line.
func TestListOutputs(t *testing.T) {
	fk := kittest.New().On("GET", lp, 200, page).On("GET", v2, 200, v2Apis(9))

	var fromJSON, fromYAML any

	js := kittest.Run(t, fk, "llm-proxy", "list", "-o", "json").WantCode(t, 0)
	if err := json.Unmarshal([]byte(js.Stdout), &fromJSON); err != nil {
		t.Fatal(err)
	}

	ym := kittest.Run(t, fk, "llm-proxy", "list", "-o", "yaml").WantCode(t, 0)
	if err := yaml.Unmarshal([]byte(ym.Stdout), &fromYAML); err != nil {
		t.Fatal(err)
	}

	a, _ := json.Marshal(fromJSON)
	b, _ := json.Marshal(fromYAML)

	if string(a) != string(b) {
		t.Fatalf("json and yaml differ:\n%s\n%s", a, b)
	}

	ids := kittest.Run(t, fk, "llm-proxy", "list", "-o", "id").WantCode(t, 0)
	if ids.Stdout != id+"\nb02e6e27-40d8-57d7-a2cb-a0f59f3175fc\n" {
		t.Fatalf("-o id = %q", ids.Stdout)
	}

	table := kittest.Run(t, fk, "llm-proxy", "list", "-o", "table").WantCode(t, 0)
	if !strings.Contains(table.Stdout, "CONTEXT-PATH") || !strings.Contains(table.Stdout, "/p2") {
		t.Fatalf("table = %q", table.Stdout)
	}
}

func TestGetSectionsAndRefusals(t *testing.T) {
	fk := kittest.New().On("GET", pxy, 200, kittest.Fixture(t, "aim.llm-proxy"))
	for _, s := range []string{"endpoint-groups", "entrypoints", "flows", "guardrails", "plans"} {
		fk.On("GET", pxy+"/"+s, 200, kittest.Fixture(t, "aim.llm-proxy."+s))
	}

	kittest.Run(t, fk, "llm-proxy", "get", id).WantCode(t, 0)

	for _, s := range []string{"endpoint-groups", "entrypoints", "flows", "guardrails", "plans"} {
		fk.Reset()
		kittest.Run(t, fk, "llm-proxy", "get", id, "--section", s).WantCode(t, 0)
		kittest.AssertCalls(t, fk, "GET "+pxy+"/"+s)
	}

	fk.Reset()
	kittest.Run(t, fk, "llm-proxy", "get", id, "--section", "secrets").WantCode(t, 2)
	kittest.Run(t, fk, "llm-proxy", "get", "a/b").WantCode(t, 2)
	kittest.Run(t, fk, "llm-proxy", "get").WantCode(t, 2)
	kittest.AssertNoCalls(t, fk)
}

// Redaction: provider keys of a proxy never reach the output.
func TestGetRedactsProviderSecrets(t *testing.T) {
	const canary = "CANARY-llm-provider-key-0001"

	fk := kittest.New().On("GET", pxy, 200, `{"id":"`+id+`","providers":[{"name":"p","authentication":{"type":"API_KEY","apiKey":"`+canary+`"},`+
		`"credentials":{"apiKey":"`+canary+`"}}]}`)

	for _, o := range []string{"json", "yaml", "table"} {
		r := kittest.Run(t, fk, "llm-proxy", "get", id, "-o", o).WantCode(t, 0)
		if strings.Contains(r.Stdout+r.Stderr, canary) {
			t.Fatalf("-o %s leaked the provider key", o)
		}
	}
}

// Errors: server statuses map to the contract exit codes.
func TestErrorsMapToExitCodes(t *testing.T) {
	for status, code := range map[int]int{401: 3, 403: 4, 404: 5, 409: 6, 500: 9} {
		fk := kittest.New().On("GET", pxy, status, `{"message":"m","http_status":`+itoa(status)+`}`)
		kittest.Run(t, fk, "llm-proxy", "get", id).WantCode(t, code)
	}
}

func TestSchemaStatsExportSnippet(t *testing.T) {
	fk := kittest.New().
		On("GET", lp+"/_schema", 200, `{"provider":{},"entrypoint":{},"sharedConfiguration":{}}`).
		On("GET", lp+"/catalog-schema", 200, `{"provider":{},"modelOverride":{}}`).
		On("GET", v2+"/"+id+"/analytics/requests-count", 200, `{"total":7}`).
		On("GET", v2+"/"+id+"/analytics/response-status-ranges", 200, `{"ranges":{"200.0-300.0":7}}`).
		On("GET", pxy+"/_export", 200, `{"api":{"name":"p","endpointGroups":[{"endpoints":[{"configuration":{"authentication":{"apiKey":"CANARY-llm-export-0001"}}}]}]}}`).
		On("GET", pxy+"/entrypoints", 200, `{"exposedUrls":["http://localhost:8082/p1"]}`).
		On("GET", kittest.V1Env+"/settings", 200, `{"portal":{"apikeyHeader":"X-Gravitee-Api-Key"}}`)

	kittest.Run(t, fk, "llm-proxy", "schema").WantCode(t, 0)
	kittest.Run(t, fk, "llm-proxy", "schema", "--source", "s1").WantCode(t, 0)

	if c := fk.Calls(); c[len(c)-1].Query != "sourceId=s1" {
		t.Fatalf("catalog schema query = %q", c[len(c)-1].Query)
	}

	st := kittest.Run(t, fk, "llm-proxy", "stats", id, "--from", "1000", "--to", "2000").WantCode(t, 0).JSON(t)
	if st["from"] != float64(1000) || st["to"] != float64(2000) {
		t.Fatalf("stats window = %v..%v", st["from"], st["to"])
	}

	// The mcp-proxy stats shape, not the raw analytics answers.
	if ranges, _ := st["statusRanges"].(map[string]any); st["requests"] != float64(7) || ranges["2xx"] != float64(7) || st["requestsCount"] != nil {
		t.Fatalf("stats document = %v", st)
	}

	ex := kittest.Run(t, fk, "llm-proxy", "export", id).WantCode(t, 0)
	if strings.Contains(ex.Stdout, "CANARY-llm-export-0001") {
		t.Fatal("export leaked an endpoint key")
	}

	for _, sdk := range []string{"openai", "anthropic", "curl"} {
		sn := kittest.Run(t, fk, "llm-proxy", "snippet", id, "--sdk", sdk).WantCode(t, 0).JSON(t)
		if sn["baseUrl"] != "http://localhost:8082/p1" || !strings.Contains(kittest.Str(sn["snippet"]), "GRAVITEE_API_KEY") ||
			strings.Contains(kittest.Str(sn["snippet"]), "/v1") {
			t.Fatalf("%s snippet = %v", sdk, sn)
		}
	}

	fk.Reset()
	kittest.Run(t, fk, "llm-proxy", "snippet", id, "--sdk", "cobol").WantCode(t, 2)
	kittest.AssertNoCalls(t, fk)
}

func TestExportToFile(t *testing.T) {
	fk := kittest.New().On("GET", pxy+"/_export", 200, `{"api":{"name":"p"}}`)
	out := t.TempDir() + "/export.json"

	r := kittest.Run(t, fk, "llm-proxy", "export", id, "-f", out).WantCode(t, 0).JSON(t)
	if r["path"] != out || r["status"] != "exported" {
		t.Fatalf("export result = %v", r)
	}

	// An existing file is refused without --force.
	kittest.Run(t, fk, "llm-proxy", "export", id, "-f", out).WantCode(t, 2)
	kittest.Run(t, fk, "llm-proxy", "export", id, "-f", out, "--force").WantCode(t, 0)
}

func deployFake(state *string, def *string) *kittest.Fake {
	return kittest.New().
		Handle("POST", v2+"/"+id+"/deployments", func(kittest.Call) (int, string) { *state = "DEPLOYED"; return 202, `{}` }).
		Handle("GET", v2+"/"+id, func(kittest.Call) (int, string) { return 200, *def }).
		Handle("GET", dep+"/general", func(kittest.Call) (int, string) { return 200, `{"deploymentState":"` + *state + `"}` })
}

func TestDeployReadsBackTheState(t *testing.T) {
	state, def := "NEED_REDEPLOY", `{"id":"`+id+`","state":"STARTED","flows":[]}`
	fk := deployFake(&state, &def)

	r := kittest.Run(t, fk, "llm-proxy", "deploy", id, "--label", "a-very-long-label-that-is-over-thirty-two-chars").WantCode(t, 0).JSON(t)
	if r["deploymentState"] != "DEPLOYED" || r["status"] != "deployed" {
		t.Fatalf("deploy result = %v", r)
	}

	if label := kittest.Str(kittest.Obj(kittest.LastBody(t, fk, "POST", v2+"/"+id+"/deployments"))["deploymentLabel"]); len(label) > 32 {
		t.Fatalf("label not cut to 32: %q", label)
	}

	// The deployment does not take: exit 6.
	state = "NEED_REDEPLOY"
	fk.Handle("POST", v2+"/"+id+"/deployments", func(kittest.Call) (int, string) { return 202, `{}` })
	kittest.Run(t, fk, "llm-proxy", "deploy", id).WantCode(t, 6)

	// A dry run plans and changes nothing.
	fk.Reset()
	kittest.Run(t, fk, "llm-proxy", "deploy", id, "--dry-run").WantCode(t, 0)
	kittest.AssertNoMutations(t, fk)

	// On a protected context a write needs a token.
	kittest.RunWith(t, fk, kittest.Opts{Protected: true}, "llm-proxy", "deploy", id).Refused(t)
	kittest.AssertNoMutations(t, fk)
}

// V4-07: a DEPLOYED proxy is left alone (idempotent: zero POSTs), and a
// STOPPED API is named in the plan (a deploy does not start it).
func TestDeployIsIdempotentAndNamesAStoppedAPI(t *testing.T) {
	state, def := "DEPLOYED", `{"id":"`+id+`","state":"STOPPED"}`
	fk := deployFake(&state, &def)

	r := kittest.Run(t, fk, "llm-proxy", "deploy", id).WantCode(t, 0).JSON(t)
	if r["status"] != "unchanged" || r["state"] != "STOPPED" {
		t.Fatalf("deploy of a DEPLOYED proxy = %v", r)
	}

	kittest.AssertNoMutations(t, fk)

	state = "NEED_REDEPLOY"
	_, _, notes := kittest.Run(t, fk, "llm-proxy", "deploy", id, "--dry-run").WantCode(t, 0).Plan(t)

	joined := strings.Join(notes, "|")
	if !strings.Contains(joined, "deploymentState before the deploy: NEED_REDEPLOY") || !strings.Contains(joined, "STOPPED") {
		t.Fatalf("notes = %v", notes)
	}
}

// the confirm token binds the stored definition, so a change
// made by someone else after the dry run is not deployed with an old token.
func TestDeployTokenBindsThePendingDefinition(t *testing.T) {
	state, def := "NEED_REDEPLOY", `{"id":"`+id+`","state":"STARTED","flows":[{"name":"a"}]}`
	fk := deployFake(&state, &def)

	tok := kittest.RunWith(t, fk, kittest.Opts{Protected: true}, "llm-proxy", "deploy", id, "--dry-run").WantCode(t, 0).Token(t)

	def = `{"id":"` + id + `","state":"STARTED","flows":[]}` // another actor's pending change
	kittest.RunWith(t, fk, kittest.Opts{Protected: true}, "llm-proxy", "deploy", id, "--confirm", tok).WantCode(t, 6)
	kittest.AssertNoMutations(t, fk)
}

// Every set section name works on get, and what get prints goes back through
// set unchanged: no PUT, status unchanged.
func TestGetSetRoundTripPerSection(t *testing.T) {
	fk := kittest.New().On("GET", pxy, 200, kittest.Fixture(t, "aim.llm-proxy")).
		On("GET", dep+"/general", 200, `{"deploymentState":"DEPLOYED"}`).
		On("GET", pxy+"/guardrails", 200, `{"request":[{"guardrailId":"g1","effects":[]}],"response":[]}`)
	for _, s := range []string{"endpoint-groups", "entrypoints", "flows"} {
		fk.On("GET", pxy+"/"+s, 200, kittest.Fixture(t, "aim.llm-proxy."+s))
	}

	for _, s := range []string{"providers", "endpoint-group:str-82a353", "entrypoints", "flows", "guardrails"} {
		got := kittest.Run(t, fk, "llm-proxy", "get", id, "--section", s, "-o", "json").WantCode(t, 0)

		r := kittest.Run(t, fk, "llm-proxy", "set", id, "--section", s, "-f", writeBody(t, got.Stdout), "-o", "json").
			WantCode(t, 0).JSON(t)
		if r["status"] != "unchanged" {
			t.Fatalf("%s: get then set is not a no-op: %v\nget printed %s", s, r, got.Stdout)
		}
	}

	kittest.AssertNoMutations(t, fk)

	// providers prints the body set sends: the derived routingName is gone.
	got := kittest.Run(t, fk, "llm-proxy", "get", id, "--section", "providers", "-o", "json").WantCode(t, 0).JSON(t)
	prov := kittest.Obj(kittest.List(got["providers"])[0])
	if _, ok := prov["routingName"]; ok || prov["kind"] != "inline" {
		t.Fatalf("providers projection = %v", got)
	}

	kittest.Run(t, fk, "llm-proxy", "get", id, "--section", "endpoint-group:nope").WantCode(t, 5)
	kittest.Run(t, fk, "llm-proxy", "get", id, "--section", "endpoint-group:").WantCode(t, 2)
}
