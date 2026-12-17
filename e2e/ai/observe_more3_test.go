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
	"strings"
	"testing"
	"time"
)

// The ESM connection schema|test|update,
// consumer group list|describe, group add|list|remove|update and member
// add|list|remove agree with the raw API field by field, page like the
// server, and re-run without a request.

// observeSchemaMatchesRaw: connection schema (default, CLUSTER, KAFKA_SERVICE)
// prints the raw schema as it is; an unknown --target is exit 2 with no
// request (the server answers 400).
func observeSchemaMatchesRaw(t *testing.T) {
	t.Helper()

	base := gammaBase + esmBase + "/connections/schema"

	for _, target := range []string{"", "CLUSTER", "KAFKA_SERVICE"} {
		raw, args := base, []string{"esm", "connection", "schema"}
		if target != "" {
			raw += "?target=" + target
			args = append(args, "--target", target)
		}

		_, rawBody := rawGet(t, raw)

		var want map[string]any
		if json.Unmarshal(rawBody, &want) != nil {
			t.Fatalf("raw schema %q: not a JSON object", target)
		}

		if got, _ := observeCLI(t, "O12.1", args...); !observeJSONEqual(got, want) {
			t.Fatalf("connection schema %q differs from the raw GET", target)
		}
	}

	observeRefusedRun(t, "O12.1", 2, nil, "esm", "connection", "schema", "--target", "NOPE")
}

// observeConnectionTestMatchesRaw: connection test of the fixture draft
// equals a raw _test (clusterId, brokerCount), a re-run answers the same,
// and nothing is saved under the draft's name.
func observeConnectionTestMatchesRaw(t *testing.T, draft string, body map[string]any) {
	t.Helper()

	raw := observeRaw(t, http.MethodPost, gammaBase+esmBase+"/connections/_test", body)

	for range 2 {
		doc, _ := observeCLI(t, "O12.8", "esm", "connection", "test", "-f", draft)
		if doc["status"] != "reachable" {
			t.Fatalf("connection test: %v", doc["status"])
		}

		observeSameFields(t, "connection test", doc, raw, "clusterId", "brokerCount")
	}

	name, _ := body["name"].(string)
	if _, listed := rawGet(t, gammaBase+esmBase+"/connections?q="+url.QueryEscape(name)); total(listed) != "0" {
		t.Fatalf("connection test saved %s connections", total(listed))
	}
}

// observeConsumerGroupsMatchRaw: consumer-group list (first page, both
// filters, --all) equals the raw list-consumer-groups of the same page;
// --per-page 101 is exit 2 with no request; describe equals the raw
// describe; an unknown group (raw 200 DEAD, empty) is exit 5.
func observeConsumerGroupsMatchRaw(t *testing.T, conn string) {
	t.Helper()

	list := gammaBase + esmBase + "/list-consumer-groups"
	keys := []string{"groupId", "state", "membersCount", "totalLag", "numTopics", "coordinator"}

	for _, c := range []struct {
		query  string
		filter map[string]any
		args   []string
	}{
		{"?page=1&perPage=10", nil, nil},
		{"?page=1&perPage=10", map[string]any{"nameFilter": "GCTL-E2E"}, []string{"--name-filter", "GCTL-E2E"}},
		{"?page=1&perPage=10", map[string]any{"topicFilter": "e2e-ord"}, []string{"--topic", "e2e-ord"}},
		{"?page=1&perPage=100", nil, []string{"--all"}},
	} {
		body := map[string]any{"connectionId": conn}
		for k, v := range c.filter {
			body[k] = v
		}

		raw := observeRaw(t, http.MethodPost, list+c.query, body)

		cli, _ := observeCLI(t, "O12.8", append([]string{"esm", "consumer-group", "list", "--connection", conn}, c.args...)...)
		if cliTotal(cli) != total(observeBytes(raw)) || len(observeItems(cli)) == 0 {
			t.Fatalf("consumer-group list %v: total %s, raw %s", c.args, cliTotal(cli), total(observeBytes(raw)))
		}

		for _, k := range keys {
			if observeField(observeItems(cli), k) != observeField(observeItems(raw), k) {
				t.Fatalf("consumer-group list %v: %s differs from the raw POST", c.args, k)
			}
		}
	}

	// The spec says topicFilter matches "this topic"; 4.14.3 matches a part
	// of the name and the flag help says so.
	if raw := observeRaw(t, http.MethodPost, list, map[string]any{"connectionId": conn, "topicFilter": "nope-" + runID}); total(observeBytes(raw)) != "0" {
		t.Fatalf("topicFilter of an absent topic: %s groups", total(observeBytes(raw)))
	}

	observeRefusedRun(t, "O12.8", 2, nil, "esm", "consumer-group", "list", "--connection", conn, "--per-page", "101")

	group := kafkaFixtureGroup
	raw := observeRaw(t, http.MethodPost, gammaBase+esmBase+"/describe-consumer-group", map[string]any{"connectionId": conn, "groupId": group})
	cli, _ := observeCLI(t, "O12.8", "esm", "consumer-group", "describe", group, "--connection", conn)
	observeSameFields(t, "consumer-group describe", cli, raw, "groupId", "state", "coordinator", "partitionAssignor", "members", "offsets")

	unknown := runPrefix() + "no-group"
	status, body := rawDoJSON(t, http.MethodPost, gammaBase+esmBase+"/describe-consumer-group", map[string]any{"connectionId": conn, "groupId": unknown})

	var dead map[string]any
	_ = json.Unmarshal(body, &dead)
	t.Logf("Describe-consumer-group of an unknown id -> %d state %v", status, dead["state"])

	if status != http.StatusOK || dead["state"] != "DEAD" {
		t.Fatalf("unknown group: raw %d %v, want 200 DEAD (the control)", status, dead["state"])
	}

	mark, r := observeDescribeUnknownGroup(t, conn, unknown, group)

	if n := methodsSince(t, mark, http.MethodPost); n != 1 || !strings.Contains(r.Stderr, "consumer-group list") {
		t.Fatalf("unknown group: %d POSTs (want 1), hint present %v", n, strings.Contains(r.Stderr, "consumer-group list"))
	}
}

