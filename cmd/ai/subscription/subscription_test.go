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

package subscription_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"gravitee.io/gctl/cmd/ai/subscription"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/aiop/aioptest"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/redact"
)

const (
	api     = "a1"
	apiP    = aioptest.V2Base + "/apis/a1"
	subsP   = aioptest.AIMBase + "/mcp-proxies/a1/subscriptions"
	keysP   = aioptest.V2Base + "/apis/a1/subscriptions/s1/api-keys"
	plansP  = aioptest.AIMBase + "/mcp-proxies/a1/plans"
	keyVal  = "7d0f6a4e-canary-api-key-value-0001"
	keyVal2 = "8e1a7b5f-canary-api-key-value-0002"
)

// subStore is a stateful fake of one MCP proxy's subscription s1.
type subStore struct {
	sub  map[string]any
	keys []map[string]any
	mu   sync.Mutex
	lie  bool
	// failRoute answers failStatus on GET (errors class), before any route.
	failRoute  string
	failStatus int
	// p1Validation overrides the validation of plan p1 (default AUTO).
	p1Validation string
	// others are more subscriptions of the API, listed after s1; hidden
	// ones are not listed but the transfer route sees them (a race).
	others, hidden []map[string]any
}

func newStore(status string) *subStore {
	return &subStore{
		sub: map[string]any{"id": "s1", "status": status, "planId": "p1", "applicationId": "app1", "applicationName": "app"},
		keys: []map[string]any{
			{"id": "k1", "key": keyVal, "createdAt": "2026-01-01T00:00:00Z", "revoked": false, "expired": false},
		},
	}
}

func (s *subStore) detail() string {
	d := map[string]any{}
	for k, v := range s.sub {
		d[k] = v
	}

	var ks []map[string]any
	for _, k := range s.keys {
		ks = append(ks, map[string]any{"id": k["id"], "key": k["key"], "createdAt": k["createdAt"]})
	}

	d["apiKeys"] = ks
	b, _ := json.Marshal(d)

	return string(b)
}

