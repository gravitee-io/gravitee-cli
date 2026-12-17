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
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/testutil/mcpfake"
)

// Completion r2s1 live tests (spikes.md WP3-R2-1 / WP3-R2-2).

// m3b9Entrypoint is the environment's portal entrypoint without a trailing
// slash (read only).
func m3b9Entrypoint(t *testing.T) string {
	t.Helper()

	var settings struct {
		Portal struct {
			Entrypoint string `json:"entrypoint"`
		} `json:"portal"`
	}

	wp11RawJSON(t, v1Base()+"/settings", &settings)

	return strings.TrimRight(settings.Portal.Entrypoint, "/")
}

// m3b9Raw reads an AIM proxy raw: filterToolsList, fgaEnabled and the API
// tool targets.
func m3b9Raw(t *testing.T, id string) (bool, bool, []string) {
	t.Helper()

	_, b := rawGet(t, gammaBase+"/modules/aim/mcp-proxies/"+url.PathEscape(id))

	var p struct {
		FGA            bool `json:"fgaEnabled"`
		Filter         bool `json:"filterToolsList"`
		EndpointGroups []struct {
			Endpoints []struct {
				Type          string `json:"type"`
				Configuration struct {
					Target string `json:"target"`
				} `json:"configuration"`
			} `json:"endpoints"`
		} `json:"endpointGroups"`
	}

	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatalf("raw proxy: %v", err)
	}

	targets := []string{}

	for _, g := range p.EndpointGroups {
		for _, e := range g.Endpoints {
			if e.Type == "tools-http" {
				targets = append(targets, e.Configuration.Target)
			}
		}
	}

	return p.Filter, p.FGA, targets
}

// M3b.9 (R2-C10, R2-C16, R2-C17): api-tool generate shows the target a
// studio calls and warns about the placeholder entrypoint; an empty server
// tool list points at the API tools; mcp-studio create and compose
// --gateway-url rewrite the target (read back raw, rerun idempotent);
// fga enable warns about an API-key-only studio; filter-tools-list enable
// and disable (D) with reruns and the FGA-off refusal; teardown.
func TestM3b9_StudioGatewayURLAndToolsListFilter(t *testing.T) {
	requireWrite(t)

	p := runPrefix()
	aim := gammaBase + "/modules/aim"
	apiID := m3b5SourceAPI(t)
	ep := m3b9Entrypoint(t)
	gw := "http://gw.example.com:8082"
	ctx := "/" + p + "wfsrc"

	r := wp3Run(t, "M3b.9", "api-tool", "generate", "--api", apiID)
	if r.Code != 0 || !strings.Contains(r.Stdout, `"target": "`+ep+ctx+`"`) {
		t.Fatalf("generate: exit %d, no target %s", r.Code, ep+ctx)
	}

	if placeholder := strings.Contains(ep, "api.company.com"); placeholder != strings.Contains(r.Stderr, "placeholder api.company.com") {
		t.Fatalf("generate: entrypoint placeholder %t but warning %t", placeholder, !placeholder)
	}

	r = wp3Run(t, "M3b.9", "api-tool", "generate", "--api", apiID, "--gateway-url", gw+"/")
	if r.Code != 0 || !strings.Contains(r.Stdout, `"target": "`+gw+ctx+`"`) || strings.Contains(r.Stderr, "placeholder") {
		t.Fatalf("generate --gateway-url: exit %d", r.Code)
	}

	gen := wp3OK(t, "M3b.9", "api-tool", "generate", "--api", apiID)
	toolID := m3b9APITool(t, apiID, gen)

	st, deleted := m3b9GatewayStudio(t, toolID, gw, ctx)
	m3b9ToolsListFilter(t, st)

	wp3Confirm(t, "M3b.9", "mcp-proxy", "delete", st)
	*deleted = true

	wp3Gone(t, aim+"/mcp-proxies/"+url.PathEscape(st))
}

