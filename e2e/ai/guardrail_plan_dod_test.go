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
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// P11.9: the guardrail
// deploy/get/list/deployments/ undeploy/update/rollback leaves and the plan
// create/list/publish/close/ update leaves to the full DoD: every write
// read back from the raw API, every W re-run and every D re-run sends
// nothing, reads equal the raw API (sandwich), errors before any write. The
// plan leaves run on a run-owned MCP, LLM and A2A proxy each.
func TestP119_GuardrailAndPlanLeaves(t *testing.T) {
	requireWrite(t)

	t.Run("guardrail", p119Guardrail)
	t.Run("plan-mcp", func(t *testing.T) { p119Plans(t, mcpFixture(t, "p119"), "mcp-proxies") })
	t.Run("plan-llm", func(t *testing.T) {
		id := p119LLM(t)
		p119Plans(t, id, "llm-proxies")
		p119Keyless(t, id, "llm-proxies")
	})
	t.Run("plan-a2a", func(t *testing.T) {
		id := p119A2A(t)
		p119Plans(t, id, "a2a-proxies")
		p119Keyless(t, id, "a2a-proxies")
	})
}

// p119Exit runs a command that must exit with code and send no write.
func p119Exit(t *testing.T, code int, args ...string) {
	t.Helper()

	before := len(mutating(t))

	if r := ai(t, "P11.9", args...); r.Code != code {
		t.Fatalf("%s: exit %d (%s), want %d", strings.Join(args[:min(3, len(args))], " "), r.Code, errorCode(r.Stderr), code)
	}

	if n := len(mutating(t)) - before; n != 0 {
		t.Fatalf("%s sent %d mutating request(s), want 0", strings.Join(args[:min(3, len(args))], " "), n)
	}
}

// p119Unchanged is an idempotent re-run: zero writes, status unchanged.
func p119Unchanged(t *testing.T, args ...string) {
	t.Helper()

	if s := platformStr(noMutation(t, "P11.9", args...), "status"); s != "unchanged" && s != "exists" {
		t.Fatalf("re-run of %s: status %s", strings.Join(args[:min(3, len(args))], " "), s)
	}
}

// p119Raw reads the raw guardrail.
func p119Raw(t *testing.T, gr string) map[string]any {
	t.Helper()

	var m map[string]any

	platformRawJSON(t, gr, &m)

	return m
}

// p119Pattern is the pattern of the first policy of a guardrail document.
func p119Pattern(m map[string]any) string {
	pols, _ := m["policies"].([]any)
	if len(pols) == 0 {
		return ""
	}

	p, _ := pols[0].(map[string]any)
	conf, _ := p["configuration"].(map[string]any)

	return asString(conf["pattern"])
}

func p119Policies(pattern string) []any {
	return []any{map[string]any{
		"name": "dr-e2e marker", "policy": "guardrail-llm-rule", "enabled": true,
		"configuration": map[string]any{"action": "BLOCK", "pattern": pattern},
	}}
}

