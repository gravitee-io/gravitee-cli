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
	"net/url"
	"strings"
	"testing"
)

func apimJSON(t *testing.T, id string, args ...string) (Result, map[string]any) {
	t.Helper()

	r := runCLI(t, id, CLIOpts{}, "gctl", append(append([]string{"apim"}, args...), "-o", "json")...)
	m := map[string]any{}
	_ = json.Unmarshal([]byte(r.Stdout), &m)

	return r, m
}

// AF.1 gateway sync, sharding tags and read-back clarity on a run-owned MCP
// proxy: an unknown --tag writes nothing; deploy --wait-gateways (ai and
// apim) reports the gateway sync; the gateway and instance lists read; a
// JWT plan with keys the plugin does not know names the dropped keys.
func TestAF1_GatewaySyncTagsAndReadBack(t *testing.T) {
	requireWrite(t)

	p := runPrefix()
	name := p + "af1"
	aim := gammaBase + "/modules/aim"

	_, mark := wp3Writes(t, 0)
	if r := wp3Run(t, "AF.1", append(m3bProxyBody(name), "--tag", p+"no-such-tag")...); r.Code != 5 {
		t.Fatalf("unknown --tag: exit %d, want 5", r.Code)
	}

	if n, _ := wp3Writes(t, mark); n != 0 {
		t.Fatalf("an unknown --tag forwarded %d write(s)", n)
	}

	created := wp3OK(t, "AF.1", m3bProxyBody(name)...)
	id := wp3Str(created, "id")

	deleted := false // the cleanup deletes the proxy, its plans with it
	wp3Cleanup(t, aim+"/mcp-proxies/"+url.PathEscape(id), &deleted)

	out := wp3OK(t, "AF.1", "mcp-proxy", "deploy", id, "--force", "--wait-gateways", "--timeout", "45s")
	sync, _ := out["gatewaySync"].(map[string]any)

	if sync == nil || sync["apiId"] != id {
		t.Fatalf("mcp-proxy deploy --wait-gateways: no gatewaySync: %v", out)
	}

	t.Logf("ai deploy gateway sync: confirmed=%v reason=%v gateways=%d", sync["confirmed"], sync["reason"], wp3Len(sync["gateways"]))

	if sync["confirmed"] != true {
		t.Fatalf("gateway sync not confirmed on the stack: %v", sync["reason"])
	}

	r, dep := apimJSON(t, "AF.1", "api", "deploy", id, "--wait-gateways", "--timeout", "45s")
	if s, _ := dep["gatewaySync"].(map[string]any); r.Code != 0 || s["confirmed"] != true {
		t.Fatalf("apim api deploy --wait-gateways: exit %d, %v, stderr %.300s", r.Code, dep["gatewaySync"], r.Stderr)
	}

	if r := runCLI(t, "AF.1", CLIOpts{}, "gctl", "apim", "gateway", "list", "--api", id, "-o", "json"); r.Code != 0 || !strings.Contains(r.Stdout, `"deploysApi": true`) {
		t.Fatalf("gateway list --api: exit %d\n%.400s", r.Code, r.Stdout)
	}

	if r := runCLI(t, "AF.1", CLIOpts{}, "gctl", "apim", "instance", "list"); r.Code != 0 || !strings.Contains(r.Stdout, "HEARTBEAT") {
		t.Fatalf("instance list: exit %d\n%.400s", r.Code, r.Stdout)
	}

	jwt := wp3File(t, "jwt.json", map[string]any{
		"signature": "RSA_RS256", "publicKeyResolver": "JWKS_URL", "resolverParameter": "https://am.example.com/oidc/.well-known/jwks.json",
		"extractClaims": true, "followRedirects": false, "connectTimeout": 2000,
	})

	pr := wp3Run(t, "AF.1", "plan", "create", "--api", id, "--name", p+"jwt", "--security", "jwt", "--config-file", jwt)
	t.Logf("plan create with unknown JWT keys: exit %d: %.400s", pr.Code, pr.Stderr)

	if pr.Code == 6 && !strings.Contains(pr.Stderr, "the server dropped security.configuration.") {
		t.Fatalf("read-back mismatch without the dropped keys: %.400s", pr.Stderr)
	}

	if pr.Code != 0 && pr.Code != 6 {
		t.Fatalf("plan create: exit %d", pr.Code)
	}

	// The default deny of the dry decision is labelled as such.
	ck := wp3Run(t, "AF.1", "authz", "check", "--principal", `User::"`+p+`nobody"`, "--action", p+"tool",
		"--resource", `MCPTool::"`+p+`tool"`, "--expect", "FORBID")
	if ck.Code != 0 || !strings.Contains(ck.Stdout, `"defaultDeny": true`) {
		t.Fatalf("authz check default deny: exit %d\n%.400s %.300s", ck.Code, ck.Stdout, ck.Stderr)
	}
}
