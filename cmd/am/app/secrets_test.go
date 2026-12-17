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

package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/am"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/testutil"
)

var writtenRE = regexp.MustCompile(`was written to (\S+) \(mode 0600\)`)

// assertSecretSaved: value is not on stdout or stderr, stderr names the file
// it went to, and that file (mode 0600) holds it.
func assertSecretSaved(t *testing.T, tc *testutil.TestContext, value string) string {
	t.Helper()

	errb, _ := tc.Factory.IOStreams.Err.(*bytes.Buffer)
	if strings.Contains(tc.Out.String(), value) || strings.Contains(errb.String(), value) {
		t.Fatalf("the secret was printed:\nstdout %s\nstderr %s", tc.Out.String(), errb.String())
	}

	m := writtenRE.FindStringSubmatch(errb.String())
	if m == nil {
		t.Fatalf("no file note on stderr: %q", errb.String())
	}

	info, err := os.Stat(m[1])
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("secret file %s: %v %v", m[1], info, err)
	}

	if data, _ := os.ReadFile(m[1]); strings.TrimSpace(string(data)) != value { //nolint:gosec // test file
		t.Fatalf("the file holds %q", data)
	}

	return m[1]
}

func appWithSecret() map[string]any {
	return map[string]any{
		"id": "app-1", "name": "Svc", "type": "service",
		"settings": map[string]any{"oauth": map[string]any{"clientId": "svc-client", "clientSecret": "cs-value-0123456789"}},
		"secrets":  []any{map[string]any{"id": "s-1", "secret": "cs-value-0123456789"}},
	}
}

func lacks(t *testing.T, tc *testutil.TestContext, value string) {
	t.Helper()

	errb, _ := tc.Factory.IOStreams.Err.(*bytes.Buffer)
	if strings.Contains(tc.Out.String()+errb.String(), value) {
		t.Fatalf("%q was printed:\n%s\n%s", value, tc.Out.String(), errb.String())
	}
}

// FB-28: am app create never prints the client secret, in any format; it
// goes to --secret-file or to an automatic 0600 file.
func TestCreateNeverPrintsTheClientSecret(t *testing.T) {
	for _, format := range []string{"table", "json", "yaml"} {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.SetAMService(&am.MockService{CreateApplicationFunc: func(string, json.RawMessage) (json.RawMessage, error) {
			return json.Marshal(appWithSecret())
		}})

		file := filepath.Join(t.TempDir(), "s")

		err := testutil.Execute(NewAppCmd(tc.Factory), "--domain", "dom-1", "-o", format, "create", "--name", "Svc", "--type", "service", "--secret-file", file)
		if err != nil {
			t.Fatal(err)
		}

		if got := assertSecretSaved(t, tc, "cs-value-0123456789"); got != file {
			t.Fatalf("written to %s, want %s", got, file)
		}

		if !strings.Contains(tc.Out.String(), "svc-client") || !strings.Contains(tc.Out.String(), "********") && format != "table" {
			t.Fatalf("%s: %s", format, tc.Out.String())
		}
	}

	// A taken --secret-file is refused before the create.
	tc := testutil.NewFactory(&testutil.NoOpClient)
	calls := 0
	tc.Factory.SetAMService(&am.MockService{CreateApplicationFunc: func(string, json.RawMessage) (json.RawMessage, error) {
		calls++

		return nil, nil
	}})

	taken := filepath.Join(t.TempDir(), "taken")
	_ = os.WriteFile(taken, []byte("x"), 0o600)

	if err := testutil.Execute(NewAppCmd(tc.Factory), "--domain", "dom-1", "create", "--name", "Svc", "--type", "service", "--secret-file", taken); err == nil || calls != 0 {
		t.Fatalf("taken path: %v, %d calls", err, calls)
	}

	if got := cmdmeta.Describe(newCreateCmd(tc.Factory, new(string)), false).SecretOutputFields; len(got) != 2 || !got[0].Secret {
		t.Fatalf("secretOutputFields %+v", got)
	}
}

