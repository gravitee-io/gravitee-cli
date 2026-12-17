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

package identity

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	kit "gravitee.io/gctl/internal/aileaf/aileaftest"
)

// am403 is AIM's relay of AM's 403 for an agent id the domain never held
// (live 4.14.3, spikes.md WP1-C7).
const am403 = `{"code":"am_upstream_error","message":"Permission denied","upstreamStatus":403}`

func agentList(items ...string) string {
	return `{"items":[` + strings.Join(items, ",") + `],"page":0,"perPage":100,"total":` + itoa(len(items)) + `}`
}

func itoa(n int) string {
	b, _ := json.Marshal(n)

	return string(b)
}

// ---- provider create: re-run, taken name or issuer, read-back -----------

// A re-run of the same create finds the provider with this name and issuer
// URL and sends nothing (status exists); its dry run has no item.
func TestProviderCreateRerunIsExists(t *testing.T) {
	list := `{"data":[` + idp + `],"pagination":{"totalCount":1}}`
	args := []string{"provider", "create", "--name", "dr-idp", "--issuer-url", "https://idp.example.com"}

	e, root := newEnv(providerCreateServer(list))
	if code := e.Run(t, root(), args...); code != 0 {
		t.Fatalf("exit = %d: %s", code, e.Err.String())
	}

	if out := e.JSON(t); out["status"] != "exists" || out["id"] != "i1" || len(e.Mutating()) != 0 {
		t.Fatalf("output %v calls %v", out, e.Calls())
	}

	e2, root2 := newEnv(providerCreateServer(list))
	if code := e2.Run(t, root2(), append(args, "--dry-run")...); code != 0 {
		t.Fatalf("dry run exit = %d", code)
	}

	if items, _ := e2.JSON(t)["items"].([]any); len(items) != 0 || len(e2.Mutating()) != 0 {
		t.Fatalf("dry run items %v calls %v", items, e2.Calls())
	}
}

// The server stores a second provider under a taken name and refuses a taken
// issuer URL with a 409 naming the other provider: both are refused before
// any POST, and the hint names the holder's id.
func TestProviderCreateRefusesATakenNameOrIssuer(t *testing.T) {
	holder := `{"id":"i9","name":"dr-idp","issuerUrl":"https://idp.example.com"}`

	for name, tc := range map[string]struct{ flagName, issuer, hint string }{
		"taken name":   {"dr-idp", "https://other.example.com", "provider update i9"},
		"taken issuer": {"other", "https://idp.example.com", "provider get i9"},
	} {
		e, root := newEnv(providerCreateServer(`{"data":[` + holder + `],"pagination":{"totalCount":1}}`))

		if code := e.Run(t, root(), "provider", "create", "--name", tc.flagName, "--issuer-url", tc.issuer); code != 6 {
			t.Fatalf("%s: exit = %d, want 6", name, code)
		}

		if len(e.Mutating()) != 0 || !strings.Contains(e.Err.String(), tc.hint) {
			t.Fatalf("%s: calls %v stderr %s", name, e.Calls(), e.Err.String())
		}
	}
}

func TestProviderCreateReadBackAndServerConflict(t *testing.T) {
	moved := strings.Replace(idp, "https://idp.example.com", "https://elsewhere.example.com", 1)
	srv := kit.NewServer().
		On("GET", idps, kit.OK(`{"data":[],"pagination":{"totalCount":0}}`)).
		On("POST", idps, kit.OK(idp)).
		On("GET", idps+"/i1", kit.OK(moved))
	e, root := newEnv(srv)

	if code := e.Run(t, root(), "provider", "create", "--name", "dr-idp", "--issuer-url", "https://idp.example.com"); code != 6 {
		t.Fatalf("read-back mismatch: exit = %d, want 6", code)
	}

	// A provider registered between the list and the POST: the server's 409.
	srv2 := kit.NewServer().
		On("GET", idps, kit.OK(`{"data":[],"pagination":{"totalCount":0}}`)).
		On("POST", idps, kit.Status(409, `{"code":"conflict","message":"This issuer URL is already registered"}`))
	e2, root2 := newEnv(srv2)

	if code := e2.Run(t, root2(), "provider", "create", "--name", "dr-idp", "--issuer-url", "https://idp.example.com"); code != 6 {
		t.Fatalf("server 409: exit = %d, want 6", code)
	}

	// No usable id in the create answer.
	srv3 := kit.NewServer().
		On("GET", idps, kit.OK(`{"data":[],"pagination":{"totalCount":0}}`)).
		On("POST", idps, kit.OK(`{"name":"dr-idp"}`))
	e3, root3 := newEnv(srv3)

	if code := e3.Run(t, root3(), "provider", "create", "--name", "dr-idp", "--issuer-url", "https://idp.example.com"); code != 6 {
		t.Fatalf("no id: exit = %d, want 6", code)
	}
}

