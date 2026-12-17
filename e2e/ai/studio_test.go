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
	"net/url"
	"strings"
	"testing"
)

// m3b3StudioStandUp is M3b.3: a studio on the M3b.1 server — create with
// one tool, compose a second one (dangerous while FGA is off), turn FGA on
// (a disposable studio, so spike S7 needs no G2), replace the upstream
// credential, turn FGA off and delete it.
func m3b3StudioStandUp(t *testing.T, serverID string, toolIDs []string) {
	t.Helper()

	p := runPrefix()
	aim := gammaBase + "/modules/aim"
	name := p + "st"
	create := []string{"mcp-studio", "create", "--name", name, "--context-path", "/" + name, "--tool", toolIDs[0]}

	st := wp3OK(t, "M3b.3", create...)
	id := wp3Str(st, "id")

	if id == "" || st["tools"] != float64(1) || st["mode"] != "STUDIO" {
		t.Fatalf("studio create: %v", st["status"])
	}

	deleted := false
	wp3Cleanup(t, aim+"/mcp-proxies/"+url.PathEscape(id), &deleted)

	wp3Refused(t, "M3b.3", 6, create...)
	m3b3StudioRefusals(t, id, name, toolIDs)

	compose := []string{"mcp-studio", "compose", id, "--add", toolIDs[1]}
	if r := wp3Run(t, "M3b.3", compose...); r.Code != 2 {
		t.Fatalf("compose --add with FGA off and no token: exit %d, want 2", r.Code)
	}

	if out := wp3Confirm(t, "M3b.3", compose...); out["tools"] != float64(2) {
		t.Fatalf("compose read-back: %v tools", out["tools"])
	}

	wp3Idempotent(t, "M3b.3", compose...)

	fga := wp3OK(t, "M3b.3", "mcp-proxy", "fga", "enable", id)
	if fga["governed"] != true || fga["fgaEnabled"] != true {
		t.Fatalf("fga enable: governed %v", fga["governed"])
	}

	wp3Idempotent(t, "M3b.3", "mcp-proxy", "fga", "enable", id)
	m3b3ComposeWithFGAOn(t, id, toolIDs)

	auth := wp3File(t, "auth.json", map[string]any{"type": "bearer", "token": wp3Synthetic("studio")})

	// Review SEC-WP3-01: a --server that is not a catalog server of this
	// studio is refused before any write.
	for _, bad := range []string{wp3Synthetic("srv"), "3f2a1c4e-0000-4000-8000-00000000abcd"} {
		if r := wp3Run(t, "M3b.3", "mcp-studio", "set-upstream-auth", id, "--server", bad, "-f", auth, "--dry-run"); r.Code != 2 {
			t.Fatalf("set-upstream-auth with an unknown --server: exit %d, want 2", r.Code)
		}
	}
	if out := wp3Confirm(t, "M3b.3", "mcp-studio", "set-upstream-auth", id, "--server", serverID, "-f", auth); out["upstreamAuthType"] != "bearer" {
		t.Fatalf("set-upstream-auth: %v", out["status"])
	}

	m3b3UpstreamAuthTypes(t, id, serverID)
	m3b3UpstreamAuthChecks(t, id, serverID)

	// V-WP3R1-06: fga disable is dangerous; without a token it is exit 2
	// and nothing is written.
	wp3DangerousPlan(t, "M3b.3", "mcp-proxy", "fga", "disable", id)

	if out := wp3Confirm(t, "M3b.3", "mcp-proxy", "fga", "disable", id); out["governed"] != false {
		t.Fatalf("fga disable: governed %v", out["governed"])
	}

	wp3Confirm(t, "M3b.3", "mcp-proxy", "delete", id)
	deleted = true

	wp3Gone(t, aim+"/mcp-proxies/"+url.PathEscape(id))
}

// m3b3UpstreamAuthTypes (O-8): every studio upstream auth type other than
// bearer, live (--no-deploy; the studio is deleted next). Each reads back by
// type on the endpoint of the server's tools with its secret masked; none
// reads back as none (AIM stores no upstreamAuth for it, spike 9013794b).
func m3b3UpstreamAuthTypes(t *testing.T, id, serverID string) {
	t.Helper()

	cases := []map[string]any{
		{"type": "api-key", "apiKeyHeader": "X-Api-Key", "apiKey": wp3Synthetic("st-apikey")},
		{"type": "basic", "username": "dr-e2e-user", "password": wp3Synthetic("st-basic")},
		{"type": "passthrough"},
		{"type": "elicitation-oauth", "authorizeUrl": "https://example.com/oauth/authorize", "tokenUrl": "https://example.com/oauth/token",
			"clientId": "dr-e2e-client", "clientSecret": wp3Synthetic("st-oauth"), "scopes": []string{"read"}},
		{"type": "none"},
	}

	for _, auth := range cases {
		typ, _ := auth["type"].(string)
		file := wp3File(t, "auth-"+typ+".json", auth)

		out := wp3Confirm(t, "M3b.3", "mcp-studio", "set-upstream-auth", id, "--server", serverID, "-f", file, "--no-deploy")
		if out["upstreamAuthType"] != typ || out["status"] != "upstream-auth-updated" {
			t.Fatalf("set-upstream-auth %s: %v / %v", typ, out["status"], out["upstreamAuthType"])
		}

		r := wp3Run(t, "M3b.3", "mcp-proxy", "get", id)
		if r.Code != 0 || strings.Contains(r.Stdout, "dr-e2e-synthetic-") {
			t.Fatalf("get after set-upstream-auth %s: exit %d or a credential is not masked", typ, r.Code)
		}

		assertNoSecrets(t, r.Stdout, r.Stderr)
	}
}
