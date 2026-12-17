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
	"os"
	"strings"
	"testing"
)

// live tests: the ESM member leaves exit 0 on a disposable user of the
// run (O12.10, N-3 default as platform), and a connection update keeps
// the stored SASL secret, proved against the SASL listener of the Kafka
// fixture with a wrong-password control (O12.11).

// observeUser creates a disposable user of this run (no password, no
// organization role) and deletes it when the test ends; the server keeps
// it ARCHIVED (no purge route).
func observeUser(t *testing.T, suffix string) string {
	t.Helper()

	org, _ := orgEnv()
	users := "/management/organizations/" + url.PathEscape(org) + "/users"
	name := runPrefix() + suffix

	status, out := rawDoJSON(t, http.MethodPost, users, map[string]any{"firstname": name, "lastname": "e2e", "email": name + "@example.com"})
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("fixture user: %d %s", status, technicalCode(out))
	}

	var created struct {
		ID string `json:"id"`
	}

	if json.Unmarshal(out, &created) != nil || created.ID == "" {
		t.Fatal("fixture user: no id")
	}

	proxy.Register(created.ID)

	t.Cleanup(func() {
		code, _ := rawDoJSON(t, http.MethodDelete, users+"/"+url.PathEscape(created.ID), nil)
		t.Logf("cleanup fixture user (archived): %d", code)
	})

	return created.ID
}

// memberRoles reads the raw member list: id → role name.
func observeMemberRoles(t *testing.T, conn string) map[string]string {
	t.Helper()

	status, body := rawGet(t, gammaBase+esmBase+"/connections/"+url.PathEscape(conn)+"/members")
	if status != http.StatusOK {
		t.Fatalf("raw member list: %d", status)
	}

	var list []struct {
		ID    string `json:"id"`
		Roles []struct {
			Name string `json:"name"`
		} `json:"roles"`
	}

	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("raw member list: %v", err)
	}

	out := map[string]string{}

	for _, m := range list {
		if len(m.Roles) > 0 {
			out[m.ID] = m.Roles[0].Name
		}
	}

	return out
}

// observeRefused runs a gctl ai command that must exit with code and send no
// request of the given methods.
func observeRefused(t *testing.T, id string, code int, methods []string, args ...string) {
	t.Helper()

	mark := len(requestsOf(t))
	if r := runCLI(t, id, CLIOpts{}, "gctl", append(append([]string{"ai"}, args...), "-o", "json")...); r.Code != code {
		t.Fatalf("%v: exit %d, want %d (%q)", args[:3], r.Code, code, firstLine(r.Stderr))
	}

	for _, m := range methods {
		if n := methodsSince(t, mark, m); n != 0 {
			t.Fatalf("%v sent %d %s, want 0", args[:3], n, m)
		}
	}
}

