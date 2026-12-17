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

package esm_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/observe/leaf/leaftest"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// fakeClient is a client of a fresh gammafake server.
func fakeClient(t *testing.T) (*gammafake.Server, client.GraviteeClient) {
	t.Helper()

	fake := gammafake.New(t)

	return fake, client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken})
}

// confirmed runs a write with the token of its dry run and returns the
// JSON result; it fails on any error.
func confirmed(t *testing.T, c client.GraviteeClient, args ...string) map[string]any {
	t.Helper()

	tok, _ := leaftest.Token(t, c, "", args...)

	r := leaftest.Run(t, c, "", false, append(args, "--confirm", tok, "-o", "json")...)
	if r.Err != nil {
		t.Fatalf("%v: %v %s", args, r.Err, r.Stderr)
	}

	return leaftest.JSON(t, r)
}

// TestMemberLifeCycleAgainstTheFake follows the live O12.10 flow against
// the fake, which keeps the 4.14.3 member rules (spikes WP12-C3-1): add →
// re-add exists → another role exit 6 → PRIMARY_OWNER refused (exit 2) →
// update → unchanged → the owner's role and removal refused (exit 6) →
// transfer → re-run unchanged → transfer back → remove → remove again exit 5.
func TestMemberLifeCycleAgainstTheFake(t *testing.T) {
	fake, c := fakeClient(t)

	memberAdds(t, fake, c)
	memberRefusals(t, fake, c)
	memberUpdates(t, fake, c)
	memberTransfers(t, fake, c)

	if out := confirmed(t, c, "esm", "member", "remove", "c1", "u2"); out["status"] != "removed" {
		t.Fatalf("remove: %v", out)
	}

	if r := leaftest.Run(t, c, "", false, "esm", "member", "remove", "c1", "u2", "--confirm", "gct1.x"); r.Code() != 5 || countMethod(fake, http.MethodDelete) != 1 {
		t.Fatalf("second remove: exit %d, DELETEs %d", r.Code(), countMethod(fake, http.MethodDelete))
	}

	// The server's refusal of an unknown user still reaches the exit code.
	if r := leaftest.Run(t, c, "", false, "esm", "member", "add", "c1", "-f", file(t, `{"userId":"unknown-9","roleName":"USER"}`)); r.Code() != 5 {
		t.Fatalf("unknown user: exit %d", r.Code())
	}
}

// memberAdds: add → re-add exists (no POST) → another role exit 6.
func memberAdds(t *testing.T, fake *gammafake.Server, c client.GraviteeClient) {
	t.Helper()

	posts := func() int { return countMethod(fake, http.MethodPost) }

	r := leaftest.Run(t, c, "", false, "esm", "member", "add", "c1", "-f", file(t, `{"userId":"u2","roleName":"USER"}`), "-o", "json")
	if out := leaftest.JSON(t, r); r.Err != nil || out["status"] != "added" || posts() != 1 {
		t.Fatalf("add: %v %s", r.Err, r.Stdout)
	}

	r = leaftest.Run(t, c, "", false, "esm", "member", "add", "c1", "-f", file(t, `{"userId":"u2","roleName":"USER"}`), "-o", "json")
	if r.Err != nil || leaftest.JSON(t, r)["status"] != "exists" || posts() != 1 {
		t.Fatalf("second add: %v %s, POSTs %d", r.Err, r.Stdout, posts())
	}

	if r = leaftest.Run(t, c, "", false, "esm", "member", "add", "c1", "-f", file(t, `{"userId":"u2","roleName":"OWNER"}`)); r.Code() != 6 || posts() != 1 {
		t.Fatalf("other role: exit %d, POSTs %d", r.Code(), posts())
	}
}

// memberRefusals: PRIMARY_OWNER as a role, as a transfer's new role, or a
// transfer without a user: exit 2 and no request at all.
func memberRefusals(t *testing.T, fake *gammafake.Server, c client.GraviteeClient) {
	t.Helper()

	for _, args := range [][]string{
		{"member", "add", "c1", "-f", file(t, `{"userId":"u3","roleName":"PRIMARY_OWNER"}`)},
		{"member", "update", "c1", "u2", "-f", file(t, `{"roleName":"PRIMARY_OWNER"}`)},
		{"member", "transfer-ownership", "c1", "-f", file(t, `{"userId":"u2","currentPrimaryOwnerNewRole":"PRIMARY_OWNER"}`)},
		{"member", "transfer-ownership", "c1", "-f", file(t, `{"currentPrimaryOwnerNewRole":"USER"}`)},
	} {
		before := len(fake.Requests())
		if r := leaftest.Run(t, c, "", false, append([]string{"esm"}, args...)...); r.Code() != 2 || len(fake.Requests()) != before {
			t.Fatalf("%v: exit %d, requests %d, want exit 2 and none", args[:2], r.Code(), len(fake.Requests())-before)
		}
	}

	// The primary owner (user-1): its role changes only by a transfer and it
	// cannot be removed; both are refused before the plan.
	for _, args := range [][]string{
		{"member", "update", "c1", "user-1", "-f", file(t, `{"roleName":"USER"}`)},
		{"member", "remove", "c1", "user-1"},
	} {
		if r := leaftest.Run(t, c, "", false, append([]string{"esm"}, args...)...); r.Code() != 6 || !strings.Contains(r.Stderr, "transfer") {
			t.Fatalf("%v: exit %d %s", args[:2], r.Code(), r.Stderr)
		}
	}
}

