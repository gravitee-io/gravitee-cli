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
	"net/http"
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/observe/leaf/leaftest"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// wp12 r2s3: paged explorer lists, unknown consumer groups, connection
// write read-backs that check every field sent, and member/group add
// read-backs that check the role.

// fakeConnection creates a PLAINTEXT connection on the fake and returns
// its id.
func fakeConnection(t *testing.T, c client.GraviteeClient) string {
	t.Helper()

	r := leaftest.Run(t, c, "", false, "esm", "connection", "create", "-f",
		file(t, `{"name":"dr-plain","target":{"type":"DIRECT_BROKER","bootstrapServers":"broker.example.com:9092"},"security":{"protocol":"PLAINTEXT"}}`), "-o", "json")

	id, _ := leaftest.JSON(t, r)["id"].(string)
	if r.Err != nil || id == "" {
		t.Fatalf("connection create: %v %s", r.Err, r.Stderr)
	}

	return id
}

func dataLen(t *testing.T, r leaftest.Result) (int, any) {
	t.Helper()

	doc := leaftest.JSON(t, r)
	data, _ := doc["data"].([]any)
	p, _ := doc["pagination"].(map[string]any)

	return len(data), p["totalCount"]
}

// groupListPosts counts the list-consumer-groups requests the fake got.
func groupListPosts(fake *gammafake.Server) int {
	n := 0

	for _, r := range fake.Requests() {
		if r.Method == http.MethodPost && strings.Contains(r.Path, "/list-consumer-groups") {
			n++
		}
	}

	return n
}

// The explorer lists page like the server (consumer groups 25 by default,
// at most 100 per page): --page/--per-page choose a page, --all reads
// every page, a page size the server refuses is exit 2 with no request.
func TestExplorerListsPageAgainstTheFake(t *testing.T) {
	fake, c := fakeClient(t)
	conn := fakeConnection(t, c)
	list := []string{"esm", "consumer-group", "list", "--connection", conn, "-o", "json"}

	cases := []struct {
		extra []string
		items int
	}{
		{nil, 10},
		{[]string{"--page", "3"}, 10},
		{[]string{"--page", "2", "--per-page", "25"}, 5},
		{[]string{"--all"}, gammafake.WP12ConsumerGroups},
		{[]string{"--name-filter", "BILL"}, 1},
		{[]string{"--topic", "ord"}, 1},
	}

	for _, tc := range cases {
		r := leaftest.Run(t, c, "", false, append(list, tc.extra...)...)
		if r.Err != nil {
			t.Fatalf("%v: %v", tc.extra, r.Err)
		}

		if n, total := dataLen(t, r); n != tc.items {
			t.Fatalf("%v: %d items (total %v), want %d", tc.extra, n, total, tc.items)
		}
	}

	before := groupListPosts(fake)
	if r := leaftest.Run(t, c, "", false, append(list, "--all")...); r.Err != nil || groupListPosts(fake)-before != 1 {
		t.Fatalf("--all of 30 groups: %v, %d requests (want 1 page of 100)", r.Err, groupListPosts(fake)-before)
	}

	before = groupListPosts(fake)

	for _, bad := range [][]string{{"--per-page", "101"}, {"--page", "0"}, {"--per-page", "0"}} {
		if r := leaftest.Run(t, c, "", false, append(list, bad...)...); r.Code() != 2 {
			t.Fatalf("%v: exit %d, want 2", bad, r.Code())
		}
	}

	if n := groupListPosts(fake) - before; n != 0 {
		t.Fatalf("refused page sizes sent %d requests", n)
	}

	if n, _ := dataLen(t, leaftest.Run(t, c, "", false, "esm", "topic", "list", "--connection", conn, "--all", "-o", "json")); n != 3 {
		t.Fatalf("topic list --all: %d topics, want 3", n)
	}
}

// A group id the cluster does not have: the server describes it DEAD with
// no members and no offsets (200); gctl exits 5 with a hint.
func TestUnknownConsumerGroupAgainstTheFake(t *testing.T) {
	_, c := fakeClient(t)
	conn := fakeConnection(t, c)

	if r := leaftest.Run(t, c, "", false, "esm", "consumer-group", "describe", "billing", "--connection", conn, "-o", "json"); r.Err != nil ||
		leaftest.JSON(t, r)["state"] != "EMPTY" {
		t.Fatalf("known group: %v", r.Err)
	}

	r := leaftest.Run(t, c, "", false, "esm", "consumer-group", "describe", "no-such-group", "--connection", conn, "-o", "json")
	if r.Code() != 5 || !strings.Contains(clierr.Classify(r.Err).Hint, "consumer-group list") || r.Stdout != "" {
		t.Fatalf("unknown group: exit %d, err %v, stdout %q", r.Code(), r.Err, r.Stdout)
	}
}

// A DEAD group that still holds offsets is printed (only the empty DEAD
// answer is the server's "unknown").
func TestDeadGroupWithOffsetsIsPrinted(t *testing.T) {
	s := leaftest.New(leaftest.R("POST", "describe-consumer-group$",
		`{"groupId":"old","state":"DEAD","members":[],"offsets":[{"topic":"t","partition":0,"committedOffset":1,"endOffset":1,"lag":0}]}`))

	if r := leaftest.Run(t, s, "", false, "esm", "consumer-group", "describe", "old", "--connection", "c1", "-o", "json"); r.Err != nil {
		t.Fatalf("DEAD with offsets: %v", r.Err)
	}
}

