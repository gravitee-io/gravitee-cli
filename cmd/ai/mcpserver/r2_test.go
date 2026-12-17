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
	"strings"
	"testing"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
	"gravitee.io/gctl/internal/testutil/mcpfake"
)

// Completion r2s1 (spike WP3-R2-2): import --endpoint (R2-C18), the
// --discover-locally hint, OAuth discovery clients, and the API tool hint of
// an empty tool list (R2-C10).

// storedServer is server s9 as stored with these extensions.
func storedServer(ext map[string]any) string {
	ext["transport"] = "http"
	b, _ := json.Marshal(map[string]any{"id": "s9", "entityId": "mcp-server.weather", "sourceId": "src9", "sourceKind": "mcp.server",
		"definition": map[string]any{"serverInfo": map[string]any{"name": "weather"}}, "extensions": ext})

	return string(b)
}

func TestImportStoresEndpointApartFromTheDiscoveryURL(t *testing.T) {
	up := mcpfake.New(mcpfake.Options{Name: "weather", Tools: 1})
	defer up.Close()

	const stored = "http://host.docker.internal:9000/mcp"

	s := importServer().On("GET", aimP+"/catalog/mcp-servers/s9", storedServer(map[string]any{"endpoint": stored}))
	e := s.Factory("json")

	args := []string{"import", "--url", up.URL + "/mcp", "--discover-locally", "--endpoint", stored}
	if err := e.Run(NewMCPServerCmd, args...); err != nil {
		t.Fatal(err)
	}

	if b := s.Body(t, "POST", aimP+"/catalog/sources/src9/imports/mcp-server"); b["endpoint"] != stored {
		t.Fatalf("import body endpoint = %v", b["endpoint"])
	}

	if len(up.Methods()) == 0 {
		t.Fatal("discovery did not use --url")
	}

	plan := mcpclitest.Plan(t, s, NewMCPServerCmd, args...)
	if notes := strings.Join(plan.Notes, "\n"); !strings.Contains(notes, "upstream endpoint: "+stored) || !strings.Contains(notes, "discovered at") {
		t.Fatalf("notes = %s", notes)
	}

	// The server stores another endpoint: exit 6.
	bad := importServer().On("GET", aimP+"/catalog/mcp-servers/s9", storedServer(map[string]any{"endpoint": up.URL + "/mcp"}))
	if code := mcpclitest.Code(bad.Factory("json").Run(NewMCPServerCmd, args...)); code != 6 {
		t.Fatalf("read-back mismatch exit = %d", code)
	}

	for _, v := range []string{"host.docker.internal:9000/mcp", "ftp://x.example.com/mcp", "http://u:p@x.example.com/mcp"} {
		r := mcpclitest.New()
		if code := mcpclitest.Code(r.Factory("json").Run(NewMCPServerCmd, "import", "--url", "https://mcp.example.com/mcp", "--endpoint", v)); code != 2 || len(r.Calls()) != 0 {
			t.Fatalf("--endpoint %s: exit %d, calls %v", v, code, r.Calls())
		}
	}
}

func discoverFailServer(status int, body string) *mcpclitest.Server {
	return lists(mcpclitest.New()).Fail("POST", aimP+"/catalog/sources/_discover", status, body)
}

