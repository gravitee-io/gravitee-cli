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

package aileaf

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
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/printer"
)

func newFactory(format, stdin string) (*factory.Factory, *bytes.Buffer, *bytes.Buffer) {
	out, errb := &bytes.Buffer{}, &bytes.Buffer{}
	f := &factory.Factory{
		Resolved:     &config.ResolvedContext{Name: "test", URL: "https://apim.example.com", Org: "DEFAULT", Env: "DEFAULT"},
		IOStreams:    factory.IOStreams{Out: out, Err: errb, In: strings.NewReader(stdin)},
		OutputFormat: format,
		Version:      "test",
	}
	f.SetAIService(&gamma.MockService{})

	return f, out, errb
}

func code(err error) int {
	if err == nil {
		return 0
	}

	return clierr.Classify(err).ExitCode()
}

func TestServiceNeedsAContext(t *testing.T) {
	if _, err := Service(&factory.Factory{}); code(err) != 3 && code(err) != 4 {
		t.Fatalf("no context: exit %d", code(err))
	}

	f, _, _ := newFactory("json", "")
	if svc, err := Service(f); err != nil || svc == nil {
		t.Fatalf("with a service: %v", err)
	}
}

func TestPrintObjectFormats(t *testing.T) {
	f, out, _ := newFactory("json", "")
	if err := PrintObject(f, []byte(`{"id":"a1","n":12345678901234567890}`)); err != nil || !strings.Contains(out.String(), "12345678901234567890") {
		t.Fatalf("json keeps exact numbers: %v %s", err, out)
	}

	if err := PrintObject(f, []byte(`{`)); err == nil {
		t.Fatal("bad JSON printed")
	}

	f, out, _ = newFactory("id", "")
	if err := PrintObject(f, []byte(`{"id":"a1"}`)); err != nil || out.String() != "a1\n" {
		t.Fatalf("id: %q %v", out, err)
	}

	if err := PrintObject(f, []byte(`{"name":"x"}`)); code(err) != 2 {
		t.Fatalf("id without an id: exit %d", code(err))
	}

	f, out, errb := newFactory("id", "")
	if err := PrintObject(f, []byte(`{"id":"a\u0007b"}`)); err != nil || out.Len() != 0 || !strings.Contains(errb.String(), "unsafe") {
		t.Fatalf("unsafe id: %q %q %v", out, errb, err)
	}

	f, out, _ = newFactory("id", "")
	f.Quiet = true

	if err := PrintObject(f, []byte(`{"id":"a1"}`)); err != nil || out.Len() != 0 {
		t.Fatal("quiet printed the id")
	}
}

func TestColumns(t *testing.T) {
	item := map[string]any{"name": "n", "methods": map[string]any{"mtls": map[string]any{"on": "yes"}}, "list": []any{1, 2, 3}}

	if Col("N", "name").Value(item) != "n" {
		t.Error("Col")
	}

	if Nested("M", "methods.mtls.on").Value(item) != "yes" || Nested("M", "methods.none.on").Value(item) != "" {
		t.Error("Nested")
	}

	if Count("L", "list").Value(item) != "3" || Count("L", "name").Value(item) != "" {
		t.Error("Count")
	}

	if Field(item, "name") != "n" || Field("not an object", "name") != "" {
		t.Error("Field")
	}

	if env := Envelope(gamma.Page{Items: []json.RawMessage{json.RawMessage(`{}`)}, Page: 1, PerPage: 10, TotalCount: 1}); len(env.Data) != 1 {
		t.Error("Envelope")
	}
}

func TestValidationHelpers(t *testing.T) {
	if code(ValidateID("id", "../x")) != 2 || code(ValidateID("id", "ok-1")) != 0 {
		t.Error("ValidateID")
	}

	if code(StringFlagEnum("k", "c", []string{"a", "b"})) != 2 || code(StringFlagEnum("k", "a", []string{"a", "b"})) != 0 {
		t.Error("StringFlagEnum")
	}

	if e := ReadBackMismatch("state"); e.ExitCode() != 6 {
		t.Errorf("ReadBackMismatch exit %d", e.ExitCode())
	}

	if !IsNotFound(&client.APIError{Status: 404}) || IsNotFound(&client.APIError{Status: 500}) || IsNotFound(errors.New("x")) {
		t.Error("IsNotFound")
	}
}

