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

package approval_test

import (
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/approval"
	"gravitee.io/gctl/cmd/ai/observe/leaf/leaftest"
)

// rule is a rule as GET answers it (read-only fields included).
const rule = `{"id":"r1","name":"dr-rule","description":"d","enabled":true,"toolPattern":"refund_order","toolIds":["t1","t2"],
"tools":[{"id":"t1"}],"argumentConditions":[],"approvers":[{"type":"USER","id":"u1","displayName":"someone"}],
"ruleAccess":[{"type":"USER","id":"u1","displayName":"someone"}],"timeToDecideSeconds":300,"timeToRunSeconds":300,
"priority":100,"notifications":{"mode":"DISABLED","destinationIds":[],"destinations":[]},"version":4,"canManage":true,"published":true}`

func ruleServer(after string) *leaftest.Server {
	return leaftest.New(
		leaftest.Route{Method: "GET", Pattern: "approval-rules/r1$", Bodies: []string{rule, after}},
		leaftest.R("PUT", "approval-rules/r1$", after),
	)
}

// TestRuleUpdateEscalation: each change that can remove protection plans
// as dangerous (07 T7); a harmless change stays a write (negative fixture).
func TestRuleUpdateEscalation(t *testing.T) {
	cases := []struct {
		patch string
		tier  string
	}{
		{`{"enabled": false}`, "dangerous"},
		{`{"toolIds": ["t1"]}`, "dangerous"},
		{`{"toolPattern": "refund_*"}`, "dangerous"},
		{`{"argumentConditions": [{"path": "amount", "operator": "GT", "value": "100"}]}`, "dangerous"},
		{`{"description": "clearer words"}`, "write"},
		{`{"toolIds": ["t1", "t2", "t3"]}`, "write"},
		{`{"timeToDecideSeconds": 600}`, "write"},
	}

	for _, c := range cases {
		t.Run(c.patch, func(t *testing.T) {
			_, plan := leaftest.Token(t, ruleServer(rule), "", "approval", "rule", "update", "r1", "-f", file(t, c.patch))
			if plan["tier"] != c.tier {
				t.Fatalf("tier %v, want %s (notes %v)", plan["tier"], c.tier, plan["notes"])
			}

			// A dangerous plan makes no PUT without its token.
			s := ruleServer(rule)
			r := leaftest.Run(t, s, "", false, "approval", "rule", "update", "r1", "-f", file(t, c.patch))

			if c.tier == "dangerous" && (r.Code() != 2 || len(s.Mutating()) != 0) {
				t.Fatalf("dangerous without token: exit %d, mutating %v", r.Code(), s.Mutating())
			}
		})
	}
}

// TestRuleUpdateBodyAndIdempotence: GET → merge → PUT carries the request
// fields, approvers as {type,id} and the current version; the same patch
// against the updated rule makes zero PUTs.
func TestRuleUpdateBodyAndIdempotence(t *testing.T) {
	updated := strings.Replace(strings.Replace(rule, `"description":"d"`, `"description":"new"`, 1), `"version":4`, `"version":5`, 1)
	s := ruleServer(updated)

	r := leaftest.Run(t, s, "", false, "approval", "rule", "update", "r1", "-f", file(t, `{"description":"new","id":"ignored"}`), "-o", "json")
	if r.Err != nil {
		t.Fatalf("%v %s", r.Err, r.Stderr)
	}

	b := s.LastBody(t)
	approvers, _ := b["approvers"].([]any)
	first, _ := approvers[0].(map[string]any)

	if b["version"] != float64(4) || b["description"] != "new" || b["id"] != nil || b["tools"] != nil || b["canManage"] != nil ||
		first["displayName"] != nil || first["id"] != "u1" {
		t.Fatalf("PUT body = %v", b)
	}

	if out := leaftest.JSON(t, r); out["status"] != "updated" || out["version"] != float64(5) {
		t.Fatalf("result = %v", out)
	}

	s = leaftest.New(leaftest.R("GET", "approval-rules/r1$", updated), leaftest.R("PUT", "approval-rules/r1$", updated))

	r = leaftest.Run(t, s, "", false, "approval", "rule", "update", "r1", "-f", file(t, `{"description":"new"}`), "-o", "json")
	if r.Err != nil || len(s.Mutating()) != 0 || leaftest.JSON(t, r)["status"] != "unchanged" {
		t.Fatalf("second run: %v, mutating %v, %s", r.Err, s.Mutating(), r.Stdout)
	}
}

