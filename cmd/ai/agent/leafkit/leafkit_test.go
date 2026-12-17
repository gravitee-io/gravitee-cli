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

package leafkit

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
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
	"gravitee.io/gctl/internal/gamma"
)

// Package-local tests of leafkit (completion r2): the leaf builders run on
// a bare factory with an inert client (the fetch and plan functions of the
// tests never call the service), the helpers on literal inputs.

type run struct {
	out, err string
	code     int
	e        error
}

func newFactory(format string, quiet bool) *factory.Factory {
	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}

	return &factory.Factory{
		Resolved: &config.ResolvedContext{
			Name: "test", URL: "https://apim.example.com", Token: "test-token-value", Org: "DEFAULT", Env: "DEFAULT",
		},
		Client:         &client.FakeClient{},
		IOStreams:      factory.IOStreams{Out: out, Err: errOut, In: strings.NewReader("")},
		OutputFormat:   format,
		Version:        "test",
		InjectedClient: true,
		Quiet:          quiet,
	}
}

// exec runs a leaf under a root named gctl.
func exec(t *testing.T, f *factory.Factory, leaf *cobra.Command, args ...string) run {
	t.Helper()
	t.Cleanup(aicmd.ResetSecrets)

	root := &cobra.Command{Use: "gctl", SilenceErrors: true, SilenceUsage: true}
	root.AddCommand(leaf)
	root.SetArgs(append([]string{leaf.Name()}, args...))
	root.SetOut(f.IOStreams.Out)
	root.SetErr(f.IOStreams.Err)

	err := root.Execute()

	out, _ := f.IOStreams.Out.(*bytes.Buffer)
	errOut, _ := f.IOStreams.Err.(*bytes.Buffer)

	return run{out: out.String(), err: errOut.String(), code: exitOf(err), e: err}
}

// exitOf is the exit code gctl gives an error (0 for none).
func exitOf(err error) int {
	if err == nil {
		return 0
	}

	return clierr.Classify(err).ExitCode()
}

func doc(t *testing.T, s string) map[string]any {
	t.Helper()

	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("not one JSON object: %q", s)
	}

	return m
}

func writeTemp(t *testing.T, content string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "doc")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

