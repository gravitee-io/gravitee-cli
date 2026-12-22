// Copyright (C) 2015 The Gravitee team (http://gravitee.io)
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package agent_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai"
	kt "gravitee.io/gctl/cmd/ai/agent/leafkit/leafkittest"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// agentExampleGroups are the agent groups whose examples this file runs
// (the catalog examples run in cmd/ai/catalog).
var agentExampleGroups = []string{"agent", "a2a-proxy"}

// examplePlaceholders are the fixture ids of gammafake an example names.
var examplePlaceholders = map[string]string{
	"<id>": "9a1c7e52-0000-4000-8000-000000000001", "<agentId>": "9a1c7e52-0000-4000-8000-000000000001",
	"<apiId>": "9a1c7e52-0000-4000-8000-000000000003", "<sourceId>": "9a1c7e52-0000-4000-8000-0000000000aa",
	"<providerId>": "idp-1", "<clientId>": "client-1", "<identityId>": "am-1",
}

// exampleInputs are the files the examples read, written into the working
// directory of each example (an output file such as ./agent.secret is not).
var exampleInputs = map[string]string{
	"agent.yaml":       "sourceId: 9a1c7e52-0000-4000-8000-0000000000aa\ndefinition:\n  name: billing-agent\n",
	"patch.yaml":       "definition:\n  description: v2\n",
	"card.json":        `{"name":"fake","description":"synthetic","version":"1.0.0","url":"https://agents.example.com/a","preferredTransport":"JSONRPC"}`,
	"am-identity.yaml": "agentType: AUTONOMOUS\n",
	"connection.yaml":  "targetUrl: str-d019c7\nupstreamAuth:\n  type: bearer\n  token: synthetic-not-a-secret\n",
	"a2a-export.json":  `{"api":{"name":"fake","type":"A2A_PROXY"},"plans":[],"export":{"source":"gamma"}}`,
	"flows.json":       `{"flows":[{"name":"headers","request":[{"name":"h","policy":"transform-headers","configuration":{"scope":"REQUEST"}}]}]}`,
	"analytics.json":   `{"enabled":true,"tracing":{"enabled":true,"verbose":false}}`,
}

// frontTheAgent creates an A2A proxy for the fixture agent: the kill switch
// then reaches it (canStop).
var frontTheAgent = []string{"a2a-proxy", "create", "--name", "front", "--context-path", "/front", "--agent", examplePlaceholders["<id>"]}

// nonPersisting are the POSTs a dry run may send: they store nothing (the
// path check of create/duplicate, the import preview).
var nonPersisting = []string{"/_verify/paths", "/_import/preview"}

// exampleSetup brings the fake into the state an example of a leaf is about:
// a confirmed example must change something, not report "unchanged".
var exampleSetup = map[string][][]string{
	"agent unpublish":       {{"agent", "publish", examplePlaceholders["<id>"]}},
	"agent stop":            {frontTheAgent},
	"agent start":           {frontTheAgent, {"agent", "stop", examplePlaceholders["<id>"], "--confirm"}},
	"agent identity unlink": {{"agent", "identity", "link", examplePlaceholders["<id>"], "--provider", "idp-1", "--client-id", "client-1"}},
	"agent card remove":     {{"agent", "card", "set", examplePlaceholders["<id>"], "-f", "card.json"}},
}

// TestAgentExamplesRunAgainstTheFake is gate G7 for the agent and a2a-proxy
// groups: every leaf has a runnable example, every W/D leaf has a --dry-run
// and a --confirm <token> example, and each example runs over a real HTTP
// client against a fresh gammafake: reads and confirmed runs exit 0, a dry run
// exits 0 with no mutating request and prints a confirm token, and a
// "--confirm <token>" example runs with the token of its own dry run.
func TestAgentExamplesRunAgainstTheFake(t *testing.T) {
	tree := ai.NewAICmd(&factory.Factory{})

	for _, leaf := range cmdmeta.Leaves(tree) {
		path := strings.TrimPrefix(cmdmeta.RelPath(leaf), "ai ")
		if !inGroups(path) {
			continue
		}

		lines := runnableExamples(leaf.Example)
		if len(lines) == 0 {
			t.Errorf("%s has no runnable example", path)

			continue
		}

		if cmdmeta.Tier(leaf) != cmdmeta.TierRead && (!anyHas(lines, "--dry-run") || !anyHas(lines, "--confirm <token>")) {
			t.Errorf("%s (%s) needs a --dry-run and a --confirm <token> example", path, cmdmeta.Tier(leaf))
		}

		for _, line := range lines {
			t.Run(line, func(t *testing.T) { runExample(t, path, cmdmeta.Tier(leaf), line) })
		}
	}
}