func TestRuleCreateAndDelete(t *testing.T) {
	created := `{"id":"r9","name":"dr-rule","enabled":false,"priority":100,"version":1}`
	s := leaftest.New(leaftest.R("GET", `approval-rules\?`, emptyPage), leaftest.R("POST", "approval-rules$", created), leaftest.R("GET", "approval-rules/r9$", created))

	r := leaftest.Run(t, s, "", false, "approval", "rule", "create", "-f", file(t, `{"name":"dr-rule","enabled":false,"priority":100}`), "-o", "json")
	if r.Err != nil || leaftest.JSON(t, r)["status"] != "created" {
		t.Fatalf("create: %v %s", r.Err, r.Stdout)
	}

	if got := s.Strings(); !strings.HasPrefix(got[0], "GET "+aim+"/approval-rules?") || !strings.Contains(got[0], "q=dr-rule") ||
		got[1] != "POST "+aim+"/approval-rules" || got[2] != "GET "+aim+"/approval-rules/r9" {
		t.Fatalf("calls = %v", got)
	}

	// The server stored something else: exit 6.
	s = leaftest.New(leaftest.R("GET", `approval-rules\?`, emptyPage), leaftest.R("POST", "approval-rules$", created),
		leaftest.R("GET", "approval-rules/r9$", strings.Replace(created, `"enabled":false`, `"enabled":true`, 1)))
	if r = leaftest.Run(t, s, "", false, "approval", "rule", "create", "-f", file(t, `{"name":"dr-rule","enabled":false}`)); r.Code() != 6 {
		t.Fatalf("read-back mismatch: exit %d", r.Code())
	}

	s = leaftest.New(leaftest.R("GET", "approval-rules/r1$", rule), leaftest.R("DELETE", "approval-rules/r1$", ``))
	if r = leaftest.Run(t, s, "", false, "approval", "rule", "delete", "r1"); r.Code() != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("delete without token: exit %d", r.Code())
	}
}

func TestNotificationWrites(t *testing.T) {
	stored := `{"id":"n1","name":"dr-notif","channel":"EMAIL","target":"ops@example.com","events":["HITL_APPROVED"],"enabled":false,"useSystemProxy":false,"version":2}`

	s := leaftest.New(leaftest.R("GET", `approval-notifications\?`, emptyPage), leaftest.R("POST", "approval-notifications$", stored),
		leaftest.R("GET", "approval-notifications/n1$", stored))

	r := leaftest.Run(t, s, "", false, "approval", "notification", "create", "-f",
		file(t, `{"name":"dr-notif","channel":"EMAIL","target":"ops@example.com","events":["HITL_APPROVED"],"enabled":false}`), "-o", "json")
	if r.Err != nil || leaftest.JSON(t, r)["id"] != "n1" {
		t.Fatalf("create: %v %s", r.Err, r.Stdout)
	}

	// Same values: no PUT. A change: one PUT with the version.
	s = leaftest.New(leaftest.R("GET", "approval-notifications/n1$", stored), leaftest.R("PUT", "approval-notifications/n1$", stored))
	if r = leaftest.Run(t, s, "", false, "approval", "notification", "update", "n1", "-f", file(t, `{"enabled":false}`)); r.Err != nil || len(s.Mutating()) != 0 {
		t.Fatalf("no-op update: %v, mutating %v", r.Err, s.Mutating())
	}

	renamed := strings.Replace(stored, `"dr-notif"`, `"dr-notif-2"`, 1)
	s = leaftest.New(leaftest.Route{Method: "GET", Pattern: "approval-notifications/n1$", Bodies: []string{stored, renamed}},
		leaftest.R("PUT", "approval-notifications/n1$", renamed))

	if r = leaftest.Run(t, s, "", false, "approval", "notification", "update", "n1", "-f", file(t, `{"name":"dr-notif-2"}`)); r.Err != nil {
		t.Fatalf("update: %v", r.Err)
	}

	if b := s.LastBody(t); b["version"] != float64(2) || b["name"] != "dr-notif-2" || b["id"] != nil {
		t.Fatalf("PUT body = %v", b)
	}

	s = leaftest.New(leaftest.R("GET", "approval-notifications/n1$", stored), leaftest.R("DELETE", "approval-notifications/n1$", ``))
	if r = leaftest.Run(t, s, "", false, "approval", "notification", "delete", "n1"); r.Code() != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("delete without token: exit %d", r.Code())
	}
}

// TestWebhookTargetNeverPrinted: a webhook URL from the file is registered
// with the scrubber, so a server that echoes it cannot print it.
func TestWebhookTargetNeverPrinted(t *testing.T) {
	hook := "https://hooks.example.com/services/T0/B0/abcdefghijklmnop"
	echo := `{"message":"host of ` + hook + ` is not public","http_status":400}`
	s := leaftest.New(leaftest.R("GET", `approval-notifications\?`, emptyPage), leaftest.E("POST", "approval-notifications$", 400, echo))

	r := leaftest.Run(t, s, "", false, "approval", "notification", "create", "-f",
		file(t, `{"name":"dr-hook","channel":"WEBHOOK","target":"`+hook+`","events":["HITL_APPROVED"]}`), "-o", "json")
	if r.Code() != 7 || len(s.Mutating()) != 1 {
		t.Fatalf("exit %d, mutating %v", r.Code(), s.Mutating())
	}

	if strings.Contains(r.Stdout+r.Stderr, "abcdefghijklmnop") || !strings.Contains(r.Stderr, "not public") {
		t.Fatalf("the webhook URL was printed, or the message lost:\n%s", r.Stderr)
	}
}

func TestRuleRequestShape(t *testing.T) {
	req := approval.RuleRequest(map[string]any{
		"id": "r1", "name": "n", "version": 3, "published": true, "tools": []any{},
		"approvers":     []any{map[string]any{"type": "GROUP", "id": "g1", "displayName": "x"}},
		"notifications": map[string]any{"mode": "INHERIT", "destinationIds": []any{"d1"}, "extra": 1},
	})

	if req["id"] != nil || req["version"] != nil || req["published"] != nil || req["tools"] != nil {
		t.Fatalf("read-only fields kept: %v", req)
	}

	if n, _ := req["notifications"].(map[string]any); n["extra"] != nil || n["mode"] != "INHERIT" {
		t.Fatalf("notifications = %v", req["notifications"])
	}
}
