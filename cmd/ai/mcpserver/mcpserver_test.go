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

package mcpserver

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
	"gravitee.io/gctl/internal/testutil/mcpfake"
)

const aimP = mcpclitest.AIM

const canary = "CANARY-UPSTREAM-server-0001"

func server(id string) string {
	b, _ := json.Marshal(map[string]any{"id": id, "entityId": "mcp-server.weather", "sourceId": "src1", "sourceKind": "mcp.server",
		"definition": map[string]any{"serverInfo": map[string]any{"name": "weather", "version": "1"}, "protocolVersion": "2025-11-25"},
		"extensions": map[string]any{"endpoint": "https://mcp.example.com/mcp", "transport": "http", "authHeaderName": "Authorization", "authHeaderValue": canary}})

	return string(b)
}

// serverIn is server(id) with another name and catalog source (the
// read-back fixtures of create and import).
func serverIn(id, name, source string) string {
	var m map[string]any
	_ = json.Unmarshal([]byte(server(id)), &m)
	m["sourceId"] = source

	def, _ := m["definition"].(map[string]any)
	info, _ := def["serverInfo"].(map[string]any)
	info["name"] = name

	b, _ := json.Marshal(m)

	return string(b)
}

func page(items ...string) string {
	return `{"data":[` + strings.Join(items, ",") + `],"pagination":{"page":1,"perPage":10,"totalCount":` + itoa(len(items)) + `}}`
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func writeFile(t *testing.T, name, content string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

func TestListPageBaseAndOutputs(t *testing.T) {
	s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers", page(server("s1"), server("s2")))

	for _, format := range []string{"json", "yaml", "table", "id"} {
		e := s.Factory(format)
		if err := e.Run(NewMCPServerCmd, "list", "--page", "1"); err != nil {
			t.Fatal(err)
		}

		if strings.Contains(e.Out.String(), canary) {
			t.Fatalf("%s output leaks the stored header credential", format)
		}

		if format == "id" && e.Out.String() != "s1\ns2\n" {
			t.Fatalf("-o id = %q", e.Out.String())
		}
	}

	if c := s.Calls()[0]; c != "GET "+aimP+"/catalog/mcp-servers?page=1&perPage=10" {
		t.Fatalf("first call = %s (AIM pages are 1-based)", c)
	}

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, "list", "--page", "0")); code != 2 {
		t.Fatalf("--page 0 exit = %d", code)
	}
}

func TestChildListsAndGetsAreRedacted(t *testing.T) {
	child := `{"id":"c1","parentId":"s1","definition":{"name":"echo","description":"Echo"},"metadata":{"token":"` + canary + `"}}`
	s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", server("s1")).
		On("GET", aimP+"/catalog/mcp-servers/s1/(tools|prompts|resources)", page(child)).
		On("GET", aimP+"/catalog/mcp-servers/s1/(tools|prompts|resources)/c1", child)

	for _, args := range [][]string{{"tools", "s1"}, {"prompts", "s1"}, {"resources", "s1", "--all"}, {"tool", "get", "s1", "c1"}, {"prompt", "get", "s1", "c1"}, {"resource", "get", "s1", "c1"}} {
		e := s.Factory("json")
		if err := e.Run(NewMCPServerCmd, args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}

		if strings.Contains(e.Out.String(), canary) || !strings.Contains(e.Out.String(), "echo") {
			t.Fatalf("%v output = %s", args, e.Out.String())
		}
	}
}

func TestGetAndExportAreRedacted(t *testing.T) {
	s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", server("s1")).
		On("GET", aimP+"/catalog/mcp-servers/s1/_export", `{"kind":"mcp-server","extensions":{"authHeaderValue":"`+canary+`"},"tools":[]}`)

	for _, args := range [][]string{{"get", "s1"}, {"export", "s1"}} {
		for _, format := range []string{"json", "table"} {
			e := s.Factory(format)
			if err := e.Run(NewMCPServerCmd, args...); err != nil {
				t.Fatal(err)
			}

			if strings.Contains(e.Out.String(), canary) {
				t.Fatalf("%v %s leaks", args, format)
			}
		}
	}
}

