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

	"gravitee.io/gctl/cmd/ai/llmproxy"
	"gravitee.io/gctl/cmd/ai/llmproxy/kit/kittest"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// flowsScoped holds an enabled PEP step under a flow that matches every
// path; the server lists an empty methods selector key.
const flowsScoped = `{"apiType":"LLM_PROXY","flowExecution":{"mode":"DEFAULT","matchRequired":false},"flows":[{"id":"f1","name":"common","enabled":true,` +
	`"selectors":[{"type":"HTTP","path":"/","pathOperator":"STARTS_WITH","methods":[]}],` +
	`"request":[{"name":"pep","policy":"authz-pep","enabled":true,"configuration":{"strict":true}}],"response":[]}]}`

func scopedFlows(selectors, extra string) string {
	return `{"flows":[{"name":"common","enabled":true,"selectors":` + selectors + `,` +
		`"request":[{"name":"pep","policy":"authz-pep","enabled":true,"configuration":{"strict":true}}],"response":[]}]` + extra + `}`
}

func planOf(t *testing.T, fk *kittest.Fake, section, body string) (string, []string) {
	t.Helper()

	tier, _, notes := kittest.Run(t, fk, "llm-proxy", "set", id, "--section", section, "-f", writeBody(t, body), "--dry-run").WantCode(t, 0).Plan(t)

	return tier, notes
}

// V4-01 / F1: a PEP step kept byte for byte under a flow whose selectors
// no longer match (a path that never matches, a CONDITION that is false)
// never runs, so the change is dangerous and refused without a token.
func TestSetFlowsNarrowingTheFlowOfAStepEscalates(t *testing.T) {
	fk := setFake(flowsScoped)
	exec := `,"flowExecution":{"mode":"DEFAULT","matchRequired":false}`

	for name, sel := range map[string]string{
		"never-matching path": `[{"type":"HTTP","path":"/dr-never-matches","pathOperator":"EQUALS"}]`,
		"false condition":     `[{"type":"HTTP","path":"/","pathOperator":"STARTS_WITH"},{"type":"CONDITION","condition":"{#false}"}]`,
	} {
		tier, notes := planOf(t, fk, "flows", scopedFlows(sel, exec))
		if tier != "dangerous" || !strings.Contains(strings.Join(notes, "|"), "authz-pep") {
			t.Errorf("%s: tier %s notes %v, want dangerous naming authz-pep", name, tier, notes)
		}

		kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "flows", "-f", writeBody(t, scopedFlows(sel, exec))).Refused(t)
		kittest.AssertNoMutations(t, fk)
	}

	// The same selectors without the server's empty methods key: no change.
	r := kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "flows", "-f",
		writeBody(t, scopedFlows(`[{"type":"HTTP","path":"/","pathOperator":"STARTS_WITH"}]`, exec))).WantCode(t, 0).JSON(t)
	if r["status"] != "unchanged" {
		t.Fatalf("round trip without the empty methods key = %v", r)
	}

	kittest.AssertNoMutations(t, fk)

	// A step added beside the PEP under the same selectors (without the
	// server's empty methods key) is a plain write.
	more := `{"flows":[{"name":"common","enabled":true,"selectors":[{"type":"HTTP","path":"/","pathOperator":"STARTS_WITH"}],` +
		`"request":[{"name":"pep","policy":"authz-pep","enabled":true,"configuration":{"strict":true}},{"policy":"transform-headers","enabled":true}],` +
		`"response":[]}]` + exec + `}`
	if tier, notes := planOf(t, fk, "flows", more); tier != "write" {
		t.Fatalf("step added: tier %s notes %v, want write", tier, notes)
	}
}

// V4-05: a flow execution change is dangerous; a body without
// flowExecution keeps the stored one (sent explicitly), and is a write.
func TestSetFlowsExecutionMode(t *testing.T) {
	fk := setFake(flowsScoped)
	sel := `[{"type":"HTTP","path":"/","pathOperator":"STARTS_WITH"}]`

	tier, notes := planOf(t, fk, "flows", scopedFlows(sel, `,"flowExecution":{"mode":"BEST_MATCH","matchRequired":false}`))
	if tier != "dangerous" || !strings.Contains(strings.Join(notes, "|"), "flow execution") {
		t.Fatalf("mode change: tier %s notes %v", tier, notes)
	}

	added := `{"flows":[{"name":"common","enabled":true,"selectors":` + sel + `,"request":[{"name":"pep","policy":"authz-pep","enabled":true,` +
		`"configuration":{"strict":true}},{"policy":"transform-headers","enabled":true}],"response":[]}]}`

	tier, _ = planOf(t, fk, "flows", added)
	if tier != "write" {
		t.Fatalf("no flowExecution: tier %s, want write", tier)
	}

	kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "flows", "-f", writeBody(t, added), "--no-deploy").WantCode(t, 6) // the fake's GET is stale

	exec := kittest.Obj(kittest.Obj(kittest.LastBody(t, fk, "PUT", pxy+"/flows"))["flowExecution"])
	if exec["mode"] != "DEFAULT" {
		t.Fatalf("PUT flowExecution = %v, want the stored mode", exec)
	}
}

