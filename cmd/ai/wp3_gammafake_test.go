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

package ai

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// wp3FakeLeaves are the wp3 leaves of completion round 1 session 2: every
// example runs against gammafake, and the confirmed forms below run end to
// end over a real HTTP client.
var wp3FakeLeaves = []string{
	"ai mcp-proxy export", "ai mcp-proxy human-approval disable", "ai mcp-proxy human-approval enable",
	"ai mcp-proxy human-approval get", "ai mcp-proxy import", "ai mcp-proxy set", "ai mcp-proxy duplicate",
	"ai mcp-proxy reimport", "ai mcp-server create", "ai mcp-server delete", "ai mcp-server get", "ai mcp-server import",
	// completion round 1 session 3
	"ai mcp-server list", "ai mcp-server prompts", "ai mcp-server resources", "ai mcp-server tools",
	"ai mcp-server tool import-from-apis", "ai mcp-server resync", "ai mcp-server tool add", "ai mcp-server tool delete",
	"ai mcp-server tool get", "ai mcp-server tool update", "ai mcp-server update", "ai mcp-server export",
	// completion round 1 session 4
	"ai mcp-server import-entry", "ai mcp-server prompt add", "ai mcp-server prompt delete", "ai mcp-server prompt get",
	"ai mcp-server prompt update", "ai mcp-server resource add", "ai mcp-server resource delete", "ai mcp-server resource get",
	"ai mcp-server resource update", "ai mcp-server test-connection", "ai mcp-studio compose", "ai mcp-studio create",
	// completion round 1 session 5
	"ai mcp-studio set-upstream-auth", "ai workflow-tool create", "ai workflow-tool delete", "ai workflow-tool get",
	"ai workflow-tool list", "ai workflow-tool publish", "ai workflow-tool update", "ai workflow-tool validate",
	// the A-milestone leaves (completion round 1 fixer, V-WP3R1-05)
	"ai api-tool generate", "ai api-tool sources", "ai mcp-proxy create", "ai mcp-proxy delete", "ai mcp-proxy deploy",
	"ai mcp-proxy fga enable", "ai mcp-proxy fga disable", "ai mcp-proxy get", "ai mcp-proxy list",
	"ai mcp-proxy set-connection", "ai mcp-proxy stats", "ai mcp-proxy unavailable-tools",
	// completion round 2 session 1
	"ai mcp-proxy filter-tools-list enable", "ai mcp-proxy filter-tools-list disable",
}

const (
	fakeProxyID  = "91b4d8f1-2d72-59a9-8073-7ea05e0638d4"
	fakeServerID = "fba58f71-0c00-5bf2-b210-ae7a67b933e8"
)

type fakeRun struct {
	code int
	out  string
	fake *gammafake.Server
}

func runOnFake(t *testing.T, args ...string) fakeRun {
	t.Helper()

	fake := gammafake.New(t)

	f := newFactory(client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken}), false)
	out := &bytes.Buffer{}
	f.IOStreams.Out = out // setup wraps the stream; keep the buffer itself
	err := runLeaf(t, f, false, args...)

	code := 0
	if err != nil {
		code = clierr.Classify(err).ExitCode()
	}

	return fakeRun{code: code, out: out.String(), fake: fake}
}

// confirmOnFake runs a write with --dry-run, then with its confirm token.
func confirmOnFake(t *testing.T, args ...string) fakeRun {
	t.Helper()

	plan := runOnFake(t, append(args, "--dry-run")...)
	if plan.code != 0 {
		t.Fatalf("%v --dry-run: exit %d", args, plan.code)
	}

	// A server-side dry run (reimport) only previews (nothing persisted).
	for _, m := range plan.fake.MutatingRequests() {
		if !strings.HasSuffix(m.Path, "/_import/preview") {
			t.Fatalf("%v --dry-run sent %s %s", args, m.Method, m.Path)
		}
	}

	var p struct {
		ConfirmToken string `json:"confirmToken"`
	}

	if err := json.Unmarshal([]byte(plan.out), &p); err != nil || p.ConfirmToken == "" {
		t.Fatalf("%v: no confirm token in %s", args, plan.out)
	}

	return runOnFake(t, append(args, "--confirm", p.ConfirmToken)...)
}

