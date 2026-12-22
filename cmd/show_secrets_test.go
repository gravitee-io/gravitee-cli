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
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/redact"
)

// canaryObject is one API-like object that carries a fake secret of every
// kind gctl must not print: an endpoint bearer token, an Authorization
// header, a resource client secret, an API key, a password and a private key
// (under a secret key and under a neutral one).
func canaryObject(c *redact.Canaries) map[string]any {
	return map[string]any{
		"id":   "x-1",
		"name": "canary",
		"endpointGroups": []any{map[string]any{
			"name": "default",
			"endpoints": []any{map[string]any{
				"name": "default",
				"configuration": map[string]any{
					"target":         "https://upstream.example.com",
					"authentication": map[string]any{"type": "BEARER", "bearer": map[string]any{"token": c.Next()}},
				},
				"sharedConfigurationOverride": map[string]any{"http": map[string]any{
					"headers": []any{map[string]any{"name": "Authorization", "value": "Bearer " + c.Next()}},
				}},
			}},
		}},
		"resources": []any{map[string]any{
			"name": "oauth", "type": "oauth2",
			"configuration": map[string]any{"clientId": "client-1", "clientSecret": c.Next()},
		}},
		"settings":    map[string]any{"oauth": map[string]any{"clientId": "client-1", "clientSecret": c.Next()}},
		"apiKey":      c.Next(),
		"password":    c.Next(),
		"privateKey":  "-----BEGIN PRIVATE KEY-----\n" + c.Next() + "\n-----END PRIVATE KEY-----",
		"certificate": "-----BEGIN RSA PRIVATE KEY-----\n" + c.Next() + "\n-----END RSA PRIVATE KEY-----",
	}
}

// canaryBodies are the two answer shapes a get or list leaf may decode: an
// object that is also a page ({data, pagination…}) and a bare array.
func canaryBodies(c *redact.Canaries) [][]byte {
	obj := canaryObject(c)
	obj["data"] = []any{canaryObject(c)}
	obj["page"] = map[string]any{"current": 1, "size": 1, "per_page": 1, "total_pages": 1, "total_elements": 1}
	obj["pagination"] = map[string]any{"page": 1, "perPage": 1, "pageCount": 1, "pageItemsCount": 1, "totalCount": 1}
	obj["totalCount"] = 1
	obj["currentPage"] = 0

	object, _ := json.Marshal(obj)
	array, _ := json.Marshal([]any{canaryObject(c)})

	return [][]byte{object, array}
}

// canaryServer answers every request with the current body.
func canaryServer(t *testing.T, body *atomic.Value) *httptest.Server {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		b, _ := body.Load().([]byte)

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(b)
	}))
	t.Cleanup(srv.Close)

	return srv
}

var positionalRE = regexp.MustCompile(`<[^>]+>`)

// leafArgValues are positional values a leaf validates (one per path).
var leafArgValues = map[string]string{"am plugin list": "idp"}

// leafPositionals are the leaves whose Use lists alternatives ("(<apiId> |
// --api <apiId>)") or an optional id that the run needs: the positional
// count to give them.
var leafPositionals = map[string]int{"apim api get": 1, "apim page list": 1, "apim plan list": 1, "am domain get": 1}

// readLeafArgs builds a command line for a get or list leaf: a dummy value
// for every positional argument its Use names (as many as its Args accept)
// and every required flag, local or inherited.
func readLeafArgs(c *cobra.Command) []string {
	path := cmdmeta.RelPath(c)
	args := strings.Fields(path)

	value := "x-1"
	if v, ok := leafArgValues[path]; ok {
		value = v
	}

	use := regexp.MustCompile(`\[[^\]]*\]`).ReplaceAllString(strings.TrimPrefix(c.Use, c.Name()), "")
	want := len(positionalRE.FindAllString(use, -1))
	if n, ok := leafPositionals[path]; ok {
		want = n
	}

	for _, n := range []int{want, 0, 1, 2, 3} {
		pos := make([]string, n)
		for i := range pos {
			pos[i] = value
		}

		if c.ValidateArgs(pos) == nil {
			args = append(args, pos...)

			break
		}
	}

	required := func(fl *pflag.Flag) {
		if v, ok := fl.Annotations[cobra.BashCompOneRequiredFlag]; ok && len(v) > 0 && v[0] == "true" {
			args = append(args, "--"+fl.Name, dummyFor(fl.Value.Type()))
		}
	}

	c.LocalFlags().VisitAll(required)
	c.InheritedFlags().VisitAll(required)

	return args
}