// TestO12_10_ESMMembersWithADisposableUser: member add (W) → list = raw →
// re-add "exists" 0 POST, another role exit 6, PRIMARY_OWNER exit 2 →
// update (W, securityRelevant) → again "unchanged" 0 PUT → the primary
// owner's role change and removal exit 6 before any request → transfer
// (D): refused without its token, then the user is the primary owner →
// re-run "unchanged" 0 POST → transfer back → remove (D) → remove again
// exit 5 0 DELETE → delete the connection.
func TestO12_10_ESMMembersWithADisposableUser(t *testing.T) {
	requireWrite(t)

	const id = "O12.10"

	conn, path := observeConnection(t, id, "10", "broker.example.com:9092")
	user := observeUser(t, "10u")

	before := observeMemberRoles(t, conn)
	if len(before) != 1 {
		t.Fatalf("a new connection has %d members, want its primary owner only", len(before))
	}

	me := ""
	for k := range before {
		me = k
	}

	add := observeFile(t, map[string]any{"userId": user, "roleName": "USER"})

	mark := len(requestsOf(t))
	if doc, _ := observeCLI(t, id, "esm", "member", "add", conn, "-f", add); doc["status"] != "added" || doc["id"] != user || doc["role"] != "USER" {
		t.Fatalf("member add: %v, role %v", doc["status"], doc["role"])
	}

	if n := methodsSince(t, mark, http.MethodPost); n != 1 {
		t.Fatalf("member add sent %d POSTs, want 1", n)
	}

	if got := observeMemberRoles(t, conn); got[user] != "USER" || len(got) != 2 {
		t.Fatalf("raw members after add: %d entries, user role %q", len(got), got[user])
	}

	observeMemberListMatchesRaw(t, id, conn)

	mark = len(requestsOf(t))
	if doc, _ := observeCLI(t, id, "esm", "member", "add", conn, "-f", add); doc["status"] != "exists" {
		t.Fatalf("second member add: %v", doc["status"])
	}

	if n := methodsSince(t, mark, http.MethodPost); n != 0 {
		t.Fatalf("second add sent %d POSTs", n)
	}

	observeRefused(t, id, 6, []string{http.MethodPost}, "esm", "member", "add", conn, "-f", observeFile(t, map[string]any{"userId": user, "roleName": "OWNER"}))
	observeRefused(t, id, 2, []string{http.MethodPost}, "esm", "member", "add", conn, "-f", observeFile(t, map[string]any{"userId": user, "roleName": "PRIMARY_OWNER"}))

	owner := observeFile(t, map[string]any{"roleName": "OWNER"})

	mark = len(requestsOf(t))
	if doc, _ := observeCLI(t, id, "esm", "member", "update", conn, user, "-f", owner); doc["status"] != "updated" || doc["role"] != "OWNER" {
		t.Fatalf("member update: %v, role %v", doc["status"], doc["role"])
	}

	if doc, _ := observeCLI(t, id, "esm", "member", "update", conn, user, "-f", owner); doc["status"] != "unchanged" {
		t.Fatalf("second member update: %v", doc["status"])
	}

	if n := methodsSince(t, mark, http.MethodPut); n != 1 {
		t.Fatalf("member updates sent %d PUTs, want 1", n)
	}

	if got := observeMemberRoles(t, conn); got[user] != "OWNER" {
		t.Fatalf("raw role after update: %q", got[user])
	}

	observeMemberListMatchesRaw(t, id, conn)

	// The primary owner: refused before any change (the server answers 409).
	observeRefused(t, id, 6, []string{http.MethodPut}, "esm", "member", "update", conn, me, "-f", observeFile(t, map[string]any{"roleName": "USER"}))
	observeRefused(t, id, 6, []string{http.MethodDelete}, "esm", "member", "remove", conn, me)

	observeTransfers(t, id, conn, user, me)
	observeMemberRemove(t, id, conn, user)
	observeDeleteConnection(t, id, conn, path)
	assertNoFenceBlocks(t)
}

// observeTransfers hands the connection to user and back to me.
func observeTransfers(t *testing.T, id, conn, user, me string) {
	t.Helper()

	transfer := []string{"esm", "member", "transfer-ownership", conn, "-f", observeFile(t, map[string]any{"userId": user, "currentPrimaryOwnerNewRole": "OWNER"})}

	token, tier := observeToken(t, id, transfer...)
	if tier != "dangerous" {
		t.Fatalf("transfer tier %q", tier)
	}

	observeRefused(t, id, 2, []string{http.MethodPost}, transfer...)

	doc, _ := observeCLI(t, id, append(transfer, "--confirm", token)...)
	if doc["status"] != "transferred" || doc["id"] != user || doc["previousOwner"] != me || doc["previousOwnerRole"] != "OWNER" {
		t.Fatalf("transfer: %v (new owner is the user %v, previous owner role %v)", doc["status"], doc["id"] == user, doc["previousOwnerRole"])
	}

	if got := observeMemberRoles(t, conn); got[user] != "PRIMARY_OWNER" || got[me] != "OWNER" {
		t.Fatalf("raw roles after transfer: user %q, previous owner %q", got[user], got[me])
	}

	mark := len(requestsOf(t))
	if doc, _ := observeCLI(t, id, transfer...); doc["status"] != "unchanged" {
		t.Fatalf("second transfer: %v", doc["status"])
	}

	if n := methodsSince(t, mark, http.MethodPost); n != 0 {
		t.Fatalf("second transfer sent %d POSTs", n)
	}

	back := []string{"esm", "member", "transfer-ownership", conn, "-f", observeFile(t, map[string]any{"userId": me, "currentPrimaryOwnerNewRole": "USER"})}

	token, _ = observeToken(t, id, back...)
	if doc, _ := observeCLI(t, id, append(back, "--confirm", token)...); doc["status"] != "transferred" || doc["previousOwnerRole"] != "USER" {
		t.Fatalf("transfer back: %v, previous owner role %v", doc["status"], doc["previousOwnerRole"])
	}

	if got := observeMemberRoles(t, conn); got[me] != "PRIMARY_OWNER" || got[user] != "USER" {
		t.Fatalf("raw roles after the transfer back: owner %q, user %q", got[me], got[user])
	}
}

