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
	"strings"
	"testing"

	kt "gravitee.io/gctl/cmd/ai/agent/leafkit/leafkittest"
	"gravitee.io/gctl/internal/clierr"
)

// Gaps found by checking the leaves live (completion r2 session 5, spikes
// WP5-R12): the knowledge PUT stores a taken name and a type-less
// definition (the create refuses both), an update never checked its
// read-back, and the in_use / remote-fetch refusals carried no hint.

const r2s5Knowledge = `{"id":"k-1","kind":"knowledge","entityId":"knowledge.k","slug":"k","sourceId":"s-1",` +
	`"sourceKind":"mcp.server","definition":{"name":"runbook","type":"text","content":"c"}}`

func r2s5Other(id, name string) string {
	return strings.NewReplacer(`"k-1"`, `"`+id+`"`, `"runbook"`, `"`+name+`"`).Replace(r2s5Knowledge)
}

// A new name another entry holds (any case) exits 6 before the PUT, on a
// dry run too; the entry's own name in another case and a free name pass.
func TestKnowledgeUpdateKeepsTheNameUnique(t *testing.T) {
	knowledge := cat + "/knowledge"
	taken := writeFile(t, "taken.yaml", "definition:\n  name: ONCALL\n")

	for _, extra := range [][]string{nil, {"--dry-run"}} {
		fk := kt.New().On("GET", knowledge+"/k-1", kt.OK(r2s5Knowledge)).
			On("GET", knowledge+`\?.*`, kt.OK(page(r2s5Other("k-2", "oncall"), r2s5Other("k-3", "oncall-old"))))

		res := run(t, fk, append([]string{"catalog", "knowledge", "update", "k-1", "-f", taken}, extra...)...)
		if res.Code != 6 || len(fk.Mutating()) != 0 {
			t.Fatalf("rename to a taken name %v: exit %d, mutating %v", extra, res.Code, fk.Mutating())
		}

		ce := clierr.Classify(res.Err)
		if d, _ := ce.Details.(map[string]any); d["id"] != "k-2" || !strings.Contains(ce.Hint, "knowledge update k-2") {
			t.Fatalf("the refusal names another holder: details %v, hint %q", ce.Details, ce.Hint)
		}

		kt.WantCalls(t, fk, "GET "+knowledge+"/k-1", "GET "+knowledge+"?page=1&perPage=100&q=ONCALL")
	}

	// Its own name in another case: no lookup, one PUT.
	own := writeFile(t, "own.yaml", "definition:\n  name: RUNBOOK\n")
	renamed := strings.Replace(r2s5Knowledge, `"runbook"`, `"RUNBOOK"`, 1)

	kt.CheckFlow(t, kt.Flow{
		Name: "knowledge rename (case only)", Args: []string{"catalog", "knowledge", "update", "k-1", "-f", own},
		Setup: func() *kt.Fake {
			return kt.New().On("GET", knowledge+"/k-1", kt.OK(r2s5Knowledge), kt.OK(renamed)).On("PUT", knowledge+"/k-1", kt.OK(renamed))
		},
		WantMutating: []string{"PUT " + knowledge + "/k-1"}, WantStatus: "updated",
	})

	// A free name: the lookup finds only substrings, then one PUT.
	free := writeFile(t, "free.yaml", "definition:\n  name: oncall\n")
	moved := strings.Replace(r2s5Knowledge, `"runbook"`, `"oncall"`, 1)

	kt.CheckFlow(t, kt.Flow{
		Name: "knowledge rename (free)", Args: []string{"catalog", "knowledge", "update", "k-1", "-f", free},
		Setup: func() *kt.Fake {
			return kt.New().On("GET", knowledge+"/k-1", kt.OK(r2s5Knowledge), kt.OK(moved)).
				On("GET", knowledge+`\?.*`, kt.OK(page(r2s5Other("k-3", "oncall-old")))).On("PUT", knowledge+"/k-1", kt.OK(moved))
		},
		WantMutating: []string{"PUT " + knowledge + "/k-1"}, WantStatus: "updated",
	})

	// A lookup that fails refuses the update (nothing sent).
	fk := kt.New().On("GET", knowledge+"/k-1", kt.OK(r2s5Knowledge)).On("GET", knowledge+`\?.*`, kt.Status(500, `{"message":"x"}`))
	if res := run(t, fk, "catalog", "knowledge", "update", "k-1", "-f", free); res.Code != 9 || len(fk.Mutating()) != 0 {
		t.Fatalf("a failed name lookup: exit %d, mutating %v", res.Code, fk.Mutating())
	}
}

