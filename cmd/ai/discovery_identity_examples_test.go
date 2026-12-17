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
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// TestDiscoveryIdentityExamplesRunAgainstTheFake runs every example of every
// `ai identity` leaf against gammafake over HTTP (4.14.3 shapes): reads exit
// 0, --dry-run examples exit 0 with zero mutating requests, and the others
// exit 0, or 6 because the stateless replay cannot show the written state.
// A --secret-file is redirected to a temp file, whose content is the fake
// one-time secret, which never reaches the streams.
func TestDiscoveryIdentityExamplesRunAgainstTheFake(t *testing.T) {
	rw, _ := trees()
	seen := 0

	for _, leaf := range cmdmeta.Leaves(rw) {
		path := cmdmeta.RelPath(leaf)
		if !strings.HasPrefix(path, "ai identity ") {
			continue
		}

		examples := w1ExampleLines(leaf.Example)
		if len(examples) == 0 {
			t.Errorf("%s has no example", path)

			continue
		}

		for _, ex := range examples {
			args := strings.Fields(strings.TrimPrefix(ex, "gctl ai "))
			if usesFile(args) {
				continue // needs a local file: covered by the package tests
			}

			seen++

			t.Run(ex, func(t *testing.T) {
				secret := w1RedirectSecretFile(t, args)
				fake := gammafake.New(t)
				f := newFactory(client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken}), false)
				out, _ := f.IOStreams.Out.(*bytes.Buffer)
				errOut, _ := f.IOStreams.Err.(*bytes.Buffer)
				err := runLeaf(t, f, false, args...)

				code := 0
				if err != nil {
					code = clierr.Classify(err).ExitCode()
				}

				dry := contains(args, "--dry-run")

				switch {
				case cmdmeta.Tier(leaf) == cmdmeta.TierRead && code != 0:
					t.Fatalf("read example exit %d: %v", code, err)
				case dry && (code != 0 || len(fake.MutatingRequests()) != 0):
					t.Fatalf("dry-run example exit %d, mutating %v: %v", code, fake.MutatingRequests(), err)
				case code != 0 && code != 6:
					t.Fatalf("example exit %d: %v", code, err)
				}

				w1AssertSecretFileOnly(t, out.String()+errOut.String(), secret)
			})
		}
	}

	if seen < 14 {
		t.Fatalf("ran %d identity examples, want at least 14", seen)
	}
}

// w1ExampleLines returns the gctl ai lines of an example, a line ending in
// a backslash joined with the next one.
func w1ExampleLines(example string) []string {
	var out []string

	cur := ""

	for _, l := range strings.Split(example, "\n") {
		l = strings.TrimSpace(l)
		cont := strings.HasSuffix(l, "\\")
		cur = strings.TrimSpace(cur + " " + strings.TrimSuffix(l, "\\"))

		if cont {
			continue
		}

		if strings.HasPrefix(cur, "gctl ai ") {
			out = append(out, cur)
		}

		cur = ""
	}

	return out
}

// w1RedirectSecretFile points a --secret-file argument at a new temp path
// and returns it ("" when the example has none).
func w1RedirectSecretFile(t *testing.T, args []string) string {
	t.Helper()

	for i, a := range args {
		if a == "--secret-file" && i+1 < len(args) {
			args[i+1] = filepath.Join(t.TempDir(), "agent.secret")

			return args[i+1]
		}
	}

	return ""
}

// w1AssertSecretFileOnly checks that the fake's one-time secret is in the
// --secret-file (mode 0600) and in neither stream.
func w1AssertSecretFileOnly(t *testing.T, streams, secret string) {
	t.Helper()

	if strings.Contains(streams, gammafake.FakeAMClientSecret) {
		t.Fatal("the one-time client secret reached the output")
	}

	if secret == "" {
		return
	}

	data, err := os.ReadFile(secret) //nolint:gosec // the test's own temp file
	if err != nil || string(data) != gammafake.FakeAMClientSecret {
		t.Fatalf("secret file: %q, %v", data, err)
	}

	if fi, _ := os.Stat(secret); fi.Mode().Perm() != 0o600 {
		t.Fatalf("secret file mode %v", fi.Mode().Perm())
	}
}