// observeMemberRemove removes user (D) and checks a second remove is exit 5.
func observeMemberRemove(t *testing.T, id, conn, user string) {
	t.Helper()

	remove := []string{"esm", "member", "remove", conn, user}
	observeRefused(t, id, 2, []string{http.MethodDelete}, remove...)

	token, tier := observeToken(t, id, remove...)
	if tier != "dangerous" {
		t.Fatalf("remove tier %q", tier)
	}

	if doc, _ := observeCLI(t, id, append(remove, "--confirm", token)...); doc["status"] != "removed" {
		t.Fatalf("member remove: %v", doc["status"])
	}

	if got := observeMemberRoles(t, conn); len(got) != 1 || got[user] != "" {
		t.Fatalf("raw members after remove: %d entries", len(got))
	}

	observeMemberListMatchesRaw(t, id, conn)

	observeRefused(t, id, 5, []string{http.MethodDelete}, append(remove, "--confirm", token)...)
}

// saslFixture reads the fixture's SASL listener, user and password file
// (E2E_KAFKA_SASL_BOOTSTRAP, E2E_KAFKA_SASL_USER,
// E2E_KAFKA_SASL_PASSWORD_FILE); the password is a throwaway made by the
// fixture and never printed.
func observeSASLFixture(t *testing.T) (bootstrap, user, secret string) {
	t.Helper()

	bootstrap, user = kafkaSASLBootstrap(), strings.TrimSpace(getenv("E2E_KAFKA_SASL_USER"))
	file := strings.TrimSpace(getenv("E2E_KAFKA_SASL_PASSWORD_FILE"))

	if bootstrap == "" || user == "" || file == "" {
		t.Fatal("no SASL Kafka fixture: E2E_KAFKA_SASL_BOOTSTRAP, E2E_KAFKA_SASL_USER and E2E_KAFKA_SASL_PASSWORD_FILE are not all set")
	}

	data, err := os.ReadFile(file) //nolint:gosec // operator-provided fixture file
	if err != nil {
		t.Fatalf("fixture password file: %v", err)
	}

	if secret = strings.TrimSpace(string(data)); secret == "" {
		t.Fatal("fixture password file is empty")
	}

	return bootstrap, user, secret
}