// m3b9APITool imports the generated tools under a run-owned server (AIM
// keeps them under an apim.api source) and returns the first tool id; the
// server's empty tool list points at them.
func m3b9APITool(t *testing.T, apiID string, gen map[string]any) string {
	t.Helper()

	p := runPrefix()
	aim := gammaBase + "/modules/aim"

	srcID := m3b5OwnSource(t, p+"gwsrc")
	srv := wp3OK(t, "M3b.9", "mcp-server", "create", "--name", p+"gwman", "--source", srcID, "--url", "https://example.com/mcp")
	sid := wp3Str(srv, "id")

	t.Cleanup(func() { m3b5DeleteAPISources(t) })

	deleted := false
	wp3Cleanup(t, aim+"/catalog/mcp-servers/"+url.PathEscape(sid), &deleted)

	data, _ := gen["data"].([]any)
	first, _ := data[0].(map[string]any)
	genTools, _ := first["tools"].([]any)
	tools := []any{}

	for _, g := range genTools {
		m, _ := g.(map[string]any)
		tools = append(tools, map[string]any{"apiId": apiID, "definition": m["toolDefinition"], "gatewayMapping": m["gatewayMapping"]})
	}

	req := wp3File(t, "gw-from-apis.json", map[string]any{"sources": []any{map[string]any{"apiId": apiID, "apiName": p + "gwapi"}}, "tools": tools})
	out := wp3OK(t, "M3b.9", "mcp-server", "tool", "import-from-apis", sid, "-f", req)
	ids, _ := out["toolIds"].([]any)
	toolID, _ := ids[0].(string)

	if r := wp3Run(t, "M3b.9", "mcp-server", "tools", sid); r.Code != 0 || !strings.Contains(r.Stderr, "--source-kind apim.api") {
		t.Fatalf("mcp-server tools of a server without tools: exit %d, no API tool hint", r.Code)
	}

	if list := wp3OK(t, "M3b.9", "catalog", "item", "list", "--kind", "mcp-tool", "--source-kind", "apim.api", "--q", "getThing", "--all"); !strings.Contains(fmtJSON(list), toolID) {
		t.Fatal("the hinted catalog item list does not show the API tool")
	}

	wp3Confirm(t, "M3b.9", "mcp-server", "delete", sid)
	deleted = true

	return toolID
}

// m3b9GatewayStudio creates a studio (FGA on, API key plan) over the API
// tool with --gateway-url and checks the target, the reruns and compose.
// The returned flag stops the raw cleanup once the caller deleted it.
func m3b9GatewayStudio(t *testing.T, toolID, gw, ctx string) (string, *bool) {
	t.Helper()

	p := runPrefix()
	aim := gammaBase + "/modules/aim"
	args := []string{"mcp-studio", "create", "--name", p + "gwst", "--context-path", "/" + p + "gwst", "--tool", toolID, "--fga", "--gateway-url", gw}

	// A gateway URL other than the entrypoint sends every API tool call
	// elsewhere: dangerous, nothing persists without the token (review
	// SEC-WP3R2-01); plain http to a remote host is warned.
	plan := wp3OK(t, "M3b.9", append(args, "--dry-run")...)
	if items, _ := plan["items"].([]any); len(items) != 3 || !strings.Contains(wp3Notes(plan), gw) || plan["tier"] != "dangerous" ||
		!strings.Contains(wp3Notes(plan), "is plain http to a host that is not loopback") {
		t.Fatalf("create --gateway-url plan: %d item(s), tier %v", len(items), plan["tier"])
	}

	wp3Refused(t, "M3b.9", 2, args...)

	out := wp3OK(t, "M3b.9", append(args, "--confirm", wp3Str(plan, "confirmToken"))...)
	st := wp3Str(out, "id")

	deleted := new(bool)
	wp3Cleanup(t, aim+"/mcp-proxies/"+url.PathEscape(st), deleted)

	if out["gatewayUrl"] != gw || out["apiToolTargetsRewritten"] != float64(1) || out["deploymentState"] != "DEPLOYED" {
		t.Fatalf("create --gateway-url: %v rewritten %v state %v", out["gatewayUrl"], out["apiToolTargetsRewritten"], out["deploymentState"])
	}

	if _, _, targets := m3b9Raw(t, st); len(targets) != 1 || targets[0] != gw+ctx {
		t.Fatalf("raw API tool targets after create: %v", targets)
	}

	wp3Refused(t, "M3b.9", 6, args...)
	wp3Idempotent(t, "M3b.9", "mcp-studio", "compose", st, "--gateway-url", gw)

	gw2 := "http://gw2.example.com:8082"
	wp3DangerousPlan(t, "M3b.9", "mcp-studio", "compose", st, "--gateway-url", gw2)

	if out := wp3Confirm(t, "M3b.9", "mcp-studio", "compose", st, "--gateway-url", gw2); out["status"] != "composed" || out["apiToolTargetsRewritten"] != float64(1) {
		t.Fatalf("compose --gateway-url: %v", out["status"])
	}

	if _, _, targets := m3b9Raw(t, st); len(targets) != 1 || targets[0] != gw2+ctx {
		t.Fatalf("raw API tool targets after compose: %v", targets)
	}

	return st, deleted
}

