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

package leaf

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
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

// testFactory is a factory on an unprotected context with the given output
// format and stdin.
func testFactory(format, stdin string) (*factory.Factory, *bytes.Buffer, *bytes.Buffer) {
	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}

	return &factory.Factory{
		Resolved: &config.ResolvedContext{
			Name: "test", URL: "https://apim.example.com", Token: "tok", Org: "DEFAULT", Env: "DEFAULT",
		},
		IOStreams:    factory.IOStreams{Out: out, Err: errOut, In: io.NopCloser(strings.NewReader(stdin))},
		OutputFormat: format,
	}, out, errOut
}

func code(err error) clierr.Code {
	if err == nil {
		return 0
	}

	return clierr.Classify(err).Code
}

func TestReadBody(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	f, _, _ := testFactory("json", `{"title":"from-stdin","password":"pw-from-stdin-0123"}`)

	m, err := ReadBody(f, "-")
	if err != nil || m["title"] != "from-stdin" {
		t.Fatalf("stdin: %v %v", m, err)
	}

	if aicmd.ScrubString("pw-from-stdin-0123") == "pw-from-stdin-0123" {
		t.Fatal("a secret of the body was not registered")
	}

	p := filepath.Join(t.TempDir(), "b.yaml")
	if werr := os.WriteFile(p, []byte("title: from-file\n"), 0o600); werr != nil {
		t.Fatal(err)
	}

	if m, err = ReadBody(f, p); err != nil || m["title"] != "from-file" {
		t.Fatalf("file: %v %v", m, err)
	}

	if _, err = ReadBody(f, ""); code(err) != clierr.CodeUsage {
		t.Fatalf("no path: %v", err)
	}

	if _, err = ReadBody(f, filepath.Join(t.TempDir(), "absent.json")); code(err) != clierr.CodeUsage {
		t.Fatalf("absent file: %v", err)
	}

	big := filepath.Join(t.TempDir(), "big.json")
	if werr := os.WriteFile(big, bytes.Repeat([]byte(" "), MaxBodyBytes+2), 0o600); werr != nil {
		t.Fatal(err)
	}

	if _, err = ReadBody(f, big); code(err) != clierr.CodeUsage {
		t.Fatalf("too large: %v", err)
	}
}

func TestReadSecretStdin(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	f, _, _ := testFactory("json", "s3cret-value-0123\r\nignored\n")

	s, err := ReadSecretStdin(f)
	if err != nil || s != "s3cret-value-0123" {
		t.Fatalf("secret %q, %v", s, err)
	}

	if aicmd.ScrubString(s) == s {
		t.Fatal("the secret was not registered")
	}

	f, _, _ = testFactory("json", "")
	if _, err = ReadSecretStdin(f); code(err) != clierr.CodeUsage {
		t.Fatalf("empty stdin: %v", err)
	}
}

func TestMergePickIDOfObserved(t *testing.T) {
	merged := Merge(map[string]any{"a": 1, "b": 2}, map[string]any{"b": 3, "c": 4})
	if !Same(merged, map[string]any{"a": 1, "b": 3, "c": 4}) {
		t.Fatalf("merge = %v", merged)
	}

	if got := Pick(map[string]any{"a": 1, "b": 2}, "a", "z"); len(got) != 1 || got["a"] != 1 {
		t.Fatalf("pick = %v", got)
	}

	if IDOf([]byte(`{"id":"x1"}`)) != "x1" || IDOf([]byte(`not json`)) != "" || IDOf([]byte(`[1]`)) != "" {
		t.Fatal("IDOf")
	}

	if got := Observed([]byte(`{"a":"1","b":"2"}`), "a"); len(got) != 1 || got["a"] != "1" {
		t.Fatalf("observed = %v", got)
	}

	if got := Observed([]byte(`{oops`), "a"); len(got) != 0 {
		t.Fatalf("observed of a bad body = %v", got)
	}
}