// observeExplorerRetryPause is the wait before the one retry of an explorer
// read the server answered 502.
const observeExplorerRetryPause = 5 * time.Second

// observeDescribeUnknownGroup runs `esm consumer-group describe` of an unknown
// group and wants exit 5 with no PUT or DELETE. The Kafka explorer behind
// the control plane can answer 502 CONNECTION_FAILED when the broker is slow
// (run 76c66c94: four 200s, then a 502, during host sleep): such an exit 9
// is retried once; a second one is SKIP external-drift (the K5b.6b
// pattern) with a control: a raw describe of the fixture group. Any other
// outcome stays fatal. It returns the request mark of the counted attempt
// and its result.
func observeDescribeUnknownGroup(t *testing.T, conn, unknown, group string) (int, Result) {
	t.Helper()

	args := []string{"esm", "consumer-group", "describe", unknown, "--connection", conn}

	for attempt := 1; ; attempt++ {
		mark := len(requestsOf(t))
		r := runCLI(t, "O12.8", CLIOpts{}, "gctl", append(append([]string{"ai"}, args...), "-o", "json")...)

		if r.Code == 9 && observeExplorer502Since(t, mark, "/describe-consumer-group") {
			if attempt == 1 {
				t.Logf("O12.8: describe-consumer-group answered 502 (the explorer could not reach the broker in time); one retry")
				time.Sleep(observeExplorerRetryPause)

				continue
			}

			status, _ := rawDoJSON(t, http.MethodPost, gammaBase+esmBase+"/describe-consumer-group",
				map[string]any{"connectionId": conn, "groupId": group})
			t.Skipf("external-drift: describe-consumer-group answered 502 twice (the control plane's Kafka explorer "+
				"could not reach the fixture broker); control: a raw describe of the fixture group then gave %d", status)
		}

		if r.Code != 5 {
			t.Fatalf("%v: exit %d, want 5 (stderr first line %q)", args, r.Code, firstLine(r.Stderr))
		}

		if r.Stdout != "" {
			t.Fatalf("%v: a refusal printed on stdout", args)
		}

		assertNoSecrets(t, r.Stderr, "")

		for i, rec := range requestsOf(t) {
			if i >= mark && !rec.Blocked && (rec.Method == http.MethodPut || rec.Method == http.MethodDelete) {
				t.Fatalf("%v: sent %s %s", args, rec.Method, rec.Path)
			}
		}

		return mark, r
	}
}

// observeExplorer502Since reports a forwarded POST to the explorer route since
// mark that the server answered 502.
func observeExplorer502Since(t *testing.T, mark int, route string) bool {
	t.Helper()

	for i, rec := range requestsOf(t) {
		if i >= mark && !rec.Blocked && rec.Method == http.MethodPost && strings.HasSuffix(rec.Path, route) && rec.Status == http.StatusBadGateway {
			return true
		}
	}

	return false
}

