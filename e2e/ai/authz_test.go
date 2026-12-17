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
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// WP2 live e2e: A2.1–A2.10 (06 §7.2) and A2b.1–A2b.9 (07 §6.4). Reads run
// in every mode; writes need write mode and touch only dr-e2e-<runid8>-
// objects, which each test deletes (the run's sweeper catches the rest).

var authzBase = func() string { return gammaBase + "/modules/authz" }

// jsonOut runs gctl with -o json and decodes stdout (an object).
func jsonOut(t *testing.T, id string, args ...string) (Result, map[string]any) {
	t.Helper()

	r := runCLI(t, id, CLIOpts{}, "gctl", append(args, "-o", "json")...)

	var m map[string]any
	_ = json.Unmarshal([]byte(r.Stdout), &m)

	return r, m
}

// authzMustJSON is jsonOut that requires exit 0 and scans the output for secrets.
func authzMustJSON(t *testing.T, id string, args ...string) map[string]any {
	t.Helper()

	r, m := jsonOut(t, id, args...)
	if r.Code != 0 || m == nil {
		t.Fatalf("%s: exit %d, stderr %s", strings.Join(args[:min(4, len(args))], " "), r.Code, firstLine(r.Stderr))
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	return m
}

// authzConfirmed runs a W/D command the agent way: --dry-run for the plan and
// its token, then the same command with --confirm. It returns the result
// of the confirmed run and fails when the dry run sent a write.
func authzConfirmed(t *testing.T, id string, args ...string) map[string]any {
	t.Helper()

	before := authzNonGET(t)

	_, plan := jsonOut(t, id, append(args, "--dry-run")...)
	tok, _ := plan["confirmToken"].(string)

	if !strings.HasPrefix(tok, "gct1.") {
		t.Fatalf("%s: no confirm token in the dry-run plan", strings.Join(args[:min(4, len(args))], " "))
	}

	if n := authzNonGET(t) - before; n != previewPOSTs(t, before) {
		t.Fatalf("the dry run sent %d write(s)", n)
	}

	return authzMustJSON(t, id, append(args, "--confirm", tok)...)
}

// authzNonGET counts this test's non-GET requests that reached the stack.
func authzNonGET(t *testing.T) int {
	t.Helper()

	n := 0

	for _, r := range requestsOf(t) {
		if r.Method != http.MethodGet && !r.Blocked {
			n++
		}
	}

	return n
}

// previewPOSTs counts this test's non-persisting POSTs after index skip
// (validate, impact, import preview): a dry run may make them.
func previewPOSTs(t *testing.T, skip int) int {
	t.Helper()

	n, seen := 0, 0

	for _, r := range requestsOf(t) {
		if r.Method == http.MethodGet || r.Blocked {
			continue
		}

		seen++
		if seen <= skip {
			continue
		}

		if strings.HasSuffix(r.Path, "/validate") || strings.HasSuffix(r.Path, "/schemas/impact") || strings.Contains(r.Query, "dryRun=true") {
			n++
		}
	}

	return n
}

// zeroWrites asserts that fn sends no non-GET request (idempotent rerun).
func zeroWrites(t *testing.T, what string, fn func()) {
	t.Helper()

	before := authzNonGET(t)
	fn()

	if n := authzNonGET(t) - before; n != 0 {
		t.Fatalf("%s: the second run sent %d write(s), want 0", what, n)
	}
}

// firstLine is shared with observe_test.go (wp12; same body).

// authzRawJSON is a raw GET decoded (nil on a non-JSON body).
func authzRawJSON(t *testing.T, path string) any {
	t.Helper()

	_, body := rawGet(t, path)

	var v any
	_ = json.Unmarshal(body, &v)

	return v
}

// field reads a top-level field of a decoded object.
func field(v any, key string) any {
	m, _ := v.(map[string]any)

	return m[key]
}

func requireNonpersist(t *testing.T) {
	t.Helper()
	requireLive(t)

	if proxy.mode == modeReadonly {
		t.Skip("pending G0-nonpersist: run with E2E_MODE=nonpersist or write")
	}
}

// harmlessPolicy writes the S9 harmless policy for this run.
func harmlessPolicy(t *testing.T) string {
	t.Helper()

	tmpl, err := os.ReadFile(filepath.Join("testdata", "authz", "harmless.gapl"))
	if err != nil {
		t.Fatal(err)
	}

	p := filepath.Join(t.TempDir(), "harmless.gapl")
	if err := os.WriteFile(p, []byte(strings.ReplaceAll(string(tmpl), "{{PREFIX}}", runPrefix())), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

// harmlessVariant is the harmless policy naming another absent principal
// (<prefix><who>), for an update that changes the text.
func harmlessVariant(t *testing.T, who string) string {
	t.Helper()

	src, err := os.ReadFile(harmlessPolicy(t))
	if err != nil {
		t.Fatal(err)
	}

	p := filepath.Join(t.TempDir(), who+".gapl")
	if err := os.WriteFile(p, []byte(strings.Replace(string(src), runPrefix()+"nobody", runPrefix()+who, 1)), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

// runPDP creates a PDP of this run (its own targetPdpId) and deletes it at
// cleanup; it returns its id and target.
func runPDP(t *testing.T, id, suffix string) (string, string) {
	t.Helper()

	name := runPrefix() + suffix
	out := authzMustJSON(t, id, "ai", "authz", "pdp", "create", "--name", name, "--target-pdp-id", name)
	pdpID, _ := out["id"].(string)

	if pdpID == "" || out["status"] != "created" {
		t.Fatalf("pdp create: %v", out["status"])
	}

	t.Cleanup(func() {
		if status, _ := rawGet(t, authzBase()+"/pdps/"+url.PathEscape(pdpID)); status == http.StatusOK {
			code, _ := rawDoJSON(t, http.MethodDelete, authzBase()+"/pdps/"+url.PathEscape(pdpID), nil)
			t.Logf("cleanup pdp: %d", code)
		}
	})

	return pdpID, name
}

// --- A2: 06 §7.2 ---

// A2.1: the list total equals the raw total (sandwich); --all has the same
// envelope keys.
func TestA2_1_PolicyListTotal(t *testing.T) {
	requireLive(t)

	sandwich(t, func() string {
		v := authzRawJSON(t, authzBase()+"/policies?page=1&perPage=1")
		m, _ := v.(map[string]any)

		return fmt.Sprint(m["total"])
	}, func() string {
		m := authzMustJSON(t, "A2.1", "ai", "authz", "policy", "list")
		pg, _ := m["pagination"].(map[string]any)

		return fmt.Sprint(pg["totalCount"])
	})

	page := authzMustJSON(t, "A2.1", "ai", "authz", "policy", "list")
	all := authzMustJSON(t, "A2.1", "ai", "authz", "policy", "list", "--all")

	if keys(page) != keys(all) {
		t.Fatalf("--all envelope keys %s differ from a page's %s", keys(all), keys(page))
	}
}

func keys(m map[string]any) string {
	var k []string
	for key := range m {
		k = append(k, key)
	}

	sort.Strings(k)

	return strings.Join(k, ",")
}

// A2.2: --text prints exactly the raw policyText of the first policy.
func TestA2_2_PolicyGetText(t *testing.T) {
	requireLive(t)

	v := authzRawJSON(t, authzBase()+"/policies?page=1&perPage=1")
	data, _ := v.(map[string]any)["data"].([]any)

	if len(data) == 0 {
		t.Skip("external-drift: no policy to read")
	}

	first, _ := data[0].(map[string]any)
	id, _ := first["id"].(string)

	r := runCLI(t, "A2.2", CLIOpts{}, "gctl", "ai", "authz", "policy", "get", id, "--text")
	if r.Code != 0 {
		t.Fatalf("exit %d", r.Code)
	}

	raw := authzRawJSON(t, authzBase()+"/policies/"+url.PathEscape(id))
	text, _ := raw.(map[string]any)["policyText"].(string)

	if want := strings.TrimSuffix(text, "\n") + "\n"; r.Stdout != want {
		t.Fatalf("--text %s differs from the raw policyText %s", fingerprint(r.Stdout), fingerprint(want))
	}
}

// A2.3: the harmless policy validates (a non-persisting POST).
func TestA2_3_PolicyValidate(t *testing.T) {
	requireNonpersist(t)

	out := authzMustJSON(t, "A2.3", "ai", "authz", "policy", "validate", "--text-file", harmlessPolicy(t))
	if out["valid"] != true {
		t.Fatalf("valid = %v", out["valid"])
	}
}

// A2.4: the full lifecycle on the harmless policy, targeted at a PDP of this
// run only: create (W) → DRAFT → check with drafts (FORBID, S5) → deploy (D)
// → DEPLOYED (eventually, F19) → rerun deploy sends nothing → disable
// without a token exits 2 and changes nothing → disable (D) → delete (D) →
// get exits 5.
func TestA2_4_PolicyLifecycle(t *testing.T) {
	requireWrite(t)

	_, target := runPDP(t, "A2.4", "a24-pdp")
	name := runPrefix() + "deny"

	created := authzMustJSON(t, "A2.4", "ai", "authz", "policy", "create", "--name", name, "--type", "MCP", "--text-file", harmlessPolicy(t), "--target", target)
	id, _ := created["id"].(string)

	if id == "" || created["policyStatus"] != "DRAFT" {
		t.Fatalf("create: %v", created["policyStatus"])
	}

	t.Cleanup(func() {
		if status, _ := rawGet(t, authzBase()+"/policies/"+url.PathEscape(id)); status == http.StatusOK {
			code, _ := rawDoJSON(t, http.MethodDelete, authzBase()+"/policies/"+url.PathEscape(id), nil)
			t.Logf("cleanup policy: %d", code)
		}
	})

	if r, _ := jsonOut(t, "A2.4", "ai", "authz", "policy", "create", "--name", name, "--text-file", harmlessPolicy(t), "--target", target); r.Code != 6 {
		t.Fatalf("second create: exit %d, want 6", r.Code)
	}

	if got := authzMustJSON(t, "A2.4", "ai", "authz", "policy", "get", id); got["status"] != "DRAFT" {
		t.Fatalf("get: %v", got["status"])
	}

	a24UpdateDraft(t, id)

	check := authzMustJSON(t, "A2.4", "ai", "authz", "check", "--principal", `User::"`+runPrefix()+`nobody"`,
		"--action", runPrefix()+"none.tool", "--resource", `MCPTool::"`+runPrefix()+`none.tool"`, "--include-drafts", "--expect", "FORBID")
	if res, _ := check["results"].([]any); len(res) != 1 {
		t.Fatalf("check results: %d", len(res))
	}

	// Review F1: the context flag is --context-attr, so it works on the env
	// credential path (gctl runs here with GCTL_APIM_URL/GCTL_APIM_TOKEN).
	authzMustJSON(t, "A2.4", "ai", "authz", "check", "--principal", `User::"`+runPrefix()+`nobody"`,
		"--action", runPrefix()+"none.tool", "--resource", `MCPTool::"`+runPrefix()+`none.tool"`,
		"--context-attr", "page_size=30", "--include-drafts", "--expect", "FORBID")

	// Review F2: an always-true condition is still an unconditional permit.
	alwaysTrue := filepath.Join(t.TempDir(), "true.gapl")
	_ = os.WriteFile(alwaysTrue, []byte("permit(principal, action, resource) when { 1 == 1 };\n"), 0o600)

	zeroWrites(t, "create of an always-true permit", func() {
		if r, _ := jsonOut(t, "A2.4", "ai", "authz", "policy", "create", "--name", runPrefix()+"true", "--text-file", alwaysTrue, "--target", target); r.Code != 10 {
			t.Fatalf("always-true permit: exit %d, want 10", r.Code)
		}
	})

	// Review F3: lint of a file runs with no context and calls nothing.
	before := len(requestsOf(t))
	if r := runCLI(t, "A2.4", CLIOpts{NoCreds: true}, "gctl", "ai", "authz", "lint", alwaysTrue, "-o", "json"); r.Code != 10 || len(requestsOf(t)) != before {
		t.Fatalf("offline lint: exit %d, %d request(s)", r.Code, len(requestsOf(t))-before)
	}

	authzConfirmed(t, "A2.4", "ai", "authz", "policy", "deploy", id)

	eventually(t, 30*time.Second, time.Second, func() (bool, string) {
		v := authzRawJSON(t, authzBase()+"/policies/"+url.PathEscape(id))
		s, _ := field(v, "status").(string)

		return s == "DEPLOYED", s
	})

	zeroWrites(t, "deploy", func() {
		if out := authzMustJSON(t, "A2.4", "ai", "authz", "policy", "deploy", id); out["status"] != "unchanged" {
			t.Fatalf("second deploy: %v", out["status"])
		}
	})

	a24UpdateDeployed(t, id)

	zeroWrites(t, "disable without a token", func() {
		if r, _ := jsonOut(t, "A2.4", "ai", "authz", "policy", "disable", id); r.Code != 2 {
			t.Fatalf("disable without a token: exit %d, want 2", r.Code)
		}
	})

	if field(authzRawJSON(t, authzBase()+"/policies/"+url.PathEscape(id)), "status") != "DEPLOYED" {
		t.Fatal("a refused disable changed the policy")
	}

	if out := authzConfirmed(t, "A2.4", "ai", "authz", "policy", "disable", id); out["policyStatus"] != "DISABLED" {
		t.Fatalf("disable: %v", out["policyStatus"])
	}

	if out := authzConfirmed(t, "A2.4", "ai", "authz", "policy", "delete", id); out["status"] != "deleted" {
		t.Fatalf("delete: %v", out["status"])
	}

	if r, _ := jsonOut(t, "A2.4", "ai", "authz", "policy", "get", id); r.Code != 5 {
		t.Fatalf("get after delete: exit %d, want 5", r.Code)
	}
}

// a24UpdateDraft: policy update of a DRAFT is W; the new text is read back
// and the same text again sends nothing.
func a24UpdateDraft(t *testing.T, id string) {
	t.Helper()

	v2 := harmlessVariant(t, "nobody2")
	if out := authzMustJSON(t, "A2.4", "ai", "authz", "policy", "update", id, "--text-file", v2); out["status"] != "updated" || out["policyStatus"] != "DRAFT" {
		t.Fatalf("update of a DRAFT: %v %v", out["status"], out["policyStatus"])
	}

	if text, _ := field(authzRawJSON(t, authzBase()+"/policies/"+url.PathEscape(id)), "policyText").(string); !strings.Contains(text, runPrefix()+"nobody2") {
		t.Fatal("update: the stored text is not the new one")
	}

	zeroWrites(t, "policy update again", func() {
		if out := authzMustJSON(t, "A2.4", "ai", "authz", "policy", "update", id, "--text-file", v2); out["status"] != "unchanged" {
			t.Fatalf("update again: %v", out["status"])
		}
	})
}

// a24UpdateDeployed: policy update of a DEPLOYED policy escalates to D. It
// is refused without a token (no write), then confirmed; it stays DEPLOYED.
func a24UpdateDeployed(t *testing.T, id string) {
	t.Helper()

	v1 := harmlessPolicy(t)
	zeroWrites(t, "update of a DEPLOYED policy without a token", func() {
		if r, _ := jsonOut(t, "A2.4", "ai", "authz", "policy", "update", id, "--text-file", v1); r.Code != 2 {
			t.Fatalf("update of a DEPLOYED policy without a token: exit %d, want 2", r.Code)
		}
	})

	if out := authzConfirmed(t, "A2.4", "ai", "authz", "policy", "update", id, "--text-file", v1); out["status"] != "updated" || out["policyStatus"] != "DEPLOYED" {
		t.Fatalf("confirmed update of a DEPLOYED policy: %v %v", out["status"], out["policyStatus"])
	}
}

// A2.5: --type filters on the server; every item has that type.
func TestA2_5_EntityListByType(t *testing.T) {
	requireLive(t)

	out := authzMustJSON(t, "A2.5", "ai", "authz", "entity", "list", "--type", "AgentIdentity", "--all")
	data, _ := out["data"].([]any)
	for _, it := range data {
		if m, _ := it.(map[string]any); m["entityType"] != "AgentIdentity" {
			t.Fatal("an item of another type")
		}
	}

	sandwich(t, func() string {
		v := authzRawJSON(t, authzBase()+"/entities?entityType=AgentIdentity&page=1&perPage=1")

		return fmt.Sprint(field(v, "total"))
	}, func() string {
		pg, _ := authzMustJSON(t, "A2.5", "ai", "authz", "entity", "list", "--type", "AgentIdentity")["pagination"].(map[string]any)

		return fmt.Sprint(pg["totalCount"])
	})
}

// A2.6: the PDP count equals the raw bare-array length.
func TestA2_6_PdpListCount(t *testing.T) {
	requireLive(t)

	sandwich(t, func() string {
		v := authzRawJSON(t, authzBase()+"/pdps")
		l, _ := v.([]any)

		return fmt.Sprint(len(l))
	}, func() string {
		pg, _ := authzMustJSON(t, "A2.6", "ai", "authz", "pdp", "list")["pagination"].(map[string]any)

		return fmt.Sprint(pg["totalCount"])
	})
}

// A2.7: sync-status has a status key.
func TestA2_7_PrincipalsSyncStatus(t *testing.T) {
	requireLive(t)

	if _, ok := authzMustJSON(t, "A2.7", "ai", "authz", "principals", "sync-status")["status"]; !ok {
		t.Fatal("no status key")
	}
}

// A2.8: lint --all-deployed exits 0 or 10 and every finding names a policy
// id. The rule counts are logged for the verifier's hand triage (05 §10.2
// WP2 d); no policy text is logged.
func TestA2_8_LintAllDeployed(t *testing.T) {
	requireLive(t)

	r, out := jsonOut(t, "A2.8", "ai", "authz", "lint", "--all-deployed")
	if (r.Code != 0 && r.Code != 10) || out == nil {
		t.Fatalf("exit %d", r.Code)
	}

	counts := map[string]int{}

	findings, _ := out["findings"].([]any)
	for _, f := range findings {
		m, _ := f.(map[string]any)
		if id, _ := m["policyId"].(string); id == "" {
			t.Fatal("a finding without a policy id")
		}

		counts[fmt.Sprint(m["rule"])]++
	}

	t.Logf("A2.8 checked %v deployed policies; findings by rule: %v", out["checked"], counts)
}

// A2.9: check is left out of gctl-ro until the read-only POST allow-list
// admits evaluate (review F6): exit 2 and nothing sent; a write verb is not
// in gctl-ro either (exit 2).
func TestA2_9_ReadOnlyCheck(t *testing.T) {
	requireLive(t)

	before := len(requestsOf(t))

	r := runCLI(t, "A2.9", CLIOpts{}, "gctl-ro", "ai", "authz", "check", "--principal", `User::"`+runPrefix()+`x"`,
		"--action", "a.b", "--resource", `MCPTool::"a.b"`, "-o", "json")
	if r.Code != 2 || len(requestsOf(t)) != before {
		t.Fatalf("gctl-ro check: exit %d, %d request(s) (want exit 2, none: not in gctl-ro until the SEC-S2 allow-list)", r.Code, len(requestsOf(t))-before)
	}

	if r := runCLI(t, "A2.9", CLIOpts{}, "gctl-ro", "ai", "authz", "policy", "deploy", "x"); r.Code != 2 {
		t.Fatalf("gctl-ro policy deploy: exit %d, want 2", r.Code)
	}
}

// A2.10: principals sync. POST {AUTHZ}/users/sync takes no body and no
// parameter (authz 3.25.3): it re-imports every AM user and group of the
// organization's AM connection as PRINCIPAL entities, so a confirmed run
// rewrites pre-existing principals, which the write fence forbids; the only
// other source is the AM connection itself (platform am set, a 07 P1b-8
// singleton). Live, the agent path is proved up to the write: the dry run
// plans the POST and returns a confirm token with no write (the status read
// is A2.7). The confirmed POST stays unit-only (TestPrincipals; an
// environment-wide write, 07 P1b-8; the leaf carries verified-on unit-only).
// The leaf reads the last sync first: its plan names the count that sync
// upserted, compared here with the raw status.
func TestA2_10_PrincipalsSync(t *testing.T) {
	requireLive(t)

	before := authzNonGET(t)
	last := authzRawJSON(t, authzBase()+"/users/sync")
	r, plan := jsonOut(t, "A2.10", "ai", "authz", "principals", "sync", "--dry-run")

	if r.Code != 0 || plan == nil {
		t.Fatalf("principals sync --dry-run: exit %d, stderr %s", r.Code, firstLine(r.Stderr))
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	if tok, _ := plan["confirmToken"].(string); !strings.HasPrefix(tok, "gct1.") {
		t.Fatal("no confirm token in the plan")
	}

	items, _ := plan["items"].([]any)
	if len(items) != 1 || field(items[0], "method") != http.MethodPost || !strings.HasSuffix(fmt.Sprint(field(items[0], "path")), "/users/sync") {
		t.Fatalf("plan items: %v", items)
	}

	notes := fmt.Sprint(plan["notes"])
	if !strings.Contains(notes, "environment-wide") {
		t.Fatalf("plan notes do not say the sync is environment-wide: %s", notes)
	}

	if n := field(last, "entitiesUpserted"); n != nil && !strings.Contains(notes, fmt.Sprintf("upserted %v entities", n)) {
		t.Fatalf("plan notes %s do not carry the last sync's count %v", notes, n)
	}

	if n := authzNonGET(t) - before; n != 0 {
		t.Fatalf("the dry run sent %d write(s)", n)
	}
}

// --- A2b: 07 §6.4 ---

// A2b.1: read-only sandwich over the new read leaves.
func TestA2b_1_ReadSandwich(t *testing.T) {
	requireLive(t)

	countOf := func(path string) func() string {
		return func() string {
			v := authzRawJSON(t, authzBase()+path)
			if l, ok := v.([]any); ok {
				return fmt.Sprint(len(l))
			}

			return fmt.Sprint(field(v, "total"))
		}
	}

	cliCount := func(args ...string) func() string {
		return func() string {
			pg, _ := authzMustJSON(t, "A2b.1", append([]string{"ai", "authz"}, args...)...)["pagination"].(map[string]any)

			return fmt.Sprint(pg["totalCount"])
		}
	}

	sandwich(t, countOf("/pdps/sharding-tags"), cliCount("pdp", "sharding-tags"))
	sandwich(t, countOf("/schemas"), cliCount("schema", "list"))
	sandwich(t, countOf("/scim/connections"), cliCount("scim", "connection", "list"))
	sandwich(t, countOf("/scim/syncs/runs?page=1&perPage=1"), cliCount("scim", "run", "list"))

	pdps := authzRawJSON(t, authzBase()+"/pdps")
	if l, _ := pdps.([]any); len(l) > 0 {
		id, _ := l[0].(map[string]any)["id"].(string)
		sandwich(t, countOf("/pdps/"+url.PathEscape(id)+"/endpoints"), cliCount("pdp", "endpoint", "list", id))
	}

	same := func(path string, args ...string) {
		sandwich(t, func() string {
			v := authzRawJSON(t, authzBase()+path)
			b, _ := json.Marshal(v)

			return string(b)
		}, func() string {
			b, _ := json.Marshal(authzMustJSON(t, "A2b.1", append([]string{"ai", "authz"}, args...)...))

			return string(b)
		})
	}

	same("/entities/_facets", "entity", "facets")
	same("/schema", "schema", "base", "get")
	same("/scim/connections/_limits", "scim", "connection", "limits")
}

// A2b.2: entity add (W) → get → add again exits 6 → update --attr (W) →
// rerun sends nothing → update --parent without a token exits 2 with no
// write → with --confirm → delete (D) → get exits 5.
func TestA2b_2_EntityLifecycle(t *testing.T) {
	requireWrite(t)

	id := runPrefix() + "1"
	parent := runPrefix() + "parent"

	t.Cleanup(func() {
		for _, e := range []string{id, parent} {
			if status, _ := rawGet(t, authzBase()+"/entities/"+url.PathEscape(e)); status == http.StatusOK {
				code, _ := rawDoJSON(t, http.MethodDelete, authzBase()+"/entities/"+url.PathEscape(e), nil)
				t.Logf("cleanup entity: %d", code)
			}
		}
	})

	if out := authzMustJSON(t, "A2b.2", "ai", "authz", "entity", "add", "--entity-id", id, "--type", "MCPTool", "--kind", "RESOURCE"); out["status"] != "created" {
		t.Fatalf("add: %v", out["status"])
	}

	authzMustJSON(t, "A2b.2", "ai", "authz", "entity", "add", "--entity-id", parent, "--type", "MCPServer", "--kind", "RESOURCE")

	if got := authzMustJSON(t, "A2b.2", "ai", "authz", "entity", "get", id); got["entityId"] != id || got["kind"] != "RESOURCE" {
		t.Fatal("get: wrong entity")
	}

	zeroWrites(t, "add again", func() {
		if r, _ := jsonOut(t, "A2b.2", "ai", "authz", "entity", "add", "--entity-id", id, "--type", "MCPTool", "--kind", "RESOURCE"); r.Code != 6 {
			t.Fatalf("add again: exit %d, want 6", r.Code)
		}
	})

	if out := authzMustJSON(t, "A2b.2", "ai", "authz", "entity", "update", id, "--attr", "team=e2e"); out["status"] != "updated" {
		t.Fatalf("update --attr: %v", out["status"])
	}

	zeroWrites(t, "update again", func() {
		if out := authzMustJSON(t, "A2b.2", "ai", "authz", "entity", "update", id, "--attr", "team=e2e"); out["status"] != "unchanged" {
			t.Fatalf("update again: %v", out["status"])
		}
	})

	// Review SR-WP2-01: a -f body still holding the redaction mask is
	// refused before any write.
	masked := filepath.Join(t.TempDir(), "masked.json")
	_ = os.WriteFile(masked, []byte(`{"attributes":{"apiKey":"********"}}`), 0o600)

	zeroWrites(t, "update -f with a masked value", func() {
		if r, _ := jsonOut(t, "A2b.2", "ai", "authz", "entity", "update", id, "-f", masked); r.Code != 2 {
			t.Fatalf("update -f masked: exit %d, want 2", r.Code)
		}
	})

	ref := `MCPServer::"` + parent + `"`

	zeroWrites(t, "update --parent without a token", func() {
		if r, _ := jsonOut(t, "A2b.2", "ai", "authz", "entity", "update", id, "--parent", ref); r.Code != 2 {
			t.Fatalf("update --parent without a token: exit %d, want 2", r.Code)
		}
	})

	if parents, _ := authzConfirmed(t, "A2b.2", "ai", "authz", "entity", "update", id, "--parent", ref)["parents"].([]any); len(parents) != 1 {
		t.Fatalf("parents after update: %d", len(parents))
	}

	// Delete the child first: deleting the parent would cascade (SB-AZ-1).
	if out := authzConfirmed(t, "A2b.2", "ai", "authz", "entity", "delete", id); out["status"] != "deleted" {
		t.Fatalf("delete: %v", out["status"])
	}

	authzConfirmed(t, "A2b.2", "ai", "authz", "entity", "delete", parent)

	if r, _ := jsonOut(t, "A2b.2", "ai", "authz", "entity", "get", id); r.Code != 5 {
		t.Fatalf("get after delete: exit %d, want 5", r.Code)
	}
}

// A2b.3: bulk upsert of 3 (D) → rerun sends nothing → import 2 more (D,
// preview-bound) → rerun unchanged → bulk set-active false (D) → rerun
// unchanged → bulk delete (D) → rerun unchanged → a list by prefix is empty.
func TestA2b_3_EntityBulk(t *testing.T) {
	requireWrite(t)

	var all []string
	for i := 1; i <= 5; i++ {
		all = append(all, fmt.Sprintf("%sb%d", runPrefix(), i))
	}

	t.Cleanup(func() {
		ids := make([]any, len(all))
		for i, id := range all {
			ids[i] = id
		}

		code, _ := rawDoJSON(t, http.MethodPost, authzBase()+"/entities/_bulk-delete", map[string]any{"entityIds": ids})
		t.Logf("cleanup bulk delete: %d", code)
	})

	entities := func(ids []string) string {
		var l []map[string]any
		for _, id := range ids {
			l = append(l, map[string]any{"entityId": id, "entityType": "MCPTool", "kind": "RESOURCE"})
		}

		b, _ := json.Marshal(map[string]any{"entities": l})
		p := filepath.Join(t.TempDir(), "entities.json")
		_ = os.WriteFile(p, b, 0o600)

		return p
	}

	upsert := entities(all[:3])
	if out := authzConfirmed(t, "A2b.3", "ai", "authz", "entity", "bulk", "upsert", "-f", upsert); out["created"] != float64(3) {
		t.Fatalf("upsert: created %v", out["created"])
	}

	zeroWrites(t, "bulk upsert again", func() {
		if out := authzMustJSON(t, "A2b.3", "ai", "authz", "entity", "bulk", "upsert", "-f", upsert); out["status"] != "unchanged" {
			t.Fatalf("upsert again: %v", out["status"])
		}
	})

	imported := entities(all[3:])
	if out := authzConfirmed(t, "A2b.3", "ai", "authz", "entity", "import", "-f", imported); out["status"] != "imported" {
		t.Fatalf("import: %v", out["status"])
	}

	rerunUnchanged(t, "A2b.3", "ai", "authz", "entity", "import", "-f", imported)

	idArgs := func(args ...string) []string {
		for _, id := range all {
			args = append(args, "--entity-id", id)
		}

		return args
	}

	if out := authzConfirmed(t, "A2b.3", idArgs("ai", "authz", "entity", "bulk", "set-active", "--active=false")...); out["updated"] != float64(5) {
		t.Fatalf("set-active: %v", out["updated"])
	}

	rerunUnchanged(t, "A2b.3", idArgs("ai", "authz", "entity", "bulk", "set-active", "--active=false")...)

	if out := authzConfirmed(t, "A2b.3", idArgs("ai", "authz", "entity", "bulk", "delete")...); out["deleted"] != float64(5) {
		t.Fatalf("bulk delete: %v", out["deleted"])
	}

	rerunUnchanged(t, "A2b.3", idArgs("ai", "authz", "entity", "bulk", "delete")...)

	out := authzMustJSON(t, "A2b.3", "ai", "authz", "entity", "list", "--prefix", runPrefix()+"b")
	if d, _ := out["data"].([]any); len(d) != 0 {
		t.Fatalf("%d entities left", len(d))
	}
}

// rerunUnchanged runs a D leaf again on a store that already matches: it
// reports unchanged with no token and no persisting write (an import
// preview, dryRun=true, may be sent).
func rerunUnchanged(t *testing.T, id string, args ...string) {
	t.Helper()

	before := authzNonGET(t)

	if out := authzMustJSON(t, id, args...); out["status"] != "unchanged" {
		t.Fatalf("%s again: %v, want unchanged", strings.Join(args[2:min(5, len(args))], " "), out["status"])
	}

	if n := authzNonGET(t) - before - previewPOSTs(t, before); n != 0 {
		t.Fatalf("%s again: %d persisting write(s), want 0", strings.Join(args[2:min(5, len(args))], " "), n)
	}
}

// A2b.4: pdp create (W) → set-strict true (W) → rerun sends nothing →
// strict false (D) → endpoint add → list → endpoint remove (D) → pdp
// delete (D).
func TestA2b_4_PdpLifecycle(t *testing.T) {
	requireWrite(t)

	pdpID, _ := runPDP(t, "A2b.4", "2")

	if out := authzMustJSON(t, "A2b.4", "ai", "authz", "pdp", "set-strict", pdpID, "--strict=true"); out["strict"] != true {
		t.Fatalf("strict true: %v", out["strict"])
	}

	zeroWrites(t, "set-strict again", func() {
		authzMustJSON(t, "A2b.4", "ai", "authz", "pdp", "set-strict", pdpID, "--strict=true")
	})

	refusedAndUnchanged(t, "A2b.4", "ai", "authz", "pdp", "set-strict", pdpID, "--strict=false")

	if out := authzConfirmed(t, "A2b.4", "ai", "authz", "pdp", "set-strict", pdpID, "--strict=false"); out["strict"] != false {
		t.Fatalf("strict false: %v", out["strict"])
	}

	ep := authzMustJSON(t, "A2b.4", "ai", "authz", "pdp", "endpoint", "add", pdpID, "--path", "/"+runPrefix()+"3", "--name", runPrefix()+"3")
	epID, _ := ep["id"].(string)

	// Review F4: a second endpoint is refused before the write.
	zeroWrites(t, "endpoint add again", func() {
		if r, _ := jsonOut(t, "A2b.4", "ai", "authz", "pdp", "endpoint", "add", pdpID, "--path", "/"+runPrefix()+"3"); r.Code != 6 {
			t.Fatalf("endpoint add again: exit %d, want 6", r.Code)
		}
	})

	list := authzMustJSON(t, "A2b.4", "ai", "authz", "pdp", "endpoint", "list", pdpID)
	if d, _ := list["data"].([]any); len(d) != 1 {
		t.Fatalf("endpoints: %d", len(d))
	}

	authzConfirmed(t, "A2b.4", "ai", "authz", "pdp", "endpoint", "remove", pdpID, epID)

	if out := authzConfirmed(t, "A2b.4", "ai", "authz", "pdp", "delete", pdpID); out["status"] != "deleted" {
		t.Fatalf("pdp delete: %v", out["status"])
	}
}

// A2b.5: schema impact (non-persisting) → create targeting only this run's
// PDP (D) → get --parsed → delete-impact → delete (D). The base schema is
// never written live.
func TestA2b_5_SchemaLifecycle(t *testing.T) {
	requireWrite(t)

	_, target := runPDP(t, "A2b.5", "s-pdp")
	name := runPrefix() + "5"
	file := filepath.Join("testdata", "authz", "harmless.schema")

	before := rawSchemas(t)
	authzMustJSON(t, "A2b.5", "ai", "authz", "schema", "impact", "--name", name, "--schema-file", file, "--target", target)

	if after := rawSchemas(t); after != before {
		t.Fatal("schema impact persisted something")
	}

	out := authzConfirmed(t, "A2b.5", "ai", "authz", "schema", "create", "--name", name, "--schema-file", file, "--target", target)
	id, _ := out["id"].(string)

	t.Cleanup(func() {
		code, _ := rawDoJSON(t, http.MethodDelete, authzBase()+"/schemas/"+url.PathEscape(id), nil)
		t.Logf("cleanup schema: %d", code)
	})

	zeroWrites(t, "schema update with the same text", func() {
		if out := authzMustJSON(t, "A2b.5", "ai", "authz", "schema", "update", id, "--schema-file", file); out["status"] != "unchanged" {
			t.Fatalf("update: %v", out["status"])
		}
	})

	if parsed := authzMustJSON(t, "A2b.5", "ai", "authz", "schema", "get", id, "--parsed"); len(parsed) == 0 {
		t.Fatal("empty parsed schema")
	}

	authzMustJSON(t, "A2b.5", "ai", "authz", "schema", "delete-impact", id)

	if out := authzConfirmed(t, "A2b.5", "ai", "authz", "schema", "delete", id); out["status"] != "deleted" {
		t.Fatalf("delete: %v", out["status"])
	}
}

func rawSchemas(t *testing.T) string {
	t.Helper()

	v := authzRawJSON(t, authzBase()+"/schemas")
	b, _ := json.Marshal(v)

	return fingerprint(string(b))
}

// A2b.6: SCIM connection create (token from a -f file, never a flag) →
// get (token absent; canary scan) → update (W) → rerun sends nothing →
// delete (D). No sync is started.
func TestA2b_6_ScimConnection(t *testing.T) {
	requireWrite(t)

	name := runPrefix() + "6"
	token := "dr-e2e-synthetic-" + runID + "-token-value"
	file := filepath.Join(t.TempDir(), "conn.json")
	body, _ := json.Marshal(map[string]any{
		"name": name, "slug": name, "baseUrl": "https://example.com/scim", "authType": "BEARER", "enabled": false, "token": token,
	})

	if err := os.WriteFile(file, body, 0o600); err != nil {
		t.Fatal(err)
	}

	r, out := jsonOut(t, "A2b.6", "ai", "authz", "scim", "connection", "create", "-f", file)
	if r.Code != 0 || strings.Contains(r.Stdout+r.Stderr, token) {
		t.Fatalf("create: exit %d, token in output %v", r.Code, strings.Contains(r.Stdout+r.Stderr, token))
	}

	id, _ := out["id"].(string)

	t.Cleanup(func() {
		if status, _ := rawGet(t, authzBase()+"/scim/connections/"+url.PathEscape(id)); status == http.StatusOK {
			code, _ := rawDoJSON(t, http.MethodDelete, authzBase()+"/scim/connections/"+url.PathEscape(id), nil)
			t.Logf("cleanup scim connection: %d", code)
		}
	})

	r, got := jsonOut(t, "A2b.6", "ai", "authz", "scim", "connection", "get", id)
	if r.Code != 0 || got["name"] != name || strings.Contains(r.Stdout+r.Stderr, token) {
		t.Fatalf("get: exit %d", r.Code)
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	patch := filepath.Join(t.TempDir(), "patch.json")
	_ = os.WriteFile(patch, []byte(`{"syncLimit":5}`), 0o600)

	if out := authzMustJSON(t, "A2b.6", "ai", "authz", "scim", "connection", "update", id, "-f", patch); out["status"] != "updated" {
		t.Fatalf("update: %v", out["status"])
	}

	zeroWrites(t, "scim update again", func() {
		if out := authzMustJSON(t, "A2b.6", "ai", "authz", "scim", "connection", "update", id, "-f", patch); out["status"] != "unchanged" {
			t.Fatalf("update again: %v", out["status"])
		}
	})

	// Review SR-WP2-03/05: moving the stored token to another host needs a
	// confirm token; probing another host with it, or a base URL carrying
	// credentials, is refused. None of them sends anything.
	zeroWrites(t, "scim update of the base URL without a token", func() {
		if r, _ := jsonOut(t, "A2b.6", "ai", "authz", "scim", "connection", "update", id, "--base-url", "https://other.example.com/scim"); r.Code != 2 {
			t.Fatalf("base URL change without confirm: exit %d, want 2", r.Code)
		}

		if r, _ := jsonOut(t, "A2b.6", "ai", "authz", "scim", "connection", "test", "--connection-id", id, "--base-url", "https://other.example.com/scim"); r.Code != 2 {
			t.Fatalf("test with the stored token on another host: exit %d, want 2", r.Code)
		}

		if r, _ := jsonOut(t, "A2b.6", "ai", "authz", "scim", "connection", "update", id, "--base-url", "https://u:p-synthetic@example.com/scim"); r.Code != 2 {
			t.Fatalf("base URL with userinfo: exit %d, want 2", r.Code)
		}
	})

	if out := authzConfirmed(t, "A2b.6", "ai", "authz", "scim", "connection", "delete", id); out["status"] != "deleted" {
		t.Fatalf("delete: %v", out["status"])
	}
}

// A2b.7: schema validate is non-persisting: the base schema is unchanged.
func TestA2b_7_SchemaValidate(t *testing.T) {
	requireNonpersist(t)

	base := func() string {
		v := authzRawJSON(t, authzBase()+"/schema")
		b, _ := json.Marshal(v)

		return fingerprint(string(b))
	}

	before := base()

	if out := authzMustJSON(t, "A2b.7", "ai", "authz", "schema", "validate", "-f", filepath.Join("testdata", "authz", "harmless.schema")); out["valid"] != true {
		t.Fatalf("valid = %v", out["valid"])
	}

	if base() != before {
		t.Fatal("schema validate changed the base schema")
	}
}

// A2b.8: the SCIM probe and sync leaves on a connection of this run. The
// authz SCIM client refuses private addresses on a default install, so no
// stand-in directory on the local network is reachable: the connection points at
// example.com, which answers 404, so probes report FAILED and a sync run
// fails with nothing imported. Port 81 of example.com does not answer, so a
// sync there stays RUNNING long enough to cancel it. No principal is
// written (the purge deletes 0). Every leaf must exit 0 and report the
// server's own run records.
func TestA2b_8_ScimSync(t *testing.T) {
	requireWrite(t)

	sc := &scimRun{t: t, token: "dr-e2e-synthetic-" + runID + "-scim-token"}
	sc.create()
	sc.listed()
	sc.probes()
	sc.neverRan()
	sc.failedRun()
	sc.runReads()
	sc.cancel()
	sc.purgeAndDelete()
	sc.gone()
}

// scimRun is the A2b.8 connection of this run.
type scimRun struct {
	t                                *testing.T
	token, id, conn, syncPath, runID string
}

// file writes a JSON document to a temp file.
func (sc *scimRun) file(name string, doc map[string]any) string {
	sc.t.Helper()

	p := filepath.Join(sc.t.TempDir(), name)
	b, _ := json.Marshal(doc)

	if err := os.WriteFile(p, b, 0o600); err != nil {
		sc.t.Fatal(err)
	}

	return p
}

// create adds the disabled connection (token from -f, never printed) and
// its cleanup: cancel a running sync, then delete.
func (sc *scimRun) create() {
	t := sc.t
	t.Helper()

	name := runPrefix() + "8"
	conn := sc.file("conn.json", map[string]any{
		"name": name, "slug": name, "baseUrl": "https://example.com/scim", "authType": "BEARER", "token": sc.token,
		"enabled": false, "deactivateAbsent": false, "scope": "BOTH",
	})

	r, out := jsonOut(t, "A2b.8", "ai", "authz", "scim", "connection", "create", "-f", conn)
	sc.id, _ = out["id"].(string)

	if r.Code != 0 || sc.id == "" || strings.Contains(r.Stdout+r.Stderr, sc.token) {
		t.Fatalf("create: exit %d", r.Code)
	}

	sc.conn = authzBase() + "/scim/connections/" + url.PathEscape(sc.id)
	sc.syncPath = authzBase() + "/scim/syncs/" + url.PathEscape(sc.id)

	t.Cleanup(func() {
		if status, _ := rawGet(t, sc.conn); status != http.StatusOK {
			return
		}

		if v := authzRawJSON(t, sc.syncPath); field(v, "status") == "RUNNING" {
			code, _ := rawDoJSON(t, http.MethodDelete, sc.syncPath, nil)
			t.Logf("cleanup cancel sync: %d", code)
		}

		code, _ := rawDoJSON(t, http.MethodDelete, sc.conn, nil)
		t.Logf("cleanup scim connection: %d", code)
	})
}

// probes: the stored connection (capabilities, refresh, test with the
// stored token) and a draft URL (discover, test with a -f token).
func (sc *scimRun) probes() {
	t := sc.t
	t.Helper()

	for _, args := range [][]string{
		{"scim", "connection", "capabilities", sc.id},
		{"scim", "connection", "discover", sc.id},
		{"scim", "connection", "discover", "--base-url", "https://example.com/scim"},
		{"scim", "connection", "test", "--connection-id", sc.id},
		{"scim", "connection", "test", "-f", sc.file("probe.json", map[string]any{"baseUrl": "https://example.com/scim", "authType": "BEARER", "token": sc.token})},
	} {
		r, got := jsonOut(t, "A2b.8", append([]string{"ai", "authz"}, args...)...)
		if r.Code != 0 || got == nil || strings.Contains(r.Stdout+r.Stderr, sc.token) {
			t.Fatalf("%s: exit %d, stderr %s", strings.Join(args[:3], " "), r.Code, firstLine(r.Stderr))
		}

		assertNoSecrets(t, r.Stdout, r.Stderr)
	}

	sc.storedCapabilities()
}

// storedCapabilities: a probe of the stored connection prints, under
// storedCapabilities, what the server stored for it (its own discovery
// beside the probe), equal to the raw GET …/_capabilities.
func (sc *scimRun) storedCapabilities() {
	t := sc.t
	t.Helper()

	out := authzMustJSON(t, "A2b.8", "ai", "authz", "scim", "connection", "test", "--connection-id", sc.id)
	got, _ := out["storedCapabilities"].(map[string]any)
	raw := authzRawJSON(t, sc.conn+"/_capabilities")

	if got == nil || out["reachable"] != false {
		t.Fatalf("test --connection-id: reachable %v, storedCapabilities %v", out["reachable"], got)
	}

	for _, k := range []string{"outcome", "discovered", "fallback", "detail"} {
		if fmt.Sprint(got[k]) != fmt.Sprint(field(raw, k)) {
			t.Fatalf("storedCapabilities %s = %v, raw %v", k, got[k], field(raw, k))
		}
	}
}

// failedRun: a disabled connection does not sync (exit 6, no write); once
// enabled, sync start --wait sees the run fail (404 from the directory), and
// sync status and run get read the same run.
func (sc *scimRun) failedRun() {
	t := sc.t
	t.Helper()

	zeroWrites(t, "sync start of a disabled connection", func() {
		if r, _ := jsonOut(t, "A2b.8", "ai", "authz", "scim", "sync", "start", sc.id); r.Code != 6 {
			t.Fatalf("sync start of a disabled connection: exit %d, want 6", r.Code)
		}
	})

	if out := authzMustJSON(t, "A2b.8", "ai", "authz", "scim", "connection", "update", sc.id, "--enabled", "true"); out["status"] != "updated" {
		t.Fatalf("enable: %v", out["status"])
	}

	started := scimStart(t, sc.id, "--full", "--wait", "45s")
	runID8, _ := started["id"].(string)

	if runID8 == "" || started["runStatus"] != "FAILED" {
		t.Fatalf("sync start --wait: run %q status %v", runID8, started["runStatus"])
	}

	// The output carries what the run wrote and why it failed.
	if e, _ := started["error"].(string); !strings.Contains(e, "HTTP 404") || fmt.Sprint(started["created"]) != "0" || fmt.Sprint(started["deleted"]) != "0" {
		t.Fatalf("sync start --wait: error %q, created %v, deleted %v", e, started["created"], started["deleted"])
	}

	sc.runID = runID8

	if st := authzMustJSON(t, "A2b.8", "ai", "authz", "scim", "sync", "status", sc.id); st["id"] != runID8 || st["status"] != "FAILED" {
		t.Fatalf("sync status: %v %v", st["id"], st["status"])
	}

	if got := authzMustJSON(t, "A2b.8", "ai", "authz", "scim", "run", "get", runID8); got["connectionId"] != sc.id || got["kind"] != "SYNC" {
		t.Fatalf("run get: %v %v", got["connectionId"], got["kind"])
	}
}

// cancel: a directory that never answers keeps the next run RUNNING, and
// sync cancel stops it; a second cancel has nothing to stop (exit 6). The
// base URL moves with a new token, so that update stays W.
func (sc *scimRun) cancel() {
	t := sc.t
	t.Helper()

	moved := sc.file("move.json", map[string]any{"baseUrl": "https://example.com:81/scim", "token": sc.token})
	if out := authzMustJSON(t, "A2b.8", "ai", "authz", "scim", "connection", "update", sc.id, "-f", moved); out["status"] != "updated" {
		t.Fatalf("move: %v", out["status"])
	}

	run := scimStart(t, sc.id)
	if run["runStatus"] != "RUNNING" {
		t.Fatalf("sync start on a silent directory: %v", run["runStatus"])
	}

	// The agent path: a dry run, then its token; the token stays valid while
	// the run's counters move. The cancel reads back the run it stopped.
	out := authzConfirmed(t, "A2b.8", "ai", "authz", "scim", "sync", "cancel", sc.id)
	if out["id"] != run["id"] || (out["cancelRequested"] != true && out["runStatus"] != "CANCELED") {
		t.Fatalf("cancel: run %v (started %v) %v %v", out["id"], run["id"], out["cancelRequested"], out["runStatus"])
	}

	eventually(t, 60*time.Second, 2*time.Second, func() (bool, string) {
		s, _ := field(authzRawJSON(t, sc.syncPath), "status").(string)

		return s == "CANCELED", s
	})

	zeroWrites(t, "sync cancel with nothing running", func() {
		if r, _ := jsonOut(t, "A2b.8", "ai", "authz", "scim", "sync", "cancel", sc.id); r.Code != 6 {
			t.Fatalf("cancel again: exit %d, want 6", r.Code)
		}
	})
}

// purgeAndDelete: purge needs a disabled connection (exit 6 while enabled);
// turning enabled off is D; the purge (D) deletes nothing here. run list
// shows only this connection's runs; delete (D) ends the run.
func (sc *scimRun) purgeAndDelete() {
	t := sc.t
	t.Helper()

	zeroWrites(t, "purge of an enabled connection", func() {
		if r, _ := jsonOut(t, "A2b.8", "ai", "authz", "scim", "sync", "purge", sc.id, "--scope", "BOTH"); r.Code != 6 {
			t.Fatalf("purge of an enabled connection: exit %d, want 6", r.Code)
		}
	})

	refusedAndUnchanged(t, "A2b.8", "ai", "authz", "scim", "connection", "update", sc.id, "--enabled", "false")

	if out := authzConfirmed(t, "A2b.8", "ai", "authz", "scim", "connection", "update", sc.id, "--enabled", "false"); out["status"] != "updated" ||
		field(authzRawJSON(t, sc.conn), "enabled") != false {
		t.Fatalf("disable: %v", out["status"])
	}

	refusedAndUnchanged(t, "A2b.8", "ai", "authz", "scim", "sync", "purge", sc.id, "--scope", "BOTH")
	sc.purgePlanCounts()

	// The purge, then its rerun: each is a PURGE run of this connection
	// (read back by id; --wait follows it to SUCCESS and re-counts the
	// principals left) and deletes nothing here.
	for range 2 {
		out := authzConfirmed(t, "A2b.8", "ai", "authz", "scim", "sync", "purge", sc.id, "--scope", "BOTH", "--wait", "60s")
		if out["kind"] != "PURGE" || out["connectionId"] != sc.id || out["runStatus"] != "SUCCESS" || fmt.Sprint(out["deleted"]) != "0" {
			t.Fatalf("purge --wait: kind %v connection %v run %v deleted %v", out["kind"], out["connectionId"], out["runStatus"], out["deleted"])
		}

		eventually(t, 60*time.Second, 2*time.Second, func() (bool, string) {
			v := authzRawJSON(t, authzBase()+"/scim/syncs/runs/"+url.PathEscape(fmt.Sprint(out["id"])))
			s, _ := field(v, "status").(string)

			return s == "SUCCESS" && fmt.Sprint(field(v, "deleted")) == "0", s
		})
	}

	// At least this test's four runs (a scheduled sync may add one), and
	// only runs of this connection.
	runs := authzMustJSON(t, "A2b.8", "ai", "authz", "scim", "run", "list", "--connection", sc.id, "--all")
	data, _ := runs["data"].([]any)

	if len(data) < 4 {
		t.Fatalf("run list --connection: %d runs, want at least 4 (sync, canceled sync, two purges)", len(data))
	}

	for _, it := range data {
		if field(it, "connectionId") != sc.id {
			t.Fatal("run list --connection returned a run of another connection")
		}
	}

	if out := authzConfirmed(t, "A2b.8", "ai", "authz", "scim", "connection", "delete", sc.id); out["status"] != "deleted" {
		t.Fatalf("delete: %v", out["status"])
	}
}

// purgePlanCounts: the purge plan counts the User and Group principals
// with the connection's source, as the raw entity list does (0 here: only a
// sync writes that source), and says the run deletes nothing.
func (sc *scimRun) purgePlanCounts() {
	t := sc.t
	t.Helper()

	source, _ := field(authzRawJSON(t, sc.conn), "source").(string)
	want := []string{}

	for _, typ := range []string{"User", "Group"} {
		q := url.Values{"kind": {"PRINCIPAL"}, "entityType": {typ}, "source": {source}, "perPage": {"1"}}
		want = append(want, fmt.Sprintf("%s %v", typ, field(authzRawJSON(t, authzBase()+"/entities?"+q.Encode()), "total")))
	}

	_, plan := jsonOut(t, "A2b.8", "ai", "authz", "scim", "sync", "purge", sc.id, "--scope", "BOTH", "--dry-run")
	notes := fmt.Sprint(plan["notes"])

	if source == "" || !strings.Contains(notes, source+" ("+strings.Join(want, ", ")+" now)") || !strings.Contains(notes, "deletes nothing") {
		t.Fatalf("purge plan notes %s, want the source %q and counts %v", notes, source, want)
	}
}

// listed: connection list lists the new connection as stored (raw GET),
// with as many items as the raw list, and never a token.
func (sc *scimRun) listed() {
	t := sc.t
	t.Helper()

	raw, _ := authzRawJSON(t, authzBase()+"/scim/connections").([]any)
	out := authzMustJSON(t, "A2b.8", "ai", "authz", "scim", "connection", "list")
	data, _ := out["data"].([]any)

	if len(data) != len(raw) {
		t.Fatalf("connection list: %d items, raw %d", len(data), len(raw))
	}

	stored := authzRawJSON(t, sc.conn)
	for _, it := range data {
		if field(it, "id") != sc.id {
			continue
		}

		for _, k := range []string{"name", "slug", "baseUrl", "enabled", "source"} {
			if fmt.Sprint(field(it, k)) != fmt.Sprint(field(stored, k)) {
				t.Fatalf("connection list %s = %v, stored %v", k, field(it, k), field(stored, k))
			}
		}

		m, _ := it.(map[string]any)
		if _, ok := m["token"]; ok {
			t.Fatal("connection list shows a token key")
		}

		return
	}

	t.Fatal("connection list does not list the new connection")
}

// neverRan: a connection that never synced has no status (exit 5) and
// nothing to cancel (exit 6); neither sends a write.
func (sc *scimRun) neverRan() {
	t := sc.t
	t.Helper()

	zeroWrites(t, "status and cancel of a connection that never ran", func() {
		if r, _ := jsonOut(t, "A2b.8", "ai", "authz", "scim", "sync", "status", sc.id); r.Code != 5 {
			t.Fatalf("sync status before any run: exit %d, want 5", r.Code)
		}

		if r, _ := jsonOut(t, "A2b.8", "ai", "authz", "scim", "sync", "cancel", sc.id); r.Code != 6 {
			t.Fatalf("sync cancel before any run: exit %d, want 6", r.Code)
		}
	})
}

// runReads: run get equals the raw run; run list filters on the server
// (--status FAILED lists the failed run and only FAILED runs); --latest
// shows it as the connection's latest run.
func (sc *scimRun) runReads() {
	t := sc.t
	t.Helper()

	raw := authzRawJSON(t, authzBase()+"/scim/syncs/runs/"+url.PathEscape(sc.runID))
	got := authzMustJSON(t, "A2b.8", "ai", "authz", "scim", "run", "get", sc.runID)

	for _, k := range []string{"id", "connectionId", "kind", "mode", "status", "processed", "startedAt", "finishedAt"} {
		if fmt.Sprint(got[k]) != fmt.Sprint(field(raw, k)) {
			t.Fatalf("run get %s = %v, raw %v", k, got[k], field(raw, k))
		}
	}

	failed := authzMustJSON(t, "A2b.8", "ai", "authz", "scim", "run", "list", "--connection", sc.id, "--status", "FAILED", "--all")
	data, _ := failed["data"].([]any)

	if !listHasID(data, sc.runID) {
		t.Fatal("run list --status FAILED does not list the failed run")
	}

	for _, it := range data {
		if field(it, "status") != "FAILED" || field(it, "connectionId") != sc.id {
			t.Fatalf("run list --status FAILED listed a %v run of %v", field(it, "status"), field(it, "connectionId"))
		}
	}

	latest := authzMustJSON(t, "A2b.8", "ai", "authz", "scim", "run", "list", "--latest")
	data, _ = latest["data"].([]any)

	for _, it := range data {
		if field(it, "connectionId") == sc.id && field(it, "id") != sc.runID {
			t.Fatalf("run list --latest: the connection's latest run is %v, want %s", field(it, "id"), sc.runID)
		}
	}

	if !listHasID(data, sc.runID) {
		t.Fatal("run list --latest does not list the connection's run")
	}
}

// gone: after the delete every leaf on the connection or its run exits 5
// and sends nothing (the server deletes the runs with the connection).
func (sc *scimRun) gone() {
	t := sc.t
	t.Helper()

	zeroWrites(t, "SCIM leaves on a deleted connection", func() {
		for _, args := range [][]string{
			{"sync", "status", sc.id},
			{"sync", "start", sc.id},
			{"sync", "start", sc.id, "--dry-run"},
			{"sync", "cancel", sc.id},
			{"sync", "purge", sc.id, "--scope", "BOTH", "--dry-run"},
			{"connection", "update", sc.id, "--name", runPrefix() + "8x"},
			{"connection", "test", "--connection-id", sc.id},
			{"run", "get", sc.runID},
		} {
			if r, _ := jsonOut(t, "A2b.8", append([]string{"ai", "authz", "scim"}, args...)...); r.Code != 5 {
				t.Fatalf("%s on a deleted connection: exit %d, want 5", strings.Join(args[:2], " "), r.Code)
			}
		}
	})

	runs := authzMustJSON(t, "A2b.8", "ai", "authz", "scim", "run", "list", "--connection", sc.id)
	if data, _ := runs["data"].([]any); len(data) != 0 {
		t.Fatalf("run list --connection of a deleted connection: %d runs", len(data))
	}
}

// scimStart runs scim sync start; when a scheduled sync of the connection
// got there first (exit 6), it waits for that run to end and starts again.
func scimStart(t *testing.T, id string, extra ...string) map[string]any {
	t.Helper()

	args := append([]string{"ai", "authz", "scim", "sync", "start", id}, extra...)

	r, out := jsonOut(t, "A2b.8", args...)
	if r.Code == 6 {
		eventually(t, 90*time.Second, 2*time.Second, func() (bool, string) {
			s, _ := field(authzRawJSON(t, authzBase()+"/scim/syncs/"+url.PathEscape(id)), "status").(string)

			return s != "RUNNING", s
		})

		r, out = jsonOut(t, "A2b.8", args...)
	}

	if r.Code != 0 || out == nil {
		t.Fatalf("sync start: exit %d, stderr %s", r.Code, firstLine(r.Stderr))
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	return out
}

// authzConfirmedRun is authzConfirmed for a confirmed run that may fail:
// it returns the result and output of the --confirm run whatever its exit.
func authzConfirmedRun(t *testing.T, id string, args ...string) (Result, map[string]any) {
	t.Helper()

	_, plan := jsonOut(t, id, append(args, "--dry-run")...)
	tok, _ := plan["confirmToken"].(string)

	if !strings.HasPrefix(tok, "gct1.") {
		t.Fatalf("%s: no confirm token in the dry-run plan", strings.Join(args[:min(4, len(args))], " "))
	}

	return jsonOut(t, id, append(args, "--confirm", tok)...)
}

// refusedAndUnchanged runs a D leaf without a token: exit 2, no write.
func refusedAndUnchanged(t *testing.T, id string, args ...string) {
	t.Helper()

	zeroWrites(t, strings.Join(args[2:min(5, len(args))], " ")+" without a token", func() {
		if r, _ := jsonOut(t, id, args...); r.Code != 2 {
			t.Fatalf("%s without a token: exit %d, want 2", strings.Join(args[2:min(5, len(args))], " "), r.Code)
		}
	})
}

// goneAndRerunExits5 checks a D leaf's idempotent rerun: the object is
// gone, so the same command exits 5 and sends nothing.
func goneAndRerunExits5(t *testing.T, id string, args ...string) {
	t.Helper()

	zeroWrites(t, strings.Join(args[2:min(5, len(args))], " ")+" again", func() {
		if r, _ := jsonOut(t, id, append(args, "--dry-run")...); r.Code != 5 {
			t.Fatalf("%s again: exit %d, want 5", strings.Join(args[2:min(5, len(args))], " "), r.Code)
		}
	})
}

// A2b.9: every PDP leaf and policy create/deploy/delete end to end on
// objects of this run: create → read-back (get, list, problems) → rerun
// exits 6 → endpoint add/remove with refusal, read-back and rerun →
// policy create --deploy (W→D) refused then confirmed → a PDP that is a
// policy's only target is not deleted (409) → policy deploy/delete with
// refusal and rerun → pdp delete with refusal, read-back and rerun.
func TestA2b_9_PdpAndPolicyLeaves(t *testing.T) {
	requireWrite(t)

	pdpID, target := runPDP(t, "A2b.9", "a29-pdp")
	a29PdpReads(t, pdpID, target)
	a29Endpoint(t, pdpID)

	deployed := a29CreateDeploy(t, target)
	a29SoleTargetRefused(t, pdpID, deployed)
	a29DeployDelete(t, target, deployed)
	a29PdpDelete(t, pdpID, target)
}

// a29PdpReads: pdp get/list/problems read the new PDP back; a second
// create of the same name exits 6 with no write.
func a29PdpReads(t *testing.T, pdpID, target string) {
	t.Helper()

	got := authzMustJSON(t, "A2b.9", "ai", "authz", "pdp", "get", pdpID)
	if got["id"] != pdpID || got["name"] != target || got["targetPdpId"] != target || got["strict"] != false {
		t.Fatalf("pdp get: %v %v %v %v", got["id"], got["name"], got["targetPdpId"], got["strict"])
	}

	raw := authzRawJSON(t, authzBase()+"/pdps/"+url.PathEscape(pdpID))
	if field(raw, "status") != got["status"] || field(raw, "updatedAt") != got["updatedAt"] {
		t.Fatalf("pdp get differs from the raw read: %v vs %v", got["status"], field(raw, "status"))
	}

	r := runCLI(t, "A2b.9", CLIOpts{}, "gctl", "ai", "authz", "pdp", "list", "-o", "id")
	if r.Code != 0 || !strings.Contains(r.Stdout, pdpID) {
		t.Fatalf("pdp list -o id: exit %d, the run PDP listed: %t", r.Code, strings.Contains(r.Stdout, pdpID))
	}

	for _, extra := range [][]string{{"--problems"}, {"--problems", "--draft"}} {
		if _, ok := authzMustJSON(t, "A2b.9", append([]string{"ai", "authz", "pdp", "get", pdpID}, extra...)...)["pagination"].(map[string]any); !ok {
			t.Fatalf("pdp get %v: no pagination in the envelope", extra)
		}
	}

	zeroWrites(t, "pdp create again", func() {
		if r, _ := jsonOut(t, "A2b.9", "ai", "authz", "pdp", "create", "--name", target, "--target-pdp-id", target); r.Code != 6 {
			t.Fatalf("pdp create again: exit %d, want 6", r.Code)
		}
	})
}

// a29Endpoint: endpoint add (W) → list read-back → remove refused without a
// token → confirmed → list is empty → remove again exits 5.
func a29Endpoint(t *testing.T, pdpID string) {
	t.Helper()

	path := "/" + runPrefix() + "a29"

	ep := authzMustJSON(t, "A2b.9", "ai", "authz", "pdp", "endpoint", "add", pdpID, "--path", path, "--name", runPrefix()+"a29")
	epID, _ := ep["id"].(string)

	if ep["status"] != "created" || ep["path"] != path+"/" {
		t.Fatalf("endpoint add: %v %v", ep["status"], ep["path"])
	}

	list := authzMustJSON(t, "A2b.9", "ai", "authz", "pdp", "endpoint", "list", pdpID)
	if d, _ := list["data"].([]any); len(d) != 1 || field(d[0], "id") != epID {
		t.Fatalf("endpoint list after add: %v", list["data"])
	}

	refusedAndUnchanged(t, "A2b.9", "ai", "authz", "pdp", "endpoint", "remove", pdpID, epID)

	if out := authzConfirmed(t, "A2b.9", "ai", "authz", "pdp", "endpoint", "remove", pdpID, epID); out["status"] != "deleted" {
		t.Fatalf("endpoint remove: %v", out["status"])
	}

	if l, _ := authzRawJSON(t, authzBase()+"/pdps/"+url.PathEscape(pdpID)+"/endpoints").([]any); len(l) != 0 {
		t.Fatalf("endpoints after remove: %d", len(l))
	}

	goneAndRerunExits5(t, "A2b.9", "ai", "authz", "pdp", "endpoint", "remove", pdpID, epID)
}

// a29CreateDeploy: policy create --deploy is D: refused without a token,
// then confirmed (DEPLOYED read back); a rerun exits 6 with no write.
func a29CreateDeploy(t *testing.T, target string) string {
	t.Helper()

	name := runPrefix() + "a29-deployed"
	args := []string{"ai", "authz", "policy", "create", "--name", name, "--type", "MCP", "--text-file", harmlessPolicy(t), "--target", target, "--deploy"}

	refusedAndUnchanged(t, "A2b.9", args...)

	out := authzConfirmed(t, "A2b.9", args...)
	id, _ := out["id"].(string)

	cleanupPolicy(t, id)

	if out["status"] != "deployed" || out["policyStatus"] != "DEPLOYED" {
		t.Fatalf("create --deploy: %v %v", out["status"], out["policyStatus"])
	}

	if field(authzRawJSON(t, authzBase()+"/policies/"+url.PathEscape(id)), "status") != "DEPLOYED" {
		t.Fatal("create --deploy: the stored policy is not DEPLOYED")
	}

	zeroWrites(t, "policy create --deploy again", func() {
		if r, _ := jsonOut(t, "A2b.9", args...); r.Code != 6 {
			t.Fatalf("policy create --deploy again: exit %d, want 6", r.Code)
		}
	})

	return id
}

// cleanupPolicy deletes a policy of this run at cleanup if it is still there.
func cleanupPolicy(t *testing.T, id string) {
	t.Helper()

	if id == "" {
		t.Fatal("no policy id")
	}

	t.Cleanup(func() {
		if status, _ := rawGet(t, authzBase()+"/policies/"+url.PathEscape(id)); status == http.StatusOK {
			code, _ := rawDoJSON(t, http.MethodDelete, authzBase()+"/policies/"+url.PathEscape(id), nil)
			t.Logf("cleanup policy: %d", code)
		}
	})
}

// a29SoleTargetRefused: the plan of pdp delete names the policy that has
// the PDP as its only target, and the server refuses the confirmed delete
// (exit 6); the PDP and the policy stay.
func a29SoleTargetRefused(t *testing.T, pdpID, policyID string) {
	t.Helper()

	_, plan := jsonOut(t, "A2b.9", "ai", "authz", "pdp", "delete", pdpID, "--dry-run")
	if notes, _ := json.Marshal(plan["notes"]); !strings.Contains(string(notes), runPrefix()+"a29-deployed") {
		t.Fatalf("pdp delete plan does not name the dependent policy: %s", notes)
	}

	if r, _ := authzConfirmedRun(t, "A2b.9", "ai", "authz", "pdp", "delete", pdpID); r.Code != 6 {
		t.Fatalf("pdp delete of a policy's only target: exit %d, want 6", r.Code)
	}

	if status, _ := rawGet(t, authzBase()+"/pdps/"+url.PathEscape(pdpID)); status != http.StatusOK {
		t.Fatalf("the refused pdp delete removed the PDP: %d", status)
	}

	if field(authzRawJSON(t, authzBase()+"/policies/"+url.PathEscape(policyID)), "status") != "DEPLOYED" {
		t.Fatal("the refused pdp delete changed the policy")
	}
}

// a29DeployDelete: a DRAFT policy's deploy is refused without a token (still
// DRAFT), then confirmed; the deploy rerun sends nothing. Each policy's
// delete is refused without a token, confirmed (get exits 5), and a rerun
// exits 5 with no write.
func a29DeployDelete(t *testing.T, target, deployed string) {
	t.Helper()

	created := authzMustJSON(t, "A2b.9", "ai", "authz", "policy", "create", "--name", runPrefix()+"a29-draft", "--type", "MCP",
		"--text-file", harmlessPolicy(t), "--target", target)
	id, _ := created["id"].(string)

	cleanupPolicy(t, id)

	refusedAndUnchanged(t, "A2b.9", "ai", "authz", "policy", "deploy", id)

	if field(authzRawJSON(t, authzBase()+"/policies/"+url.PathEscape(id)), "status") != "DRAFT" {
		t.Fatal("a refused deploy changed the policy")
	}

	if out := authzConfirmed(t, "A2b.9", "ai", "authz", "policy", "deploy", id); out["status"] != "deployed" || out["policyStatus"] != "DEPLOYED" {
		t.Fatalf("deploy: %v %v", out["status"], out["policyStatus"])
	}

	zeroWrites(t, "policy deploy again", func() {
		if out := authzMustJSON(t, "A2b.9", "ai", "authz", "policy", "deploy", id); out["status"] != "unchanged" {
			t.Fatalf("deploy again: %v", out["status"])
		}
	})

	for _, pid := range []string{id, deployed} {
		refusedAndUnchanged(t, "A2b.9", "ai", "authz", "policy", "delete", pid)

		if out := authzConfirmed(t, "A2b.9", "ai", "authz", "policy", "delete", pid); out["status"] != "deleted" {
			t.Fatalf("policy delete: %v", out["status"])
		}

		if r, _ := jsonOut(t, "A2b.9", "ai", "authz", "policy", "get", pid); r.Code != 5 {
			t.Fatalf("policy get after delete: exit %d, want 5", r.Code)
		}

		goneAndRerunExits5(t, "A2b.9", "ai", "authz", "policy", "delete", pid)
	}
}

// a29PdpDelete: pdp delete is refused without a token, then confirmed (raw
// GET 404, pdp get exits 5); a rerun exits 5 with no write.
func a29PdpDelete(t *testing.T, pdpID, target string) {
	t.Helper()

	refusedAndUnchanged(t, "A2b.9", "ai", "authz", "pdp", "delete", pdpID)

	if out := authzConfirmed(t, "A2b.9", "ai", "authz", "pdp", "delete", pdpID); out["status"] != "deleted" || out["name"] != target {
		t.Fatalf("pdp delete: %v %v", out["status"], out["name"])
	}

	if status, _ := rawGet(t, authzBase()+"/pdps/"+url.PathEscape(pdpID)); status != http.StatusNotFound {
		t.Fatalf("raw GET after pdp delete: %d, want 404", status)
	}

	if r, _ := jsonOut(t, "A2b.9", "ai", "authz", "pdp", "get", pdpID); r.Code != 5 {
		t.Fatalf("pdp get after delete: exit %d, want 5", r.Code)
	}

	goneAndRerunExits5(t, "A2b.9", "ai", "authz", "pdp", "delete", pdpID)
}
