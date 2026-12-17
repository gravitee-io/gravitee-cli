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
	"time"
)

// safetyItem is the part of an ApplyResult item the Group-A tests read.
type safetyItem struct {
	Kind        string   `json:"kind"`
	Hrid        string   `json:"hrid"`
	Name        string   `json:"name"`
	Action      string   `json:"action"`
	Tier        string   `json:"tier"`
	TierReasons []string `json:"tierReasons"`
	Unmanaged   []string `json:"unmanaged"`
	Pruned      []string `json:"pruned"`
	Lint        []struct {
		Rule     string `json:"rule"`
		Severity string `json:"severity"`
		Message  string `json:"message"`
	} `json:"lint"`
}

type safetyResult struct {
	Tier  string       `json:"tier"`
	Items []safetyItem `json:"items"`
	Notes []string     `json:"notes"`
	Plan  *struct {
		ConfirmToken string   `json:"confirmToken"`
		Notes        []string `json:"notes"`
		Items        []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"items"`
	} `json:"plan"`
}

func safetyRun(t *testing.T, id string, args ...string) (Result, safetyResult) {
	t.Helper()

	r := runCLI(t, id, CLIOpts{}, "gctl", append(append([]string{"ai"}, args...), "-o", "json")...)

	var res safetyResult
	_ = json.Unmarshal([]byte(r.Stdout), &res)

	return r, res
}

// safetyConfirmedApply applies with the token of its own dry run.
func safetyConfirmedApply(t *testing.T, id string, args ...string) safetyResult {
	t.Helper()

	dry, plan := safetyRun(t, id, append(append([]string{"apply"}, args...), "--dry-run")...)
	if dry.Code != 0 || plan.Plan == nil || plan.Plan.ConfirmToken == "" {
		t.Fatalf("%s: apply --dry-run exit %d: %.600s", id, dry.Code, dry.Stderr)
	}

	r, res := safetyRun(t, id, append(append([]string{"apply"}, args...), "--confirm", plan.Plan.ConfirmToken)...)
	if r.Code != 0 {
		t.Fatalf("%s: confirmed apply exit %d: %.600s", id, r.Code, r.Stderr)
	}

	return res
}

const pruneManifest = `kind: ApiV4Definition
hrid: RUN
name: RUN
version: "1.0"
type: PROXY
state: STARTED
lifecycleState: UNPUBLISHED
listeners: [{type: HTTP, paths: [{path: /RUN/}], entrypoints: [{type: http-proxy, qos: AUTO}]}]
endpointGroups:
  - name: default-group
    type: http-proxy
    endpoints:
      - name: default
        type: http-proxy
        weight: 1
        inheritConfiguration: false
        configuration: {target: "https://api.example.com"}
plans:
  - hrid: RUN-plan
    name: RUN-plan
    mode: STANDARD
    status: PUBLISHED
    validation: AUTO
    security: {type: KEY_LESS}
RULE`

// a plan selection rule deleted from the manifest
// is reported (unmanaged, APPLY-006, a note) while the gateway still
// enforces it; apply --prune-fields resets it (dangerous, plan-noted), and
// the gateway then stops enforcing it. The API is run-owned; its upstream
// is a reserved example domain, so a call that passes the plan fails
// upstream (never 401).
func TestOmittedSelectionRuleIsReportedAndPruned(t *testing.T) {
	requireWrite(t)

	name := runPrefix() + "prune"
	dir := t.TempDir()
	file := filepath.Join(dir, "api.yaml")
	base := strings.ReplaceAll(pruneManifest, "RUN", name)
	rule := "    selectionRule: \"{#request.headers['x-dr-e2e-never'] != null}\"\n"

	write := func(content string) {
		if err := os.WriteFile(file, []byte(strings.Replace(content, "RULE", "", 1)), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	write(strings.Replace(base, "RULE", rule, 1))
	t.Cleanup(func() { declarativeCleanupBundle(t, dir) })

	if c := safetyConfirmedApply(t, "prune", "-f", file); len(c.Items) != 1 || c.Items[0].Action != "create" {
		t.Fatalf("create: %+v", c.Items)
	}

	ctxPath := "/" + name
	if st := xGatewayStatus(t, ctxPath, nil, map[string]any{"q": 1}); st != http.StatusUnauthorized {
		t.Fatalf("with the selection rule: gateway %d, want 401 (no plan selected)", st)
	}

	write(base)

	d, diff := safetyRun(t, "prune", "diff", "-f", file)
	if d.Code != 0 || len(diff.Items) != 1 {
		t.Fatalf("diff exit %d: %.400s", d.Code, d.Stderr)
	}

	it := diff.Items[0]
	t.Logf("diff without the rule: action %s, unmanaged %v", it.Action, it.Unmanaged)

	if !containsStr(it.Unmanaged, "/plans/0/selectionRule") || !strings.Contains(strings.Join(diff.Notes, "\n"), "the gateway still enforces") ||
		!hasRule(it, "APPLY-006") {
		t.Fatalf("the omitted rule is not reported: %+v notes %v", it, diff.Notes)
	}

	// the CI drift gate fails on the kept rule (exit 10) though
	// nothing else changes.
	pruneExitCode(t, file, 10)

	_, pd := safetyRun(t, "prune", "diff", "-f", file, "--prune-fields")
	if p := pd.Items[0]; p.Action != "update" || !containsStr(p.Pruned, "/plans/0/selectionRule") || p.Tier != "dangerous" {
		t.Fatalf("diff --prune-fields: %+v", p)
	}

	if u, _ := safetyRun(t, "prune", "apply", "-f", file, "--prune-fields"); u.Code != 2 {
		t.Fatalf("an unconfirmed --prune-fields apply: exit %d, want 2", u.Code)
	}

	if a := safetyConfirmedApply(t, "prune", "-f", file, "--prune-fields"); !strings.Contains(strings.Join(a.Items[0].TierReasons, "\n"), "--prune-fields resets") {
		t.Fatalf("prune apply reasons: %v", a.Items[0].TierReasons)
	}

	eventually(t, 90*time.Second, 3*time.Second, func() (bool, string) {
		st, _ := gatewayPost(t, ctxPath, nil, map[string]any{"q": 1})

		return st != http.StatusUnauthorized && st != http.StatusNotFound && st != 0, http.StatusText(st)
	})

	_, again := safetyRun(t, "prune", "diff", "-f", file)
	if containsStr(again.Items[0].Unmanaged, "/plans/0/selectionRule") {
		t.Fatalf("after prune the rule is still on the server: %v", again.Items[0].Unmanaged)
	}

	pruneExitCode(t, file, 0)

	declarativeNoBlocked(t)
}

// pruneExitCode runs diff --exit-code and checks its exit code (10 names the
// security-relevant fields on stderr).
func pruneExitCode(t *testing.T, file string, want int) {
	t.Helper()

	ec, _ := safetyRun(t, "prune", "diff", "-f", file, "--exit-code")
	if ec.Code != want || (want == 10 && !strings.Contains(ec.Stderr, "security-relevant")) {
		t.Fatalf("diff --exit-code: exit %d, want %d: %.400s", ec.Code, want, ec.Stderr)
	}
}

func containsStr(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}

	return false
}

func hasRule(it safetyItem, rule string) bool {
	for _, l := range it.Lint {
		if l.Rule == rule {
			return true
		}
	}

	return false
}

// a fail-open flow condition fails the client lint
// of diff and apply --dry-run (exit 7, APPLY-010 in error.details.findings)
// before any request; a JWT plan's selectionRule that reads claims warns.
func TestFailOpenConditionLint(t *testing.T) {
	name := runPrefix() + "lint"
	file := filepath.Join(t.TempDir(), "api.yaml")
	doc := strings.ReplaceAll(strings.Replace(pruneManifest, "RULE", "", 1), "RUN", name) +
		"flows:\n  - name: deny\n    selectors: [{type: CONDITION, condition: \"{!(#request.headers['x-ok'] != null)}\"}]\n"

	if err := os.WriteFile(file, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}

	before := len(declarativeWrites(t))

	for _, args := range [][]string{{"diff", "-f", file}, {"apply", "-f", file, "--dry-run"}} {
		r, _ := safetyRun(t, "lint", args...)
		if r.Code != 7 || !strings.Contains(r.Stderr, `"rule": "APPLY-010"`) || !strings.Contains(r.Stderr, "fails open") {
			t.Fatalf("%v: exit %d, stderr %.600s", args, r.Code, r.Stderr)
		}
	}

	if n := len(declarativeWrites(t)) - before; n != 0 {
		t.Fatalf("the lint sent %d write(s)", n)
	}

	jwt := strings.ReplaceAll(strings.Replace(pruneManifest, "RULE",
		"    selectionRule: \"{#context.attributes['jwt.claims']['iss'] == 'https://am.example.com'}\"\n", 1), "RUN", name)
	jwt = strings.Replace(jwt, "security: {type: KEY_LESS}", "security: {type: JWT, configuration: {signature: RSA_RS256, publicKeyResolver: GIVEN_KEY, resolverParameter: x}}", 1)

	if err := os.WriteFile(file, []byte(jwt), 0o600); err != nil {
		t.Fatal(err)
	}

	r, res := safetyRun(t, "lint", "diff", "-f", file)
	if r.Code != 0 || len(res.Items) != 1 || !hasRule(res.Items[0], "APPLY-013") {
		t.Fatalf("JWT selectionRule: exit %d %+v", r.Code, res.Items)
	}
}

// a JWT plan whose config the AIM plan route stores without some
// keys is created, and the exit-6 envelope says so with its own
// technicalCode, created: true and the plan id (the run-owned proxy's
// delete removes the plan).
func TestCreatedButStoredDifferently(t *testing.T) {
	requireWrite(t)

	p := runPrefix()
	created := mcpOK(t, "readback", m3bProxyBody(p+"readback")...)
	id := mcpStr(created, "id")

	deleted := false
	mcpCleanup(t, gammaBase+"/modules/aim/mcp-proxies/"+url.PathEscape(id), &deleted)

	jwt := mcpFile(t, "jwt.json", map[string]any{
		"signature": "RSA_RS256", "publicKeyResolver": "JWKS_URL", "resolverParameter": "https://am.example.com/oidc/.well-known/jwks.json",
		"extractClaims": true, "followRedirects": false, "connectTimeout": 2000,
	})

	r := runCLI(t, "readback", CLIOpts{}, "gctl", "ai", "plan", "create", "--api", id, "--name", p+"jwt", "--security", "jwt",
		"--config-file", jwt, "-o", "json")
	if r.Code == 0 {
		t.Skip("the plan route kept every key on this stack: nothing to check")
	}

	var env struct {
		Error struct {
			TechnicalCode string         `json:"technicalCode"`
			Details       map[string]any `json:"details"`
		} `json:"error"`
	}

	if r.Code != 6 || json.Unmarshal([]byte(r.Stderr), &env) != nil || env.Error.TechnicalCode != "gctl.created.storedDifferently" ||
		env.Error.Details["created"] != true || env.Error.Details["id"] == nil || env.Error.Details["id"] == "" {
		t.Fatalf("exit %d: %.600s", r.Code, r.Stderr)
	}

	t.Logf("created plan %v, dropped %v", env.Error.Details["id"], env.Error.Details["dropped"])
}