// FB-28: --client-secret-stdin sends the piped value; --client-secret still
// works but warns; the two are exclusive; a chosen secret is not written to
// an automatic file.
func TestCreateClientSecretStdin(t *testing.T) {
	var sent map[string]any

	mock := &am.MockService{CreateApplicationFunc: func(_ string, body json.RawMessage) (json.RawMessage, error) {
		_ = json.Unmarshal(body, &sent)

		return json.Marshal(map[string]any{"id": "app-2", "settings": map[string]any{"oauth": map[string]any{"clientSecret": sent["clientSecret"]}}})
	}}

	tc := testutil.NewFactory(&testutil.NoOpClient)
	tc.Factory.SetAMService(mock)
	tc.Factory.IOStreams.In = strings.NewReader("piped-secret-value-42\n")

	if err := testutil.Execute(NewAppCmd(tc.Factory), "--domain", "dom-1", "-o", "json", "create", "--name", "T", "--type", "service", "--client-secret-stdin"); err != nil {
		t.Fatal(err)
	}

	errb, _ := tc.Factory.IOStreams.Err.(*bytes.Buffer)
	if sent["clientSecret"] != "piped-secret-value-42" || strings.Contains(errb.String(), "Warning") || strings.Contains(errb.String(), "written to") {
		t.Fatalf("sent %v, stderr %q", sent, errb.String())
	}

	lacks(t, tc, "piped-secret-value-42")

	tc = testutil.NewFactory(&testutil.NoOpClient)
	tc.Factory.SetAMService(mock)

	if err := testutil.Execute(NewAppCmd(tc.Factory), "--domain", "dom-1", "create", "--name", "T", "--type", "service", "--client-secret", "argv-secret-value-42"); err != nil {
		t.Fatal(err)
	}

	if errb, _ := tc.Factory.IOStreams.Err.(*bytes.Buffer); !strings.Contains(errb.String(), "prefer --client-secret-stdin") || sent["clientSecret"] != "argv-secret-value-42" {
		t.Fatalf("no warning: %q", errb.String())
	}

	lacks(t, tc, "argv-secret-value-42")

	for name, args := range map[string][]string{
		"both":        {"--client-secret", "x", "--client-secret-stdin"},
		"empty stdin": {"--client-secret-stdin"},
	} {
		tc = testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.SetAMService(mock)
		tc.Factory.IOStreams.In = strings.NewReader("")

		if err := testutil.Execute(NewAppCmd(tc.Factory), append([]string{"--domain", "dom-1", "create", "--name", "T", "--type", "service"}, args...)...); err == nil {
			t.Errorf("%s: no error", name)
		}
	}

	if _, err := clientSecretArg("", true, strings.NewReader(strings.Repeat("a", maxClientSecret+1)), &bytes.Buffer{}); err == nil {
		t.Error("an oversized secret on stdin must fail")
	}
}

// FB-28: get, update, settings and secret list mask the client secret.
func TestReadsAndUpdatesMaskTheClientSecret(t *testing.T) {
	var patched map[string]any

	mock := &am.MockService{
		GetApplicationFunc: func(string, string) (json.RawMessage, error) { return json.Marshal(appWithSecret()) },
		PatchApplicationFunc: func(_, _ string, body json.RawMessage) (json.RawMessage, error) {
			_ = json.Unmarshal(body, &patched)

			return json.Marshal(appWithSecret())
		},
		ListAppSecretsFunc: func(string, string) (json.RawMessage, error) {
			return json.RawMessage(`[{"id":"s-1","name":"n","secret":"cs-value-0123456789"}]`), nil
		},
	}

	runs := [][]string{
		{"-o", "json", "get", "app-1"},
		{"get", "app-1"},
		{"-o", "yaml", "update", "app-1", "--name", "N"},
		{"-o", "json", "secret", "--app-id", "app-1", "list"},
	}

	for _, args := range runs {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.SetAMService(mock)

		if err := testutil.Execute(NewAppCmd(tc.Factory), append([]string{"--domain", "dom-1"}, args...)...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}

		lacks(t, tc, "cs-value-0123456789")

		if errb, _ := tc.Factory.IOStreams.Err.(*bytes.Buffer); !strings.Contains(errb.String(), "am app secret renew") {
			t.Errorf("%v: no rotate hint: %q", args, errb.String())
		}
	}

	// update --client-secret-stdin merges into a -f patch body.
	patch := filepath.Join(t.TempDir(), "p.json")
	_ = os.WriteFile(patch, []byte(`{"settings":{"oauth":{"grantTypes":["client_credentials"]}}}`), 0o600)

	tc := testutil.NewFactory(&testutil.NoOpClient)
	tc.Factory.SetAMService(mock)
	tc.Factory.IOStreams.In = strings.NewReader("new-secret-value-77")

	if err := testutil.Execute(NewAppCmd(tc.Factory), "--domain", "dom-1", "update", "app-1", "-f", patch, "--client-secret-stdin"); err != nil {
		t.Fatal(err)
	}

	ps, _ := patched["settings"].(map[string]any)
	oauth, _ := ps["oauth"].(map[string]any)
	if oauth["clientSecret"] != "new-secret-value-77" || oauth["grantTypes"] == nil {
		t.Fatalf("patched %v", patched)
	}

	lacks(t, tc, "new-secret-value-77")

	if err := testutil.Execute(NewAppCmd(testutil.NewFactory(&testutil.NoOpClient).Factory), "--domain", "dom-1", "update", "app-1", "-f", "-", "--client-secret-stdin"); err == nil {
		t.Fatal("-f - with --client-secret-stdin must fail")
	}

	body := map[string]any{"settings": "not-an-object"}
	setClientSecret(body, "v")

	settings, _ := body["settings"].(map[string]any)
	if o, _ := settings["oauth"].(map[string]any); o["clientSecret"] != "v" {
		t.Fatalf("setClientSecret: %v", body)
	}
}

