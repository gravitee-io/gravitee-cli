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
	"fmt"
	"net/http"
	"net/url"
	"testing"
)

// observe ESM live tests beyond O12.5: the explorer reads through a
// Kafka fixture (O12.8) and the group leaves on an APIM environment
// group of the run, plus the member leaves' request shapes (O12.9).

const esmBase = "/modules/esm/kafka-explorer"

// observeConnection creates a PLAINTEXT connection of this run to bootstrap
// with the CLI, registers it and deletes it at the end of the test.
func observeConnection(t *testing.T, id, suffix, bootstrap string) (string, string) {
	t.Helper()

	body := map[string]any{
		"name": runPrefix() + suffix, "description": "gctl ai e2e; deleted by its run",
		"target":   map[string]any{"type": "DIRECT_BROKER", "bootstrapServers": bootstrap},
		"security": map[string]any{"protocol": "PLAINTEXT"},
	}

	file := observeFile(t, body)
	doc, _ := observeCLI(t, id, "esm", "connection", "create", "-f", file)

	conn, _ := doc["id"].(string)
	if doc["status"] != "created" || conn == "" {
		t.Fatalf("connection create: %v", doc["status"])
	}

	proxy.Register(conn)
	path := gammaBase + esmBase + "/connections/" + url.PathEscape(conn)

	t.Cleanup(func() {
		if status, _ := rawGet(t, path); status == http.StatusOK {
			code, _ := rawDoJSON(t, http.MethodDelete, path, nil)
			t.Logf("cleanup delete connection: %d", code)
		}
	})

	// A connection without credentials: the same file again is "exists".
	observeCreateExists(t, id, conn, file, "esm", "connection", "create")

	return conn, path
}

// observeDeleteConnection deletes with the dry-run token and checks the 404.
func observeDeleteConnection(t *testing.T, id, conn, path string) {
	t.Helper()

	token, tier := observeToken(t, id, "esm", "connection", "delete", conn)
	if tier != "dangerous" {
		t.Fatalf("delete tier %q", tier)
	}

	if doc, _ := observeCLI(t, id, "esm", "connection", "delete", conn, "--confirm", token); doc["status"] != "deleted" {
		t.Fatalf("delete: %v", doc["status"])
	}

	if status, _ := rawGet(t, path); status != http.StatusNotFound {
		t.Fatalf("after delete: %d", status)
	}
}

func listData(doc map[string]any) []map[string]any {
	raw, _ := doc["data"].([]any)
	out := make([]map[string]any, 0, len(raw))

	for _, x := range raw {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}

	return out
}

// TestO12_8_ESMExplorerThroughAKafkaFixture: connection test of the fixture
// draft (W, nothing saved) → a connection of the run to the fixture →
// cluster, broker, topic and consumer-group describe/list and message
// browse all exit 0 with clean output; the topic list agrees with a raw
// POST → delete (D). Needs E2E_KAFKA_BOOTSTRAP: a disposable Kafka-compatible
// broker as the ESM backend reaches it, seeded with one topic holding a few
// synthetic messages and one consumer group: the operator's, or one the
// test starts and removes itself (observeKafkaFixture; no SKIP reason).
func TestO12_8_ESMExplorerThroughAKafkaFixture(t *testing.T) {
	requireWrite(t)
	observeKafkaFixture(t, "8")

	bootstrap := kafkaBootstrap()

	draftBody := map[string]any{
		"name":     runPrefix() + "8t",
		"target":   map[string]any{"type": "DIRECT_BROKER", "bootstrapServers": bootstrap},
		"security": map[string]any{"protocol": "PLAINTEXT"},
	}
	draft := observeFile(t, draftBody)

	if doc, _ := observeCLI(t, "O12.8", "esm", "connection", "test", "-f", draft); doc["status"] != "reachable" || doc["clusterId"] == nil {
		t.Fatalf("connection test: status %v, clusterId present %v", doc["status"], doc["clusterId"] != nil)
	}

	observeConnectionTestMatchesRaw(t, draft, draftBody)

	conn, path := observeConnection(t, "O12.8", "8", bootstrap)

	cluster, _ := observeCLI(t, "O12.8", "esm", "cluster", "describe", "--connection", conn)

	controller, _ := cluster["controller"].(map[string]any)
	if cluster["clusterId"] == nil || controller == nil {
		t.Fatalf("cluster describe: clusterId present %v, controller present %v", cluster["clusterId"] != nil, controller != nil)
	}

	if broker, _ := observeCLI(t, "O12.8", "esm", "broker", "describe", "--connection", conn, "--broker", fmt.Sprint(controller["id"])); broker["isController"] != true {
		t.Fatalf("broker describe: isController %v", broker["isController"])
	}

	observeDescribesMatchRaw(t, conn, cluster, fmt.Sprint(controller["id"]))

	topics, _ := observeCLI(t, "O12.8", "esm", "topic", "list", "--connection", conn)

	_, raw := rawDoJSON(t, http.MethodPost, gammaBase+esmBase+"/list-topics", map[string]any{"connectionId": conn})
	if got, want := cliTotal(topics), total(raw); got != want {
		t.Fatalf("topic list total: CLI %s, raw %s", got, want)
	}

	topic := ""

	for _, tp := range listData(topics) {
		if tp["internal"] == false {
			topic, _ = tp["name"].(string)

			break
		}
	}

	if topic == "" {
		t.Fatal("the fixture has no topic of its own")
	}

	if d, _ := observeCLI(t, "O12.8", "esm", "topic", "describe", topic, "--connection", conn); d["name"] != topic || d["partitions"] == nil {
		t.Fatalf("topic describe: name matches %v, partitions present %v", d["name"] == topic, d["partitions"] != nil)
	}

	groups := listData(func() map[string]any {
		doc, _ := observeCLI(t, "O12.8", "esm", "consumer-group", "list", "--connection", conn)

		return doc
	}())
	if len(groups) == 0 {
		t.Fatal("the fixture has no consumer group")
	}

	group, _ := groups[0]["groupId"].(string)
	if d, _ := observeCLI(t, "O12.8", "esm", "consumer-group", "describe", group, "--connection", conn); d["groupId"] != group || d["offsets"] == nil {
		t.Fatalf("consumer-group describe: groupId matches %v, offsets present %v", d["groupId"] == group, d["offsets"] != nil)
	}

	observeConsumerGroupsMatchRaw(t, conn)
	observeTopicPagesMatchRaw(t, conn)
	observeTopicsAndMessages(t, conn)

	msgs, _ := observeCLI(t, "O12.8", "esm", "message", "browse", topic, "--connection", conn, "--limit", "2", "--offset-mode", "OLDEST")
	if n := len(listData(msgs)); n < 1 || n > 2 {
		t.Fatalf("message browse returned %d messages, want 1-2", n)
	}

	observeDeleteConnection(t, "O12.8", conn, path)
	assertNoFenceBlocks(t)
}

