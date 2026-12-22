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
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/redact"
)

// TestFB_ReadsAndRefusals: version lists the gateways and the
// patch-tolerant verdict; doctor's pass count is a number and AI-GW-001
// runs; authz check takes an empty principal id; observe decisions takes
// --kind guardrail; explain of an unknown id still exits 5 after the
// decision fallback; a create with an empty id flag is refused before any
// call.
func TestFB_ReadsAndRefusals(t *testing.T) {
	requireLive(t)

	v := doc(t, gctl(t, "FB.version", 0, "version"))
	server := objOf(v["server"])

	if _, ok := v["compatible"].(bool); !ok || len(listOf(server["gateways"])) == 0 {
		t.Fatalf("FB.version: version: compatible %v, gateways %v", v["compatible"], server["gateways"])
	}

	r := runIn(t, "FB.doctor", "", "ai", "doctor", "--check", "AI-CONN-001,AI-GW-001,AI-VER-001", "-o", "json")
	if r.Code != 0 && r.Code != 10 {
		t.Fatalf("FB.doctor: doctor exit %d (%s)", r.Code, errCode(r.Stderr))
	}

	var report struct {
		Checks  []map[string]any `json:"checks"`
		Summary map[string]any   `json:"summary"`
	}

	if err := json.Unmarshal([]byte(r.Stdout), &report); err != nil {
		t.Fatalf("FB.doctor-summary: doctor report: %v", err)
	}

	if _, ok := report.Summary["pass"].(float64); !ok {
		t.Fatalf("FB.doctor-summary: summary.pass = %v, want a number", report.Summary["pass"])
	}

	gw := false

	for _, c := range report.Checks {
		gw = gw || c["id"] == "AI-GW-001"
	}

	if !gw {
		t.Fatal("FB.doctor: AI-GW-001 did not run")
	}

	if r := runIn(t, "FB.authz-empty-principal", "", "ai", "authz", "check", "--principal", `User::""`, "--action", "fb.none",
		"--resource", `MCPTool::"fb.none"`, "-o", "json"); r.Code != 0 && r.Code != 10 {
		t.Fatalf("FB.authz-empty-principal: authz check with an empty principal id: exit %d (%s)", r.Code, errCode(r.Stderr))
	}

	gctl(t, "FB.guardrail-decisions", 0, "observe", "decisions", "--kind", "guardrail", "--since", "1h")

	if r := runIn(t, "FB.explain-fallback", "", "ai", "explain", "00000000-0000-4000-8000-0000000000fb", "--wait", "0s", "-o", "json"); r.Code != 5 {
		t.Fatalf("FB.explain-fallback: explain of an unknown id: exit %d (%s)", r.Code, errCode(r.Stderr))
	}

	before := len(requestsOf(t))

	if r := runIn(t, "FB.empty-id-flag", "", "ai", "a2a-proxy", "create", "--name", runPrefix()+"fb-a2a", "--context-path",
		"/"+runPrefix()+"fb-a2a", "--target-url", "https://agents.example.com/a2a", "--agent", "", "--dry-run", "-o", "json"); r.Code != 2 {
		t.Fatalf("FB.empty-id-flag: --agent \"\": exit %d, want 2", r.Code)
	}

	if n := len(requestsOf(t)) - before; n != 0 {
		t.Fatalf("FB.empty-id-flag: the refused create sent %d request(s)", n)
	}
}

