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

package catalog_test

import (
	"reflect"
	"strings"
	"testing"

	kt "gravitee.io/gctl/cmd/ai/agent/leafkit/leafkittest"
	"gravitee.io/gctl/internal/clierr"
)

// R2-C18 (completion r2): a source definition without its type is refused
// before any call with the type the kind needs (the server answers only
// 400 "sourceKind and definition are required", WP5-R8), and --kind manual
// alone sends the manual source's definition.
func TestSourceCreateNeedsTheDefinitionType(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
		want string // in the message or hint
	}{
		{"manual -f", []string{"-f", writeFile(t, "m.yaml", "sourceKind: manual\ndefinition:\n  name: manual\n")}, "--kind manual"},
		{"mcp.server -f", []string{"-f", writeFile(t, "s.yaml", "sourceKind: mcp.server\ndefinition:\n  name: s\n")}, "type: mcp-gateway"},
		{"mcp.manual -f", []string{"-f", writeFile(t, "mm.yaml", "sourceKind: mcp.manual\ndefinition:\n  name: s\n")}, "type: manual"},
		{"llm prefix", []string{"--kind", "llm.provider.custom", "--definition-file", writeFile(t, "l.yaml", "name: l\n")}, "type: llm-provider"},
		{"agent prefix", []string{"--kind", "agent.provider.google-agent", "--definition-file", writeFile(t, "a.yaml", "name: a\n")}, "type: agent-provider"},
		{"unknown kind", []string{"--kind", "other.kind", "--definition-file", writeFile(t, "o.yaml", "name: o\n")}, "no type is known"},
		{"no sourceKind", []string{"-f", writeFile(t, "n.yaml", "definition:\n  type: manual\n")}, "sourceKind is required"},
		{"definition not an object", []string{"-f", writeFile(t, "d.yaml", "sourceKind: manual\ndefinition: manual\n")}, "definition must be an object"},
		{"empty type", []string{"-f", writeFile(t, "e.yaml", "sourceKind: mcp.server\ndefinition:\n  type: ''\n  name: s\n")}, "type: mcp-gateway"},
		{"no definition file", []string{"--kind", "mcp.server"}, "--kind manual needs no definition file"},
	} {
		for _, dry := range []bool{false, true} {
			args := append([]string{"catalog", "source", "create"}, c.args...)
			if dry {
				args = append(args, "--dry-run")
			}

			fk := kt.New()

			res := kt.Run(t, fk, kt.Opts{}, args...)
			if res.Code != 2 || len(fk.Calls()) != 0 {
				t.Fatalf("%s (dry run %t): exit %d, calls %v; want 2 and none", c.name, dry, res.Code, fk.Calls())
			}

			e := clierr.Classify(res.Err)
			if !strings.Contains(e.Message+" "+e.Hint, c.want) {
				t.Fatalf("%s: message %q hint %q do not name %q", c.name, e.Message, e.Hint, c.want)
			}
		}
	}

	// --kind manual alone: the singleton lookup, then one POST of
	// {sourceKind: manual, definition: {type: manual, name: manual}}.
	setup := func() *kt.Fake {
		return kt.New().
			On("GET", cat+`/sources\?.*sourceKind=manual.*`, kt.OK(`{"data":[],"pagination":{"totalCount":0}}`)).
			On("POST", cat+"/sources", kt.Status(201, `{"id":"m-1"}`)).
			On("GET", cat+"/sources/m-1", kt.OK(`{"id":"m-1","sourceKind":"manual","creationDate":"2999-01-01T00:00:00Z","definition":{"type":"manual","name":"manual"}}`))
	}
	kt.CheckFlow(t, kt.Flow{
		Name: "source create --kind manual", Setup: setup, WantStatus: "created",
		Args:         []string{"catalog", "source", "create", "--kind", "manual"},
		WantMutating: []string{"POST " + cat + "/sources"},
	})

	fk := setup()
	tok := kt.Token(t, fk, kt.Opts{}, "catalog", "source", "create", "--kind", "manual")

	fk = setup()
	if res := kt.Run(t, fk, kt.Opts{}, "catalog", "source", "create", "--kind", "manual", "--confirm", tok); res.Err != nil {
		t.Fatal(res.Err)
	}

	if want := (map[string]any{"sourceKind": "manual", "definition": map[string]any{"type": "manual", "name": "manual"}}); !reflect.DeepEqual(fk.Bodies[0], any(want)) {
		t.Fatalf("manual body %v, want %v", fk.Bodies[0], want)
	}

	// An existing manual source is the singleton: "exists", nothing sent.
	fk = kt.New().On("GET", cat+`/sources\?.*sourceKind=manual.*`,
		kt.OK(`{"data":[{"id":"m-0","sourceKind":"manual","definition":{"type":"manual","name":"team"}}],"pagination":{"totalCount":1}}`))
	if res := kt.Run(t, fk, kt.Opts{}, "catalog", "source", "create", "--kind", "manual"); res.Err != nil || len(fk.Mutating()) != 0 ||
		kt.Doc(t, res.Out)["status"] != "exists" || kt.Doc(t, res.Out)["id"] != "m-0" {
		t.Fatalf("manual singleton: %v %s, mutating %v", res.Err, res.Out, fk.Mutating())
	}
}