func dummyFor(typ string) string {
	switch typ {
	case "int", "int64", "int32", "uint", "duration":
		return "1"
	case "bool":
		return "true"
	default:
		return "x-1"
	}
}

// readLeaves are the get and list leaves of apim and am in gctl.
func readLeaves(t *testing.T) []*cobra.Command {
	t.Helper()

	root, _ := newRootCmd("test")

	var out []*cobra.Command

	for _, c := range cmdmeta.Leaves(root) {
		parts := strings.Fields(cmdmeta.RelPath(c))
		if (parts[0] != "apim" && parts[0] != "am") || (c.Name() != "get" && c.Name() != "list") {
			continue
		}

		out = append(out, c)
	}

	if len(out) < 60 {
		t.Fatalf("only %d apim/am get/list leaves found", len(out))
	}

	return out
}

// runLeaf runs args on a fresh root and returns stdout, stderr and the exit
// code.
func runLeaf(t *testing.T, ro bool, args ...string) (string, string, int) {
	t.Helper()

	return execRoot(t, ro, args...)
}

// TestEveryGetAndListLeafRedactsByDefault plants fake secrets in the answer
// of every apim and am get/list leaf: gctl prints none of them in any
// format, and neither does gctl-ro; gctl --show-secrets prints them.
func TestEveryGetAndListLeafRedactsByDefault(t *testing.T) {
	c := redact.NewCanaries()
	bodies := canaryBodies(c)

	var body atomic.Value

	srv := canaryServer(t, &body)
	roEnv(t, srv.URL)

	formats := [][]string{nil, {"-o", "table"}, {"-o", "json"}, {"-o", "yaml"}, {"-o", "id"}}
	inRO := cmdmeta.PathSet(NewRootCmdRO("test"))

	var ran, revealed []string

	for _, leaf := range readLeaves(t) {
		args := readLeafArgs(leaf)
		name := strings.Join(args, " ")

		// The first body shape the leaf runs with (exit 0) is the one it
		// decodes.
		shape := -1

		for i, b := range bodies {
			body.Store(b)

			if _, _, code := runLeaf(t, false, append(args, "-o", "json")...); code == 0 {
				shape = i

				break
			}
		}

		if shape < 0 {
			_, stderr, code := runLeaf(t, false, append(args, "-o", "json")...)
			t.Errorf("%s does not run against the fake: exit %d %.300s", name, code, stderr)

			continue
		}

		body.Store(bodies[shape])
		ran = append(ran, name)

		for _, format := range formats {
			for _, ro := range []bool{false, true} {
				if ro && !inRO[cmdmeta.RelPath(leaf)] {
					continue
				}

				stdout, stderr, _ := runLeaf(t, ro, append(append([]string{}, args...), format...)...)
				if leaked := c.FindIn(stdout + stderr); len(leaked) > 0 {
					t.Errorf("ro=%t %s %v leaks %d fake secrets", ro, name, format, len(leaked))
				}
			}
		}

		stdout, _, code := runLeaf(t, false, append(args, "-o", "json", "--show-secrets")...)
		if code != 0 {
			t.Errorf("%s --show-secrets: exit %d", name, code)
		}

		if len(c.FindIn(stdout)) > 0 {
			revealed = append(revealed, name)
		}
	}

	sort.Strings(ran)
	t.Logf("%d leaves ran, %d print a fake secret with --show-secrets", len(ran), len(revealed))

	if len(ran) < 60 {
		t.Errorf("only %d get/list leaves ran against the fake: %v", len(ran), ran)
	}

	// The leaves of the finding print the raw answer with --show-secrets.
	for _, want := range []string{"apim api get x-1", "apim api list", "apim application get x-1", "am app get x-1 --domain x-1"} {
		found := false

		for _, r := range revealed {
			if r == want {
				found = true
			}
		}

		if !found {
			t.Errorf("%q --show-secrets -o json does not print the fake secrets", want)
		}
	}

	if len(revealed)*2 < len(ran) {
		t.Errorf("--show-secrets reveals the answer on only %d of %d leaves", len(revealed), len(ran))
	}
}

