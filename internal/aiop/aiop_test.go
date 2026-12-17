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

package aiop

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
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/redact"
)

func testFactory(format string) (*factory.Factory, *bytes.Buffer, *bytes.Buffer) {
	out, errb := &bytes.Buffer{}, &bytes.Buffer{}

	return &factory.Factory{
		Resolved:     &config.ResolvedContext{Name: "test", URL: "https://apim.example.com", Org: "DEFAULT", Env: "DEFAULT"},
		IOStreams:    factory.IOStreams{Out: out, Err: errb, In: strings.NewReader("")},
		OutputFormat: format,
		Version:      "test",
	}, out, errb
}

func exitOf(err error) int {
	var ce *clierr.Error
	if errors.As(err, &ce) {
		return ce.ExitCode()
	}

	return clierr.Classify(err).ExitCode()
}

func TestReadJSONFromFileAndStdin(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	dir := t.TempDir()
	obj := filepath.Join(dir, "o.json")
	arr := filepath.Join(dir, "a.json")
	bad := filepath.Join(dir, "bad.json")

	for p, body := range map[string]string{obj: `{"name":"x","n":1}`, arr: `[1,2]`, bad: `{`} {
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if m, err := ReadObject(obj, nil); err != nil || m["name"] != "x" || m["n"] != json.Number("1") {
		t.Fatalf("ReadObject: %v %v", m, err)
	}

	if m, err := ReadObject("-", strings.NewReader(`{"a":true}`)); err != nil || m["a"] != true {
		t.Fatalf("ReadObject stdin: %v %v", m, err)
	}

	if l, err := ReadArray(arr, nil); err != nil || len(l) != 2 {
		t.Fatalf("ReadArray: %v %v", l, err)
	}

	for name, err := range map[string]error{
		"object is an array": func() error { _, e := ReadObject(arr, nil); return e }(),
		"array is an object": func() error { _, e := ReadArray(obj, nil); return e }(),
		"null object":        func() error { _, e := ReadObject("-", strings.NewReader(`null`)); return e }(),
		"invalid":            func() error { _, e := ReadJSON(bad, nil); return e }(),
		"missing":            func() error { _, e := ReadJSON(filepath.Join(dir, "none.json"), nil); return e }(),
		"no path":            func() error { _, e := ReadJSON("", nil); return e }(),
		"too large":          func() error { _, e := ReadJSON("-", strings.NewReader(strings.Repeat(" ", MaxBodyBytes+1))); return e }(),
		"array bad input":    func() error { _, e := ReadArray(bad, nil); return e }(),
		"object bad input":   func() error { _, e := ReadObject(bad, nil); return e }(),
	} {
		if exitOf(err) != 2 {
			t.Errorf("%s: exit %d (%v), want 2", name, exitOf(err), err)
		}
	}
}

// Strings under a secret key, at any depth, are registered with the
// scrubber; references and public values are not.
func TestRegisterSecretsWalksTheDocument(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	secret := "s3cr3t-value-for-the-scrubber"
	public := "a-public-description-value"

	RegisterSecrets(map[string]any{
		"description": public,
		"nested":      []any{map[string]any{"clientSecret": secret}},
		"password":    "secret://vault/x",
	})

	if got := aicmd.ScrubString("x " + secret + " y"); strings.Contains(got, secret) {
		t.Fatal("the nested secret was not registered")
	}

	if got := aicmd.ScrubString(public); got != public {
		t.Fatal("a public value was registered")
	}
}

func TestDecodeHelpers(t *testing.T) {
	if m, err := Decode([]byte(`null`)); err != nil || m == nil || len(m) != 0 {
		t.Fatalf("Decode(null): %v %v", m, err)
	}

	if _, err := Decode([]byte(`[`)); exitOf(err) == 0 {
		t.Fatal("Decode of bad JSON succeeded")
	}

	if l, err := DecodeArray([]byte(`[{"id":"a"}]`)); err != nil || l[0]["id"] != "a" {
		t.Fatalf("DecodeArray: %v %v", l, err)
	}

	if _, err := DecodeArray([]byte(`{}`)); err == nil {
		t.Fatal("DecodeArray of an object succeeded")
	}

	if r, err := RawArray([]byte(`null`)); err != nil || r == nil || len(r) != 0 {
		t.Fatalf("RawArray(null): %v %v", r, err)
	}

	if _, err := RawArray([]byte(`{}`)); err == nil {
		t.Fatal("RawArray of an object succeeded")
	}
}

func TestStrAndCol(t *testing.T) {
	m, _ := Decode([]byte(`{"a":{"b":"x","n":2,"t":true,"o":{}},"f":1.5}`))

	for path, want := range map[string]string{"a.b": "x", "a.n": "2", "a.t": "true", "a.o": "", "a.b.c": "", "z": "", "f": "1.5"} {
		if got := Str(m, path); got != want {
			t.Errorf("Str(%s) = %q, want %q", path, got, want)
		}
	}

	if got := Str(map[string]any{"f": 2.5}, "f"); got != "2.5" {
		t.Errorf("Str of a float64 = %q", got)
	}

	if c := Col("B", "a.b"); c.Name != "B" || c.Value(m) != "x" {
		t.Fatal("Col")
	}

	if P(AIM, "a", "b") != "{AIM}/a/b" {
		t.Fatal("P")
	}
}

func TestRequireAndOneOf(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		code int
	}{
		"api missing":   {RequireAPI(""), 2},
		"api ok":        {RequireAPI("a1"), 0},
		"flag blank":    {RequireFlag("x", "  "), 2},
		"flag ok":       {RequireFlag("x", "v"), 0},
		"id missing":    {RequireID("plan", ""), 2},
		"id bad":        {RequireID("plan", "../x"), 2},
		"id ok":         {RequireID("plan", "p-1"), 0},
		"one of ok":     {OneOf("s", "A", "A", "B"), 0},
		"one of not ok": {OneOf("s", "C", "A", "B"), 2},
	} {
		got := 0
		if c.err != nil {
			got = exitOf(c.err)
		}

		if got != c.code {
			t.Errorf("%s: exit %d, want %d", name, got, c.code)
		}
	}
}

