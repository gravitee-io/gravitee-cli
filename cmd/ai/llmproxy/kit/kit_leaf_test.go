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

package kit_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/printer"
)

// leafFactory is a factory on a local target with the given output format.
func leafFactory(format string) (*factory.Factory, *bytes.Buffer, *bytes.Buffer) {
	out, errb := &bytes.Buffer{}, &bytes.Buffer{}

	return &factory.Factory{
		IOStreams:    factory.IOStreams{In: strings.NewReader(""), Out: out, Err: errb},
		OutputFormat: format,
		Version:      "test",
		Resolved: &config.ResolvedContext{
			Name: "local", URL: "http://localhost:8083", Org: "DEFAULT", Env: "DEFAULT",
		},
	}, out, errb
}

// leafCmd is a cobra leaf "gctl ai llm-proxy set" for plan paths.
func leafCmd() *cobra.Command {
	root := &cobra.Command{Use: "gctl"}
	ai := &cobra.Command{Use: "ai"}
	group := &cobra.Command{Use: "llm-proxy"}
	leaf := &cobra.Command{Use: "set"}

	root.AddCommand(ai)
	ai.AddCommand(group)
	group.AddCommand(leaf)

	return leaf
}

func exitCode(t *testing.T, err error) int {
	t.Helper()

	var ce *clierr.Error
	if !errors.As(err, &ce) {
		t.Fatalf("not a clierr: %v", err)
	}

	return ce.ExitCode()
}

func TestObjectAndDecodeErrors(t *testing.T) {
	if _, err := kit.Object([]byte(`[1]`)); err == nil {
		t.Fatal("an array parsed as an object")
	}

	if _, err := kit.Object([]byte(`{`)); err == nil {
		t.Fatal("bad JSON parsed")
	}

	m, err := kit.Object([]byte(`{"n":1.50}`))
	if n, ok := m["n"].(json.Number); err != nil || !ok || n.String() != "1.50" {
		t.Fatalf("Object = %v, %v", m, err)
	}

	// A value json cannot marshal falls back to its Go syntax.
	if got := kit.Canonical(func() {}); got == "" {
		t.Fatal("Canonical of a func is empty")
	}
}

func TestPrintDocAndValue(t *testing.T) {
	for _, tc := range []struct {
		format, doc, want string
		quiet             bool
	}{
		{printer.FormatJSON, `{"id":"p1","name":"x"}`, `"name": "x"`, false},
		{printer.FormatYAML, `{"id":"p1","name":"x"}`, "name: x", false},
		{printer.FormatID, `{"id":"p1","name":"x"}`, "p1\n", false},
		{printer.FormatID, `{"id":"p1"}`, "", true},
	} {
		f, out, _ := leafFactory(tc.format)
		f.Quiet = tc.quiet

		if err := kit.PrintDoc(f, []byte(tc.doc)); err != nil {
			t.Fatalf("%s: %v", tc.format, err)
		}

		if tc.want == "" && out.Len() != 0 || !strings.Contains(out.String(), tc.want) {
			t.Errorf("%s quiet=%v: %q", tc.format, tc.quiet, out.String())
		}
	}

	f, out, errb := leafFactory(printer.FormatID)
	if err := kit.PrintValue(f, map[string]any{"id": "bad\nid"}); err != nil || out.Len() != 0 || !strings.Contains(errb.String(), "no printable id") {
		t.Fatalf("unprintable id: err=%v out=%q err=%q", err, out.String(), errb.String())
	}

	if err := kit.PrintDoc(f, []byte(`{`)); err == nil {
		t.Fatal("bad JSON printed")
	}
}

