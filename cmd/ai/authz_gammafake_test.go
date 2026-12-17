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
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// authzFakeLeaves are the authz leaves whose examples run against gammafake
// over HTTP (the other authz leaves are driven by
// the package tests and the agent-UX suite).
var authzFakeLeaves = []string{
	"ai authz policy get", "ai authz policy list", "ai authz policy update", "ai authz policy disable",
	"ai authz policy validate", "ai authz principals sync", "ai authz principals sync-status",
	"ai authz schema base get", "ai authz schema create", "ai authz schema get", "ai authz schema list",
	"ai authz schema validate",
	"ai authz schema base set", "ai authz schema base delete", "ai authz schema update", "ai authz schema delete",
	"ai authz schema impact", "ai authz schema delete-impact", "ai authz scim connection get",
	"ai authz scim connection capabilities", "ai authz scim connection limits", "ai authz scim connection create",
	"ai authz scim connection delete", "ai authz scim connection discover",
	"ai authz scim connection list", "ai authz scim connection test", "ai authz scim connection update",
	"ai authz scim sync status", "ai authz scim sync start", "ai authz scim sync cancel", "ai authz scim sync purge",
	"ai authz scim run list", "ai authz scim run get",
	"ai authz check", "ai authz lint", "ai authz entity add", "ai authz entity bulk delete",
	"ai authz entity bulk set-active", "ai authz entity bulk upsert", "ai authz entity delete", "ai authz entity facets",
	"ai authz entity get", "ai authz entity import", "ai authz entity list", "ai authz entity update",
	"ai authz pdp create", "ai authz pdp delete", "ai authz pdp endpoint add", "ai authz pdp endpoint list",
	"ai authz pdp endpoint remove", "ai authz pdp get", "ai authz pdp list", "ai authz pdp set-strict",
	"ai authz pdp sharding-tags", "ai authz policy create", "ai authz policy delete", "ai authz policy deploy",
}

// authzFakeSetup puts the fake in the state a leaf's examples need: its SCIM
// connection is disabled with a finished run, so sync start gets an
// enabled connection and sync cancel a running sync it can stop (a more
// literal route wins in gammafake).
var authzFakeSetup = map[string]func(*gammafake.Server){
	"ai authz scim sync start": func(s *gammafake.Server) {
		s.Handle(http.MethodGet, authzFakeAuthz+"/scim/connections/"+authzFakeConn, gammafake.JSON(`{"id":"`+authzFakeConn+`","name":"fake-dir",`+
			`"slug":"fake-dir","source":"scim.fake-dir","baseUrl":"https://directory.example.com/scim","authType":"BEARER","enabled":true,"scope":"BOTH"}`))
	},
	"ai authz scim sync cancel": func(s *gammafake.Server) {
		running := func(cancel string) string {
			return `{"id":"` + authzFakeRun + `","connectionId":"` + authzFakeConn + `","kind":"SYNC","status":"RUNNING","cancelRequested":` + cancel + `}`
		}

		s.Handle(http.MethodGet, authzFakeAuthz+"/scim/syncs/"+authzFakeConn, gammafake.JSON(running("false")))
		s.Handle(http.MethodDelete, authzFakeAuthz+"/scim/syncs/"+authzFakeConn, func(*http.Request) gammafake.Response {
			return gammafake.Response{Status: http.StatusAccepted, Body: []byte(running("true"))}
		})
		s.Handle(http.MethodGet, authzFakeAuthz+"/scim/syncs/runs/"+authzFakeRun, gammafake.JSON(running("true")))
	},
}

func init() {
	// entity add creates: the examples' entities are not in the fake until
	// it has seen a POST /entities (then the read-back finds one).
	authzFakeSetup["ai authz entity add"] = func(s *gammafake.Server) {
		for _, id := range []string{"github.list_issues", "github.search"} {
			s.Handle(http.MethodGet, authzFakeAuthz+"/entities/"+id, func(*http.Request) gammafake.Response {
				for _, r := range s.MutatingRequests() {
					if r.Method == http.MethodPost && strings.HasSuffix(r.Path, "/entities") {
						return gammafake.Response{Status: http.StatusOK, Body: []byte(`{"entityId":"` + id + `","entityType":"MCPTool",` +
							`"kind":"RESOURCE","attributes":{},"parents":[],"targets":[],"active":true}`)}
					}
				}

				return gammafake.Response{Status: http.StatusNotFound, Body: []byte(`{"message":"not found"}`)}
			})
		}
	}
	// endpoint remove: the example's endpoint is bound to the example's PDP.
	authzFakeSetup["ai authz pdp endpoint remove"] = func(s *gammafake.Server) {
		s.Handle(http.MethodGet, authzFakeAuthz+"/pdps/870ceb01-a3be-4402-8a30-9f342083f6c1/endpoints",
			gammafake.JSON(`[{"id":"bd3589e4-3afa-48f6-b589-e43afaf8f693","name":"team","path":"/team-decisions/"}]`))
	}
}