func TestSubsetNormalAndMask(t *testing.T) {
	cur := map[string]any{"a": 1, "b": []any{"x", map[string]any{"c": redact.Mask}}, "extra": true}

	cases := []struct {
		want any
		ok   bool
	}{
		{map[string]any{"a": json.Number("1")}, true},
		{map[string]any{"b": []any{"x", map[string]any{"c": "anything"}}}, true},
		{map[string]any{"b": []any{"x"}}, false},
		{map[string]any{"a": 2}, false},
		{map[string]any{"a": map[string]any{}}, false},
		{map[string]any{"extra": []any{true}}, false},
		{map[string]any{"missing": "v"}, false},
	}

	for i, c := range cases {
		if Subset(c.want, cur) != c.ok {
			t.Errorf("case %d: Subset = %v, want %v", i, !c.ok, c.ok)
		}
	}

	if Normal(make(chan int)) == nil {
		t.Fatal("Normal of an unencodable value must return it unchanged")
	}

	if !HasMask(cur) || HasMask(map[string]any{"a": "b"}) {
		t.Fatal("HasMask")
	}

	if err := MaskRefusal("the doc"); exitOf(err) != 2 || !strings.Contains(err.Error(), redact.Mask) {
		t.Fatalf("MaskRefusal: %v", err)
	}

	if err := Mismatch("state", "A", "B"); exitOf(err) != 6 {
		t.Fatalf("Mismatch: exit %d", exitOf(err))
	}
}

func TestPrintHelpers(t *testing.T) {
	doc := []byte(`{"id":"a1","name":"n","nested":{"x":1},"list":[1,2],"none":null,"num":3}`)

	f, out, _ := testFactory("json")
	if err := PrintObject(f, doc); err != nil || !strings.Contains(out.String(), `"nested"`) {
		t.Fatalf("json: %v %s", err, out)
	}

	f, out, _ = testFactory("table")
	if err := PrintObject(f, doc); err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"id: a1\n", "nested: {1 fields}\n", "list: [2 items]\n", "none: \n", "num: 3\n"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("text output lacks %q: %s", want, out)
		}
	}

	if err := PrintObject(f, []byte(`[`)); err == nil {
		t.Fatal("PrintObject of bad JSON succeeded")
	}

	f, out, _ = testFactory("id")
	if err := PrintObject(f, doc); err != nil || out.String() != "a1\n" {
		t.Fatalf("id: %q %v", out, err)
	}

	f, out, errb := testFactory("id")
	if err := PrintID(f, "bad\nid"); err != nil || out.Len() != 0 || !strings.Contains(errb.String(), "unsafe") {
		t.Fatalf("unsafe id: out %q err %q", out, errb)
	}

	f, out, _ = testFactory("table")
	f.Quiet = true

	if err := PrintFields(f, map[string]any{"a": "b"}); err != nil || out.Len() != 0 {
		t.Fatal("quiet printed")
	}

	f, out, _ = testFactory("json")
	if err := PrintList(f, []json.RawMessage{json.RawMessage(`{"id":"x"}`)}, 0, false, nil); err != nil || !strings.Contains(out.String(), `"totalCount": 1`) {
		t.Fatalf("PrintList: %v %s", err, out)
	}
}

func TestWriteNewFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.csv")

	if n, err := WriteNewFile(path, []byte("abc"), false); err != nil || n != 3 {
		t.Fatalf("first write: %d %v", n, err)
	}

	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode().Perm())
	}

	if _, err := WriteNewFile(path, []byte("x"), false); exitOf(err) != 2 {
		t.Fatal("an existing file was replaced without --force")
	}

	if n, err := WriteNewFile(path, []byte("defg"), true); err != nil || n != 4 {
		t.Fatalf("forced write: %d %v", n, err)
	}

	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}

	for name, p := range map[string]string{"empty": "", "symlink": link, "directory": dir, "missing dir": filepath.Join(dir, "no", "x")} {
		if _, err := WriteNewFile(p, []byte("x"), true); exitOf(err) != 2 {
			t.Errorf("%s: exit %d, want 2", name, exitOf(err))
		}
	}

	if b, _ := os.ReadFile(path); string(b) != "defg" { //nolint:gosec // test file
		t.Fatal("the symlink write changed the target")
	}
}

// Write.Run: nothing to do prints the unchanged action; --dry-run prints
// the plan and runs nothing; a dangerous plan without a token is exit 2 and
// runs nothing; with its token it runs exec and prints the result.
func TestWriteRun(t *testing.T) {
	newCmd := func() *cobra.Command {
		root := &cobra.Command{Use: "gctl"}
		ai := &cobra.Command{Use: "ai"}
		leaf := &cobra.Command{Use: "thing"}
		root.AddCommand(ai)
		ai.AddCommand(leaf)
		AddFlags(leaf, &aicmd.ConfirmOpts{})

		return leaf
	}

	item := aicmd.PlanItem{Action: "delete", Method: "DELETE", Path: P(AIM, "things", "t1"), ID: "t1"}
	ran := 0
	exec := func() (aicmd.Action, error) {
		ran++

		return aicmd.Action{ID: "t1", Status: "deleted"}, nil
	}

	// Unchanged.
	f, out, _ := testFactory("json")
	w := &Write{F: f, Cmd: newCmd(), Tier: cmdmeta.TierDangerous, Unchanged: aicmd.Action{ID: "t1"}}

	if err := w.Run(exec); err != nil || ran != 0 || !strings.Contains(out.String(), `"unchanged"`) {
		t.Fatalf("unchanged: %v ran=%d %s", err, ran, out)
	}

	// Dry run.
	f, out, _ = testFactory("json")
	w = &Write{F: f, Cmd: newCmd(), Opts: aicmd.ConfirmOpts{DryRun: true}, Tier: cmdmeta.TierDangerous, Items: []aicmd.PlanItem{item}, Notes: []string{"a note"}}

	if err := w.Run(exec); err != nil || ran != 0 || !strings.Contains(out.String(), "a note") {
		t.Fatalf("dry run: %v ran=%d %s", err, ran, out)
	}

	// Refusal, then the confirmed run.
	f, _, _ = testFactory("json")
	w = &Write{F: f, Cmd: newCmd(), Tier: cmdmeta.TierDangerous, Items: []aicmd.PlanItem{item}}

	err := w.Run(exec)
	if exitOf(err) != 2 || ran != 0 {
		t.Fatalf("refusal: exit %d ran=%d", exitOf(err), ran)
	}

	var ce *clierr.Error
	if !errors.As(err, &ce) {
		t.Fatal("the refusal is not a clierr")
	}

	token, _ := ce.Details.(map[string]any)["confirmToken"].(string)

	f, out, _ = testFactory("json")
	w = &Write{F: f, Cmd: newCmd(), Opts: aicmd.ConfirmOpts{Confirm: token}, Tier: cmdmeta.TierDangerous, Items: []aicmd.PlanItem{item}}

	if err := w.Run(exec); err != nil || ran != 1 || !strings.Contains(out.String(), `"deleted"`) {
		t.Fatalf("confirmed: %v ran=%d %s", err, ran, out)
	}

	// exec failing returns its error.
	f, _, _ = testFactory("json")
	w = &Write{F: f, Cmd: newCmd(), Tier: cmdmeta.TierWrite, Items: []aicmd.PlanItem{item}}
	boom := errors.New("boom")

	if err := w.Run(func() (aicmd.Action, error) { return aicmd.Action{}, boom }); !errors.Is(err, boom) {
		t.Fatalf("exec error: %v", err)
	}

	if LeafPath(newCmd()) != "ai thing" {
		t.Fatalf("LeafPath = %q", LeafPath(newCmd()))
	}
}