func TestCreateSendsTheRequestAndReadsBack(t *testing.T) {
	s := lists(mcpclitest.New()).
		On("POST", aimP+"/catalog/mcp-servers", `{"id":"s9"}`).
		On("GET", aimP+"/catalog/mcp-servers/s9", server("s9"))
	e := s.Factory("json")

	if err := e.Run(NewMCPServerCmd, "create", "--name", "weather", "--source", "src1", "--url", "https://mcp.example.com/mcp"); err != nil {
		t.Fatal(err)
	}

	b := s.Body(t, "POST", aimP+"/catalog/mcp-servers")
	ext, _ := b["extensions"].(map[string]any)

	if b["sourceId"] != "src1" || ext["transport"] != "http" {
		t.Fatalf("body = %v", b)
	}

	if a := mcpclitest.Action(t, e); a["id"] != "s9" || a["name"] != "weather" {
		t.Fatalf("action = %v", a)
	}

	for _, args := range [][]string{{"create", "--name", "x"}, {"create", "--name", "x", "--source", "s", "--url", "u", "--transport", "stdio"}} {
		s := mcpclitest.New()
		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, args...)); code != 2 || len(s.Calls()) != 0 {
			t.Fatalf("%v exit = %d", args, code)
		}
	}
}

// lists serves empty catalog source and server lists (the name checks).
func lists(s *mcpclitest.Server) *mcpclitest.Server {
	return s.On("GET", aimP+"/catalog/sources", page()).On("GET", aimP+"/catalog/mcp-servers", page())
}

func importServer() *mcpclitest.Server {
	return lists(mcpclitest.New()).
		On("POST", aimP+"/catalog/sources", `{"id":"src9"}`).
		On("POST", aimP+"/catalog/sources/src9/imports/mcp-server", `{"server":{"id":"s9"},"toolCount":2,"promptCount":1,"resourceCount":0}`).
		On("GET", aimP+"/catalog/mcp-servers/s9", serverIn("s9", "weather", "src9"))
}

// WP9-R1-09: local discovery refuses a link-local or metadata address as a
// usage error before any call, unless --allow-link-local.
func TestImportDiscoverLocallyRefusesMetadataHosts(t *testing.T) {
	for _, u := range []string{"https://169.254.169.254/mcp", "https://metadata.google.internal/mcp", "https://[fe80::1]/mcp"} {
		s := importServer()
		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, "import", "--url", u, "--discover-locally", "--dry-run")); code != 2 || len(s.Calls()) != 0 {
			t.Fatalf("%s: exit %d, calls %v", u, code, s.Calls())
		}
	}

	s := importServer()
	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, "import", "--url", "https://169.254.169.254/mcp", "--discover-locally",
		"--allow-link-local", "--dry-run")); code != 0 {
		t.Fatalf("--allow-link-local dry run: exit %d", code)
	}
}

// M3b.1 unit form: local discovery sends no Gravitee credential to the
// upstream, the import carries the discovered result, and the control plane
// is never asked to discover.
func TestImportDiscoverLocallyNeverSendsTheGraviteeToken(t *testing.T) {
	up := mcpfake.New(mcpfake.Options{Name: "fake", Tools: 2, Prompts: 1})
	defer up.Close()

	s := importServer()
	e := s.Factory("json")
	e.F.Resolved.Token = "gravitee-bearer-must-not-travel"

	if err := e.Run(NewMCPServerCmd, "import", "--url", up.URL+"/mcp", "--discover-locally", "--name", "weather"); err != nil {
		t.Fatal(err)
	}

	if got := up.AuthorizationHeaders(); len(got) != 0 {
		t.Fatalf("the upstream received %d Authorization header(s)", len(got))
	}

	mcpclitest.WantCalls(t, s, "GET "+aimP+"/catalog/sources?page=1&perPage=100", "POST "+aimP+"/catalog/sources",
		"POST "+aimP+"/catalog/sources/src9/imports/mcp-server", "GET "+aimP+"/catalog/mcp-servers/s9")

	body := s.Body(t, "POST", aimP+"/catalog/sources/src9/imports/mcp-server")
	dr, _ := body["discoverResult"].(map[string]any)

	if mcpclitest.Len(dr["tools"]) != 2 || mcpclitest.Len(dr["prompts"]) != 1 || body["name"] != "weather" {
		t.Fatalf("import body = %v", body)
	}

	if a := mcpclitest.Action(t, e); a["toolCount"] != float64(2) || a["discovery"] != "locally" {
		t.Fatalf("action = %v", a)
	}
}