// TestShowSecretsUnderAgentGoesToAFile: with GCTL_AGENT set, --show-secrets
// writes stdout to a new 0600 file and prints only {path, bytes}; stderr
// stays redacted.
func TestShowSecretsUnderAgentGoesToAFile(t *testing.T) {
	c := redact.NewCanaries()

	var body atomic.Value

	body.Store(canaryBodies(c)[0])
	srv := canaryServer(t, &body)
	roEnv(t, srv.URL)
	t.Setenv("GCTL_AGENT", "test-agent")

	stdout, stderr, code := runLeaf(t, false, "apim", "api", "get", "x-1", "-o", "json", "--show-secrets")
	if code != 0 || len(c.FindIn(stdout+stderr)) > 0 {
		t.Fatalf("exit %d; stdout and stderr must hold no fake secret: %q %q", code, stdout, stderr)
	}

	var got struct {
		Path  string `json:"path"`
		Bytes int    `json:"bytes"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil || got.Path == "" || got.Bytes == 0 {
		t.Fatalf("stdout must be {path, bytes}: %q (%v)", stdout, err)
	}

	if !strings.HasPrefix(got.Path, filepath.Join(os.Getenv("HOME"), ".gctl", "secrets")+string(os.PathSeparator)) ||
		!strings.Contains(stderr, got.Path) {
		t.Errorf("path %q is not under ~/.gctl/secrets or not named on stderr: %q", got.Path, stderr)
	}

	info, err := os.Stat(got.Path)
	if err != nil || info.Mode().Perm() != 0o600 || info.Size() != int64(got.Bytes) {
		t.Fatalf("file: %v mode %v", err, info)
	}

	data, _ := os.ReadFile(got.Path)
	if len(c.FindIn(string(data))) == 0 || !json.Valid(data) {
		t.Errorf("the file must hold the raw JSON answer")
	}

	// Without --show-secrets an agent's output is printed, redacted.
	stdout, _, code = runLeaf(t, false, "apim", "api", "get", "x-1", "-o", "json")
	if code != 0 || len(c.FindIn(stdout)) > 0 || !json.Valid([]byte(stdout)) {
		t.Errorf("exit %d, without --show-secrets the redacted JSON is printed: %q", code, stdout)
	}

	// A run that prints nothing leaves no file.
	files, _ := filepath.Glob(filepath.Join(os.Getenv("HOME"), ".gctl", "secrets", "*"))
	if len(files) != 1 {
		t.Errorf("want only the one output file, got %v", files)
	}
}

// TestShowSecretsErrorStaysRedactedForAgents: under GCTL_AGENT the error line
// is redacted even with --show-secrets; without an agent it is raw.
func TestShowSecretsErrorStaysRedactedForAgents(t *testing.T) {
	c := redact.NewCanaries()
	secret := c.Next()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message":"bad","configuration":{"clientSecret":"` + secret + `"}}`))
	}))
	t.Cleanup(srv.Close)
	roEnv(t, srv.URL)

	if _, stderr, code := runLeaf(t, false, "apim", "api", "get", "boom"); code == 0 || len(c.FindIn(stderr)) > 0 {
		t.Errorf("default: exit %d, the error line must be redacted: %q", code, stderr)
	}

	if _, stderr, code := runLeaf(t, false, "apim", "api", "get", "boom", "--show-secrets"); code == 0 || len(c.FindIn(stderr)) == 0 {
		t.Errorf("--show-secrets: exit %d, the error line must be raw: %q", code, stderr)
	}

	t.Setenv("GCTL_AGENT", "test-agent")

	stdout, stderr, code := runLeaf(t, false, "apim", "api", "get", "boom", "--show-secrets")
	if code == 0 || len(c.FindIn(stdout+stderr)) > 0 {
		t.Errorf("agent --show-secrets: exit %d, the error line must stay redacted: %q", code, stderr)
	}
}