// A connection write reads back every field it sent: a server that drops
// one is exit 6 after the write.
func TestConnectionWriteReadBackChecksEveryField(t *testing.T) {
	stored := `{"id":"c1","name":"dr-conn","description":"old","target":{"type":"DIRECT_BROKER","bootstrapServers":"broker.example.com:9092"},` +
		`"security":{"protocol":"PLAINTEXT"}}`

	s := leaftest.New(leaftest.R("GET", "connections/c1$", stored), leaftest.R("PUT", "connections/c1$", stored))
	tok, _ := leaftest.Token(t, s, "", "esm", "connection", "update", "c1", "-f", file(t, `{"description":"new"}`))

	r := leaftest.Run(t, s, "", false, "esm", "connection", "update", "c1", "-f", file(t, `{"description":"new"}`), "--confirm", tok)
	if r.Code() != 6 || !strings.Contains(r.Err.Error(), "description") {
		t.Fatalf("description not stored: exit %d, %v", r.Code(), r.Err)
	}

	// Against the fake: a description, groups and a secret replacement all
	// read back (the secret is never returned and not compared; an empty
	// list reads back as sent or absent).
	_, c := fakeClient(t)
	conn := fakeConnection(t, c)

	if out := confirmed(t, c, "esm", "connection", "update", conn, "-f", file(t, `{"description":"new","groups":[]}`)); out["status"] != "updated" {
		t.Fatalf("description update: %v", out)
	}

	sasl := `{"security":{"protocol":"SASL_PLAINTEXT","sasl":{"mechanism":{"type":"SCRAM-SHA-256","username":"svc"}}}}`
	args := []string{"esm", "connection", "update", conn, "-f", file(t, sasl), "--secret-stdin"}
	tok, _ = leaftest.Token(t, c, "pw-0123456789\n", args...)

	if r = leaftest.Run(t, c, "pw-0123456789\n", false, append(args, "--confirm", tok, "-o", "json")...); r.Err != nil ||
		leaftest.JSON(t, r)["status"] != "updated" || strings.Contains(r.Stdout+r.Stderr, "pw-0123456789") {
		t.Fatalf("secret replacement: %v", r.Err)
	}
}

// member/group add read back the role sent and report it as "role" (the
// "exists" and update results use the same key); another role read back
// is exit 6.
func TestAddReadBackChecksTheRole(t *testing.T) {
	for _, c := range []struct {
		noun, body, after string
	}{
		{"group", `{"groupId":"g1","roleName":"USER"}`, `[{"id":"g1","name":"ops","roleName":"OWNER"}]`},
		{"member", `{"userId":"u3","roleName":"USER"}`, `[{"id":"u3","roles":[{"scope":"EXPLORER","name":"OWNER"}]}]`},
	} {
		s := leaftest.New(leaftest.Route{Method: "GET", Pattern: "members", Bodies: []string{`[]`, c.after}}, leaftest.R("POST", "members", ``))

		if r := leaftest.Run(t, s, "", false, "esm", c.noun, "add", "c1", "-f", file(t, c.body)); r.Code() != 6 || len(s.Mutating()) != 1 {
			t.Fatalf("%s add read back with another role: exit %d, mutating %v", c.noun, r.Code(), s.Mutating())
		}
	}

	_, fc := fakeClient(t)
	conn := fakeConnection(t, fc)

	out := confirmed(t, fc, "esm", "group", "add", conn, "-f", file(t, `{"groupId":"g1","roleName":"USER"}`))
	if out["status"] != "added" || out["role"] != "USER" {
		t.Fatalf("group add: %v", out)
	}
}

// connection schema keeps the vocabulary of the secret fields (type,
// title, $ref) and masks only values (a default below a secret key).
func TestConnectionSchemaKeepsSecretFieldVocabulary(t *testing.T) {
	schema := `{"type":"object","properties":{"password":{"type":"string","title":"Password","default":"dr-default-value"},` +
		`"keyPassword":{"$ref":"#/gioExternalDefinitions/sslKeyStoreKeyPassword"}}}`
	s := leaftest.New(leaftest.R("GET", `connections/schema`, schema))

	r := leaftest.Run(t, s, "", false, "esm", "connection", "schema", "-o", "json")
	if r.Err != nil {
		t.Fatal(r.Err)
	}

	out := leaftest.JSON(t, r)
	props, _ := out["properties"].(map[string]any)
	pw, _ := props["password"].(map[string]any)
	ref, _ := props["keyPassword"].(map[string]any)

	if pw["type"] != "string" || pw["title"] != "Password" || ref["$ref"] != "#/gioExternalDefinitions/sslKeyStoreKeyPassword" {
		t.Fatalf("schema vocabulary masked: %s", r.Stdout)
	}

	if strings.Contains(r.Stdout, "dr-default-value") {
		t.Fatal("a default below a secret key was printed")
	}
}
