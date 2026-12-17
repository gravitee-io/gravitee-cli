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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/observe/leaf/leaftest"
)

const esm = "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/esm/kafka-explorer"

const conn = `{"id":"c1","name":"dr-conn","crossId":"dr-conn","target":{"type":"DIRECT_BROKER","bootstrapServers":"broker.example.com:9092"},
"security":{"protocol":"SASL_PLAINTEXT","sasl":{"mechanism":{"type":"PLAIN","username":"svc"}}},"groups":[]}`

const members = `[{"id":"u1","displayName":"owner","roles":[{"scope":"EXPLORER","name":"PRIMARY_OWNER"}]},{"id":"u2","displayName":"x","roles":[]}]`

func file(t *testing.T, body string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "body.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

func TestReadRoutes(t *testing.T) {
	cases := []struct {
		args  []string
		route leaftest.Route
		want  string
	}{
		{[]string{"connection", "list", "--search", "dr"}, leaftest.R("GET", "connections", `{"data":[],"pagination":{"totalCount":0}}`),
			"GET " + esm + "/connections?page=1&perPage=10&q=dr"},
		{[]string{"connection", "get", "c1"}, leaftest.R("GET", "connections/c1", conn), "GET " + esm + "/connections/c1"},
		{[]string{"connection", "schema", "--target", "KAFKA_SERVICE"}, leaftest.R("GET", "schema", `{}`),
			"GET " + esm + "/connections/schema?target=KAFKA_SERVICE"},
		{[]string{"connection", "permissions", "c1"}, leaftest.R("GET", "permissions", `{}`), "GET " + esm + "/connections/c1/permissions"},
		{[]string{"member", "list", "c1"}, leaftest.R("GET", "members$", members), "GET " + esm + "/connections/c1/members"},
		{[]string{"group", "list", "c1"}, leaftest.R("GET", "groups$", `[]`), "GET " + esm + "/connections/c1/members/groups"},
		{[]string{"cluster", "describe", "--connection", "c1"}, leaftest.R("POST", "describe-cluster", `{}`), "POST " + esm + "/describe-cluster"},
		{[]string{"broker", "describe", "--connection", "c1", "--broker", "2"}, leaftest.R("POST", "describe-broker", `{}`),
			"POST " + esm + "/describe-broker"},
		{[]string{"topic", "list", "--connection", "c1"}, leaftest.R("POST", "list-topics", `{"data":[]}`), "POST " + esm + "/list-topics?page=1&perPage=10"},
		{[]string{"topic", "describe", "orders", "--connection", "c1"}, leaftest.R("POST", "describe-topic", `{}`), "POST " + esm + "/describe-topic"},
		{[]string{"consumer-group", "list", "--connection", "c1"}, leaftest.R("POST", "list-consumer-groups", `{"data":[]}`),
			"POST " + esm + "/list-consumer-groups?page=1&perPage=10"},
		{[]string{"consumer-group", "describe", "billing", "--connection", "c1"}, leaftest.R("POST", "describe-consumer-group", `{}`),
			"POST " + esm + "/describe-consumer-group"},
		{[]string{"message", "browse", "orders", "--connection", "c1", "--limit", "100"}, leaftest.R("POST", "browse-messages", `{"data":[]}`),
			"POST " + esm + "/browse-messages?limit=100"},
	}

	for _, c := range cases {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			s := leaftest.New(c.route)

			r := leaftest.Run(t, s, "", false, append(append([]string{"esm"}, c.args...), "-o", "json")...)
			if r.Err != nil {
				t.Fatalf("%v %s", r.Err, r.Stderr)
			}

			if got := s.Strings(); len(got) != 1 || got[0] != c.want {
				t.Fatalf("calls %v, want %s", got, c.want)
			}
		})
	}
}

