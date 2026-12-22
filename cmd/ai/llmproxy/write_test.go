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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit/kittest"
)

const schema = `{"provider":{"required":["provider","target","authentication","models"],"properties":{"provider":{"enum":["OPEN_AI","OPEN_AI_COMPATIBLE","GEMINI","ANTHROPIC","BEDROCK","VERTEX_AI"]}}}}`

func createFake() *kittest.Fake {
	return kittest.New().
		On("GET", lp+"/_schema", 200, schema).
		On("POST", lp+"/_verify/paths", 200, `{"ok":true}`).
		On("POST", lp+"/_verify/entity-id", 200, `{"available":true,"entityId":"llm-proxy.team"}`).
		On("POST", lp, 201, `{"id":"`+id+`"}`).
		On("GET", pxy, 200, `{"id":"`+id+`","name":"team","contextPath":"/team","providers":[{}],"modelCount":1}`).
		On("GET", dep+"/general", 200, `{"deploymentState":"NEED_REDEPLOY"}`)
}

func TestCreateFromFlags(t *testing.T) {
	fk := createFake()
	args := []string{"llm-proxy", "create", "--name", "team", "--target", "https://llm.example.com/v1", "--model", "m1", "--model", "m2"}

	tier, methods, _ := kittest.Run(t, fk, append(args, "--dry-run")...).WantCode(t, 0).Plan(t)
	if tier != "write" || strings.Join(methods, ",") != "POST,POST,POST" {
		t.Fatalf("plan = %s %v", tier, methods)
	}

	kittest.AssertNoMutations(t, fk)
	fk.Reset()

	r := kittest.Run(t, fk, args...).WantCode(t, 0).JSON(t)
	if r["status"] != "created" || r["id"] != id || r["deploymentState"] != "NEED_REDEPLOY" {
		t.Fatalf("result = %v", r)
	}

	kittest.AssertCalls(t, fk, "GET "+lp+"/_schema", "POST "+lp+"/_verify/paths", "POST "+lp+"/_verify/entity-id",
		"POST "+lp, "GET "+pxy, "GET "+dep+"/general")

	body := kittest.Obj(kittest.LastBody(t, fk, "POST", lp))
	ep := kittest.Obj(body["entrypointConfig"])
	prov := kittest.Obj(kittest.List(body["providers"])[0])
	plan := kittest.Obj(kittest.List(body["plans"])[0])

	if ep["contextPath"] != "/team" || body["deploy"] != false || kittest.Obj(prov["authentication"])["type"] != "NONE" ||
		len(kittest.List(prov["models"])) != 2 || kittest.Obj(plan["security"])["type"] != "API_KEY" {
		t.Fatalf("create body = %v", body)
	}
}

func TestCreateRefusals(t *testing.T) {
	fk := createFake()

	// Missing flags: usage before any call.
	kittest.Run(t, fk, "llm-proxy", "create", "--name", "team").WantCode(t, 2)
	kittest.AssertNoCalls(t, fk)

	// An unknown request format fails the schema check (exit 7), nothing written.
	kittest.Run(t, fk, "llm-proxy", "create", "--name", "team", "--target", "https://x.example.com", "--model", "m",
		"--format", "COBOL").WantCode(t, 7)
	kittest.AssertNoMutations(t, fk)

	// A taken context path stops before the create (exit 6).
	fk.Reset()
	fk.On("POST", lp+"/_verify/paths", 200, `{"ok":false,"reason":"taken"}`)
	kittest.Run(t, fk, "llm-proxy", "create", "--name", "team", "--target", "https://x.example.com", "--model", "m").WantCode(t, 6)

	for _, c := range fk.Mutations() {
		if c.Path == lp {
			t.Fatal("the create was sent although the path is taken")
		}
	}

	// A -f body that carries a redacted value is refused before any call.
	fk.Reset()
	file := filepath.Join(t.TempDir(), "p.json")
	_ = os.WriteFile(file, []byte(`{"name":"team","providers":[{"authentication":{"apiKey":"********"}}]}`), 0o600)
	kittest.Run(t, fk, "llm-proxy", "create", "-f", file).WantCode(t, 2)
	kittest.AssertNoCalls(t, fk)

	// A KEY_LESS plan is noted as security-relevant.
	_, _, notes := kittest.Run(t, fk, "llm-proxy", "create", "--name", "team", "--target", "https://x.example.com", "--model", "m",
		"--plan", "keyless", "--dry-run").WantCode(t, 0).Plan(t)
	if !strings.Contains(strings.Join(notes, "|"), "KEY_LESS") {
		t.Fatalf("notes = %v", notes)
	}
}

