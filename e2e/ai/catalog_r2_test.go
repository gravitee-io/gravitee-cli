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
	"strings"
	"testing"
)

// K5b.14 (completion r2, R2-C18): a source definition without its type is
// refused by gctl before any call (the server answers only 400 "sourceKind
// and definition are required", spike WP5-R8), and `--kind manual` alone
// plans the manual source's definition. The manual source is an
// environment singleton another session may rely on: this test never
// confirms a manual create (its shape {type: manual, name} is proved live
// by WP5-R1); it checks the dry run (0 non-GET) or, when a manual source
// exists, the "exists" answer (0 non-GET).
func TestK5b14_SourceCreateNeedsTheDefinitionType(t *testing.T) {
	requireWrite(t)

	p := runPrefix()
	cat := gammaBase + "/modules/aim/catalog/"

	for _, c := range []struct{ body, want string }{
		{`{"sourceKind":"manual","definition":{"name":"` + p + `man"}}`, "--kind manual"},
		{`{"sourceKind":"mcp.server","definition":{"name":"` + p + `nt"}}`, "type: mcp-gateway"},
		{`{"sourceKind":"agent.provider.google-agent","definition":{"name":"` + p + `nt"}}`, "type: agent-provider"},
	} {
		f := wp5File(t, "s.json", c.body)
		for _, extra := range [][]string{{"--dry-run"}, {"--confirm", "gct1.0.0"}, nil} {
			before := len(requestsOf(t))
			args := append([]string{"ai", "catalog", "source", "create", "-f", f, "-o", "json"}, extra...)

			r := runCLI(t, "K5b.14", CLIOpts{}, "gctl", args...)
			if r.Code != 2 || nonGET(t, before) != 0 || len(requestsOf(t)) != before || !strings.Contains(r.Stderr, c.want) {
				t.Fatalf("source create %v: exit %d, requests %d, names %q: %t; want exit 2, none", extra, r.Code, len(requestsOf(t))-before, c.want, strings.Contains(r.Stderr, c.want))
			}

			assertNoSecretsOnStderr(t, r.Stderr)
		}
	}

	manuals := totalCount(t, cat+"sources?perPage=1&sourceKind=manual")
	before := len(requestsOf(t))

	plan := wp5Run(t, "K5b.14", "catalog", "source", "create", "--kind", "manual", "--dry-run")
	if nonGET(t, before) != 0 {
		t.Fatal("source create --kind manual --dry-run sent a non-GET request")
	}

	if manuals == 0 {
		items, _ := plan["items"].([]any)
		first, _ := firstOf(items)

		if plan["dryRun"] != true || str(plan, "confirmToken") == "" || len(items) != 1 || str(first, "method") != "POST" ||
			str(first, "description") != "manual" || str(first, "bodyDigest") == "" {
			t.Fatalf("manual dry run: dryRun %v, items %d, first %v %v", plan["dryRun"], len(items), str(first, "method"), str(first, "description"))
		}
	} else if str(plan, "status") != "exists" || str(plan, "id") == "" {
		t.Fatalf("manual source exists (%d): status %q", manuals, str(plan, "status"))
	}

	if totalCount(t, cat+"sources?perPage=1&sourceKind=manual") != manuals || totalCount(t, cat+"sources?perPage=1&q="+p) != 0 {
		t.Fatal("K5b.14 changed the sources")
	}
}
