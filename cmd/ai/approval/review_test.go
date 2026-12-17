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

	"gravitee.io/gctl/cmd/ai/observe/leaf/leaftest"
)

// TestCreateRefusesATakenName: the server stores two rules or two
// notifications with one name, so a second create of the same file is
// refused with exit 6 and no POST (review F2).
func TestCreateRefusesATakenName(t *testing.T) {
	ruleList := `{"data":[{"id":"r1","name":"dr-rule"}],"pagination":{"page":1,"perPage":100,"totalCount":1}}`
	notifList := `{"data":[{"id":"n1","name":"dr-notif"}],"pagination":{"page":1,"perPage":100,"totalCount":1}}`

	cases := []struct {
		args  []string
		route leaftest.Route
	}{
		{[]string{"rule", "create", "-f", file(t, `{"name":"dr-rule","enabled":false}`)}, leaftest.R("GET", `approval-rules\?`, ruleList)},
		{[]string{"notification", "create", "-f", file(t, `{"name":"dr-notif","channel":"EMAIL","target":"ops@example.com","events":["HITL_APPROVED"]}`)},
			leaftest.R("GET", `approval-notifications\?`, notifList)},
	}

	for _, c := range cases {
		s := leaftest.New(c.route, leaftest.R("POST", ".", `{"id":"x"}`))

		r := leaftest.Run(t, s, "", false, append([]string{"approval"}, c.args...)...)
		if r.Code() != 6 || len(s.Mutating()) != 0 {
			t.Errorf("%v: exit %d, mutating %v", c.args[:2], r.Code(), s.Mutating())
		}

		if !strings.Contains(r.Stderr, "already exists") {
			t.Errorf("%v: stderr %s", c.args[:2], r.Stderr)
		}
	}

	// A name that only contains the asked one is not a duplicate.
	s := leaftest.New(
		leaftest.R("GET", `approval-rules\?`, strings.Replace(ruleList, `"dr-rule"`, `"dr-rule-2"`, 1)),
		leaftest.R("POST", "approval-rules$", `{"id":"r9","name":"dr-rule","enabled":false}`),
		leaftest.R("GET", "approval-rules/r9$", `{"id":"r9","name":"dr-rule","enabled":false}`),
	)

	if r := leaftest.Run(t, s, "", false, "approval", "rule", "create", "-f", file(t, `{"name":"dr-rule","enabled":false}`)); r.Err != nil {
		t.Fatalf("other name: %v %s", r.Err, r.Stderr)
	}
}

// TestRuleUpdateRefusesUnknownKeys: a typo is exit 2 before any request,
// not a silent "unchanged" (review F3).
func TestRuleUpdateRefusesUnknownKeys(t *testing.T) {
	s := ruleServer(rule)

	r := leaftest.Run(t, s, "", false, "approval", "rule", "update", "r1", "-f", file(t, `{"enable": true}`), "-o", "json")
	if r.Code() != 2 || len(s.Calls()) != 0 || !strings.Contains(r.Stderr, "enable") {
		t.Fatalf("typo: exit %d, calls %v, stderr %s", r.Code(), s.Strings(), r.Stderr)
	}

	for _, args := range [][]string{
		{"notification", "update", "n1", "-f", file(t, `{"enable": true}`)},
	} {
		s = leaftest.New()
		if r = leaftest.Run(t, s, "", false, append([]string{"approval"}, args...)...); r.Code() != 2 || len(s.Calls()) != 0 {
			t.Errorf("%v: exit %d, calls %v", args[:2], r.Code(), s.Strings())
		}
	}
}

// TestEndChecksTheReadBack: a read-back without grant.endedAt is exit 6
// (review F4, claims CMD-readback).
func TestEndChecksTheReadBack(t *testing.T) {
	approved := `{"id":"a1","status":"APPROVED","grant":{"scope":"MINUTES","minutes":5}}`
	s := leaftest.New(leaftest.R("GET", "approvals/a1$", approved), leaftest.R("POST", "_end", approved))

	tok, _ := leaftest.Token(t, s, "", "approval", "end", "a1")

	r := leaftest.Run(t, s, "", false, "approval", "end", "a1", "--confirm", tok, "-o", "json")
	if r.Code() != 6 || len(s.Mutating()) != 1 {
		t.Fatalf("end not observed: exit %d, mutating %v, %s", r.Code(), s.Mutating(), r.Stdout)
	}
}