func TestImportUpstreamHeaderComesFromStdinAndIsScrubbed(t *testing.T) {
	up := mcpfake.New(mcpfake.Options{Tools: 1, RequireHeader: "X-Api-Key", RequireValue: "upstream-key-0123456789"})
	defer up.Close()
	t.Cleanup(aicmd.ResetSecrets)

	s := importServer()
	e := s.Factory("json")
	e.In.WriteString("upstream-key-0123456789\n")

	if err := e.Run(NewMCPServerCmd, "import", "--url", up.URL, "--discover-locally", "--auth-header-name", "X-Api-Key", "--auth-header-stdin"); err != nil {
		t.Fatal(err)
	}

	if b := s.Body(t, "POST", aimP+"/catalog/sources/src9/imports/mcp-server"); b["authHeaderValue"] != "upstream-key-0123456789" {
		t.Fatal("the upstream header was not sent to the import")
	}

	if aicmd.ScrubString("upstream-key-0123456789") == "upstream-key-0123456789" {
		t.Fatal("the stdin secret was not registered with the scrubber")
	}
}

func TestImportServerSideDiscoveryAndFailedImportCleansTheSource(t *testing.T) {
	s := lists(mcpclitest.New()).
		On("POST", aimP+"/catalog/sources/_discover", `{"serverInfo":{"name":"weather"},"tools":[{"name":"a"}],"prompts":[],"resources":[]}`).
		On("POST", aimP+"/catalog/sources", `{"id":"src9"}`).
		On("POST", aimP+"/catalog/sources/src9/imports/mcp-server", "!400").
		On("DELETE", aimP+"/catalog/sources/src9", ``)

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, "import", "--url", "https://mcp.example.com/mcp")); code != 7 {
		t.Fatalf("exit = %d, want 7", code)
	}

	if m := s.Mutating(); m[len(m)-1] != "DELETE "+aimP+"/catalog/sources/src9" {
		t.Fatalf("the new source was not removed: %v", m)
	}
}

func TestImportRefusals(t *testing.T) {
	for _, args := range [][]string{
		{"import"},
		{"import", "--url", "http://mcp.example.com/mcp", "--discover-locally"},
		{"import", "--url", "https://mcp.example.com/mcp", "--discover-locally", "--transport", "sse"},
	} {
		s := mcpclitest.New()
		code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, args...))

		if code == 0 || len(s.Calls()) != 0 {
			t.Fatalf("%v: exit = %d, calls %v", args, code, s.Calls())
		}
	}
}

func TestDeletePlansTheCascadeAndNeedsAToken(t *testing.T) {
	s := mcpclitest.New().
		On("GET", aimP+"/catalog/mcp-servers/s1", server("s1")).
		On("GET", aimP+"/catalog/mcp-servers/s1/tools", page(`{"id":"t1"}`, `{"id":"t2"}`)).
		On("GET", aimP+"/catalog/mcp-servers/s1/(prompts|resources)", page()).
		On("DELETE", aimP+"/catalog/mcp-servers/s1", ``)

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, "delete", "s1")); code != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("exit = %d", code)
	}

	plan := mcpclitest.Plan(t, s, NewMCPServerCmd, "delete", "s1")
	if !strings.Contains(strings.Join(plan.Notes, " "), "2 tool(s)") {
		t.Fatalf("notes = %v", plan.Notes)
	}

	s.On("GET", aimP+"/catalog/mcp-servers/s1", server("s1"), "!404")

	e := s.Factory("json")
	if err := e.Run(NewMCPServerCmd, "delete", "s1", "--confirm", plan.ConfirmToken); err != nil {
		t.Fatal(err)
	}

	if a := mcpclitest.Action(t, e); a["status"] != "deleted" {
		t.Fatalf("action = %v", a)
	}
}