// TestExplorerBodies pins the explorer request bodies (spec, 07 P1b-7).
func TestExplorerBodies(t *testing.T) {
	cases := map[string][]string{
		`{"brokerId":2,"connectionId":"c1"}`:                               {"broker", "describe", "--connection", "c1", "--broker", "2"},
		`{"connectionId":"c1","nameFilter":"ord"}`:                         {"topic", "list", "--connection", "c1", "--name-filter", "ord"},
		`{"connectionId":"c1","topicName":"orders"}`:                       {"topic", "describe", "orders", "--connection", "c1"},
		`{"connectionId":"c1","topicFilter":"orders"}`:                     {"consumer-group", "list", "--connection", "c1", "--topic", "orders"},
		`{"connectionId":"c1","groupId":"billing"}`:                        {"consumer-group", "describe", "billing", "--connection", "c1"},
		`{"connectionId":"c1","offsetMode":"NEWEST","topicName":"orders"}`: {"message", "browse", "orders", "--connection", "c1"},
		`{"connectionId":"c1","offsetMode":"SPECIFIC","offsetValue":42,"partition":0,"topicName":"orders","valueFilter":"x"}`: {
			"message", "browse", "orders", "--connection", "c1", "--offset-mode", "specific", "--offset", "42", "--partition", "0", "--value-filter", "x",
		},
	}

	for want, args := range cases {
		s := leaftest.New(leaftest.R("POST", ".", `{"data":[]}`))

		if r := leaftest.Run(t, s, "", false, append(append([]string{"esm"}, args...), "-o", "json")...); r.Err != nil {
			t.Fatalf("%v: %v", args, r.Err)
		}

		if got, _ := json.Marshal(s.LastBody(t)); string(got) != want {
			t.Errorf("%v body\n got %s\nwant %s", args, got, want)
		}
	}
}

func TestRefusalsBeforeAnyCall(t *testing.T) {
	for _, args := range [][]string{
		{"message", "browse", "orders", "--connection", "c1", "--limit", "101"},
		{"message", "browse", "orders", "--connection", "c1", "--limit", "0"},
		{"message", "browse", "orders", "--connection", "c1", "--offset-mode", "LATEST"},
		{"message", "browse", "orders", "--connection", "c1", "--offset-mode", "TIMESTAMP"},
		{"message", "browse", "orders"},
		{"broker", "describe", "--connection", "c1", "--broker", "-3"},
		{"topic", "describe", "--connection", "c1"},
		{"connection", "schema", "--target", "BROKER"},
		{"connection", "get", "../c1"},
		{"connection", "list", "--per-page", "0"},
		{"connection", "create", "-f", "/nonexistent/conn.json"},
	} {
		s := leaftest.New()
		if r := leaftest.Run(t, s, "", false, append([]string{"esm"}, args...)...); r.Code() != 2 || len(s.Calls()) != 0 {
			t.Errorf("%v: exit %d, calls %v (%v)", args, r.Code(), s.Strings(), r.Err)
		}
	}
}

// TestConnectionCreateSecretStdin: the SASL secret comes from stdin, goes
// into the mechanism, never reaches stdout or stderr (07 P1b-5, SEC-03).
func TestConnectionCreateSecretStdin(t *testing.T) {
	secret := "s3cr3t-from-stdin-0123456789"
	body := `{"name":"dr-conn","target":{"type":"DIRECT_BROKER","bootstrapServers":"broker.example.com:9092"},
"security":{"protocol":"SASL_PLAINTEXT","sasl":{"mechanism":{"type":"PLAIN","username":"svc"}}}}`

	s := leaftest.New(leaftest.R("GET", `connections\?`, emptyList), leaftest.R("POST", "connections$", conn), leaftest.R("GET", "connections/c1$", conn))

	r := leaftest.Run(t, s, secret+"\n", false, "esm", "connection", "create", "-f", file(t, body), "--secret-stdin", "-o", "json")
	if r.Err != nil {
		t.Fatalf("%v %s", r.Err, r.Stderr)
	}

	sent, _ := json.Marshal(s.LastBody(t))
	if !strings.Contains(string(sent), `"password":"`+secret+`"`) {
		t.Fatalf("the secret is not in the request body")
	}

	if strings.Contains(r.Stdout+r.Stderr, secret) {
		t.Fatal("the secret reached the output")
	}

	if out := leaftest.JSON(t, r); out["status"] != "created" || out["id"] != "c1" {
		t.Fatalf("result = %v", out)
	}

	// A server error that echoes the secret is scrubbed.
	s = leaftest.New(leaftest.R("GET", `connections\?`, emptyList), leaftest.E("POST", "connections$", 400, `{"message":"bad password `+secret+`"}`))

	r = leaftest.Run(t, s, secret+"\n", false, "esm", "connection", "create", "-f", file(t, body), "--secret-stdin", "-o", "json")
	if r.Code() != 7 || strings.Contains(r.Stdout+r.Stderr, secret) {
		t.Fatalf("echo: exit %d, leaked %v", r.Code(), strings.Contains(r.Stderr, secret))
	}

	// --secret-stdin with no SASL mechanism, or nothing on stdin: exit 2, no call.
	for _, c := range []struct{ body, stdin string }{{`{"name":"x","target":{"type":"CLUSTER"}}`, secret}, {body, ""}} {
		s = leaftest.New()
		if r = leaftest.Run(t, s, c.stdin, false, "esm", "connection", "create", "-f", file(t, c.body), "--secret-stdin"); r.Code() != 2 || len(s.Calls()) != 0 {
			t.Errorf("exit %d, calls %v", r.Code(), s.Strings())
		}
	}
}

