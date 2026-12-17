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

//go:build e2e_gamma

package aie2e

import (
	"strconv"
	"strings"
	"testing"
)

// K5b.15 (completion r2 session 4, spike WP5-R11): the NAME cell of an
// apim.api source is its definition.apiName and the NAME cell of an MCP
// server item its definition.serverInfo.name (neither carries
// definition.name); `model list --providers -o id` warns that provider
// names are not ids instead of printing nothing. GET only, on whatever the
// stack holds: names are compared, never logged.
func TestK5b15_CatalogNamesAndIDOutput(t *testing.T) {
	cat := gammaBase + "/modules/aim/catalog/"
	before := len(requestsOf(t))

	for _, c := range []struct {
		args    []string
		raw     string
		name    func(map[string]any) string
		columns func(m map[string]any, name string) []string
	}{
		{
			[]string{"catalog", "source", "list", "--kind", "apim.api", "--all"}, cat + "sources?sourceKind=apim.api&perPage=200",
			func(m map[string]any) string { return nested(m, "definition", "apiName") },
			func(m map[string]any, name string) []string {
				return []string{name, "apim.api", nested(m, "definition", "type"), k5b15Number(m["agentCount"]), str(m, "id")}
			},
		},
		{
			[]string{"catalog", "item", "list", "--kind", "mcp-server", "--all"}, cat + "items?kind=mcp-server&perPage=200",
			func(m map[string]any) string { return nested(m, "definition", "serverInfo", "name") },
			func(m map[string]any, name string) []string {
				return []string{"mcp-server", name, str(m, "entityId"), str(m, "sourceKind"), str(m, "id")}
			},
		},
	} {
		raw := rawJSON(t, c.raw)
		data, _ := raw["data"].([]any)

		r := runCLI(t, "K5b.15", CLIOpts{}, "gctl", append(append([]string{"ai"}, c.args...), "-o", "table")...)
		if r.Code != 0 {
			t.Fatalf("%v -o table: exit %d", c.args[:3], r.Code)
		}

		wp5NoSecretText(t, r.Stdout, r.Stderr)

		named := 0

		for _, it := range data {
			m, _ := it.(map[string]any)

			name := c.name(m)
			if name == "" || nested(m, "definition", "name") != "" {
				continue // not the shape this test is about
			}

			named++

			if !k5b1TableRow(r.Stdout, c.columns(m, name)...) {
				t.Fatalf("%v: the row of %s does not show its %s name", c.args[:3], str(m, "id"), c.args[1])
			}
		}

		t.Logf("%v: %d row(s) named by the fallback", c.args[:3], named)
	}

	r := runCLI(t, "K5b.15", CLIOpts{}, "gctl", "ai", "catalog", "model", "list", "--providers", "-o", "id")
	if r.Code != 0 || r.Stdout != "" || !strings.Contains(r.Stderr, "no printable id") {
		t.Fatalf("model list --providers -o id: exit %d, stdout %d byte(s), warned %t", r.Code, len(r.Stdout), strings.Contains(r.Stderr, "no printable id"))
	}

	wp5NoSecretText(t, r.Stdout, r.Stderr)

	if n := nonGET(t, before); n != 0 {
		t.Fatalf("K5b.15 sent %d non-GET request(s)", n)
	}
}

// k5b15Number prints a JSON number as the table does (an integer count).
func k5b15Number(v any) string {
	if f, ok := v.(float64); ok {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}

	return ""
}