// m3b9ToolsListFilter: fga enable warns about the API key plan;
// filter-tools-list enable (W), rerun, disable (D), rerun; with FGA off,
// enable is exit 6.
func m3b9ToolsListFilter(t *testing.T, st string) {
	t.Helper()

	if r := wp3Run(t, "M3b.9", "mcp-proxy", "fga", "enable", st, "--dry-run"); r.Code != 0 || !strings.Contains(r.Stderr, "no plan of this studio identifies a user") {
		t.Fatalf("fga enable --dry-run on an API key studio: exit %d, no warning", r.Code)
	}

	if out := wp3OK(t, "M3b.9", "mcp-proxy", "filter-tools-list", "enable", st); out["status"] != "filter-enabled" || out["governed"] != true {
		t.Fatalf("filter enable: %v governed %v", out["status"], out["governed"])
	}

	if filter, fga, _ := m3b9Raw(t, st); !filter || !fga {
		t.Fatalf("raw after enable: filter %t fga %t", filter, fga)
	}

	if _, b := rawGet(t, v2Base+"/apis/"+url.PathEscape(st)); !strings.Contains(string(b), `"authz-list-filter"`) {
		t.Fatal("no authz-list-filter step after filter-tools-list enable")
	}

	wp3Idempotent(t, "M3b.9", "mcp-proxy", "filter-tools-list", "enable", st)
	wp3DangerousPlan(t, "M3b.9", "mcp-proxy", "filter-tools-list", "disable", st)

	if out := wp3Confirm(t, "M3b.9", "mcp-proxy", "filter-tools-list", "disable", st); out["status"] != "filter-disabled" {
		t.Fatalf("filter disable: %v", out["status"])
	}

	if filter, fga, _ := m3b9Raw(t, st); filter || !fga {
		t.Fatalf("raw after disable: filter %t fga %t", filter, fga)
	}

	wp3Idempotent(t, "M3b.9", "mcp-proxy", "filter-tools-list", "disable", st)

	wp3Confirm(t, "M3b.9", "mcp-proxy", "fga", "disable", st)
	wp3Refused(t, "M3b.9", 6, "mcp-proxy", "filter-tools-list", "enable", st)
}