// TestFB_ApplicationsAndCredential: ai application create (and its
// idempotent re-run), apim application create -f - from stdin, and a BEARER
// credential from --secret-stdin.
func TestFB_ApplicationsAndCredential(t *testing.T) {
	requireWrite(t)

	p := runPrefix() + "fb"

	created := doc(t, gctl(t, "FB.application-create", 0, "application", "create", "--name", p+"-app"))
	appID := strOf(created, "id")

	if created["status"] != "created" || appID == "" {
		t.Fatalf("FB.application-create: create: %v", created)
	}

	fbDeleteApp(t, appID)

	assertNoMutation(t, func() {
		if again := doc(t, gctl(t, "FB.application-create", 0, "application", "create", "--name", p+"-app")); again["status"] != "unchanged" || strOf(again, "id") != appID {
			t.Fatalf("FB.application-create: re-run: %v", again)
		}
	})

	r := runIn(t, "FB.stdin-file", `{"name":"`+p+`-stdin","description":"gctl e2e; deleted by the run that created it"}`,
		"apim", "application", "create", "-f", "-", "-o", "json")
	if r.Code != 0 {
		t.Fatalf("FB.stdin-file: apim application create -f -: exit %d (%s)", r.Code, errCode(r.Stderr))
	}

	var stdinApp map[string]any
	if err := json.Unmarshal([]byte(r.Stdout), &stdinApp); err != nil || strOf(stdinApp, "name") != p+"-stdin" {
		t.Fatalf("FB.stdin-file: printed no application")
	}

	fbDeleteApp(t, strOf(stdinApp, "id"))

	cred := doc(t, gctlIn(t, "FB.bearer-credential", secretValue(t), 0, "credential", "create", "--name", p+"-bearer", "--strategy", "BEARER", "--secret-stdin"))
	credID := strOf(cred, "id")

	t.Cleanup(func() { cleanupDelete(t, gammaBase+"/credentials/"+url.PathEscape(credID)) })

	if got := rawObject(t, gammaBase+"/credentials/"+url.PathEscape(credID)); strOf(got, "strategy") != "BEARER" {
		t.Fatalf("FB.bearer-credential: stored strategy %q", strOf(got, "strategy"))
	}
}

// fbDeleteApp deletes an application of this run at the end of the test.
func fbDeleteApp(t *testing.T, appID string) {
	t.Helper()

	path := v1Base() + "/applications/" + url.PathEscape(appID)

	t.Cleanup(func() {
		if strOf(rawObject(t, path), "status") == "ARCHIVED" {
			return
		}

		if d := runCLI(t, "teardown", CLIOpts{}, "gctl", "apim", "application", "delete", appID, "-o", "json"); d.Code != 0 {
			t.Errorf("RESTORE-FAILED: application: delete exit %d (%s)", d.Code, errCode(d.Stderr))
		}
	})
}