// A control-plane discovery that fails for a private address names
// --discover-locally; a public one does not.
func TestDiscoveryFailureHintsAtLocalDiscovery(t *testing.T) {
	for name, tc := range map[string]struct {
		url, body string
		status    int
		hint      bool
	}{
		"loopback unreachable": {"http://localhost:9000/mcp", `{"code":"discover.failed","message":"The server could not be reached."}`, 400, true},
		"docker host":          {"http://host.docker.internal:9000/mcp", `{"code":"discover.failed","message":"x"}`, 400, true},
		"private ip":           {"http://10.1.2.3:9000/mcp", `{"code":"discover.failed","message":"x"}`, 400, true},
		"refused as private":   {"https://mcp.example.com/mcp", `{"message":"Endpoint must not point to a private or loopback address"}`, 400, true},
		"public unreachable":   {"https://mcp.example.com/mcp", `{"code":"discover.failed","message":"x"}`, 400, false},
		"unauthorized":         {"http://localhost:9000/mcp", `{"code":"mcp.discovery.unauthorized","message":"x"}`, 400, false},
		"server error":         {"http://localhost:9000/mcp", `{"code":"discover.failed"}`, 500, false},
	} {
		t.Run(name, func(t *testing.T) {
			s := discoverFailServer(tc.status, tc.body)
			e := s.Factory("json")
			err := e.Run(NewMCPServerCmd, "import", "--url", tc.url, "--name", "w")

			if code := mcpclitest.Code(err); code == 0 || len(s.Mutating()) != 1 {
				t.Fatalf("exit %d, mutating %v", code, s.Mutating())
			}

			if got := strings.Contains(clierr.Classify(err).Hint, "--discover-locally"); got != tc.hint {
				t.Fatalf("hint %t: %q", got, clierr.Classify(err).Hint)
			}
		})
	}
}

const clientSecret = "oauth-client-secret-0123456789"

func oauthArgs(url string) []string {
	return []string{"import", "--url", url, "--name", "weather", "--oauth-client-id", "gctl-client",
		"--oauth-token-url", "https://auth.example.com/token", "--oauth-scope", "mcp.read", "--oauth-client-secret-stdin"}
}

func oauthServer(stored map[string]any) *mcpclitest.Server {
	return importServer().
		On("POST", aimP+"/catalog/sources/_discover", `{"serverInfo":{"name":"weather"},"tools":[{"name":"a"}],"prompts":[],"resources":[]}`).
		On("GET", aimP+"/catalog/mcp-servers/s9", storedServer(stored))
}

func TestImportWithAnOAuthClient(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	ok := map[string]any{"endpoint": "https://mcp.example.com/mcp", "authType": "oauth2", "oauthClientId": "gctl-client",
		"oauthTokenUrl": "https://auth.example.com/token", "oauthScope": "mcp.read", "discoverySecretStored": true}
	s := oauthServer(ok)
	e := s.Factory("json")
	e.In.WriteString(clientSecret + "\n")

	if err := e.Run(NewMCPServerCmd, oauthArgs("https://mcp.example.com/mcp")...); err != nil {
		t.Fatal(err)
	}

	disc := s.Body(t, "POST", aimP+"/catalog/sources/_discover")
	if oa, _ := disc["oauth"].(map[string]any); oa["clientId"] != "gctl-client" || oa["clientSecret"] != clientSecret ||
		oa["tokenUrl"] != "https://auth.example.com/token" || oa["scope"] != "mcp.read" || disc["authHeaderName"] != nil {
		t.Fatalf("discover body = %v", disc)
	}

	imp := s.Body(t, "POST", aimP+"/catalog/sources/src9/imports/mcp-server")
	if imp["authType"] != "oauth2" || imp["oauthClientId"] != "gctl-client" || imp["oauthClientSecret"] != clientSecret ||
		imp["oauthTokenUrl"] != "https://auth.example.com/token" || imp["oauthScope"] != "mcp.read" {
		t.Fatalf("import body = %v", imp)
	}

	if strings.Contains(e.Out.String()+e.Err.String(), clientSecret) || aicmd.ScrubString(clientSecret) == clientSecret {
		t.Fatal("the client secret was printed or not registered with the scrubber")
	}

	// The dry run plans without contacting anything and never shows it.
	d := oauthServer(ok)
	de := d.Factory("json")
	de.In.WriteString(clientSecret + "\n")

	if err := de.Run(NewMCPServerCmd, append(oauthArgs("https://mcp.example.com/mcp"), "--dry-run")...); err != nil || len(d.Mutating()) != 0 ||
		strings.Contains(de.Out.String(), clientSecret) || !strings.Contains(de.Out.String(), "authType oauth2") {
		t.Fatalf("dry run: err %v, mutating %v, out %s", err, d.Mutating(), de.Out.String())
	}

	// Stored without its secret (no authType): exit 6.
	bad := oauthServer(map[string]any{"endpoint": "https://mcp.example.com/mcp", "oauthClientId": "gctl-client"})
	be := bad.Factory("json")
	be.In.WriteString(clientSecret + "\n")

	if code := mcpclitest.Code(be.Run(NewMCPServerCmd, oauthArgs("https://mcp.example.com/mcp")...)); code != 6 {
		t.Fatalf("read-back mismatch exit = %d", code)
	}
}

