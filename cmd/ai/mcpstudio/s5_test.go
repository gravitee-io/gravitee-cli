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

package mcpstudio

import (
	"encoding/json"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

// Completion r1s5 (spike WP3-COMPL-16): set-upstream-auth checks the shape
// of the upstream auth before any call, names the type transition and the
// endpoints it leaves alone, and reads back the keys it sent and the other
// servers' endpoints.

// twoServers is a studio whose first endpoint serves t1 (catalog server
// srv1) with auth1 and whose second serves t9 (server other) with auth9.
func twoServers(auth1, auth9 map[string]any) string {
	ep := func(tool string, auth map[string]any) map[string]any {
		cfg := map[string]any{"specification": map[string]any{"tools": []any{map[string]any{"id": tool}}}}
		if auth != nil {
			cfg["upstreamAuth"] = auth
		}

		return map[string]any{"configuration": cfg}
	}

	b, _ := json.Marshal(map[string]any{"id": "st1", "name": "toolbelt", "mode": "STUDIO", "fgaEnabled": true,
		"endpointGroups": []any{map[string]any{"endpoints": []any{ep("t1", auth1), ep("t9", auth9)}}}})

	return string(b)
}

var (
	bearer9 = map[string]any{"type": "bearer", "token": "CANARY-OTHER-0123456789"}
	apiKey1 = map[string]any{"type": "api-key", "apiKeyHeader": "X-Up-Key", "apiKey": "CANARY-STORED-0123456789"}
)

const apiKeyFile = `{"type":"api-key","apiKeyHeader":"X-Up-Key","apiKey":"new-upstream-key-0123456789"}`

func twoServerFake(before string, after ...string) *mcpclitest.Server {
	return upstreamAuthServer().
		On("GET", aimP+"/mcp-proxies/st1", append([]string{before}, after...)...).
		On("PUT", aimP+"/mcp-studios/st1/specification", `{}`).
		On("POST", v2P+"/apis/st1/deployments", ``).
		On("GET", aimP+"/deployable/st1/general", deployed)
}

func TestSetUpstreamAuthRefusesABadShapeBeforeAnyCall(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	for name, body := range map[string]string{
		"unknown type":             `{"type":"bogus"}`,
		"upper-case type":          `{"type":"BEARER","token":"tok-0123456789"}`,
		"bearer without token":     `{"type":"bearer"}`,
		"bearer with a blank":      `{"type":"bearer","token":"  "}`,
		"misspelt key":             `{"type":"bearer","token":"tok-0123456789","tokn":"x"}`,
		"api-key without key":      `{"type":"api-key","apiKeyHeader":"X-K"}`,
		"basic without password":   `{"type":"basic","username":"u"}`,
		"oauth without token url":  `{"type":"elicitation-oauth","authorizeUrl":"https://idp.example.com/a","clientId":"c"}`,
		"oauth scopes not a list":  `{"type":"elicitation-oauth","authorizeUrl":"https://idp.example.com/a","tokenUrl":"https://idp.example.com/t","clientId":"c","scopes":"read"}`,
		"oauth scope not a string": `{"type":"elicitation-oauth","authorizeUrl":"https://idp.example.com/a","tokenUrl":"https://idp.example.com/t","clientId":"c","scopes":[1]}`,
		"none with a token":        `{"type":"none","token":"tok-0123456789"}`,
		"non-string value":         `{"type":"basic","username":"u","password":12}`,
		"no type":                  `{"token":"tok-0123456789"}`,
		"masked":                   `{"type":"bearer","token":"********"}`,
	} {
		t.Run(name, func(t *testing.T) {
			s := twoServerFake(twoServers(nil, bearer9))
			err := s.Factory("json").Run(NewMCPStudioCmd, "set-upstream-auth", "st1", "--server", "srv1", "-f", writeFile(t, "a.json", body), "--dry-run")

			if code := mcpclitest.Code(err); code != 2 || len(s.Calls()) != 0 {
				t.Fatalf("exit %d, calls %v", code, s.Calls())
			}
		})
	}

	// Every valid shape plans (no call refused).
	for _, body := range []string{`{"type":"none"}`, `{"type":"passthrough"}`, `{"type":"bearer","token":"tok-0123456789"}`, apiKeyFile,
		`{"type":"api-key","apiKey":"k-0123456789"}`, `{"type":"basic","username":"u","password":"p-0123456789"}`,
		`{"type":"elicitation-oauth","authorizeUrl":"https://idp.example.com/a","tokenUrl":"https://idp.example.com/t","clientId":"c"}`,
		`{"type":"elicitation-oauth","authorizeUrl":"https://idp.example.com/a","tokenUrl":"https://idp.example.com/t","clientId":"c","clientSecret":"s-0123456789","scopes":["read"]}`} {
		s := twoServerFake(twoServers(nil, bearer9))
		if p := mcpclitest.Plan(t, s, NewMCPStudioCmd, "set-upstream-auth", "st1", "--server", "srv1", "-f", writeFile(t, "a.json", body)); p.Tier != "dangerous" {
			t.Fatalf("%s: tier %s", body, p.Tier)
		}
	}
}

func TestSetUpstreamAuthPlanNamesTheTransitionAndTheOtherServers(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	file := writeFile(t, "a.json", apiKeyFile)

	plan := mcpclitest.Plan(t, twoServerFake(twoServers(nil, bearer9)), NewMCPStudioCmd, "set-upstream-auth", "st1", "--server", "srv1", "-f", file)
	notes := strings.Join(plan.Notes, "\n")

	for _, want := range []string{"upstream auth type: none -> api-key", "1 other server endpoint(s) keep their upstream auth"} {
		if !strings.Contains(notes, want) {
			t.Fatalf("plan lacks %q:\n%s", want, notes)
		}
	}

	same := mcpclitest.Plan(t, twoServerFake(twoServers(apiKey1, bearer9)), NewMCPStudioCmd, "set-upstream-auth", "st1", "--server", "srv1", "-f", file)
	if !strings.Contains(strings.Join(same.Notes, "\n"), "api-key (same type; the stored values are replaced)") || same.Tier != "dangerous" {
		t.Fatalf("same-type plan: %v", same.Notes)
	}

	if strings.Contains(notes+strings.Join(same.Notes, ""), "new-upstream-key") {
		t.Fatal("a plan shows the new secret")
	}
}

func TestSetUpstreamAuthRouteBodyAndReadBack(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	file := writeFile(t, "a.json", apiKeyFile)
	s := twoServerFake(twoServers(nil, bearer9))
	token := mcpclitest.Token(t, s, NewMCPStudioCmd, "set-upstream-auth", "st1", "--server", "srv1", "-f", file)

	s = twoServerFake(twoServers(nil, bearer9), twoServers(apiKey1, bearer9))
	e := s.Factory("json")

	if err := e.Run(NewMCPStudioCmd, "set-upstream-auth", "st1", "--server", "srv1", "-f", file, "--confirm", token); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s,
		"GET "+aimP+"/mcp-proxies/st1",
		"GET "+aimP+"/catalog/mcp-servers/srv1",
		"GET "+aimP+"/catalog/mcp-servers/srv1/tools?page=1&perPage=100",
		"GET "+aimP+"/deployable/st1/general",
		"PUT "+aimP+"/mcp-studios/st1/specification",
		"POST "+v2P+"/apis/st1/deployments",
		"GET "+aimP+"/deployable/st1/general",
		"GET "+aimP+"/mcp-proxies/st1")

	// One entry, for srv1 only: the other server's credential is never
	// re-sent (it reads back masked) and the PUT keeps it (WP3-COMPL-16).
	b := s.Body(t, "PUT", aimP+"/mcp-studios/st1/specification")
	ua, _ := b["upstreamAuth"].([]any)
	spec, _ := b["specification"].(map[string]any)

	if len(ua) != 1 || !strings.Contains(mustJSON(ua), `"catalogSourceId":"srv1"`) || mcpclitest.Len(spec["tools"]) != 2 {
		t.Fatalf("PUT body = %s", mustJSON(b))
	}

	a := mcpclitest.Action(t, e)
	if a["upstreamAuthType"] != "api-key" || a["otherEndpointsKept"] != float64(1) || a["status"] != "upstream-auth-updated" {
		t.Fatalf("action = %v", a)
	}

	if strings.Contains(e.Out.String()+e.Err.String(), "new-upstream-key") || strings.Contains(e.Out.String(), "CANARY") {
		t.Fatal("a secret reached the output")
	}
}