// The fake's SCIM connection and run (internal/testutil/gammafake/routes_authz.go).
const (
	authzFakeAuthz = "/gamma/organizations/{org}/environments/{env}/modules/authz"
	authzFakeConn  = "1129e3dd-8555-4fb9-a892-0944de21ac43"
	authzFakeRun   = "5d1c2a8e-1b2c-4d3e-8f90-123456789abc"
)

// TestAuthzExamplesRunAgainstTheFake runs every example of those leaves
// against gammafake (recorded 4.14.3 shapes) with the example's files
// replaced by testdata: reads exit 0; --dry-run examples exit 0 with no
// write (non-persisting validate/impact previews aside); a --confirm
// <token> example takes the token from its own dry run and exits 0, or 6
// when the stateless fake cannot show the written state. A W example that
// escalates to D on the fake's state exits 2 with no write, then runs with
// the token of its dry run.
func TestAuthzExamplesRunAgainstTheFake(t *testing.T) {
	rw, _ := trees()
	files := authzExampleFiles(t)
	seen := 0

	for _, leaf := range cmdmeta.Leaves(rw) {
		path := cmdmeta.RelPath(leaf)
		if !contains(authzFakeLeaves, path) {
			continue
		}

		seen++

		examples := exampleLines(leaf.Example)
		if len(examples) == 0 {
			t.Errorf("%s has no example", path)
		}

		for _, ex := range examples {
			t.Run(ex, func(t *testing.T) {
				args := authzExampleArgs(ex, files)
				fake := gammafake.New(t)
				if setup := authzFakeSetup[path]; setup != nil {
					setup(fake)
				}

				if i := indexOf(args, "--confirm"); i >= 0 && i+1 < len(args) {
					args[i+1] = authzDryRunToken(t, fake, append(append([]string{}, args[:i]...), args[i+2:]...))
				}

				before := len(fake.MutatingRequests())
				code, err := authzRun(t, fake, args)
				writes := authzWrites(fake.MutatingRequests()[before:])

				if code == 2 && cmdmeta.MaxTierOf(leaf) == cmdmeta.TierDangerous && !contains(args, "--dry-run") && len(writes) == 0 {
					// A W->D escalation (here: the fake's policy is DEPLOYED)
					// is refused without a token; the agent path then works.
					tok := authzDryRunToken(t, fake, args)
					code, err = authzRun(t, fake, append(args, "--confirm", tok))
				}

				switch {
				case cmdmeta.Tier(leaf) == cmdmeta.TierRead && code != 0:
					t.Fatalf("read example exit %d: %v", code, err)
				case contains(args, "--dry-run") && (code != 0 || len(writes) != 0):
					t.Fatalf("dry-run example exit %d, writes %v: %v", code, writes, err)
				case code != 0 && code != 6:
					t.Fatalf("example exit %d: %v", code, err)
				}
			})
		}
	}

	if seen != len(authzFakeLeaves) {
		t.Fatalf("found %d of %d leaves", seen, len(authzFakeLeaves))
	}
}

// authzExampleFiles maps each file name the examples use to a test file.
func authzExampleFiles(t *testing.T) map[string]string {
	t.Helper()

	dir := t.TempDir()
	schemaJSON := filepath.Join(dir, "schema.json")
	body, _ := json.Marshal(map[string]any{"name": "team-schema", "schema": "entity Thing;", "targets": []string{"team-pdp"}})

	if err := os.WriteFile(schemaJSON, body, 0o600); err != nil {
		t.Fatal(err)
	}

	// A connection the fake does not hold yet (its own is "fake-dir"); the
	// token is synthetic.
	conn := filepath.Join(dir, "connection.json")
	body, _ = json.Marshal(map[string]any{
		"name": "corp-dir", "slug": "corp-dir", "baseUrl": "https://directory.example.com/scim/v2", "authType": "BEARER",
		"enabled": false, "token": "synthetic-scim-token-for-the-fake",
	})

	if err := os.WriteFile(conn, body, 0o600); err != nil {
		t.Fatal(err)
	}

	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}

		return p
	}

	return map[string]string{
		"requests.json": write("requests.json", `[{"principal":"User::\"u1\"","action":"Action::\"github.list_issues\"",`+
			`"resource":"MCPTool::\"github.list_issues\""}]`),
		"entity.json":   write("entity.json", `{"entityId":"github.search","entityType":"MCPTool","kind":"RESOURCE"}`),
		"ids.json":      write("ids.json", `["a","b"]`),
		"entities.json": write("entities.json", `[{"entityId":"a","entityType":"MCPTool","kind":"RESOURCE"}]`),
		"policy.json": write("policy.json", `{"name":"deny-nobody","policyType":"MCP","targets":["default"],`+
			`"policyText":"forbid(principal, action, resource) when { false };"}`),
		"policy.gapl":     filepath.Join("testdata", "authz", "harmless.gapl"),
		"schema.txt":      filepath.Join("testdata", "authz", "schema.txt"),
		"schema.json":     schemaJSON,
		"connection.json": conn,
	}
}