func TestSettingsViewAndUpdateMaskTheClientSecret(t *testing.T) {
	data, _ := json.Marshal(appWithSecret())

	for _, args := range [][]string{{"app-1"}, {"app-1", "--grant-types", "client_credentials"}} {
		for _, format := range []string{"table", "json"} {
			fake := &client.FakeClient{
				GetFunc:   func(string) ([]byte, error) { return data, nil },
				PatchFunc: func(string, any) ([]byte, error) { return data, nil },
			}

			f, out := newTestFactory(fake, false)
			f.OutputFormat = format

			var errb bytes.Buffer
			f.IOStreams.Err = &errb

			cmd := newSettingsCmd(f)
			cmd.SetArgs(args)

			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}

			if strings.Contains(out.String()+errb.String(), "cs-value-0123456789") {
				t.Fatalf("%v %s:\n%s", args, format, out.String())
			}
		}
	}
}

// FB-28: secret create and renew write the new value to a file only; a
// renew answer without a value is an error.
func TestSecretCreateAndRenewWriteAFileOnly(t *testing.T) {
	mock := &am.MockService{
		CreateAppSecretFunc: func(string, string, json.RawMessage) (json.RawMessage, error) {
			return json.RawMessage(`{"id":"s-2","name":"n","secret":"new-secret-created-1"}`), nil
		},
		RenewAppSecretFunc: func(_, _, id string) (json.RawMessage, error) {
			if id == "empty" {
				return json.RawMessage(`{"id":"empty"}`), nil
			}

			return json.RawMessage(`{"id":"s-1","secret":"new-secret-renewed-1"}`), nil
		},
	}

	for _, run := range []struct {
		args  []string
		value string
	}{
		{[]string{"-o", "json", "secret", "--app-id", "app-1", "create", "--name", "n"}, "new-secret-created-1"},
		{[]string{"secret", "--app-id", "app-1", "create", "--name", "n", "--secret-file", filepath.Join(t.TempDir(), "c")}, "new-secret-created-1"},
		{[]string{"-o", "yaml", "secret", "--app-id", "app-1", "renew", "s-1", "--secret-file", filepath.Join(t.TempDir(), "r")}, "new-secret-renewed-1"},
	} {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.SetAMService(mock)

		if err := testutil.Execute(NewAppCmd(tc.Factory), append([]string{"--domain", "dom-1"}, run.args...)...); err != nil {
			t.Fatalf("%v: %v", run.args, err)
		}

		assertSecretSaved(t, tc, run.value)
	}

	tc := testutil.NewFactory(&testutil.NoOpClient)
	tc.Factory.SetAMService(mock)

	if err := testutil.Execute(NewAppCmd(tc.Factory), "--domain", "dom-1", "secret", "--app-id", "app-1", "renew", "empty"); err == nil {
		t.Fatal("a renew answer without a value must fail")
	}

	taken := filepath.Join(t.TempDir(), "taken")
	_ = os.WriteFile(taken, []byte("x"), 0o600)

	for _, args := range [][]string{
		{"secret", "--app-id", "app-1", "renew", "s-1", "--secret-file", taken},
		{"secret", "--app-id", "app-1", "create", "--name", "n", "--secret-file", taken},
	} {
		if err := testutil.Execute(NewAppCmd(testutil.NewFactory(&testutil.NoOpClient).Factory), append([]string{"--domain", "dom-1"}, args...)...); err == nil {
			t.Errorf("%v: a taken path must be refused", args)
		}
	}
}