func (s *subStore) server() *aioptest.Server {
	srv := aioptest.New()
	if s.failRoute != "" {
		srv.Status("GET", s.failRoute, s.failStatus, fmt.Sprintf(`{"message":"x","http_status":%d}`, s.failStatus))
	}

	srv.JSON("GET", apiP, `{"id":"a1","type":"MCP_PROXY"}`)
	srv.Handle("GET", plansP, func(string, []byte) (int, string) {
		s.mu.Lock()
		defer s.mu.Unlock()

		v1 := s.p1Validation
		if v1 == "" {
			v1 = "AUTO"
		}

		// p8 has no validation (the server stores such a plan as MANUAL).
		return 200, `[{"id":"p1","status":"PUBLISHED","validation":"` + v1 + `","security":{"type":"API_KEY"}},` +
			`{"id":"p2","status":"PUBLISHED","validation":"AUTO","security":{"type":"API_KEY"}},` +
			`{"id":"p3","status":"STAGING"},{"id":"p4","status":"DEPRECATED"},` +
			`{"id":"p5","status":"PUBLISHED","validation":"MANUAL","security":{"type":"API_KEY"}},` +
			`{"id":"p6","status":"PUBLISHED","validation":"AUTO","security":{"type":"KEY_LESS"}},` +
			`{"id":"p8","status":"PUBLISHED","security":{"type":"API_KEY"}}]`
	})
	srv.Handle("GET", subsP+`\?.*`, func(path string, _ []byte) (int, string) {
		s.mu.Lock()
		defer s.mu.Unlock()

		content := []any{s.sub}
		for _, o := range s.others {
			content = append(content, o)
		}

		b, _ := json.Marshal(map[string]any{"content": content, "totalElements": len(content), "pageElements": len(content), "pageNumber": 0})

		return 200, string(b)
	})
	srv.Handle("GET", subsP+"/s1", func(string, []byte) (int, string) {
		s.mu.Lock()
		defer s.mu.Unlock()

		return 200, s.detail()
	})
	srv.Handle("POST", subsP, func(_ string, body []byte) (int, string) {
		var b map[string]string
		_ = json.Unmarshal(body, &b)

		s.mu.Lock()
		defer s.mu.Unlock()

		s.sub = map[string]any{"id": "s1", "status": "ACCEPTED", "planId": b["planId"], "applicationId": b["applicationId"]}
		if s.lie {
			s.sub["planId"] = "p2"
		}

		return 201, `{"id":"s1","status":"ACCEPTED"}`
	})

	moves := map[string]string{"_accept": "ACCEPTED", "_reject": "REJECTED", "_pause": "PAUSED", "_resume": "ACCEPTED", "_close": "CLOSED"}
	for action, to := range moves {
		srv.Handle("POST", subsP+"/s1/"+action, func(string, []byte) (int, string) {
			s.mu.Lock()
			defer s.mu.Unlock()

			if !s.lie {
				s.sub["status"] = to
			}

			if to == "CLOSED" && !s.lie {
				for _, k := range s.keys {
					if k["expired"] != true {
						k["revoked"] = true
					}
				}
			}

			return 200, s.detail()
		})
	}

	srv.Handle("POST", subsP+"/s1/_transfer", func(_ string, body []byte) (int, string) {
		var b map[string]string
		_ = json.Unmarshal(body, &b)
		s.mu.Lock()
		defer s.mu.Unlock()

		// 4.14.3: the application's PENDING/ACCEPTED/PAUSED subscription
		// on the target plan refuses the transfer.
		for _, o := range append(append([]map[string]any{}, s.others...), s.hidden...) {
			if o["planId"] == b["planId"] && o["applicationId"] == s.sub["applicationId"] &&
				slices.Contains([]any{"PENDING", "ACCEPTED", "PAUSED"}, o["status"]) {
				return 400, `{"message":"The application is already subscribed to the plan","technicalCode":"plan.subscribed","httpStatus":400}`
			}
		}

		if !s.lie {
			s.sub["planId"] = b["planId"]
		}

		return 200, `{}`
	})
	srv.Handle("POST", subsP+"/s1/_change_end_date", func(_ string, body []byte) (int, string) {
		var b map[string]string
		_ = json.Unmarshal(body, &b)
		s.mu.Lock()
		if !s.lie {
			s.sub["endingAt"] = strings.Replace(b["endingAt"], "Z", ".000Z", 1)
		}
		s.mu.Unlock()

		return 200, `{}`
	})
	s.keyRoutes(srv)

	return srv
}

// keyRoutes serves the key routes of s1 (4.14.3 rules).
func (s *subStore) keyRoutes(srv *aioptest.Server) {
	srv.Handle("POST", subsP+"/s1/api-keys/_renew", func(string, []byte) (int, string) {
		s.mu.Lock()
		defer s.mu.Unlock()

		if s.lie {
			return 200, `{"id":"k2","key":"` + keyVal2 + `","createdAt":"2026-02-01T00:00:00Z"}`
		}

		for _, k := range s.keys {
			k["expireAt"] = "2026-02-01T02:00:00Z"
		}

		s.keys = append(s.keys, map[string]any{"id": "k2", "key": keyVal2, "createdAt": "2026-02-01T00:00:00Z", "revoked": false, "expired": false})

		return 200, `{"id":"k2","key":"` + keyVal2 + `","createdAt":"2026-02-01T00:00:00Z"}`
	})
	srv.Handle("POST", subsP+"/s1/api-keys/k[0-9]/_revoke", func(path string, _ []byte) (int, string) {
		s.mu.Lock()
		defer s.mu.Unlock()

		for _, k := range s.keys {
			// 4.14.3 answers 204 and keeps an expired key revoked=false.
			if id, _ := k["id"].(string); strings.Contains(path, "/"+id+"/") && k["expired"] != true && !s.lie {
				k["revoked"] = true
			}
		}

		return 204, ``
	})
	srv.Handle("POST", subsP+"/s1/api-keys/k[0-9]/_set_expiry", func(path string, body []byte) (int, string) {
		var b map[string]string
		_ = json.Unmarshal(body, &b)
		s.mu.Lock()
		defer s.mu.Unlock()

		for _, k := range s.keys {
			if id, _ := k["id"].(string); strings.Contains(path, "/"+id+"/") {
				if k["expired"] == true || k["revoked"] == true {
					return 400, `{"message":"expired","technicalCode":"apiKey.expired","http_status":400}`
				}

				if !s.lie {
					k["expireAt"] = b["expireAt"]
				}
			}
		}

		return 204, ``
	})
	srv.Handle("GET", keysP+`\?perPage=100`, func(string, []byte) (int, string) {
		s.mu.Lock()
		defer s.mu.Unlock()

		b, _ := json.Marshal(map[string]any{"data": s.keys, "pagination": map[string]int{"totalCount": len(s.keys)}})

		return 200, string(b)
	})
	srv.Handle("GET", subsP+`/_export(\?status=[A-Z]+)?`, func(path string, _ []byte) (int, string) {
		status := "ACCEPTED"
		if _, q, ok := strings.Cut(path, "?status="); ok {
			status = q
		}

		return 200, "Plan;Application;Status\ngold;app;" + status + "\n"
	})
}

