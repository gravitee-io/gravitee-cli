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

package token

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/cmdmeta"
)

const tokenCanary = "am-token-canary-must-not-print-0123456789"

func createFake() *client.FakeClient {
	return &client.FakeClient{PostFunc: func(string, interface{}) ([]byte, error) {
		return []byte(`{"id":"tok-1","name":"ci","token":"` + tokenCanary + `"}`), nil
	}}
}

// SEC-1: am token create never prints the new token, in any -o format; the
// value goes to --secret-file, or to an automatic 0600 file whose path is
// on stderr.
func TestTokenCreateNeverPrintsTheToken(t *testing.T) {
	for _, format := range []string{"table", "json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			f, out := newTestFactory(createFake(), false)
			f.OutputFormat = format
			errOut, _ := f.IOStreams.Err.(*bytes.Buffer)
			file := filepath.Join(t.TempDir(), "ci.token")

			cmd := newCreateCmd(f)
			cmd.SetArgs([]string{"--user", "user-1", "--secret-file", file})

			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}

			if strings.Contains(out.String()+errOut.String(), tokenCanary) || !strings.Contains(out.String(), "tok-1") {
				t.Fatalf("stdout %q stderr %q", out.String(), errOut.String())
			}

			b, err := os.ReadFile(file)
			if err != nil || strings.TrimSpace(string(b)) != tokenCanary {
				t.Fatalf("file %q: %v", b, err)
			}

			if info, _ := os.Stat(file); info.Mode().Perm() != 0o600 {
				t.Fatalf("mode %v", info.Mode())
			}
		})
	}
}

func TestTokenCreateWritesAnAutomaticFileWithoutTheFlag(t *testing.T) {
	f, out := newTestFactory(createFake(), false)
	errOut, _ := f.IOStreams.Err.(*bytes.Buffer)

	cmd := newCreateCmd(f)
	cmd.SetArgs([]string{"--user", "user-1"})

	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}

	home, _ := os.UserHomeDir()
	if strings.Contains(out.String(), tokenCanary) || !strings.Contains(errOut.String(), filepath.Join(home, ".gctl", "secrets")) {
		t.Fatalf("stdout %q stderr %q", out.String(), errOut.String())
	}

	if cmd.Annotations[cmdmeta.KeySecretOutputFields] != "token" {
		t.Fatal("secretOutputFields not declared")
	}
}

// An existing --secret-file is refused before any request.
func TestTokenCreateRefusesAnExistingSecretFile(t *testing.T) {
	posted := false
	fake := &client.FakeClient{PostFunc: func(string, interface{}) ([]byte, error) {
		posted = true
		return nil, nil
	}}

	existing := filepath.Join(t.TempDir(), "x")
	if err := os.WriteFile(existing, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	f, _ := newTestFactory(fake, false)
	cmd := newCreateCmd(f)
	cmd.SetArgs([]string{"--user", "user-1", "--secret-file", existing})

	if err := cmd.Execute(); err == nil || posted {
		t.Fatalf("err %v, posted %v", err, posted)
	}
}

// A response without a value (or not JSON) still prints the id; nothing is
// written.
func TestTokenCreateWithoutAValue(t *testing.T) {
	fake := &client.FakeClient{PostFunc: func(string, interface{}) ([]byte, error) {
		return []byte(`{"id":"tok-2"}`), nil
	}}

	f, out := newTestFactory(fake, false)
	cmd := newCreateCmd(f)
	cmd.SetArgs([]string{"--user", "user-1"})

	if err := cmd.Execute(); err != nil || !strings.Contains(out.String(), "tok-2") {
		t.Fatalf("%v: %s", err, out.String())
	}

	bad := &client.FakeClient{PostFunc: func(string, interface{}) ([]byte, error) { return []byte(`nope`), nil }}
	f2, _ := newTestFactory(bad, false)
	cmd2 := newCreateCmd(f2)
	cmd2.SetArgs([]string{"--user", "user-1"})

	if err := cmd2.Execute(); err == nil {
		t.Fatal("a response that is not JSON was accepted")
	}
}

// -f sends the file's token definition; a missing file is an error before
// any request.
func TestTokenCreateFromFile(t *testing.T) {
	var sent any

	fake := &client.FakeClient{PostFunc: func(_ string, body interface{}) ([]byte, error) {
		sent = body
		return []byte(`{"id":"tok-3","token":"` + tokenCanary + `"}`), nil
	}}

	file := filepath.Join(t.TempDir(), "def.json")
	if err := os.WriteFile(file, []byte(`{"name":"ci"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	f, out := newTestFactory(fake, false)
	cmd := newCreateCmd(f)
	cmd.SetArgs([]string{"--user", "user-1", "-f", file, "--secret-file", filepath.Join(t.TempDir(), "t")})

	if err := cmd.Execute(); err != nil || !strings.Contains(sentText(sent), `"ci"`) || strings.Contains(out.String(), tokenCanary) {
		t.Fatalf("%v sent %v out %s", err, sent, out.String())
	}

	sent = nil
	cmd2 := newCreateCmd(f)
	cmd2.SetArgs([]string{"--user", "user-1", "-f", filepath.Join(t.TempDir(), "missing.json")})

	if err := cmd2.Execute(); err == nil || sent != nil {
		t.Fatalf("missing file: %v sent %v", err, sent)
	}
}

// sentText renders a request body that the client may hold as raw JSON bytes
// (json.RawMessage prints as numbers under %v).
func sentText(body any) string {
	return fmt.Sprintf("%s", body)
}