func TestListEnvelopeAndColumns(t *testing.T) {
	items := []json.RawMessage{
		json.RawMessage(`{"id":"a","name":"one","models":[1,2],"connection":{"type":"openai"}}`),
		json.RawMessage(`{"id":"b","name":"two","connection":"flat"}`),
	}

	var asked gamma.ListOpts

	fetch := func(o gamma.ListOpts) (gamma.Page, error) {
		asked = o

		return gamma.Page{Items: items, Page: o.Page, PerPage: o.PerPage, TotalCount: 2}, nil
	}

	if _, err := kit.ListEnvelope(aicmd.PageOpts{Page: 0, PerPage: 10}, fetch); exitCode(t, err) != 2 {
		t.Fatal("page 0 was not exit 2")
	}

	if asked != (gamma.ListOpts{}) {
		t.Fatal("the list was fetched before the flags were validated")
	}

	cols := []aicmd.Column{kit.Col("ID", "id"), kit.Col("NAME", "name"), kit.LenCol("MODELS", "models"), kit.NestedCol("TYPE", "connection.type")}

	f, out, _ := leafFactory(printer.FormatTable)
	if err := kit.List(f, aicmd.PageOpts{Page: 1, PerPage: 10, All: true}, fetch, cols); err != nil {
		t.Fatal(err)
	}

	if !asked.All || asked.PerPage != 10 {
		t.Fatalf("asked %+v", asked)
	}

	table := out.String()
	for _, want := range []string{"MODELS", "openai", "one", "two"} {
		if !strings.Contains(table, want) {
			t.Errorf("table lacks %q:\n%s", want, table)
		}
	}

	if !strings.Contains(strings.Split(table, "\n")[1], "2") {
		t.Errorf("the models length is not in the first row:\n%s", table)
	}

	boom := errors.New("boom")
	if err := kit.List(f, aicmd.PageOpts{Page: 1, PerPage: 10}, func(gamma.ListOpts) (gamma.Page, error) { return gamma.Page{}, boom }, cols); !errors.Is(err, boom) {
		t.Fatalf("fetch error lost: %v", err)
	}
}

func TestPositionalArgs(t *testing.T) {
	cmd := leafCmd()
	uuid := kit.UUIDArgs("proxy-id")

	if err := uuid(cmd, []string{"3f2504e0-4f89-41d3-9a0c-0305e82c3301"}); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{{}, {"not-a-uuid"}, {"3f2504e0-4f89-41d3-9a0c-0305e82c3301", "x"}} {
		if err := uuid(cmd, args); err == nil || exitCode(t, err) != 2 {
			t.Errorf("UUIDArgs(%q) = %v", args, err)
		}
	}

	id := kit.IDArgs("provider-id")
	if err := id(cmd, []string{"p-1"}); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{{}, {"../x"}, {"a", "b"}} {
		if err := id(cmd, args); err == nil || exitCode(t, err) != 2 {
			t.Errorf("IDArgs(%q) = %v", args, err)
		}
	}
}