func TestProviderCreateUsageMakesNoCall(t *testing.T) {
	for _, args := range [][]string{
		{"provider", "create", "--issuer-url", "https://idp.example.com"},
		{"provider", "create", "-f", "x.json", "--name", "x"},
		{"provider", "create", "--name", "x", "--issuer-url", "http://idp.example.com"},
		{"provider", "create", "--name", "x", "--issuer-url", "https://u:p@idp.example.com"},
		{"provider", "create", "-f", "missing-file.json"},
	} {
		e, root := newEnv(kit.NewServer())
		if code := e.Run(t, root(), args...); code != 2 || len(e.Calls()) != 0 {
			t.Errorf("%v: exit %d calls %v", args, code, e.Calls())
		}
	}

	// -f takes the body; the file's values are what is sent.
	srv := providerCreateServer(`{"data":[],"pagination":{"totalCount":0}}`)
	e, root := newEnv(srv)

	if code := e.Run(t, root(), "provider", "create", "-f", file(t, `{"name":"dr-idp","issuerUrl":"https://idp.example.com"}`)); code != 0 {
		t.Fatalf("-f: exit %d: %s", code, e.Err.String())
	}

	if body, _ := srv.Bodies("POST", idps)[0].(map[string]any); body["issuerUrl"] != "https://idp.example.com" || len(body) != 2 {
		t.Fatalf("POST body = %v", body)
	}
}

// ---- provider get / delete ---------------------------------------------

func TestProviderGet(t *testing.T) {
	e, root := newEnv(kit.NewServer().On("GET", idps+"/i1", kit.OK(idp)))
	if code := e.Run(t, root(), "provider", "get", "i1"); code != 0 || strings.Join(e.Calls(), ",") != "GET "+idps+"/i1" {
		t.Fatalf("exit %d calls %v", code, e.Calls())
	}

	if out := e.JSON(t); out["issuerUrl"] != "https://idp.example.com" {
		t.Fatalf("output = %v", out)
	}

	e2, root2 := newEnv(kit.NewServer())
	if code := e2.Run(t, root2(), "provider", "get", "a/b"); code != 2 || len(e2.Calls()) != 0 {
		t.Fatalf("bad id: exit %d calls %v", code, e2.Calls())
	}

	e3, root3 := newEnv(kit.NewServer().On("GET", idps+"/i2", kit.Status(404, `{"http_status":404,"message":"Agent Identity Provider not found"}`)))
	if code := e3.Run(t, root3(), "provider", "get", "i2"); code != 5 {
		t.Fatalf("unknown: exit %d", code)
	}
}

// A second delete finds nothing: exit 5 and no DELETE (live: GET 404).
func TestProviderDeleteRerunExits5WithoutADelete(t *testing.T) {
	e, root := newEnv(kit.NewServer().On("GET", idps+"/i1", kit.Status(404, `{"http_status":404,"message":"not found"}`)))

	if code := e.Run(t, root(), "provider", "delete", "i1", "--dry-run"); code != 5 || len(e.Mutating()) != 0 {
		t.Fatalf("exit %d calls %v", code, e.Calls())
	}

	e2, root2 := newEnv(kit.NewServer())
	if code := e2.Run(t, root2(), "provider", "delete", "a/b"); code != 2 || len(e2.Calls()) != 0 {
		t.Fatalf("bad id: exit %d calls %v", code, e2.Calls())
	}
}

// ---- am-agent create: taken name, read-back, dry run, server error -------

func TestAMAgentCreateRefusesATakenName(t *testing.T) {
	created := strings.TrimSuffix(agent, "}") + `,"clientSecret":"` + clientSc + `"}`
	srv := kit.NewServer().On("GET", dom+"/agents", kit.OK(agentList(agent))).On("POST", dom+"/agents", kit.OK(created))
	e, root := newEnv(srv)
	out := filepath.Join(t.TempDir(), "agent.secret")

	args := append([]string{"am-agent", "create", "--name", "dr-agent", "--agent-type", "AUTONOMOUS", "--secret-file", out}, am...)
	if code := e.Run(t, root(), args...); code != 6 {
		t.Fatalf("exit = %d, want 6", code)
	}

	if len(e.Mutating()) != 0 || !strings.Contains(e.Err.String(), "am-agent get g1") {
		t.Fatalf("calls %v stderr %s", e.Calls(), e.Err.String())
	}

	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("a refused create left a --secret-file")
	}
}