func TestDeleteInUseIsExit6(t *testing.T) {
	s := mcpclitest.New().
		On("GET", aimP+"/catalog/mcp-servers/s1", server("s1")).
		On("GET", aimP+"/catalog/mcp-servers/s1/(tools|prompts|resources)", page()).
		On("DELETE", aimP+"/catalog/mcp-servers/s1", "!409")
	token := mcpclitest.Token(t, s, NewMCPServerCmd, "delete", "s1")

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, "delete", "s1", "--confirm", token)); code != 6 {
		t.Fatalf("exit = %d, want 6", code)
	}
}

func TestUpdateMergesRefusesMaskedSecretsAndSkipsNoOps(t *testing.T) {
	plain := `{"id":"s1","sourceId":"src1","entityId":"e","definition":{"serverInfo":{"name":"weather","version":"1"}},"extensions":{"endpoint":"https://a.example.com","transport":"http"}}`
	patch := writeFile(t, "p.json", `{"extensions":{"endpoint":"https://b.example.com"}}`)
	same := writeFile(t, "s.json", `{"extensions":{"endpoint":"https://a.example.com"}}`)

	s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", plain, plain, strings.Replace(plain, "a.example", "b.example", 1)).
		On("PUT", aimP+"/catalog/mcp-servers/s1", `{}`)
	e := s.Factory("json")

	// A new endpoint repoints the server: dangerous (review SEC-WP3-07).
	plan := mcpclitest.Plan(t, s, NewMCPServerCmd, "update", "s1", "-f", patch)
	if plan.Tier != "dangerous" || !strings.Contains(strings.Join(plan.Notes, " "), "upstream endpoint: https://a.example.com -> https://b.example.com") {
		t.Fatalf("plan = %+v", plan)
	}

	if err := e.Run(NewMCPServerCmd, "update", "s1", "-f", patch, "--confirm", plan.ConfirmToken); err != nil {
		t.Fatal(err)
	}

	b := s.Body(t, "PUT", aimP+"/catalog/mcp-servers/s1")
	ext, _ := b["extensions"].(map[string]any)

	if ext["endpoint"] != "https://b.example.com" || ext["transport"] != "http" || b["sourceId"] != "src1" {
		t.Fatalf("merged body = %v", b)
	}

	s2 := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", plain)
	e2 := s2.Factory("json")

	if err := e2.Run(NewMCPServerCmd, "update", "s1", "-f", same); err != nil || len(s2.Mutating()) != 0 || mcpclitest.Action(t, e2)["status"] != "unchanged" {
		t.Fatalf("no-op update: err %v, mutating %v", err, s2.Mutating())
	}

	s3 := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", server("s1"))
	if code := mcpclitest.Code(s3.Factory("json").Run(NewMCPServerCmd, "update", "s1", "-f", patch)); code != 2 || len(s3.Mutating()) != 0 {
		t.Fatalf("masked stored credential: exit = %d", code)
	}
}

func TestResyncAndTestConnection(t *testing.T) {
	s := mcpclitest.New().
		On("GET", aimP+"/catalog/mcp-servers", page(server("s2"), server("s1"))).
		On("GET", aimP+"/catalog/mcp-servers/s1", server("s1")).
		On("POST", aimP+"/catalog/sources/src1/imports/mcp-server/resync", `{"toolCount":3,"promptCount":0,"resourceCount":0}`).
		On("POST", aimP+"/catalog/sources/src1/imports/mcp-server/_test-connection", `{"tools":[{"name":"a"}],"prompts":[],"resources":[]}`)
	e := s.Factory("json")

	// resync is dangerous (spike WP3-COMPL-11): a token, then a read-back of
	// the tool count.
	s.On("GET", aimP+"/catalog/mcp-servers/s1/(tools|prompts|resources)", page(), page(), page(), page(), page(), page(), page(`{"id":"a"}`, `{"id":"b"}`, `{"id":"c"}`))
	token := mcpclitest.Token(t, s, NewMCPServerCmd, "resync", "s1")

	if err := e.Run(NewMCPServerCmd, "resync", "s1", "--confirm", token); err != nil || mcpclitest.Action(t, e)["toolCount"] != float64(3) {
		t.Fatalf("resync: %v %s", err, e.Out.String())
	}

	e = s.Factory("json")
	if err := e.Run(NewMCPServerCmd, "test-connection", "--source", "src1"); err != nil || mcpclitest.Action(t, e)["tools"] != float64(1) {
		t.Fatalf("test-connection: %v %s", err, e.Out.String())
	}
}

