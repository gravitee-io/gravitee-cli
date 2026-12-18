// Copyright (C) 2015 The Gravitee team (http://gravitee.io)
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/redact"
)

// roCorpus returns the expanded RO corpus documents by case name, with the
// canaries that were generated for them.
func roCorpus(t *testing.T) (map[string][]byte, *redact.Canaries) {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join("..", "internal", "printer", "testdata", "ro_corpus.json"))
	if err != nil {
		t.Fatal(err)
	}

	var doc struct {
		Cases []struct {
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}

	canaries := redact.NewCanaries()
	out := map[string][]byte{}

	for _, c := range doc.Cases {
		expanded, err := canaries.Expand(c.Input)
		if err != nil {
			t.Fatal(err)
		}

		out[c.Name] = expanded
	}

	return out, canaries
}

// fakeAPIMAndAM serves the corpus documents on the apim and am routes that
// the three commands call.
func fakeAPIMAndAM(t *testing.T, docs map[string][]byte) *httptest.Server {
	t.Helper()

	llm := docs["apim v2 LLM proxy detail (apim api get / export)"]
	keys := docs["apim v2 api-key page (apim api-key list)"]
	tokens := docs["am user tokens (am token list)"]

	if llm == nil || keys == nil || tokens == nil {
		t.Fatal("ro corpus is missing a case the gctl-ro redaction tests serve")
	}

	routes := map[string][]byte{
		"/management/v2/environments/DEFAULT/apis/api-1":                                        llm,
		"/management/v2/environments/DEFAULT/apis/api-1/_export/definition":                     append(append([]byte(`{"api":`), llm...), '}'),
		"/management/v2/environments/DEFAULT/apis/api-1/subscriptions/sub-1/api-keys":           keys,
		"/management/organizations/DEFAULT/environments/DEFAULT/domains/dom-1/users/u-1/tokens": tokens,
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := routes[r.URL.Path]
		if !ok || r.Method != http.MethodGet {
			http.Error(w, `{"message":"no fake route"}`, http.StatusNotFound)

			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)

	return srv
}

// roEnv points both products at the fake: apim through the env vars, am
// through a config context with a domain.
func roEnv(t *testing.T, url string) {
	t.Helper()

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GCTL_APIM_URL", url)
	t.Setenv("GCTL_APIM_TOKEN", "fake-token")
	t.Setenv("GCTL_AM_URL", "")
	t.Setenv("GCTL_AM_TOKEN", "")
	t.Setenv("GCTL_ORG", "")
	t.Setenv("GCTL_ENV", "")

	cfg := &config.Config{Current: "am-local", Contexts: map[string]*config.Context{
		"am-local": {Org: "DEFAULT", Env: "DEFAULT", Domain: "dom-1", AM: &config.ProductConfig{URL: url, Token: "fake-token"}},
	}}

	if err := os.MkdirAll(filepath.Join(home, ".gctl"), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := cfg.SaveTo(filepath.Join(home, ".gctl", "config.yaml")); err != nil {
		t.Fatal(err)
	}
}

// execRoot runs one command line through a real root (gctl-ro or gctl) and
// its run() error handling, and returns stdout, stderr and the exit code.
func execRoot(t *testing.T, ro bool, args ...string) (string, string, int) {
	t.Helper()

	return execRootWith(t, ro, nil, args...)
}

// execRootWith is execRoot with a hook on the factory before the run.
func execRootWith(t *testing.T, ro bool, prep func(*factory.Factory), args ...string) (string, string, int) {
	t.Helper()

	var (
		root *factory.Factory
		code int
	)

	var out, errb bytes.Buffer

	if ro {
		cmd, f := newRootCmdRO("test")
		if !printer.IsRO(f.IOStreams.Out) || !printer.IsRO(f.IOStreams.Err) {
			t.Fatal("gctl-ro must wrap stdout and stderr in the RO writer")
		}

		f.IOStreams = factory.IOStreams{Out: &out, Err: &errb, In: strings.NewReader("")}
		secureStreams(f, true)
		root = f

		if prep != nil {
			prep(f)
		}

		code = run(cmd, root, args)
	} else {
		cmd, f := newRootCmd("test")
		if !printer.IsRO(f.IOStreams.Out) || !printer.IsRO(f.IOStreams.Err) {
			t.Fatal("gctl must wrap stdout and stderr in the redacting writer")
		}

		f.IOStreams = factory.IOStreams{Out: &out, Err: &errb, In: strings.NewReader("")}
		secureStreams(f, false)
		cmd.SetErr(f.IOStreams.Err)
		root = f

		if prep != nil {
			prep(f)
		}

		code = run(cmd, root, args)
	}

	return out.String(), errb.String(), code
}

// TestCorpusOnGctlRO is the acceptance: the secret corpus runs on gctl-ro apim api get
// -o json, apim api export, apim api-key list and am token list (JSON is its only output)
// against mocks. gctl-ro prints no canary in any format, and neither does gctl
// unless --show-secrets (the control).
func TestCorpusOnGctlRO(t *testing.T) {
	docs, canaries := roCorpus(t)
	srv := fakeAPIMAndAM(t, docs)
	roEnv(t, srv.URL)

	commands := [][]string{
		{"apim", "api", "get", "api-1", "-o", "json"},
		{"apim", "api", "get", "api-1", "-o", "yaml"},
		{"apim", "api", "get", "api-1"},
		{"apim", "api", "export", "api-1"},
		{"apim", "api", "export", "api-1", "-o", "yaml"},
		{"apim", "api-key", "list", "--api", "api-1", "--subscription", "sub-1"},
		{"apim", "api-key", "list", "--api", "api-1", "--subscription", "sub-1", "-o", "json"},
		{"apim", "api-key", "list", "--api", "api-1", "--subscription", "sub-1", "-o", "yaml"},
		{"apim", "api-key", "list", "--api", "api-1", "--subscription", "sub-1", "-o", "id"},
		{"apim", "api-key", "list", "--api", "api-1", "--subscription", "sub-1", "--all"},
		// am token list prints a table that masks the token itself. Its
		// JSON path is covered below.
		{"am", "token", "list", "--user", "u-1"},
	}

	for _, args := range commands {
		name := strings.Join(args, " ")

		t.Run(name, func(t *testing.T) {
			stdout, stderr, code := execRoot(t, true, args...)
			if code != 0 {
				t.Fatalf("gctl-ro %s: exit %d, stderr %q", name, code, stderr)
			}

			if leaked := canaries.FindIn(stdout + stderr); len(leaked) > 0 {
				t.Errorf("gctl-ro %s leaks %d canaries", name, len(leaked))
			}

			if strings.Contains(name, "-o json") {
				var v any
				if err := json.Unmarshal([]byte(stdout), &v); err != nil {
					t.Errorf("gctl-ro %s: output is no longer JSON: %v", name, err)
				}
			}
		})
	}

	// the read-only spec names "am token list -o json";
	// its JSON branch is reached here by setting the format on the factory.
	asJSON := func(f *factory.Factory) { f.OutputFormat = printer.FormatJSON }
	tokenList := []string{"am", "token", "list", "--user", "u-1"}

	stdout, stderr, code := execRootWith(t, true, asJSON, tokenList...)

	var v any
	if code != 0 || json.Unmarshal([]byte(stdout), &v) != nil || len(canaries.FindIn(stdout+stderr)) > 0 {
		t.Errorf("gctl-ro am token list (json): exit %d, valid JSON and no canary are required", code)
	}

	// gctl redacts the same commands by default; --show-secrets is the
	// control: it prints what the server sent.
	for _, args := range [][]string{
		{"apim", "api", "get", "api-1", "-o", "json"},
		{"apim", "api", "export", "api-1"},
	} {
		if stdout, _, code := execRoot(t, false, args...); code != 0 || len(canaries.FindIn(stdout)) != 0 {
			t.Errorf("gctl %s: exit %d or a canary; gctl must redact by default", strings.Join(args, " "), code)
		}

		stdout, _, code := execRoot(t, false, append(args, "--show-secrets")...)
		if code != 0 || len(canaries.FindIn(stdout)) == 0 {
			t.Errorf("gctl %s --show-secrets: exit %d and no canary; the control must show the raw value", strings.Join(args, " "), code)
		}
	}

	// am token list now has -o json and masks the token value
	// in both binaries (one rule for secrets in output).
	if stdout, _, code := execRootWith(t, false, asJSON, tokenList...); code != 0 || len(canaries.FindIn(stdout)) != 0 {
		t.Errorf("gctl am token list (json): exit %d or a canary; the token value must be masked", code)
	}
}

// TestProviderKeyMaskedButShapeKept: gctl-ro apim api get keeps every
// non-secret field an agent needs (names, types, targets, token URLs) while
// the provider key is the mask.
func TestProviderKeyMaskedButShapeKept(t *testing.T) {
	docs, _ := roCorpus(t)
	srv := fakeAPIMAndAM(t, docs)
	roEnv(t, srv.URL)

	stdout, _, code := execRoot(t, true, "apim", "api", "get", "api-1", "-o", "json")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}

	var got struct {
		Name      string `json:"name"`
		Type      string `json:"type"`
		Providers []struct {
			Name           string            `json:"name"`
			Authentication map[string]string `json:"authentication"`
		} `json:"providers"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatal(err)
	}

	if got.Name != "dr-llm" || got.Type != "LLM_PROXY" || len(got.Providers) != 2 || got.Providers[0].Name != "primary" {
		t.Fatalf("non-secret fields changed: %+v", got)
	}

	if a := got.Providers[0].Authentication; a["apiKey"] != redact.Mask || a["type"] != "api-key" {
		t.Fatalf("provider authentication = %v, want the key masked and the type kept", a)
	}
}

// TestROTopLevelErrorIsRedacted: the "Error: …" line that
// run() prints for apim and am errors carries the server's body. In gctl-ro
// it goes through the redacting stream: no canary, the line is still there.
// gctl (the control) prints the body as before.
func TestROTopLevelErrorIsRedacted(t *testing.T) {
	c := redact.NewCanaries()
	skKey, inText, inJSON, amSecret := "sk-"+c.Next(), c.Next(), c.Next(), c.Next()

	bodies := map[string]struct {
		status int
		body   string
	}{
		"/management/v2/environments/DEFAULT/apis/boom": {http.StatusInternalServerError, "upstream said: key " + skKey + " rejected"},
		"/management/organizations/DEFAULT/environments/DEFAULT/applications/error2": {http.StatusBadRequest,
			`{"message":"rejected clientSecret=` + inText + `","parameters":{"clientSecret":"` + inJSON + `"}}`},
		"/management/organizations/DEFAULT/environments/DEFAULT/domains/boom": {http.StatusInternalServerError,
			`{"message":"bad idp","configuration":{"clientSecret":"` + amSecret + `"}}`},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := bodies[r.URL.Path]
		if !ok {
			http.Error(w, `{"message":"no fake route"}`, http.StatusNotFound)

			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(b.status)
		_, _ = w.Write([]byte(b.body))
	}))
	t.Cleanup(srv.Close)
	roEnv(t, srv.URL)

	for _, args := range [][]string{
		{"apim", "api", "get", "boom"},
		{"apim", "application", "get", "error2"},
		{"am", "domain", "get", "boom"},
	} {
		name := strings.Join(args, " ")

		stdout, stderr, code := execRoot(t, true, args...)
		if code == 0 {
			t.Fatalf("gctl-ro %s: exit 0, want an error", name)
		}

		if !strings.Contains(stderr, "Error:") {
			t.Errorf("gctl-ro %s: the error line is not on the gctl-ro error stream: %q", name, stderr)
		}

		if leaked := c.FindIn(stdout + stderr); len(leaked) > 0 {
			t.Errorf("gctl-ro %s: the error line leaks %d canaries: %q", name, len(leaked), stderr)
		}

		// Control: gctl prints the server's answer unchanged.
		cmd, f := newRootCmd("test")

		var out, errb bytes.Buffer

		f.IOStreams = factory.IOStreams{Out: &out, Err: &errb, In: strings.NewReader("")}
		cmd.SetErr(&errb)

		if run(cmd, f, args) == 0 || len(c.FindIn(errb.String())) == 0 {
			t.Errorf("gctl %s: the control must print the raw server answer: %q", name, errb.String())
		}
	}
}

// TestAPIKeyListMasksInBothBinaries: the write binary masks
// the API key in every format too, and keeps the key id.
func TestAPIKeyListMasksInBothBinaries(t *testing.T) {
	docs, canaries := roCorpus(t)
	srv := fakeAPIMAndAM(t, docs)
	roEnv(t, srv.URL)

	for _, ro := range []bool{false, true} {
		for _, format := range []string{"table", "json", "yaml", "id"} {
			stdout, stderr, code := execRoot(t, ro, "apim", "api-key", "list", "--api", "api-1", "--subscription", "sub-1", "-o", format)
			if code != 0 || len(canaries.FindIn(stdout+stderr)) > 0 {
				t.Errorf("ro=%t -o %s: exit %d, %d canaries", ro, format, code, len(canaries.FindIn(stdout+stderr)))
			}
		}
	}

	// gctl commands --json marks the field secret (both binaries).
	for _, ro := range []bool{false, true} {
		stdout, _, code := execRoot(t, ro, "commands", "--json", "--prefix", "apim api-key list")

		var infos []struct {
			SecretOutputFields []struct {
				Path   string `json:"path"`
				Secret bool   `json:"secret"`
			} `json:"secretOutputFields"`
		}

		if err := json.Unmarshal([]byte(stdout), &infos); code != 0 || err != nil || len(infos) != 1 ||
			len(infos[0].SecretOutputFields) != 1 || infos[0].SecretOutputFields[0].Path != "data[].key" || !infos[0].SecretOutputFields[0].Secret {
			t.Errorf("ro=%t commands --json: exit %d %v %s", ro, code, err, stdout)
		}
	}
}