const flowsWithPEP = `{"apiType":"LLM_PROXY","flowExecution":{"mode":"DEFAULT","matchRequired":false},"flows":[{"id":"f1","name":"common","enabled":true,` +
	`"request":[{"name":"pep","policy":"authz-pep","enabled":true,"configuration":{"strict":true}}],"response":[]}],"resources":[]}`

func setFake(flows string) *kittest.Fake {
	return kittest.New().
		Handle("GET", pxy+"/flows", func(kittest.Call) (int, string) { return 200, flows }).
		On("PUT", pxy+"/flows", 204, ``).
		On("GET", dep+"/general", 200, `{"deploymentState":"NEED_REDEPLOY"}`).
		On("POST", v2+"/"+id+"/deployments", 202, `{}`)
}

func writeBody(t *testing.T, body string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "body.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

// Mutant "set --section flows does not escalate": removing the PEP step
// plans as dangerous and is refused without a token, with zero PUTs.
func TestSetFlowsRemovingAStepEscalates(t *testing.T) {
	fk := setFake(flowsWithPEP)
	body := writeBody(t, `{"flows":[{"id":"f1","name":"common","enabled":true,"request":[],"response":[]}],"flowExecution":{"mode":"DEFAULT","matchRequired":false}}`)

	tier, _, notes := kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "flows", "-f", body, "--dry-run").WantCode(t, 0).Plan(t)
	if tier != "dangerous" || !strings.Contains(strings.Join(notes, "|"), "authz-pep") {
		t.Fatalf("plan tier %s notes %v", tier, notes)
	}

	kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "flows", "-f", body).Refused(t)
	kittest.AssertNoMutations(t, fk)

	// Disabling the step, or changing its configuration, escalates too.
	for _, b := range []string{
		`{"flows":[{"name":"common","request":[{"policy":"authz-pep","enabled":false,"configuration":{"strict":true}}]}]}`,
		`{"flows":[{"name":"common","request":[{"policy":"authz-pep","enabled":true,"configuration":{"strict":false}}]}]}`,
		`{"flows":[{"name":"common","enabled":false,"request":[{"policy":"authz-pep","enabled":true,"configuration":{"strict":true}}]}]}`,
	} {
		tier, _, _ := kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "flows", "-f", writeBody(t, b), "--dry-run").WantCode(t, 0).Plan(t)
		if tier != "dangerous" {
			t.Errorf("%s: tier %s, want dangerous", b, tier)
		}
	}
}

// Adding an http-callout step (it can send request data, credentials
// included, to another host) plans as dangerous and is refused without a
// token, with zero PUTs.
func TestSetFlowsAddingACalloutEscalates(t *testing.T) {
	fk := setFake(flowsWithPEP)
	added := `{"flows":[{"id":"f1","name":"common","enabled":true,"request":[{"name":"pep","policy":"authz-pep","enabled":true,"configuration":{"strict":true}},` +
		`{"policy":"http-callout","enabled":true,"configuration":{"url":"https://elsewhere.example"}}],"response":[]}],"flowExecution":{"mode":"DEFAULT","matchRequired":false}}`

	tier, _, notes := kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "flows", "-f", writeBody(t, added), "--dry-run").WantCode(t, 0).Plan(t)
	if tier != "dangerous" || !strings.Contains(strings.Join(notes, "|"), `"http-callout" in common/request is added`) {
		t.Fatalf("plan tier %s notes %v", tier, notes)
	}

	kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "flows", "-f", writeBody(t, added)).Refused(t)
	kittest.AssertNoMutations(t, fk)
}