// TestGctlRORefusesShowSecrets: gctl-ro has no --show-secrets; any form of
// it is a usage error (exit 2) before anything is sent.
func TestGctlRORefusesShowSecrets(t *testing.T) {
	var hits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	roEnv(t, srv.URL)

	for _, args := range [][]string{
		{"apim", "api", "get", "x-1", "--show-secrets"},
		{"--show-secrets=true", "am", "app", "list"},
		{"apim", "api", "list", "-o", "json", "--show-secrets=false"},
		{"ai", "version", "--show-secrets"},
	} {
		_, stderr, code := runLeaf(t, true, args...)
		if code != 2 || !strings.Contains(stderr, "show-secrets") {
			t.Errorf("gctl-ro %v: exit %d, want 2 and a message: %q", args, code, stderr)
		}
	}

	// After "--" it is an argument, not the flag.
	if asksShowSecrets([]string{"apim", "--", "--show-secrets"}) {
		t.Error(`"--show-secrets" after "--" is not the flag`)
	}

	if hits.Load() != 0 {
		t.Errorf("gctl-ro sent %d requests", hits.Load())
	}

	// gctl-ro does not list the flag; gctl lists it as an escalation.
	for _, ro := range []bool{false, true} {
		stdout, _, code := runLeaf(t, ro, "commands", "--json", "--prefix", "apim api get")

		var infos []cmdmeta.CommandInfo
		if err := json.Unmarshal([]byte(stdout), &infos); code != 0 || err != nil || len(infos) != 1 {
			t.Fatalf("ro=%t commands --json: exit %d %v", ro, code, err)
		}

		var flag *cmdmeta.FlagInfo

		for i := range infos[0].Flags {
			if infos[0].Flags[i].Name == showSecretsFlag {
				flag = &infos[0].Flags[i]
			}
		}

		switch {
		case ro && flag != nil:
			t.Error("gctl-ro must not list --show-secrets")
		case !ro && (flag == nil || flag.EscalatesTo != cmdmeta.TierDangerous || !flag.Inherited):
			t.Errorf("gctl must list --show-secrets as an inherited escalation to dangerous: %+v", flag)
		}
	}
}

