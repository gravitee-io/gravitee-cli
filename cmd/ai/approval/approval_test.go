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
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/observe/leaf/leaftest"
)

const aim = "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim"

const page = `{"data":[{"id":"a1","status":"PENDING","toolName":"t","rule":{"name":"r"}},{"id":"a2","status":"EXPIRED"}],` +
	`"pagination":{"page":1,"perPage":10,"totalCount":2}}`

func TestReadRoutes(t *testing.T) {
	cases := []struct {
		args  []string
		route leaftest.Route
		want  string
	}{
		{[]string{"list", "--status", "PENDING,EXPIRED", "--api", "api 1", "--decidable"}, leaftest.R("GET", "approvals", page),
			"GET " + aim + "/approvals?apiId=api+1&decidable=true&page=1&perPage=10&status=PENDING&status=EXPIRED"},
		{[]string{"get", "a1"}, leaftest.R("GET", "approvals/a1", `{"id":"a1"}`), "GET " + aim + "/approvals/a1"},
		{[]string{"rule", "list", "--search", "refund_*"}, leaftest.R("GET", "approval-rules", page),
			"GET " + aim + "/approval-rules?page=1&perPage=10&q=refund_%2A"},
		{[]string{"rule", "get", "r1"}, leaftest.R("GET", "approval-rules/r1", `{"id":"r1"}`), "GET " + aim + "/approval-rules/r1"},
		{[]string{"rule", "info", "--capabilities"}, leaftest.R("GET", "_capabilities", `{"canManageBroadRules":true}`),
			"GET " + aim + "/approval-rules/_capabilities"},
		{[]string{"rule", "info", "--saved-notifications"}, leaftest.R("GET", "_saved", page), "GET " + aim + "/approval-rules/_saved-notifications?page=1&perPage=10"},
		{[]string{"rule", "info", "--catalog-tools", "--page", "2"}, leaftest.R("GET", "_catalog", page), "GET " + aim + "/approval-rules/_catalog-tools?page=2&perPage=10"},
		{[]string{"notification", "list"}, leaftest.R("GET", "approval-notifications", page), "GET " + aim + "/approval-notifications?page=1&perPage=10"},
		{[]string{"notification", "get", "n1"}, leaftest.R("GET", "notifications/n1", `{"id":"n1"}`), "GET " + aim + "/approval-notifications/n1"},
		{[]string{"notification", "capabilities"}, leaftest.R("GET", "_capabilities", `{"emailEnabled":false}`),
			"GET " + aim + "/approval-notifications/_capabilities"},
	}

	for _, c := range cases {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			s := leaftest.New(c.route)

			r := leaftest.Run(t, s, "", false, append(append([]string{"approval"}, c.args...), "-o", "json")...)
			if r.Err != nil {
				t.Fatalf("%v %s", r.Err, r.Stderr)
			}

			if got := s.Strings(); len(got) != 1 || got[0] != c.want {
				t.Fatalf("calls %v, want %s", got, c.want)
			}
		})
	}
}

func TestRefusalsBeforeAnyCall(t *testing.T) {
	for _, args := range [][]string{
		{"list", "--status", "WAITING"},
		{"list", "--decidable", "--active-grant"},
		{"list", "--page", "0"},
		{"rule", "info"},
		{"rule", "info", "--capabilities", "--catalog-tools"},
		{"decide", "a1"},
		{"decide", "a1", "--approve", "--deny"},
		{"decide", "a1", "--deny"},
		{"decide", "a1", "--approve", "--validity", "2000m"},
		{"decide", "a1", "--approve", "--validity", "forever"},
		{"export"},
		{"export", "-f", "-"},
	} {
		s := leaftest.New()
		if r := leaftest.Run(t, s, "", false, append([]string{"approval"}, args...)...); r.Code() != 2 || len(s.Calls()) != 0 {
			t.Errorf("%v: exit %d, calls %v (%v)", args, r.Code(), s.Strings(), r.Err)
		}
	}
}

func TestLicenceMissingIsExit8(t *testing.T) {
	missing := `{"message":"feature.missing: gamma-aim-hitl","technicalCode":"feature.missing","http_status":403}`

	s := leaftest.New(leaftest.E("GET", "approvals", 403, missing))
	if r := leaftest.Run(t, s, "", false, "approval", "list"); r.Code() != 8 {
		t.Fatalf("list: exit %d, want 8", r.Code())
	}

	s = leaftest.New(leaftest.R("GET", `approval-rules\?`, emptyPage), leaftest.E("POST", "approval-rules$", 403, missing))
	if r := leaftest.Run(t, s, "", false, "approval", "rule", "create", "-f", file(t, `{"name":"r"}`)); r.Code() != 8 {
		t.Fatalf("create: exit %d, want 8", r.Code())
	}

	// A plain 403 (no permission) stays exit 4.
	s = leaftest.New(leaftest.E("GET", "approvals", 403, `{"message":"denied","http_status":403}`))
	if r := leaftest.Run(t, s, "", false, "approval", "list"); r.Code() != 4 {
		t.Fatalf("plain 403: exit %d, want 4", r.Code())
	}
}

