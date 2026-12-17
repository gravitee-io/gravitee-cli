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

package client_test

import (
	"errors"
	"net/http"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
)

const (
	aimBase = "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim"
	esmBase = "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/esm/kafka-explorer"
	v2Base  = "/management/v2/organizations/DEFAULT/environments/DEFAULT"
)

// deniedGETs is every route of the 07 §11 deny-list, as the 4.14.3 specs and
// routes-from-bytecode name them, each with the rule expected to refuse it.
var deniedGETs = map[string]string{
	aimBase + "/ai-workspaces/ws-1/users/sub-1/api-key":                   "member-api-key",
	v2Base + "/apis/api-1/subscriptions/sub-1/api-keys":                   "subscription-api-keys",
	"/management/v2/environments/DEFAULT/apis/a/subscriptions/s/api-keys": "subscription-api-keys",
	aimBase + "/llm-proxies/api-1/subscriptions/sub-1/api-keys":           "subscription-api-keys",
	aimBase + "/mcp-proxies/api-1/_export":                                "aim-export",
	aimBase + "/llm-proxies/api-1/_export":                                "aim-export",
	aimBase + "/a2a-proxies/api-1/_export":                                "aim-export",
	aimBase + "/catalog/mcp-servers/srv-1/_export":                        "aim-export",
	aimBase + "/mcp-proxies/api-1/subscriptions/_export":                  "aim-export",
	aimBase + "/llm-proxies/api-1/subscriptions/_export":                  "aim-export",
	aimBase + "/a2a-proxies/api-1/subscriptions/_export":                  "aim-export",
	aimBase + "/approvals/_export":                                        "aim-export",
	aimBase + "/ai-workspaces/ws-1/spend/members/_export":                 "aim-export",
	v2Base + "/apis/api-1/spec-gen/_start":                                "spec-gen-start",
	"/management/v2/environments/DEFAULT/apis/api-1/spec-gen/_start":      "spec-gen-start",
	esmBase + "/tail-messages":                                            "esm-tail-messages",
}

// TestGuardDeniesSecretEgressGETs: every deny-listed GET is refused before
// any request is sent, and the refusal is exit 4 (FORBIDDEN).
func TestGuardDeniesSecretEgressGETs(t *testing.T) {
	rec := client.NewRecordingClient(nil)
	g := client.NewReadOnlyGuard(rec, client.ROPostAllowList)

	for p, rule := range deniedGETs {
		if got := client.DeniedBy(p); got != rule {
			t.Errorf("DeniedBy(%s) = %q, want %q", p, got, rule)
		}

		_, err := g.Get(p)

		var guardErr *client.GuardError
		if !errors.As(err, &guardErr) || guardErr.Method != http.MethodGet {
			t.Errorf("GET %s: err = %v, want GuardError", p, err)

			continue
		}

		if code := clierr.Classify(err).ExitCode(); code != 4 {
			t.Errorf("GET %s: exit %d, want 4", p, code)
		}
	}

	if calls := rec.Calls(); len(calls) != 0 {
		t.Fatalf("inner client saw %v; a denied GET must never be sent", calls)
	}
}