func TestOAuthImportRefusals(t *testing.T) {
	base := []string{"import", "--url", "https://mcp.example.com/mcp"}

	for name, args := range map[string][]string{
		"id without secret":  append(append([]string{}, base...), "--oauth-client-id", "c", "--oauth-token-url", "https://a.example.com/t"),
		"secret without url": append(append([]string{}, base...), "--oauth-client-id", "c", "--oauth-client-secret-stdin"),
		"scope alone":        append(append([]string{}, base...), "--oauth-scope", "s"),
		"with a header":      append(oauthArgs("https://mcp.example.com/mcp"), "--auth-header-stdin"),
		"locally":            append(oauthArgs("http://localhost:9000/mcp"), "--discover-locally"),
		"bad token url":      {"import", "--url", "https://mcp.example.com/mcp", "--oauth-client-id", "c", "--oauth-token-url", "auth.example.com/t", "--oauth-client-secret-stdin"},
	} {
		s := mcpclitest.New()
		e := s.Factory("json")
		e.In.WriteString(clientSecret + "\n")

		if code := mcpclitest.Code(e.Run(NewMCPServerCmd, args...)); code != 2 || len(s.Calls()) != 0 {
			t.Fatalf("%s: exit %d, calls %v", name, code, s.Calls())
		}
	}
}

// test-connection reuses a stored OAuth client by naming it with its
// authType (spike WP3-R2-2: without authType AIM fetches no token).
func TestTestConnectionReusesAStoredOAuthClient(t *testing.T) {
	stored := storedServer(map[string]any{"endpoint": "https://mcp.example.com/mcp", "authType": "oauth2", "oauthClientId": "gctl-client",
		"oauthTokenUrl": "https://auth.example.com/token", "oauthScope": "mcp.read", "discoverySecretStored": true})
	s := mcpclitest.New().
		On("GET", aimP+"/catalog/mcp-servers/s9", stored).
		On("POST", aimP+"/catalog/sources/src9/imports/mcp-server/_test-connection", `{"tools":[{"name":"a"}],"prompts":[],"resources":[]}`)

	if err := s.Factory("json").Run(NewMCPServerCmd, "test-connection", "--server", "s9"); err != nil {
		t.Fatal(err)
	}

	b := s.Body(t, "POST", aimP+"/catalog/sources/src9/imports/mcp-server/_test-connection")
	if b["authType"] != "oauth2" || b["oauthClientId"] != "gctl-client" || b["oauthTokenUrl"] != "https://auth.example.com/token" ||
		b["oauthScope"] != "mcp.read" || b["oauthClientSecret"] != nil {
		t.Fatalf("body = %v", b)
	}
}

func TestEmptyToolListPointsAtAPITools(t *testing.T) {
	for name, tc := range map[string]struct {
		page string
		hint bool
	}{"empty": {page(), true}, "tools": {page(`{"id":"t1","definition":{"name":"a"}}`), false}} {
		s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", server("s1")).On("GET", aimP+"/catalog/mcp-servers/s1/tools", tc.page)
		e := s.Factory("json")

		if err := e.Run(NewMCPServerCmd, "tools", "s1"); err != nil {
			t.Fatal(err)
		}

		if got := strings.Contains(e.Err.String(), "--source-kind apim.api"); got != tc.hint {
			t.Fatalf("%s: hint %t, stderr %q", name, got, e.Err.String())
		}
	}

	// prompts and resources keep quiet.
	s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", server("s1")).On("GET", aimP+"/catalog/mcp-servers/s1/prompts", page())
	e := s.Factory("json")

	if err := e.Run(NewMCPServerCmd, "prompts", "s1"); err != nil || e.Err.Len() != 0 {
		t.Fatalf("prompts: %v %q", err, e.Err.String())
	}
}