// M3b.10 (R2-C18, OAuth test-connection): a control-plane discovery of a
// loopback URL names --discover-locally; import --endpoint stores the
// address the control plane reaches (test-connection then succeeds through
// it); an OAuth client is stored (authType oauth2, secret never printed)
// and test-connection and resync reuse it (token requests counted); reruns
// exit 6; teardown.
func TestM3b10_ImportEndpointAndOAuthClient(t *testing.T) {
	requireWrite(t)

	p := runPrefix()

	up := mcpfake.New(mcpfake.Options{Name: p + "ep", Tools: 2})
	defer up.Close()

	_, mark := wp3Writes(t, 0)
	if r := wp3Run(t, "M3b.10", "mcp-server", "import", "--url", up.URL+"/mcp", "--name", p+"ep"); r.Code != 7 || !strings.Contains(r.Stderr, "--discover-locally") {
		t.Fatalf("control-plane discovery of a loopback URL: exit %d, hint %t", r.Code, strings.Contains(r.Stderr, "--discover-locally"))
	}

	if n := wp3PersistingWrites(t, mark); n != 0 {
		t.Fatalf("%d persisting write(s) after a failed discovery", n)
	}

	alias := strings.Replace(up.URL, "127.0.0.1", stackHostAlias(), 1) + "/mcp"
	args := []string{"mcp-server", "import", "--url", up.URL + "/mcp", "--discover-locally", "--endpoint", alias, "--name", p + "ep"}

	srv := wp3OK(t, "M3b.10", args...)
	sid := m3b10Own(t, srv)

	if ext := m3b10Ext(t, sid); ext["endpoint"] != alias {
		t.Fatal("the server does not store the --endpoint URL")
	}

	before := len(up.Methods())
	if out := wp3OK(t, "M3b.10", "mcp-server", "test-connection", "--server", sid); out["status"] != "reachable" || out["tools"] != float64(2) || len(up.Methods()) == before {
		t.Fatalf("test-connection through the stored endpoint: %v", out["status"])
	}

	wp3Refused(t, "M3b.10", 6, args...)
	m3b10Delete(t, sid, wp3Str(srv, "sourceId"))

	m3b10OAuth(t)

	for _, h := range up.AuthorizationHeaders() {
		if liveToken != "" && strings.Contains(h, liveToken) {
			t.Fatal("the Gravitee PAT reached the upstream")
		}
	}
}

func m3b10OAuth(t *testing.T) {
	t.Helper()

	p := runPrefix()
	secret := wp3Synthetic("oauthsecret")

	up := mcpfake.New(mcpfake.Options{Name: p + "oa", Tools: 2, OAuthClientID: "dr-e2e-client", OAuthClientSecret: secret})
	defer up.Close()

	base := strings.Replace(up.URL, "127.0.0.1", stackHostAlias(), 1)
	args := []string{"mcp-server", "import", "--url", base + "/mcp", "--name", p + "oa", "--oauth-client-id", "dr-e2e-client",
		"--oauth-token-url", base + mcpfake.TokenPath, "--oauth-scope", "read", "--oauth-client-secret-stdin"}

	plan := wp3StdinOK(t, "M3b.10", secret+"\n", append(args, "--dry-run")...)
	if plan["kind"] != "Plan" || len(up.TokenRequests()) != 0 || len(up.Methods()) != 0 || strings.Contains(fmtJSON(plan), secret) {
		t.Fatalf("OAuth import --dry-run: kind %v, %d token request(s), %d upstream call(s)", plan["kind"], len(up.TokenRequests()), len(up.Methods()))
	}

	// The host alias is plain http off this machine: the plan warns that the
	// client secret and the credential travel unencrypted (review SEC-WP3R2-05).
	if n := strings.Count(wp3Notes(plan), "is plain http to a host that is not loopback"); n != 2 {
		t.Fatalf("OAuth import over plain http: %d warning(s), want 2 (token URL, endpoint)", n)
	}

	r := runCLIStdin(t, "M3b.10", secret+"\n", append(append([]string{"ai"}, args...), "-o", "json")...)
	if r.Code != 0 || strings.Contains(r.Stdout+r.Stderr, secret) {
		t.Fatalf("OAuth import: exit %d, secret printed %t", r.Code, strings.Contains(r.Stdout+r.Stderr, secret))
	}

	var srv map[string]any
	_ = json.Unmarshal([]byte(r.Stdout), &srv)

	sid := m3b10Own(t, srv)

	if len(up.TokenRequests()) == 0 {
		t.Fatal("the control plane fetched no token for the discovery")
	}

	if ext := m3b10Ext(t, sid); ext["authType"] != "oauth2" || ext["discoverySecretStored"] != true || ext["oauthClientId"] != "dr-e2e-client" {
		t.Fatalf("stored OAuth client: authType %v, secret stored %v", ext["authType"], ext["discoverySecretStored"])
	}

	if got := wp3OK(t, "M3b.10", "mcp-server", "get", sid); strings.Contains(fmtJSON(got), secret) {
		t.Fatal("mcp-server get prints the client secret")
	}

	tokens := len(up.TokenRequests())
	if out := wp3OK(t, "M3b.10", "mcp-server", "test-connection", "--server", sid); out["status"] != "reachable" || out["tools"] != float64(2) || len(up.TokenRequests()) != tokens+1 {
		t.Fatalf("test-connection with the stored OAuth client: %v, token requests +%d", out["status"], len(up.TokenRequests())-tokens)
	}

	tokens = len(up.TokenRequests())
	if out := wp3Confirm(t, "M3b.10", "mcp-server", "resync", sid); out["status"] != "resynced" || len(up.TokenRequests()) != tokens+1 {
		t.Fatalf("resync with the stored OAuth client: %v, token requests +%d", out["status"], len(up.TokenRequests())-tokens)
	}

	m3b10OAuthRefusals(t, args, secret)
	m3b10Delete(t, sid, wp3Str(srv, "sourceId"))
}