func p119Guardrail(t *testing.T) {
	name := runPrefix() + "p119-gr"
	first, second := "dr-e2e-never-matches-[0-9]{15}", "dr-e2e-never-matches-[0-9]{16}"

	created := aiOK(t, "P11.9", "guardrail", "create", "--name", name, "--phase", "REQUEST", "--api-type", "llm-proxy",
		"--policy-file", writeTemp(t, "p119-pol.json", p119Policies(first)))
	id := platformStr(created, "id")
	gr := gammaBase + "/guardrails/" + url.PathEscape(id)

	t.Cleanup(func() {
		if st, _ := rawGet(t, gr); st == http.StatusOK {
			u, _ := rawDoJSON(t, http.MethodPost, gr+"/_undeploy", nil)
			d, _ := rawDoJSON(t, http.MethodDelete, gr, nil)
			t.Logf("cleanup guardrail: undeploy %d delete %d", u, d)
		}
	})

	p119GuardrailReads(t, id, gr, name)

	// Deploy only a guardrail that reaches no API of another run.
	if apis, _ := platformList(t, "P11.9", "guardrail", "apis", id); len(apis) != 0 {
		t.Skip("SKIP guardrail-reach: the new guardrail reaches an API")
	}

	// deploy (W): raw DEPLOYED with the revision the CLI reports; re-run 0.
	d := aiOK(t, "P11.9", "guardrail", "deploy", id)
	raw := p119Raw(t, gr)
	rev1 := platformStr(raw, "deployedRevisionId")

	if platformStr(d, "state") != "DEPLOYED" || platformStr(raw, "lifecycleState") != "DEPLOYED" || rev1 == "" || platformStr(d, "deployedRevisionId") != rev1 {
		t.Fatalf("deploy: cli %s/%s, raw %s", platformStr(d, "state"), platformStr(d, "deployedRevisionId"), platformStr(raw, "lifecycleState"))
	}

	proxy.Register(rev1)
	p119Unchanged(t, "guardrail", "deploy", id)
	p119Deployments(t, id, gr, rev1)

	// update (W): a description is not a weakening; raw read-back, re-run 0.
	desc := writeTemp(t, "p119-desc.json", map[string]any{"description": "gctl ai e2e p119"})
	aiOK(t, "P11.9", "guardrail", "update", id, "-f", desc)

	if raw = p119Raw(t, gr); platformStr(raw, "description") != "gctl ai e2e p119" {
		t.Fatal("raw description after update")
	}

	p119Unchanged(t, "guardrail", "update", id, "-f", desc)

	// update of the policy configuration of a live guardrail:
	// dangerous, raw read-back, re-run 0.
	v2 := writeTemp(t, "p119-v2.json", map[string]any{"policies": p119Policies(second)})
	platformConfirmed(t, "P11.9", "guardrail", "update", id, "-f", v2)

	if raw = p119Raw(t, gr); p119Pattern(raw) != second {
		t.Fatal("raw pattern after the dangerous update")
	}

	p119Unchanged(t, "guardrail", "update", id, "-f", v2)

	// deploy of the changed policy: dangerous; a new revision.
	d = platformConfirmed(t, "P11.9", "guardrail", "deploy", id)
	rev2 := platformStr(p119Raw(t, gr), "deployedRevisionId")

	if rev2 == "" || rev2 == rev1 || platformStr(d, "deployedRevisionId") != rev2 {
		t.Fatal("the second deploy did not make a new revision")
	}

	proxy.Register(rev2)

	// rollback (D) to the first deployment: raw policy back to the first
	// pattern, a draft (PENDING); the re-run sends nothing.
	before := p119Raw(t, gr)
	rb := platformConfirmed(t, "P11.9", "guardrail", "rollback", id, rev1)
	raw = p119Raw(t, gr)

	if p119Pattern(raw) != first || platformStr(raw, "lifecycleState") != "PENDING" || platformStr(rb, "restoredFrom") != rev1 ||
		fmt.Sprint(raw["version"]) == fmt.Sprint(before["version"]) || platformStr(raw, "deployedRevisionId") != rev2 {
		t.Fatalf("rollback: raw pattern restored %v, state %s", p119Pattern(raw) == first, platformStr(raw, "lifecycleState"))
	}

	p119Unchanged(t, "guardrail", "rollback", id, rev1)

	// Errors before any write: an unknown deployment (exit 5), a label
	// over 256 characters (exit 2).
	p119Exit(t, 5, "guardrail", "rollback", id, "00000000-0000-4000-8000-000000000119")
	p119Exit(t, 2, "guardrail", "deploy", id, "--label", strings.Repeat("x", 257))

	// undeploy (D): raw UNDEPLOYED; the re-run sends nothing.
	if u := platformConfirmed(t, "P11.9", "guardrail", "undeploy", id); platformStr(u, "state") != "UNDEPLOYED" {
		t.Fatalf("undeploy: %s", platformStr(u, "state"))
	}

	if s := platformStr(p119Raw(t, gr), "lifecycleState"); s != "UNDEPLOYED" {
		t.Fatalf("raw state after undeploy: %s", s)
	}

	p119Unchanged(t, "guardrail", "undeploy", id)
	platformConfirmed(t, "P11.9", "guardrail", "delete", id)
	p119Exit(t, 5, "guardrail", "get", id)
}