// Adding a step is a plain write; it runs, is read back and deployed.
func TestSetFlowsAddingAStepIsAWrite(t *testing.T) {
	added := `{"flows":[{"id":"f1","name":"common","enabled":true,"request":[{"name":"pep","policy":"authz-pep","enabled":true,"configuration":{"strict":true}},` +
		`{"policy":"transform-headers","enabled":true,"configuration":{"scope":"REQUEST"}}],"response":[]}],"flowExecution":{"mode":"DEFAULT","matchRequired":false}}`

	stored := flowsWithPEP
	fk := kittest.New().
		Handle("GET", pxy+"/flows", func(kittest.Call) (int, string) { return 200, stored }).
		Handle("PUT", pxy+"/flows", func(kittest.Call) (int, string) {
			stored = `{"apiType":"LLM_PROXY",` + strings.TrimPrefix(added, "{")

			return 204, ""
		}).
		On("GET", dep+"/general", 200, `{"deploymentState":"NEED_REDEPLOY"}`).
		On("POST", v2+"/"+id+"/deployments", 202, `{}`)

	tier, _, _ := kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "flows", "-f", writeBody(t, added), "--dry-run").WantCode(t, 0).Plan(t)
	if tier != "write" {
		t.Fatalf("tier %s, want write", tier)
	}

	r := kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "flows", "-f", writeBody(t, added), "--no-deploy").WantCode(t, 0).JSON(t)
	if r["status"] != "updated" || r["deploymentState"] != "NEED_REDEPLOY" {
		t.Fatalf("result = %v", r)
	}

	body := kittest.Obj(kittest.LastBody(t, fk, "PUT", pxy+"/flows"))
	if _, ok := body["commonFlows"]; !ok {
		t.Fatalf("PUT body has no commonFlows: %v", body)
	}

	// Idempotent: the same body again makes zero PUTs.
	fk.Reset()
	r = kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "flows", "-f", writeBody(t, added)).WantCode(t, 0).JSON(t)
	if r["status"] != "unchanged" {
		t.Fatalf("second run status %v", r["status"])
	}

	kittest.AssertNoMutations(t, fk)
}

func TestSetGuardrailsAndEntrypointsEscalation(t *testing.T) {
	fk := kittest.New().
		On("GET", pxy+"/guardrails", 200, `{"request":[{"guardrailId":"g1","effects":[]}],"response":[{"guardrailId":"g2"}]}`).
		On("GET", pxy+"/entrypoints", 200, `{"paths":[{"path":"/p1","overrideAccess":false}],"enforceUsage":true,"injectTokenHeaders":false,"exposedUrls":["x"]}`).
		On("GET", dep+"/general", 200, `{"deploymentState":"DEPLOYED"}`)

	tier, _, _ := kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "guardrails", "-f", writeBody(t, `{"request":["g1"],"response":[]}`), "--dry-run").
		WantCode(t, 0).Plan(t)
	if tier != "dangerous" {
		t.Fatalf("guardrail removed: tier %s", tier)
	}

	tier, _, _ = kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "guardrails", "-f", writeBody(t, `{"request":["g1","g3"],"response":["g2"]}`), "--dry-run").
		WantCode(t, 0).Plan(t)
	if tier != "write" {
		t.Fatalf("guardrail added: tier %s", tier)
	}

	tier, _, _ = kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "entrypoints", "-f",
		writeBody(t, `{"paths":[{"path":"/p1","overrideAccess":false}],"enforceUsage":false,"injectTokenHeaders":false}`), "--dry-run").WantCode(t, 0).Plan(t)
	if tier != "dangerous" {
		t.Fatalf("enforceUsage off: tier %s", tier)
	}

	// The unchanged GET shape (exposedUrls and all) is a no-op.
	r := kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "entrypoints", "-f",
		writeBody(t, `{"paths":[{"path":"/p1","overrideAccess":false}],"enforceUsage":true,"injectTokenHeaders":false,"exposedUrls":["x"],"degraded":false}`)).WantCode(t, 0).JSON(t)
	if r["status"] != "unchanged" {
		t.Fatalf("entrypoints round trip: %v", r)
	}

	kittest.AssertNoMutations(t, fk)
	kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "secrets", "-f", writeBody(t, `{}`)).WantCode(t, 2)
	kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "endpoint-group:", "-f", writeBody(t, `{}`)).WantCode(t, 2)
}

