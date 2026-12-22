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

package mcpproxy

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

const (
	defP7      = "/management/v2/environments/DEFAULT/apis/p7"
	plansP7    = defP7 + "/plans"
	planP7     = plansP7 + "/pl1"
	apiFlow    = `{"name":"api-flow","request":[{"name":"h","policy":"transform-headers","configuration":{"scope":"REQUEST"}}]}`
	planFlow   = `{"name":"plan-flow","request":[{"name":"h","policy":"transform-headers","configuration":{"scope":"REQUEST"}}]}`
	apiFlowOn  = `{"id":"f1","name":"api-flow","enabled":true,"request":[{"name":"h","enabled":true,"policy":"transform-headers","configuration":{"scope":"REQUEST"}}]}`
	planFlowOn = `{"id":"f2","name":"plan-flow","enabled":true,"request":[{"name":"h","enabled":true,"policy":"transform-headers","configuration":{"scope":"REQUEST"}}]}`
	stored0    = `{"id":"p7","name":"weather","flows":[],"flowExecution":{"mode":"DEFAULT","matchRequired":false}}`
	storedAPI  = `{"id":"p7","name":"weather","flows":[` + apiFlowOn + `],"flowExecution":{"mode":"DEFAULT","matchRequired":false}}`
	plan0      = `{"id":"pl1","name":"Default","status":"PUBLISHED","flows":[]}`
	planSet    = `{"id":"pl1","name":"Default","status":"PUBLISHED","flows":[` + planFlowOn + `]}`
)

// flowsDef is an export with an API flow and a plan flow.
func flowsDef(t *testing.T) string {
	t.Helper()

	return writeFile(t, "def.json", `{"api":{"name":"weather","flows":[`+apiFlow+`]},"plans":[{"name":"Default","flows":[`+planFlow+`]}]}`)
}

func flowsImportServer(defs, plans, plan []string) *mcpclitest.Server {
	return importServer().
		On("GET", defP7, defs...).
		On("PUT", defP7, `{}`).
		On("GET", plansP7, plans...).
		On("GET", planP7, plan...).
		On("PUT", planP7, `{}`)
}

func list(items ...string) string { return `{"data":[` + strings.Join(items, ",") + `]}` }

// The import route drops the flows (live): gctl sets the API flows and the
// plan flows through management v2, reads them back and says so.
func TestImportSetsTheFlowsTheRouteDrops(t *testing.T) {
	def := flowsDef(t)

	plan := mcpclitest.Plan(t, flowsImportServer([]string{stored0}, []string{list(plan0)}, []string{plan0}), NewMCPProxyCmd, "import", "-f", def)
	if n := notesOf(plan); len(plan.Items) != 3 || !strings.Contains(n, "stores neither api.flows nor plan flows") ||
		!strings.Contains(n, `flows of plan "Default"`) {
		t.Fatalf("plan %+v", plan)
	}

	s := flowsImportServer([]string{stored0, storedAPI}, []string{list(plan0)}, []string{plan0, planSet})
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "import", "-f", def); err != nil {
		t.Fatal(err)
	}

	if got := strings.Join(s.Mutating(), "\n"); !strings.Contains(got, "PUT "+defP7) || !strings.Contains(got, "PUT "+planP7) {
		t.Fatalf("mutating %s", got)
	}

	if b := s.Body(t, "PUT", planP7); mcpclitest.Len(b["flows"]) != 1 || b["status"] != "PUBLISHED" {
		t.Fatalf("plan PUT %v", b)
	}

	a := mcpclitest.Action(t, e)
	if a["status"] != "imported" || a["flowsRepairedVia"] != "management-v2" || mcpclitest.Len(a["flowsRepaired"]) != 2 {
		t.Fatalf("action %v", a)
	}
}

// A definition without flows makes no flow write.
func TestImportWithoutFlowsWritesNoFlows(t *testing.T) {
	s := flowsImportServer([]string{stored0}, []string{list(plan0)}, []string{plan0})
	def := writeFile(t, "def.json", `{"api":{"name":"weather","flows":[]},"plans":[{"name":"Default","flows":[]}]}`)

	if err := s.Factory("json").Run(NewMCPProxyCmd, "import", "-f", def); err != nil {
		t.Fatal(err)
	}

	if got := s.Mutating(); len(got) != 2 {
		t.Fatalf("mutating %v", got)
	}
}