func TestWP3CompletionExamplesRunAgainstTheFake(t *testing.T) {
	t.Chdir(t.TempDir()) // an export example writes --out into the working directory

	rw, _ := trees()
	seen := map[string]bool{}

	for _, leaf := range cmdmeta.Leaves(rw) {
		path := cmdmeta.RelPath(leaf)
		if !contains(wp3FakeLeaves, path) {
			continue
		}

		seen[path] = true

		examples := exampleLines(leaf.Example)
		if len(examples) == 0 {
			t.Errorf("%s has no example", path)
		}

		for _, ex := range examples {
			args := exampleArgs(strings.TrimPrefix(ex, "gctl ai "))
			if wp3ExampleNeedsInput(args) {
				continue // needs a local file or stdin: covered below and by the package tests
			}

			t.Run(ex, func(t *testing.T) {
				r := runOnFake(t, args...)
				dry := contains(args, "--dry-run")

				switch {
				case cmdmeta.Tier(leaf) == cmdmeta.TierRead && r.code != 0:
					t.Fatalf("read example exit %d", r.code)
				case len(persistingRequests(r.fake)) != 0 && (dry || r.code == 8):
					t.Fatalf("exit %d after mutating %v", r.code, r.fake.MutatingRequests())
				case dry && r.code != 0 && r.code != 8:
					// 8: the licence check refuses before the plan.
					t.Fatalf("dry-run example exit %d, mutating %v", r.code, r.fake.MutatingRequests())
				case r.code != 0 && r.code != 6 && r.code != 8:
					// 6: the stateless replay cannot show the written state;
					// 8: the recorded licence has no gamma-aim-hitl.
					t.Fatalf("example exit %d", r.code)
				}
			})
		}
	}

	for _, p := range wp3FakeLeaves {
		if !seen[p] {
			t.Errorf("%s is not a leaf", p)
		}
	}
}

// persistingRequests are the non-GET requests that store something: the
// MCP path check (POST mcp-proxies/_verify/paths, a create's dry run makes
// it) and a server-side import preview store nothing.
func persistingRequests(fake *gammafake.Server) []gammafake.Request {
	var out []gammafake.Request

	for _, m := range fake.MutatingRequests() {
		if !strings.HasSuffix(m.Path, "/_verify/paths") && !strings.HasSuffix(m.Path, "/_import/preview") {
			out = append(out, m)
		}
	}

	return out
}

// wp3ExampleNeedsInput reports an example that reads a local file or stdin.
func wp3ExampleNeedsInput(args []string) bool {
	return usesFile(args) || contains(args, "--auth-header-stdin") || contains(args, "--arazzo-file") ||
		contains(args, "--upstream-auth-file")
}

// exampleArgs splits an example line like a shell: a single- or
// double-quoted word (such as --label "rotate upstream") stays one argument.
func exampleArgs(line string) []string {
	var (
		out   []string
		word  strings.Builder
		quote rune
		in    bool
	)

	for _, r := range line {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '\'' || r == '"':
			quote, in = r, true
		case r == ' ' || r == '\t':
			if in {
				out = append(out, word.String())
				word.Reset()
			}

			in = false
		default:
			word.WriteRune(r)

			in = true
		}
	}

	if in {
		out = append(out, word.String())
	}

	return out
}