// A patch that leaves the definition without a type exits 2 before any
// write (the create's 400 knowledge.definition.shape; the PUT would store it).
func TestKnowledgeUpdateKeepsTheType(t *testing.T) {
	// A merge patch keeps the stored type unless it sets it to null (or "").
	for _, patch := range []string{"definition:\n  type: null\n", "definition:\n  type: \"\"\n"} {
		for _, extra := range [][]string{nil, {"--dry-run"}} {
			fk := kt.New().On("GET", cat+"/knowledge/k-1", kt.OK(r2s5Knowledge))

			res := run(t, fk, append([]string{"catalog", "knowledge", "update", "k-1", "-f", writeFile(t, "p.yaml", patch)}, extra...)...)
			if res.Code != 2 || len(fk.Mutating()) != 0 || !strings.Contains(res.Err.Error(), "without a type") {
				t.Fatalf("%q %v: exit %d, mutating %v, err %v", patch, extra, res.Code, fk.Mutating(), res.Err)
			}
		}
	}
}

// 05 §4.2: the read-back must hold the patch. A value the server did not
// apply is exit 6 after exactly one PUT, naming the path but no value; a
// patched secret is never compared; a null reads back absent; numbers
// compare by value; a JSON configuration string compares decoded.
func TestUpdateReadBackMustHoldThePatch(t *testing.T) {
	src := `{"id":"s-1","sourceKind":"agent.provider.google-agent","definition":{"type":"agent-provider","name":"g",` +
		`"providerId":"google-agent","schedule":"0 0 * * *","configuration":"{\"projectId\":\"p1\",\"authentication\":{\"serviceAccountKey\":\"********\"}}"}}`

	for _, c := range []struct {
		name, patch, after string
		differs            string // "" = applied
	}{
		{"applied", "definition:\n  name: g2\n", strings.Replace(src, `"name":"g"`, `"name":"g2"`, 1), ""},
		{"not applied", "definition:\n  name: g2\n", src, "definition.name"},
		{"null applied", "definition:\n  schedule: null\n", strings.Replace(src, `"schedule":"0 0 * * *",`, "", 1), ""},
		{"null kept", "definition:\n  schedule: null\n", src, "definition.schedule"},
		{"configuration decoded", "definition:\n  configuration: '{\"projectId\": \"p2\", \"authentication\": {\"serviceAccountKey\": \"new-key-value\"}}'\n",
			strings.Replace(src, `p1`, `p2`, 1), ""},
		{"configuration not applied", "definition:\n  configuration: '{\"projectId\": \"p2\"}'\n", src, "definition.configuration.projectId"},
		{"secret omitted by the server", "definition:\n  apiKey: new-key-value\n", src, ""},
		{"number by value", "definition:\n  contextWindow: 2000\n", strings.Replace(src, `"name":"g"`, `"name":"g","contextWindow":2000.0`, 1), ""},
	} {
		fk := kt.New().On("GET", sources+"/s-1", kt.OK(src), kt.OK(c.after)).On("PUT", sources+"/s-1", kt.OK(c.after))
		args := []string{"catalog", "source", "update", "s-1", "-f", writeFile(t, "p.yaml", c.patch)}

		res := run(t, fk, append(args, "--confirm", kt.Token(t, kt.New().On("GET", sources+"/s-1", kt.OK(src)), kt.Opts{}, args...))...)
		if len(fk.Mutating()) != 1 {
			t.Fatalf("%s: mutating %v, want one PUT", c.name, fk.Mutating())
		}

		if c.differs == "" {
			if res.Err != nil {
				t.Fatalf("%s: %v", c.name, res.Err)
			}

			continue
		}

		ce := clierr.Classify(res.Err)
		d, _ := ce.Details.(map[string]any)

		if res.Code != 6 || !strings.Contains(strings.Join(anyStrings(d["differs"]), ","), c.differs) {
			t.Fatalf("%s: exit %d, details %v; want 6 naming %s", c.name, res.Code, ce.Details, c.differs)
		}

		if out := ce.Message + ce.Hint; strings.Contains(out, "g2") || strings.Contains(out, "p2") {
			t.Fatalf("%s: the error carries a value: %s", c.name, out)
		}
	}
}

func anyStrings(v any) []string {
	var out []string

	switch t := v.(type) {
	case []string:
		out = t
	case []any:
		for _, x := range t {
			s, _ := x.(string)
			out = append(out, s)
		}
	}

	return out
}

