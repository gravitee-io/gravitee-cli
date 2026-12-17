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

package org

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
)

const orgTokenCanary = "org-user-token-canary-must-not-print-0123456789"

func orgFactory(fc *client.FakeClient, format string) (*factory.Factory, *bytes.Buffer, *bytes.Buffer) {
	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}

	return &factory.Factory{
		Config: &config.Config{Current: "am", Contexts: map[string]*config.Context{
			"am": {Org: "DEFAULT", Env: "DEFAULT", Type: "am", AM: &config.ProductConfig{URL: "https://am.test", Token: "tok"}},
		}},
		Resolved:     &config.ResolvedContext{Name: "am", URL: "https://am.test", Token: "tok", Org: "DEFAULT", Env: "DEFAULT", Type: "am"},
		Client:       fc,
		IOStreams:    factory.IOStreams{Out: out, Err: errOut},
		OutputFormat: format,
	}, out, errOut
}

// SEC-1: am org user-token create never prints the token (table, json,
// yaml); it goes to --secret-file. list masks a token value too.
func TestOrgUserTokenNeverPrintsTheToken(t *testing.T) {
	fake := &client.FakeClient{
		PostFunc: func(string, interface{}) ([]byte, error) {
			return []byte(`{"id":"tok-1","name":"ci","token":"` + orgTokenCanary + `"}`), nil
		},
		GetFunc: func(string) ([]byte, error) {
			return []byte(`[{"id":"tok-1","name":"ci","token":"` + orgTokenCanary + `"}]`), nil
		},
	}

	for _, format := range []string{"table", "json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			f, out, errOut := orgFactory(fake, format)
			file := filepath.Join(t.TempDir(), "ci.token")

			cmd := newOrgUserTokenCmd(f)
			cmd.SetArgs([]string{"create", "--user-id", "u1", "--name", "ci", "--secret-file", file})

			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}

			if strings.Contains(out.String()+errOut.String(), orgTokenCanary) || !strings.Contains(out.String(), "tok-1") {
				t.Fatalf("stdout %q stderr %q", out.String(), errOut.String())
			}

			if b, err := os.ReadFile(file); err != nil || strings.TrimSpace(string(b)) != orgTokenCanary {
				t.Fatalf("file %q: %v", b, err)
			}

			f2, out2, _ := orgFactory(fake, format)
			list := newOrgUserTokenCmd(f2)
			list.SetArgs([]string{"list", "--user-id", "u1"})

			if err := list.Execute(); err != nil || strings.Contains(out2.String(), orgTokenCanary) || !strings.Contains(out2.String(), "tok-1") {
				t.Fatalf("list: %v %q", err, out2.String())
			}
		})
	}
}

func TestOrgUserTokenCreateRefusesAnExistingFile(t *testing.T) {
	posted := false
	fake := &client.FakeClient{PostFunc: func(string, interface{}) ([]byte, error) {
		posted = true

		return nil, nil
	}}

	existing := filepath.Join(t.TempDir(), "x")
	_ = os.WriteFile(existing, nil, 0o600)

	f, _, _ := orgFactory(fake, "table")
	cmd := newOrgUserTokenCmd(f)
	cmd.SetArgs([]string{"create", "--user-id", "u1", "--name", "ci", "--secret-file", existing})

	if err := cmd.Execute(); err == nil || posted {
		t.Fatalf("err %v posted %v", err, posted)
	}
}