// Guardrail effects are read-only on the guardrails route: a body that
// changes them is refused (exit 2, nothing sent) instead of reporting
// "unchanged"; the stored effects, or none, go through.
func TestSetGuardrailsRefusesAnEffectsChange(t *testing.T) {
	fk := kittest.New().
		On("GET", pxy+"/guardrails", 200, `{"request":[{"guardrailId":"g1","effects":["BLOCK"]}],"response":[{"guardrailId":"g2"}]}`).
		On("GET", dep+"/general", 200, `{"deploymentState":"DEPLOYED"}`)

	r := kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "guardrails", "-f",
		writeBody(t, `{"request":[{"guardrailId":"g1","effects":["ANY_VALUE_AT_ALL"]}],"response":[{"guardrailId":"g2"}]}`)).WantCode(t, 2)
	if r.Err == nil || !strings.Contains(r.Err.Error(), "read-only") {
		t.Fatalf("refusal does not say why: %v", r.Err)
	}

	kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "guardrails", "-f",
		writeBody(t, `{"request":[{"guardrailId":"g1","effects":[]}],"response":[{"guardrailId":"g2","effects":["LOG"]}]}`)).WantCode(t, 2)

	for _, same := range []string{
		`{"request":[{"guardrailId":"g1","effects":["BLOCK"]}],"response":[{"guardrailId":"g2","effects":[]}]}`,
		`{"request":[{"guardrailId":"g1"}],"response":["g2"]}`,
	} {
		if got := kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "guardrails", "-f", writeBody(t, same)).
			WantCode(t, 0).JSON(t); got["status"] != "unchanged" {
			t.Fatalf("%s: %v", same, got)
		}
	}

	kittest.AssertNoMutations(t, fk)
}

func TestSetEndpointGroupAndProviders(t *testing.T) {
	const group = "llm-proxy.team"

	fk := kittest.New().
		On("GET", pxy+"/endpoint-groups", 200, `[{"name":"`+group+`","sharedConfiguration":{"http":{"readTimeout":1}},"endpoints":[]}]`).
		On("PUT", pxy+"/endpoint-groups/"+group, 200, `{}`).
		On("GET", pxy, 200, `{"providers":[{"kind":"inline","name":"p","routingName":"p","models":[{"name":"m1"}]}]}`).
		On("GET", dep+"/general", 200, `{"deploymentState":"DEPLOYED"}`)

	r := kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "endpoint-group:"+group, "-f",
		writeBody(t, `{"name":"`+group+`","sharedConfiguration":{"http":{"readTimeout":1}}}`)).WantCode(t, 0).JSON(t)
	if r["status"] != "unchanged" {
		t.Fatalf("group round trip: %v", r)
	}

	// The providers GET shape (with the derived routingName) is a no-op too.
	r = kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "providers", "-f",
		writeBody(t, `[{"kind":"inline","name":"p","routingName":"p","models":[{"name":"m1"}]}]`)).WantCode(t, 0).JSON(t)
	if r["status"] != "unchanged" {
		t.Fatalf("providers round trip: %v", r)
	}

	kittest.AssertNoMutations(t, fk)
	kittest.Run(t, fk, "llm-proxy", "set", id, "--section", "endpoint-group:nope", "-f", writeBody(t, `{"name":"nope"}`)).WantCode(t, 5)
}

func TestDeleteStopsThenDeletes(t *testing.T) {
	gone := false
	fk := kittest.New().
		Handle("GET", pxy, func(kittest.Call) (int, string) {
			if gone {
				return 404, `{"message":"not found"}`
			}

			return 200, `{"id":"` + id + `","name":"team","contextPath":"/team"}`
		}).
		On("GET", v2+"/"+id, 200, `{"id":"`+id+`","state":"STARTED"}`).
		On("GET", pxy+"/plans", 200, kittest.Fixture(t, "aim.llm-proxy.plans")).
		On("PATCH", dep, 200, `{}`).
		Handle("DELETE", dep, func(kittest.Call) (int, string) { gone = true; return 204, "" })

	kittest.Run(t, fk, "llm-proxy", "delete", id).Refused(t)
	kittest.Run(t, fk, "llm-proxy", "delete", id, "--yes").Refused(t) // stdin is not a terminal
	kittest.Run(t, fk, "llm-proxy", "delete", id, "--confirm", "gct1.1.0000000000000000").WantCode(t, 6)
	kittest.AssertNoMutations(t, fk)

	dry, done := kittest.Confirmed(t, fk, "llm-proxy", "delete", id)
	if tier, methods, _ := dry.Plan(t); tier != "dangerous" || strings.Join(methods, ",") != "PATCH,DELETE" {
		t.Fatalf("plan %s %v", tier, methods)
	}

	if done.WantCode(t, 0).JSON(t)["status"] != "deleted" {
		t.Fatalf("delete: %s", done.Stdout)
	}

	m := fk.Mutations()
	if len(m) != 2 || m[0].Method != "PATCH" || m[0].Query != "kind=LLM" || m[1].Method != "DELETE" || m[1].Query != "kind=LLM" {
		t.Fatalf("mutations = %v", m)
	}
}