func TestReadBodyFromAFile(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	dir := t.TempDir()
	p := filepath.Join(dir, "body.json")

	if err := os.WriteFile(p, []byte(`{"name":"x","list":["a"]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	v, err := kit.ReadBody(factoryWith(""), p)
	if err != nil || kit.Canonical(v) != `{"list":["a"],"name":"x"}` {
		t.Fatalf("ReadBody = %v, %v", v, err)
	}

	if _, err := kit.ReadBody(factoryWith(""), filepath.Join(dir, "missing.json")); exitCode(t, err) != 2 {
		t.Fatal("a missing file was not exit 2")
	}

	big := filepath.Join(dir, "big.json")
	if err := os.WriteFile(big, bytes.Repeat([]byte(" "), kit.MaxBodyBytes+2), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := kit.ReadBody(factoryWith(""), big); err == nil || !strings.Contains(err.Error(), "larger") {
		t.Fatalf("an oversized body: %v", err)
	}

	if _, err := kit.ReadBody(factoryWith("a: [b"), "-"); exitCode(t, err) != 2 {
		t.Fatal("bad YAML was not exit 2")
	}

	// A masked string in an array, and a masked top-level string.
	if _, err := kit.ReadBody(factoryWith(`["x","********"]`), "-"); err == nil || !strings.Contains(err.Error(), "/1") {
		t.Fatalf("masked array element: %v", err)
	}

	if kit.MaskedPath("********") != "/" {
		t.Fatal("a masked scalar has no path")
	}
}

func TestReadSecretLimits(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	if _, err := kit.ReadSecret(factoryWith(strings.Repeat("a", kit.MaxSecretBytes+1)), "--x"); err == nil || !strings.Contains(err.Error(), "larger") {
		t.Fatalf("an oversized secret: %v", err)
	}
}

func TestRegisterAll(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	const s = "header-value-wp4-not-real-03"

	kit.RegisterAll(map[string]any{"X-Team": s, "list": []any{"short"}, "ref": "secret://vault/x"})

	if aicmd.ScrubString("a "+s) == "a "+s {
		t.Fatal("the header value was not registered")
	}

	if aicmd.ScrubString("secret://vault/x") != "secret://vault/x" {
		t.Fatal("a secret reference was registered")
	}
}

func TestPlanHelpers(t *testing.T) {
	it := kit.Before(kit.Mutation("set", "PUT", "/p", "Section", "flows", "replace", map[string]any{"a": 1}), []byte(`{"a":0}`))
	if it.BodyDigest == "" || it.BeforeDigest == "" {
		t.Fatalf("digests missing: %+v", it)
	}

	it = kit.Before(kit.Mutation("delete", "DELETE", "/p", "Provider", "p1", "delete", nil), nil)
	if it.BodyDigest != "" || it.BeforeDigest != "" {
		t.Fatalf("digests without a body: %+v", it)
	}

	if !kit.IsZero("0.00") || kit.IsZero("0.01") || kit.IsZero("x") {
		t.Fatal("IsZero")
	}

	if err := kit.ReadBackMismatch("x"); err.ExitCode() != 6 {
		t.Fatalf("ReadBackMismatch exit %d", err.ExitCode())
	}

	if !kit.IsNotFound(fmt.Errorf("wrapped: %w", &client.APIError{Status: 404})) || kit.IsNotFound(&client.APIError{Status: 400}) || kit.IsNotFound(errors.New("x")) {
		t.Fatal("IsNotFound")
	}

	cmd := leafCmd()

	var opts aicmd.ConfirmOpts

	kit.AddWriteFlags(cmd, &opts)

	for _, name := range []string{"dry-run", "confirm", "yes"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("--%s not registered", name)
		}
	}

	f, _, _ := leafFactory(printer.FormatJSON)
	if p := kit.NewPlan(f, cmd, cmdmeta.TierWrite); p.Tier != cmdmeta.TierWrite || !strings.Contains(kit.Canonical(p), "llm-proxy set") {
		t.Fatalf("plan %s", kit.Canonical(p))
	}
}

func TestExecConfirmsBeforeTheCall(t *testing.T) {
	calls := 0
	do := func() (kit.Outcome, error) {
		calls++

		return kit.Outcome{ID: "p1", Status: "deleted", Fields: map[string]any{"k": "v"}}, nil
	}

	// A dangerous plan without a token: exit 2, no call.
	f, out, _ := leafFactory(printer.FormatJSON)
	plan := kit.NewPlan(f, leafCmd(), cmdmeta.TierDangerous)
	plan.Add(kit.Mutation("delete", "DELETE", "/p", "Provider", "p1", "delete", nil))

	if err := kit.Exec(f, aicmd.ConfirmOpts{}, plan, do); err == nil || exitCode(t, err) != 2 || calls != 0 {
		t.Fatalf("unconfirmed dangerous plan: err=%v calls=%d", err, calls)
	}

	// --dry-run prints the plan with a token and makes no call.
	out.Reset()

	plan = kit.NewPlan(f, leafCmd(), cmdmeta.TierDangerous)
	plan.Add(kit.Mutation("delete", "DELETE", "/p", "Provider", "p1", "delete", nil))

	if err := kit.Exec(f, aicmd.ConfirmOpts{DryRun: true}, plan, do); err != nil || calls != 0 {
		t.Fatalf("dry run: err=%v calls=%d", err, calls)
	}

	var printed map[string]any
	if err := json.Unmarshal(out.Bytes(), &printed); err != nil {
		t.Fatal(err)
	}

	token, _ := printed["confirmToken"].(string)
	if token == "" {
		t.Fatalf("no token in %s", out.String())
	}

	// The token runs the same plan once, and prints the outcome.
	out.Reset()

	plan = kit.NewPlan(f, leafCmd(), cmdmeta.TierDangerous)
	plan.Add(kit.Mutation("delete", "DELETE", "/p", "Provider", "p1", "delete", nil))

	if err := kit.Exec(f, aicmd.ConfirmOpts{Confirm: token}, plan, do); err != nil || calls != 1 || !strings.Contains(out.String(), "deleted") {
		t.Fatalf("confirmed: err=%v calls=%d out=%s", err, calls, out.String())
	}

	// The outcome's error is returned unprinted.
	boom := errors.New("boom")

	plan = kit.NewPlan(f, leafCmd(), cmdmeta.TierWrite)
	if err := kit.Exec(f, aicmd.ConfirmOpts{}, plan, func() (kit.Outcome, error) { return kit.Outcome{}, boom }); !errors.Is(err, boom) {
		t.Fatalf("do error lost: %v", err)
	}
}

func TestUnchanged(t *testing.T) {
	f, out, _ := leafFactory(printer.FormatJSON)
	plan := kit.NewPlan(f, leafCmd(), cmdmeta.TierWrite)

	if err := kit.Unchanged(f, aicmd.ConfirmOpts{}, plan, "p1", map[string]any{"section": "flows"}); err != nil || !strings.Contains(out.String(), `"unchanged"`) {
		t.Fatalf("Unchanged: %v %s", err, out.String())
	}

	out.Reset()

	plan = kit.NewPlan(f, leafCmd(), cmdmeta.TierWrite)
	if err := kit.Unchanged(f, aicmd.ConfirmOpts{DryRun: true}, plan, "p1", nil); err != nil || !strings.Contains(out.String(), "nothing to change") {
		t.Fatalf("Unchanged dry run: %v %s", err, out.String())
	}
}

// section is a stored section behind a fake GET/PUT pair.
type section struct {
	stored  string
	puts    int
	readErr error
	putErr  error
	// readBack overrides what the GET returns after a PUT.
	readBack string
}

func (s *section) sec() kit.Section {
	return kit.Section{
		Name:     "flows",
		Path:     "/apis/p1/flows",
		BaseTier: cmdmeta.TierWrite,
		Notes:    []string{"a note"},
		Read: func() ([]byte, error) {
			if s.readErr != nil {
				return nil, s.readErr
			}

			return []byte(s.stored), nil
		},
		Project: func(cur any) (any, error) {
			m, _ := cur.(map[string]any)

			return map[string]any{"flows": m["flows"]}, nil
		},
		Normalize: func(body any) (any, error) {
			if m, ok := body.(map[string]any); ok && m["bad"] != nil {
				return nil, clierr.Usage("bad body")
			}

			return body, nil
		},
		Complete: func(_, want any) any { return want },
		Write: func(body any) ([]byte, error) {
			if s.putErr != nil {
				return nil, s.putErr
			}

			s.puts++

			if s.readBack != "" {
				s.stored = s.readBack
			} else {
				b, _ := json.Marshal(body)
				s.stored = string(b)
			}

			return []byte(s.stored), nil
		},
		Escalate: func(before, after any) []string {
			if len(kit.RemovedSteps(stepsOf(before), stepsOf(after))) > 0 {
				return []string{"a policy step is removed"}
			}

			return nil
		},
		ServerKeys: map[string]bool{"id": true},
	}
}

func stepsOf(v any) []kit.Step {
	m, _ := v.(map[string]any)

	return kit.Steps(m["flows"])
}

func body(t *testing.T, s string) any {
	t.Helper()

	return decode(t, s)
}

func TestRunSet(t *testing.T) {
	const withStep = `{"flows":[{"name":"f","request":[{"policy":"rate-limit","enabled":true}]}]}`

	const twoSteps = `{"flows":[{"name":"f","request":[{"policy":"rate-limit","enabled":true},{"policy":"pii","enabled":true}]}]}`

	// The same body: no PUT, "unchanged".
	s := &section{stored: `{"flows":[{"id":"x","name":"f","request":[{"policy":"rate-limit","enabled":true}]}]}`}
	f, out, _ := leafFactory(printer.FormatJSON)

	if err := kit.RunSet(f, leafCmd(), aicmd.ConfirmOpts{}, "p1", s.sec(), body(t, withStep), nil, nil); err != nil || s.puts != 0 || !strings.Contains(out.String(), "unchanged") {
		t.Fatalf("no-op: err=%v puts=%d out=%s", err, s.puts, out.String())
	}

	// Adding a step is a write (no token on an unprotected target); after runs.
	out.Reset()

	var afterRan bool

	extra := []aicmd.PlanItem{kit.Mutation("deploy", "POST", "/apis/p1/deployments", "Deployment", "p1", "deploy", nil)}
	if err := kit.RunSet(f, leafCmd(), aicmd.ConfirmOpts{}, "p1", s.sec(), body(t, twoSteps), extra, func(fields map[string]any) error {
		afterRan = true
		fields["deployed"] = true

		return nil
	}); err != nil || s.puts != 1 || !afterRan || !strings.Contains(out.String(), "deployed") {
		t.Fatalf("add step: err=%v puts=%d after=%v out=%s", err, s.puts, afterRan, out.String())
	}

	// Removing it escalates to dangerous: exit 2 without a token, no PUT.
	out.Reset()

	if err := kit.RunSet(f, leafCmd(), aicmd.ConfirmOpts{}, "p1", s.sec(), body(t, withStep), nil, nil); err == nil || exitCode(t, err) != 2 || s.puts != 1 {
		t.Fatalf("removal unconfirmed: err=%v puts=%d", err, s.puts)
	}

	if err := kit.RunSet(f, leafCmd(), aicmd.ConfirmOpts{DryRun: true}, "p1", s.sec(), body(t, withStep), nil, nil); err != nil || !strings.Contains(out.String(), "dangerous: a policy step is removed") {
		t.Fatalf("removal plan: err=%v out=%s", err, out.String())
	}

	// A read-back that differs from the request is exit 6.
	s.readBack = withStep

	if err := kit.RunSet(f, leafCmd(), aicmd.ConfirmOpts{}, "p1", s.sec(), body(t, `{"flows":[{"name":"f","request":[{"policy":"rate-limit","enabled":true},{"policy":"pii","enabled":true},{"policy":"x","enabled":true}]}]}`), nil, nil); err == nil || exitCode(t, err) != 6 {
		t.Fatalf("read-back mismatch: %v", err)
	}
}

func TestRunSetErrors(t *testing.T) {
	const withStep = `{"flows":[{"name":"f","request":[{"policy":"rate-limit","enabled":true}]}]}`

	const twoSteps = `{"flows":[{"name":"f","request":[{"policy":"rate-limit","enabled":true},{"policy":"pii","enabled":true}]}]}`

	f, _, _ := leafFactory(printer.FormatJSON)
	s := &section{stored: withStep}

	// Errors from the read, the normalizer, the PUT and the after hook.
	boom := errors.New("boom")

	if err := kit.RunSet(f, leafCmd(), aicmd.ConfirmOpts{}, "p1", (&section{readErr: boom}).sec(), body(t, withStep), nil, nil); !errors.Is(err, boom) {
		t.Fatalf("read error: %v", err)
	}

	if err := kit.RunSet(f, leafCmd(), aicmd.ConfirmOpts{}, "p1", (&section{stored: `{`}).sec(), body(t, withStep), nil, nil); err == nil {
		t.Fatal("an unparsable section was accepted")
	}

	if err := kit.RunSet(f, leafCmd(), aicmd.ConfirmOpts{}, "p1", s.sec(), body(t, `{"bad":1}`), nil, nil); err == nil || exitCode(t, err) != 2 {
		t.Fatalf("normalize error: %v", err)
	}

	if err := kit.RunSet(f, leafCmd(), aicmd.ConfirmOpts{}, "p1", (&section{stored: withStep, putErr: boom}).sec(), body(t, twoSteps), nil, nil); !errors.Is(err, boom) {
		t.Fatalf("put error: %v", err)
	}

	if err := kit.RunSet(f, leafCmd(), aicmd.ConfirmOpts{}, "p1", (&section{stored: withStep}).sec(), body(t, twoSteps), nil, func(map[string]any) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("after error: %v", err)
	}
}