func TestAMAgentCreateReadBackMismatchExits6(t *testing.T) {
	other := strings.Replace(agent, `"name":"dr-agent"`, `"name":"someone-else"`, 1)
	created := strings.TrimSuffix(agent, "}") + `,"clientSecret":"` + clientSc + `"}`
	srv := kit.NewServer().
		On("GET", dom+"/agents", kit.OK(agentList())).
		On("POST", dom+"/agents", kit.OK(created)).
		On("GET", dom+"/agents/g1", kit.OK(other))
	e, root := newEnv(srv)
	out := filepath.Join(t.TempDir(), "agent.secret")

	args := append([]string{"am-agent", "create", "--name", "dr-agent", "--agent-type", "AUTONOMOUS", "--secret-file", out}, am...)
	if code := e.Run(t, root(), args...); code != 6 {
		t.Fatalf("exit = %d, want 6", code)
	}

	kit.MustNotContain(t, e.Out.String()+e.Err.String(), clientSc)
}

func TestAMAgentCreateDryRunNeedsNoSecretFile(t *testing.T) {
	e, root := newEnv(agentCreateServer())

	args := append([]string{"am-agent", "create", "--name", "dr-agent", "--agent-type", "AUTONOMOUS", "--dry-run"}, am...)
	if code := e.Run(t, root(), args...); code != 0 {
		t.Fatalf("exit = %d: %s", code, e.Err.String())
	}

	if items, _ := e.JSON(t)["items"].([]any); len(items) != 2 || len(e.Mutating()) != 0 {
		t.Fatalf("items %v calls %v", items, e.Calls())
	}
}

func TestAMAgentCreateServerErrorWritesNoFile(t *testing.T) {
	srv := kit.NewServer().
		On("GET", dom+"/agents", kit.OK(agentList())).
		On("POST", dom+"/agents", kit.Status(400, `{"http_status":400,"message":"agentType must not be null"}`))
	e, root := newEnv(srv)
	out := filepath.Join(t.TempDir(), "agent.secret")

	args := append([]string{"am-agent", "create", "--name", "dr-agent", "--agent-type", "AUTONOMOUS", "--secret-file", out}, am...)
	if code := e.Run(t, root(), args...); code != 7 {
		t.Fatalf("exit = %d, want 7", code)
	}

	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("a failed create left a --secret-file")
	}
}

// ---- am-agent delete ----------------------------------------------------

func TestAMAgentDelete(t *testing.T) {
	mk := func(after kit.Reply) *kit.Server {
		return kit.NewServer().On("GET", dom+"/agents/g1", kit.OK(agent), after).On("DELETE", dom+"/agents/g1", kit.OK(""))
	}
	args := append([]string{"am-agent", "delete", "g1"}, am...)

	e, root := newEnv(mk(kit.Status(404, `{"http_status":404,"message":"Agent not found."}`)))
	if code := e.Run(t, root(), args...); code != 2 || len(e.Mutating()) != 0 {
		t.Fatalf("unconfirmed: exit %d calls %v", code, e.Calls())
	}

	e2, root2 := newEnv(mk(kit.Status(404, "{}")))
	tok := e2.ConfirmToken(t, root2, args...)

	e3, root3 := newEnv(mk(kit.Status(404, "{}")))
	if code := e3.Run(t, root3(), append(args, "--confirm", tok)...); code != 0 || e3.Count("DELETE", dom+"/agents/g1") != 1 {
		t.Fatalf("confirmed: exit %d calls %v: %s", code, e3.Calls(), e3.Err.String())
	}

	if out := e3.JSON(t); out["status"] != "deleted" || out["id"] != "g1" {
		t.Fatalf("output = %v", out)
	}

	e4, root4 := newEnv(mk(kit.OK(agent)))
	if code := e4.Run(t, root4(), append(args, "--confirm", tok)...); code != 6 {
		t.Fatalf("still there: exit = %d, want 6", code)
	}

	// The read-back of a deleted agent answered with AM's 403: the list
	// proves it gone.
	srv := mk(kit.Status(403, am403)).On("GET", dom+"/agents", kit.OK(agentList()))
	e5, root5 := newEnv(srv)

	if code := e5.Run(t, root5(), append(args, "--confirm", tok)...); code != 0 {
		t.Fatalf("403 read-back, not listed: exit %d: %s", code, e5.Err.String())
	}

	// A re-run after the delete: exit 5 and no DELETE.
	e6, root6 := newEnv(kit.NewServer().On("GET", dom+"/agents/g1", kit.Status(404, `{"http_status":404,"message":"Agent not found."}`)))
	if code := e6.Run(t, root6(), append(args, "--confirm", tok)...); code != 5 || len(e6.Mutating()) != 0 {
		t.Fatalf("re-run: exit %d calls %v", code, e6.Calls())
	}
}

