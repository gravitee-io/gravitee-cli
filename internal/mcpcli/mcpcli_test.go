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

package mcpcli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
)

func TestParseDocumentJSONAndYAMLRegistersSecrets(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	j, err := ParseDocument([]byte(`{"upstreamAuth":{"type":"bearer","token":"json-token-0123456789"}}`))
	if err != nil || !strings.Contains(string(j), "json-token") {
		t.Fatalf("json: %v %s", err, j)
	}

	y, err := ParseDocument([]byte("extensions:\n  authHeaderValue: yaml-header-0123456789\n  endpoint: https://e.example.com\n"))
	if err != nil {
		t.Fatal(err)
	}

	var doc map[string]any
	if json.Unmarshal(y, &doc) != nil || doc["extensions"] == nil {
		t.Fatalf("yaml did not convert: %s", y)
	}

	for _, v := range []string{"json-token-0123456789", "yaml-header-0123456789"} {
		if aicmd.ScrubString(v) == v {
			t.Errorf("%s was not registered", v[:4])
		}
	}

	if aicmd.ScrubString("https://e.example.com") != "https://e.example.com" {
		t.Error("a non-secret value was registered")
	}

	for _, bad := range []string{"", "{not json", "- [a: b"} {
		if _, err := ParseDocument([]byte(bad)); clierr.Classify(err).Code != clierr.CodeUsage {
			t.Errorf("%q: err = %v, want usage", bad, err)
		}
	}
}

func TestRejectMaskedNamesThePaths(t *testing.T) {
	err := RejectMasked(json.RawMessage(`{"a":{"token":"********"},"b":["x","pre-********"]}`), "file")
	if err == nil || clierr.Classify(err).Code != clierr.CodeUsage || !strings.Contains(err.Error(), "/a/token") {
		t.Fatalf("err = %v", err)
	}

	if err := RejectMasked(json.RawMessage(`{"token":"secret://vault/x"}`), "file"); err != nil {
		t.Fatalf("a reference was refused: %v", err)
	}
}

func TestReadDocumentLimits(t *testing.T) {
	dir := t.TempDir()
	big := filepath.Join(dir, "big.json")

	if err := os.WriteFile(big, bytes.Repeat([]byte(" "), MaxFileBytes+2), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, p := range []string{"", filepath.Join(dir, "missing.json"), big} {
		if _, err := ReadDocument(p); clierr.Classify(err).Code != clierr.CodeUsage {
			t.Errorf("%q: err = %v", p, err)
		}
	}
}

func testFactory() (*factory.Factory, *bytes.Buffer) {
	out := &bytes.Buffer{}

	return &factory.Factory{IOStreams: factory.IOStreams{Out: out, Err: &bytes.Buffer{}, In: &bytes.Buffer{}}, OutputFormat: "json"}, out
}

func TestWriteFileRefusesSymlinksAndExistingFiles(t *testing.T) {
	dir := t.TempDir()
	f, out := testFactory()
	path := filepath.Join(dir, "x.json")

	if err := WriteFile(f, path, []byte(`{"a":1}`), false); err != nil {
		t.Fatal(err)
	}

	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 || !strings.Contains(out.String(), `"bytes"`) {
		t.Fatalf("mode %v, out %s", fi.Mode(), out.String())
	}

	if err := WriteFile(f, path, []byte(`{}`), false); clierr.Classify(err).Code != clierr.CodeUsage {
		t.Fatalf("existing: %v", err)
	}

	if err := WriteFile(f, path, []byte(`{"b":2}`), true); err != nil {
		t.Fatalf("--force: %v", err)
	}

	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(path, link); err != nil {
		t.Skip("symlinks unavailable")
	}

	if err := WriteFile(f, link, []byte(`{}`), true); clierr.Classify(err).Code != clierr.CodeUsage {
		t.Fatalf("symlink: %v", err)
	}
}

func TestReadStdinSecret(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	f, _ := testFactory()
	f.IOStreams.In = strings.NewReader("stdin-secret-0123456789\r\nignored\n")

	v, err := ReadStdinSecret(f, "x")
	if err != nil || v != "stdin-secret-0123456789" || aicmd.ScrubString(v) == v {
		t.Fatalf("v %q err %v", v, err)
	}

	f.IOStreams.In = strings.NewReader("\n")
	if _, err := ReadStdinSecret(f, "x"); clierr.Classify(err).Code != clierr.CodeUsage {
		t.Fatalf("empty stdin: %v", err)
	}
}

func TestPrintObjectTableSanitisesAndIDValidates(t *testing.T) {
	f, out := testFactory()
	f.OutputFormat = "table"

	if err := PrintObject(f, []byte(`{"id":"x","name":"a\u001b[2Jb\nc"}`), []Row{{Label: "NAME", Path: []string{"name"}}}); err != nil {
		t.Fatal(err)
	}

	if strings.Contains(out.String(), "\x1b") || strings.Count(out.String(), "\n") != 1 {
		t.Fatalf("table = %q", out.String())
	}

	f, out = testFactory()
	f.OutputFormat = "id"

	_ = PrintObject(f, []byte(`{"id":"bad id; rm"}`), nil)
	if out.Len() != 0 {
		t.Fatalf("an unsafe id was printed: %q", out.String())
	}
}

// Review SEC-WP3-08: --force used to keep an existing file's mode.
func TestWriteFileForceLeavesTheFile0600AndLeavesNoTemp(t *testing.T) {
	dir := t.TempDir()
	f, _ := testFactory()
	path := filepath.Join(dir, "exp.json")

	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil { //nolint:gosec // the test needs a 0644 file
		t.Fatal(err)
	}

	if err := WriteFile(f, path, []byte(`{"a":1}`), true); err != nil {
		t.Fatal(err)
	}

	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode after --force = %v (%v), want 0600", fi.Mode().Perm(), err)
	}

	if b, _ := os.ReadFile(path); !strings.Contains(string(b), `"a": 1`) {
		t.Fatalf("content = %s", b)
	}

	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("directory holds %d entries, want only the export", len(entries))
	}
}