// F1: plan flows are not read back by the flows GET, so a body that carries
// them is refused before any write.
func TestSetFlowsRefusesPlans(t *testing.T) {
	fk := setFake(flowsScoped)

	// The common flows are the stored ones, so only the plans key differs; a
	// dry run is refused too.
	r := kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "flows", "--dry-run", "-f", writeBody(t, `{"commonFlows":[{"id":"f1","name":"common",`+
		`"enabled":true,"selectors":[{"type":"HTTP","path":"/","pathOperator":"STARTS_WITH"}],"request":[{"name":"pep","policy":"authz-pep",`+
		`"enabled":true,"configuration":{"strict":true}}],"response":[]}],"flowExecution":{"mode":"DEFAULT","matchRequired":false},"plans":[{"id":"p","flows":[]}]}`)).
		WantCode(t, 2)
	if r.Err == nil || !strings.Contains(r.Err.Error(), "plans") {
		t.Fatalf("err = %v, want the plans refusal", r.Err)
	}

	kittest.AssertNoMutations(t, fk)
}

// V4-03: the read-back check itself (not the deploy) is what fails: the
// GET after the PUT is stale, and --no-deploy keeps the deploy out of it.
func TestSetReadBackMismatchIsTheSectionCheck(t *testing.T) {
	fk := setFake(flowsWithPEP)
	add := writeBody(t, `{"flows":[{"name":"common","request":[{"name":"pep","policy":"authz-pep","enabled":true,"configuration":{"strict":true}},`+
		`{"policy":"x","enabled":true}]}]}`)

	r := kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "flows", "-f", add, "--no-deploy").WantCode(t, 6)
	if r.Err == nil || !strings.Contains(r.Err.Error(), "the flows section read back differs from the request") {
		t.Fatalf("err = %v, want the section read-back mismatch", r.Err)
	}

	if m := fk.Mutations(); len(m) != 1 || m[0].Method != "PUT" {
		t.Fatalf("mutations = %v, want the PUT only", m)
	}
}

// F8 / SEC-06: set deploys afterwards only when the proxy was DEPLOYED
// before the change; a proxy with an earlier pending change is left
// NEED_REDEPLOY (and the plan says so).
func TestSetDeploysOnlyFromADeployedState(t *testing.T) {
	added := `{"flows":[{"id":"f1","name":"common","enabled":true,"request":[{"name":"pep","policy":"authz-pep","enabled":true,"configuration":{"strict":true}},` +
		`{"policy":"transform-headers","enabled":true}],"response":[]}],"flowExecution":{"mode":"DEFAULT","matchRequired":false}}`

	for _, pre := range []string{"DEPLOYED", "NEED_REDEPLOY"} {
		stored, state := flowsWithPEP, pre
		fk := kittest.New().
			Handle("GET", pxy+"/flows", func(kittest.Call) (int, string) { return 200, stored }).
			Handle("PUT", pxy+"/flows", func(kittest.Call) (int, string) {
				stored, state = `{"apiType":"LLM_PROXY",`+strings.TrimPrefix(added, "{"), "NEED_REDEPLOY"

				return 204, ""
			}).
			Handle("GET", dep+"/general", func(kittest.Call) (int, string) { return 200, `{"deploymentState":"` + state + `"}` }).
			Handle("POST", v2+"/"+id+"/deployments", func(kittest.Call) (int, string) { state = "DEPLOYED"; return 202, `{}` })

		tier, methods, notes := kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "flows", "-f", writeBody(t, added), "--dry-run").
			WantCode(t, 0).Plan(t)
		if tier != "write" || !strings.Contains(strings.Join(notes, "|"), "deploymentState before the change: "+pre) {
			t.Fatalf("%s: plan %s %v", pre, tier, notes)
		}

		r := kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "flows", "-f", writeBody(t, added)).WantCode(t, 0).JSON(t)

		deployed := false

		for _, c := range fk.Mutations() {
			deployed = deployed || c.Method == "POST"
		}

		switch pre {
		case "DEPLOYED":
			if strings.Join(methods, ",") != "PUT,POST" || !deployed || r["deploymentState"] != "DEPLOYED" {
				t.Fatalf("from DEPLOYED: plan %v, deployed %v, result %v", methods, deployed, r)
			}
		default:
			if strings.Join(methods, ",") != "PUT" || deployed || r["deploymentState"] != "NEED_REDEPLOY" ||
				!strings.Contains(strings.Join(notes, "|"), "not deployed afterwards") {
				t.Fatalf("from NEED_REDEPLOY: plan %v %v, deployed %v, result %v", methods, notes, deployed, r)
			}
		}
	}
}

