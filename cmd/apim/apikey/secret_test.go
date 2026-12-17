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

package apikey

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/testutil"
)

func assertOutputLacks(t *testing.T, out string, values ...string) {
	t.Helper()

	for _, v := range values {
		if strings.Contains(out, v) {
			t.Errorf("the output holds %q:\n%s", v, out)
		}
	}
}

const rawKey = "3f1c9a7e-raw-api-key-value-canary"

func keyObject() map[string]any {
	return map[string]any{
		"id": "k-1", "key": rawKey, "subscription": "sub-1", "api": "api-1",
		"revoked": false, "expired": false, "createdAt": "2026-03-27T10:00:00Z",
	}
}

func readSecret(t *testing.T, path string) string {
	t.Helper()

	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("secret file %s: %v %v", path, info, err)
	}

	data, _ := os.ReadFile(path) //nolint:gosec // test file

	return strings.TrimSpace(string(data))
}

// FB-13/FB-E6: api-key list masks the key in every -o format, keeps the id,
// says how to get a key, and declares the field secret.
func TestListMasksTheKeyInEveryFormat(t *testing.T) {
	for _, format := range []string{printer.FormatTable, printer.FormatJSON, printer.FormatYAML, printer.FormatID} {
		for _, all := range []bool{false, true} {
			tc := testutil.NewFactory(paginatedAPIKeys(keyObject()))
			tc.Factory.OutputFormat = format

			var errb bytes.Buffer
			tc.Factory.IOStreams.Err = &errb

			args := []string{"--api", "api-1", "--subscription", "sub-1"}
			if all {
				args = append(args, "--all")
			}

			if err := testutil.Execute(newListCmd(tc.Factory), args...); err != nil {
				t.Fatal(err)
			}

			assertOutputLacks(t, tc.Out.String()+errb.String(), rawKey)

			if !strings.Contains(tc.Out.String(), "k-1") || !strings.Contains(errb.String(), "subscription key reveal --api api-1 sub-1") {
				t.Errorf("%s all=%t: out %q err %q", format, all, tc.Out.String(), errb.String())
			}
		}
	}

	if got := cmdmeta.Describe(newListCmd(testutil.NewFactory(nil).Factory), false).SecretOutputFields; len(got) != 1 || got[0].Path != "data[].key" || !got[0].Secret {
		t.Fatalf("secretOutputFields = %+v", got)
	}
}

func renewClient() *client.FakeClient {
	resp, _ := json.Marshal(keyObject())

	return &client.FakeClient{PostFunc: func(string, any) ([]byte, error) { return resp, nil }}
}

// FB-13: renew writes the new key to --secret-file, or without it to an
// automatic 0600 file whose path is printed; the output masks it.
func TestRenewWritesTheNewKeyToAFileOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	for _, format := range []string{printer.FormatTable, printer.FormatJSON} {
		file := filepath.Join(t.TempDir(), "key.txt")
		tc := testutil.NewFactory(renewClient())
		tc.Factory.OutputFormat = format

		var errb bytes.Buffer
		tc.Factory.IOStreams.Err = &errb

		if err := testutil.Execute(newRenewCmd(tc.Factory), "--api", "api-1", "--subscription", "sub-1", "--secret-file", file); err != nil {
			t.Fatal(err)
		}

		assertOutputLacks(t, tc.Out.String()+errb.String(), rawKey)

		if readSecret(t, file) != rawKey || !strings.Contains(errb.String(), file) || !strings.Contains(tc.Out.String(), "********") {
			t.Fatalf("%s: out %q err %q", format, tc.Out.String(), errb.String())
		}
	}

	tc := testutil.NewFactory(renewClient())

	var errb bytes.Buffer
	tc.Factory.IOStreams.Err = &errb

	if err := testutil.Execute(newRenewCmd(tc.Factory), "--api", "api-1", "--subscription", "sub-1"); err != nil {
		t.Fatal(err)
	}

	matches, _ := filepath.Glob(filepath.Join(home, ".gctl", "secrets", "new-API-key-sub-1-*.secret"))
	if len(matches) != 1 || readSecret(t, matches[0]) != rawKey || !strings.Contains(errb.String(), matches[0]) {
		t.Fatalf("automatic file %v, stderr %q", matches, errb.String())
	}

	assertOutputLacks(t, tc.Out.String()+errb.String(), rawKey)

	// An existing --secret-file is refused before the key is renewed.
	calls := 0
	tc = testutil.NewFactory(&client.FakeClient{PostFunc: func(string, any) ([]byte, error) { calls++; return nil, nil }})

	err := testutil.Execute(newRenewCmd(tc.Factory), "--api", "api-1", "--subscription", "sub-1", "--secret-file", matches[0])
	if err == nil || calls != 0 {
		t.Fatalf("existing file: err %v, %d calls", err, calls)
	}
}

func TestReactivateMasksTheKeyAndWritesItOnRequest(t *testing.T) {
	resp, _ := json.Marshal(keyObject())
	fake := &client.FakeClient{PostFunc: func(string, any) ([]byte, error) { return resp, nil }}

	tc := testutil.NewFactory(fake)

	var errb bytes.Buffer
	tc.Factory.IOStreams.Err = &errb

	if err := testutil.Execute(newReactivateCmd(tc.Factory), "k-1", "--api", "api-1", "--subscription", "sub-1"); err != nil {
		t.Fatal(err)
	}

	assertOutputLacks(t, tc.Out.String()+errb.String(), rawKey)

	if !strings.Contains(errb.String(), "--secret-file") {
		t.Fatalf("no hint: %q", errb.String())
	}

	file := filepath.Join(t.TempDir(), "k")
	tc = testutil.NewFactory(fake)
	tc.Factory.OutputFormat = printer.FormatYAML

	if err := testutil.Execute(newReactivateCmd(tc.Factory), "k-1", "--api", "api-1", "--subscription", "sub-1", "--secret-file", file); err != nil {
		t.Fatal(err)
	}

	if readSecret(t, file) != rawKey || strings.Contains(tc.Out.String(), rawKey) {
		t.Fatalf("yaml out %q", tc.Out.String())
	}

	if err := testutil.Execute(newReactivateCmd(testutil.NewFactory(fake).Factory), "k-1", "--api", "api-1", "--subscription", "sub-1", "--secret-file", file); err == nil {
		t.Fatal("an existing --secret-file must be refused")
	}
}