func noKey(t *testing.T, r aioptest.Result) {
	t.Helper()

	if strings.Contains(r.Stdout+r.Stderr, keyVal) || strings.Contains(r.Stdout+r.Stderr, keyVal2) {
		t.Fatalf("an API key reached the output:\n%s\n%s", r.Stdout, r.Stderr)
	}
}

func TestListSendsStatusAndZeroBasedPage(t *testing.T) {
	srv := newStore("ACCEPTED").server()

	r := aioptest.Run(t, srv, "subscription", "list", "--api", api, "--status", "accepted", "-o", "json")
	if r.Err != nil {
		t.Fatal(r.Err)
	}

	want := []string{"GET " + apiP, "GET " + subsP + "?page=0&perPage=10&status=ACCEPTED"}
	if strings.Join(srv.Calls(), "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls %v", srv.Calls())
	}

	pg, _ := aioptest.DecodeJSON(t, r)["pagination"].(map[string]any)
	if pg["page"] != float64(1) {
		t.Fatalf("pagination %v", pg)
	}

	for _, args := range [][]string{{"--page", "0"}, {"--status", "GONE"}, {"--per-page", "0"}} {
		srv := newStore("ACCEPTED").server()
		if r := aioptest.Run(t, srv, append([]string{"subscription", "list", "--api", api}, args...)...); r.Code != 2 || len(srv.Calls()) != 0 {
			t.Fatalf("%v: %d %v", args, r.Code, srv.Calls())
		}
	}
}

func TestGetMasksTheKeyInEveryFormat(t *testing.T) {
	for _, format := range []string{"json", "yaml", "table", "id"} {
		r := aioptest.Run(t, newStore("ACCEPTED").server(), "subscription", "get", "--api", api, "s1", "-o", format)
		if r.Err != nil {
			t.Fatalf("%s: %v", format, r.Err)
		}

		noKey(t, r)
	}
}

func TestCreateIsIdempotentAndReadsBack(t *testing.T) {
	st := newStore("CLOSED")
	srv := st.server()

	r := aioptest.Run(t, srv, "subscription", "create", "--api", api, "--plan", "p1", "--application", "app1", "-o", "json")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["status"] != "created" {
		t.Fatalf("%v %s", r.Err, r.Stdout)
	}

	if m := srv.Mutating(); len(m) != 1 || m[0] != "POST "+subsP {
		t.Fatalf("mutating %v", m)
	}

	srv2 := st.server()

	r = aioptest.Run(t, srv2, "subscription", "create", "--api", api, "--plan", "p1", "--application", "app1", "-o", "json")
	if r.Err != nil || len(srv2.Mutating()) != 0 || aioptest.DecodeJSON(t, r)["status"] != "exists" {
		t.Fatalf("re-run: %v %v", r.Err, srv2.Mutating())
	}

	noKey(t, r)

	srv3 := st.server()
	if r := aioptest.Run(t, srv3, "subscription", "create", "--api", api, "--plan", "p1"); r.Code != 2 || len(srv3.Calls()) != 0 {
		t.Fatalf("missing --application: %d", r.Code)
	}
}