func wp3FakeFile(t *testing.T, name, content string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

// TestWP3CompletionLeavesAgainstGammafake runs the confirmed forms of the
// session's writes and its reads end to end over HTTP against the replay
// server: routes, bodies and response shapes line up, and each leaf ends
// with the exit the stateless fake allows.
func TestWP3CompletionLeavesAgainstGammafake(t *testing.T) {
	def := wp3FakeFile(t, "def.json", `{"api":{"name":"str-82a353"},"plans":[{"name":"Default","security":{"type":"API_KEY"}}]}`)
	ep := wp3FakeFile(t, "ep.json", `{"contextPath":"/str-new"}`)
	pv := wp3FakeFile(t, "pv.json", `{"supportedProtocolVersions":["2025-06-18","2025-11-25"]}`)

	for _, args := range [][]string{
		{"mcp-proxy", "export", fakeProxyID}, {"mcp-proxy", "human-approval", "get", fakeProxyID}, {"mcp-server", "get", fakeServerID},
	} {
		if r := runOnFake(t, append(args, "-o", "json")...); r.code != 0 || !json.Valid([]byte(r.out)) {
			t.Fatalf("%v: exit %d, out %.200q", args, r.code, r.out)
		}
	}

	cases := []struct {
		args    []string
		confirm bool
		codes   []int // allowed exits (6: the stateless read-back)
		want    string
	}{
		{[]string{"mcp-proxy", "import", "-f", def}, false, []int{0}, "POST /mcp-proxies/_import/definition"},
		{[]string{"mcp-proxy", "reimport", fakeProxyID, "-f", def}, true, []int{0}, "PUT /mcp-proxies/" + fakeProxyID + "/_import/definition"},
		{[]string{"mcp-proxy", "set", fakeProxyID, "--section", "entrypoints", "-f", ep}, false, []int{6}, "PUT /mcp-proxies/" + fakeProxyID + "/entrypoints"},
		{[]string{"mcp-proxy", "set", fakeProxyID, "--section", "protocol-versions", "-f", pv, "--no-deploy"}, false, []int{6}, "PUT /mcp-proxies/" + fakeProxyID + "/protocol-versions"},
		{[]string{"mcp-proxy", "duplicate", fakeProxyID, "--context-path", "/str-copy"}, false, []int{0}, "POST /mcp-proxies/" + fakeProxyID + "/_duplicate"},
		{[]string{"mcp-server", "create", "--name", "dr-fake-server", "--source", "9a1c7e52-0000-4000-8000-0000000000aa", "--url", "https://mcp.example.com/mcp"}, false, []int{0}, "POST /catalog/mcp-servers"},
		{[]string{"mcp-server", "import", "--url", "https://mcp.example.com/mcp", "--name", "dr-fake-import"}, false, []int{0}, "POST /imports/mcp-server"},
		{[]string{"mcp-server", "delete", fakeServerID}, true, []int{6}, "DELETE /catalog/mcp-servers/" + fakeServerID},
	}

	for _, c := range cases {
		t.Run(strings.Join(c.args[:2], " "), func(t *testing.T) {
			var r fakeRun
			if c.confirm {
				r = confirmOnFake(t, c.args...)
			} else {
				r = runOnFake(t, c.args...)
			}

			if !containsInt(c.codes, r.code) {
				t.Fatalf("%v: exit %d, want one of %v", c.args, r.code, c.codes)
			}

			found := false

			method, path, _ := strings.Cut(c.want, " ")

			for _, m := range r.fake.MutatingRequests() {
				found = found || (m.Method == method && strings.HasSuffix(m.Path, path))
			}

			if !found {
				t.Fatalf("%v: no %q in %v", c.args, c.want, r.fake.MutatingRequests())
			}

			for _, req := range r.fake.Requests() {
				if !req.HasAuth {
					t.Fatalf("%s was sent without the bearer", req.Path)
				}
			}
		})
	}

	// The recorded licence lacks gamma-aim-hitl: enable is exit 8 with no
	// write; the recorded state is off, so disable is unchanged (no write).
	if r := runOnFake(t, "mcp-proxy", "human-approval", "enable", fakeProxyID); r.code != 8 || len(r.fake.MutatingRequests()) != 0 {
		t.Fatalf("enable without the licence: exit %d, mutating %v", r.code, r.fake.MutatingRequests())
	}

	if r := runOnFake(t, "mcp-proxy", "human-approval", "disable", fakeProxyID); r.code != 0 || len(r.fake.MutatingRequests()) != 0 || !strings.Contains(r.out, "unchanged") {
		t.Fatalf("disable of a disabled proxy: exit %d, mutating %v", r.code, r.fake.MutatingRequests())
	}
}

// TestWP3S3LeavesAgainstGammafake (completion r1s3): the reads, and the
// confirmed writes of the session's mcp-server leaves, end to end over HTTP.
func TestWP3S3LeavesAgainstGammafake(t *testing.T) {
	const tool = "0f4f2520-0000-4000-8000-000000000002"

	t.Chdir(t.TempDir())

	for _, args := range [][]string{
		{"mcp-server", "list", "--all"}, {"mcp-server", "tools", fakeServerID}, {"mcp-server", "prompts", fakeServerID},
		{"mcp-server", "resources", fakeServerID}, {"mcp-server", "tool", "get", fakeServerID, tool}, {"mcp-server", "export", fakeServerID},
	} {
		r := runOnFake(t, append(args, "-o", "json")...)
		if r.code != 0 || !json.Valid([]byte(r.out)) || len(r.fake.MutatingRequests()) != 0 {
			t.Fatalf("%v: exit %d, out %.200q", args, r.code, r.out)
		}
	}

	if r := runOnFake(t, "mcp-server", "export", fakeServerID, "--out", "server.json"); r.code != 0 {
		t.Fatalf("export --out: exit %d", r.code)
	}

	if st, err := os.Stat("server.json"); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("export --out file: %v", err)
	}

	add := wp3FakeFile(t, "tool.json", `{"name":"dr-fake-tool","inputSchema":{"type":"object"}}`)
	upd := wp3FakeFile(t, "upd.json", `{"description":"Echo 2"}`)
	srv := wp3FakeFile(t, "srv.json", `{"metadata":{"team":"dr-fake"}}`)
	apis := wp3FakeFile(t, "apis.json", `{"sources":[{"apiId":"a1","apiName":"A"}],"tools":[{"apiId":"a1","definition":{"name":"getThing","inputSchema":{"type":"object"}},"gatewayMapping":{"http":{"method":"GET","path":"/things"}}}]}`)

	cases := []struct {
		args    []string
		confirm bool
		codes   []int // allowed exits (6: the stateless read-back)
		want    string
	}{
		{[]string{"mcp-server", "tool", "add", fakeServerID, "-f", add}, false, []int{0}, "POST /catalog/mcp-servers/" + fakeServerID + "/tools"},
		{[]string{"mcp-server", "tool", "update", fakeServerID, tool, "-f", upd}, false, []int{6}, "PUT /catalog/mcp-servers/" + fakeServerID + "/tools/" + tool},
		{[]string{"mcp-server", "tool", "delete", fakeServerID, tool}, true, []int{6}, "DELETE /catalog/mcp-servers/" + fakeServerID + "/tools/" + tool},
		{[]string{"mcp-server", "tool", "import-from-apis", fakeServerID, "-f", apis}, false, []int{0}, "POST /tools/_importFromApis"},
		{[]string{"mcp-server", "update", fakeServerID, "-f", srv}, false, []int{0, 6}, "PUT /catalog/mcp-servers/" + fakeServerID},
		{[]string{"mcp-server", "resync", fakeServerID}, true, []int{0}, "POST /imports/mcp-server/resync"},
	}

	for _, c := range cases {
		t.Run(strings.Join(c.args[:3], " "), func(t *testing.T) {
			var r fakeRun
			if c.confirm {
				r = confirmOnFake(t, c.args...)
			} else {
				r = runOnFake(t, c.args...)
			}

			found := false
			method, path, _ := strings.Cut(c.want, " ")

			for _, m := range r.fake.MutatingRequests() {
				found = found || (m.Method == method && strings.HasSuffix(m.Path, path))
			}

			if !containsInt(c.codes, r.code) || !found {
				t.Fatalf("%v: exit %d (want %v), %q sent %t: %v", c.args, r.code, c.codes, c.want, found, r.fake.MutatingRequests())
			}
		})
	}

	// D leaves without a token: exit 2 and no write.
	for _, args := range [][]string{{"mcp-server", "resync", fakeServerID}, {"mcp-server", "tool", "delete", fakeServerID, tool}} {
		if r := runOnFake(t, args...); r.code != 2 || len(r.fake.MutatingRequests()) != 0 {
			t.Fatalf("%v without a token: exit %d, mutating %v", args, r.code, r.fake.MutatingRequests())
		}
	}
}

func containsInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}

	return false
}

// TestWP3S4LeavesAgainstGammafake (completion r1s4): the reads, and the
// confirmed writes of the session's leaves, end to end over HTTP.
func TestWP3S4LeavesAgainstGammafake(t *testing.T) {
	const (
		child  = "0f4f2520-0000-4000-8000-000000000002"
		studio = "189177bd-018d-5e43-9b71-cf25e35af662"
		tool   = "629d7d81-59ca-54dc-ad46-30af797ceb91"
	)

	for _, args := range [][]string{
		{"mcp-server", "prompt", "get", fakeServerID, child}, {"mcp-server", "resource", "get", fakeServerID, child},
	} {
		r := runOnFake(t, append(args, "-o", "json")...)
		if r.code != 0 || !json.Valid([]byte(r.out)) || len(r.fake.MutatingRequests()) != 0 {
			t.Fatalf("%v: exit %d, out %.200q", args, r.code, r.out)
		}
	}

	prompt := wp3FakeFile(t, "prompt.json", `{"name":"dr-fake-prompt","description":"p"}`)
	res := wp3FakeFile(t, "res.json", `{"uri":"file:///dr-fake","name":"dr-fake-res"}`)
	upd := wp3FakeFile(t, "upd.json", `{"description":"Echo 2"}`)
	entry := wp3FakeFile(t, "entry.json", `{"kind":"mcp-server","version":1,"entityId":"mcp-server.dr-fake",`+
		`"definition":{"serverInfo":{"name":"dr-fake","version":"1"}},"extensions":{"endpoint":"https://mcp.example.com/mcp","transport":"sse"},"tools":[],"prompts":[],"resources":[]}`)
	// An entry that names the recorded servers' entityId: the scrubbed
	// recording gives all three the same entityId, so the CLI cannot tell
	// which one AIM would replace and refuses (exit 6, SEC-WP3C1-01); the
	// confirmed replacement is covered by TestImportEntryReplacementIsDangerous
	// and live by M3b (mcp_s4_test.go).
	replace := wp3FakeFile(t, "replace.json", `{"kind":"mcp-server","version":1,"entityId":"str-556eb4",`+
		`"definition":{"serverInfo":{"name":"dr-fake","version":"2"}},"extensions":{"endpoint":"https://mcp.example.com/mcp","transport":"sse"},"tools":[],"prompts":[],"resources":[]}`)

	cases := []struct {
		args    []string
		confirm bool
		codes   []int // allowed exits (6: the stateless read-back)
		want    string
	}{
		{[]string{"mcp-server", "prompt", "add", fakeServerID, "-f", prompt}, false, []int{0}, "POST /catalog/mcp-servers/" + fakeServerID + "/prompts"},
		{[]string{"mcp-server", "prompt", "update", fakeServerID, child, "-f", upd}, false, []int{6}, "PUT /catalog/mcp-servers/" + fakeServerID + "/prompts/" + child},
		{[]string{"mcp-server", "prompt", "delete", fakeServerID, child}, true, []int{6}, "DELETE /catalog/mcp-servers/" + fakeServerID + "/prompts/" + child},
		{[]string{"mcp-server", "resource", "add", fakeServerID, "-f", res}, false, []int{0}, "POST /catalog/mcp-servers/" + fakeServerID + "/resources"},
		{[]string{"mcp-server", "resource", "update", fakeServerID, child, "-f", upd}, false, []int{6}, "PUT /catalog/mcp-servers/" + fakeServerID + "/resources/" + child},
		{[]string{"mcp-server", "resource", "delete", fakeServerID, child}, true, []int{6}, "DELETE /catalog/mcp-servers/" + fakeServerID + "/resources/" + child},
		{[]string{"mcp-server", "import-entry", "-f", entry}, false, []int{0}, "POST /catalog/mcp-servers/_import"},
		{[]string{"mcp-server", "test-connection", "--server", fakeServerID}, false, []int{0}, "POST /imports/mcp-server/_test-connection"},
		{[]string{"mcp-studio", "create", "--name", "dr-fake-studio", "--context-path", "/dr-fake-studio", "--tool", tool}, false, []int{6}, "POST /mcp-studios"},
		{[]string{"mcp-studio", "compose", studio, "--remove", tool}, false, []int{6}, "PUT /mcp-studios/" + studio + "/specification"},
	}

	for _, c := range cases {
		t.Run(strings.Join(c.args[:3], " "), func(t *testing.T) {
			var r fakeRun
			if c.confirm {
				r = confirmOnFake(t, c.args...)
			} else {
				r = runOnFake(t, c.args...)
			}

			found := false
			method, path, _ := strings.Cut(c.want, " ")

			for _, m := range r.fake.MutatingRequests() {
				found = found || (m.Method == method && strings.HasSuffix(m.Path, path))
			}

			if !containsInt(c.codes, r.code) || !found {
				t.Fatalf("%v: exit %d (want %v), %q sent %t: %v", c.args, r.code, c.codes, c.want, found, r.fake.MutatingRequests())
			}
		})
	}

	// D leaves without a token: exit 2 and no write.
	for _, args := range [][]string{
		{"mcp-server", "prompt", "delete", fakeServerID, child}, {"mcp-server", "resource", "delete", fakeServerID, child},
	} {
		if r := runOnFake(t, args...); r.code != 2 || len(r.fake.MutatingRequests()) != 0 {
			t.Fatalf("%v without a token: exit %d, mutating %v", args, r.code, r.fake.MutatingRequests())
		}
	}

	// An entry that matches more than one server: exit 6 before any write,
	// the dry run too.
	for _, extra := range [][]string{nil, {"--dry-run"}} {
		args := append([]string{"mcp-server", "import-entry", "-f", replace}, extra...)
		if r := runOnFake(t, args...); r.code != 6 || len(r.fake.MutatingRequests()) != 0 {
			t.Fatalf("%v: exit %d, mutating %v", args, r.code, r.fake.MutatingRequests())
		}
	}

	// A tool the catalog does not hold: exit 2 before any write.
	if r := runOnFake(t, "mcp-studio", "create", "--name", "dr-fake-studio", "--context-path", "/dr-fake-studio", "--tool", "3f2a1c4e-0000-4000-8000-00000000abcd"); r.code != 2 || len(r.fake.MutatingRequests()) != 0 {
		t.Fatalf("create with an unknown tool: exit %d, mutating %v", r.code, r.fake.MutatingRequests())
	}
}