// observeSASLConnection creates a SCRAM-SHA-256 connection of this run with
// the secret on stdin, registers it and deletes it when the test ends.
func observeSASLConnection(t *testing.T, id, suffix, file, secret string) (string, string) {
	t.Helper()

	r := runCLIStdin(t, id, secret+"\n", "ai", "esm", "connection", "create", "-f", file, "--secret-stdin", "-o", "json")
	if r.Code != 0 {
		t.Fatalf("create %s: exit %d %q", suffix, r.Code, firstLine(r.Stderr))
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	var doc map[string]any
	_ = json.Unmarshal([]byte(r.Stdout), &doc)

	conn, _ := doc["id"].(string)
	if doc["status"] != "created" || conn == "" {
		t.Fatalf("create %s: %v", suffix, doc["status"])
	}

	proxy.Register(conn)
	path := gammaBase + esmBase + "/connections/" + url.PathEscape(conn)

	t.Cleanup(func() {
		if status, _ := rawGet(t, path); status == http.StatusOK {
			code, _ := rawDoJSON(t, http.MethodDelete, path, nil)
			t.Logf("cleanup delete connection: %d", code)
		}
	})

	return conn, path
}

// TestO12_11_ESMConnectionUpdateKeepsTheSASLSecret: against the fixture's
// SASL listener, connection test of a draft with the right secret is
// reachable and with a wrong one exit 9 (502) → a connection with the right
// secret and a control with a wrong one → cluster describe 0 / 9 → a
// description update (W) sends the security block without the secret →
// cluster describe and topic list still exit 0 (the secret was kept) →
// the control's secret replaced with --secret-stdin (D: refused without its
// token) → its cluster describe exit 0 → "security": null plans dangerous →
// delete both.
func TestO12_11_ESMConnectionUpdateKeepsTheSASLSecret(t *testing.T) {
	requireWrite(t)

	const id = "O12.11"

	observeKafkaFixture(t, "11")
	bootstrap, user, secret := observeSASLFixture(t)
	wrong := "dr-e2e-" + runID + "-wrong-password"

	security := map[string]any{"protocol": "SASL_PLAINTEXT", "sasl": map[string]any{"mechanism": map[string]any{"type": "SCRAM-SHA-256", "username": user}}}
	target := map[string]any{"type": "DIRECT_BROKER", "bootstrapServers": bootstrap}
	body := func(suffix string) string {
		return observeFile(t, map[string]any{"name": runPrefix() + suffix, "description": "gctl ai e2e; deleted by its run", "target": target, "security": security})
	}

	draft := body("11t")
	if r := runCLIStdin(t, id, secret+"\n", "ai", "esm", "connection", "test", "-f", draft, "--secret-stdin", "-o", "json"); r.Code != 0 || !strings.Contains(r.Stdout, `"reachable"`) {
		t.Fatalf("connection test with the secret: exit %d %q", r.Code, firstLine(r.Stderr))
	}

	if r := runCLIStdin(t, id, wrong+"\n", "ai", "esm", "connection", "test", "-f", draft, "--secret-stdin", "-o", "json"); r.Code != 9 {
		t.Fatalf("connection test with a wrong secret: exit %d, want 9 (502)", r.Code)
	}

	good, goodPath := observeSASLConnection(t, id, "11", body("11"), secret)
	control, controlPath := observeSASLConnection(t, id, "11c", body("11c"), wrong)

	describe := func(conn string) int {
		r := runCLI(t, id, CLIOpts{}, "gctl", "ai", "esm", "cluster", "describe", "--connection", conn, "-o", "json")
		if r.Code == 0 {
			assertNoSecrets(t, r.Stdout, r.Stderr)
		} else if strings.Contains(r.Stdout+r.Stderr, secret) || strings.Contains(r.Stdout+r.Stderr, wrong) {
			t.Fatal("a SASL secret reached the error output")
		}

		return r.Code
	}

	if g, c := describe(good), describe(control); g != 0 || c != 9 {
		t.Fatalf("cluster describe before the update: good %d, control %d (want 0, 9)", g, c)
	}

	patch := []string{"esm", "connection", "update", good, "-f", observeFile(t, map[string]any{"description": "gctl ai e2e; secret kept"})}
	if plan, _ := observeCLI(t, id, append(patch, "--dry-run")...); plan["tier"] != "write" || !strings.Contains(observeJSONText(plan), "the server keeps it") {
		t.Fatalf("description update plan: tier %v", plan["tier"])
	}

	mark := len(requestsOf(t))
	if doc, _ := observeCLI(t, id, patch...); doc["status"] != "updated" {
		t.Fatalf("description update: %v", doc["status"])
	}

	if n := methodsSince(t, mark, http.MethodPut); n != 1 {
		t.Fatalf("description update sent %d PUTs, want 1", n)
	}

	if _, raw := rawGet(t, goodPath); strings.Contains(string(raw), secret) || !strings.Contains(string(raw), "secret kept") {
		t.Fatal("read back: the description did not change, or the secret was returned")
	}

	if g := describe(good); g != 0 {
		t.Fatalf("cluster describe after the description update: exit %d (the stored secret was lost)", g)
	}

	if topics, _ := observeCLI(t, id, "esm", "topic", "list", "--connection", good); len(listData(topics)) == 0 {
		t.Fatal("topic list after the update: no topic")
	}

	observeReplaceSecret(t, id, control, secret, security)

	if c := describe(control); c != 0 {
		t.Fatalf("control after its secret was replaced: exit %d", c)
	}

	if plan, _ := observeCLI(t, id, "esm", "connection", "update", good, "-f", observeFile(t, map[string]any{"security": nil}), "--dry-run"); plan["tier"] != "dangerous" {
		t.Fatalf("security removal plan: tier %v, want dangerous", plan["tier"])
	}

	observeDeleteConnection(t, id, good, goodPath)
	observeDeleteConnection(t, id, control, controlPath)
	assertNoFenceBlocks(t)
}

// observeReplaceSecret replaces a connection's SASL secret with --secret-stdin
// (D: refused without its token, no PUT).
func observeReplaceSecret(t *testing.T, id, conn, secret string, security map[string]any) {
	t.Helper()

	file := observeFile(t, map[string]any{"security": security})
	args := []string{"ai", "esm", "connection", "update", conn, "-f", file, "--secret-stdin", "-o", "json"}

	mark := len(requestsOf(t))
	if r := runCLIStdin(t, id, secret+"\n", args...); r.Code != 2 {
		t.Fatalf("secret replacement without a token: exit %d, want 2", r.Code)
	}

	if n := methodsSince(t, mark, http.MethodPut); n != 0 {
		t.Fatalf("refused replacement sent %d PUTs", n)
	}

	r := runCLIStdin(t, id, secret+"\n", append(args, "--dry-run")...)

	var plan map[string]any
	if json.Unmarshal([]byte(r.Stdout), &plan) != nil || plan["tier"] != "dangerous" {
		t.Fatalf("replacement plan: exit %d, tier %v", r.Code, plan["tier"])
	}

	token, _ := plan["confirmToken"].(string)

	r = runCLIStdin(t, id, secret+"\n", append(args, "--confirm", token)...)
	if r.Code != 0 || !strings.Contains(r.Stdout, `"updated"`) || strings.Contains(r.Stdout+r.Stderr, secret) {
		t.Fatalf("secret replacement: exit %d %q", r.Code, firstLine(r.Stderr))
	}
}

func observeJSONText(v any) string {
	data, _ := json.Marshal(v)

	return string(data)
}