// Product gap (spikes.md WP1-C7): AIM answers 403 (am_upstream_error) for an agent id the domain
// never held. When the domain's list succeeds without the id, every per-agent
// leaf exits 5 and sends nothing; when the list holds the id, or cannot be
// read, or the 403 is another one, the 403 stands (exit 4).
func TestAMAgentUnknownIDIsNotFound(t *testing.T) {
	jwks := file(t, `{"enabled":false}`)
	change := file(t, `{"description":"d2"}`)
	leaves := map[string][]string{
		"get":            {"am-agent", "get", "g1"},
		"delete":         {"am-agent", "delete", "g1", "--dry-run"},
		"update":         {"am-agent", "update", "g1", "-f", change},
		"set-credential": {"am-agent", "set-credential", "g1", "--kind", "jwks", "-f", jwks},
	}

	cases := []struct {
		name  string
		get   kit.Reply
		list  kit.Reply
		want  int
		lists int
	}{
		{"unknown id", kit.Status(403, am403), kit.OK(agentList()), 5, 1},
		{"listed id", kit.Status(403, am403), kit.OK(agentList(agent)), 4, 1},
		{"list refused", kit.Status(403, am403), kit.Status(403, am403), 4, 1},
		{"other 403", kit.Status(403, `{"message":"access denied"}`), kit.OK(agentList()), 4, 0},
	}

	for leaf, args := range leaves {
		for _, tc := range cases {
			e, root := newEnv(kit.NewServer().On("GET", dom+"/agents/g1", tc.get).On("GET", dom+"/agents", tc.list))

			if code := e.Run(t, root(), append(args, am...)...); code != tc.want {
				t.Errorf("%s / %s: exit %d, want %d: %s", leaf, tc.name, code, tc.want, e.Err.String())
			}

			if len(e.Mutating()) != 0 || e.Count("GET", dom+"/agents") != tc.lists {
				t.Errorf("%s / %s: calls %v", leaf, tc.name, e.Calls())
			}
		}
	}
}

// A description change the server does not apply (the read-back still holds
// the old value) exits 6 after its one PATCH.
func TestAMAgentUpdateReadBackMismatchExits6(t *testing.T) {
	args := append([]string{"am-agent", "update", "g1", "-f", file(t, `{"description":"dr-changed"}`)}, am...)

	e, root := newEnv(kit.NewServer().On("GET", dom+"/agents/g1", kit.OK(agent)).On("PATCH", dom+"/agents/g1", kit.OK(agent)))
	if code := e.Run(t, root(), args...); code != 6 || e.Count("PATCH", dom+"/agents/g1") != 1 {
		t.Fatalf("exit %d calls %v", code, e.Calls())
	}
}

// ---- reads: output formats, paging, errors -----------------------------

type readCase struct {
	args  []string
	route string
	body  string
	ids   string // -o id output
	head  string // first table header
}

func identityReads() map[string]readCase {
	return map[string]readCase{
		"provider get":    {[]string{"provider", "get", "i1"}, idps + "/i1", idp, "i1", ""},
		"provider list":   {[]string{"provider", "list"}, idps, `{"data":[` + idp + `],"pagination":{"page":1,"perPage":10,"totalCount":1}}`, "i1", "ID"},
		"am-agent get":    {append([]string{"am-agent", "get", "g1"}, am...), dom + "/agents/g1", agent, "g1", ""},
		"am-agent list":   {append([]string{"am-agent", "list"}, am...), dom + "/agents", `{"items":[` + agent + `],"page":0,"perPage":10,"total":1}`, "g1", "ID"},
		"idp list":        {append([]string{"idp", "list"}, am...), dom + "/identity-providers", `[{"id":"p1","name":"Default","type":"mongo-am-idp"}]`, "p1", "ID"},
		"cimd status":     {append([]string{"cimd", "status"}, am...), dom + "/cimd-status", `{"enabled":true}`, "", ""},
		"provider am-st":  {[]string{"provider", "am-status"}, idps + "/access-management", `{"connected":true,"issuerUrl":"https://am.example.com","agentCount":0}`, "", ""},
		"trust-domain ls": {append([]string{"trust-domain", "list"}, am...), dom + "/trust-domains", `[` + trustDom + `]`, "t1", "ID"},
	}
}

// Output class (05 §4.2): json and yaml carry equal data, -o id prints only
// the ids, the table has its header.
func TestIdentityReadsOutputFormats(t *testing.T) {
	for name, rc := range identityReads() {
		run := func(format string) string {
			e, root := newEnv(kit.NewServer().On("GET", rc.route, kit.OK(rc.body)))
			e.F.OutputFormat = format

			if code := e.Run(t, root(), rc.args...); code != 0 {
				t.Fatalf("%s -o %s: exit %d: %s", name, format, code, e.Err.String())
			}

			return e.Out.String()
		}

		var fromJSON, fromYAML any
		if err := json.Unmarshal([]byte(run("json")), &fromJSON); err != nil {
			t.Fatalf("%s: json: %v", name, err)
		}

		if err := yaml.Unmarshal([]byte(run("yaml")), &fromYAML); err != nil {
			t.Fatalf("%s: yaml: %v", name, err)
		}

		if !reflect.DeepEqual(norm(fromJSON), norm(fromYAML)) {
			t.Errorf("%s: json and yaml differ:\n%v\n%v", name, fromJSON, fromYAML)
		}

		if rc.ids != "" {
			if got := strings.TrimSpace(run("id")); got != rc.ids {
				t.Errorf("%s: -o id = %q, want %q", name, got, rc.ids)
			}
		}

		if rc.head != "" {
			if got := run("table"); !strings.HasPrefix(got, rc.head) {
				t.Errorf("%s: table = %q", name, got)
			}
		}
	}
}