func TestSetUpstreamAuthReadBackMismatches(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	file := writeFile(t, "a.json", apiKeyFile)

	for name, after := range map[string]string{
		"other header":          twoServers(map[string]any{"type": "api-key", "apiKeyHeader": "X-Other", "apiKey": "CANARY-0123456789"}, bearer9),
		"no stored key":         twoServers(map[string]any{"type": "api-key", "apiKeyHeader": "X-Up-Key"}, bearer9),
		"other type":            twoServers(bearer9, bearer9),
		"other server changed":  twoServers(apiKey1, nil),
		"other server replaced": twoServers(apiKey1, apiKey1),
		"no endpoint serves":    twoServers(nil, bearer9)[:0] + `{"id":"st1","mode":"STUDIO","endpointGroups":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			token := mcpclitest.Token(t, twoServerFake(twoServers(nil, bearer9)), NewMCPStudioCmd, "set-upstream-auth", "st1", "--server", "srv1", "-f", file)
			s := twoServerFake(twoServers(nil, bearer9), after)

			if code := mcpclitest.Code(s.Factory("json").Run(NewMCPStudioCmd, "set-upstream-auth", "st1", "--server", "srv1", "-f", file, "--confirm", token)); code != 6 {
				t.Fatalf("exit %d, want 6", code)
			}
		})
	}
}

// Not idempotent by design: a secret is write-only, so every run needs a
// token, and a token is bound to the plan (another type or server is a new
// plan, exit 6, no write).
func TestSetUpstreamAuthRerunNeedsATokenAndTheTokenIsBound(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	file := writeFile(t, "a.json", apiKeyFile)
	s := twoServerFake(twoServers(apiKey1, bearer9))

	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPStudioCmd, "set-upstream-auth", "st1", "--server", "srv1", "-f", file)); code != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("rerun without a token: exit %d, mutating %v", code, s.Mutating())
	}

	token := mcpclitest.Token(t, s, NewMCPStudioCmd, "set-upstream-auth", "st1", "--server", "srv1", "-f", file)
	basic := writeFile(t, "b.json", `{"type":"basic","username":"u","password":"p-0123456789"}`)

	for _, args := range [][]string{
		{"set-upstream-auth", "st1", "--server", "srv1", "-f", basic, "--confirm", token},
		{"set-upstream-auth", "st1", "--server", "srv1", "-f", file, "--no-deploy", "--confirm", token},
	} {
		s := twoServerFake(twoServers(apiKey1, bearer9))
		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPStudioCmd, args...)); code != 6 || len(s.Mutating()) != 0 {
			t.Fatalf("%v: exit %d, mutating %v", args[5:], code, s.Mutating())
		}
	}
}

func TestSetUpstreamAuthOutputsAndErrors(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	file := writeFile(t, "a.json", apiKeyFile)
	args := []string{"set-upstream-auth", "st1", "--server", "srv1", "-f", file, "--no-deploy"}
	token := mcpclitest.Token(t, twoServerFake(twoServers(nil, bearer9)), NewMCPStudioCmd, args...)

	for _, format := range []string{"json", "yaml", "table", "id"} {
		e := twoServerFake(twoServers(nil, bearer9), twoServers(apiKey1, bearer9)).Factory(format)
		if err := e.Run(NewMCPStudioCmd, append(args, "--confirm", token)...); err != nil || !strings.Contains(e.Out.String(), "st1") {
			t.Fatalf("-o %s: %v %s", format, err, e.Out.String())
		}
	}

	for name, tc := range map[string]struct {
		s    *mcpclitest.Server
		code int
	}{
		"400":         {twoServerFake(twoServers(nil, bearer9)).Fail("PUT", aimP+"/mcp-studios/st1/specification", 400, `{"message":"bad"}`), 7},
		"403":         {twoServerFake(twoServers(nil, bearer9)).Fail("PUT", aimP+"/mcp-studios/st1/specification", 403, `{}`), 4},
		"500":         {twoServerFake(twoServers(nil, bearer9)).Fail("PUT", aimP+"/mcp-studios/st1/specification", 500, `{}`), 9},
		"no studio":   {upstreamAuthServer().Fail("GET", aimP+"/mcp-proxies/st1", 404, `{}`), 5},
		"proxy mode":  {upstreamAuthServer().On("GET", aimP+"/mcp-proxies/st1", `{"id":"st1","mode":"PROXY"}`), 8},
		"401 on read": {upstreamAuthServer().Fail("GET", aimP+"/mcp-proxies/st1", 401, `{}`), 3},
	} {
		if code := mcpclitest.Code(tc.s.Factory("json").Run(NewMCPStudioCmd, append(args, "--confirm", token)...)); code != tc.code {
			t.Errorf("%s: exit %d, want %d", name, code, tc.code)
		}
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)

	return string(b)
}