// testConnServer serves one imported server whose extensions are ext.
func testConnServer(ext map[string]any) *mcpclitest.Server {
	b, _ := json.Marshal(map[string]any{"id": "s1", "sourceId": "src1", "sourceKind": "mcp.server",
		"definition": map[string]any{"serverInfo": map[string]any{"name": "weather", "version": "1"}}, "extensions": ext})

	return mcpclitest.New().
		On("GET", aimP+"/catalog/mcp-servers", page(string(b))).
		On("GET", aimP+"/catalog/mcp-servers/s1", string(b)).
		On("POST", aimP+"/catalog/sources/src1/imports/mcp-server/_test-connection", `{"tools":[],"prompts":[],"resources":[]}`)
}

// TestTestConnectionReusesTheStoredCredential (spike 9013794b): an empty
// body tests without any credential, so the stored one is reused by naming
// its header (or OAuth client) with an empty secret. gctl never sends a
// secret it did not read from stdin.
func TestTestConnectionReusesTheStoredCredential(t *testing.T) {
	cases := map[string]struct {
		ext  map[string]any
		want map[string]any
		note string
	}{
		"stored header": {map[string]any{"endpoint": "https://mcp.example.com/mcp", "authHeaderName": "X-Api-Key", "discoverySecretStored": true},
			map[string]any{"authHeaderName": "X-Api-Key"}, "stored header credential (X-Api-Key)"},
		"stored header with a type": {map[string]any{"endpoint": "https://mcp.example.com/mcp", "authType": "static-credential", "authHeaderName": "Authorization"},
			map[string]any{"authType": "static-credential", "authHeaderName": "Authorization"}, "stored header credential (Authorization)"},
		"stored oauth client": {map[string]any{"endpoint": "https://mcp.example.com/mcp", "oauthClientId": "c1", "oauthTokenUrl": "https://idp.example.com/token", "oauthScope": "read"},
			map[string]any{"oauthClientId": "c1", "oauthTokenUrl": "https://idp.example.com/token", "oauthScope": "read"}, "stored OAuth client (c1)"},
		"nothing stored": {map[string]any{"endpoint": "https://mcp.example.com/mcp"}, map[string]any{}, "none stored"},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := testConnServer(tc.ext)

			plan := mcpclitest.Plan(t, s, NewMCPServerCmd, "test-connection", "--server", "s1")
			if !strings.Contains(strings.Join(plan.Notes, " "), tc.note) || len(s.Mutating()) != 0 {
				t.Fatalf("plan notes %v, mutating %v", plan.Notes, s.Mutating())
			}

			e := s.Factory("json")
			if err := e.Run(NewMCPServerCmd, "test-connection", "--server", "s1"); err != nil || mcpclitest.Action(t, e)["status"] != "reachable" {
				t.Fatalf("run: %v %s", err, e.Out.String())
			}

			got := s.Body(t, "POST", aimP+"/catalog/sources/src1/imports/mcp-server/_test-connection")
			if fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Fatalf("body %v, want %v", got, tc.want)
			}
		})
	}
}

