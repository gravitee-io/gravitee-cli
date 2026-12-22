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

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

const (
	plansP9 = "/management/v2/environments/DEFAULT/apis/p9/plans"
	planP9  = plansP9 + "/pl1"
	jwtConf = `{"signature":"RSA_RS256","publicKeyResolver":"JWKS_URL","resolverParameter":"https://am.example.com/jwks","userClaim":"sub","useSystemProxy":false}`
	// planDropped is the plan as the AIM create stores it (live 4.14).
	planDropped = `{"id":"pl1","name":"Default","status":"PUBLISHED","security":{"type":"JWT","configuration":` +
		`{"signature":"RSA_RS256","publicKeyResolver":"JWKS_URL","resolverParameter":"https://am.example.com/jwks"}}}`
	planFull = `{"id":"pl1","name":"Default","status":"PUBLISHED","security":{"type":"JWT","configuration":` + jwtConf + `}}`
)

func jwtCreateServer(plans []string, plan ...string) *mcpclitest.Server {
	return createServer(true).
		On("GET", plansP9, plans...).
		On("GET", planP9, plan...).
		On("PUT", planP9, `{}`).
		On("POST", v2P+"/apis/p9/deployments", ``)
}

func jwtCreate(conf string, extra ...string) func(*testing.T, *mcpclitest.Server) (*mcpclitest.Env, error) {
	return func(t *testing.T, s *mcpclitest.Server) (*mcpclitest.Env, error) {
		t.Helper()

		args := []string{"create", "--name", "weather", "--context-path", "/weather", "--server-url", "https://mcp.example.com/mcp",
			"--plan-security", "jwt", "--plan-config-file", writeFile(t, "jwt.json", conf)}
		e := s.Factory("json")

		return e, e.Run(NewMCPProxyCmd, append(args, extra...)...)
	}
}

// The AIM create drops userClaim and useSystemProxy: gctl sets them through
// management v2, reads them back, redeploys and reports planRepaired.
func TestCreateWithAJWTPlanRepairsTheDroppedKeys(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	s := jwtCreateServer([]string{`{"data":[` + planDropped + `]}`}, planDropped, planFull)

	e, err := jwtCreate(jwtConf)(t, s)
	if err != nil {
		t.Fatal(err)
	}

	sent := s.Body(t, "POST", aimP+"/mcp-proxies")
	if pl, _ := sent["plans"].([]any); len(pl) != 1 || !strings.Contains(fmtAny(pl[0]), `"type":"JWT"`) {
		t.Fatalf("create body plans %v", sent["plans"])
	}

	b := s.Body(t, "PUT", planP9)
	if sec, _ := b["security"].(map[string]any); !strings.Contains(fmtAny(sec), `"userClaim":"sub"`) || b["status"] != "PUBLISHED" {
		t.Fatalf("plan PUT %v", b)
	}

	if !strings.Contains(strings.Join(s.Mutating(), "\n"), "POST "+v2P+"/apis/p9/deployments") {
		t.Fatalf("no redeploy: %v", s.Mutating())
	}

	if a := mcpclitest.Action(t, e); a["planRepairedVia"] != "management-v2" || mcpclitest.Len(a["planRepaired"]) != 2 {
		t.Fatalf("action %v", a)
	}

	// Stored as sent: no v2 write, no redeploy.
	s = jwtCreateServer([]string{`{"data":[` + planFull + `]}`}, planFull)
	if _, err = jwtCreate(jwtConf)(t, s); err != nil {
		t.Fatal(err)
	}

	if got := strings.Join(s.Mutating(), "\n"); strings.Contains(got, "PUT") || strings.Contains(got, "deployments") {
		t.Fatalf("mutating %s", got)
	}
}

func TestCreateWithAJWTPlanNotStoredIsExit6(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	for name, s := range map[string]*mcpclitest.Server{
		"v2 drops them too": jwtCreateServer([]string{`{"data":[` + planDropped + `]}`}, planDropped),
		"no such plan":      jwtCreateServer([]string{`{"data":[]}`}, planDropped),
		"plan list fails":   jwtCreateServer([]string{"!500"}, planDropped),
		"plan PUT refused":  jwtCreateServer([]string{`{"data":[` + planDropped + `]}`}, planDropped).Fail("PUT", planP9, 403, `{}`),
	} {
		_, err := jwtCreate(jwtConf)(t, s)

		ce := clierr.Classify(err)
		if ce.ExitCode() != 6 || !strings.Contains(ce.Message, "MCP proxy p9 was created, but the server did not store") ||
			!strings.Contains(ce.Hint, "gctl apim plan update") {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestCreatePlanSecurityFlagChecks(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	plan := mcpclitest.Plan(t, jwtCreateServer([]string{`{"data":[]}`}), NewMCPProxyCmd, "create", "--name", "w", "--context-path", "/w",
		"--server-url", "https://mcp.example.com/mcp", "--plan-security", "oauth2", "--plan-config-file",
		writeFile(t, "o.json", `{"oauthResource":"am","extractPayload":false}`))
	if n := notesOf(plan); !strings.Contains(n, "OAuth2 resource") || !strings.Contains(n, "through management v2") || len(plan.Items) != 3 {
		t.Fatalf("plan %+v", plan)
	}

	usage := map[string][]string{
		"jwt without config":   {"--plan-security", "jwt"},
		"config with api-key":  {"--plan-config-file", writeFile(t, "c.json", jwtConf)},
		"masked config":        {"--plan-security", "jwt", "--plan-config-file", writeFile(t, "m.json", `{"signature":"HMAC_HS256","resolverParameter":"********"}`)},
		"config not an object": {"--plan-security", "jwt", "--plan-config-file", writeFile(t, "l.json", `[1]`)},
		"underscore host":      {"--plan-security", "jwt", "--plan-config-file", writeFile(t, "h.json", `{"resolverParameter":"https://am_host:8080/jwks"}`)},
		"bad security":         {"--plan-security", "mtls"},
		"missing file":         {"--plan-security", "jwt", "--plan-config-file", "/nonexistent/jwt.json"},
	}

	for name, extra := range usage {
		s := createServer(true)
		args := append([]string{"create", "--name", "w", "--context-path", "/w", "--server-url", "https://mcp.example.com/mcp"}, extra...)

		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, args...)); code != 2 || len(s.Mutating()) != 0 {
			t.Errorf("%s: exit %d, mutating %v", name, code, s.Mutating())
		}
	}

	s := createServer(true)
	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, "create", "-f", writeFile(t, "p.json", `{}`),
		"--plan-config-file", writeFile(t, "c2.json", jwtConf))); code != 2 {
		t.Fatalf("-f with --plan-config-file: exit %d", code)
	}
}

func fmtAny(v any) string {
	b, _ := json.Marshal(v)

	return string(b)
}