// TestGuardDenyListResistsSpellings: case, queries, trailing slashes, path
// parameters, sub-paths, dot segments and percent encoding (once and twice)
// do not get a deny-listed route through.
func TestGuardDenyListResistsSpellings(t *testing.T) {
	for _, p := range []string{
		aimBase + "/mcp-proxies/api-1/_EXPORT",
		aimBase + "/MCP-PROXIES/api-1/_export",
		aimBase + "/mcp-proxies/api-1/_export?format=json",
		aimBase + "/mcp-proxies/api-1/_export#x",
		aimBase + "/mcp-proxies/api-1/_export/",
		aimBase + "/mcp-proxies/api-1/_export;jsessionid=1",
		aimBase + "/mcp-proxies/api-1/_export/definition",
		aimBase + "//approvals//_export",
		aimBase + "/mcp-proxies/api-1/x/../_export",
		aimBase + "/mcp-proxies/api-1/x/..;/_export",
		aimBase + "/mcp-proxies/api-1%2F_export",
		aimBase + "/mcp-proxies/api-1/x%2F..%2F_export",
		aimBase + "/mcp-proxies/api-1/%5F%65xport",
		aimBase + "/mcp-proxies/api-1/%255Fexport",
		aimBase + `/mcp-proxies/api-1\_export`,
		aimBase + "/ai-workspaces/ws-1/users/sub-1/api-key/",
		aimBase + "/ai-workspaces/ws-1/users/sub-1/API-KEY",
		v2Base + "/apis/api-1/subscriptions/sub-1/api-keys/key-1",
		v2Base + "/apis/api-1/subscriptions/sub-1/api-keys?page=1&perPage=10",
		v2Base + "/apis/api-1/subscriptions/sub-1/./api-keys",
		v2Base + "/apis/api-1/spec-gen/_start?x=1",
		v2Base + "/apis/api-1/spec-gen/./_start",
		esmBase + "/tail-messages?topic=t",
		esmBase + "/x/../tail-messages",
	} {
		if !client.GetDenied(p) {
			t.Errorf("GET %s is not denied", p)
		}
	}
}

// TestGuardDenyListKeepsOrdinaryReads: the deny-list is exact enough that
// the reads gctl-ro needs still go through (over-blocking breaks agents).
func TestGuardDenyListKeepsOrdinaryReads(t *testing.T) {
	allowed := []string{
		aimBase + "/mcp-proxies/api-1",
		aimBase + "/mcp-proxies?page=1&perPage=10",
		aimBase + "/mcp-proxies/api-1/subscriptions",
		aimBase + "/mcp-proxies/api-1/subscriptions/sub-1",
		aimBase + "/ai-workspaces/ws-1/users",
		aimBase + "/ai-workspaces/ws-1/users/sub-1",
		aimBase + "/ai-workspaces/ws-1/users/sub-1/api-key-settings",
		aimBase + "/ai-workspaces/ws-1/spend/members",
		aimBase + "/approvals",
		aimBase + "/catalog/mcp-servers/srv-1",
		aimBase + "/catalog/mcp-servers/my_export",
		v2Base + "/apis/api-1",
		v2Base + "/apis/api-1/_export/definition",
		v2Base + "/apis/api-1/spec-gen/_state",
		v2Base + "/apis/api-1/subscriptions/sub-1",
		v2Base + "/apis/api-1/subscriptions/sub-1/api-keys-count",
		esmBase + "/connections",
		esmBase + "/tail-messages-config",
		"/management/organizations/DEFAULT/environments/DEFAULT/applications",
	}

	rec := client.NewRecordingClient(nil)
	g := client.NewReadOnlyGuard(rec, client.ROPostAllowList)

	for _, p := range allowed {
		if _, err := g.Get(p); err != nil {
			t.Errorf("GET %s refused: %v", p, err)
		}
	}

	if got := len(rec.Calls()); got != len(allowed) {
		t.Fatalf("inner client saw %d GETs, want %d", got, len(allowed))
	}
}

// TestDenyListRulesAreAnchored: an unanchored rule would match far more than
// its route (or, as a prefix, miss the decoded forms), so every rule must be
// anchored at both ends.
func TestDenyListRulesAreAnchored(t *testing.T) {
	seen := map[string]bool{}

	for _, rule := range client.ROGetDenyList {
		if !client.Anchored(rule.Pattern) {
			t.Errorf("deny rule %s is not anchored: %s", rule.Name, rule.Pattern)
		}

		if rule.Name == "" || seen[rule.Name] {
			t.Errorf("deny rule name %q is empty or repeated", rule.Name)
		}

		seen[rule.Name] = true
	}

	for _, want := range []string{"member-api-key", "subscription-api-keys", "aim-export", "spec-gen-start", "esm-tail-messages"} {
		if !seen[want] {
			t.Errorf("deny rule %s is missing (07 §11)", want)
		}
	}
}
