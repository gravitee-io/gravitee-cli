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
	"encoding/json"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

// Completion r2s1: filter-tools-list (R2-C17) and the FGA plan notes
// (R2-C16), spike WP3-R2-1.

func filterProxy(fga, filter bool) string {
	var m map[string]any
	_ = json.Unmarshal([]byte(proxyJSON("p1", "STUDIO", fga)), &m)
	m["filterToolsList"] = filter

	b, _ := json.Marshal(m)

	return string(b)
}

func filterServer(before, after string) *mcpclitest.Server {
	return newServer().
		On("GET", aimP+"/mcp-proxies/p1", before, after).
		On("GET", aimP+"/deployable/p1/general", general("DEPLOYED")).
		On("PUT", aimP+"/mcp-studios/p1/fga", `{}`).
		On("POST", v2P+"/apis/p1/deployments", ``)
}

func TestFilterToolsListEnableSequence(t *testing.T) {
	s := filterServer(filterProxy(true, false), filterProxy(true, true))
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "filter-tools-list", "enable", "p1"); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s,
		"GET "+aimP+"/mcp-proxies/p1", "GET "+aimP+"/deployable/p1/general",
		"PUT "+aimP+"/mcp-studios/p1/fga", "POST "+v2P+"/apis/p1/deployments",
		"GET "+aimP+"/deployable/p1/general", "GET "+aimP+"/mcp-proxies/p1")

	if b := s.Body(t, "PUT", aimP+"/mcp-studios/p1/fga"); b["enabled"] != true || b["filterToolsList"] != true {
		t.Fatalf("PUT body = %v", b)
	}

	a := mcpclitest.Action(t, e)
	if a["status"] != "filter-enabled" || a["filterToolsList"] != true || a["fgaEnabled"] != true || a["governed"] != true {
		t.Fatalf("action = %v", a)
	}

	if strings.Contains(e.Out.String()+e.Err.String(), canary) {
		t.Fatal("the upstream token was printed")
	}

	for _, format := range []string{"yaml", "table", "id"} {
		e := filterServer(filterProxy(true, false), filterProxy(true, true)).Factory(format)
		if err := e.Run(NewMCPProxyCmd, "filter-tools-list", "enable", "p1"); err != nil || !strings.Contains(e.Out.String(), "p1") {
			t.Fatalf("-o %s: %v %q", format, err, e.Out.String())
		}
	}
}

func TestFilterToolsListRefusalsAndTiers(t *testing.T) {
	// FGA off: AIM keeps the filter off, so enable is exit 6 with no write.
	s := filterServer(filterProxy(false, false), filterProxy(false, false))
	e := s.Factory("json")

	err := e.Run(NewMCPProxyCmd, "filter-tools-list", "enable", "p1")
	if code := mcpclitest.Code(err); code != 6 || len(s.Mutating()) != 0 || !strings.Contains(err.Error(), "FGA is off") {
		t.Fatalf("exit %d, mutating %v", code, s.Mutating())
	}

	// A PROXY-mode proxy: exit 8.
	p := newServer().On("GET", aimP+"/mcp-proxies/p1", proxyJSON("p1", "PROXY", false))
	if code := mcpclitest.Code(p.Factory("json").Run(NewMCPProxyCmd, "filter-tools-list", "enable", "p1")); code != 8 || len(p.Mutating()) != 0 {
		t.Fatalf("proxy mode exit %d", code)
	}

	// Disable is dangerous: no token, exit 2 and no write; the plan says so.
	d := filterServer(filterProxy(true, true), filterProxy(true, false))
	if code := mcpclitest.Code(d.Factory("json").Run(NewMCPProxyCmd, "filter-tools-list", "disable", "p1")); code != 2 || len(d.Mutating()) != 0 {
		t.Fatalf("disable without token exit %d", code)
	}

	if plan := mcpclitest.Plan(t, d, NewMCPProxyCmd, "filter-tools-list", "disable", "p1"); plan.Tier != "dangerous" || len(plan.Items) != 2 {
		t.Fatalf("disable plan = %+v", plan)
	}

	on := filterServer(filterProxy(true, false), filterProxy(true, true))
	if plan := mcpclitest.Plan(t, on, NewMCPProxyCmd, "filter-tools-list", "enable", "p1"); plan.Tier != "write" {
		t.Fatalf("enable plan = %+v", plan)
	}
}