func TestConnectionUpdateDeleteTest(t *testing.T) {
	// Same values: zero PUTs; a change: one PUT with the merged fields.
	s := leaftest.New(leaftest.R("GET", "connections/c1$", conn), leaftest.R("PUT", "connections/c1$", conn))
	if r := leaftest.Run(t, s, "", false, "esm", "connection", "update", "c1", "-f", file(t, `{"name":"dr-conn"}`)); r.Err != nil || len(s.Mutating()) != 0 {
		t.Fatalf("no-op: %v, mutating %v", r.Err, s.Mutating())
	}

	renamed := strings.Replace(conn, `"name":"dr-conn"`, `"name":"dr-conn-2"`, 1)
	s = leaftest.New(leaftest.Route{Method: "GET", Pattern: "connections/c1$", Bodies: []string{conn, renamed}},
		leaftest.R("PUT", "connections/c1$", renamed))

	if r := leaftest.Run(t, s, "", false, "esm", "connection", "update", "c1", "-f", file(t, `{"name":"dr-conn-2","crossId":"no"}`)); r.Err != nil {
		t.Fatalf("update: %v", r.Err)
	}

	if b := s.LastBody(t); b["name"] != "dr-conn-2" || b["crossId"] != nil || b["id"] != nil || b["target"] == nil {
		t.Fatalf("PUT body = %v", b)
	}

	s = leaftest.New(leaftest.R("GET", "connections/c1$", conn), leaftest.R("DELETE", "connections/c1$", ``))
	if r := leaftest.Run(t, s, "", false, "esm", "connection", "delete", "c1"); r.Code() != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("delete without token: exit %d", r.Code())
	}

	s = leaftest.New(leaftest.R("POST", "_test", `{"clusterId":"k1"}`))

	r := leaftest.Run(t, s, "", false, "esm", "connection", "test", "-f", file(t, `{"target":{"type":"DIRECT_BROKER","bootstrapServers":"b:9092"}}`), "-o", "json")
	if r.Err != nil || leaftest.JSON(t, r)["status"] != "reachable" {
		t.Fatalf("test: %v %s", r.Err, r.Stdout)
	}
}

func TestMembersAndGroups(t *testing.T) {
	afterAdd := members[:len(members)-1] + `,{"id":"u3","displayName":"new","roles":[{"name":"USER"}]}]`

	// The existence list (u3 absent), the POST, then the read-back list.
	s := leaftest.New(leaftest.R("POST", "members$", ``), leaftest.Route{Method: "GET", Pattern: "members$", Bodies: []string{members, afterAdd}})

	r := leaftest.Run(t, s, "", false, "esm", "member", "add", "c1", "-f", file(t, `{"userId":"u3","roleName":"USER"}`), "-o", "json")
	if r.Err != nil || leaftest.JSON(t, r)["status"] != "added" {
		t.Fatalf("add: %v %s", r.Err, r.Stdout)
	}

	s = leaftest.New(leaftest.R("POST", "members$", ``), leaftest.R("GET", "members$", members))
	if r = leaftest.Run(t, s, "", false, "esm", "member", "add", "c1", "-f", file(t, `{"userId":"u3","roleName":"USER"}`)); r.Code() != 6 {
		t.Fatalf("add not listed: exit %d", r.Code())
	}

	s = leaftest.New()
	if r = leaftest.Run(t, s, "", false, "esm", "member", "add", "c1", "-f", file(t, `{"userId":"u3"}`)); r.Code() != 2 || len(s.Calls()) != 0 {
		t.Fatalf("no role: exit %d", r.Code())
	}

	asUser := strings.Replace(members, `"displayName":"x","roles":[]`, `"displayName":"x","roles":[{"scope":"EXPLORER","name":"USER"}]`, 1)

	s = leaftest.New(leaftest.R("PUT", "members/u2$", ``), leaftest.Route{Method: "GET", Pattern: "members$", Bodies: []string{members, asUser}})
	if r = leaftest.Run(t, s, "", false, "esm", "member", "update", "c1", "u2", "-f", file(t, `{"roleName":"USER"}`)); r.Err != nil {
		t.Fatalf("update: %v", r.Err)
	}

	if got := s.Mutating(); len(got) != 1 || got[0] != "PUT "+esm+"/connections/c1/members/u2" {
		t.Fatalf("mutating = %v", got)
	}

	// Remove and transfer are dangerous.
	for _, args := range [][]string{
		{"member", "remove", "c1", "u2"},
		{"member", "transfer-ownership", "c1", "-f", file(t, `{"userId":"u2","currentPrimaryOwnerNewRole":"USER"}`)},
		{"group", "remove", "c1", "u2"},
	} {
		s = leaftest.New(leaftest.R("GET", "members", members), leaftest.R("DELETE", ".", ``), leaftest.R("POST", ".", ``))
		if r = leaftest.Run(t, s, "", false, append([]string{"esm"}, args...)...); r.Code() != 2 || len(s.Mutating()) != 0 {
			t.Errorf("%v without token: exit %d, mutating %v", args, r.Code(), s.Mutating())
		}
	}

	// Remove with a token: DELETE, then the member is gone from the list.
	s = leaftest.New(leaftest.Route{Method: "GET", Pattern: "members$", Bodies: []string{members, members, `[` + members[strings.Index(members, "{"):strings.Index(members, "},")+1] + `]`}},
		leaftest.R("DELETE", "members/u2$", ``))
	tok, _ := leaftest.Token(t, s, "", "esm", "member", "remove", "c1", "u2")

	if r = leaftest.Run(t, s, "", false, "esm", "member", "remove", "c1", "u2", "--confirm", tok, "-o", "json"); r.Err != nil {
		t.Fatalf("remove: %v %s", r.Err, r.Stderr)
	}

	// A group not on the connection: exit 5 before any change.
	s = leaftest.New(leaftest.R("GET", "groups$", `[]`))
	if r = leaftest.Run(t, s, "", false, "esm", "group", "remove", "c1", "g1"); r.Code() != 5 || len(s.Mutating()) != 0 {
		t.Fatalf("absent group: exit %d", r.Code())
	}
}