// m3b10OAuthRefusals: the same OAuth import again is exit 6 (name taken),
// a wrong secret is exit 7 at discovery; neither stores anything.
func m3b10OAuthRefusals(t *testing.T, args []string, secret string) {
	t.Helper()

	for _, c := range []struct {
		stdin string
		extra []string
		want  int
	}{{secret, nil, 6}, {"wrong-secret", []string{"--name", runPrefix() + "oabad"}, 7}} {
		_, mark := wp3Writes(t, 0)
		run := append(append(append([]string{"ai"}, args...), c.extra...), "-o", "json")

		if r := runCLIStdin(t, "M3b.10", c.stdin+"\n", run...); r.Code != c.want || wp3PersistingWrites(t, mark) != 0 {
			t.Fatalf("OAuth import refusal: exit %d, want %d", r.Code, c.want)
		}
	}
}

// m3b10Own checks an import result, registers the server with the fence
// (imports answer {server:{id}}) and deletes it at the end if the test
// did not.
func m3b10Own(t *testing.T, srv map[string]any) string {
	t.Helper()

	sid := wp3Str(srv, "id")
	if sid == "" || !strings.HasPrefix(wp3Str(srv, "name"), runPrefix()) {
		t.Fatalf("import: id set %t", sid != "")
	}

	proxy.Register(sid)

	t.Cleanup(func() {
		if code, _ := rawGet(t, gammaBase+"/modules/aim/catalog/mcp-servers/"+url.PathEscape(sid)); code == http.StatusOK {
			code, _ = rawDoJSON(t, http.MethodDelete, gammaBase+"/modules/aim/catalog/mcp-servers/"+url.PathEscape(sid), nil)
			t.Logf("cleanup delete server: %d", code)
		}
	})

	return sid
}

// m3b10Ext reads a server's extensions raw.
func m3b10Ext(t *testing.T, sid string) map[string]any {
	t.Helper()

	_, b := rawGet(t, gammaBase+"/modules/aim/catalog/mcp-servers/"+url.PathEscape(sid))

	var s struct {
		Extensions map[string]any `json:"extensions"`
	}

	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatalf("raw server: %v", err)
	}

	return s.Extensions
}

func m3b10Delete(t *testing.T, sid, src string) {
	t.Helper()

	wp3Confirm(t, "M3b.10", "mcp-server", "delete", sid)
	wp3Gone(t, gammaBase+"/modules/aim/catalog/mcp-servers/"+url.PathEscape(sid))
	wp3Gone(t, gammaBase+"/modules/aim/catalog/sources/"+url.PathEscape(src))
}