func TestReadInputAndJSONObject(t *testing.T) {
	dir := t.TempDir()
	obj := filepath.Join(dir, "o.json")

	if err := os.WriteFile(obj, []byte(`{"a":1}`), 0o600); err != nil {
		t.Fatal(err)
	}

	f, _, _ := newFactory("json", `{"b":2}`)

	if m, err := ReadJSONObject(f, obj); err != nil || m["a"] != json.Number("1") {
		t.Fatalf("file: %v %v", m, err)
	}

	if m, err := ReadJSONObject(f, "-"); err != nil || m["b"] != json.Number("2") {
		t.Fatalf("stdin: %v %v", m, err)
	}

	for name, c := range map[string]struct{ stdin, path string }{
		"no path":     {"", ""},
		"missing":     {"", filepath.Join(dir, "none.json")},
		"array":       {`[1]`, "-"},
		"two objects": {`{}{}`, "-"},
		"too large":   {strings.Repeat(" ", MaxInputBytes+1), "-"},
	} {
		f, _, _ := newFactory("json", c.stdin)
		if _, err := ReadJSONObject(f, c.path); code(err) != 2 {
			t.Errorf("%s: exit %d", name, code(err))
		}
	}
}

func TestReadSecretStdin(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	f, _, _ := newFactory("json", "a-long-secret-from-stdin\r\n")

	s, err := ReadSecretStdin(f, "--secret-stdin")
	if err != nil || s != "a-long-secret-from-stdin" {
		t.Fatalf("secret: %q %v", s, err)
	}

	if strings.Contains(aicmd.ScrubString("x "+s), s) {
		t.Fatal("the secret was not registered with the scrubber")
	}

	for name, in := range map[string]string{"empty": "\n", "too large": strings.Repeat("x", MaxInputBytes+1)} {
		f, _, _ := newFactory("json", in)
		if _, err := ReadSecretStdin(f, "--secret-stdin"); code(err) != 2 {
			t.Errorf("%s: exit %d", name, code(err))
		}
	}
}

func run(t *testing.T, cmd *cobra.Command, args ...string) error {
	t.Helper()

	root := &cobra.Command{Use: "gctl", SilenceErrors: true, SilenceUsage: true}
	ai := &cobra.Command{Use: "ai"}
	root.AddCommand(ai)
	ai.AddCommand(cmd)
	root.SetArgs(append([]string{"ai", cmd.Name()}, args...))

	return root.Execute()
}

