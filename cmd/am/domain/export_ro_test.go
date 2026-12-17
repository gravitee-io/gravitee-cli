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

package domain

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/redact"
)

// secretDomainFake serves a domain whose certificate and identity provider
// carry secrets in the clear, as a server that does not mask them would.
func secretDomainFake(t *testing.T, c *redact.Canaries) *client.FakeClient {
	t.Helper()

	storepass, keypass, keystore, idpSecret := c.Next(), c.Next(), c.Next(), c.Next()

	return &client.FakeClient{
		GetFunc: func(path string) ([]byte, error) {
			switch {
			case strings.HasSuffix(path, "/domains/dom-1"):
				return []byte(`{"id":"dom-1","name":"Test"}`), nil
			case strings.Contains(path, "/identities?"):
				return []byte(`[{"id":"idp-1"}]`), nil
			case strings.HasSuffix(path, "/identities/idp-1"):
				return []byte(`{"id":"idp-1","name":"Upstream","type":"oauth2-generic-am-idp","configuration":"{\"clientId\":\"am\",\"clientSecret\":\"` + idpSecret + `\"}"}`), nil
			case strings.HasSuffix(path, "/certificates"):
				return []byte(`[{"id":"c-1"}]`), nil
			case strings.HasSuffix(path, "/certificates/c-1"):
				return []byte(`{"id":"c-1","name":"Signing","type":"pkcs12-am-certificate","configuration":"{\"content\":\"{\\\"name\\\":\\\"server.p12\\\",\\\"content\\\":\\\"` +
					keystore + `\\\"}\",\"alias\":\"am\",\"storepass\":\"` + storepass + `\",\"keypass\":\"` + keypass + `\"}"}`), nil
			case strings.HasSuffix(path, "/factors"):
				return []byte(`[]`), nil
			case strings.Contains(path, "/scopes?"), strings.Contains(path, "/roles?"), strings.Contains(path, "/applications?"):
				return []byte(`{"data":[],"currentPage":0,"totalCount":0}`), nil
			}

			t.Fatalf("unexpected path: %s", path)

			return nil, nil
		},
	}
}

// TestROExportFileIsRedacted (review V-02, F2): gctl-ro am domain export -f
// writes the same redacted document it would print, in JSON and YAML, and
// never replaces an existing file. gctl (the control) writes the raw
// document and still overwrites.
func TestROExportFileIsRedacted(t *testing.T) {
	c := redact.NewCanaries()
	fake := secretDomainFake(t, c)

	for _, name := range []string{"out.json", "out.yaml"} {
		f, _ := newTestFactory(fake, false)
		f.ReadOnly = true
		f.IOStreams.Out, f.IOStreams.Err = printer.NewROWriter(&bytes.Buffer{}), printer.NewROWriter(&bytes.Buffer{})

		file := filepath.Join(t.TempDir(), name)

		cmd := newExportCmd(f)
		cmd.SetArgs([]string{"dom-1", "-f", file})

		if err := cmd.Execute(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		raw, err := os.ReadFile(file) //nolint:gosec // test temp file
		if err != nil {
			t.Fatal(err)
		}

		if leaked := c.FindIn(string(raw)); len(leaked) > 0 {
			t.Errorf("gctl-ro export to %s: %d canaries in the file", name, len(leaked))
		}

		if !strings.Contains(string(raw), "Signing") || !strings.Contains(string(raw), "gctl.am.domain") {
			t.Errorf("gctl-ro export to %s lost non-secret data", name)
		}

		// A second run must not replace the file.
		cmd = newExportCmd(f)
		cmd.SetArgs([]string{"dom-1", "-f", file})
		cmd.SetErr(&bytes.Buffer{})
		cmd.SetOut(&bytes.Buffer{})

		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "already exists") {
			t.Errorf("gctl-ro export over an existing %s: err %v, want a refusal", name, err)
		}

		if again, _ := os.ReadFile(file); !bytes.Equal(again, raw) { //nolint:gosec // test temp file
			t.Errorf("gctl-ro export replaced the existing %s", name)
		}

		// Control: gctl writes the raw document and overwrites.
		rw, _ := newTestFactory(fake, false)
		cmd = newExportCmd(rw)
		cmd.SetArgs([]string{"dom-1", "-f", file})

		if err := cmd.Execute(); err != nil {
			t.Fatalf("gctl export to %s: %v", name, err)
		}

		if rawRW, _ := os.ReadFile(file); len(c.FindIn(string(rawRW))) != 4 { //nolint:gosec // test temp file
			t.Errorf("gctl export to %s: want the 4 raw values (control, rw unchanged), got %d", name, len(c.FindIn(string(rawRW))))
		}
	}
}