// Review SEC-WP3-02: the mask check reaches arrays and nested objects.
func TestMaskedPathsAndRefuseMaskedMerge(t *testing.T) {
	doc := map[string]any{
		"draftArazzo": "header: Bearer ********",
		"definition": map[string]any{"inputSchema": map[string]any{"properties": map[string]any{
			"api_key": map[string]any{"type": "********"}}}},
		"list": []any{"ok", map[string]any{"x": "a********b"}},
		"fine": "no mask here",
	}

	got := strings.Join(MaskedPaths(doc), ",")
	if got != "/definition/inputSchema/properties/api_key/type,/draftArazzo,/list/1/x" {
		t.Fatalf("paths = %s", got)
	}

	err := RefuseMaskedMerge(doc, "the definition")
	if clierr.Classify(err).Code != clierr.CodeUsage || !strings.Contains(err.Error(), "/draftArazzo") {
		t.Fatalf("err = %v", err)
	}

	if err := RefuseMaskedMerge(map[string]any{"a": []any{"b"}}, "x"); err != nil {
		t.Fatalf("clean body refused: %v", err)
	}
}

func TestEndpointHostAndTransition(t *testing.T) {
	for in, want := range map[string]string{
		"https://user:pw@mcp.example.com:8443/mcp?api_key=k#f": "https://mcp.example.com:8443/mcp",
		"not a url": "(unparsable URL)",
		"":          "(none)",
	} {
		if got := Endpoint(in); got != want {
			t.Fatalf("Endpoint(%q) = %q, want %q", in, got, want)
		}
	}

	if Host("https://u:p@a.example.com/x") != "a.example.com" || Host("x") != "(unparsable URL)" {
		t.Fatal("Host")
	}

	if Transition("auth", "bearer", "bearer") != "auth: bearer (unchanged)" || Transition("auth", "none", "bearer") != "auth: none -> bearer" {
		t.Fatal("Transition")
	}

	if !strings.Contains(DeploymentStateNote("NEED_REDEPLOY"), "pending changes") || strings.Contains(DeploymentStateNote("DEPLOYED"), "pending") {
		t.Fatal("DeploymentStateNote")
	}
}

func TestHasKeylessPlanAndHasSecretKey(t *testing.T) {
	for _, tc := range []struct {
		doc  string
		want bool
	}{
		{`{"plans":[{"security":{"type":"KEYLESS"}}]}`, true},
		{`{"plans":[{"security":{"type":"API_KEY"}},{"security":{"type":"KEY_LESS"}}]}`, true},
		{`{"data":[{"security":{"type":"KEY_LESS"},"status":"CLOSED"}]}`, false},
		{`{"data":[{"security":{"type":"KEY_LESS"},"status":"PUBLISHED"}]}`, true},
		{`{"plans":[{"security":"KEY_LESS"}]}`, true},
		{`{"plans":[{"security":{"type":"API_KEY"}}]}`, false},
		{`{}`, false},
	} {
		if got := HasKeylessPlan(Object([]byte(tc.doc))); got != tc.want {
			t.Fatalf("HasKeylessPlan(%s) = %t", tc.doc, got)
		}
	}

	if !HasSecretKey(map[string]any{"extensions": map[string]any{"authHeaderValue": "x"}}) ||
		!HasSecretKey([]any{map[string]any{"token": "x"}}) || HasSecretKey(map[string]any{"endpoint": "x"}) {
		t.Fatal("HasSecretKey")
	}
}