// A part that does not read back is exit 6 naming it, with the proxy id.
func TestImportFlowsNotStoredIsExit6(t *testing.T) {
	def := flowsDef(t)

	cases := map[string]struct {
		s    *mcpclitest.Server
		part string
	}{
		"api read-back": {flowsImportServer([]string{stored0}, []string{list(plan0)}, []string{plan0}), "api.flows"},
		"plan read-back": {flowsImportServer([]string{stored0, storedAPI}, []string{list(plan0)}, []string{plan0}),
			"plans[Default].flows"},
		"no such plan": {flowsImportServer([]string{stored0, storedAPI}, []string{list()}, []string{plan0}), "plans[Default].flows"},
		"plan list":    {flowsImportServer([]string{stored0, storedAPI}, []string{"!500"}, []string{plan0}), "plans[Default].flows"},
		"plan PUT":     {flowsImportServer([]string{stored0, storedAPI}, []string{list(plan0)}, []string{plan0}).Fail("PUT", planP7, 403, `{}`), "plans[Default].flows"},
		"api PUT":      {flowsImportServer([]string{stored0}, []string{list(plan0)}, []string{plan0}).Fail("PUT", defP7, 400, `{}`), "api.flows"},
	}

	for name, tc := range cases {
		err := tc.s.Factory("json").Run(NewMCPProxyCmd, "import", "-f", def)

		ce := clierr.Classify(err)
		if ce.ExitCode() != 6 || !strings.Contains(ce.Message, "was imported, but the server did not store "+tc.part) {
			t.Fatalf("%s: %v", name, err)
		}

		if d, _ := ce.Details.(map[string]any); d["id"] != "p7" || !strings.Contains(ce.Hint, "--section flows") {
			t.Fatalf("%s: details %v hint %q", name, ce.Details, ce.Hint)
		}
	}
}

// Reimport: an empty api.flows in the file removes the stored flows (the
// route keeps them); stored flows equal to the file make no write.
func TestReimportMakesTheStoredFlowsEqualTheFile(t *testing.T) {
	reimport := func(defs ...string) *mcpclitest.Server {
		return newServer().
			On("GET", aimP+"/mcp-proxies/p1", proxyKeys("p1", nil)).
			On("POST", aimP+"/mcp-proxies/p1/_import/preview", `{"name":"weather","mode":"PROXY"}`).
			On("PUT", aimP+"/mcp-proxies/p1/_import/definition", `{"id":"p1"}`).
			On("GET", aimP+"/deployable/p1/general", general("NEED_REDEPLOY")).
			On("GET", defP1, defs...).
			On("PUT", defP1, `{}`)
	}

	def := writeFile(t, "def.json", `{"api":{"name":"weather","flows":[]}}`)

	plan := mcpclitest.Plan(t, reimport(storedAPI), NewMCPProxyCmd, "reimport", "p1", "-f", def)
	if len(plan.Items) != 2 || plan.Items[1].Path != "{V2}/apis/p1" {
		t.Fatalf("plan %+v", plan)
	}

	token := mcpclitest.Token(t, reimport(storedAPI), NewMCPProxyCmd, "reimport", "p1", "-f", def)
	s := reimport(storedAPI, stored0)
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "reimport", "p1", "-f", def, "--confirm", token); err != nil {
		t.Fatal(err)
	}

	if b := s.Body(t, "PUT", defP1); mcpclitest.Len(b["flows"]) != 0 {
		t.Fatalf("PUT %v", b)
	}

	if a := mcpclitest.Action(t, e); a["status"] != "reimported" || mcpclitest.Len(a["flowsRepaired"]) != 1 {
		t.Fatalf("action %v", a)
	}

	s = reimport(stored0)
	token = mcpclitest.Token(t, reimport(stored0), NewMCPProxyCmd, "reimport", "p1", "-f", def)

	if err := s.Factory("json").Run(NewMCPProxyCmd, "reimport", "p1", "-f", def, "--confirm", token); err != nil {
		t.Fatal(err)
	}

	for _, c := range s.Mutating() {
		if strings.Contains(c, defP1) {
			t.Fatalf("flows already equal, but %v", s.Mutating())
		}
	}

	bad := writeFile(t, "bad.json", `{"api":{"name":"weather","flows":{}}}`)
	if code := mcpclitest.Code(reimport(stored0).Factory("json").Run(NewMCPProxyCmd, "reimport", "p1", "-f", bad)); code != 2 {
		t.Fatalf("bad flows: exit %d", code)
	}

	badPlan := writeFile(t, "badp.json", `{"api":{"name":"weather"},"plans":[{"name":"Default","flows":["x"]},"skip",{"flows":[]}]}`)
	if code := mcpclitest.Code(reimport(stored0).Factory("json").Run(NewMCPProxyCmd, "import", "-f", badPlan)); code != 2 {
		t.Fatalf("bad plan flows: exit %d", code)
	}
}
