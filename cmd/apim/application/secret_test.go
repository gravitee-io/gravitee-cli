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

package application

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/testutil"
)

const dcrCanary = "dcr-client-secret-canary-0123456789"

func dcrApp() []byte {
	return []byte(`{"id":"app-1","name":"DCR","type":"WEB","owner":{"displayName":"o"},` +
		`"settings":{"oauth":{"client_id":"cid","clientSecret":"` + dcrCanary + `","client_secret":"` + dcrCanary + `"}}}`)
}

// SEC-2: an OAuth (DCR) application's client secret is masked by get,
// create and update in every format; --secret-file writes it (0600); gctl-ro
// has no --secret-file and says it never reveals it.
func TestApplicationClientSecretIsMasked(t *testing.T) {
	fake := &client.FakeClient{
		GetFunc:  func(string) ([]byte, error) { return dcrApp(), nil },
		PostFunc: func(string, any) ([]byte, error) { return dcrApp(), nil },
		PutFunc:  func(string, any) ([]byte, error) { return dcrApp(), nil },
	}
	body := writeTempJSON(t, `{"name":"DCR"}`)

	for _, format := range []string{"table", "json", "yaml"} {
		for name, args := range map[string][]string{
			"get": {"get", "app-1"}, "create": {"create", "-f", body}, "update": {"update", "app-1", "-f", body},
		} {
			tc := testutil.NewFactory(fake)
			tc.Factory.OutputFormat = format
			errOut := &bytes.Buffer{}
			tc.Factory.IOStreams.Err = errOut
			file := filepath.Join(t.TempDir(), "secret")

			cmd := NewApplicationCmd(tc.Factory)
			cmd.SetArgs(append(args, "--secret-file", file))

			if err := cmd.Execute(); err != nil {
				t.Fatalf("%s %s: %v", name, format, err)
			}

			if strings.Contains(tc.Out.String()+errOut.String(), dcrCanary) {
				t.Fatalf("%s %s printed the secret: %s", name, format, tc.Out.String())
			}

			if b, err := os.ReadFile(file); err != nil || strings.TrimSpace(string(b)) != dcrCanary {
				t.Fatalf("%s %s: file %q %v", name, format, b, err)
			}
		}
	}

	// gctl-ro: masked, no --secret-file, the note says so.
	tc := testutil.NewFactory(fake)
	tc.Factory.ReadOnly = true
	tc.Factory.OutputFormat = "json"
	errOut := &bytes.Buffer{}
	tc.Factory.IOStreams.Err = errOut

	get := newGetCmd(tc.Factory)
	if get.Flags().Lookup("secret-file") != nil {
		t.Fatal("gctl-ro get has --secret-file")
	}

	if err := testutil.Execute(get, "app-1"); err != nil || strings.Contains(tc.Out.String(), dcrCanary) ||
		!strings.Contains(errOut.String(), "gctl-ro never reveals it") {
		t.Fatalf("ro get: %v %s / %s", err, tc.Out.String(), errOut.String())
	}
}

// An existing --secret-file is refused before any request.
func TestApplicationSecretFileCheckedFirst(t *testing.T) {
	called := false
	fake := &client.FakeClient{GetFunc: func(string) ([]byte, error) { called = true; return dcrApp(), nil }}

	existing := filepath.Join(t.TempDir(), "x")
	_ = os.WriteFile(existing, nil, 0o600)

	for _, args := range [][]string{{"get", "app-1"}, {"create"}, {"update", "app-1"}} {
		tc := testutil.NewFactory(fake)
		cmd := NewApplicationCmd(tc.Factory)
		cmd.SetArgs(append(args, "--secret-file", existing))

		if err := cmd.Execute(); err == nil || called {
			t.Fatalf("%v: err %v called %v", args, err, called)
		}
	}
}
