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
	"encoding/json"
	"strings"
	"testing"

	kt "gravitee.io/gctl/cmd/ai/agent/leafkit/leafkittest"
)

// Output gaps found by checking the leaves live (completion r2 session 4,
// spikes WP5-R11): an apim.api source carries definition.apiName and an MCP
// server item definition.serverInfo.name, never definition.name, so their
// NAME cell was empty; model list --providers -o id printed nothing.

const (
	r2s4APISource = `{"id":"s-api","sourceKind":"apim.api","agentCount":0,` +
		`"definition":{"type":"apim-api","apiId":"a-1","apiName":"Orders API"}}`
	r2s4ServerItem = `{"id":"i-srv","kind":"mcp-server","entityId":"mcp-server.weather","slug":"weather",` +
		`"sourceId":"s-1","sourceKind":"mcp.server","definition":{"protocolVersion":"2025-06-18",` +
		`"serverInfo":{"name":"Weather Server","version":"1.0"}}}`
)

func TestNameColumnFallsBackToTheAPIAndServerName(t *testing.T) {
	for _, c := range []struct {
		args       []string
		route, doc string
		want       string
	}{
		{[]string{"catalog", "source", "list"}, sources, r2s4APISource, "Orders API"},
		{[]string{"catalog", "item", "list"}, cat + "/items", r2s4ServerItem, "Weather Server"},
	} {
		setup := func() *kt.Fake { return kt.New().On("GET", c.route+`.*`, kt.OK(page(c.doc))) }

		res := kt.Run(t, setup(), kt.Opts{}, append(c.args, "-o", "table")...)
		if res.Err != nil {
			t.Fatal(res.Err)
		}

		lines := strings.Split(res.Out, "\n")
		if len(lines) < 2 || !strings.HasPrefix(lines[0], "NAME") && !strings.Contains(lines[0], " NAME ") ||
			!strings.Contains(lines[1], c.want) {
			t.Fatalf("%v table: want the name %q in the row\n%s", c.args, c.want, res.Out)
		}

		// json prints the server page unchanged: no synthesized name.
		j := kt.Run(t, setup(), kt.Opts{}, c.args...)

		var env struct {
			Data []map[string]any `json:"data"`
		}

		if j.Err != nil || json.Unmarshal([]byte(j.Out), &env) != nil || len(env.Data) != 1 {
			t.Fatalf("%v json: %v %q", c.args, j.Err, j.Out)
		}

		if _, ok := env.Data[0]["name"]; ok {
			t.Fatalf("%v json gained a name key: %v", c.args, env.Data[0])
		}
	}

	// definition.name still wins over the fallbacks.
	both := `{"id":"s-2","sourceKind":"mcp.server","definition":{"type":"mcp-gateway","name":"Primary","apiName":"Other",` +
		`"serverInfo":{"name":"Third"}}}`

	res := kt.Run(t, kt.New().On("GET", sources+`.*`, kt.OK(page(both))), kt.Opts{}, "catalog", "source", "list", "-o", "table")
	if res.Err != nil || !strings.Contains(res.Out, "Primary") || strings.Contains(res.Out, "Other") || strings.Contains(res.Out, "Third") {
		t.Fatalf("definition.name must win: %v\n%s", res.Err, res.Out)
	}
}

// The dry-run plan of a delete names the object by the same rule (it named
// an apim.api source and an MCP server item by id or slug before).
func TestDeleteNotesNameTheAPIAndServer(t *testing.T) {
	for _, c := range []struct {
		args       []string
		route, doc string
		want       string
	}{
		{[]string{"catalog", "source", "delete", "s-api"}, sources + "/s-api", r2s4APISource, `\"Orders API\"`},
		{[]string{"catalog", "item", "delete", "i-srv"}, cat + "/items/i-srv", r2s4ServerItem, `\"Weather Server\"`},
	} {
		fk := kt.New().On("GET", c.route, kt.OK(c.doc)).On("GET", `.*`, kt.OK(page()))

		res := kt.Run(t, fk, kt.Opts{}, append(c.args, "--dry-run")...)
		if res.Err != nil || len(fk.Mutating()) != 0 || !strings.Contains(res.Out, c.want) {
			t.Fatalf("%v --dry-run: %v, mutating %v; want a note naming %s\n%s", c.args, res.Err, fk.Mutating(), c.want, res.Out)
		}
	}
}

// model list --providers: the provider names are not ids. -o id warns on
// stderr and prints nothing (exit 0), like a document without an id; -q
// keeps stderr quiet; a list that has ids prints them with no warning.
func TestProviderNamesHaveNoPrintableID(t *testing.T) {
	setup := func() *kt.Fake {
		return kt.New().On("GET", cat+`/models/_providers`, kt.OK(`["Anthropic","Google Gemini"]`))
	}

	res := kt.Run(t, setup(), kt.Opts{}, "catalog", "model", "list", "--providers", "-o", "id")
	if res.Err != nil || res.Out != "" || !strings.Contains(res.Stderr, "no printable id") {
		t.Fatalf("--providers -o id: %v out %q stderr %q", res.Err, res.Out, res.Stderr)
	}

	res = kt.Run(t, setup(), kt.Opts{}, "catalog", "model", "list", "--providers", "-o", "id", "-q")
	if res.Err != nil || res.Out != "" || res.Stderr != "" {
		t.Fatalf("--providers -o id -q: %v out %q stderr %q", res.Err, res.Out, res.Stderr)
	}

	res = kt.Run(t, kt.New().On("GET", cat+`/models.*`, kt.OK(page(envelope("m-1", "model", "a")))), kt.Opts{},
		"catalog", "model", "list", "-o", "id")
	if res.Err != nil || strings.TrimSpace(res.Out) != "m-1" || strings.Contains(res.Stderr, "printable") {
		t.Fatalf("model list -o id: %v out %q stderr %q", res.Err, res.Out, res.Stderr)
	}

	// An empty list is not warned about.
	res = kt.Run(t, kt.New().On("GET", cat+`/models.*`, kt.OK(page())), kt.Opts{}, "catalog", "model", "list", "-o", "id")
	if res.Err != nil || res.Out != "" || res.Stderr != "" {
		t.Fatalf("empty model list -o id: %v out %q stderr %q", res.Err, res.Out, res.Stderr)
	}
}