// The small decoding and error helpers.
func TestHelpers(t *testing.T) {
	m := Object([]byte(`{"b":true,"n":3,"s":"x","mode":"PROXY"}`))

	if !Bool(m, "b") || Bool(m, "s") || Int(m, "n") != 3 || Int(m, "s") != 0 || Str(m, "n") != "3" || Str(m, "b") != "true" {
		t.Fatal("Bool/Int/Str")
	}

	if Path(AIM, "a", "b") != "{AIM}/a/b" || DeployItem("p1").Path != "{V2}/apis/p1/deployments" {
		t.Fatal("Path/DeployItem")
	}

	if RequireMode(m, "PROXY") != nil || clierr.Classify(RequireMode(m, "STUDIO")).Code != clierr.CodeUnsupported {
		t.Fatal("RequireMode")
	}

	if Changed(map[string]any{"a": 1}, map[string]any{"a": 1}) || !Changed("a", "b") {
		t.Fatal("Changed")
	}

	notFound := client.MapHTTPError(404, nil)
	if !IsNotFound(notFound) || IsNotFound(errors.New("x")) {
		t.Fatal("IsNotFound")
	}

	if ExpectGone(notFound, "x") != nil || clierr.Classify(ExpectGone(nil, "x")).Code != clierr.CodeConflict ||
		ExpectGone(client.MapHTTPError(500, nil), "x") == nil {
		t.Fatal("ExpectGone")
	}

	if firstPaths([]string{"1", "2", "3", "4", "5", "6"})[4] != "5" || len(firstPaths([]string{"1", "2", "3", "4", "5", "6"})) != 5 {
		t.Fatal("firstPaths")
	}
}

// Write.Run: a dry run prints the plan and calls nothing; an unchanged write
// prints "unchanged" and calls nothing; a confirmed write runs do; Deploy
// posts and reads the state back.
func TestWriteRunAndDeploy(t *testing.T) {
	var calls []string

	rec := client.NewRecordingClient(&client.FakeClient{
		GetFunc:  func(string) ([]byte, error) { return []byte(`{"deploymentState":"DEPLOYED"}`), nil },
		PostFunc: func(string, any) ([]byte, error) { return []byte(`{}`), nil },
	})

	newEnv := func() (*factory.Factory, *bytes.Buffer, *cobra.Command) {
		out := &bytes.Buffer{}
		f := &factory.Factory{
			Resolved:  &config.ResolvedContext{Name: "t", URL: "https://apim.example.com", Token: "t", Org: "DEFAULT", Env: "DEFAULT"},
			Client:    rec,
			IOStreams: factory.IOStreams{Out: out, Err: &bytes.Buffer{}, In: &bytes.Buffer{}}, OutputFormat: "json",
		}
		cmd := &cobra.Command{Use: "x"}
		AddFileFlag(cmd, new(string), "f")
		cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)

		return f, out, cmd
	}

	do := func() (aicmd.Action, error) {
		calls = append(calls, "do")

		return aicmd.Action{ID: "p1", Status: "done"}, nil
	}

	f, out, cmd := newEnv()
	w := &Write{F: f, Cmd: cmd, Opts: aicmd.ConfirmOpts{DryRun: true}, Items: []aicmd.PlanItem{DeployItem("p1")}, Notes: []string{"n"}}

	if err := w.Run(do); err != nil || len(calls) != 0 || !strings.Contains(out.String(), `"confirmToken"`) {
		t.Fatalf("dry run: %v, calls %v, out %s", err, calls, out.String())
	}

	f, out, cmd = newEnv()
	if err := (&Write{F: f, Cmd: cmd, ID: "p1", Unchanged: true}).Run(do); err != nil || len(calls) != 0 || !strings.Contains(out.String(), "unchanged") {
		t.Fatalf("unchanged: %v, out %s", err, out.String())
	}

	f, out, cmd = newEnv()
	if err := (&Write{F: f, Cmd: cmd, ID: "p1", Items: []aicmd.PlanItem{DeployItem("p1")}}).Run(do); err != nil || len(calls) != 1 || !strings.Contains(out.String(), `"done"`) {
		t.Fatalf("run: %v, calls %v, out %s", err, calls, out.String())
	}

	f, _, _ = newEnv()
	if state, err := Deploy(f, "p1", "label"); err != nil || state != "DEPLOYED" {
		t.Fatalf("Deploy = %q, %v", state, err)
	}
}

func TestAuthTypeReadsAnAbsentAuthAsNone(t *testing.T) {
	cases := []struct {
		stored map[string]any
		want   string
	}{
		{nil, "none"},
		{map[string]any{}, "none"},
		{map[string]any{"apiKeyHeader": "X-API-Key"}, "none"},
		{map[string]any{"type": "basic"}, "basic"},
	}

	for _, c := range cases {
		if got := AuthType(c.stored); got != c.want {
			t.Errorf("AuthType(%v) = %q, want %q", c.stored, got, c.want)
		}
	}

	for in, want := range map[string]string{"": "none", "none": "none", "passthrough": "none", "bearer": "bearer", "api-key": "api-key"} {
		if got := ProxyAuthType(in); got != want {
			t.Errorf("ProxyAuthType(%q) = %q, want %q", in, got, want)
		}
	}
}

// SEC-WP3C1-02: HintID keeps a printable id and replaces anything a shell
// would read differently.
func TestHintIDKeepsOnlyPrintableIDs(t *testing.T) {
	for id, want := range map[string]string{
		"src-1": "src-1", "mcp-tool.a_b": "mcp-tool.a_b", "x'; rm -rf ~": "<id>", "a b": "<id>", "-rf": "<id>", "": "<id>", "$(id)": "<id>",
	} {
		if got := HintID(id, "<id>"); got != want {
			t.Errorf("HintID(%q) = %q, want %q", id, got, want)
		}
	}
}