func TestIsNotFoundAndConfirmGone(t *testing.T) {
	notFound := client.MapHTTPError(404, []byte(`{"message":"no"}`))

	if !IsNotFound(notFound) || IsNotFound(nil) || IsNotFound(errors.New("x")) {
		t.Fatal("IsNotFound")
	}

	act, err := ConfirmGone(func() ([]byte, error) { return nil, notFound }, "dashboard", "d1")
	if err != nil || act.Status != "deleted" || act.ID != "d1" {
		t.Fatalf("gone: %v %v", act, err)
	}

	if _, err = ConfirmGone(func() ([]byte, error) { return []byte(`{}`), nil }, "dashboard", "d1"); code(err) != clierr.CodeConflict {
		t.Fatalf("still there: %v", err)
	}

	boom := client.MapHTTPError(500, nil)
	if _, err = ConfirmGone(func() ([]byte, error) { return nil, boom }, "dashboard", "d1"); !errors.Is(err, boom) {
		t.Fatalf("read error: %v", err)
	}
}

func mutation(cmd *cobra.Command, opts aicmd.ConfirmOpts, body any, did *int) Mutation {
	return Mutation{
		Cmd: cmd, Opts: opts, Tier: cmdmeta.TierWrite, Body: body,
		Items: []aicmd.PlanItem{Item("create", "POST", "{GAMMA}/x", "thing", "t1", body, []byte(`{"before":1}`))},
		Notes: []string{"a note"},
		Do: func() (aicmd.Action, error) {
			*did++

			return aicmd.Action{ID: "t1", Status: "created", Fields: map[string]any{}}, nil
		},
	}
}

func TestRunAndNoop(t *testing.T) {
	cmd := &cobra.Command{Use: "thing"}
	body := map[string]any{"name": "n"}

	it := Item("create", "POST", "{GAMMA}/x", "thing", "t1", body, []byte(`{}`))
	if it.BodyDigest == "" || it.BeforeDigest == "" || Item("delete", "DELETE", "p", "k", "i", nil, nil).BodyDigest != "" {
		t.Fatalf("item digests: %+v", it)
	}

	// A write on an unprotected context runs and prints the action.
	f, out, _ := testFactory("json", "")
	did := 0

	if err := Run(f, mutation(cmd, aicmd.ConfirmOpts{}, body, &did)); err != nil || did != 1 || !strings.Contains(out.String(), `"created"`) {
		t.Fatalf("run: %v, did %d, out %s", err, did, out)
	}

	// --dry-run prints the plan and makes no call.
	f, out, _ = testFactory("json", "")
	if err := Run(f, mutation(cmd, aicmd.ConfirmOpts{DryRun: true}, body, &did)); err != nil || did != 1 || !strings.Contains(out.String(), "confirmToken") {
		t.Fatalf("dry run: %v, did %d, out %s", err, did, out)
	}

	// A body holding the mask is refused before anything else.
	f, _, _ = testFactory("json", "")
	if err := Run(f, mutation(cmd, aicmd.ConfirmOpts{}, map[string]any{"password": "********"}, &did)); code(err) != clierr.CodeUsage || did != 1 {
		t.Fatalf("mask: %v, did %d", err, did)
	}

	// The action of the Do step fails: its error is returned.
	m := mutation(cmd, aicmd.ConfirmOpts{}, body, &did)
	m.Do = func() (aicmd.Action, error) { return aicmd.Action{}, clierr.Conflict("boom") }

	if err := Run(f, m); code(err) != clierr.CodeConflict {
		t.Fatalf("do error: %v", err)
	}
}