func TestTestConnectionNewHeaderFromStdinUsesTheStoredHeaderName(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	s := testConnServer(map[string]any{"endpoint": "https://mcp.example.com/mcp", "authHeaderName": "X-Api-Key"})
	e := s.Factory("json")
	e.In.WriteString("new-upstream-key-0123456789\n")

	if err := e.Run(NewMCPServerCmd, "test-connection", "--source", "src1", "--auth-header-stdin"); err != nil {
		t.Fatal(err)
	}

	b := s.Body(t, "POST", aimP+"/catalog/sources/src1/imports/mcp-server/_test-connection")
	if b["authHeaderName"] != "X-Api-Key" || b["authHeaderValue"] != "new-upstream-key-0123456789" || strings.Contains(e.Out.String(), "new-upstream-key") {
		t.Fatalf("body names %v, output %s", b["authHeaderName"], e.Out.String())
	}

	e = s.Factory("json")
	e.In.WriteString("new-upstream-key-0123456789\n")

	if err := e.Run(NewMCPServerCmd, "test-connection", "--source", "src1", "--auth-header-stdin", "--auth-header-name", "Authorization"); err != nil {
		t.Fatal(err)
	}

	if b = s.Body(t, "POST", aimP+"/catalog/sources/src1/imports/mcp-server/_test-connection"); b["authHeaderName"] != "Authorization" {
		t.Fatalf("an explicit --auth-header-name was not kept: %v", b["authHeaderName"])
	}
}

func TestTestConnectionRefusals(t *testing.T) {
	s := testConnServer(map[string]any{"endpoint": "https://mcp.example.com/mcp"})

	cases := map[string]struct {
		args []string
		code int
	}{
		"no target":               {[]string{"test-connection"}, 2},
		"server and other source": {[]string{"test-connection", "--server", "s1", "--source", "src9"}, 2},
		"source without a server": {[]string{"test-connection", "--source", "src9"}, 5},
	}

	for name, tc := range cases {
		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, tc.args...)); code != tc.code || len(s.Mutating()) != 0 {
			t.Errorf("%s: exit %d (want %d), mutating %v", name, code, tc.code, s.Mutating())
		}
	}
}

func TestImportEntryParsesThenImportsAndRefusesMasks(t *testing.T) {
	entry := writeFile(t, "e.json", `{"kind":"mcp-server","version":1,"definition":{"serverInfo":{"name":"w","version":"1"}},
		"extensions":{"endpoint":"https://a.example.com","transport":"http"},"tools":[{"name":"a","inputSchema":{"type":"object"}}]}`)
	s := mcpclitest.New().
		On("GET", aimP+"/catalog/mcp-servers", page(server("s1"))).
		On("GET", aimP+"/catalog/mcp-servers/s5/_export", `{"tools":[{"name":"a"}]}`).
		On("POST", aimP+"/catalog/mcp-servers/_parse", `{"warnings":[{"code":"x"}]}`).
		On("POST", aimP+"/catalog/mcp-servers/_import", `{"server":{"id":"s5"},"created":true,"toolCount":1}`).
		On("GET", aimP+"/catalog/mcp-servers/s5", server("s5"))

	plan := mcpclitest.Plan(t, s, NewMCPServerCmd, "import-entry", "-f", entry)
	if !strings.Contains(strings.Join(plan.Notes, " "), "1 warning(s)") || len(s.Mutating()) != 1 {
		t.Fatalf("dry run: notes %v, calls %v", plan.Notes, s.Calls())
	}

	if tools, _ := s.Body(t, "POST", aimP+"/catalog/mcp-servers/_parse")["tools"].(map[string]any); mcpclitest.Len(tools["tools"]) != 1 {
		t.Fatal("the _parse body does not wrap the tools list")
	}

	e := s.Factory("json")
	if err := e.Run(NewMCPServerCmd, "import-entry", "-f", entry); err != nil || mcpclitest.Action(t, e)["status"] != "imported" {
		t.Fatalf("import: %v %s", err, e.Out.String())
	}

	masked := writeFile(t, "m.json", `{"extensions":{"authHeaderValue":"********"}}`)
	s2 := mcpclitest.New()

	if code := mcpclitest.Code(s2.Factory("json").Run(NewMCPServerCmd, "import-entry", "-f", masked)); code != 2 || len(s2.Calls()) != 0 {
		t.Fatalf("masked entry exit = %d", code)
	}
}