func TestTransitions(t *testing.T) {
	st := newStore("ACCEPTED")

	r := aioptest.Run(t, st.server(), "subscription", "pause", "--api", api, "s1", "-o", "json")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["state"] != "PAUSED" {
		t.Fatalf("pause: %v %s", r.Err, r.Stdout)
	}

	noKey(t, r)

	srv := st.server()

	r = aioptest.Run(t, srv, "subscription", "pause", "--api", api, "s1", "-o", "json")
	if r.Err != nil || len(srv.Mutating()) != 0 {
		t.Fatal("pausing a paused subscription must send nothing")
	}

	// Resume is dangerous: refused without a token, zero writes.
	srv = st.server()
	r = aioptest.Run(t, srv, "subscription", "resume", "--api", api, "s1", "-o", "json")

	if r.Code != 2 || len(srv.Mutating()) != 0 || aioptest.PlanTier(t, r) != "dangerous" {
		t.Fatalf("resume without a token: %d %v", r.Code, srv.Mutating())
	}

	r = aioptest.Run(t, st.server(), "subscription", "resume", "--api", api, "s1", "--confirm", aioptest.Token(t, r), "-o", "json")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["state"] != "ACCEPTED" {
		t.Fatalf("resume: %v", r.Err)
	}

	// Accept and reject need a PENDING subscription: conflict, no write.
	for _, args := range [][]string{{"accept"}, {"reject", "--reason", "no"}} {
		srv = st.server()
		if r = aioptest.Run(t, srv, append(append([]string{"subscription"}, args...), "--api", api, "s1")...); r.Code != 6 && args[0] != "accept" {
			t.Fatalf("%v on ACCEPTED: %d", args, r.Code)
		}

		if len(srv.Mutating()) != 0 {
			t.Fatalf("%v wrote", args)
		}
	}

	if r = aioptest.Run(t, newStore("PENDING").server(), "subscription", "reject", "--api", api, "s1"); r.Code != 2 {
		t.Fatalf("reject without --reason: %d", r.Code)
	}

	// Close: dangerous; the lying fake keeps the status, exit 6.
	liar := newStore("ACCEPTED")
	liar.lie = true
	tok := aioptest.Token(t, aioptest.Run(t, liar.server(), "subscription", "close", "--api", api, "s1"))

	if r = aioptest.Run(t, liar.server(), "subscription", "close", "--api", api, "s1", "--confirm", tok); r.Code != 6 {
		t.Fatalf("close with a lying read-back: %d", r.Code)
	}
}

// N-8 default: accept is dangerous, it is the approval gate of a MANUAL
// plan. Without a token: exit 2, no write, and the plan carries the note;
// with the token it accepts.
func TestAcceptIsDangerous(t *testing.T) {
	pend := newStore("PENDING")
	srv := pend.server()

	r := aioptest.Run(t, srv, "subscription", "accept", "--api", api, "s1", "--reason", "ok", "-o", "json")
	if r.Code != 2 || len(srv.Mutating()) != 0 {
		t.Fatalf("accept without a token: code %d, mutating %v", r.Code, srv.Mutating())
	}

	if plan := aioptest.PlanText(t, r); !strings.Contains(plan, `"dangerous"`) || !strings.Contains(plan, "approval gate") {
		t.Fatalf("accept plan: %s", plan)
	}

	r = aioptest.Run(t, pend.server(), "subscription", "accept", "--api", api, "s1", "--reason", "ok", "--confirm", aioptest.Token(t, r), "-o", "json")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["state"] != "ACCEPTED" {
		t.Fatalf("accept: %v", r.Err)
	}
}

func TestTransferAndEndDate(t *testing.T) {
	st := newStore("ACCEPTED")

	r := aioptest.Run(t, st.server(), "subscription", "transfer", "--api", api, "s1", "--plan", "p2", "-o", "json")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["planId"] != "p2" {
		t.Fatalf("transfer: %v %s", r.Err, r.Stdout)
	}

	r = aioptest.Run(t, st.server(), "subscription", "change-end-date", "--api", api, "s1", "--at", "2030-01-31T01:00:00+01:00", "-o", "json")
	if r.Err != nil {
		t.Fatalf("end date: %v", r.Err)
	}

	srv := st.server()

	r = aioptest.Run(t, srv, "subscription", "change-end-date", "--api", api, "s1", "--at", "2030-01-31T00:00:00Z")
	if r.Err != nil || len(srv.Mutating()) != 0 {
		t.Fatalf("same end date must send nothing: %v %v", r.Err, srv.Mutating())
	}

	if r = aioptest.Run(t, st.server(), "subscription", "change-end-date", "--api", api, "s1", "--at", "tomorrow"); r.Code != 2 {
		t.Fatalf("bad --at: %d", r.Code)
	}
}