func TestReadAndListLeaves(t *testing.T) {
	f, out, _ := newFactory("json", "")

	read := ReadLeaf(f, Help{Use: "thing <id>", Short: "s"}, cobra.ExactArgs(1), func(_ gamma.Service, a []string) ([]byte, error) {
		return []byte(`{"id":"` + a[0] + `"}`), nil
	})

	if cmdmeta.Tier(read) != cmdmeta.TierRead {
		t.Fatalf("ReadLeaf tier %s", cmdmeta.Tier(read))
	}

	if err := run(t, read, "x1"); err != nil || !strings.Contains(out.String(), `"x1"`) {
		t.Fatalf("read leaf: %v %s", err, out)
	}

	boom := errors.New("boom")
	failing := ReadLeaf(f, Help{Use: "fail"}, cobra.NoArgs, func(gamma.Service, []string) ([]byte, error) { return nil, boom })

	if err := run(t, failing); !errors.Is(err, boom) {
		t.Fatalf("fetch error: %v", err)
	}

	var got gamma.ListOpts

	list := ListLeaf(f, Help{Use: "things"}, cobra.NoArgs, true, []aicmd.Column{Col("ID", "id")},
		func(_ gamma.Service, _ []string, o gamma.ListOpts) (gamma.Page, error) {
			got = o

			return gamma.Page{Items: []json.RawMessage{json.RawMessage(`{"id":"i1"}`)}, Page: o.Page, PerPage: o.PerPage, TotalCount: 1}, nil
		})

	out.Reset()

	if err := run(t, list, "--page", "2", "--per-page", "5"); err != nil || got.Page != 2 || got.PerPage != 5 || !strings.Contains(out.String(), `"i1"`) {
		t.Fatalf("paged list: %v %+v %s", err, got, out)
	}

	if err := run(t, ListLeaf(f, Help{Use: "things"}, cobra.NoArgs, true, nil, nil), "--page", "0"); code(err) != 2 {
		t.Fatalf("page 0: exit %d", code(err))
	}

	unpaged := ListLeaf(f, Help{Use: "all"}, cobra.NoArgs, false, nil, func(_ gamma.Service, _ []string, o gamma.ListOpts) (gamma.Page, error) {
		got = o

		return gamma.Page{}, boom
	})

	if err := run(t, unpaged); !errors.Is(err, boom) || !got.All {
		t.Fatalf("unpaged list: %v all=%v", err, got.All)
	}

	if unpaged.Flags().Lookup("page") != nil {
		t.Fatal("an unpaged leaf has --page")
	}

	noSvc := &factory.Factory{IOStreams: f.IOStreams}
	for _, c := range []*cobra.Command{
		ReadLeaf(noSvc, Help{Use: "r"}, cobra.NoArgs, nil),
		ListLeaf(noSvc, Help{Use: "l"}, cobra.NoArgs, false, nil, nil),
	} {
		if err := run(t, c); code(err) == 0 {
			t.Errorf("%s without a service succeeded", c.Name())
		}
	}

	if p := NewPlan(f, read, cmdmeta.TierWrite); p.Tier != cmdmeta.TierWrite || p.Command != "ai thing" {
		t.Fatalf("NewPlan: %+v", p)
	}
}

// FB-25: a schema leaf prints through the schema rule in every format; the
// gctl-ro writer (below the scrub writer, as in gctl ai) does not mask the
// vocabulary of a secret-named property.
func TestSchemaLeafKeepsTheVocabularyOnGctlRO(t *testing.T) {
	doc := `{"id":"jwt","properties":{"token":{"$ref":"#/definitions/authConfigurationToken"},` +
		`"password":{"type":"string","title":"Password","default":"pw-default-123456"}}}`

	for _, format := range []string{"json", "yaml", "table", "id"} {
		f, _, _ := newFactory(format, "")

		var buf bytes.Buffer
		f.IOStreams.Out = aicmd.NewScrubWriter(printer.NewROWriter(&buf))

		leaf := SchemaLeaf(f, Help{Use: "schema <id>"}, cobra.ExactArgs(1), func(gamma.Service, []string) ([]byte, error) {
			return []byte(doc), nil
		})

		if err := run(t, leaf, "jwt"); err != nil {
			t.Fatalf("%s: %v", format, err)
		}

		got := buf.String()
		if format == "id" {
			if strings.TrimSpace(got) != "jwt" {
				t.Errorf("-o id printed %q", got)
			}

			continue
		}

		if !strings.Contains(got, "#/definitions/authConfigurationToken") || !strings.Contains(got, "Password") || strings.Contains(got, "pw-default-123456") {
			t.Errorf("%s:\n%s", format, got)
		}
	}

	f, _, _ := newFactory("json", "")
	boom := errors.New("boom")

	if err := run(t, SchemaLeaf(f, Help{Use: "schema"}, cobra.NoArgs, func(gamma.Service, []string) ([]byte, error) { return nil, boom })); !errors.Is(err, boom) {
		t.Fatalf("fetch error: %v", err)
	}

	if err := run(t, SchemaLeaf(f, Help{Use: "schema"}, cobra.NoArgs, func(gamma.Service, []string) ([]byte, error) { return []byte("{"), nil })); err == nil {
		t.Fatal("a broken schema must fail")
	}

	if err := run(t, SchemaLeaf(&factory.Factory{IOStreams: f.IOStreams}, Help{Use: "schema"}, cobra.NoArgs, nil)); code(err) == 0 {
		t.Fatal("a schema leaf without a service succeeded")
	}

	f.Quiet = true
	if err := aicmd.NewPrinter(f).Schema(map[string]any{}); err != nil {
		t.Fatal(err)
	}
}