// p119GuardrailReads: get equals the raw document; list --all holds the
// run's guardrail and its total equals the raw total (sandwich).
func p119GuardrailReads(t *testing.T, id, gr, name string) {
	t.Helper()

	got := aiOK(t, "P11.9", "guardrail", "get", id)
	raw := p119Raw(t, gr)

	for _, k := range []string{"id", "name", "phase", "lifecycleState", "version"} {
		if fmt.Sprint(got[k]) != fmt.Sprint(raw[k]) || raw[k] == nil {
			t.Fatalf("guardrail get %s: cli %v raw %v", k, got[k], raw[k])
		}
	}

	if p119Pattern(got) != p119Pattern(raw) {
		t.Fatal("guardrail get: policies differ from the raw document")
	}

	sandwich(t, func() string {
		var env struct {
			Data       []map[string]any `json:"data"`
			Pagination struct {
				TotalCount int `json:"totalCount"`
			} `json:"pagination"`
		}

		platformRawJSON(t, gammaBase+"/guardrails?page=1&perPage=100", &env)

		return p119Names(env.Data, env.Pagination.TotalCount)
	}, func() string {
		data, total := platformList(t, "P11.9", "guardrail", "list", "--all")

		return p119Names(data, total)
	})

	if data, _ := platformList(t, "P11.9", "guardrail", "list", "--all"); !p118Named(data, name) {
		t.Fatal("guardrail list --all does not hold the run's guardrail")
	}
}

// p119Names is "total:sorted ids" of a list.
func p119Names(data []map[string]any, total int) string {
	ids := make([]string, 0, len(data))
	for _, d := range data {
		ids = append(ids, platformStr(d, "id"))
	}

	sort.Strings(ids)

	return strings.Join(append([]string{strconv.Itoa(total)}, ids...), ",")
}

// p119Deployments: the deployment list equals the raw list (sandwich), one
// deployment equals its raw document and carries gctl's default label.
func p119Deployments(t *testing.T, id, gr, rev string) {
	t.Helper()

	sandwich(t, func() string {
		var env struct {
			Data       []map[string]any `json:"data"`
			Pagination struct {
				TotalCount int `json:"totalCount"`
			} `json:"pagination"`
		}

		platformRawJSON(t, gr+"/deployments?page=1&perPage=100", &env)

		return p119Names(env.Data, env.Pagination.TotalCount)
	}, func() string {
		data, total := platformList(t, "P11.9", "guardrail", "deployments", id, "--all")

		return p119Names(data, total)
	})

	one := aiOK(t, "P11.9", "guardrail", "deployments", id, "--deployment", rev)

	var raw map[string]any

	platformRawJSON(t, gr+"/deployments/"+url.PathEscape(rev), &raw)

	if platformStr(one, "id") != rev || platformStr(one, "label") != platformStr(raw, "label") || platformStr(raw, "label") != "gctl ai guardrail deploy" {
		t.Fatalf("deployment %s: label cli %q raw %q", rev, platformStr(one, "label"), platformStr(raw, "label"))
	}
}

// p119LLM creates a run-owned LLM proxy with the CLI leaf (L4b.2) and
// deletes it when the test ends.
func p119LLM(t *testing.T) string {
	t.Helper()

	created := aiOK(t, "P11.9", "llm-proxy", "create", "--name", runPrefix()+"p119-llm", "--target", "https://example.com/v1",
		"--model", runPrefix()+"p119-m")
	id := platformStr(created, "id")

	t.Cleanup(func() {
		if st, _ := rawGet(t, gammaBase+"/modules/aim/llm-proxies/"+url.PathEscape(id)); st == http.StatusOK {
			code, _ := rawDoJSON(t, http.MethodDelete, gammaBase+"/modules/aim/deployable/"+url.PathEscape(id)+"?kind=LLM", nil)
			t.Logf("cleanup LLM proxy: %d", code)
		}
	})

	return id
}