func TestKeyRenewRevokeExpiryNeverPrintKeys(t *testing.T) {
	st := newStore("ACCEPTED")

	r := aioptest.Run(t, st.server(), "subscription", "key", "renew", "--api", api, "s1", "-o", "json")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["id"] != "k2" {
		t.Fatalf("renew: %v %s", r.Err, r.Stdout)
	}

	noKey(t, r)

	srv := st.server()
	r = aioptest.Run(t, srv, "subscription", "key", "revoke", "--api", api, "s1", "k1", "-o", "json")

	if r.Code != 2 || len(srv.Mutating()) != 0 {
		t.Fatalf("revoke without a token: %d", r.Code)
	}

	r = aioptest.Run(t, st.server(), "subscription", "key", "revoke", "--api", api, "s1", "k1", "--confirm", aioptest.Token(t, r), "-o", "json")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["revoked"] != true {
		t.Fatalf("revoke: %v %s", r.Err, r.Stdout)
	}

	srv = st.server()
	if r = aioptest.Run(t, srv, "subscription", "key", "revoke", "--api", api, "s1", "k1", "-o", "json"); r.Err != nil || len(srv.Mutating()) != 0 {
		t.Fatal("revoking a revoked key must send nothing (no token needed)")
	}

	r = aioptest.Run(t, st.server(), "subscription", "key", "set-expiry", "--api", api, "s1", "k2", "--at", "2030-01-31T00:00:00Z", "-o", "json")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["expireAt"] != "2030-01-31T00:00:00Z" {
		t.Fatalf("set-expiry: %v %s", r.Err, r.Stdout)
	}

	if r = aioptest.Run(t, st.server(), "subscription", "key", "revoke", "--api", api, "s1", "k9"); r.Code != 5 {
		t.Fatalf("unknown key: %d", r.Code)
	}
}

func TestRevealWritesAPrivateFileOnly(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "key.txt")
	st := newStore("ACCEPTED")

	srv := st.server()
	r := aioptest.Run(t, srv, "subscription", "key", "reveal", "--api", api, "s1", "-f", out, "-o", "json")

	if r.Code != 2 || len(srv.Calls()) != 2 {
		t.Fatalf("reveal without a token: %d calls %v", r.Code, srv.Calls())
	}

	if _, err := os.Stat(out); err == nil {
		t.Fatal("a file was written before confirmation")
	}

	r = aioptest.Run(t, st.server(), "subscription", "key", "reveal", "--api", api, "s1", "-f", out, "--confirm", aioptest.Token(t, r), "-o", "json")
	if r.Err != nil {
		t.Fatal(r.Err)
	}

	noKey(t, r)

	res := aioptest.DecodeJSON(t, r)
	if res["path"] != out || res["id"] != "k1" {
		t.Fatalf("result %v", res)
	}

	// stdout carries only the path and the byte count, not a
	// masked key: the scrubber is a second line of defence, not the rule.
	for k := range res {
		if k != "id" && k != "status" && k != "path" && k != "bytes" && k != "target" && k != "invocationId" {
			t.Fatalf("unexpected output field %q", k)
		}
	}

	info, err := os.Stat(out)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v %v", info, err)
	}

	if data, _ := os.ReadFile(out); strings.TrimSpace(string(data)) != keyVal { //nolint:gosec // test file
		t.Fatal("the file does not hold the key")
	}

	// The file exists now: refused without --force (the plan is the same,
	// so the token minted before still applies).
	tok := aioptest.Token(t, aioptest.Run(t, st.server(), "subscription", "key", "reveal", "--api", api, "s1", "-f", out))
	if r = aioptest.Run(t, st.server(), "subscription", "key", "reveal", "--api", api, "s1", "-f", out, "--confirm", tok); r.Code != 2 {
		t.Fatalf("existing file: %d", r.Code)
	}

	if r = aioptest.Run(t, st.server(), "subscription", "key", "reveal", "--api", api, "s1"); r.Code != 2 {
		t.Fatalf("no -f: %d", r.Code)
	}
}