// emptyPage is an AIM list answer with no item.
const emptyPage = `{"data":[],"pagination":{"page":1,"perPage":100,"totalCount":0}}`

func file(t *testing.T, body string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "body.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

// TestExport: a new 0600 file, stdout carries only {path,bytes,rows}; an
// existing file needs --force; a symbolic link is refused before any call.
func TestExport(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "export.json")
	rows := `[{"id":"a1","decision":"APPROVE","decidedBy":"u1"},{"id":"a2"}]`

	s := leaftest.New(leaftest.R("GET", "_export", rows))

	r := leaftest.Run(t, s, "", false, "approval", "export", "-f", out, "--status", "REJECTED", "-o", "json")
	if r.Err != nil {
		t.Fatal(r.Err)
	}

	if got := s.Strings(); got[0] != "GET "+aim+"/approvals/_export?format=json&status=REJECTED" {
		t.Fatalf("calls = %v", got)
	}

	res := leaftest.JSON(t, r)
	if res["rows"] != float64(2) || res["path"] != out || strings.Contains(r.Stdout, "decidedBy") {
		t.Fatalf("result = %s", r.Stdout)
	}

	info, err := os.Stat(out)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %v (%v)", info.Mode(), err)
	}

	s = leaftest.New(leaftest.R("GET", "_export", rows))
	if r = leaftest.Run(t, s, "", false, "approval", "export", "-f", out); r.Code() != 2 || len(s.Calls()) != 0 {
		t.Fatalf("existing file: exit %d, calls %v", r.Code(), s.Strings())
	}

	if r = leaftest.Run(t, s, "", false, "approval", "export", "-f", out, "--force"); r.Err != nil {
		t.Fatalf("--force: %v", r.Err)
	}

	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(out, link); err != nil {
		t.Skip("no symlinks here")
	}

	s = leaftest.New(leaftest.R("GET", "_export", rows))
	if r = leaftest.Run(t, s, "", false, "approval", "export", "-f", link, "--force"); r.Code() != 2 || len(s.Calls()) != 0 {
		t.Fatalf("symlink: exit %d, calls %v", r.Code(), s.Strings())
	}
}

const pending = `{"id":"a1","status":"PENDING","canDecide":true}`

// TestDecide: --deny is a write (no token needed on an unprotected
// context); --approve is dangerous (07 T6a) and needs the plan's token.
func TestDecide(t *testing.T) {
	s := leaftest.New(
		leaftest.Route{Method: "GET", Pattern: "approvals/a1$", Bodies: []string{pending, `{"id":"a1","status":"REJECTED"}`}},
		leaftest.R("POST", "_decide", `{}`),
	)

	r := leaftest.Run(t, s, "", false, "approval", "decide", "a1", "--deny", "--reason", "freeze", "-o", "json")
	if r.Err != nil {
		t.Fatalf("deny: %v %s", r.Err, r.Stderr)
	}

	if b := s.LastBody(t); b["verdict"] != "REJECT" || b["reason"] != "freeze" {
		t.Fatalf("deny body = %v", b)
	}

	if out := leaftest.JSON(t, r); out["status"] != "rejected" || out["status"] == nil {
		t.Fatalf("deny result = %v", out)
	}

	// --approve without a token: only the plan's GET, exit 2.
	s = leaftest.New(leaftest.R("GET", "approvals/a1$", pending), leaftest.R("POST", "_decide", `{}`))
	if r = leaftest.Run(t, s, "", false, "approval", "decide", "a1", "--approve"); r.Code() != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("approve without token: exit %d, mutating %v", r.Code(), s.Mutating())
	}

	tok, plan := leaftest.Token(t, s, "", "approval", "decide", "a1", "--approve", "--validity", "30m")
	if plan["tier"] != "dangerous" {
		t.Fatalf("approve tier = %v", plan["tier"])
	}

	s = leaftest.New(
		leaftest.Route{Method: "GET", Pattern: "approvals/a1$", Bodies: []string{pending, `{"id":"a1","status":"APPROVED"}`}},
		leaftest.R("POST", "_decide", `{}`),
	)

	r = leaftest.Run(t, s, "", false, "approval", "decide", "a1", "--approve", "--validity", "30m", "--confirm", tok, "-o", "json")
	if r.Err != nil {
		t.Fatalf("approve: %v %s", r.Err, r.Stderr)
	}

	got, _ := json.Marshal(s.LastBody(t))
	if string(got) != `{"validity":{"minutes":30,"scope":"TIMED"},"verdict":"APPROVE"}` {
		t.Fatalf("approve body = %s", got)
	}

	// Not pending: exit 6, no POST.
	s = leaftest.New(leaftest.R("GET", "approvals/a1$", `{"id":"a1","status":"EXPIRED"}`))
	if r = leaftest.Run(t, s, "", false, "approval", "decide", "a1", "--deny", "--reason", "x"); r.Code() != 6 || len(s.Mutating()) != 0 {
		t.Fatalf("expired: exit %d, mutating %v", r.Code(), s.Mutating())
	}

	// The read-back disagrees with the verdict: exit 6.
	s = leaftest.New(leaftest.R("GET", "approvals/a1$", pending), leaftest.R("POST", "_decide", `{}`))
	if r = leaftest.Run(t, s, "", false, "approval", "decide", "a1", "--deny", "--reason", "x"); r.Code() != 6 {
		t.Fatalf("read-back still pending: exit %d", r.Code())
	}
}