// p119A2A creates a run-owned A2A proxy with the CLI leaf (K5b.2) and
// deletes it when the test ends.
func p119A2A(t *testing.T) string {
	t.Helper()

	name := runPrefix() + "p119-a2a"
	created := aiOK(t, "P11.9", "a2a-proxy", "create", "--name", name, "--context-path", "/"+name,
		"--target-url", "https://example.com/.well-known/agent-card.json")
	id := platformStr(created, "id")

	t.Cleanup(func() { agentDeleteProxy(t, id) })

	return id
}

// p119RawPlan reads one plan from the raw AIM plan list of the proxy.
func p119RawPlan(t *testing.T, plans, id string) map[string]any {
	t.Helper()

	var list []map[string]any

	platformRawJSON(t, plans, &list)

	for _, p := range list {
		if platformStr(p, "id") == id {
			return p
		}
	}

	t.Fatalf("plan %s is not in the raw list", id)

	return nil
}

// p119Header is the custom API key header of a raw plan.
func p119Header(p map[string]any) string {
	sec, _ := p["security"].(map[string]any)
	conf, _ := sec["configuration"].(map[string]any)

	return asString(conf["apiKeyHeader"])
}

func p119Plans(t *testing.T, apiID, coll string) {
	plans := gammaBase + "/modules/aim/" + coll + "/" + url.PathEscape(apiID) + "/plans"

	// list equals the raw list, also with --status (sandwich).
	for _, status := range []string{"", "PUBLISHED"} {
		sandwich(t, func() string {
			var list []map[string]any

			platformRawJSON(t, plans, &list)

			kept := list[:0]

			for _, p := range list {
				if status == "" || platformStr(p, "status") == status {
					kept = append(kept, p)
				}
			}

			return planIDs(kept)
		}, func() string {
			args := []string{"plan", "list", "--api", apiID}
			if status != "" {
				args = append(args, "--status", status)
			}

			data, _ := platformList(t, "P11.9", args...)

			return planIDs(data)
		})
	}

	// create (W) from flags: every field sent is in the raw plan; re-run 0.
	name := runPrefix() + "p119-" + strings.SplitN(coll, "-", 2)[0]
	args := []string{"plan", "create", "--api", apiID, "--name", name, "--security", "api-key", "--validation", "auto",
		"--header", "X-Dr-E2e-Key", "--description", "gctl ai e2e p119"}

	created := aiOK(t, "P11.9", args...)
	id := platformStr(created, "id")
	raw := p119RawPlan(t, plans, id)

	if platformStr(raw, "name") != name || platformStr(raw, "status") != "STAGING" || platformStr(raw, "validation") != "AUTO" ||
		platformStr(raw, "description") != "gctl ai e2e p119" || p119Header(raw) != "X-Dr-E2e-Key" {
		t.Fatalf("raw plan after create: status %s validation %s header %q", platformStr(raw, "status"), platformStr(raw, "validation"), p119Header(raw))
	}

	if again := noMutation(t, "P11.9", args...); platformStr(again, "id") != id || platformStr(again, "status") != "exists" {
		t.Fatalf("create re-run: %s", platformStr(again, "status"))
	}

	// update (W): characteristics; raw read-back; re-run 0.
	ch := writeTemp(t, "p119-ch-"+coll+".json", map[string]any{"characteristics": []any{"dr-e2e"}})
	aiOK(t, "P11.9", "plan", "update", "--api", apiID, id, "-f", ch)

	if c, _ := p119RawPlan(t, plans, id)["characteristics"].([]any); len(c) != 1 || asString(c[0]) != "dr-e2e" {
		t.Fatal("raw characteristics after update")
	}

	p119Unchanged(t, "plan", "update", "--api", apiID, id, "-f", ch)

	// update of the security configuration (same type): dangerous; raw
	// read-back; re-run 0.
	sec := writeTemp(t, "p119-sec-"+coll+".json", map[string]any{"security": map[string]any{"type": "API_KEY",
		"configuration": map[string]any{"source": "HEADER", "enableCustomApiKeyHeader": true, "apiKeyHeader": "X-Dr-E2e-Key2"}}})
	platformConfirmed(t, "P11.9", "plan", "update", "--api", apiID, id, "-f", sec)

	if h := p119Header(p119RawPlan(t, plans, id)); h != "X-Dr-E2e-Key2" {
		t.Fatalf("raw header after the security update: %q", h)
	}

	p119Unchanged(t, "plan", "update", "--api", apiID, id, "-f", sec)

	// publish (W): raw PUBLISHED; re-run 0.
	if p := aiOK(t, "P11.9", "plan", "publish", "--api", apiID, id); platformStr(p, "state") != "PUBLISHED" {
		t.Fatalf("publish: %s", platformStr(p, "state"))
	}

	if s := platformStr(p119RawPlan(t, plans, id), "status"); s != "PUBLISHED" {
		t.Fatalf("raw status after publish: %s", s)
	}

	p119Unchanged(t, "plan", "publish", "--api", apiID, id)

	// close (D): raw CLOSED; the re-run sends nothing (the AIM list keeps
	// closed plans); publishing a closed plan is a conflict before any write.
	if c := platformConfirmed(t, "P11.9", "plan", "close", "--api", apiID, id); platformStr(c, "state") != "CLOSED" {
		t.Fatalf("close: %s", platformStr(c, "state"))
	}

	if s := platformStr(p119RawPlan(t, plans, id), "status"); s != "CLOSED" {
		t.Fatalf("raw status after close: %s", s)
	}

	p119Unchanged(t, "plan", "close", "--api", apiID, id)
	p119Exit(t, 6, "plan", "publish", "--api", apiID, id)
	p119Exit(t, 5, "plan", "close", "--api", apiID, "00000000-0000-4000-8000-000000000119")
}