// TestNoopPrintsWithoutACall: Unchanged and Exists make no call; a dry run
// prints an empty plan with a note, a run prints the status.
func TestNoopPrintsWithoutACall(t *testing.T) {
	cmd := &cobra.Command{Use: "thing"}
	body := map[string]any{"name": "n"}
	did := 0

	for status, noop := range map[string]func(*factory.Factory, Mutation, aicmd.Action) error{"unchanged": Unchanged, "exists": Exists} {
		f, out, _ := testFactory("json", "")
		if err := noop(f, mutation(cmd, aicmd.ConfirmOpts{}, body, &did), aicmd.Action{ID: "t1"}); err != nil || !strings.Contains(out.String(), `"`+status+`"`) {
			t.Fatalf("%s: %v %s", status, err, out)
		}

		f, out, _ = testFactory("json", "")
		if err := noop(f, mutation(cmd, aicmd.ConfirmOpts{DryRun: true}, body, &did), aicmd.Action{ID: "t1"}); err != nil {
			t.Fatalf("%s dry run: %v", status, err)
		}

		var plan map[string]any
		if json.Unmarshal(out.Bytes(), &plan) != nil {
			t.Fatalf("%s dry-run plan = %s", status, out)
		}

		if items, _ := plan["items"].([]any); len(items) != 0 {
			t.Fatalf("%s dry-run plan has items: %s", status, out)
		}
	}

	if did != 0 {
		t.Fatalf("a no-op made a call: %d", did)
	}
}

func TestFileFlagAndPageFlags(t *testing.T) {
	var file string

	cmd := &cobra.Command{Use: "x"}
	FileFlag(cmd, &file, "body")

	if fl := cmd.Flags().ShorthandLookup("f"); fl == nil || fl.Name != "file" {
		t.Fatal("-f/--file not registered")
	}

	if o := PageFlags(aicmd.PageOpts{Page: 2, PerPage: 5, All: true}); o.Page != 2 || o.PerPage != 5 || !o.All {
		t.Fatalf("page flags = %+v", o)
	}
}

func TestPrintObjectFormats(t *testing.T) {
	doc := []byte(`{"id":"o1","name":"n","nested":{"a":1},"list":[1,2]}`)

	f, out, _ := testFactory("table", "")
	if err := PrintObject(f, doc); err != nil || !strings.Contains(out.String(), "id: o1\n") || !strings.Contains(out.String(), "nested: {1 keys}") {
		t.Fatalf("table: %v %q", err, out)
	}

	f, out, _ = testFactory("json", "")
	if err := PrintObject(f, doc); err != nil || !strings.Contains(out.String(), `"o1"`) {
		t.Fatalf("json: %v %s", err, out)
	}

	f, out, _ = testFactory("id", "")
	if err := PrintObject(f, doc); err != nil || out.String() != "o1\n" {
		t.Fatalf("id: %v %q", err, out)
	}

	// -o id without an id, or with an unsafe one, prints nothing on stdout
	// and warns.
	for _, d := range []string{`{"name":"n"}`, `{"id":"a\u001bb"}`} {
		fid, idOut, errOut := testFactory("id", "")
		if err := PrintObject(fid, []byte(d)); err != nil || idOut.Len() != 0 || errOut.Len() == 0 {
			t.Fatalf("%s: %v, out %q, err %q", d, err, idOut, errOut)
		}
	}

	// -q prints nothing for table and id.
	for _, format := range []string{"table", "id"} {
		fq, qOut, _ := testFactory(format, "")
		fq.Quiet = true

		if err := PrintObject(fq, doc); err != nil || qOut.Len() != 0 {
			t.Fatalf("quiet %s: %v %q", format, err, qOut)
		}
	}

	// A scalar document is one line; a bad body is an error.
	f, out, _ = testFactory("table", "")
	if err := PrintObject(f, []byte(`"just text"`)); err != nil || out.String() != "just text\n" {
		t.Fatalf("scalar: %v %q", err, out)
	}

	if err := PrintObject(f, []byte(`{oops`)); err == nil {
		t.Fatal("a bad body printed")
	}

	if _, err := Decode([]byte(``)); err == nil {
		t.Fatal("an empty body decoded")
	}
}

func TestColReadsDottedFields(t *testing.T) {
	c := Col("decision", "authz.decision")
	if c.Name != "decision" || c.Value(map[string]any{"authz": map[string]any{"decision": "PERMIT"}}) != "PERMIT" {
		t.Fatal("Col")
	}

	// PrintItems falls back to the object printer for a document that is
	// neither an array nor an object holding one.
	f, out, _ := testFactory("json", "")
	if err := PrintItems(f, []byte(`{"id":"o1"}`), "data", nil); err != nil || !strings.Contains(out.String(), `"o1"`) {
		t.Fatalf("fallback: %v %s", err, out)
	}
}