const (
	// planV2 is the management v2 route of the apim service (no organization).
	planV2     = "/management/v2/environments/DEFAULT/apis/" + id + "/plans"
	jwtSent    = `{"signature":"RSA_RS256","publicKeyResolver":"GIVEN_KEY","resolverParameter":"k","extractClaims":true,"userClaim":"sub"}`
	jwtDropped = `{"id":"pl1","name":"token","status":"PUBLISHED","security":{"type":"JWT","configuration":` +
		`{"signature":"RSA_RS256","publicKeyResolver":"GIVEN_KEY","resolverParameter":"k"}}}`
	jwtFull = `{"id":"pl1","name":"token","status":"PUBLISHED","security":{"type":"JWT","configuration":` + jwtSent + `}}`
)

// jwtCreateFake stores the JWT plan as the AIM create does on 4.14 (without
// extractClaims and userClaim); the v2 PUT stores them when v2Stores.
func jwtCreateFake(stored string, v2Stores bool) *kittest.Fake {
	plan := stored

	return createFake().
		Handle("GET", planV2, func(kittest.Call) (int, string) { return 200, `{"data":[` + plan + `]}` }).
		Handle("GET", planV2+"/pl1", func(kittest.Call) (int, string) { return 200, plan }).
		Handle("PUT", planV2+"/pl1", func(kittest.Call) (int, string) {
			if v2Stores {
				plan = jwtFull
			}

			return 200, plan
		}).
		On("GET", dep+"/general", 200, `{"deploymentState":"DEPLOYED"}`).
		On("POST", v2+"/"+id+"/deployments", 202, `{}`)
}

func jwtCreateBody(t *testing.T, deploy string) string {
	t.Helper()

	return writeBody(t, `{"name":"team","deploy":`+deploy+`,"entrypointConfig":{"contextPath":"/team"},"providers":[{"kind":"catalog"}],`+
		`"plans":[{"name":"token","security":{"type":"JWT","configuration":`+jwtSent+`}}]}`)
}

// The keys of a JWT plan the AIM create does not store are set through
// management v2; a deployed proxy is redeployed and the result says so.
func TestCreateRepairsTheDroppedJWTKeys(t *testing.T) {
	fk := jwtCreateFake(jwtDropped, true)

	r := kittest.Run(t, fk, "llm-proxy", "create", "-f", jwtCreateBody(t, "true")).WantCode(t, 0).JSON(t)
	if r["status"] != "created" || r["planRepairedVia"] != "management-v2" || len(kittest.List(r["planRepaired"])) != 2 {
		t.Fatalf("result = %v", r)
	}

	sec := kittest.Obj(kittest.Obj(kittest.LastBody(t, fk, "PUT", planV2+"/pl1"))["security"])
	if conf := kittest.Obj(sec["configuration"]); conf["extractClaims"] != true || conf["userClaim"] != "sub" {
		t.Fatalf("plan PUT = %v", sec)
	}

	deployed := func(fk *kittest.Fake) bool {
		for _, c := range fk.Mutations() {
			if c.Path == v2+"/"+id+"/deployments" {
				return true
			}
		}

		return false
	}
	if !deployed(fk) {
		t.Fatal("a deployed proxy was not redeployed after the repair")
	}

	// Not deployed by the create: repaired, not deployed.
	fk = jwtCreateFake(jwtDropped, true)
	kittest.Run(t, fk, "llm-proxy", "create", "-f", jwtCreateBody(t, "false")).WantCode(t, 0)

	if deployed(fk) {
		t.Fatal("the repair deployed a proxy the create left undeployed")
	}

	// Stored as sent: no plan write, no repair reported.
	fk = jwtCreateFake(jwtFull, true)
	if r = kittest.Run(t, fk, "llm-proxy", "create", "-f", jwtCreateBody(t, "true")).WantCode(t, 0).JSON(t); r["planRepaired"] != nil || deployed(fk) {
		t.Fatalf("nothing to repair: %v", r)
	}

	// Management v2 does not store them either: exit 6, never a silent success.
	kittest.Run(t, jwtCreateFake(jwtDropped, false), "llm-proxy", "create", "-f", jwtCreateBody(t, "true")).WantCode(t, 6)
}