// Errors class: a server error on the first call keeps its exit code and
// the JSON error envelope, for every read and write leaf of this group.
func TestIdentityLeavesKeepServerErrorCodes(t *testing.T) {
	jwks := file(t, `{"enabled":false}`)
	change := file(t, `{"description":"d2"}`)
	secret := filepath.Join(t.TempDir(), "s")

	leaves := map[string]struct {
		args  []string
		route string
	}{
		"provider list":           {[]string{"provider", "list"}, idps},
		"provider get":            {[]string{"provider", "get", "i1"}, idps + "/i1"},
		"provider create":         {[]string{"provider", "create", "--name", "n", "--issuer-url", "https://idp.example.com"}, idps},
		"provider delete":         {[]string{"provider", "delete", "i1", "--dry-run"}, idps + "/i1"},
		"am-agent list":           {append([]string{"am-agent", "list"}, am...), dom + "/agents"},
		"am-agent get":            {append([]string{"am-agent", "get", "g1"}, am...), dom + "/agents/g1"},
		"am-agent create":         {append([]string{"am-agent", "create", "--name", "n", "--agent-type", "AUTONOMOUS", "--secret-file", secret}, am...), dom + "/agents"},
		"am-agent update":         {append([]string{"am-agent", "update", "g1", "-f", change}, am...), dom + "/agents/g1"},
		"am-agent delete":         {append([]string{"am-agent", "delete", "g1", "--dry-run"}, am...), dom + "/agents/g1"},
		"am-agent set-credential": {append([]string{"am-agent", "set-credential", "g1", "--kind", "jwks", "-f", jwks}, am...), dom + "/agents/g1"},
		"idp list":                {append([]string{"idp", "list"}, am...), dom + "/identity-providers"},
		"cimd status":             {append([]string{"cimd", "status"}, am...), dom + "/cimd-status"},
		"provider am-status":      {[]string{"provider", "am-status"}, idps + "/access-management"},
		"provider update":         {[]string{"provider", "update", "i1", "-f", change}, idps + "/i1"},
		"trust-domain list":       {append([]string{"trust-domain", "list"}, am...), dom + "/trust-domains"},
		"trust-domain create":     {append([]string{"trust-domain", "create", "-f", file(t, trustDomIn)}, am...), dom + "/trust-domains"},
	}

	for name, l := range leaves {
		for status, want := range map[int]int{401: 3, 403: 4, 500: 9} {
			e, root := newEnv(kit.NewServer().On("GET", l.route, kit.Status(status, `{"message":"synthetic"}`)))

			if code := e.Run(t, root(), l.args...); code != want {
				t.Errorf("%s / %d: exit %d, want %d", name, status, code, want)

				continue
			}

			if env := e.ErrorEnvelope(t); env["code"] == nil || len(e.Mutating()) != 0 {
				t.Errorf("%s / %d: envelope %v calls %v", name, status, env, e.Calls())
			}
		}
	}

	// cimd validate: AM's 400 for a document it cannot fetch is exit 7.
	srv := kit.NewServer().On("POST", dom+"/cimd/validate",
		kit.Status(400, `{"code":"cimd_fetch_failed","message":"could not fetch","upstreamStatus":404}`))
	e, root := newEnv(srv)

	if code := e.Run(t, root(), append([]string{"cimd", "validate", "--url", "https://client.example.com/m.json"}, am...)...); code != 7 {
		t.Fatalf("cimd validate 400: exit %d, want 7", code)
	}
}

// FetchAll: --all walks the 0-based AIM identity pages by the server's
// perPage and stops at the total.
func TestAMAgentListAllCrossesPages(t *testing.T) {
	a2 := strings.Replace(agent, `"id":"g1"`, `"id":"g2"`, 1)
	srv := kit.NewServer().On("GET", dom+"/agents",
		kit.OK(`{"items":[`+agent+`],"page":0,"perPage":1,"total":2}`),
		kit.OK(`{"items":[`+a2+`],"page":1,"perPage":1,"total":2}`))
	e, root := newEnv(srv)
	e.F.OutputFormat = "id"

	if code := e.Run(t, root(), append([]string{"am-agent", "list", "--all", "--per-page", "1"}, am...)...); code != 0 {
		t.Fatalf("exit %d: %s", code, e.Err.String())
	}

	if got := strings.Fields(e.Out.String()); strings.Join(got, ",") != "g1,g2" {
		t.Fatalf("ids = %v, calls %v", got, e.Calls())
	}

	if calls := e.Calls(); len(calls) != 2 || !strings.Contains(calls[0], "page=0") || !strings.Contains(calls[1], "page=1") {
		t.Fatalf("calls = %v", calls)
	}

	e2, root2 := newEnv(kit.NewServer())
	if code := e2.Run(t, root2(), append([]string{"am-agent", "list", "--page", "0"}, am...)...); code != 2 || len(e2.Calls()) != 0 {
		t.Fatalf("--page 0: exit %d calls %v", code, e2.Calls())
	}
}