// TestO12_9_ESMGroupsAndMemberShapes: an APIM environment group of the run
// → group add (W) → the same add again "exists" with 0 POST, another role
// exit 6 with 0 POST → update to OWNER (1 PUT) → again "unchanged" with 0
// PUT → remove refused without its token (0 DELETE) → remove (D) → the list
// is empty. Member leaves (no second user on the stack): the request
// shapes reach the server and its refusals map to exit codes: add of an
// unknown user → 404 user.notFound (exit 5), transfer to an unknown user →
// 404 (exit 5); adding the primary owner with another role is exit 6
// before any request.
func TestO12_9_ESMGroupsAndMemberShapes(t *testing.T) {
	requireWrite(t)

	conn, path := observeConnection(t, "O12.9", "9", "broker.example.com:9092")

	org, env := orgEnv()
	groupsPath := "/management/organizations/" + org + "/environments/" + env + "/configuration/groups"

	status, body := rawDoJSON(t, http.MethodPost, groupsPath, map[string]any{"name": runPrefix() + "9g"})

	var created struct {
		ID string `json:"id"`
	}

	if status != http.StatusCreated || json.Unmarshal(body, &created) != nil || created.ID == "" {
		t.Fatalf("environment group create: %d", status)
	}

	group := created.ID
	proxy.Register(group)

	t.Cleanup(func() {
		code, _ := rawDoJSON(t, http.MethodDelete, groupsPath+"/"+url.PathEscape(group), nil)
		t.Logf("cleanup delete environment group: %d", code)
	})

	add := observeFile(t, map[string]any{"groupId": group, "roleName": "USER"})

	if doc, _ := observeCLI(t, "O12.9", "esm", "group", "add", conn, "-f", add); doc["status"] != "added" || doc["role"] != "USER" {
		t.Fatalf("group add: %v, role %v", doc["status"], doc["role"])
	}

	observeGroupListMatchesRaw(t, conn, group, "USER")

	mark := len(requestsOf(t))
	if doc, _ := observeCLI(t, "O12.9", "esm", "group", "add", conn, "-f", add); doc["status"] != "exists" {
		t.Fatalf("second group add: %v", doc["status"])
	}

	other := observeFile(t, map[string]any{"groupId": group, "roleName": "OWNER"})
	if r := runCLI(t, "O12.9", CLIOpts{}, "gctl", "ai", "esm", "group", "add", conn, "-f", other, "-o", "json"); r.Code != 6 {
		t.Fatalf("group add with another role: exit %d, want 6", r.Code)
	}

	if n := methodsSince(t, mark, http.MethodPost); n != 0 {
		t.Fatalf("idempotent adds sent %d POSTs", n)
	}

	owner := observeFile(t, map[string]any{"roleName": "OWNER"})

	mark = len(requestsOf(t))
	if doc, _ := observeCLI(t, "O12.9", "esm", "group", "update", conn, group, "-f", owner); doc["status"] != "updated" || doc["role"] != "OWNER" {
		t.Fatalf("group update: %v, role %v", doc["status"], doc["role"])
	}

	if doc, _ := observeCLI(t, "O12.9", "esm", "group", "update", conn, group, "-f", owner); doc["status"] != "unchanged" {
		t.Fatalf("second group update: %v", doc["status"])
	}

	if n := methodsSince(t, mark, http.MethodPut); n != 1 {
		t.Fatalf("group updates sent %d PUTs, want 1", n)
	}

	observeGroupListMatchesRaw(t, conn, group, "OWNER")

	mark = len(requestsOf(t))
	if r := runCLI(t, "O12.9", CLIOpts{}, "gctl", "ai", "esm", "group", "remove", conn, group, "-o", "json"); r.Code != 2 {
		t.Fatalf("group remove without a token: exit %d, want 2", r.Code)
	}

	if n := methodsSince(t, mark, http.MethodDelete); n != 0 {
		t.Fatalf("remove without a token sent %d DELETEs", n)
	}

	token, tier := observeToken(t, "O12.9", "esm", "group", "remove", conn, group)
	if tier != "dangerous" {
		t.Fatalf("group remove tier %q", tier)
	}

	if doc, _ := observeCLI(t, "O12.9", "esm", "group", "remove", conn, group, "--confirm", token); doc["status"] != "removed" {
		t.Fatalf("group remove: %v", doc["status"])
	}

	if doc, _ := observeCLI(t, "O12.9", "esm", "group", "list", conn); cliTotal(doc) != "0" {
		t.Fatalf("groups after remove: %s", cliTotal(doc))
	}

	observeGroupListMatchesRaw(t, conn, group, "")
	observeGroupAbsent(t, conn, group, token)

	observeMemberShapes(t, conn)
	observeDeleteConnection(t, "O12.9", conn, path)
	assertNoFenceBlocks(t)
}

