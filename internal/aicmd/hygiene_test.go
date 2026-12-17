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

package aicmd

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/clierr"
)

// -o id is piped into xargs: ids that would be read as a flag or split into
// words are not printed (SEC-09).
func TestIDOutputRefusesShellUnsafeIDs(t *testing.T) {
	f, s := testFactory(nil, "c", false)
	f.OutputFormat = "id"

	_ = PrintList(f, NewListEnvelope(raws(
		`{"id":"good-1"}`, `{"id":"--context=prod"}`, `{"id":"a b"}`, `{"id":"x\u202ey"}`, `{"id":"x\u200by"}`, `{"id":"a'b"}`,
	), 1, 10, 6, false), listCols)

	if s.out.String() != "good-1\n" {
		t.Fatalf("stdout = %q, want only the safe id", s.out.String())
	}

	if !strings.Contains(s.err.String(), "5 item(s)") {
		t.Fatalf("stderr = %q", s.err.String())
	}

	f, s = testFactory(nil, "c", false)
	f.OutputFormat = "id"

	_ = PrintAction(f, Action{ID: "-rf", Status: "deployed"})

	if s.out.String() != "" {
		t.Fatalf("unsafe action id printed: %q", s.out.String())
	}
}

// bidiAndInvisible also holds DEL and C1 controls, among them the 8-bit OSC,
// ST and CSI (review SEC3-R3-02).
var bidiAndInvisible = []string{"\u202a", "\u202b", "\u202c", "\u202d", "\u202e", "\u2066", "\u2067", "\u2068", "\u2069", "\u200e", "\u200f", "\u061c", "\u200b", "\u2028", "\u2029", "\u007f", "\u0080", "\u0085", "\u009b", "\u009c", "\u009d", "\u009f"}

// JSON and YAML output escape bidi, zero-width, line-separator, DEL and C1
// characters instead of emitting them raw, and still decode to the same value
// (SEC-10). Before SEC3-R3-03, DEL or C1 made -o yaml fail outright.
func TestStructuredOutputEscapesBidi(t *testing.T) {
	name := "a" + strings.Join(bidiAndInvisible, "x") + "b"
	doc := map[string]any{"name": name, "nested": []any{map[string]any{name: name}}}

	j, err := EncodeJSON(doc)
	if err != nil {
		t.Fatal(err)
	}

	y, err := EncodeYAML(doc)
	if err != nil {
		t.Fatal(err)
	}

	for format, out := range map[string][]byte{"json": j, "yaml": y} {
		for _, r := range bidiAndInvisible {
			if bytes.Contains(out, []byte(r)) {
				t.Errorf("%s output contains raw %U:\n%s", format, []rune(r)[0], out)
			}
		}
	}

	var fromJSON, fromYAML map[string]any
	if err := json.Unmarshal(j, &fromJSON); err != nil || fromJSON["name"] != name {
		t.Fatalf("JSON does not round-trip: %v %q", err, fromJSON["name"])
	}

	if err := yaml.Unmarshal(y, &fromYAML); err != nil || fromYAML["name"] != name {
		t.Fatalf("YAML does not round-trip: %v %q\n%s", err, fromYAML["name"], y)
	}
}

// A registered secret containing a quote must be scrubbed from -o yaml, where
// it is written in YAML's single-quoted form with the quote doubled.
func TestScrubYAMLSingleQuotedForm(t *testing.T) {
	t.Cleanup(ResetSecrets)

	secret := "*Zq8x'W3rT9vLm2"
	RegisterSecret(secret)

	ce := clierr.Invalid("x")
	ce.ServerMessage = "echo " + secret

	var buf bytes.Buffer
	if err := clierr.Render(NewScrubWriter(&buf), ce, clierr.FormatYAML); err != nil {
		t.Fatal(err)
	}

	if strings.Contains(buf.String(), "W3rT9vLm2") {
		t.Fatalf("yaml output leaks the secret:\n%s", buf.String())
	}
}

func helpTree() (root *cobra.Command, out *bytes.Buffer) {
	out = &bytes.Buffer{}
	root = &cobra.Command{Use: "gctl", SilenceErrors: true, SilenceUsage: true}
	root.SetOut(out)
	root.SetErr(out)

	ai := GroupCmd("ai", "ai group")
	agent := GroupCmd("agent", "agent group")
	agent.AddCommand(&cobra.Command{Use: "list", RunE: func(*cobra.Command, []string) error { return nil }})
	ai.AddCommand(agent)
	root.AddCommand(ai)

	return root, out
}

// --help after an unknown (or gctl-ro pruned) subcommand is a usage error,
// not the parent's help with exit 0 (05 RO-7).
func TestGroupHelpAfterUnknownSubcommandIsUsage(t *testing.T) {
	for _, args := range [][]string{
		{"ai", "agent", "stop", "--help"},
		{"ai", "agent", "stop", "-h"},
		{"ai", "frob", "--help"},
		{"ai", "agent", "--help", "stop"},
	} {
		root, out := helpTree()
		root.SetArgs(args)

		_, err := root.ExecuteC()
		if ce := clierr.Classify(err); ce == nil || ce.Code != clierr.CodeUsage {
			t.Errorf("%v: err = %v, want usage", args, err)
		}

		if strings.Contains(out.String(), "Usage:") {
			t.Errorf("%v printed help:\n%s", args, out.String())
		}
	}

	for _, args := range [][]string{{"ai", "--help"}, {"ai", "agent", "-h"}, {"ai", "agent", "list", "--help"}, {"ai", "agent"}} {
		root, out := helpTree()
		root.SetArgs(args)

		if _, err := root.ExecuteC(); err != nil {
			t.Errorf("%v: err = %v, want help with exit 0", args, err)
		}

		if !strings.Contains(out.String(), "Usage:") {
			t.Errorf("%v printed no help:\n%s", args, out.String())
		}
	}
}