func TestCimdValidateDryRunSendsNothing(t *testing.T) {
	e, root := newEnv(kit.NewServer())

	if code := e.Run(t, root(), append([]string{"cimd", "validate", "--url", "https://client.example.com/m.json", "--dry-run"}, am...)...); code != 0 {
		t.Fatalf("exit %d: %s", code, e.Err.String())
	}

	if items, _ := e.JSON(t)["items"].([]any); len(items) != 1 || len(e.Calls()) != 0 {
		t.Fatalf("items %v calls %v", items, e.Calls())
	}
}

// ---- provider update read-back; trust-domain create re-run ---------------

// A confirmed provider update whose read-back differs exits 6 after its one
// PUT; an unknown provider exits 5 before any PUT.
func TestProviderUpdateReadBackMismatchAndUnknownID(t *testing.T) {
	change := file(t, `{"name":"dr-idp-b"}`)
	srv := kit.NewServer().On("GET", idps+"/i1", kit.OK(idp), kit.OK(idp)).On("PUT", idps+"/i1", kit.OK(idp))
	e, root := newEnv(srv)

	if code := e.Run(t, root(), "provider", "update", "i1", "-f", change); code != 6 || e.Count("PUT", idps+"/i1") != 1 {
		t.Fatalf("read-back mismatch: exit %d calls %v", code, e.Calls())
	}

	e2, root2 := newEnv(kit.NewServer().On("GET", idps+"/i1", kit.Status(404, `{"http_status":404,"message":"Agent Identity Provider not found"}`)))
	if code := e2.Run(t, root2(), "provider", "update", "i1", "-f", change); code != 5 || len(e2.Mutating()) != 0 {
		t.Fatalf("unknown id: exit %d calls %v", code, e2.Calls())
	}

	// A PUT the server refuses (409: the issuer URL is held) keeps exit 6
	// and sends no second request.
	moved := file(t, `{"issuerUrl":"https://taken.example.com"}`)
	mk := func() *kit.Server {
		return kit.NewServer().On("GET", idps+"/i1", kit.OK(idp)).
			On("PUT", idps+"/i1", kit.Status(409, `{"code":"conflict","message":"This issuer URL is already registered"}`))
	}

	e3, root3 := newEnv(mk())
	tok := e3.ConfirmToken(t, root3, "provider", "update", "i1", "-f", moved)

	e4, root4 := newEnv(mk())
	if code := e4.Run(t, root4(), "provider", "update", "i1", "-f", moved, "--confirm", tok); code != 6 || len(e4.Mutating()) != 1 {
		t.Fatalf("server 409: exit %d calls %v", code, e4.Calls())
	}
}