// The file can be the second argument instead of -f; both at once, or a
// third argument, is a usage error and sends nothing.
func TestRevealTakesTheFileAsASecondArgument(t *testing.T) {
	out := filepath.Join(t.TempDir(), "key.txt")
	st := newStore("ACCEPTED")

	r := aioptest.Run(t, st.server(), "subscription", "key", "reveal", "--api", api, "s1", out, "-o", "json")
	tok := aioptest.Token(t, r)

	r = aioptest.Run(t, st.server(), "subscription", "key", "reveal", "--api", api, "s1", out, "--confirm", tok, "-o", "json")
	if r.Err != nil {
		t.Fatal(r.Err)
	}

	if res := aioptest.DecodeJSON(t, r); res["path"] != out {
		t.Fatalf("result %v", res)
	}

	for _, args := range [][]string{{"s1", out, "-f", out}, {"s1", out, "extra"}} {
		srv := st.server()
		argv := append([]string{"subscription", "key", "reveal", "--api", api}, args...)

		if r = aioptest.Run(t, srv, argv...); r.Code != 2 || len(srv.Calls()) != 0 {
			t.Fatalf("%v: code %d, calls %v", args, r.Code, srv.Calls())
		}
	}
}

func TestExportWritesAFileAndIsNotReadOnly(t *testing.T) {
	out := filepath.Join(t.TempDir(), "subs.csv")

	r := aioptest.Run(t, newStore("ACCEPTED").server(), "subscription", "export", "--api", api, "-f", out, "-o", "json")
	if r.Err != nil || aioptest.DecodeJSON(t, r)["bytes"] == nil {
		t.Fatalf("%v %s", r.Err, r.Stdout)
	}

	if data, _ := os.ReadFile(out); !strings.HasPrefix(string(data), "Plan;") { //nolint:gosec // test file
		t.Fatal("the CSV was not written")
	}

	srv := newStore("ACCEPTED").server()
	if r = aioptest.RunWith(t, srv, aioptest.Opts{ReadOnly: true}, "subscription", "export", "--api", api, "-f", out+"2"); r.Code != 2 || len(srv.Calls()) != 0 {
		t.Fatalf("export under gctl-ro: %d %v", r.Code, srv.Calls())
	}
}

// Moving an end date or a key expiry later extends access that was set to
// end (it reverses a containment), so it is dangerous; setting a first date
// or an earlier one stays a write.
func TestExtendingAnEndDateOrExpiryIsDangerous(t *testing.T) {
	st := newStore("ACCEPTED")
	st.sub["endingAt"] = "2030-01-31T00:00:00.000Z"
	st.keys[0]["expireAt"] = "2030-01-31T00:00:00Z"

	for _, args := range [][]string{
		{"subscription", "change-end-date", "--api", api, "s1", "--at", "2030-06-30T00:00:00Z"},
		{"subscription", "key", "set-expiry", "--api", api, "s1", "k1", "--at", "2030-06-30T00:00:00Z"},
	} {
		srv := st.server()

		r := aioptest.Run(t, srv, append(args, "-o", "json")...)
		if r.Code != 2 || aioptest.PlanTier(t, r) != "dangerous" || len(srv.Mutating()) != 0 {
			t.Fatalf("%v: code %d mutating %v", args[1:3], r.Code, srv.Mutating())
		}

		if !strings.Contains(aioptest.PlanText(t, r), "later") {
			t.Fatalf("%v: the plan does not say the date moves later", args[1:3])
		}
	}

	for _, args := range [][]string{
		{"subscription", "change-end-date", "--api", api, "s1", "--at", "2029-12-31T00:00:00Z"},
		{"subscription", "key", "set-expiry", "--api", api, "s1", "k1", "--at", "2029-12-31T00:00:00Z"},
	} {
		r := aioptest.Run(t, st.server(), append(args, "--dry-run", "-o", "json")...)
		if r.Err != nil || aioptest.DecodeJSON(t, r)["tier"] != "write" {
			t.Fatalf("%v earlier: %v %s", args[1:3], r.Err, r.Stdout)
		}
	}

	// A first date (none set before) shortens access: a write.
	fresh := newStore("ACCEPTED")
	for _, args := range [][]string{
		{"subscription", "change-end-date", "--api", api, "s1", "--at", "2030-06-30T00:00:00Z"},
		{"subscription", "key", "set-expiry", "--api", api, "s1", "k1", "--at", "2030-06-30T00:00:00Z"},
	} {
		r := aioptest.Run(t, fresh.server(), append(args, "--dry-run", "-o", "json")...)
		if r.Err != nil || aioptest.DecodeJSON(t, r)["tier"] != "write" {
			t.Fatalf("%v first date: %v %s", args[1:3], r.Err, r.Stdout)
		}
	}

	root := subscription.NewSubscriptionCmd(&factory.Factory{})
	for _, path := range [][]string{{"change-end-date"}, {"key", "set-expiry"}} {
		c, _, err := root.Find(path)
		if err != nil || cmdmeta.MaxTierOf(c) != cmdmeta.TierDangerous {
			t.Fatalf("%v: max tier %s", path, cmdmeta.MaxTierOf(c))
		}
	}

	// transfer can move a subscription to a less restrictive plan.
	if c, _, err := root.Find([]string{"transfer"}); err != nil || c.Annotations[cmdmeta.KeySecurityRelevant] != "true" {
		t.Fatal("transfer is not marked security relevant")
	}
}