// TestWP3R2S4CreateRefusalsAgainstGammafake (round 2 session 4): an unknown
// prompt or resource, a tool given as a prompt and a filter without FGA are
// exit 2 before any write, over HTTP.
func TestWP3R2S4CreateRefusalsAgainstGammafake(t *testing.T) {
	known := "4c1d2e3f-0000-4000-8000-000000000011"
	base := []string{"mcp-studio", "create", "--name", "dr-fake-studio", "--context-path", "/dr-fake-studio", "--tool", known}

	for _, extra := range [][]string{
		{"--prompt", "3f2a1c4e-0000-4000-8000-00000000abcd"}, {"--resource", "3f2a1c4e-0000-4000-8000-00000000abcd"},
		{"--prompt", known}, {"--filter-tools-list"},
	} {
		if r := runOnFake(t, append(append([]string{}, base...), extra...)...); r.code != 2 || len(r.fake.MutatingRequests()) != 0 {
			t.Fatalf("create %v: exit %d, mutating %v", extra, r.code, r.fake.MutatingRequests())
		}
	}
}

// TestWP3S5LeavesAgainstGammafake (completion r1s5): the reads, and the
// confirmed writes of the session's leaves, end to end over HTTP.
func TestWP3S5LeavesAgainstGammafake(t *testing.T) {
	const (
		studio = "189177bd-018d-5e43-9b71-cf25e35af662"
		server = "7b2f0c1d-0000-4000-8000-000000000013"
		wf     = "3c9e0d1a-0000-4000-8000-000000000001"
	)

	for _, args := range [][]string{
		{"workflow-tool", "list", "--all"}, {"workflow-tool", "get", wf},
		{"workflow-tool", "validate", "-f", wp3FakeFile(t, "v.yaml", "arazzo: 1.1.0\n")},
	} {
		r := runOnFake(t, append(args, "-o", "json")...)
		if r.code != 0 || !json.Valid([]byte(r.out)) {
			t.Fatalf("%v: exit %d, out %.200q", args, r.code, r.out)
		}

		// validate is a POST read (stores nothing, SB-WF-1).
		for _, m := range r.fake.MutatingRequests() {
			if !strings.HasSuffix(m.Path, "/workflow-tools/validate") {
				t.Fatalf("%v sent %s %s", args, m.Method, m.Path)
			}
		}
	}

	// The fake's recorded studio stores elicitation-oauth with these
	// non-secret values; the file re-sends them with a new client secret.
	auth := wp3FakeFile(t, "auth.json", `{"type":"elicitation-oauth","authorizeUrl":"str-12f6a4","tokenUrl":"str-097aa9",`+
		`"clientId":"str-918933","clientSecret":"dr-fake-client-secret-0123456789","scopes":[]}`)
	az := wp3FakeFile(t, "wf.yaml", "arazzo: 1.1.0\ninfo:\n  title: fresh\n")
	patch := wp3FakeFile(t, "patch.json", `{"description":"Onboard an engineer, v2"}`)

	cases := []struct {
		args    []string
		confirm bool
		codes   []int // allowed exits (6: the stateless read-back)
		want    string
	}{
		{[]string{"mcp-studio", "set-upstream-auth", studio, "--server", server, "-f", auth, "--no-deploy"}, true, []int{0}, "PUT /mcp-studios/" + studio + "/specification"},
		{[]string{"workflow-tool", "create", "--name", "fresh", "--arazzo-file", az}, false, []int{6}, "POST /workflow-tools"},
		{[]string{"workflow-tool", "update", wf, "-f", patch}, false, []int{6}, "PUT /workflow-tools/" + wf},
		{[]string{"workflow-tool", "publish", wf}, false, []int{0}, "POST /workflow-tools/" + wf + "/publish"},
		{[]string{"workflow-tool", "delete", wf}, true, []int{6}, "DELETE /workflow-tools/" + wf},
	}

	for _, c := range cases {
		t.Run(strings.Join(c.args[:2], " "), func(t *testing.T) {
			var r fakeRun
			if c.confirm {
				r = confirmOnFake(t, c.args...)
			} else {
				r = runOnFake(t, c.args...)
			}

			found := false
			method, path, _ := strings.Cut(c.want, " ")

			for _, m := range r.fake.MutatingRequests() {
				found = found || (m.Method == method && strings.HasSuffix(m.Path, path))
			}

			if !containsInt(c.codes, r.code) || !found {
				t.Fatalf("%v: exit %d (want %v), %q sent %t: %v", c.args, r.code, c.codes, c.want, found, r.fake.MutatingRequests())
			}

			if strings.Contains(r.out, "dr-fake-client-secret") {
				t.Fatal("the new secret reached stdout")
			}
		})
	}

	// D leaves without a token, refusals before any write: exit 2 or 6, no
	// write.
	for _, tc := range []struct {
		args []string
		code int
	}{
		{[]string{"mcp-studio", "set-upstream-auth", studio, "--server", server, "-f", auth}, 2},
		{[]string{"workflow-tool", "delete", wf}, 2},
		{[]string{"mcp-studio", "set-upstream-auth", studio, "--server", server, "-f", wp3FakeFile(t, "b.json", `{"type":"bearer"}`), "--dry-run"}, 2},
		{[]string{"workflow-tool", "create", "--name", "Onboard", "--arazzo-file", az}, 6},
		{[]string{"workflow-tool", "update", wf, "-f", wp3FakeFile(t, "s.json", `{"status":"ACTIVE"}`)}, 2},
		{[]string{"workflow-tool", "get", "not-a-uuid"}, 2},
	} {
		if r := runOnFake(t, tc.args...); r.code != tc.code || len(r.fake.MutatingRequests()) != 0 {
			t.Fatalf("%v: exit %d (want %d), mutating %v", tc.args, r.code, tc.code, r.fake.MutatingRequests())
		}
	}
}