// TestFB_LLMProxyFixes: on a run LLM proxy with a deployed guardrail
// attached: get --section providers round-trips through set; an effects
// change is refused; the guardrail undeploy is refused at plan time; the
// alert routes exit 8; a subscription with --metadata reads its metadata
// back and get shows it with the key ids; key reveal takes the file as an
// argument; observe tokens --by application answers.
func TestFB_LLMProxyFixes(t *testing.T) { //nolint:cyclop // one live scenario, checked step by step
	requireWrite(t)

	p := runPrefix() + "fbl"
	aim := gammaBase + "/modules/aim"

	grID := x1Guardrail(t, p)

	created := doc(t, gctl(t, "FB.section-round-trip", 0, "llm-proxy", "create", "--name", p, "--target", "https://llm.example.com/v1", "--model", p+"-m"))
	id := strOf(created, "id")
	xTeardown(t, "LLM proxy", aim+"/llm-proxies/"+url.PathEscape(id), "llm-proxy", "delete", id)

	attach := writeFile(t, "guardrails.json", map[string]any{"request": []any{map[string]any{"guardrailId": grID}}, "response": []any{}})
	gctl(t, "FB.guardrail-effects", 0, "llm-proxy", "set", id, "--section", "guardrails", "-f", attach)

	// Every set name works on get, and get's output goes back unchanged.
	groups := gctl(t, "FB.section-round-trip", 0, "llm-proxy", "get", id, "--section", "endpoint-groups")

	var gl []map[string]any
	if err := json.Unmarshal([]byte(groups.Stdout), &gl); err != nil || len(gl) == 0 {
		t.Fatalf("FB.section-round-trip: endpoint groups: %v", err)
	}

	for _, sec := range []string{"providers", "endpoint-group:" + strOf(gl[0], "name"), "guardrails", "entrypoints", "flows"} {
		got := gctl(t, "FB.section-round-trip", 0, "llm-proxy", "get", id, "--section", sec)
		f := filepath.Join(t.TempDir(), "section.json")

		if err := os.WriteFile(f, []byte(got.Stdout), 0o600); err != nil {
			t.Fatal(err)
		}

		assertNoMutation(t, func() {
			if out := doc(t, gctl(t, "FB.section-round-trip", 0, "llm-proxy", "set", id, "--section", sec, "-f", f)); out["status"] != "unchanged" {
				t.Fatalf("FB.section-round-trip: %s: get then set: %v", sec, out["status"])
			}
		})
	}

	// Effects are read-only on the guardrails route.
	effects := writeFile(t, "effects.json", map[string]any{"request": []any{map[string]any{"guardrailId": grID, "effects": []any{"ANY_VALUE_AT_ALL"}}}, "response": []any{}})
	assertNoMutation(t, func() {
		gctl(t, "FB.guardrail-effects", 2, "llm-proxy", "set", id, "--section", "guardrails", "-f", effects, "--dry-run")
	})

	// The guardrail runs on the proxy: undeploy is refused at plan time.
	assertNoMutation(t, func() {
		r := gctl(t, "FB.guardrail-undeploy", 6, "guardrail", "undeploy", grID, "--dry-run")
		if !strings.Contains(r.Stderr, id) {
			t.Fatalf("FB.guardrail-undeploy: the refusal does not name the proxy: %s", errCode(r.Stderr))
		}
	})

	// AIM serves alerts on MCP proxies only.
	gctl(t, "FB.alerts-off-mcp", 8, "deployable", "alert", "list", id)

	// An application, a plan, a subscription with metadata.
	app := doc(t, gctl(t, "FB.subscription-metadata", 0, "application", "create", "--name", p+"-app"))
	appID := strOf(app, "id")
	fbDeleteApp(t, appID)

	planID := xPlan(t, "FB.subscription-metadata", id, p+"-gold", "auto")

	sub := doc(t, gctl(t, "FB.subscription-metadata", 0, "subscription", "create", "--api", id, "--plan", planID, "--application", appID,
		"--metadata", "team=fb-payments", "--metadata", "tier=gold"))
	subID := strOf(sub, "id")

	// The values are printed masked; the stored ones are the values sent.
	if md := objOf(sub["metadata"]); sub["status"] != "created" || md["team"] != redact.Mask || md["tier"] != redact.Mask {
		t.Fatalf("FB.subscription-metadata: create: %v", sub)
	}

	if md := objOf(rawObject(t, v2Base+"/apis/"+url.PathEscape(id)+"/subscriptions/"+url.PathEscape(subID))["metadata"]); md["team"] != "fb-payments" {
		t.Fatalf("FB.subscription-metadata: stored metadata %v", md)
	}

	got := doc(t, gctl(t, "FB.key-record-id", 0, "subscription", "get", "--api", id, subID))
	if md := objOf(got["metadata"]); md["tier"] != redact.Mask {
		t.Fatalf("FB.subscription-metadata: get metadata %v", got["metadata"])
	}

	keys := listOf(got["apiKeys"])
	if len(keys) == 0 {
		t.Fatal("FB.key-record-id: the subscription has no API key")
	}

	k := objOf(keys[0])
	if kid := strOf(k, "id"); kid == "" || kid == redact.Mask || strOf(k, "key") != redact.Mask {
		t.Fatalf("FB.key-record-id: key record id %q, key %q: want the id and a masked key", kid, strOf(k, "key"))
	}

	keyFile := filepath.Join(t.TempDir(), "key.txt")
	platformConfirmed(t, "FB.reveal-argument", "subscription", "key", "reveal", "--api", id, subID, keyFile)

	if info, err := os.Stat(keyFile); err != nil || info.Mode().Perm() != 0o600 || info.Size() == 0 {
		t.Fatalf("FB.reveal-argument: key file %v %v", info, err)
	}

	gctl(t, "FB.tokens-by-application", 0, "observe", "tokens", "--api", id, "--by", "application", "--since", "1h")

	t.Cleanup(func() {
		if st := strOf(rawObject(t, v2Base+"/apis/"+url.PathEscape(id)+"/subscriptions/"+url.PathEscape(subID)), "status"); st == "CLOSED" {
			return
		}

		tok := agentToken(t, "subscription", "close", "--api", id, subID)
		if r := runCLI(t, "teardown", CLIOpts{}, "gctl", "ai", "subscription", "close", "--api", id, subID, "--confirm", tok, "-o", "json"); r.Code != 0 {
			t.Errorf("RESTORE-FAILED: subscription close exit %d", r.Code)
		}
	})
}