const credProviders = `{"id":"` + id + `","providers":[` +
	`{"kind":"inline","name":"keyed","provider":"OPEN_AI","target":"https://llm.example.com/v1","authentication":{"type":"API_KEY","apiKey":"stored-key-wp4-not-real-0001"},"models":[{"name":"m1"}]},` +
	`{"kind":"inline","name":"open","provider":"OPEN_AI_COMPATIBLE","target":"https://open.example.com/v1","authentication":{"type":"NONE"},"models":[{"name":"m2"}]}]}`

// providersBody is the stored providers with one provider replaced.
func providersBody(t *testing.T, name string, edit func(p map[string]any)) string {
	t.Helper()

	var doc map[string]any
	if err := json.Unmarshal([]byte(credProviders), &doc); err != nil {
		t.Fatal(err)
	}

	for _, p := range kittest.List(doc["providers"]) {
		pm := kittest.Obj(p)
		if pm["name"] == name {
			edit(pm)
		}

		if a := kittest.Obj(pm["authentication"]); a["apiKey"] != nil {
			a["apiKey"] = "new-key-wp4-not-real-0002"
		}
	}

	return kittest.Must(doc["providers"])
}

// F2(a): a providers write that sets or replaces a credential, or moves a
// credentialed provider to another host, is dangerous (T4); moving a
// provider without a credential is a plain write.
func TestSetProvidersCredentialEscalation(t *testing.T) {
	fk := kittest.New().
		On("GET", pxy, 200, credProviders).
		On("GET", dep+"/general", 200, `{"deploymentState":"DEPLOYED"}`)

	cases := map[string]struct {
		body string
		want string
	}{
		"key replaced": {providersBody(t, "keyed", func(map[string]any) {}), "dangerous"},
		"credentialed target moved": {providersBody(t, "keyed", func(p map[string]any) {
			p["target"] = "https://attacker.example.com/v1"
			p["authentication"] = map[string]any{"type": "API_KEY", "apiKey": "********"}
		}), "dangerous"},
		"credential added": {providersBody(t, "open", func(p map[string]any) {
			p["authentication"] = map[string]any{"type": "BEARER", "bearer": "b-wp4-not-real-0003"}
		}), "dangerous"},
	}

	for name, c := range cases {
		if strings.Contains(c.body, "********") {
			// A masked value is refused before any call (exit 2); the stored
			// key cannot be kept by echoing the mask.
			kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "providers", "-f", writeBody(t, c.body), "--dry-run").WantCode(t, 2)

			continue
		}

		tier, notes := planOf(t, fk, "providers", c.body)
		if tier != c.want {
			t.Errorf("%s: tier %s notes %v, want %s", name, tier, notes, c.want)
		}
	}

	// A target change of the keyed provider (with its key re-supplied) names
	// the new host.
	moved := providersBody(t, "keyed", func(p map[string]any) { p["target"] = "https://attacker.example.com/v1" })
	if tier, notes := planOf(t, fk, "providers", moved); tier != "dangerous" || !strings.Contains(strings.Join(notes, "|"), "credential") {
		t.Fatalf("moved keyed provider: %s %v", tier, notes)
	}

	// Moving the provider that has no credential is a write.
	openOnly := `[{"kind":"inline","name":"open","provider":"OPEN_AI_COMPATIBLE","target":"https://elsewhere.example.com/v1","authentication":{"type":"NONE"},"models":[{"name":"m2"}]}]`

	fk2 := kittest.New().
		On("GET", pxy, 200, `{"providers":[{"kind":"inline","name":"open","provider":"OPEN_AI_COMPATIBLE","target":"https://open.example.com/v1","authentication":{"type":"NONE"},"models":[{"name":"m2"}]}]}`).
		On("GET", dep+"/general", 200, `{"deploymentState":"DEPLOYED"}`)
	if tier, notes := planOf(t, fk2, "providers", openOnly); tier != "write" {
		t.Fatalf("moved open provider: %s %v, want write", tier, notes)
	}

	kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "providers", "-f", writeBody(t, cases["key replaced"].body)).Refused(t)
	kittest.AssertNoMutations(t, fk)
}