// memberUpdates: update → the same role again is unchanged (no PUT).
func memberUpdates(t *testing.T, fake *gammafake.Server, c client.GraviteeClient) {
	t.Helper()

	if out := confirmed(t, c, "esm", "member", "update", "c1", "u2", "-f", file(t, `{"roleName":"OWNER"}`)); out["status"] != "updated" || out["role"] != "OWNER" {
		t.Fatalf("update: %v", out)
	}

	r := leaftest.Run(t, c, "", false, "esm", "member", "update", "c1", "u2", "-f", file(t, `{"roleName":"OWNER"}`), "-o", "json")
	if r.Err != nil || leaftest.JSON(t, r)["status"] != "unchanged" || countMethod(fake, http.MethodPut) != 1 {
		t.Fatalf("same role: %v %s", r.Err, r.Stdout)
	}
}

// memberTransfers: transfer → re-run unchanged (no POST) → transfer back.
func memberTransfers(t *testing.T, fake *gammafake.Server, c client.GraviteeClient) {
	t.Helper()

	transfer := []string{"esm", "member", "transfer-ownership", "c1", "-f", file(t, `{"userId":"u2","currentPrimaryOwnerNewRole":"OWNER"}`)}
	if out := confirmed(t, c, transfer...); out["status"] != "transferred" || out["id"] != "u2" || out["previousOwner"] != "user-1" || out["previousOwnerRole"] != "OWNER" {
		t.Fatalf("transfer: %v", out)
	}

	mark := countMethod(fake, http.MethodPost)
	if r := leaftest.Run(t, c, "", false, append(transfer, "-o", "json")...); r.Err != nil || leaftest.JSON(t, r)["status"] != "unchanged" || countMethod(fake, http.MethodPost) != mark {
		t.Fatalf("second transfer: %v %s", r.Err, r.Stdout)
	}

	back := []string{"esm", "member", "transfer-ownership", "c1", "-f", file(t, `{"userId":"user-1","currentPrimaryOwnerNewRole":"USER"}`)}
	if out := confirmed(t, c, back...); out["id"] != "user-1" || out["previousOwnerRole"] != "USER" {
		t.Fatalf("transfer back: %v", out)
	}
}

// TestGroupLifeCycleAgainstTheFake: group add → exists → update → unchanged
// (the server would answer 400 api.exists) → remove → list empty.
func TestGroupLifeCycleAgainstTheFake(t *testing.T) {
	fake, c := fakeClient(t)

	if r := leaftest.Run(t, c, "", false, "esm", "group", "add", "c1", "-f", file(t, `{"groupId":"g1","roleName":"USER"}`), "-o", "json"); r.Err != nil || leaftest.JSON(t, r)["status"] != "added" {
		t.Fatalf("add: %v %s", r.Err, r.Stdout)
	}

	if r := leaftest.Run(t, c, "", false, "esm", "group", "add", "c1", "-f", file(t, `{"groupId":"g1","roleName":"USER"}`), "-o", "json"); r.Err != nil || leaftest.JSON(t, r)["status"] != "exists" {
		t.Fatalf("second add: %v %s", r.Err, r.Stdout)
	}

	if out := confirmed(t, c, "esm", "group", "update", "c1", "g1", "-f", file(t, `{"roleName":"OWNER"}`)); out["role"] != "OWNER" {
		t.Fatalf("update: %v", out)
	}

	if r := leaftest.Run(t, c, "", false, "esm", "group", "update", "c1", "g1", "-f", file(t, `{"roleName":"OWNER"}`), "-o", "json"); r.Err != nil || leaftest.JSON(t, r)["status"] != "unchanged" {
		t.Fatalf("same role: %v %s", r.Err, r.Stdout)
	}

	if out := confirmed(t, c, "esm", "group", "remove", "c1", "g1"); out["status"] != "removed" {
		t.Fatalf("remove: %v", out)
	}

	r := leaftest.Run(t, c, "", false, "esm", "group", "list", "c1", "-o", "json")
	if r.Err != nil || !strings.Contains(r.Stdout, `"totalCount": 0`) && !strings.Contains(r.Stdout, `"totalCount":0`) {
		t.Fatalf("list after remove: %v %s", r.Err, r.Stdout)
	}

	if n := countMethod(fake, http.MethodPost) + countMethod(fake, http.MethodPut) + countMethod(fake, http.MethodDelete); n != 3 {
		t.Fatalf("mutating requests = %d, want 3", n)
	}
}