// TestRuleUpdateEscalatesWiderAccess: an approver or a rule-access entry
// added plans dangerous; one removed, or the same set, does not (review
// SEC-WP12-03).
func TestRuleUpdateEscalatesWiderAccess(t *testing.T) {
	cases := []struct {
		patch string
		tier  string
	}{
		{`{"approvers": [{"type":"USER","id":"u1"},{"type":"USER","id":"u9"}]}`, "dangerous"},
		{`{"ruleAccess": [{"type":"USER","id":"u1"},{"type":"GROUP","id":"g9"}]}`, "dangerous"},
		{`{"approvers": [{"type":"GROUP","id":"u1"}]}`, "dangerous"},
		{`{"approvers": []}`, "write"},
		{`{"ruleAccess": [{"type":"USER","id":"u1"}], "description": "same access"}`, "write"},
	}

	for _, c := range cases {
		_, plan := leaftest.Token(t, ruleServer(rule), "", "approval", "rule", "update", "r1", "-f", file(t, c.patch))
		if plan["tier"] != c.tier {
			t.Errorf("%s: tier %v, want %s (notes %v)", c.patch, plan["tier"], c.tier, plan["notes"])
		}
	}
}

// TestUpdateRefusesTheMask: a read-merge-write body that would send the
// redaction mask back is exit 2 with no PUT; the spec-sanctioned webhook
// target passes (review SEC-WP12-02).
func TestUpdateRefusesTheMask(t *testing.T) {
	withHeader := strings.Replace(rule, `"notifications":{"mode":"DISABLED","destinationIds":[],"destinations":[]}`,
		`"notifications":{"mode":"OVERRIDE","destinations":[{"id":"d1","name":"hook","channel":"WEBHOOK","target":"https://hooks.example.com/x",`+
			`"events":["HITL_APPROVED"],"headers":{"Authorization":"Bearer abcdefghijklmnopqrstuvwxyz0123456789"}}]}`, 1)

	s := leaftest.New(leaftest.R("GET", "approval-rules/r1$", withHeader), leaftest.R("PUT", "approval-rules/r1$", withHeader))

	r := leaftest.Run(t, s, "", false, "approval", "rule", "update", "r1", "-f", file(t, `{"description":"new"}`))
	if r.Code() != 2 || len(s.Mutating()) != 0 || !strings.Contains(r.Stderr, "headers.Authorization") {
		t.Fatalf("masked header: exit %d, mutating %v, stderr %s", r.Code(), s.Mutating(), r.Stderr)
	}

	// A destination whose webhook target the server masks is sent back as
	// read (spec: it keeps the stored URL).
	maskedTarget := strings.Replace(rule, `"notifications":{"mode":"DISABLED","destinationIds":[],"destinations":[]}`,
		`"notifications":{"mode":"OVERRIDE","destinations":[{"id":"d1","name":"hook","channel":"WEBHOOK","target":"https://hooks.example.com/********",`+
			`"events":["HITL_APPROVED"]}]}`, 1)
	updated := strings.Replace(maskedTarget, `"description":"d"`, `"description":"new"`, 1)

	s = leaftest.New(leaftest.Route{Method: "GET", Pattern: "approval-rules/r1$", Bodies: []string{maskedTarget, updated}},
		leaftest.R("PUT", "approval-rules/r1$", updated))
	if r = leaftest.Run(t, s, "", false, "approval", "rule", "update", "r1", "-f", file(t, `{"description":"new"}`)); r.Err != nil || len(s.Mutating()) != 1 {
		t.Fatalf("masked webhook target: %v, mutating %v", r.Err, s.Mutating())
	}

	// Same for a saved notification's target.
	stored := `{"id":"n1","name":"hook","channel":"WEBHOOK","target":"https://hooks.example.com/********","events":["HITL_APPROVED"],"enabled":true,"version":2}`
	renamed := strings.Replace(stored, `"name":"hook"`, `"name":"hook-2"`, 1)

	s = leaftest.New(leaftest.Route{Method: "GET", Pattern: "approval-notifications/n1$", Bodies: []string{stored, renamed}},
		leaftest.R("PUT", "approval-notifications/n1$", renamed))
	if r = leaftest.Run(t, s, "", false, "approval", "notification", "update", "n1", "-f", file(t, `{"name":"hook-2"}`)); r.Err != nil || len(s.Mutating()) != 1 {
		t.Fatalf("notification masked target: %v %s, mutating %v", r.Err, r.Stderr, s.Mutating())
	}

	// A masked target in a create is refused (there is no stored URL to keep).
	s = leaftest.New(leaftest.R("GET", `approval-notifications\?`, emptyPage), leaftest.R("POST", ".", stored))
	if r = leaftest.Run(t, s, "", false, "approval", "notification", "create", "-f",
		file(t, `{"name":"hook","channel":"WEBHOOK","target":"https://hooks.example.com/********","events":["HITL_APPROVED"]}`)); r.Code() != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("masked create: exit %d, mutating %v", r.Code(), s.Mutating())
	}
}