// Ids sent in request bodies are validated like path ids.
func TestBodyIDsAreValidated(t *testing.T) {
	for _, args := range [][]string{
		{"subscription", "create", "--api", api, "--plan", "p/1", "--application", "app1"},
		{"subscription", "create", "--api", api, "--plan", "p1", "--application", ".."},
		{"subscription", "transfer", "--api", api, "s1", "--plan", "p?2"},
	} {
		srv := newStore("ACCEPTED").server()

		r := aioptest.Run(t, srv, args...)
		if r.Code != 2 || len(srv.Calls()) != 0 {
			t.Errorf("%v: code %d calls %v", args, r.Code, srv.Calls())
		}
	}
}

// reveal works on any v4 API (a plain PROXY API from 'ai bundle init
// --template proxy'), not only on an AI proxy, and refuses a v2 API with a
// hint before any key is read.
func TestRevealWorksOnAnyV4API(t *testing.T) {
	keys := `{"data":[{"id":"k1","key":"` + keyVal + `","createdAt":"2026-01-01T00:00:00Z","revoked":false,"expired":false}]}`
	server := func(detail string) *aioptest.Server {
		srv := aioptest.New()
		srv.JSON("GET", apiP, detail)
		srv.JSON("GET", keysP+`\?perPage=100`, keys)

		return srv
	}

	out := filepath.Join(t.TempDir(), "key.txt")
	v4 := `{"id":"a1","type":"PROXY","definitionVersion":"V4"}`

	r := aioptest.Run(t, server(v4), "subscription", "key", "reveal", "--api", api, "s1", "-f", out, "-o", "json")
	if r.Code != 2 {
		t.Fatalf("plan run on a v4 PROXY API: exit %d %s", r.Code, r.Stderr)
	}

	r = aioptest.Run(t, server(v4), "subscription", "key", "reveal", "--api", api, "s1", "-f", out, "--confirm", aioptest.Token(t, r), "-o", "json")
	if r.Err != nil {
		t.Fatal(r.Err)
	}

	noKey(t, r)

	if data, _ := os.ReadFile(out); strings.TrimSpace(string(data)) != keyVal { //nolint:gosec // test file
		t.Fatal("the file does not hold the key")
	}

	for name, detail := range map[string]string{
		"v2 API":       `{"id":"a1","type":"PROXY","definitionVersion":"V2"}`,
		"no version":   `{"id":"a1","type":"PROXY"}`,
		"not JSON":     `not json`,
		"federated v4": `{"id":"a1","type":"FEDERATED","definitionVersion":"FEDERATED"}`,
	} {
		srv := server(detail)
		r := aioptest.Run(t, srv, "subscription", "key", "reveal", "--api", api, "s1", "-f", filepath.Join(t.TempDir(), "k"), "-o", "json")

		if r.Code == 0 || r.Code == 2 && strings.Contains(r.Stderr, "confirm") {
			t.Errorf("%s: exit %d %s", name, r.Code, r.Stderr)
		}

		if name == "v2 API" && (r.Code != 8 || !strings.Contains(r.Stderr, "not a v4 API") || !strings.Contains(r.Stderr, "apim api-key list")) {
			t.Errorf("v2 API: exit %d %s", r.Code, r.Stderr)
		}

		for _, c := range srv.Calls() {
			if strings.Contains(c, "api-keys") {
				t.Errorf("%s: the keys were read (%v)", name, srv.Calls())
			}
		}
	}
}