// observeMemberShapes sends the member requests the stack can answer without a
// second user and checks the server's refusal and the exit code.
func observeMemberShapes(t *testing.T, conn string) {
	t.Helper()

	members, _ := observeCLI(t, "O12.9", "esm", "member", "list", conn)

	owners := listData(members)
	if len(owners) != 1 {
		t.Fatalf("a new connection has %d members, want its primary owner only", len(owners))
	}

	me, _ := owners[0]["id"].(string)
	unknown := "00000000-0000-4000-8000-000000000000"

	cases := []struct {
		args []string
		code int
		want string // the request that must reach the server
	}{
		{[]string{"member", "add", conn, "-f", observeFile(t, map[string]any{"userId": unknown, "roleName": "USER"})}, 5, http.MethodPost},
		// The primary owner is already on the connection with that role:
		// another role is a conflict before any request (the member PUT
		// route carries a user id the fence cannot own; its shape is in
		// live probe), the same role is "exists".
		{[]string{"member", "add", conn, "-f", observeFile(t, map[string]any{"userId": me, "roleName": "USER"})}, 6, ""},
	}

	for _, c := range cases {
		mark := len(requestsOf(t))
		if r := runCLI(t, "O12.9", CLIOpts{}, "gctl", append(append([]string{"ai", "esm"}, c.args...), "-o", "json")...); r.Code != c.code {
			t.Fatalf("%v: exit %d, want %d", c.args[:2], r.Code, c.code)
		}

		if c.want == "" {
			if n := methodsSince(t, mark, http.MethodPost) + methodsSince(t, mark, http.MethodPut); n != 0 {
				t.Fatalf("%v sent %d mutating requests, want 0", c.args[:2], n)
			}

			continue
		}

		if n := methodsSince(t, mark, c.want); n != 1 {
			t.Fatalf("%v sent %d %s, want 1", c.args[:2], n, c.want)
		}
	}

	transfer := []string{"esm", "member", "transfer-ownership", conn, "-f", observeFile(t, map[string]any{"userId": unknown, "currentPrimaryOwnerNewRole": "OWNER"})}

	token, tier := observeToken(t, "O12.9", transfer...)
	if tier != "dangerous" {
		t.Fatalf("transfer tier %q", tier)
	}

	mark := len(requestsOf(t))
	if r := runCLI(t, "O12.9", CLIOpts{}, "gctl", append(append([]string{"ai"}, transfer...), "--confirm", token, "-o", "json")...); r.Code != 5 {
		t.Fatalf("transfer to an unknown user: exit %d, want 5", r.Code)
	}

	if n := methodsSince(t, mark, http.MethodPost); n != 1 {
		t.Fatalf("transfer sent %d POSTs, want 1", n)
	}

	if doc, _ := observeCLI(t, "O12.9", "esm", "member", "list", conn); len(listData(doc)) != 1 {
		t.Fatal("the members changed after the refused requests")
	}
}