func TestEnd(t *testing.T) {
	approved := `{"id":"a1","status":"APPROVED","grant":{"scope":"MINUTES","minutes":5}}`
	ended := `{"id":"a1","status":"APPROVED","grant":{"scope":"MINUTES","minutes":5,"endedAt":"2026-12-15T10:00:00Z"}}`
	s := leaftest.New(leaftest.Route{Method: "GET", Pattern: "approvals/a1$", Bodies: []string{approved, approved, approved, ended}}, leaftest.R("POST", "_end", `{}`))
	if r := leaftest.Run(t, s, "", false, "approval", "end", "a1"); r.Code() != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("end without token: exit %d", r.Code())
	}

	tok, _ := leaftest.Token(t, s, "", "approval", "end", "a1")

	r := leaftest.Run(t, s, "", false, "approval", "end", "a1", "--confirm", tok, "-o", "json")
	if r.Err != nil || leaftest.JSON(t, r)["status"] != "ended" {
		t.Fatalf("end: %v %s", r.Err, r.Stdout)
	}

	if got := s.Mutating(); len(got) != 1 || got[0] != "POST "+aim+"/approvals/a1/_end" {
		t.Fatalf("mutating = %v", got)
	}

	// A re-run on the ended grant sends nothing, with or without a token.
	s = leaftest.New(leaftest.R("GET", "approvals/a1$", ended), leaftest.R("POST", "_end", `{}`))
	for _, extra := range [][]string{{}, {"--confirm", tok}} {
		r = leaftest.Run(t, s, "", false, append([]string{"approval", "end", "a1", "-o", "json"}, extra...)...)
		if r.Err != nil || leaftest.JSON(t, r)["status"] != "unchanged" || len(s.Mutating()) != 0 {
			t.Fatalf("re-run %v: %v, mutating %v, %s", extra, r.Err, s.Mutating(), r.Stdout)
		}
	}
}

// TestDecideTokenSurvivesServerTime: the approval's serverTime changes on
// every read; a --dry-run token must still confirm the same decision
// (found live by O12.6).
func TestDecideTokenSurvivesServerTime(t *testing.T) {
	at := func(ts string) string {
		return `{"id":"a1","status":"PENDING","canDecide":true,"serverTime":"` + ts + `"}`
	}

	s := leaftest.New(
		leaftest.Route{Method: "GET", Pattern: "approvals/a1$", Bodies: []string{
			at("2026-12-14T10:00:00Z"), at("2026-12-14T10:00:05Z"), `{"id":"a1","status":"APPROVED","serverTime":"2026-12-14T10:00:06Z"}`,
		}},
		leaftest.R("POST", "_decide", `{}`),
	)

	tok, _ := leaftest.Token(t, s, "", "approval", "decide", "a1", "--approve")

	if r := leaftest.Run(t, s, "", false, "approval", "decide", "a1", "--approve", "--confirm", tok, "-o", "json"); r.Err != nil {
		t.Fatalf("the token no longer matches: %v %s", r.Err, r.Stderr)
	}

	// A real change (another status) still invalidates the token.
	s = leaftest.New(leaftest.Route{Method: "GET", Pattern: "approvals/a1$", Bodies: []string{at("x"), `{"id":"a1","status":"PENDING","canDecide":false}`}})
	tok, _ = leaftest.Token(t, s, "", "approval", "decide", "a1", "--approve")

	if r := leaftest.Run(t, s, "", false, "approval", "decide", "a1", "--approve", "--confirm", tok); r.Code() != 6 || len(s.Mutating()) != 0 {
		t.Fatalf("changed approval: exit %d, mutating %v", r.Code(), s.Mutating())
	}
}