// v2Subs is the management v2 subscriptions route the apim service uses.
const v2Subs = "/management/v2/environments/DEFAULT/apis/a1/subscriptions"

// withV2Metadata adds the v2 create (it stores the metadata sent) and the
// v2 read of s1 to the store's fake; drop makes the create store none.
func withV2Metadata(st *subStore, srv *aioptest.Server, drop bool) *aioptest.Server {
	var stored map[string]any

	srv.Handle("POST", v2Subs, func(_ string, body []byte) (int, string) {
		var b map[string]any
		_ = json.Unmarshal(body, &b)

		st.mu.Lock()
		st.sub = map[string]any{"id": "s1", "status": "ACCEPTED", "planId": b["planId"], "applicationId": b["applicationId"]}
		st.mu.Unlock()

		if md, ok := b["metadata"].(map[string]any); ok && !drop {
			stored = md
		}

		return 201, `{"id":"s1","status":"ACCEPTED"}`
	})
	srv.Handle("GET", v2Subs+"/s1", func(string, []byte) (int, string) {
		raw, _ := json.Marshal(map[string]any{"id": "s1", "metadata": stored})

		return 200, string(raw)
	})

	return srv
}

// --metadata goes through the v2 create (the AIM route takes none), is read
// back, and is shown by get with its keys and masked values; a metadata the
// server does not store is the created-but-different exit 6.
func TestCreateWithMetadata(t *testing.T) {
	st := newStore("CLOSED")
	srv := withV2Metadata(st, st.server(), false)

	args := []string{"subscription", "create", "--api", api, "--plan", "p1", "--application", "app1",
		"--metadata", "team=payments", "--metadata", "tier=gold", "-o", "json"}

	r := aioptest.Run(t, srv, args...)
	if r.Err != nil {
		t.Fatalf("%v %s", r.Err, r.Stdout)
	}

	res := aioptest.DecodeJSON(t, r)
	if md, _ := res["metadata"].(map[string]any); res["status"] != "created" || md["team"] != redact.Mask || md["tier"] != redact.Mask {
		t.Fatalf("result %v", res)
	}

	if m := srv.Mutating(); len(m) != 1 || m[0] != "POST "+v2Subs {
		t.Fatalf("mutating %v", m)
	}

	g := aioptest.Run(t, srv, "subscription", "get", "--api", api, "s1", "-o", "json")
	if md, _ := aioptest.DecodeJSON(t, g)["metadata"].(map[string]any); md["team"] != redact.Mask || strings.Contains(g.Stdout, "payments") {
		t.Fatalf("get: %s", g.Stdout)
	}

	// The live subscription has this metadata: exists; other metadata: 6.
	if r = aioptest.Run(t, srv, args...); r.Err != nil || aioptest.DecodeJSON(t, r)["status"] != "exists" {
		t.Fatalf("re-run: %v %s", r.Err, r.Stdout)
	}

	other := withV2Metadata(st, st.server(), false)
	if r = aioptest.Run(t, other, "subscription", "create", "--api", api, "--plan", "p1", "--application", "app1",
		"--metadata", "team=other"); r.Code != 6 || len(other.Mutating()) != 0 {
		t.Fatalf("other metadata: exit %d, mutating %v", r.Code, other.Mutating())
	}

	// A server that drops the metadata: created, stored differently.
	st2 := newStore("CLOSED")
	r = aioptest.Run(t, withV2Metadata(st2, st2.server(), true), args...)

	ce, ok := clierr.As(r.Err)
	if !ok || ce.Code != clierr.CodeConflict || ce.TechnicalCode != aiop.TechStoredDifferently {
		t.Fatalf("dropped metadata: %v", r.Err)
	}
}
