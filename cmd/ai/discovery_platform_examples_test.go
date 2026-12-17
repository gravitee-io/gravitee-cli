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
	"slices"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// w1PlatformToken is a synthetic AM access token fed to --token-stdin.
const w1PlatformToken = "synthetic-am-token-0123456789abcdef" //nolint:gosec // a synthetic test value, never a credential

// TestDiscoveryPlatformExamplesRunAgainstTheFake runs every example of every
// `ai platform` leaf against gammafake over HTTP (4.14.3 shapes). A -f file
// is a temp file holding {baseUrl, amOrganizationId, defaultDomainHrid}, a `< token.txt` redirect becomes the
// synthetic token on stdin, and a --confirm <token> example first runs its
// own --dry-run for the token. Reads exit 0, dry runs exit 0 with no
// mutating request, a confirmed am set sends exactly one PUT, am test exactly
// one POST, and the token never reaches the streams.
func TestDiscoveryPlatformExamplesRunAgainstTheFake(t *testing.T) {
	rw, _ := trees()
	body := filepath.Join(t.TempDir(), "am.json")

	if err := os.WriteFile(body, []byte(`{"baseUrl":"https://am.example.com","amOrganizationId":"DEFAULT","defaultDomainHrid":"agents"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	seen := 0

	for _, leaf := range cmdmeta.Leaves(rw) {
		path := cmdmeta.RelPath(leaf)
		if !strings.HasPrefix(path, "ai platform ") {
			continue
		}

		examples := w1ExampleLines(leaf.Example)
		if len(examples) == 0 {
			t.Errorf("%s has no example", path)

			continue
		}

		for _, ex := range examples {
			seen++

			t.Run(ex, func(t *testing.T) {
				args, stdin := w1PlatformArgs(strings.Fields(strings.TrimPrefix(ex, "gctl ai ")), body)
				fake := gammafake.New(t)
				mk := func() (*factory.Factory, *bytes.Buffer) {
					f := newFactory(client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken}), false)
					if stdin {
						f.IOStreams.In = bytes.NewBufferString(w1PlatformToken)
					}

					out, _ := f.IOStreams.Out.(*bytes.Buffer)

					return f, out
				}

				if i := slices.Index(args, "--confirm"); i >= 0 {
					args[i+1] = w1PlatformConfirmToken(t, mk, slices.Concat(args[:i], args[i+2:]))
				}

				f, out := mk()
				err := runLeaf(t, f, false, args...)
				errOut, _ := f.IOStreams.Err.(*bytes.Buffer)

				if err != nil {
					t.Fatalf("example exit %d: %v", clierr.Classify(err).ExitCode(), err)
				}

				if strings.Contains(out.String()+errOut.String(), w1PlatformToken) {
					t.Fatal("the AM token reached the output")
				}

				w1AssertPlatformMutations(t, path, slices.Contains(args, "--dry-run"), fake.MutatingRequests())
			})
		}
	}

	if seen < 8 {
		t.Fatalf("ran %d platform examples, want at least 8", seen)
	}
}

// Am set against the stateful fake (the platform 4.14.3 save rules): the
// stored connection as the file is unchanged with no PUT; a partial file
// clears the fields it leaves out, reads back clean, and its re-run is
// unchanged; a confirmed token write keeps hasAccessToken true.
func TestDiscoveryPlatformAMSetAgainstTheFake(t *testing.T) {
	fake := gammafake.New(t)
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}

		return p
	}

	run := func(stdin string, args ...string) (map[string]any, []gammafake.Request) {
		t.Helper()

		before := len(fake.MutatingRequests())
		f := newFactory(client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken}), false)
		f.IOStreams.In = bytes.NewBufferString(stdin)
		out, _ := f.IOStreams.Out.(*bytes.Buffer) // the run wraps the stream: keep the buffer

		if err := runLeaf(t, f, false, slices.Concat([]string{"platform", "am"}, args, []string{"-o", "json"})...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}

		var m map[string]any
		if err := json.Unmarshal(out.Bytes(), &m); err != nil {
			t.Fatalf("%v: output %q", args, out.String())
		}

		return m, fake.MutatingRequests()[before:]
	}

	full := write("full.json", `{"baseUrl":"https://am.example.com/","amOrganizationId":"DEFAULT","environmentId":"am-env-1",`+
		`"defaultDomainId":"dom-1","defaultDomainHrid":"agents","gatewayUrl":"https://am-gw.example.com"}`)
	if out, muts := run("", "set", "-f", full); out["status"] != "unchanged" || len(muts) != 0 {
		t.Fatalf("stored connection: %v %v", out, muts)
	}

	partial := write("partial.json", `{"baseUrl":"https://am.example.com","amOrganizationId":"DEFAULT"}`)
	plan, _ := run("", "set", "-f", partial, "--dry-run")
	tok, _ := plan["confirmToken"].(string)

	if out, muts := run("", "set", "-f", partial, "--confirm", tok); out["status"] != "replaced" || len(muts) != 1 {
		t.Fatalf("partial: %v %v", out, muts)
	}

	cfg, _ := run("", "get")
	for _, k := range []string{"environmentId", "defaultDomainId", "defaultDomainHrid", "gatewayUrl"} {
		if cfg[k] != nil {
			t.Fatalf("%s survived a PUT that left it out: %v", k, cfg)
		}
	}

	if out, muts := run("", "set", "-f", partial); out["status"] != "unchanged" || len(muts) != 0 {
		t.Fatalf("re-run: %v %v", out, muts)
	}

	plan, _ = run(w1PlatformToken, "set", "-f", partial, "--token-stdin", "--dry-run")
	tok, _ = plan["confirmToken"].(string)

	if out, muts := run(w1PlatformToken, "set", "-f", partial, "--token-stdin", "--confirm", tok); out["hasAccessToken"] != true || len(muts) != 1 {
		t.Fatalf("token write: %v %v", out, muts)
	}
}

// w1PlatformArgs replaces the -f value with body and drops a `< file`
// redirect, reporting whether the example reads stdin.
func w1PlatformArgs(args []string, body string) ([]string, bool) {
	stdin := false

	if i := slices.Index(args, "<"); i >= 0 {
		args, stdin = args[:i], true
	}

	if i := slices.Index(args, "-f"); i >= 0 && i+1 < len(args) {
		args[i+1] = body
	}

	return args, stdin
}

func w1PlatformConfirmToken(t *testing.T, mk func() (*factory.Factory, *bytes.Buffer), args []string) string {
	t.Helper()

	f, out := mk()
	if err := runLeaf(t, f, false, append(args, "--dry-run")...); err != nil {
		t.Fatalf("%v --dry-run: %v", args, err)
	}

	var plan struct {
		ConfirmToken string `json:"confirmToken"`
	}

	if err := json.Unmarshal(out.Bytes(), &plan); err != nil || plan.ConfirmToken == "" {
		t.Fatalf("%v --dry-run: no confirm token: %v", args, err)
	}

	return plan.ConfirmToken
}

func w1AssertPlatformMutations(t *testing.T, path string, dry bool, muts []gammafake.Request) {
	t.Helper()

	want := ""

	switch {
	case dry:
	case path == "ai platform am set":
		want = "PUT /am/am-config"
	case path == "ai platform am test":
		want = "POST /am/am-config/_test"
	}

	if want == "" {
		if len(muts) != 0 {
			t.Fatalf("mutating requests %v, want none", muts)
		}

		return
	}

	method, suffix, _ := strings.Cut(want, " ")
	if len(muts) != 1 || muts[0].Method != method || !strings.HasSuffix(muts[0].Path, suffix) {
		t.Fatalf("mutating %v, want one %s", muts, want)
	}
}

// The confirmed writes of provider update and trust-domain create against
// gammafake: each sends exactly its one planned mutating request (the
// trust-domain read-back of the stateless replay exits 6).
func TestDiscoveryIdentityFileWritesAgainstTheFake(t *testing.T) {
	dir := t.TempDir()
	change := filepath.Join(dir, "change.json")
	trust := filepath.Join(dir, "trust.json")

	for p, content := range map[string]string{
		change: `{"name":"dr-idp-renamed"}`,
		trust:  `{"name":"dr-td","jwksUrl":"https://spire.example.com/keys"}`,
	} {
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct {
		args           []string
		method, suffix string
		dangerous      bool
	}{
		{[]string{"identity", "provider", "update", "idp-1", "-f", change}, "PUT", "/agent-identity-providers/idp-1", false},
		// Dangerous: confirmed with the token of its dry run.
		{[]string{"identity", "trust-domain", "create", "-f", trust, "--am-env", "e1", "--domain", "d1"}, "POST", "/domains/d1/trust-domains", true},
	}

	for _, tc := range cases {
		fake := gammafake.New(t)
		mk := func() (*factory.Factory, *bytes.Buffer) {
			f := newFactory(client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken}), false)

			out, _ := f.IOStreams.Out.(*bytes.Buffer)

			return f, out
		}

		args := tc.args
		if tc.dangerous {
			args = append(append([]string{}, args...), "--confirm", w1PlatformConfirmToken(t, mk, tc.args))
		}

		f, _ := mk()
		if err := runLeaf(t, f, false, args...); err != nil && clierr.Classify(err).ExitCode() != 6 {
			t.Fatalf("%v: exit %d: %v", tc.args, clierr.Classify(err).ExitCode(), err)
		}

		muts := fake.MutatingRequests()
		if len(muts) != 1 || muts[0].Method != tc.method || !strings.HasSuffix(muts[0].Path, tc.suffix) {
			t.Fatalf("%v: mutating %v, want one %s …%s", tc.args, muts, tc.method, tc.suffix)
		}
	}
}