func runExample(t *testing.T, path, tier, line string) {
	t.Helper()

	dir := t.TempDir()
	for name, content := range exampleInputs {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	t.Chdir(dir)

	srv := gammafake.New(t)
	c := client.NewHTTPClient(client.HTTPClientConfig{BaseURL: srv.URL, Token: gammafake.DefaultToken, Version: "test", Hardened: true})

	for _, setup := range exampleSetup[path] {
		if n := len(setup); setup[n-1] == "--confirm" {
			plan := append([]string{}, setup[:n-1]...)
			setup = append(append([]string{}, setup...), kt.TokenClient(t, c, kt.Opts{}, plan...))
		}

		if res := kt.RunClient(t, c, kt.Opts{}, setup...); res.Err != nil {
			t.Fatalf("setup %v: exit %d: %v", setup, res.Code, res.Err)
		}
	}

	args, confirm := exampleArgs(t, line)
	if confirm {
		args = append(args, "--confirm", kt.TokenClient(t, c, kt.Opts{}, args...))
	}

	before := len(srv.MutatingRequests())
	res := kt.RunClient(t, c, kt.Opts{}, args...)

	if res.Err != nil {
		t.Fatalf("exit %d: %v\n%s", res.Code, res.Err, res.Stderr)
	}

	switch {
	case containsArg(args, "--dry-run"):
		var plan struct {
			ConfirmToken string           `json:"confirmToken"`
			Items        []map[string]any `json:"items"`
		}

		for _, r := range srv.MutatingRequests()[before:] {
			if !hasSuffix(r.Path, nonPersisting) {
				t.Fatalf("the dry run sent %s", r)
			}
		}

		if err := json.Unmarshal([]byte(res.Out), &plan); err != nil || plan.ConfirmToken == "" || len(plan.Items) == 0 {
			t.Fatalf("the dry run printed no plan with a token (give it a setup): %s", res.Out)
		}
	case confirm || (tier == cmdmeta.TierWrite && !containsArg(args, "--dry-run")):
		if strings.Contains(res.Out, `"unchanged"`) {
			t.Fatalf("a confirmed example changed nothing (give it a setup): %s", res.Out)
		}
	}
}

// exampleArgs splits an example like a shell (double quotes group words),
// drops "gctl ai", puts the fixture ids in and reports a "--confirm <token>".
func exampleArgs(t *testing.T, line string) ([]string, bool) {
	t.Helper()

	words := shellWords(line)

	var (
		args    []string
		confirm bool
	)

	for i := 2; i < len(words); i++ {
		w := words[i]

		switch {
		case w == "--confirm" && i+1 < len(words) && words[i+1] == "<token>":
			confirm = true
			i++
		case examplePlaceholders[w] != "":
			args = append(args, examplePlaceholders[w])
		case strings.HasPrefix(w, "<"):
			t.Fatalf("example %q: unknown placeholder %s", line, w)
		default:
			args = append(args, w)
		}
	}

	return args, confirm
}

func shellWords(line string) []string {
	var (
		out    []string
		cur    strings.Builder
		quoted bool
		inWord bool
	)

	for _, r := range line {
		switch {
		case r == '"':
			quoted, inWord = !quoted, true
		case r == ' ' && !quoted:
			if inWord {
				out = append(out, cur.String())
				cur.Reset()
			}

			inWord = false
		default:
			cur.WriteRune(r)

			inWord = true
		}
	}

	if inWord {
		out = append(out, cur.String())
	}

	return out
}

// runnableExamples are the example lines that start with "gctl ai" (a line
// that pipes stdin into gctl documents the stdin form only).
func runnableExamples(example string) []string {
	var out []string

	for _, l := range strings.Split(example, "\n") {
		if l = strings.TrimSpace(l); strings.HasPrefix(l, "gctl ai ") {
			out = append(out, l)
		}
	}

	return out
}

func inGroups(path string) bool {
	for _, g := range agentExampleGroups {
		if strings.HasPrefix(path, g+" ") {
			return true
		}
	}

	return false
}

func anyHas(lines []string, s string) bool {
	for _, l := range lines {
		if strings.Contains(l, s) {
			return true
		}
	}

	return false
}

func containsArg(args []string, v string) bool {
	for _, a := range args {
		if a == v {
			return true
		}
	}

	return false
}

func hasSuffix(path string, suffixes []string) bool {
	for _, s := range suffixes {
		if strings.HasSuffix(path, s) {
			return true
		}
	}

	return false
}