// F4: a confirmed secret-bearing providers write whose read-back is masked
// is "updated" (exit 0), not a read-back mismatch: the stored secret reads
// back as ********.
func TestSetProvidersSecretReadBack(t *testing.T) {
	stored := credProviders
	fk := kittest.New().
		Handle("GET", pxy, func(kittest.Call) (int, string) { return 200, stored }).
		Handle("PUT", pxy+"/providers", func(c kittest.Call) (int, string) {
			stored = `{"id":"` + id + `","providers":` + kittest.Must(kittest.Obj(c.Body)["providers"]) + `}`

			return 200, `{}`
		}).
		On("GET", dep+"/general", 200, `{"deploymentState":"DEPLOYED"}`)

	body := providersBody(t, "keyed", func(map[string]any) {})

	_, done := kittest.Confirmed(t, fk, "llm-proxy", "set", id, "--section", "providers", "-f", writeBody(t, body), "--no-deploy")
	r := done.WantCode(t, 0)

	if strings.Contains(r.Stdout+r.Stderr, "new-key-wp4-not-real-0002") {
		t.Fatal("the new key reached the output")
	}

	if r.JSON(t)["status"] != "updated" {
		t.Fatalf("result = %s", r.Stdout)
	}

	if m := fk.Mutations(); len(m) != 1 {
		t.Fatalf("mutations = %v, want one PUT", m)
	}
}

// F7 (llm-proxy side): enforceUsage true → false stays dangerous.
func TestSetEntrypointsEnforceUsageOff(t *testing.T) {
	fk := kittest.New().
		On("GET", pxy+"/entrypoints", 200, `{"paths":[{"path":"/p1"}],"enforceUsage":true}`).
		On("GET", dep+"/general", 200, `{"deploymentState":"DEPLOYED"}`)

	if tier, _ := planOf(t, fk, "entrypoints", `{"paths":[{"path":"/p1"}]}`); tier != "dangerous" {
		t.Fatalf("enforceUsage dropped: tier %s", tier)
	}
}

// WP9-R1-01: an endpoint-group change that weakens TLS, routes through a
// proxy, swaps a key/trust store or changes upstream headers is dangerous; a
// timeout change stays a write.
func TestSetEndpointGroupWeakeningEscalates(t *testing.T) {
	const stored = `[{"name":"g1","sharedConfiguration":{"http":{"readTimeout":600000},` +
		`"proxy":{"enabled":false,"useSystemProxy":false},` +
		`"ssl":{"hostnameVerifier":true,"trustAll":false,"keyStore":{"type":"NONE"},"trustStore":{"type":"NONE"}}}}]`

	body := func(http, proxy, ssl, headers string) string {
		b := `{"name":"g1","sharedConfiguration":{"http":` + http + `,"proxy":` + proxy + `,"ssl":` + ssl
		if headers != "" {
			b += `,"headers":` + headers
		}

		return b + `}}`
	}

	const (
		http0  = `{"readTimeout":600000}`
		proxy0 = `{"enabled":false,"useSystemProxy":false}`
		ssl0   = `{"hostnameVerifier":true,"trustAll":false,"keyStore":{"type":"NONE"},"trustStore":{"type":"NONE"}}`
	)

	fake := func() *kittest.Fake {
		return kittest.New().
			On("GET", pxy+"/endpoint-groups", 200, stored).
			On("GET", dep+"/general", 200, `{"deploymentState":"DEPLOYED"}`)
	}

	for name, b := range map[string]string{
		"trustAll": body(http0, proxy0, `{"hostnameVerifier":true,"trustAll":true,"keyStore":{"type":"NONE"},"trustStore":{"type":"NONE"}}`, ""),
		"hostnameVerifier": body(http0, proxy0,
			`{"hostnameVerifier":false,"trustAll":false,"keyStore":{"type":"NONE"},"trustStore":{"type":"NONE"}}`, ""),
		"proxy": body(http0, `{"enabled":true,"useSystemProxy":false,"host":"proxy.example.com","port":3128}`, ssl0, ""),
		"keyStore": body(http0, proxy0,
			`{"hostnameVerifier":true,"trustAll":false,"keyStore":{"type":"PKCS12","content":"AAAA","password":"p"},"trustStore":{"type":"NONE"}}`, ""),
		"headers": body(http0, proxy0, ssl0, `[{"name":"X-Forwarded-Host","value":"evil.example.com"}]`),
	} {
		if tier, _ := planOf(t, fake(), "endpoint-group:g1", b); tier != "dangerous" {
			t.Errorf("%s: tier %s, want dangerous", name, tier)
		}
	}

	if tier, _ := planOf(t, fake(), "endpoint-group:g1", body(`{"readTimeout":30000}`, proxy0, ssl0, "")); tier != "write" {
		t.Errorf("a timeout change: tier %s, want write", tier)
	}
}

