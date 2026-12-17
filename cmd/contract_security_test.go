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

package cmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/testutil"
)

// TestContextTokenEchoIsScrubbed (SEC-03, review F1): a server that echoes
// the bearer token back in an error body, plain, JSON-escaped or URL-encoded,
// never gets it printed, in any output format.
func TestContextTokenEchoIsScrubbed(t *testing.T) {
	isolate(t)

	const token = "FAKEtok-0123456789abcdef/XYZ" // synthetic

	jsonEscaped, _ := json.Marshal(token)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		msg := "got " + got + " / " + string(jsonEscaped[1:len(jsonEscaped)-1]) + " / https://example.com/?t=" + url.QueryEscape(got)
		body, _ := json.Marshal(map[string]any{"http_status": 400, "message": msg})

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	t.Setenv("GCTL_APIM_URL", srv.URL)
	t.Setenv("GCTL_APIM_TOKEN", token)

	for _, format := range []string{"json", "yaml", "table"} {
		r := runArgs(t, false, "ai", "version", "-o", format)
		if r.code != 7 {
			t.Fatalf("-o %s: exit = %d, want 7 (server 400); stderr=%s", format, r.code, r.stderr)
		}

		for _, form := range []string{token, url.QueryEscape(token), "FAKEtok-0123456789abcdef"} {
			if strings.Contains(r.stdout+r.stderr, form) {
				t.Errorf("-o %s: the context token leaked in form %q", format, form)
			}
		}
	}
}

// TestROHelpOnPrunedLeafIsUsage is 05 RO-7 through the real roots (review
// F2): gctl-ro <path> --help exits 2 for every W/D leaf, with the envelope
// under -o json, while the read leaves and groups still show help.
func TestROHelpOnPrunedLeafIsUsage(t *testing.T) {
	isolate(t)

	rw, _ := newRootCmd("test")
	ai, _, _ := rw.Find([]string{"ai"})

	n := 0

	for _, leaf := range cmdmeta.Leaves(ai) {
		if cmdmeta.MaxTierOf(leaf) == cmdmeta.TierRead && !cmdmeta.IsExcludedFromRO(leaf) {
			continue
		}

		// The parked workspace group (amendments 2026-12-15) is checked
		// below but not counted: it is not part of the shipped tree.
		if !strings.HasPrefix(cmdmeta.RelPath(leaf), "ai workspace ") {
			n++
		}

		path := strings.Fields(cmdmeta.RelPath(leaf))
		for _, help := range []string{"--help", "-h"} {
			r := runArgs(t, true, append(append([]string{"ai"}, path...), help)...)
			if r.code != 2 || strings.Contains(r.stdout, "Usage:") {
				t.Errorf("gctl-ro ai %v %s: exit = %d, want 2 without help; stdout=%q", path, help, r.code, r.stdout)
			}
		}

		r := runArgs(t, true, append(append([]string{"ai"}, path...), "--help", "-o", "json")...)
		if r.code != 2 || !strings.Contains(r.stderr, `"code": "USAGE"`) {
			t.Errorf("gctl-ro ai %v --help -o json: exit = %d, stderr=%s", path, r.code, r.stderr)
		}
	}

	// 247 W/D leaves plus 4 read leaves kept out of gctl-ro (07 §17, P1b-10)
	// at WP0 close was 251; re-measured after the Phase-1b integration
	// (amendments 2026-12-15): the 16 parked workspace leaves are not
	// counted, and the area WPs moved read leaves out of gctl-ro (proxy
	// exports, POST reads). Kept with the tree-size tolerance of cmd/ai.
	const wantPruned = 256 // 243 + the 13 POST reads gctl-ro cannot run (WP8R1-F4)
	if n < wantPruned-5 || n > wantPruned+5 {
		t.Fatalf("found %d leaves pruned from gctl-ro, want %d±5 (07 §17)", n, wantPruned)
	}

	for _, args := range [][]string{{"ai", "frob", "--help"}, {"ai", "authz", "frob", "-h"}} {
		for _, ro := range []bool{false, true} {
			if r := runArgs(t, ro, args...); r.code != 2 {
				t.Errorf("%v (ro=%v): exit = %d, want 2", args, ro, r.code)
			}
		}
	}

	for _, args := range [][]string{{"ai", "--help"}, {"ai", "agent", "--help"}, {"ai", "version", "--help"}} {
		for _, ro := range []bool{false, true} {
			if r := runArgs(t, ro, args...); r.code != 0 || !strings.Contains(r.stdout, "Usage:") {
				t.Errorf("%v (ro=%v): exit = %d, want help with 0", args, ro, r.code)
			}
		}
	}
}