// observeTopicPagesMatchRaw: topic list pages like the raw list-topics.
func observeTopicPagesMatchRaw(t *testing.T, conn string) {
	t.Helper()

	raw := observeRaw(t, http.MethodPost, gammaBase+esmBase+"/list-topics?page=1&perPage=1", map[string]any{"connectionId": conn})

	cli, _ := observeCLI(t, "O12.8", "esm", "topic", "list", "--connection", conn, "--per-page", "1")
	if cliTotal(cli) != total(observeBytes(raw)) || observeField(observeItems(cli), "name") != observeField(observeItems(raw), "name") {
		t.Fatal("topic list --per-page 1 differs from the raw page")
	}

	all := observeRaw(t, http.MethodPost, gammaBase+esmBase+"/list-topics?page=1&perPage=100", map[string]any{"connectionId": conn})

	cli, _ = observeCLI(t, "O12.8", "esm", "topic", "list", "--connection", conn, "--all")
	if observeNames(observeItems(cli)) != observeNames(observeItems(all)) {
		t.Fatal("topic list --all differs from the raw topics")
	}
}

// observeGroupListMatchesRaw: group list equals the raw members/groups list.
func observeGroupListMatchesRaw(t *testing.T, conn, group, role string) {
	t.Helper()

	_, body := rawGet(t, gammaBase+esmBase+"/connections/"+url.PathEscape(conn)+"/members/groups")

	var raw []any
	if json.Unmarshal(body, &raw) != nil {
		t.Fatal("raw group list: not an array")
	}

	cli, _ := observeCLI(t, "O12.9", "esm", "group", "list", conn)
	if data, _ := cli["data"].([]any); !observeJSONEqual(data, raw) {
		t.Fatal("group list differs from the raw list")
	}

	for _, g := range observeItems(cli) {
		if g["id"] == group && g["roleName"] != role {
			t.Fatalf("group %s role %v, want %s", group, g["roleName"], role)
		}
	}
}

// observeMemberListMatchesRaw: member list equals the raw member list.
func observeMemberListMatchesRaw(t *testing.T, id, conn string) {
	t.Helper()

	_, body := rawGet(t, gammaBase+esmBase+"/connections/"+url.PathEscape(conn)+"/members")

	var raw []any
	if json.Unmarshal(body, &raw) != nil {
		t.Fatal("raw member list: not an array")
	}

	cli, _ := observeCLI(t, id, "esm", "member", "list", conn)
	if data, _ := cli["data"].([]any); !observeJSONEqual(data, raw) {
		t.Fatal("member list differs from the raw list")
	}
}

// observeGroupAbsent: update and remove of a group the connection does not
// list are exit 5 before any write (remove with the token of the removed
// group's plan, as a re-run would send it).
func observeGroupAbsent(t *testing.T, conn, group, token string) {
	t.Helper()

	absent := "00000000-0000-4000-8000-000000000000"
	observeRefusedRun(t, "O12.9", 5, []string{http.MethodPut}, "esm", "group", "update", conn, absent, "-f", observeFile(t, map[string]any{"roleName": "OWNER"}))
	observeRefusedRun(t, "O12.9", 5, []string{http.MethodDelete}, "esm", "group", "remove", conn, group, "--confirm", token)
}

// observeConnectionRetarget confirms the dangerous retarget of a connection
// that stores credentials (refused without its token in
// observeConnectionUpdates): one PUT, the raw target is the new one, and the
// stored secret is still not returned.
func observeConnectionRetarget(t *testing.T, id, path, secret string) {
	t.Helper()

	target := map[string]any{"type": "DIRECT_BROKER", "bootstrapServers": "other.example.com:9092"}
	retarget := []string{"esm", "connection", "update", id, "-f", observeFile(t, map[string]any{"target": target})}
	token, _ := observeToken(t, "O12.5", retarget...)

	mark := len(requestsOf(t))
	if doc, _ := observeCLI(t, "O12.5", append(retarget, "--confirm", token)...); doc["status"] != "updated" {
		t.Fatalf("retarget: %v", doc["status"])
	}

	if n := methodsSince(t, mark, http.MethodPut); n != 1 {
		t.Fatalf("retarget sent %d PUTs, want 1", n)
	}

	_, raw := rawGet(t, path)

	var stored map[string]any
	_ = json.Unmarshal(raw, &stored)

	if !observeJSONEqual(stored["target"], target) || strings.Contains(string(raw), secret) {
		t.Fatal("retarget read back: the target is not the new one, or the secret was returned")
	}
}