// The server's in_use refusals (WP5-R12) exit 6 after one DELETE, are not
// retryable and say how to get out; another 409 keeps its own text.
func TestDeleteInUseRefusalsHint(t *testing.T) {
	for _, c := range []struct {
		leaf, coll, code, hint string
	}{
		{"model", "models", "model.in_use", "llm-proxy set"},
		{"item", "items", "model.in_use", "llm-proxy set"},
		{"knowledge", "knowledge", "knowledge.in_use", "remove those references"},
	} {
		fk := kt.New().On("GET", cat+"/"+c.coll+"/x1", kt.OK(envelope("x1", "model", "m"))).
			On("DELETE", cat+"/"+c.coll+"/x1", kt.Status(409, `{"code":"`+c.code+`","message":"used by p1","details":{"count":1,"proxies":["p1"]}}`))
		args := []string{"catalog", c.leaf, "delete", "x1"}

		res := run(t, fk, append(args, "--confirm", kt.Token(t, kt.New().On("GET", cat+"/"+c.coll+"/x1", kt.OK(envelope("x1", "model", "m"))), kt.Opts{}, args...))...)

		ce := clierr.Classify(res.Err)
		if res.Code != 6 || ce.Retryable() || ce.TechnicalCode != c.code || !strings.Contains(ce.Hint, c.hint) ||
			!strings.Contains(ce.Hint, "nothing was deleted") || len(fk.Mutating()) != 1 {
			t.Fatalf("%s delete in use: exit %d, retryable %t, code %s, hint %q, mutating %v", c.leaf, res.Code, ce.Retryable(), ce.TechnicalCode, ce.Hint, fk.Mutating())
		}
	}

	fk := kt.New().On("GET", sources+"/s-1", kt.OK(sourceJSON("mcp.server", "s", "2026-01-01T00:00:00Z"))).
		On("GET", agentsOfS1, kt.OK(page())).
		On("DELETE", sources+"/s-1", kt.Status(409, `{"code":"source.in_use","message":"used"}`))
	args := []string{"catalog", "source", "delete", "s-1"}
	tok := kt.Token(t, kt.New().On("GET", sources+"/s-1", kt.OK(sourceJSON("mcp.server", "s", "2026-01-01T00:00:00Z"))).On("GET", agentsOfS1, kt.OK(page())), kt.Opts{}, args...)

	if res := run(t, fk, append(args, "--confirm", tok)...); res.Code != 6 || !strings.Contains(clierr.Classify(res.Err).Hint, "MCP Studios") {
		t.Fatalf("source delete in use: exit %d, %v", res.Code, res.Err)
	}

	other := kt.New().On("GET", cat+"/models/x1", kt.OK(envelope("x1", "model", "m"))).
		On("DELETE", cat+"/models/x1", kt.Status(409, `{"code":"model.locked","message":"locked"}`))
	margs := []string{"catalog", "model", "delete", "x1"}

	res := run(t, other, append(margs, "--confirm", kt.Token(t, kt.New().On("GET", cat+"/models/x1", kt.OK(envelope("x1", "model", "m"))), kt.Opts{}, margs...))...)
	if res.Code != 6 || strings.Contains(clierr.Classify(res.Err).Hint, "nothing was deleted") {
		t.Fatalf("another 409: exit %d, hint %q", res.Code, clierr.Classify(res.Err).Hint)
	}
}

// fetch-remote: the server's refusals (WP5-R12) are exit 7, not retryable,
// with a hint; the URI checks on the client send nothing.
func TestFetchRemoteRefusals(t *testing.T) {
	fetch := cat + "/knowledge/_fetchRemote"

	for code, hint := range map[string]string{
		"remote.uri.disallowed-host": "public http(s) hosts only",
		"remote.content.not-found":   "check its path",
	} {
		args := []string{"catalog", "knowledge", "fetch-remote", "--uri", "https://docs.example.com/a"}
		fk := kt.New().On("POST", fetch, kt.Status(400, `{"code":"`+code+`","message":"refused"}`))

		res := run(t, fk, append(args, "--confirm", kt.Token(t, kt.New(), kt.Opts{}, args...))...)

		ce := clierr.Classify(res.Err)
		if res.Code != 7 || ce.Retryable() || ce.TechnicalCode != code || !strings.Contains(ce.Hint, hint) {
			t.Fatalf("%s: exit %d, retryable %t, hint %q", code, res.Code, ce.Retryable(), ce.Hint)
		}
	}

	for _, uri := range []string{"", "ftp://example.com/a", "https://user:pw@example.com/a", "example.com/a"} {
		fk := kt.New()
		if res := run(t, fk, "catalog", "knowledge", "fetch-remote", "--uri", uri, "--dry-run"); res.Code != 2 || len(fk.Calls()) != 0 {
			t.Fatalf("--uri %q: exit %d, calls %v", uri, res.Code, fk.Calls())
		}
	}
}