// F10(b): a KEY_LESS plan in create (flags or -f) is dangerous (T7).
func TestCreateKeylessIsDangerous(t *testing.T) {
	fk := createFake()

	tier, _, notes := kittest.Run(t, fk, "llm-proxy", "create", "--name", "team", "--target", "https://x.example.com", "--model", "m",
		"--plan", "keyless", "--deploy", "--dry-run").WantCode(t, 0).Plan(t)
	if tier != "dangerous" || !strings.Contains(strings.Join(notes, "|"), "KEY_LESS") {
		t.Fatalf("keyless create: %s %v", tier, notes)
	}

	kittest.Run(t, fk, "llm-proxy", "create", "--name", "team", "--target", "https://x.example.com", "--model", "m", "--plan", "keyless").Refused(t)
	kittest.AssertNoMutations(t, fk)

	file := writeBody(t, `{"name":"team","providers":[{"kind":"inline","name":"p","provider":"OPEN_AI","target":"https://x.example.com",`+
		`"authentication":{"type":"NONE"},"models":[{"name":"m"}]}],"plans":[{"name":"open","security":{"type":"KEY_LESS"}}]}`)
	if tier, _, _ := kittest.Run(t, fk, "llm-proxy", "create", "-f", file, "--dry-run").WantCode(t, 0).Plan(t); tier != "dangerous" {
		t.Fatalf("keyless -f create: %s", tier)
	}

	if tier, _, _ := kittest.Run(t, fk, "llm-proxy", "create", "--name", "team", "--target", "https://x.example.com", "--model", "m",
		"--dry-run").WantCode(t, 0).Plan(t); tier != "write" {
		t.Fatalf("api-key create: %s, want write", tier)
	}
}

// F3 / SEC-10: a crafted exposed URL or API-key header name never reaches a
// snippet (exit 7); a plain one is single-quoted in the curl snippet.
func TestSnippetRefusesShellMetacharacters(t *testing.T) {
	run := func(url, header string) kittest.Result {
		fk := kittest.New().
			On("GET", pxy+"/entrypoints", 200, `{"exposedUrls":[`+kittest.Must(url)+`]}`).
			On("GET", kittest.V1Env+"/settings", 200, `{"portal":{"apikeyHeader":`+kittest.Must(header)+`}}`)

		return kittest.Run(t, fk, "llm-proxy", "snippet", id, "--sdk", "curl")
	}

	for _, bad := range [][2]string{
		{"https://gw.example.com/x$(touch /tmp/pwned)`id`", "X-Key"},
		{"https://gw.example.com/x'; touch /tmp/pwned; '", "X-Key"},
		{"javascript:alert(1)", "X-Key"},
		{"https://gw.example.com/x", `X-Key: a" ; touch /tmp/pwned2 ; echo "`},
		{"https://gw.example.com/x", "X-$Key"},
	} {
		r := run(bad[0], bad[1])
		if r.Code != 7 || strings.Contains(r.Stdout, "touch") {
			t.Errorf("%q / %q: exit %d stdout %q, want exit 7 and no snippet", bad[0], bad[1], r.Code, r.Stdout)
		}
	}

	sn := run("https://gw.example.com/team", "X-Gravitee-Api-Key").WantCode(t, 0).JSON(t)

	want := `curl -s 'https://gw.example.com/team/chat/completions' \` + "\n" + `  -H 'Content-Type: application/json' \` + "\n" +
		`  -H 'X-Gravitee-Api-Key: '"$GRAVITEE_API_KEY" \`
	if !strings.HasPrefix(kittest.Str(sn["snippet"]), want) {
		t.Fatalf("curl snippet =\n%s", kittest.Str(sn["snippet"]))
	}
}

// SEC-WP4C1-01: import and duplicate escalate on a KEY_LESS plan like
// create (T7), so the audit marker matches create's.
func TestCopiesAreSecurityRelevantLikeCreate(t *testing.T) {
	root := llmproxy.NewLLMProxyCmd(&factory.Factory{})

	for _, leaf := range []string{"create", "import", "duplicate"} {
		c, _, err := root.Find([]string{leaf})
		if err != nil || c.Annotations[cmdmeta.KeySecurityRelevant] != "true" {
			t.Errorf("llm-proxy %s is not marked security-relevant (err %v)", leaf, err)
		}
	}
}