// TestWP3R2LeavesAgainstGammafake (completion r2s1): the new
// filter-tools-list leaves and the FGA plan notes over HTTP. The recorded
// studio has FGA and the filter on: enable is unchanged, the confirmed
// disable sends the PUT (the stateless read-back then still shows the
// filter: exit 6), and the FGA disable plan says the filter goes too.
func TestWP3R2LeavesAgainstGammafake(t *testing.T) {
	const studioID = "189177bd-018d-5e43-9b71-cf25e35af662"

	if r := runOnFake(t, "mcp-proxy", "filter-tools-list", "enable", studioID, "-o", "json"); r.code != 0 || len(r.fake.MutatingRequests()) != 0 || !strings.Contains(r.out, "unchanged") {
		t.Fatalf("enable of an enabled filter: exit %d, mutating %v", r.code, r.fake.MutatingRequests())
	}

	r := confirmOnFake(t, "mcp-proxy", "filter-tools-list", "disable", studioID, "-o", "json")
	if r.code != 6 || len(r.fake.MutatingRequests()) == 0 || !strings.HasSuffix(r.fake.MutatingRequests()[0].Path, "/mcp-studios/"+studioID+"/fga") {
		t.Fatalf("confirmed disable: exit %d, mutating %v", r.code, r.fake.MutatingRequests())
	}

	if r := runOnFake(t, "mcp-proxy", "fga", "disable", studioID, "--dry-run", "-o", "json"); r.code != 0 || !strings.Contains(r.out, "tools/list filter is turned off too") {
		t.Fatalf("fga disable dry run: exit %d, out %.300s", r.code, r.out)
	}
}