// TestExplorerAgainstTheFake: every explorer read and the connection test
// exit 0 against the fake's live-shaped answers through a connection of
// the fake; an unknown connection is exit 5 and an unknown broker id exit
// 7 with a hint naming cluster describe (live answers, spike WP12-R2S2).
func TestExplorerAgainstTheFake(t *testing.T) {
	_, c := fakeClient(t)

	r := leaftest.Run(t, c, "", false, "esm", "connection", "create", "-f",
		file(t, `{"name":"dr-plain","target":{"type":"DIRECT_BROKER","bootstrapServers":"broker.example.com:9092"},"security":{"protocol":"PLAINTEXT"}}`), "-o", "json")
	c1, _ := leaftest.JSON(t, r)["id"].(string)

	if r.Err != nil || c1 == "" {
		t.Fatalf("connection create: %v %s", r.Err, r.Stderr)
	}

	for _, args := range [][]string{
		{"cluster", "describe", "--connection", c1},
		{"broker", "describe", "--connection", c1, "--broker", "0"},
		{"topic", "list", "--connection", c1},
		{"topic", "describe", "orders", "--connection", c1},
		{"consumer-group", "list", "--connection", c1, "--topic", "orders"},
		{"consumer-group", "describe", "billing", "--connection", c1},
		{"message", "browse", "orders", "--connection", c1, "--limit", "1"},
	} {
		if got := leaftest.Run(t, c, "", false, append(append([]string{"esm"}, args...), "-o", "json")...); got.Err != nil || leaftest.JSON(t, got) == nil {
			t.Fatalf("%v: %v %s", args[:2], got.Err, got.Stderr)
		}
	}

	draft := file(t, `{"target":{"type":"DIRECT_BROKER","bootstrapServers":"broker.example.com:9092"},"security":{"protocol":"PLAINTEXT"}}`)
	if out := confirmed(t, c, "esm", "connection", "test", "-f", draft); out["status"] != "reachable" || out["clusterId"] == nil {
		t.Fatalf("connection test: %v", out)
	}

	if r = leaftest.Run(t, c, "", false, "esm", "cluster", "describe", "--connection", "gone-1"); r.Code() != 5 {
		t.Fatalf("unknown connection: exit %d", r.Code())
	}

	r = leaftest.Run(t, c, "", false, "esm", "broker", "describe", "--connection", c1, "--broker", "7")
	if r.Code() != 7 || !strings.Contains(clierr.Classify(r.Err).Hint, "esm cluster describe --connection") {
		t.Fatalf("unknown broker: exit %d, err %v", r.Code(), r.Err)
	}
}

// TestConnectionUpdateKeepsTheSecretAgainstTheFake: a description update
// sends the security block as read (no secret) and the stored secret still
// authenticates; "security": null is a dangerous plan that drops it.
func TestConnectionUpdateKeepsTheSecretAgainstTheFake(t *testing.T) {
	_, c := fakeClient(t)

	body := file(t, `{"name":"dr-sasl","target":{"type":"DIRECT_BROKER","bootstrapServers":"broker.example.com:9092"},`+
		`"security":{"protocol":"SASL_PLAINTEXT","sasl":{"mechanism":{"type":"SCRAM-SHA-256","username":"svc"}}}}`)

	r := leaftest.Run(t, c, "placeholder-secret\n", false, "esm", "connection", "create", "-f", body, "--secret-stdin", "-o", "json")
	id, _ := leaftest.JSON(t, r)["id"].(string)

	if r.Err != nil || id == "" {
		t.Fatalf("create: %v %s", r.Err, r.Stderr)
	}

	patch := []string{"esm", "connection", "update", id, "-f", file(t, `{"description":"rotated nothing"}`)}

	_, plan := leaftest.Token(t, c, "", patch...)
	if plan["tier"] != "write" || !strings.Contains(planText(plan), "the server keeps it") {
		t.Fatalf("description plan: tier %v, notes %v", plan["tier"], plan["notes"])
	}

	if out := confirmed(t, c, patch...); out["status"] != "updated" {
		t.Fatalf("update: %v", out)
	}

	if r = leaftest.Run(t, c, "", false, "esm", "cluster", "describe", "--connection", id, "-o", "json"); r.Err != nil {
		t.Fatalf("describe after the update: %v %s", r.Err, r.Stderr)
	}

	drop := []string{"esm", "connection", "update", id, "-f", file(t, `{"security":null}`)}

	_, plan = leaftest.Token(t, c, "", drop...)
	if plan["tier"] != "dangerous" || !strings.Contains(planText(plan), "stored credentials are dropped") {
		t.Fatalf("drop plan: tier %v, notes %v", plan["tier"], plan["notes"])
	}
}

// planText is the plan as JSON text, to look for a note.
func planText(plan map[string]any) string {
	data, _ := json.Marshal(plan)

	return string(data)
}