// authzExampleArgs drops "gctl ai " and anything after a pipe, and points
// file names at test files.
func authzExampleArgs(ex string, files map[string]string) []string {
	ex, _, _ = strings.Cut(ex, " | ")
	args := shellFields(strings.TrimPrefix(ex, "gctl ai "))

	for i, a := range args {
		if p, ok := files[a]; ok {
			args[i] = p
		}
	}

	return args
}

// shellFields splits like a shell for the examples: blanks separate words
// and single quotes keep a word whole (GAPL entity references).
func shellFields(s string) []string {
	var (
		out    []string
		word   strings.Builder
		quoted bool
		inWord bool
	)

	for _, r := range s {
		switch {
		case r == '\'':
			quoted, inWord = !quoted, true
		case r == ' ' && !quoted:
			if inWord {
				out = append(out, word.String())
				word.Reset()
			}

			inWord = false
		default:
			word.WriteRune(r)

			inWord = true
		}
	}

	if inWord {
		out = append(out, word.String())
	}

	return out
}

func authzRun(t *testing.T, fake *gammafake.Server, args []string) (int, error) {
	t.Helper()

	f := newFactory(client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken}), false)
	if err := runLeaf(t, f, false, args...); err != nil {
		return clierr.Classify(err).ExitCode(), err
	}

	return 0, nil
}

// authzDryRunToken runs args with --dry-run -o json and returns the token.
func authzDryRunToken(t *testing.T, fake *gammafake.Server, args []string) string {
	t.Helper()

	f := newFactory(client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken}), false)
	out := &bytes.Buffer{}
	f.IOStreams.Out = out

	if err := runLeaf(t, f, false, append(args, "--dry-run", "-o", "json")...); err != nil {
		t.Fatalf("dry run for the token: %v", err)
	}

	var plan struct {
		ConfirmToken string `json:"confirmToken"`
	}

	if err := json.Unmarshal(out.Bytes(), &plan); err != nil || !strings.HasPrefix(plan.ConfirmToken, "gct1.") {
		t.Fatalf("no confirm token in the dry run (%v)", err)
	}

	return plan.ConfirmToken
}

// authzWrites drops the non-persisting POSTs a plan or a read may make: the
// validate/impact previews and the first POST to entities/_import (the
// import preview; the confirmed import is a second POST, with the plan hash).
func authzWrites(reqs []gammafake.Request) []string {
	var out []string

	importPreview := true

	for _, r := range reqs {
		if strings.HasSuffix(r.Path, "/validate") || strings.HasSuffix(r.Path, "/schemas/impact") {
			continue
		}

		if strings.HasSuffix(r.Path, "/entities/_import") && importPreview {
			importPreview = false

			continue
		}

		out = append(out, r.Method+" "+r.Path)
	}

	return out
}

func indexOf(list []string, v string) int {
	for i, s := range list {
		if s == v {
			return i
		}
	}

	return -1
}

// The authz leaves whose confirmed write the live suite never sends carry
// verified-on unit-only: the principal sync, which re-imports every principal
// of the organization (environment-wide; it needs a reachable AM,
// which the scratch stack has not). The base schema singleton was proved on
// the drift-check scratch stack. No other authz leaf is unit-only.
func TestAuthzUnitOnlyLeaves(t *testing.T) {
	rw, _ := trees()
	want := []string{"ai authz principals sync"}

	var got []string

	for _, leaf := range cmdmeta.Leaves(rw) {
		path := cmdmeta.RelPath(leaf)
		if strings.HasPrefix(path, "ai authz ") && leaf.Annotations[cmdmeta.KeyVerifiedOn] == "unit-only" {
			got = append(got, path)
		}
	}

	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("unit-only authz leaves = %v, want %v", got, want)
	}
}