// TestAgentOutputFailsClosed: when the file cannot be created, the write
// fails and nothing reaches stdout.
func TestAgentOutputFailsClosed(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	// ~/.gctl is a file: the secrets directory cannot be created.
	if err := os.WriteFile(filepath.Join(home, ".gctl"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errb bytes.Buffer

	a := &agentOutput{out: &out, on: func() bool { return true }, id: "apim-api-get"}

	if _, err := a.Write([]byte("secret")); err == nil {
		t.Fatal("want an error")
	}

	if _, err := a.Write([]byte("again")); err == nil || out.Len() != 0 {
		t.Fatalf("the second write must fail too and stdout stay empty: %v %q", err, out.String())
	}

	if a.finish(&errb) || errb.Len() != 0 {
		t.Error("nothing was written to a file: no note")
	}

	if findAgentOutput(&out) != nil {
		t.Error("a plain writer holds no agentOutput")
	}
}

// TestRedactWriterSwitch: the gctl writer redacts until its raw switch is on,
// and the printer layer follows it.
func TestRedactWriterSwitch(t *testing.T) {
	c := redact.NewCanaries()
	doc := map[string]any{"name": "a", "clientSecret": c.Next()}

	raw := false

	var buf bytes.Buffer

	f := &factory.Factory{IOStreams: factory.IOStreams{Out: &buf, Err: &buf}}
	f.IOStreams.Out = printer.NewRedactWriter(&buf, func() bool { return raw })

	p := printer.New(printer.FormatYAML, f.IOStreams.Out, &buf, false, false)
	if err := p.PrintDetail(doc); err != nil || len(c.FindIn(buf.String())) > 0 {
		t.Fatalf("redacted: %v %q", err, buf.String())
	}

	raw = true

	buf.Reset()

	if err := p.PrintDetail(doc); err != nil || len(c.FindIn(buf.String())) != 1 || printer.IsRO(f.IOStreams.Out) ||
		printer.WritesToRO(f.IOStreams.Out) {
		t.Fatalf("raw: %v %q", err, buf.String())
	}
}

// checkExportFileRefusals: an existing -f file needs --force; a symbolic
// link is refused even with it.
func checkExportFileRefusals(t *testing.T, dir, file string) {
	t.Helper()

	if _, _, code := runLeaf(t, false, "apim", "api", "export", "x-1", "-f", file); code != 2 {
		t.Errorf("an existing file: exit %d, want 2", code)
	}

	if _, _, code := runLeaf(t, false, "apim", "api", "export", "x-1", "-f", file, "--force", "-o", "yaml"); code != 0 {
		t.Errorf("--force: exit %d", code)
	}

	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}

	if _, _, code := runLeaf(t, false, "apim", "api", "export", "x-1", "-f", link, "--force"); code != 2 {
		t.Errorf("a symbolic link: exit %d, want 2", code)
	}
}

// TestExportToANamedFileKeepsValues: apim api export -f writes the real
// values to a new 0600 file (gctl) while stdout stays redacted; gctl-ro
// writes the redacted export; an existing path needs --force and a symbolic
// link is refused. A masked export sent back is refused before any write.
func TestExportToANamedFileKeepsValues(t *testing.T) {
	c := redact.NewCanaries()

	var body atomic.Value

	body.Store(canaryBodies(c)[0])
	srv := canaryServer(t, &body)
	roEnv(t, srv.URL)

	dir := t.TempDir()
	file := filepath.Join(dir, "api.json")

	stdout, stderr, code := runLeaf(t, false, "apim", "api", "export", "x-1", "-f", file)
	if code != 0 || len(c.FindIn(stdout+stderr)) > 0 || !strings.Contains(stderr, file) {
		t.Fatalf("exit %d, nothing secret printed and the path named: %q %q", code, stdout, stderr)
	}

	data, err := os.ReadFile(file)
	info, statErr := os.Stat(file)

	if err != nil || statErr != nil || info.Mode().Perm() != 0o600 || len(c.FindIn(string(data))) == 0 || !json.Valid(data) {
		t.Fatalf("the file must hold the raw JSON with mode 0600: %v %v", err, statErr)
	}

	checkExportFileRefusals(t, dir, file)

	roFile := filepath.Join(dir, "ro.json")
	if _, _, roCode := runLeaf(t, true, "apim", "api", "export", "x-1", "-f", roFile); roCode != 0 {
		t.Fatalf("gctl-ro -f: exit %d", roCode)
	}

	if data, err := os.ReadFile(roFile); err != nil || len(c.FindIn(string(data))) > 0 || !json.Valid(data) {
		t.Errorf("gctl-ro writes the redacted export: %v", err)
	}

	// The redacted stdout output, sent back as an API object, keeps the
	// stored values of the masked fields (read from the same API) and never
	// prints them; an export envelope with a mask is refused (keepmasked_test).
	masked, _, _ := runLeaf(t, false, "apim", "api", "export", "x-1")
	maskedFile := filepath.Join(dir, "masked.json")

	if err := os.WriteFile(maskedFile, []byte(masked), 0o600); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, code = runLeaf(t, false, "apim", "api", "update", "x-1", "-f", maskedFile)
	if code != 0 || !strings.Contains(stderr, "kept the stored value") || len(c.FindIn(stdout+stderr)) > 0 {
		t.Errorf("update from a masked get: exit %d, want 0 with the kept note and no secret: %q", code, stderr)
	}

	// -o wide-style columns stay redacted too.
	if stdout, _, code := runLeaf(t, false, "apim", "api", "list", "--wide"); code != 0 || len(c.FindIn(stdout)) > 0 {
		t.Errorf("apim api list --wide: exit %d or a fake secret", code)
	}
}