// The confirmed writes of the identity leaves against gammafake: each sends
// exactly its planned mutating request (the read-back may differ on the
// stateless replay: exit 6), and an unconfirmed dangerous leaf sends none.
func TestDiscoveryIdentityConfirmedWritesAgainstTheFake(t *testing.T) {
	const (
		idps = "/modules/aim/catalog/agent-identity-providers"
		dom  = "/modules/aim/identity/environments/e1/domains/d1"
	)

	am := []string{"--am-env", "e1", "--domain", "d1"}
	change := filepath.Join(t.TempDir(), "change.json")

	if err := os.WriteFile(change, []byte(`{"description":"d2"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		args   []string
		method string
		suffix string
	}{
		{[]string{"identity", "provider", "create", "--name", "dr-idp", "--issuer-url", "https://new.example.com"}, "POST", idps},
		{[]string{"identity", "provider", "delete", "idp-1"}, "DELETE", idps + "/idp-1"},
		{append([]string{"identity", "am-agent", "update", "agent-1", "-f", change}, am...), "PATCH", dom + "/agents/agent-1"},
		{append([]string{"identity", "am-agent", "delete", "agent-1"}, am...), "DELETE", dom + "/agents/agent-1"},
	}

	for _, tc := range cases {
		fake := gammafake.New(t)
		mk := func() *factory.Factory {
			return newFactory(client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken}), false)
		}

		dry := mk()
		dryOut, _ := dry.IOStreams.Out.(*bytes.Buffer)

		if err := runLeaf(t, dry, false, append(tc.args, "--dry-run")...); err != nil {
			t.Fatalf("%v --dry-run: %v", tc.args, err)
		}

		var plan struct {
			Tier         string `json:"tier"`
			ConfirmToken string `json:"confirmToken"`
		}

		if err := json.Unmarshal(dryOut.Bytes(), &plan); err != nil {
			t.Fatalf("%v --dry-run: not a plan: %v", tc.args, err)
		}

		if plan.Tier == cmdmeta.TierDangerous {
			if err := runLeaf(t, mk(), false, tc.args...); clierr.Classify(err).ExitCode() != 2 || len(fake.MutatingRequests()) != 0 {
				t.Fatalf("%v unconfirmed: %v, mutating %v", tc.args, err, fake.MutatingRequests())
			}
		}

		args := tc.args
		if plan.ConfirmToken != "" {
			args = append(args, "--confirm", plan.ConfirmToken)
		}

		err := runLeaf(t, mk(), false, args...)
		if code := clierr.Classify(err).ExitCode(); err != nil && code != 6 {
			t.Fatalf("%v: exit %d: %v", tc.args, code, err)
		}

		muts := fake.MutatingRequests()
		if len(muts) != 1 || muts[0].Method != tc.method || !strings.HasSuffix(muts[0].Path, tc.suffix) {
			t.Fatalf("%v: mutating %v, want one %s …%s", tc.args, muts, tc.method, tc.suffix)
		}
	}
}

// against gammafake over HTTP: an am-agent update that changes a field the
// AIM PATCH drops exits 2 with no mutating request; one that changes the
// description sends a PATCH carrying only the description, which the fake
// (aim 6.0.0 DTO) applies.
func TestDiscoveryAMAgentUpdateFieldRuleAgainstTheFake(t *testing.T) {
	am := []string{"--am-env", "e1", "--domain", "d1"}
	dir := t.TempDir()

	for _, tc := range []struct {
		body string
		code int
		muts int
	}{
		{`{"enabled":false}`, 2, 0},
		{`{"description":"d2","redirectUris":["https://app.example.com/cb"]}`, 2, 0},
		{`{"description":"d2","enabled":true,"clientId":"client-1"}`, 6, 1}, // stateless replay: read-back differs
	} {
		change := filepath.Join(dir, "change.json")
		if err := os.WriteFile(change, []byte(tc.body), 0o600); err != nil {
			t.Fatal(err)
		}

		fake := gammafake.New(t)
		f := newFactory(client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken}), false)

		err := runLeaf(t, f, false, append([]string{"identity", "am-agent", "update", "agent-1", "-f", change}, am...)...)
		if code := clierr.Classify(err).ExitCode(); code != tc.code || len(fake.MutatingRequests()) != tc.muts {
			t.Fatalf("%s: exit %d mutating %v, want %d and %d", tc.body, code, fake.MutatingRequests(), tc.code, tc.muts)
		}
	}
}
