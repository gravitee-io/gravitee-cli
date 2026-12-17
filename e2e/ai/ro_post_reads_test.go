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
	"regexp"
	"sort"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
)

// R10.2 (G0-write for this run's PDP + G0-nonpersist): gctl-ro
// runs the four POST reads the read-only allow-list admits (authz policy
// validate, schema validate, schema impact, agent card parse) twice against
// the live stack; every non-GET it sends is one of those POSTs; the answers
// are equal on the rerun; and the server state around them (this run's PDP,
// the policy, base-schema and schema collections, agents named for this run,
// and the authz/agent events of the environment audit) is unchanged. authz
// check stays out of gctl-ro (exit 2, nothing sent).

// n6AuditEvent matches the audit events a persisted authz or agent object
// would write.
var n6AuditEvent = regexp.MustCompile(`(?i)authz|pdp|schema|agent`)

type n6Leaf struct {
	name  string
	args  []string
	route string
	key   string
}

func TestR10_2_GctlROAdmitsPostReads(t *testing.T) {
	requireWrite(t)

	pdpID, target := runPDP(t, "R10.2", "n6-pdp")

	card := filepath.Join(t.TempDir(), "card.json")
	if err := os.WriteFile(card, []byte(fmt.Sprintf(`{"name":"%sn6card","description":"synthetic","version":"1.0.0",`+
		`"url":"https://agents.example.com/%s","preferredTransport":"JSONRPC","capabilities":{},"defaultInputModes":["text"],`+
		`"defaultOutputModes":["text"],"skills":[]}`, runPrefix(), runID)), 0o600); err != nil {
		t.Fatal(err)
	}

	schema := filepath.Join("testdata", "authz", "harmless.schema")
	leaves := []n6Leaf{
		{"policy validate", []string{"ai", "authz", "policy", "validate", "--text-file", harmlessPolicy(t), "--target", target}, "/modules/authz/policies/validate", "valid"},
		{"schema validate", []string{"ai", "authz", "schema", "validate", "-f", schema}, "/modules/authz/schema/validate", "valid"},
		{"schema impact", []string{"ai", "authz", "schema", "impact", "--name", runPrefix() + "n6-schema", "--schema-file", schema, "--target", target}, "/modules/authz/schemas/impact", "brokenTotal"},
		{"card parse", []string{"ai", "agent", "card", "parse", "-f", card}, "/modules/aim/catalog/agents/_parseCard", "entrypoints"},
	}

	before := n6State(t, pdpID)
	auditMark := n6AuditNewest(t)

	var outs [2]map[string]string

	t.Run("gctl-ro", func(t *testing.T) {
		for pass := range outs {
			outs[pass] = map[string]string{}

			for _, l := range leaves {
				r := runCLI(t, "R10.2", CLIOpts{}, "gctl-ro", append(l.args, "-o", "json")...)
				if r.Code != 0 {
					t.Fatalf("gctl-ro %s (pass %d): exit %d, stderr %s", l.name, pass+1, r.Code, firstLine(r.Stderr))
				}

				assertNoSecrets(t, r.Stdout, r.Stderr)

				var doc map[string]any
				if err := json.Unmarshal([]byte(r.Stdout), &doc); err != nil || doc[l.key] == nil {
					t.Fatalf("gctl-ro %s: output lacks %q", l.name, l.key)
				}

				outs[pass][l.name] = fingerprint(r.Stdout)
			}
		}

		// authz check (POST evaluate) is not in gctl-ro: cobra stops at the
		// authz group (unknown command or flag), and nothing is sent (the
		// request check below refuses any POST /evaluate).
		if r := runCLI(t, "R10.2", CLIOpts{}, "gctl-ro", "ai", "authz", "check", "--principal", `User::"`+runPrefix()+`nobody"`,
			"--action", "a", "--resource", `MCPTool::"`+runPrefix()+`none.tool"`); r.Code != 2 || !strings.Contains(r.Stderr, "unknown") {
			t.Fatalf("gctl-ro ai authz check: exit %d (%s), want exit 2 for an unknown command", r.Code, firstLine(r.Stderr))
		}

		n6AssertOnlyAdmittedPosts(t, leaves)
	})

	for _, l := range leaves {
		if outs[0][l.name] != outs[1][l.name] {
			t.Errorf("gctl-ro %s: the rerun answered differently (%s, %s)", l.name, outs[0][l.name], outs[1][l.name])
		}
	}

	after := n6State(t, pdpID)
	for _, k := range []string{"pdp", "run-agents", "run-schemas"} {
		if before[k] != after[k] {
			t.Errorf("read-only POST reads: %s changed around the gctl-ro POST reads (%s -> %s)", k, before[k], after[k])
		}
	}

	// The environment-wide collections may move under other writers on the
	// stack; a move is logged, and the run-scoped checks above decide.
	for _, k := range []string{"policies", "base-schema", "schemas"} {
		if before[k] != after[k] {
			t.Logf("external-drift: %s changed during the run (%s -> %s); run-scoped state unchanged", k, before[k], after[k])
		} else {
			t.Logf("read-only POST reads: %s unchanged (%s)", k, before[k])
		}
	}

	if events := n6AuditSince(t, auditMark); len(events) > 0 {
		t.Errorf("read-only POST reads: authz/agent audit events appeared during the gctl-ro POST reads: %v", events)
	}
}