func TestGroupWritesAndTransfer(t *testing.T) {
	groups := `[{"id":"g1","name":"ops","roles":[{"name":"USER"}]}]`

	s := leaftest.New(leaftest.R("POST", "members/groups$", ``), leaftest.Route{Method: "GET", Pattern: "members/groups$", Bodies: []string{`[]`, groups}})

	r := leaftest.Run(t, s, "", false, "esm", "group", "add", "c1", "-f", file(t, `{"groupId":"g1","roleName":"USER"}`), "-o", "json")
	if r.Err != nil || leaftest.JSON(t, r)["status"] != "added" {
		t.Fatalf("group add: %v %s", r.Err, r.Stdout)
	}

	if got := s.Mutating(); len(got) != 1 || got[0] != "POST "+esm+"/connections/c1/members/groups" {
		t.Fatalf("mutating = %v", got)
	}

	owners := strings.Replace(groups, `"roles":[{"name":"USER"}]`, `"roleName":"OWNER"`, 1)

	s = leaftest.New(leaftest.R("PUT", "members/groups/g1$", ``), leaftest.Route{Method: "GET", Pattern: "members/groups$", Bodies: []string{groups, owners}})
	if r = leaftest.Run(t, s, "", false, "esm", "group", "update", "c1", "g1", "-f", file(t, `{"roleName":"OWNER"}`)); r.Err != nil {
		t.Fatalf("group update: %v", r.Err)
	}

	if b := s.LastBody(t); b["roleName"] != "OWNER" {
		t.Fatalf("group update body = %v", b)
	}

	// Transfer with its token: one POST, the new owner read back.
	transferred := `[{"id":"u1","roles":[{"scope":"EXPLORER","name":"USER"}]},{"id":"u2","roles":[{"scope":"EXPLORER","name":"PRIMARY_OWNER"}]}]`
	s = leaftest.New(leaftest.Route{Method: "GET", Pattern: "members$", Bodies: []string{members, members, transferred}},
		leaftest.R("POST", "_transfer-ownership$", ``))
	body := file(t, `{"userId":"u2","currentPrimaryOwnerNewRole":"USER"}`)
	tok, plan := leaftest.Token(t, s, "", "esm", "member", "transfer-ownership", "c1", "-f", body)

	if plan["tier"] != "dangerous" {
		t.Fatalf("transfer tier = %v", plan["tier"])
	}

	r = leaftest.Run(t, s, "", false, "esm", "member", "transfer-ownership", "c1", "-f", body, "--confirm", tok, "-o", "json")
	if out := leaftest.JSON(t, r); r.Err != nil || out["status"] != "transferred" || out["previousOwner"] != "u1" || out["previousOwnerRole"] != "USER" {
		t.Fatalf("transfer: %v %s", r.Err, r.Stdout)
	}

	if got := s.Mutating(); len(got) != 1 || got[0] != "POST "+esm+"/connections/c1/members/_transfer-ownership" {
		t.Fatalf("mutating = %v", got)
	}
}