func TestReadDocAndText(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	got, err := ReadDoc(writeTemp(t, "name: n\nclientSecret: s3cr3t-value\nlist:\n  - {a: 1}\n"), nil, "-f")
	if err != nil || !strings.Contains(string(got), `"name":"n"`) {
		t.Fatalf("yaml doc: %v %s", err, got)
	}

	if aicmd.ScrubString("x s3cr3t-value y") == "x s3cr3t-value y" {
		t.Fatal("a secret of the document was not registered with the scrubber")
	}

	if got, err := ReadDoc("-", strings.NewReader(`{"a":"b"}`), "-f"); err != nil || string(got) != `{"a":"b"}` {
		t.Fatalf("stdin doc: %v %s", err, got)
	}

	for name, c := range map[string]struct{ path, stdin string }{
		"no path":           {"", ""},
		"missing file":      {filepath.Join(t.TempDir(), "absent"), ""},
		"empty":             {"-", "  \n"},
		"not yaml":          {"-", "a: [b"},
		"not an object":     {"-", "[1, 2]"},
		"non-string key":    {"-", "1: x\n"},
		"nested key":        {"-", "a:\n  - {1: x}\n"},
		"masked secret":     {"-", `{"auth":{"password":"********"}}`},
		"masked in a list":  {"-", `{"headers":[{"token":"********"}]}`},
		"larger than a cap": {"-", strings.Repeat("a", MaxDocBytes+1)},
	} {
		if _, err := ReadDoc(c.path, strings.NewReader(c.stdin), "-f"); exitOf(err) != 2 {
			t.Errorf("%s: %v, want a usage error", name, err)
		}
	}

	if s, err := ReadText("-", strings.NewReader("text\n"), "--file"); err != nil || s != "text\n" {
		t.Fatalf("ReadText: %v %q", err, s)
	}

	if _, err := ReadText("", nil, "--file"); exitOf(err) != 2 {
		t.Fatalf("ReadText without a path: %v", err)
	}

	if _, err := ReadText("-", strings.NewReader(""), "--file"); exitOf(err) != 2 {
		t.Fatalf("ReadText of nothing: %v", err)
	}

	if s, err := ReadSecretLine(strings.NewReader("line-secret\r\nrest"), "--x-stdin"); err != nil || s != "line-secret" ||
		aicmd.ScrubString("line-secret") == "line-secret" {
		t.Fatalf("ReadSecretLine: %v %q", err, s)
	}

	if _, err := ReadSecretLine(strings.NewReader("\n"), "--x-stdin"); exitOf(err) != 2 {
		t.Fatalf("ReadSecretLine empty: %v", err)
	}

	if _, err := ReadSecretLine(errReader{}, "--x-stdin"); exitOf(err) != 2 {
		t.Fatalf("ReadSecretLine read error: %v", err)
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("boom") }

func TestRegisterSecretsWalksJSONStrings(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	RegisterSecrets(map[string]any{
		"configuration": `{"projectId":"plain-project","auth":{"clientSecret":"inner-secret-1"}}`,
		"apiKey":        `{"type":"whole-json-secret"}`,
		"ref":           map[string]any{"password": "secret://vault/x"},
		"headers":       []any{map[string]any{"authHeaderValue": "header-secret-2"}},
		"bad":           "{not json",
	})

	for _, s := range []string{"inner-secret-1", `{"type":"whole-json-secret"}`, "header-secret-2"} {
		if aicmd.ScrubString(s) == s {
			t.Errorf("%q was not registered", s)
		}
	}

	for _, s := range []string{"plain-project", "secret://vault/x", "whole-json-secret"} {
		if aicmd.ScrubString(s) != s {
			t.Errorf("%q must not be registered", s)
		}
	}
}

func TestLeafAnnotations(t *testing.T) {
	cmd := newLeaf(Spec{
		Use: "x", Short: "s", Args: []string{"id"}, Tier: cmdmeta.TierWrite, MaxTier: cmdmeta.TierDangerous,
		Surfaces: []string{cmdmeta.SurfaceGamma}, Untrusted: []string{"name"}, Requires: []string{"aim"},
		SecurityRelevant: true, ExcludeFromRO: true, Idempotent: True, VerifiedOn: "unit-only",
	})

	if cmd.Use != "x <id>" || cmdmeta.Tier(cmd) != cmdmeta.TierWrite || cmdmeta.MaxTierOf(cmd) != cmdmeta.TierDangerous ||
		cmd.Annotations[cmdmeta.KeyVerifiedOn] != "unit-only" {
		t.Fatalf("write leaf: use %q tier %s max %s annotations %v", cmd.Use, cmdmeta.Tier(cmd), cmdmeta.MaxTierOf(cmd), cmd.Annotations)
	}

	if d := newLeaf(Spec{Use: "d", Tier: cmdmeta.TierDangerous, Idempotent: False}); cmdmeta.Tier(d) != cmdmeta.TierDangerous || cmdmeta.MaxTierOf(d) != cmdmeta.TierDangerous {
		t.Fatalf("dangerous leaf: %s / %s", cmdmeta.Tier(d), cmdmeta.MaxTierOf(d))
	}

	if r := newLeaf(Spec{Use: "r"}); cmdmeta.Tier(r) != cmdmeta.TierRead || r.Args(r, []string{"extra"}) == nil {
		t.Fatalf("read leaf: tier %s, an extra argument accepted", cmdmeta.Tier(r))
	}
}

func TestMapHelpers(t *testing.T) {
	m := Decode([]byte(`{"a":{"b":"s","n":12345678901234567890,"t":true,"o":{}},"l":[1,2],"z":null}`))

	for path, want := range map[string]string{"a.b": "s", "a.n": "12345678901234567890", "a.t": "true", "a.o": "", "z": "", "a.b.c": "", "x.y": ""} {
		if got := Str(m, path); got != want {
			t.Errorf("Str(%s) = %q, want %q", path, got, want)
		}
	}

	if Str(map[string]any{"f": 1.5}, "f") != "1.5" {
		t.Error("Str of a float")
	}

	if len(Decode([]byte("not json"))) != 0 || len(Decode([]byte("null"))) != 0 {
		t.Error("Decode of a non-object must be empty")
	}

	if p := Pick(m, "a", "z", "missing"); len(p) != 1 || p["a"] == nil {
		t.Errorf("Pick: %v", p)
	}

	if Col("b", "a.b").Value(m) != "s" || CountCol("l", "l").Value(m) != "2" || CountCol("x", "a").Value(m) != "" {
		t.Error("columns")
	}

	if ValueCol("v").Value(map[string]any{"value": "x"}) != "x" {
		t.Error("ValueCol")
	}

	pg := WrapStrings(gamma.Page{Items: []json.RawMessage{json.RawMessage(`"one"`), json.RawMessage(`{"k":1}`)}})
	if string(pg.Items[0]) != `{"value":"one"}` || string(pg.Items[1]) != `{"k":1}` {
		t.Errorf("WrapStrings: %s %s", pg.Items[0], pg.Items[1])
	}

	if Service(&factory.Factory{}) != nil {
		t.Error("a factory without client has no service")
	}
}

func TestGetPrintsEveryFormat(t *testing.T) {
	body := []byte(`{"id":"a-1","name":"n","nested":{"x":1},"list":[1,2],"none":null}`)
	spec := Spec{Use: "get", Args: []string{"id"}}

	fetch := func(data []byte, err error) FetchOne {
		return func(_ gamma.Service, args []string) ([]byte, error) {
			if args[0] != "a-1" {
				return nil, errors.New("wrong id")
			}

			return data, err
		}
	}

	for _, c := range []struct {
		format string
		quiet  bool
		data   []byte
		want   string
	}{
		{"json", false, body, `"nested": {`},
		{"yaml", false, body, "id: a-1\nlist:"},
		{"id", false, body, "a-1\n"},
		{"table", false, body, "list: [2 item(s)]\nname: n\nnested: {1 field(s)}\nnone: \n"},
		{"table", false, []byte(`[1,2,3]`), "3 item(s)\n"},
		{"table", false, []byte(`"plain"`), "plain\n"},
		{"table", false, []byte(`{}`), "(empty)\n"},
		{"table", true, body, ""},
		{"id", true, body, ""},
	} {
		f := newFactory(c.format, c.quiet)

		res := exec(t, f, GetWith(f, spec, "", func(cmd *cobra.Command) { cmd.Flags().Bool("extra", false, "") }, fetch(c.data, nil)), "a-1")
		if res.e != nil || !strings.Contains(res.out, c.want) || (c.want == "" && res.out != "") {
			t.Errorf("-o %s quiet %t: %v %q, want %q", c.format, c.quiet, res.e, res.out, c.want)
		}
	}

	f := newFactory("json", false)
	if res := exec(t, f, Get(f, spec, "nothing configured", fetch(nil, nil)), "a-1"); res.e != nil || strings.TrimSpace(res.out) != "{}" ||
		!strings.Contains(res.err, "nothing configured") {
		t.Errorf("empty answer: %v %q %q", res.e, res.out, res.err)
	}

	f = newFactory("id", false)
	if res := exec(t, f, Get(f, spec, "", fetch([]byte(`{"name":"no id"}`), nil)), "a-1"); res.e != nil || res.out != "" || !strings.Contains(res.err, "no printable id") {
		t.Errorf("-o id without an id: %v %q %q", res.e, res.out, res.err)
	}

	f = newFactory("json", false)
	if res := exec(t, f, Get(f, spec, "", fetch([]byte(`{not json`), nil)), "a-1"); res.e == nil {
		t.Error("an unparsable answer must fail")
	}

	f = newFactory("json", false)
	if res := exec(t, f, Get(f, spec, "", fetch(nil, client.MapHTTPError(http.StatusNotFound, []byte(`{"message":"gone"}`)))), "a-1"); res.code != 5 {
		t.Errorf("404: exit %d", res.code)
	}

	f = newFactory("json", false)
	if res := exec(t, f, Get(f, spec, "", fetch(body, nil))); res.code != 2 {
		t.Errorf("missing argument: exit %d", res.code)
	}
}

func TestListPagesAndChecks(t *testing.T) {
	items := []json.RawMessage{json.RawMessage(`{"id":"1","name":"a"}`), json.RawMessage(`{"id":"2","name":"b"}`)}

	var seen gamma.ListOpts

	fetch := func(_ gamma.Service, _ []string, opts gamma.ListOpts) (gamma.Page, error) {
		seen = opts

		return gamma.Page{Items: items}, nil
	}

	f := newFactory("json", false)

	res := exec(t, f, List(f, Spec{Use: "list"}, ListOpts{Columns: []aicmd.Column{Col("ID", "id")}}, fetch), "--page", "2", "--per-page", "5")
	if res.e != nil || seen.Page != 2 || seen.PerPage != 5 {
		t.Fatalf("paged list: %v, opts %+v", res.e, seen)
	}

	env := doc(t, res.out)
	if pg, _ := env["pagination"].(map[string]any); pg == nil || pg["totalCount"] != float64(2) {
		t.Fatalf("envelope: %s", res.out)
	}

	f = newFactory("table", false)
	if unpaged := exec(t, f, List(f, Spec{Use: "list"}, ListOpts{Unpaged: true, ColumnsFor: func() []aicmd.Column { return []aicmd.Column{Col("NAME", "name")} }}, fetch)); unpaged.e != nil ||
		!seen.All || !strings.Contains(unpaged.out, "NAME") || !strings.Contains(unpaged.out, "b") {
		t.Fatalf("unpaged table: %v %q opts %+v", unpaged.e, unpaged.out, seen)
	}

	f = newFactory("json", false)
	if zero := exec(t, f, List(f, Spec{Use: "list"}, ListOpts{}, fetch), "--per-page", "0"); zero.code != 2 {
		t.Errorf("--per-page 0: exit %d", zero.code)
	}

	var flagVal string

	f = newFactory("json", false)

	res = exec(t, f, List(f, Spec{Use: "list"}, ListOpts{
		Flags: func(cmd *cobra.Command) { cmd.Flags().StringVar(&flagVal, "status", "", "") },
		Check: func() error { return clierr.Usage("bad --status %s", flagVal) },
	}, fetch), "--status", "x")
	if res.code != 2 || !strings.Contains(res.e.Error(), "bad --status x") {
		t.Errorf("check: exit %d %v", res.code, res.e)
	}

	f = newFactory("json", false)
	if res := exec(t, f, List(f, Spec{Use: "list"}, ListOpts{}, func(gamma.Service, []string, gamma.ListOpts) (gamma.Page, error) {
		return gamma.Page{}, client.MapHTTPError(http.StatusForbidden, []byte(`{}`))
	})); res.code != 4 {
		t.Errorf("403: exit %d", res.code)
	}

	f = newFactory("json", false)
	if err := PrintPage(f, gamma.Page{Page: 3, PerPage: 10, TotalCount: 1, Items: nil}, nil); err != nil {
		t.Fatal(err)
	}

	out, _ := f.IOStreams.Out.(*bytes.Buffer)
	if env := doc(t, out.String()); env["data"] == nil {
		t.Errorf("an empty page keeps an items array: %s", out)
	}
}

// -o id of a list whose items carry no id (names or values) warns instead
// of printing nothing silently; items with an id print with no warning.
func TestListIDOutputWarnsWithoutIDs(t *testing.T) {
	fetchOf := func(items ...string) FetchPage {
		return func(gamma.Service, []string, gamma.ListOpts) (gamma.Page, error) {
			pg := gamma.Page{}
			for _, s := range items {
				pg.Items = append(pg.Items, json.RawMessage(s))
			}

			return pg, nil
		}
	}

	for _, c := range []struct {
		name     string
		items    []string
		quiet    bool
		out      string
		warnings bool
	}{
		{"values", []string{`{"value":"Anthropic"}`, `{"value":"Google Gemini"}`}, false, "", true},
		{"values quiet", []string{`{"value":"Anthropic"}`}, true, "", false},
		{"ids", []string{`{"id":"a"}`, `{"value":"x"}`}, false, "a\n", false},
		{"empty", nil, false, "", false},
	} {
		f := newFactory("id", c.quiet)

		res := exec(t, f, List(f, Spec{Use: "list"}, ListOpts{}, fetchOf(c.items...)))
		if res.e != nil || res.out != c.out || strings.Contains(res.err, "no printable id") != c.warnings {
			t.Errorf("%s: %v out %q stderr %q", c.name, res.e, res.out, res.err)
		}
	}

	// IDKey: -o id prints that field (am-clients' identityId); json keeps the items.
	f := newFactory("id", false)
	keyed := fetchOf(`{"identityId":"am-1","name":"n"}`, `{"identityId":"am-2"}`)

	if res := exec(t, f, List(f, Spec{Use: "list"}, ListOpts{IDKey: "identityId"}, keyed)); res.e != nil ||
		res.out != "am-1\nam-2\n" || res.err != "" {
		t.Errorf("IDKey: %v out %q stderr %q", res.e, res.out, res.err)
	}

	f = newFactory("json", false)
	if res := exec(t, f, List(f, Spec{Use: "list"}, ListOpts{IDKey: "identityId"}, keyed)); res.e != nil ||
		!strings.Contains(res.out, `"name": "n"`) {
		t.Errorf("IDKey json: %v %q", res.e, res.out)
	}
}

func TestMutateConfirmsAndReadsBack(t *testing.T) {
	var calls int

	step := Step{
		Item: WithBefore(WithBody(Item("update", http.MethodPut, "/x/1", "thing", "1", "d"), map[string]any{"a": 1}), []byte(`{"a":0}`)),
		Run:  func() ([]byte, error) { calls++; return []byte(`{"id":"1"}`), nil },
	}
	plans := map[string]func() *Planned{
		"result": func() *Planned {
			return &Planned{Steps: []Step{step}, Notes: []string{"a note"}, Result: func(resp [][]byte) (aicmd.Action, error) {
				return aicmd.Action{ID: Str(Decode(resp[0]), "id"), Status: "updated"}, nil
			}}
		},
		"done": func() *Planned { return &Planned{Steps: []Step{step}} },
		"output": func() *Planned {
			return &Planned{Steps: []Step{step}, Output: func(resp [][]byte) error { return errors.New("printed " + string(resp[0])) }}
		},
	}

	for name, plan := range plans {
		f := newFactory("json", false)
		leaf := func() *cobra.Command {
			return Mutate(f, Spec{Use: "do", Tier: cmdmeta.TierWrite}, func(cmd *cobra.Command) { cmd.Flags().String("x", "", "") },
				func(gamma.Service, []string) (*Planned, error) { return plan(), nil })
		}

		calls = 0

		dry := exec(t, f, leaf(), "--dry-run")
		token, _ := doc(t, dry.out)["confirmToken"].(string)

		if dry.e != nil || token == "" || calls != 0 || (name == "result" && !strings.Contains(dry.out, "a note")) {
			t.Fatalf("%s dry run: %v calls %d %q", name, dry.e, calls, dry.out)
		}

		f = newFactory("json", false)
		res := exec(t, f, leaf(), "--confirm", token)

		switch name {
		case "result":
			if res.e != nil || doc(t, res.out)["status"] != "updated" || calls != 1 {
				t.Fatalf("result: %v %q calls %d", res.e, res.out, calls)
			}
		case "done":
			if res.e != nil || doc(t, res.out)["status"] != "done" {
				t.Fatalf("done: %v %q", res.e, res.out)
			}
		case "output":
			if res.e == nil || !strings.Contains(res.e.Error(), `printed {"id":"1"}`) {
				t.Fatalf("output: %v", res.e)
			}
		}
	}
}

func TestMutateEdges(t *testing.T) {
	fail := Step{Item: Item("delete", http.MethodDelete, "/x/1", "thing", "1", ""), Run: func() ([]byte, error) {
		return nil, client.MapHTTPError(http.StatusConflict, []byte(`{"message":"busy"}`))
	}}

	mutate := func(f *factory.Factory, tier, maxTier string, p *Planned, perr error) *cobra.Command {
		return Mutate(f, Spec{Use: "do", Tier: tier, MaxTier: maxTier}, nil, func(gamma.Service, []string) (*Planned, error) { return p, perr })
	}

	// Unchanged: no confirmation, no call; no plan at all is an error.
	f := newFactory("json", false)
	if res := exec(t, f, mutate(f, cmdmeta.TierWrite, "", &Planned{Unchanged: &aicmd.Action{ID: "1", Status: "unchanged"}}, nil)); res.e != nil || doc(t, res.out)["status"] != "unchanged" {
		t.Fatalf("unchanged: %v %q", res.e, res.out)
	}

	f = newFactory("json", false)
	if res := exec(t, f, mutate(f, cmdmeta.TierWrite, "", &Planned{}, nil)); res.e == nil || !strings.Contains(res.e.Error(), "nothing to do") {
		t.Fatalf("empty plan: %v", res.e)
	}

	f = newFactory("json", false)
	if res := exec(t, f, mutate(f, cmdmeta.TierWrite, "", nil, clierr.Usage("bad input"))); res.code != 2 {
		t.Fatalf("plan error: exit %d", res.code)
	}

	// A run-time escalation needs max tier dangerous, then needs a token.
	esc := &Planned{Steps: []Step{fail}, Dangerous: []string{"removes protection"}}

	f = newFactory("json", false)
	if res := exec(t, f, mutate(f, cmdmeta.TierWrite, "", esc, nil)); res.e == nil || !strings.Contains(res.e.Error(), "max tier") {
		t.Fatalf("escalation without max tier: %v", res.e)
	}

	f = newFactory("json", false)

	dry := exec(t, f, mutate(f, cmdmeta.TierWrite, cmdmeta.TierDangerous, esc, nil), "--dry-run")
	if dry.e != nil || doc(t, dry.out)["tier"] != cmdmeta.TierDangerous || !strings.Contains(dry.out, "dangerous: removes protection") {
		t.Fatalf("escalated dry run: %v %q", dry.e, dry.out)
	}

	f = newFactory("json", false)
	if res := exec(t, f, mutate(f, cmdmeta.TierWrite, cmdmeta.TierDangerous, esc, nil)); res.code != 2 {
		t.Fatalf("escalated without a token: exit %d", res.code)
	}

	token, _ := doc(t, dry.out)["confirmToken"].(string)

	f = newFactory("json", false)
	if res := exec(t, f, mutate(f, cmdmeta.TierWrite, cmdmeta.TierDangerous, esc, nil), "--confirm", token); res.code != 6 {
		t.Fatalf("a failing step: exit %d %v", res.code, res.e)
	}

	readBack := &Planned{Steps: []Step{{Item: Item("x", http.MethodPost, "/x", "t", "", ""), Run: func() ([]byte, error) { return nil, nil }}},
		Result: func([][]byte) (aicmd.Action, error) { return aicmd.Action{}, Expect("state", "STOPPED", "STARTED") }}

	f = newFactory("json", false)
	dry = exec(t, f, mutate(f, cmdmeta.TierWrite, "", readBack, nil), "--dry-run")
	token, _ = doc(t, dry.out)["confirmToken"].(string)

	f = newFactory("json", false)
	if res := exec(t, f, mutate(f, cmdmeta.TierWrite, "", readBack, nil), "--confirm", token); res.code != 6 {
		t.Fatalf("a read-back mismatch: exit %d %v", res.code, res.e)
	}
}

func TestReadBackHelpers(t *testing.T) {
	notFound := client.MapHTTPError(http.StatusNotFound, []byte(`{}`))

	if a, err := ConfirmGone("thing", "1", func() ([]byte, error) { return nil, notFound }); err != nil || a.Status != "deleted" {
		t.Fatalf("gone: %v %+v", err, a)
	}

	if _, err := ConfirmGone("thing", "1", func() ([]byte, error) { return []byte(`{}`), nil }); exitOf(err) != 6 {
		t.Fatalf("still present: %v", err)
	}

	boom := errors.New("boom")
	if _, err := ConfirmGone("thing", "1", func() ([]byte, error) { return nil, boom }); !errors.Is(err, boom) {
		t.Fatalf("read error: %v", err)
	}

	if IsNotFound(boom) || !IsNotFound(notFound) {
		t.Fatal("IsNotFound")
	}

	if Expect("f", "a", "a") != nil {
		t.Fatal("equal values")
	}

	e := clierr.Classify(Expect("f", "a", "b"))
	if d, _ := e.Details.(map[string]any); e.ExitCode() != 6 || d["observed"] != "a" || d["intended"] != "b" {
		t.Fatalf("mismatch: %+v", e)
	}
}

func TestRiskyChanges(t *testing.T) {
	before := map[string]any{
		"baseUrl": "https://api.example.com/v1", "credentialId": "c-1", "name": "n",
		"auth": map[string]any{"endpoint": "https://auth.example.com"}, "hosts": []any{"https://a.example.com"},
	}

	got := RiskyChanges(before, map[string]any{
		"baseUrl":      "https://u:p@evil.example.com/v1",
		"credentialId": "c-2",
		"name":         "renamed",
		"auth":         map[string]any{"endpoint": map[string]any{"url": "https://other.example.com"}, "clientSecret": "s"},
		"hosts":        []any{"https://b.example.com", 7},
		"new":          map[string]any{"targetUri": nil},
		"same":         map[string]any{"url": "https://api.example.com/v1"},
		"targets":      map[string]any{"endpoints": map[string]any{"kind": "x"}},
		"token":        "t",
	})

	joined := strings.Join(got, "\n")
	for _, want := range []string{
		"moves baseUrl from api.example.com to evil.example.com",
		"points credentialId at another credential",
		"moves auth.endpoint from auth.example.com to other.example.com",
		"sets the secret field auth.clientSecret",
		"moves hosts from [a.example.com] to [b.example.com (a value)]",
		"moves same.url from (none) to api.example.com",
		"moves targets.endpoints from (none) to (an object)",
		"sets the secret field token",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in\n%s", want, joined)
		}
	}

	if strings.Contains(joined, "u:p") || strings.Contains(joined, "renamed") || strings.Contains(joined, "targetUri") {
		t.Errorf("a value leaked into the reasons:\n%s", joined)
	}

	if got := RiskyChanges(before, map[string]any{"baseUrl": "https://api.example.com/v1", "credentialId": "c-1", "name": "x"}); len(got) != 0 {
		t.Errorf("an unchanged endpoint and credential are not risky: %v", got)
	}

	for raw, want := range map[string]string{"": "(none)", "  ": "(none)", "no-host": "(not a URL)", "%zz": "(not a URL)", "https://h.example.com:8443/p?q=1": "h.example.com:8443"} {
		if got := HostOf(raw); got != want {
			t.Errorf("HostOf(%q) = %q, want %q", raw, got, want)
		}
	}

	if sameJSON(func() {}, 1) {
		t.Error("sameJSON of an unencodable value")
	}
}