// WP1-R2S4: the provider PUT carries name and issuerUrl only (aim 6.0.0
// AgentIdentityProviderRequest; the server ignores other keys). A change to
// another field exits 2 after the read, before the plan (dry run and with a
// token too), naming the field without its value; a key that keeps its
// current value is allowed and not sent; the server-owned keys of a get
// output (agentCount, createdAt, updatedAt) are ignored, an id of another
// provider exits 2.
func TestProviderUpdateRefusesFieldsThePutDrops(t *testing.T) {
	for name, body := range map[string]string{
		"new key":          `{"description":"synthetic-desc-value"}`,
		"rename + new key": `{"name":"dr-idp-b","description":"synthetic-desc-value"}`,
		"another provider": `{"id":"i2","name":"dr-idp-b"}`,
	} {
		for _, extra := range [][]string{nil, {"--dry-run"}, {"--confirm", "any-token"}} {
			e, root := newEnv(kit.NewServer().On("GET", idps+"/i1", kit.OK(idp)).On("PUT", idps+"/i1", kit.OK(idp)))

			code := e.Run(t, root(), append([]string{"provider", "update", "i1", "-f", file(t, body)}, extra...)...)
			if code != 2 || len(e.Mutating()) != 0 {
				t.Errorf("%s %v: exit %d calls %v", name, extra, code, e.Calls())

				continue
			}

			if msg := e.Err.String(); strings.Contains(msg, "synthetic-desc-value") ||
				(!strings.Contains(msg, "description") && !strings.Contains(msg, "id is not the provider")) {
				t.Errorf("%s %v: message %q", name, extra, msg)
			}
		}
	}

	// The provider's own get output with a new name: one PUT of {name, issuerUrl}.
	edited := strings.Replace(idp, `"dr-idp"`, `"dr-idp-b"`, 1)
	srv := kit.NewServer().On("GET", idps+"/i1", kit.OK(idp), kit.OK(edited)).On("PUT", idps+"/i1", kit.OK(edited))
	e, root := newEnv(srv)

	if code := e.Run(t, root(), "provider", "update", "i1", "-f", file(t, edited)); code != 0 {
		t.Fatalf("round trip: exit %d: %s", code, e.Err.String())
	}

	sent, _ := srv.Bodies("PUT", idps+"/i1")[0].(map[string]any)
	if len(sent) != 2 || sent["name"] != "dr-idp-b" || sent["issuerUrl"] != "https://idp.example.com" {
		t.Fatalf("PUT body %v", sent)
	}

	// Its re-run: the server-owned fields moved (updatedAt, agentCount), the
	// name is held: unchanged, no PUT.
	stale := strings.Replace(edited, `"agentCount":0`, `"agentCount":0,"createdAt":1,"updatedAt":1`, 1)
	moved := strings.Replace(edited, `"agentCount":0`, `"agentCount":2,"createdAt":1,"updatedAt":2`, 1)
	e2, root2 := newEnv(kit.NewServer().On("GET", idps+"/i1", kit.OK(moved)))

	if code := e2.Run(t, root2(), "provider", "update", "i1", "-f", file(t, stale)); code != 0 || len(e2.Mutating()) != 0 {
		t.Fatalf("re-run: exit %d calls %v: %s", code, e2.Calls(), e2.Err.String())
	}

	if out := e2.JSON(t); out["status"] != "unchanged" {
		t.Fatalf("re-run output %v", out)
	}
}

const (
	trustDom   = `{"id":"t1","name":"dr-td","bundleSource":"JWKS_URL","jwksUrl":"https://spire.example.com/keys"}`
	trustDomIn = `{"name":"dr-td","jwksUrl":"https://spire.example.com/keys"}`
)

// A re-run of the same trust-domain create finds the name with the same JWKS
// URL and sends nothing (status exists); its dry run has no item. The name
// with another JWKS URL exits 6 with no POST.
func TestTrustDomainCreateRerunIsExists(t *testing.T) {
	args := append([]string{"trust-domain", "create", "-f", file(t, trustDomIn)}, am...)
	held := kit.OK(`[` + trustDom + `]`)

	e, root := newEnv(kit.NewServer().On("GET", dom+"/trust-domains", held))
	if code := e.Run(t, root(), args...); code != 0 {
		t.Fatalf("exit = %d: %s", code, e.Err.String())
	}

	if out := e.JSON(t); out["status"] != "exists" || out["id"] != "t1" || len(e.Mutating()) != 0 {
		t.Fatalf("output %v calls %v", out, e.Calls())
	}

	e2, root2 := newEnv(kit.NewServer().On("GET", dom+"/trust-domains", held))
	if code := e2.Run(t, root2(), append(args, "--dry-run")...); code != 0 {
		t.Fatalf("dry run exit = %d", code)
	}

	if items, _ := e2.JSON(t)["items"].([]any); len(items) != 0 || len(e2.Mutating()) != 0 {
		t.Fatalf("dry run items %v calls %v", items, e2.Calls())
	}

	other := strings.Replace(trustDom, "spire.example.com", "elsewhere.example.com", 1)
	e3, root3 := newEnv(kit.NewServer().On("GET", dom+"/trust-domains", kit.OK(`[`+other+`]`)))

	if code := e3.Run(t, root3(), args...); code != 6 || len(e3.Mutating()) != 0 {
		t.Fatalf("another JWKS URL: exit %d calls %v", code, e3.Calls())
	}
}