// p119Keyless (s4): a keyless plan on an LLM or A2A proxy, which spell the
// type KEY_LESS (MCP: KEYLESS, P11.1). create (D) is refused without a token
// and stored KEY_LESS in STAGING; the re-run sends nothing; publish (D)
// stores PUBLISHED while the proxy is not DEPLOYED with it (the publish
// needs a deploy to reach the gateway, and this test never deploys), so no
// unauthenticated route is opened; close (D).
func p119Keyless(t *testing.T, apiID, coll string) {
	plans := gammaBase + "/modules/aim/" + coll + "/" + url.PathEscape(apiID) + "/plans"
	name := runPrefix() + "p119-kl-" + strings.SplitN(coll, "-", 2)[0]
	args := []string{"plan", "create", "--api", apiID, "--name", name, "--security", "keyless"}

	created := platformConfirmed(t, "P11.9", args...)
	id := platformStr(created, "id")
	raw := p119RawPlan(t, plans, id)
	sec, _ := raw["security"].(map[string]any)

	if platformStr(sec, "type") != "KEY_LESS" || platformStr(raw, "status") != "STAGING" || platformStr(created, "security") != "KEY_LESS" {
		t.Fatalf("keyless create: cli security %s, raw security %s status %s", platformStr(created, "security"),
			platformStr(sec, "type"), platformStr(raw, "status"))
	}

	p119Unchanged(t, args...)

	if p := platformConfirmed(t, "P11.9", "plan", "publish", "--api", apiID, id); platformStr(p, "state") != "PUBLISHED" {
		t.Fatalf("keyless publish: %s", platformStr(p, "state"))
	}

	if s := platformStr(p119RawPlan(t, plans, id), "status"); s != "PUBLISHED" {
		t.Fatalf("raw status after the keyless publish: %s", s)
	}

	if s := p1112State(t, apiID); s == "DEPLOYED" {
		t.Fatalf("deploymentState after the keyless publish is %s: the keyless plan may be on the gateway", s)
	} else {
		t.Logf("%s: deploymentState after the keyless publish: %s", coll, s)
	}

	p119Unchanged(t, "plan", "publish", "--api", apiID, id)

	if c := platformConfirmed(t, "P11.9", "plan", "close", "--api", apiID, id); platformStr(c, "state") != "CLOSED" {
		t.Fatalf("keyless close: %s", platformStr(c, "state"))
	}

	if s := platformStr(p119RawPlan(t, plans, id), "status"); s != "CLOSED" {
		t.Fatalf("raw status after the keyless close: %s", s)
	}
}