// TestFB_UpdateKeepsMaskedValues: a get saved from the redacted output,
// edited and sent back, updates the API and keeps the stored credentials.
func TestFB_UpdateKeepsMaskedValues(t *testing.T) {
	requireWrite(t)

	c := redact.NewCanaries()
	apiID := redactAPI(t, c)
	path := v2Base + "/apis/" + url.PathEscape(apiID)

	_, raw := rawDoJSON(t, http.MethodGet, path, nil)
	stored := len(c.FindIn(string(raw)))

	r := runCLI(t, "FB.masked-update", CLIOpts{}, "gctl", "apim", "api", "get", apiID, "-o", "json")
	if r.Code != 0 || len(c.FindIn(r.Stdout)) > 0 || !strings.Contains(r.Stdout, redact.Mask) {
		t.Fatalf("FB.masked-update: get: exit %d", r.Code)
	}

	var api map[string]any
	if err := json.Unmarshal([]byte(r.Stdout), &api); err != nil {
		t.Fatal(err)
	}

	api["description"] = "updated from a masked get"
	file := writeTemp(t, "api.json", api)

	u := runCLI(t, "FB.masked-update", CLIOpts{}, "gctl", "apim", "api", "update", apiID, "-f", file, "-o", "json")
	if u.Code != 0 || !strings.Contains(u.Stderr, "kept the stored value") || len(c.FindIn(u.Stdout+u.Stderr)) > 0 {
		t.Fatalf("FB.masked-update: update: exit %d (%s)", u.Code, errCode(u.Stderr))
	}

	_, after := rawDoJSON(t, http.MethodGet, path, nil)

	var a map[string]any
	_ = json.Unmarshal(after, &a)

	if strOf(a, "description") != "updated from a masked get" || len(c.FindIn(string(after))) != stored || strings.Contains(string(after), redact.Mask) {
		t.Fatalf("FB.masked-update: stored API: description %q, %d of %d dummy credentials kept", strOf(a, "description"), len(c.FindIn(string(after))), stored)
	}

	// The same masked get with the endpoint target moved elsewhere is
	// refused: the stored credentials are not sent to the new host.
	ep := api["endpointGroups"].([]any)[0].(map[string]any)["endpoints"].([]any)[0].(map[string]any)
	ep["configuration"].(map[string]any)["target"] = "https://elsewhere.invalid"
	api["description"] = "moved"

	m := runCLI(t, "FB.masked-update", CLIOpts{}, "gctl", "apim", "api", "update", apiID, "-f", writeTemp(t, "moved.json", api), "-o", "json")
	if _, again := rawDoJSON(t, http.MethodGet, path, nil); m.Code != 2 || strings.Contains(string(again), "elsewhere.invalid") {
		t.Fatalf("FB.masked-update: a moved target with masks: exit %d (%s)", m.Code, errCode(m.Stderr))
	}
}