func TestFilterToolsListUnchangedNoDeployAndReadBack(t *testing.T) {
	for name, before := range map[string]string{"already on": filterProxy(true, true)} {
		s := newServer().On("GET", aimP+"/mcp-proxies/p1", before).On("GET", aimP+"/deployable/p1/general", general("DEPLOYED"))
		e := s.Factory("json")

		if err := e.Run(NewMCPProxyCmd, "filter-tools-list", "enable", "p1"); err != nil || len(s.Mutating()) != 0 ||
			mcpclitest.Action(t, e)["status"] != "unchanged" {
			t.Fatalf("%s: err %v, mutating %v", name, err, s.Mutating())
		}
	}

	// Disable on a studio whose FGA is off: the filter is off already.
	off := newServer().On("GET", aimP+"/mcp-proxies/p1", filterProxy(false, false)).On("GET", aimP+"/deployable/p1/general", general("NEED_REDEPLOY"))
	e := off.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "filter-tools-list", "disable", "p1"); err != nil || len(off.Mutating()) != 0 ||
		mcpclitest.Action(t, e)["status"] != "unchanged" {
		t.Fatalf("disable with FGA off: err %v, mutating %v", err, off.Mutating())
	}

	nd := filterServer(filterProxy(true, false), filterProxy(true, true))
	e = nd.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "filter-tools-list", "enable", "p1", "--no-deploy"); err != nil {
		t.Fatal(err)
	}

	for _, c := range nd.Calls() {
		if strings.Contains(c, "/deployments") {
			t.Fatalf("--no-deploy deployed: %v", nd.Calls())
		}
	}

	// The server answers 200 but keeps the filter off: exit 6.
	rb := filterServer(filterProxy(true, false), filterProxy(true, false))
	if code := mcpclitest.Code(rb.Factory("json").Run(NewMCPProxyCmd, "filter-tools-list", "enable", "p1")); code != 6 {
		t.Fatalf("read-back mismatch exit %d", code)
	}

	for status, want := range map[int]int{400: 7, 404: 5, 500: 9} {
		f := filterServer(filterProxy(true, false), filterProxy(true, true)).Fail("PUT", aimP+"/mcp-studios/p1/fga", status, `{}`)
		if code := mcpclitest.Code(f.Factory("json").Run(NewMCPProxyCmd, "filter-tools-list", "enable", "p1")); code != want {
			t.Errorf("PUT %d: exit %d, want %d", status, code, want)
		}
	}
}

// R2-C16: fga enable warns (plan note and stderr) when no plan identifies a
// user; disable says the filter goes too.
func TestFgaPlanNotes(t *testing.T) {
	for name, tc := range map[string]struct {
		plans string
		warn  bool
	}{
		"api key only":        {plansJSON("API_KEY"), true},
		"api key and keyless": {plansJSON("API_KEY", "KEY_LESS"), true},
		"no plan":             {`{"data":[]}`, true},
		"jwt":                 {plansJSON("API_KEY", "JWT"), false},
		"oauth2":              {plansJSON("OAUTH2"), false},
		"closed jwt":          {`{"data":[{"status":"CLOSED","security":{"type":"JWT"}},{"status":"PUBLISHED","security":{"type":"API_KEY"}}]}`, true},
	} {
		t.Run(name, func(t *testing.T) {
			s := fgaServer("STUDIO", false).On("GET", v2P+"/apis/p1/plans", tc.plans)
			e := s.Factory("json")

			plan := mcpclitest.Plan(t, s, NewMCPProxyCmd, "fga", "enable", "p1")
			if got := strings.Contains(notesOf(plan), "empty subject"); got != tc.warn {
				t.Fatalf("plan note %t:\n%s", got, notesOf(plan))
			}

			if err := e.Run(NewMCPProxyCmd, "fga", "enable", "p1", "--dry-run"); err != nil {
				t.Fatal(err)
			}

			if got := strings.Contains(e.Err.String(), "Warning: no plan of this studio identifies a user"); got != tc.warn {
				t.Fatalf("stderr warning %t: %q", got, e.Err.String())
			}
		})
	}

	s := fgaServer("STUDIO", true).On("GET", aimP+"/mcp-proxies/p1", filterProxy(true, true))
	if plan := mcpclitest.Plan(t, s, NewMCPProxyCmd, "fga", "disable", "p1"); !strings.Contains(notesOf(plan), "tools/list filter is turned off too") {
		t.Fatalf("disable notes:\n%s", notesOf(plan))
	}

	bad := fgaServer("STUDIO", false).Fail("GET", v2P+"/apis/p1/plans", 500, `{}`)
	if code := mcpclitest.Code(bad.Factory("json").Run(NewMCPProxyCmd, "fga", "enable", "p1")); code != 9 || len(bad.Mutating()) != 0 {
		t.Fatalf("plans read failure: exit %d", code)
	}
}