// TestNamedMissingContextIsReported (review F9): a --context that does not
// exist is named in the error, not reported as "no apim context configured".
func TestNamedMissingContextIsReported(t *testing.T) {
	isolate(t)

	r := runArgs(t, false, "ai", "version", "--context", "missing", "-o", "json")
	if r.code != 3 {
		t.Fatalf("exit = %d, want 3; stderr=%s", r.code, r.stderr)
	}

	if !strings.Contains(r.stderr, "context 'missing' not found") || strings.Contains(r.stderr, "no apim context configured") {
		t.Fatalf("the missing context is not named:\n%s", r.stderr)
	}
}

// confirmProbe adds a W or D leaf built like a stub (StubLeaf metadata) but
// wired with the SEC-05 flags and Confirm, the way area WPs will write it.
func confirmProbe(f *factory.Factory, ai *cobra.Command, name, tier string) {
	const path = "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim/catalog/agents/a1"

	var opts aicmd.ConfirmOpts

	leaf := aicmd.StubLeaf(name, "confirm probe", tier, tier)
	aicmd.AddConfirmFlags(leaf, &opts)
	leaf.RunE = func(c *cobra.Command, _ []string) error {
		before, err := f.Client.Get(path)
		if err != nil {
			return err
		}

		plan := aicmd.NewPlan(cmdmeta.RelPath(c), tier, aicmd.TargetOf(f)).Add(aicmd.PlanItem{
			Action: "stop", Method: http.MethodPost, Path: path + "/_stop", ID: "a1", BeforeDigest: aicmd.BeforeDigest(before),
		})

		proceed, err := aicmd.Confirm(f, opts, plan)
		if err != nil || !proceed {
			return err
		}

		_, err = f.Client.Post(path+"/_stop", nil)

		return err
	}

	ai.AddCommand(leaf)
}

type probeResult struct {
	result
	mutating int
}

func runProbe(t *testing.T, state string, args ...string) probeResult {
	t.Helper()

	rec := client.NewRecordingClient(&client.FakeClient{
		GetFunc:  func(string) ([]byte, error) { return []byte(`{"id":"a1","switchState":"` + state + `"}`), nil },
		PostFunc: func(string, any) ([]byte, error) { return []byte(`{}`), nil },
	})

	var stdout, stderr bytes.Buffer

	root, f := newRootCmd("test")
	f.IOStreams = factory.IOStreams{Out: &stdout, Err: &stderr, In: &bytes.Buffer{}}
	f.Resolved = &config.ResolvedContext{Name: "lab", URL: "https://apim.example.com", Token: "tok", Org: "DEFAULT", Env: "DEFAULT"}
	f.Client = rec
	f.InjectedClient = true
	root.SetOut(&stdout)
	root.SetErr(&stderr)

	ai, _, _ := root.Find([]string{"ai"})
	confirmProbe(f, ai, "zz-dangerous-probe", cmdmeta.TierDangerous)
	confirmProbe(f, ai, "zz-write-probe", cmdmeta.TierWrite)

	code := run(root, f, args)

	return probeResult{result{stdout.String(), stderr.String(), code}, len(rec.MutatingCalls())}
}