// The created trust domain must read back with its JWKS URL (exit 6
// otherwise); the server's 400 is exit 7; the dry run sends nothing.
func TestTrustDomainCreateReadBackAndServerErrors(t *testing.T) {
	args := append([]string{"trust-domain", "create", "-f", file(t, trustDomIn)}, am...)
	other := strings.Replace(trustDom, "spire.example.com", "elsewhere.example.com", 1)

	srv := kit.NewServer().
		On("GET", dom+"/trust-domains", kit.OK(`[]`), kit.OK(`[`+other+`]`)).
		On("POST", dom+"/trust-domains", kit.OK(trustDom))
	eTok, rootTok := newEnv(kit.NewServer().On("GET", dom+"/trust-domains", kit.OK(`[]`)))
	tok := eTok.ConfirmToken(t, rootTok, args...)
	confirmed := append(append([]string{}, args...), "--confirm", tok)

	e, root := newEnv(srv)

	if code := e.Run(t, root(), confirmed...); code != 6 || e.Count("POST", dom+"/trust-domains") != 1 {
		t.Fatalf("read-back mismatch: exit %d calls %v", code, e.Calls())
	}

	srv2 := kit.NewServer().
		On("GET", dom+"/trust-domains", kit.OK(`[]`)).
		On("POST", dom+"/trust-domains", kit.Status(400, `{"http_status":400,"message":"must not be blank"}`))
	e2, root2 := newEnv(srv2)

	if code := e2.Run(t, root2(), confirmed...); code != 7 {
		t.Fatalf("server 400: exit %d, want 7", code)
	}

	e3, root3 := newEnv(kit.NewServer().On("GET", dom+"/trust-domains", kit.OK(`[]`)))
	if code := e3.Run(t, root3(), append(args, "--dry-run")...); code != 0 || len(e3.Mutating()) != 0 {
		t.Fatalf("dry run: exit %d calls %v", code, e3.Calls())
	}

	if items, _ := e3.JSON(t)["items"].([]any); len(items) != 2 {
		t.Fatalf("dry run items %v", items)
	}
}

// WP1-R2S3: a provider that agents still use exits 6 before any DELETE (dry
// run too) with the unlink hint; the server would answer 409. A count of 0
// or a missing count does not refuse, and a 409 from the server (an agent
// linked between the read and the DELETE) still exits 6.
func TestProviderDeleteRefusesAProviderInUse(t *testing.T) {
	used := strings.Replace(idp, `"agentCount":0`, `"agentCount":2`, 1)

	for _, extra := range [][]string{nil, {"--dry-run"}, {"--confirm", "dr-made-up-token"}} {
		e, root := newEnv(kit.NewServer().On("GET", idps+"/i1", kit.OK(used)).On("DELETE", idps+"/i1", kit.OK("")))

		if code := e.Run(t, root(), append([]string{"provider", "delete", "i1"}, extra...)...); code != 6 || len(e.Mutating()) != 0 {
			t.Fatalf("%v: exit %d calls %v", extra, code, e.Calls())
		}

		if msg := e.Err.String(); !strings.Contains(msg, "2 agent(s)") || !strings.Contains(msg, "agent identity unlink") {
			t.Fatalf("%v: the refusal does not name the count and the unlink: %s", extra, msg)
		}
	}

	for _, body := range []string{idp, `{"id":"i1","name":"dr-idp","issuerUrl":"https://idp.example.com"}`} {
		e, root := newEnv(kit.NewServer().On("GET", idps+"/i1", kit.OK(body)))
		if code := e.Run(t, root(), "provider", "delete", "i1", "--dry-run"); code != 0 {
			t.Fatalf("%s: dry run exit %d: %s", body, code, e.Err.String())
		}
	}

	srv := func() *kit.Server {
		return kit.NewServer().On("GET", idps+"/i1", kit.OK(idp)).
			On("DELETE", idps+"/i1", kit.Status(409, `{"http_status":409,"message":"\"dr-idp\" is the identity provider of 1 agent: delete their identities before deleting it"}`))
	}

	e, root := newEnv(srv())
	tok := e.ConfirmToken(t, root, "provider", "delete", "i1")

	e2, root2 := newEnv(srv())
	if code := e2.Run(t, root2(), "provider", "delete", "i1", "--confirm", tok); code != 6 || e2.Count("DELETE", idps+"/i1") != 1 {
		t.Fatalf("server 409: exit %d calls %v", code, e2.Calls())
	}
}

// WP1-R2S4: AIM answers an AM domain id it does not hold with 404 "Domain
// not found." (live 4.14.3): the domain-scoped leaves of this session exit 5
// with the envelope and nothing is written (trust-domain create reads the
// list first, so no POST either).
func TestDomainScopedLeavesUnknownDomainExits5(t *testing.T) {
	notFound := kit.Status(404, `{"message":"Domain not found.","http_status":404}`)

	for name, l := range map[string]struct {
		args  []string
		route string
	}{
		"idp list":            {append([]string{"idp", "list"}, am...), dom + "/identity-providers"},
		"trust-domain list":   {append([]string{"trust-domain", "list"}, am...), dom + "/trust-domains"},
		"trust-domain create": {append([]string{"trust-domain", "create", "-f", file(t, trustDomIn)}, am...), dom + "/trust-domains"},
	} {
		e, root := newEnv(kit.NewServer().On("GET", l.route, notFound))

		if code := e.Run(t, root(), l.args...); code != 5 || len(e.Mutating()) != 0 {
			t.Errorf("%s: exit %d calls %v", name, code, e.Calls())

			continue
		}

		if env := e.ErrorEnvelope(t); env["code"] != "NOT_FOUND" {
			t.Errorf("%s: envelope %v", name, env)
		}
	}
}