func TestChildAddUpdateDelete(t *testing.T) {
	tool := `{"id":"c1","sourceId":"src1","parentId":"s1","entityId":"mcp-tool.w.echo","definition":{"name":"echo","description":"Echo","inputSchema":{"type":"object"}}}`
	upd := strings.Replace(tool, `"Echo"`, `"Echo 2"`, 1)
	s := mcpclitest.New().
		On("GET", aimP+"/catalog/mcp-servers/s1", server("s1")).
		On("GET", aimP+"/catalog/mcp-servers/s1/(tools|resources)", page()).
		On("POST", aimP+"/catalog/mcp-servers/s1/tools", `{"id":"c1"}`).
		On("GET", aimP+"/catalog/mcp-servers/s1/tools/c1", tool).
		On("PUT", aimP+"/catalog/mcp-servers/s1/tools/c1", `{}`).
		On("DELETE", aimP+"/catalog/mcp-servers/s1/tools/c1", ``)
	def := writeFile(t, "t.json", `{"name":"echo","inputSchema":{"type":"object"}}`)

	e := s.Factory("json")
	if err := e.Run(NewMCPServerCmd, "tool", "add", "s1", "-f", def); err != nil {
		t.Fatal(err)
	}

	if b := s.Body(t, "POST", aimP+"/catalog/mcp-servers/s1/tools"); b["sourceId"] != "src1" || b["parentId"] != "s1" {
		t.Fatalf("add body = %v", b)
	}

	same := writeFile(t, "same.json", `{"description":"Echo"}`)
	e = s.Factory("json")

	if err := e.Run(NewMCPServerCmd, "tool", "update", "s1", "c1", "-f", same); err != nil || mcpclitest.Action(t, e)["status"] != "unchanged" {
		t.Fatalf("no-op update: %v %s", err, e.Out.String())
	}

	patch := writeFile(t, "p.json", `{"description":"Echo 2"}`)
	s.On("GET", aimP+"/catalog/mcp-servers/s1/tools/c1", tool, upd)

	if err := s.Factory("json").Run(NewMCPServerCmd, "tool", "update", "s1", "c1", "-f", patch); err != nil {
		t.Fatal(err)
	}

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, "tool", "delete", "s1", "c1")); code != 2 {
		t.Fatalf("delete without a token exit = %d", code)
	}

	s.On("GET", aimP+"/catalog/mcp-servers/s1/tools/c1", tool)
	token := mcpclitest.Token(t, s, NewMCPServerCmd, "tool", "delete", "s1", "c1")
	s.On("GET", aimP+"/catalog/mcp-servers/s1/tools/c1", tool, "!404")

	if err := s.Factory("json").Run(NewMCPServerCmd, "tool", "delete", "s1", "c1", "--confirm", token); err != nil {
		t.Fatal(err)
	}

	noName := writeFile(t, "n.json", `{"description":"x"}`)
	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, "resource", "add", "s1", "-f", noName)); code != 2 {
		t.Fatalf("resource without uri exit = %d", code)
	}
}

func TestImportFromAPIs(t *testing.T) {
	s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", server("s1")).
		On("POST", aimP+"/catalog/mcp-servers/s1/tools/_importFromApis", `{"data":[{"id":"t1","sourceId":"as1"},{"id":"t2","sourceId":"as1"}]}`).
		On("GET", aimP+"/catalog/items/(t1|t2)", `{"id":"t"}`)
	f := writeFile(t, "t.json", `{"sources":[{"apiId":"a","apiName":"A"}],"tools":[{"apiId":"a"},{"apiId":"a"}]}`)
	e := s.Factory("json")

	if err := e.Run(NewMCPServerCmd, "tool", "import-from-apis", "s1", "-f", f); err != nil || mcpclitest.Action(t, e)["tools"] != float64(2) {
		t.Fatalf("%v %s", err, e.Out.String())
	}

	empty := writeFile(t, "e.json", `{"tools":[]}`)
	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, "tool", "import-from-apis", "s1", "-f", empty)); code != 2 {
		t.Fatalf("empty exit = %d", code)
	}
}