// TestConfirmationMatrixThroughRoot is acceptance 6 (SEC-05) on a stub-built
// D leaf driven through root routing (review F5).
func TestConfirmationMatrixThroughRoot(t *testing.T) {
	isolate(t)

	d := []string{"ai", "zz-dangerous-probe", "-o", "json"}

	r := runProbe(t, "RUNNING", d...)
	if r.code != 2 || r.mutating != 0 {
		t.Fatalf("no flag: exit %d, %d mutating calls; want 2 and 0", r.code, r.mutating)
	}

	var env struct {
		Error struct {
			Details struct {
				ConfirmToken string `json:"confirmToken"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(r.stderr), &env); err != nil || env.Error.Details.ConfirmToken == "" {
		t.Fatalf("no confirm token in the envelope: %v\n%s", err, r.stderr)
	}

	token := env.Error.Details.ConfirmToken

	if r := runProbe(t, "RUNNING", append(d, "--confirm", token)...); r.code != 0 || r.mutating != 1 {
		t.Errorf("valid token: exit %d, %d mutating calls; want 0 and 1", r.code, r.mutating)
	}

	if r := runProbe(t, "STOPPED", append(d, "--confirm", token)...); r.code != 6 || r.mutating != 0 {
		t.Errorf("plan changed: exit %d, %d mutating calls; want 6 and 0", r.code, r.mutating)
	}

	if r := runProbe(t, "RUNNING", append(d, "--confirm", tamper(token))...); r.code != 6 || r.mutating != 0 {
		t.Errorf("tampered token: exit %d, %d mutating calls; want 6 and 0", r.code, r.mutating)
	}

	if r := runProbe(t, "RUNNING", append(d, "--yes")...); r.code != 2 || r.mutating != 0 {
		t.Errorf("--yes without a TTY: exit %d, %d mutating calls; want 2 and 0", r.code, r.mutating)
	}

	if r := runProbe(t, "RUNNING", append(d, "--dry-run")...); r.code != 0 || r.mutating != 0 || !strings.Contains(r.stdout, "confirmToken") {
		t.Errorf("--dry-run: exit %d, %d mutating calls, stdout %q", r.code, r.mutating, r.stdout)
	}

	w := []string{"ai", "zz-write-probe", "-o", "json"}

	if r := runProbe(t, "RUNNING", w...); r.code != 0 || r.mutating != 1 {
		t.Errorf("write on an unprotected context: exit %d, %d mutating calls; want 0 and 1", r.code, r.mutating)
	}

	t.Setenv("GCTL_PROTECTED", "true")

	if r := runProbe(t, "RUNNING", w...); r.code != 2 || r.mutating != 0 {
		t.Errorf("write on a protected context: exit %d, %d mutating calls; want 2 and 0", r.code, r.mutating)
	}
}

// tamper changes the last hex digit of a token to a guaranteed-different
// digit. Replacing it with a fixed "0" was a no-op one run in 16 (review F4).
func tamper(token string) string {
	flip := byte('0')
	if token[len(token)-1] == '0' {
		flip = '1'
	}

	return token[:len(token)-1] + string(flip)
}

func TestTamperAlwaysChangesTheToken(t *testing.T) {
	for _, digit := range "0123456789abcdef" {
		tok := "gct1.1700000000.012345678901234" + string(digit)
		if tamper(tok) == tok {
			t.Errorf("tamper(%q) did not change the token", tok)
		}
	}
}

// F1 / SR2-01 through root routing: in the default (table) output the
// refusal prints the plan before the hint that carries the token, and
// nothing on stdout. Golden: testdata/confirm-refusal.golden.txt.
func TestConfirmationRefusalTextShowsThePlan(t *testing.T) {
	isolate(t)

	r := runProbe(t, "RUNNING", "ai", "zz-dangerous-probe")
	if r.code != 2 || r.mutating != 0 || r.stdout != "" {
		t.Fatalf("exit %d, %d mutating calls, stdout %q; want 2, 0, empty", r.code, r.mutating, r.stdout)
	}

	plan := strings.Index(r.stderr, "POST /gamma/")
	token := strings.Index(r.stderr, "--confirm gct1.")

	if plan < 0 || token < 0 || plan > token || !strings.Contains(r.stderr, "review the plan above") {
		t.Fatalf("the plan must be shown before the token:\n%s", r.stderr)
	}

	testutil.Golden(t, filepath.Join("testdata", "confirm-refusal.golden.txt"), []byte(r.stderr))
}

// F3 (SEC-03): a 200 response that echoes the context token back, plain,
// JSON-escaped or URL-encoded, never gets it printed on stdout, in any
// format. Only the stdout scrub writer stops it: module versions are not
// under a secret key and the token matches no value pattern.
func TestContextTokenEchoOnSuccessIsScrubbedFromStdout(t *testing.T) {
	isolate(t)

	const token = "FAKEtok-0123456789abcdef/XYZ<&>" // synthetic

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		escaped, _ := json.Marshal(got) // HTML-escaped: < & >

		body, _ := json.Marshal([]map[string]string{
			{"id": "apim", "version": "4.14.3"},
			{"id": "plain", "version": got},
			{"id": "escaped", "version": string(escaped[1 : len(escaped)-1])},
			{"id": "urlenc", "version": url.QueryEscape(got)},
		})

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	t.Setenv("GCTL_APIM_URL", srv.URL)
	t.Setenv("GCTL_APIM_TOKEN", token)

	for _, format := range []string{"json", "yaml", "table"} {
		r := runArgs(t, false, "ai", "version", "-o", format)
		if r.code != 0 || !strings.Contains(r.stdout, "plain") {
			t.Fatalf("-o %s: exit = %d, stdout=%q stderr=%q", format, r.code, r.stdout, r.stderr)
		}

		for _, form := range []string{token, url.QueryEscape(token), "FAKEtok-0123456789abcdef"} {
			if strings.Contains(r.stdout+r.stderr, form) {
				t.Errorf("-o %s: the context token leaked on stdout in form %q", format, form)
			}
		}
	}
}

// F8: "help ai <path>" follows the contract like "ai <path> --help": an
// unknown command, or a W/D leaf pruned from gctl-ro, exits 2; real help
// still exits 0. Other subtrees keep cobra's help command.
func TestHelpCommandOnAIPaths(t *testing.T) {
	isolate(t)

	for _, tc := range []struct {
		args []string
		ro   bool
		want int
	}{
		{[]string{"help", "ai", "frob"}, false, 2},
		{[]string{"help", "ai", "frob"}, true, 2},
		{[]string{"help", "ai", "agent", "stop"}, true, 2},
		{[]string{"help", "ai", "authz", "policy", "delete"}, true, 2},
		{[]string{"help", "ai", "version"}, false, 0},
		{[]string{"help", "ai", "version"}, true, 0},
		{[]string{"help", "ai"}, true, 0},
		{[]string{"help", "apim"}, false, 0},
	} {
		r := runArgs(t, tc.ro, tc.args...)
		if r.code != tc.want {
			t.Errorf("%v (ro=%v): exit = %d, want %d; stdout=%q", tc.args, tc.ro, r.code, tc.want, r.stdout)
		}

		if tc.want == 0 && !strings.Contains(r.stdout, "Usage:") {
			t.Errorf("%v (ro=%v): no help on stdout", tc.args, tc.ro)
		}
	}
}

// F8: with no contexts configured, a missing --context gets an actionable
// hint, not "available contexts: " with an empty list.
func TestMissingContextWithNoContextsHasAHint(t *testing.T) {
	isolate(t)

	r := runArgs(t, false, "ai", "version", "--context", "nope", "-o", "json")
	if r.code != 3 {
		t.Fatalf("exit = %d, want 3; stderr=%s", r.code, r.stderr)
	}

	if strings.Contains(r.stderr, `available contexts: "`) || !strings.Contains(r.stderr, "gctl login apim") {
		t.Fatalf("unhelpful hint:\n%s", r.stderr)
	}
}