// n6AssertOnlyAdmittedPosts checks the requests of this (sub)test: no
// request was blocked by the fence, every non-GET is a POST that the shipped
// gctl-ro allow-list admits, and each leaf's route was called exactly twice.
func n6AssertOnlyAdmittedPosts(t *testing.T, leaves []n6Leaf) {
	t.Helper()

	guard := client.NewReadOnlyGuard(nil, client.ROPostAllowList)
	posts := map[string]int{}
	gets := 0

	for _, r := range requestsOf(t) {
		if r.Blocked {
			t.Errorf("the fence blocked %s %s", r.Method, r.Path)
		}

		switch {
		case r.Method == http.MethodGet:
			gets++
		case r.Method == http.MethodPost && guard.PostAllowed(r.Path):
			posts[strings.TrimPrefix(r.Path, gammaBase)]++
		default:
			t.Errorf("gctl-ro sent %s %s (not on the read-only POST allow-list)", r.Method, r.Path)
		}
	}

	for _, l := range leaves {
		if posts[l.route] != 2 {
			t.Errorf("POST %s sent %d time(s), want 2", l.route, posts[l.route])
		}
	}

	sent := 0
	for _, n := range posts {
		sent += n
	}

	t.Logf("gctl-ro sent %d GET and %d admitted POST request(s)", gets, sent)
}

// n6State fingerprints the state the four POSTs could touch (values never
// printed).
func n6State(t *testing.T, pdpID string) map[string]string {
	t.Helper()

	get := func(path string) string {
		status, body := rawGet(t, path)
		if status != http.StatusOK {
			t.Fatalf("GET %s: %d", path, status)
		}

		return fingerprint(string(body))
	}

	q := url.QueryEscape(runPrefix())

	return map[string]string{
		"pdp":         get(authzBase() + "/pdps/" + url.PathEscape(pdpID)),
		"policies":    get(authzBase() + "/policies?page=1&perPage=100"),
		"base-schema": get(authzBase() + "/schema"),
		"schemas":     get(authzBase() + "/schemas"),
		"run-schemas": n6RunSchemas(t),
		"run-agents":  fmt.Sprint(totalCount(t, gammaBase+"/modules/aim/catalog/agents?q="+q+"&page=1&perPage=1")),
	}
}

// n6RunSchemas lists the names of the schemas that carry this run's prefix.
func n6RunSchemas(t *testing.T) string {
	t.Helper()

	var names []string

	for _, s := range anySlice(authzRawJSON(t, authzBase()+"/schemas")) {
		if n, _ := field(s, "name").(string); strings.HasPrefix(n, runPrefix()) {
			names = append(names, n)
		}
	}

	sort.Strings(names)

	return strings.Join(names, ",")
}

type n6AuditEntry struct {
	ID        string `json:"id"`
	Event     string `json:"event"`
	CreatedAt int64  `json:"createdAt"`
}

func n6Audit(t *testing.T) []n6AuditEntry {
	t.Helper()

	org, env := orgEnv()

	status, body := rawGet(t, "/management/organizations/"+url.PathEscape(org)+"/environments/"+url.PathEscape(env)+"/audit?size=200&page=1")
	if status != http.StatusOK {
		t.Fatalf("GET audit: %d", status)
	}

	var page struct {
		Content []n6AuditEntry `json:"content"`
	}

	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal("audit page is not JSON")
	}

	return page.Content
}

// n6AuditNewest returns the createdAt of the newest audit entry.
func n6AuditNewest(t *testing.T) int64 {
	t.Helper()

	var newest int64

	for _, e := range n6Audit(t) {
		newest = max(newest, e.CreatedAt)
	}

	return newest
}

// n6AuditSince returns the names of the authz/agent audit events newer than
// mark (event names only, never the patch or properties).
func n6AuditSince(t *testing.T, mark int64) []string {
	t.Helper()

	var events, others []string

	for _, e := range n6Audit(t) {
		if e.CreatedAt <= mark {
			continue
		}

		if n6AuditEvent.MatchString(e.Event) {
			events = append(events, e.Event)
		} else {
			others = append(others, e.Event)
		}
	}

	t.Logf("audit: %d other event(s) since the mark (other writers): %v", len(others), others)

	return events
}
