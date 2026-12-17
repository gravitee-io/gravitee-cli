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
	"fmt"
	"net/http"
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/observe/leaf/leaftest"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// wp12 r2s4: topic describe and message browse agree with the 4.14.3
// explorer (spike WP12-R2S4): an unknown topic is exit 5 (the server
// answers 502), browse keeps totalFetched and warns when the answer is not
// the window its flags describe.

// explorerPosts counts the POSTs the fake got on one explorer operation.
func explorerPosts(fake *gammafake.Server, op string) int {
	n := 0

	for _, r := range fake.Requests() {
		if r.Method == http.MethodPost && strings.HasSuffix(strings.SplitN(r.Path, "?", 2)[0], "/"+op) {
			n++
		}
	}

	return n
}

func TestTopicDescribeAgainstTheFake(t *testing.T) {
	fake, c := fakeClient(t)
	conn := fakeConnection(t, c)

	r := leaftest.Run(t, c, "", false, "esm", "topic", "describe", "orders", "--connection", conn, "-o", "json")
	if parts, _ := leaftest.JSON(t, r)["partitions"].([]any); r.Err != nil || len(parts) != 2 || explorerPosts(fake, "list-topics") != 0 {
		t.Fatalf("known topic: %v, %d partitions, %d list-topics", r.Err, len(parts), explorerPosts(fake, "list-topics"))
	}

	// Unknown, and a name that differs only in case (Kafka names are
	// case-sensitive; the list's name filter is not): exit 5 after one
	// describe and one list request, nothing on stdout.
	for _, name := range []string{"no-such-topic", "ORDERS"} {
		before, lists := explorerPosts(fake, "describe-topic"), explorerPosts(fake, "list-topics")

		r = leaftest.Run(t, c, "", false, "esm", "topic", "describe", name, "--connection", conn, "-o", "json")

		ce := clierr.Classify(r.Err)
		if r.Code() != 5 || !strings.Contains(ce.Hint, "esm topic list") || ce.TechnicalCode != "CONNECTION_FAILED" || ce.HTTPStatus != 502 || r.Stdout != "" {
			t.Fatalf("%s: exit %d, hint %q, technicalCode %q, status %d, stdout %q", name, r.Code(), ce.Hint, ce.TechnicalCode, ce.HTTPStatus, r.Stdout)
		}

		if explorerPosts(fake, "describe-topic")-before != 1 || explorerPosts(fake, "list-topics")-lists != 1 {
			t.Fatalf("%s: %d describe, %d list requests (want 1 and 1)", name, explorerPosts(fake, "describe-topic")-before, explorerPosts(fake, "list-topics")-lists)
		}
	}
}

// A 502 CONNECTION_FAILED stays exit 9 when the list cannot prove the
// topic is absent: the list fails too, or it has the topic.
func TestTopicDescribeKeepsARealConnectionFailure(t *testing.T) {
	failed := `{"message":"Failed to connect to Kafka cluster","technicalCode":"CONNECTION_FAILED"}`

	for name, list := range map[string]leaftest.Route{
		"list fails":   leaftest.E("POST", "list-topics", 502, failed),
		"topic listed": leaftest.R("POST", "list-topics", `{"data":[{"name":"orders"}],"pagination":{"page":1,"perPage":100,"totalCount":1}}`),
	} {
		s := leaftest.New(leaftest.E("POST", "describe-topic$", 502, failed), list)

		r := leaftest.Run(t, s, "", false, "esm", "topic", "describe", "orders", "--connection", "c1", "-o", "json")
		if r.Code() != 9 {
			t.Fatalf("%s: exit %d, want 9", name, r.Code())
		}
	}

	// Any other refusal is passed on without a list request.
	s := leaftest.New(leaftest.E("POST", "describe-topic$", 400, `{"message":"topicName is required","technicalCode":"INVALID_PARAMETERS"}`))
	if r := leaftest.Run(t, s, "", false, "esm", "topic", "describe", "orders", "--connection", "c1"); r.Code() != 7 || len(s.Strings()) != 1 {
		t.Fatalf("400: exit %d, calls %v", r.Code(), s.Strings())
	}
}

func TestMessageBrowseRefusalsAgainstTheFake(t *testing.T) {
	fake, c := fakeClient(t)
	conn := fakeConnection(t, c)

	r := leaftest.Run(t, c, "", false, "esm", "message", "browse", "no-such-topic", "--connection", conn, "-o", "json")
	if ce := clierr.Classify(r.Err); r.Code() != 5 || !strings.Contains(ce.Hint, "esm topic list") || ce.TechnicalCode != "TOPIC_NOT_FOUND" ||
		r.Stdout != "" || explorerPosts(fake, "browse-messages") != 1 {
		t.Fatalf("unknown topic: exit %d, hint %q, stdout %q, %d requests", r.Code(), ce.Hint, r.Stdout, explorerPosts(fake, "browse-messages"))
	}

	r = leaftest.Run(t, c, "", false, "esm", "message", "browse", "orders", "--connection", conn, "--partition", "9")
	if ce := clierr.Classify(r.Err); r.Code() != 7 || !strings.Contains(ce.Hint, "esm topic describe orders") {
		t.Fatalf("partition 9: exit %d, hint %q", r.Code(), ce.Hint)
	}
}

func TestMessageBrowseWindowAgainstTheFake(t *testing.T) {
	_, c := fakeClient(t)
	conn := fakeConnection(t, c)
	browse := func(args ...string) (leaftest.Result, map[string]any) {
		r := leaftest.Run(t, c, "", false, append([]string{"esm", "message", "browse", gammafake.WP12SkewTopic, "--connection", conn, "-o", "json"}, args...)...)
		if r.Err != nil {
			t.Fatalf("%v: %v", args, r.Err)
		}

		return r, leaftest.JSON(t, r)
	}
	keys := func(doc map[string]any) string {
		out := []string{}
		data, _ := doc["data"].([]any)

		for _, d := range data {
			m, _ := d.(map[string]any)
			out = append(out, fmt.Sprint(m["key"]))
		}

		return strings.Join(out, ",")
	}

	// Several partitions, NEWEST: the server read 5 and kept 4 (a5, the
	// newest of partition 0, is left out): JSON = data + totalFetched, and a
	// warning on stderr.
	r, doc := browse("--limit", "4")
	if keys(doc) != "b0,a2,a3,a4" || doc["totalFetched"] != float64(5) || !strings.Contains(r.Stderr, "Warning: the server read 5 messages and returned 4") ||
		!strings.Contains(r.Stderr, "not the newest overall") {
		t.Fatalf("NEWEST over 2 partitions: %s, totalFetched %v, stderr %q", keys(doc), doc["totalFetched"], r.Stderr)
	}

	// One partition: the exact window, no warning.
	if r, doc = browse("--limit", "4", "--partition", "0"); keys(doc) != "a2,a3,a4,a5" || r.Stderr != "" {
		t.Fatalf("partition 0: %s, stderr %q", keys(doc), r.Stderr)
	}

	// A filter: fewer messages than read is the filter, not a warning.
	if r, doc = browse("--limit", "4", "--key-filter", "A"); keys(doc) != "a2,a3,a4,a5" || r.Stderr != "" || doc["totalFetched"] != float64(5) {
		t.Fatalf("key filter: %s, stderr %q", keys(doc), r.Stderr)
	}

	// SPECIFIC past the end: the server reads the partition from offset 0.
	if r, _ = browse("--offset-mode", "SPECIFIC", "--offset", "50", "--partition", "0"); !strings.Contains(r.Stderr, "offset 50 is past the end") {
		t.Fatalf("SPECIFIC past the end: stderr %q", r.Stderr)
	}

	if r, _ = browse("--offset-mode", "SPECIFIC", "--offset", "1", "--partition", "0"); r.Stderr != "" {
		t.Fatalf("SPECIFIC inside: stderr %q", r.Stderr)
	}

	// yaml keeps totalFetched; the table prints one row per message.
	y := leaftest.Run(t, c, "", false, "esm", "message", "browse", "orders", "--connection", conn, "-o", "yaml")
	if y.Err != nil || !strings.Contains(y.Stdout, "totalFetched: 3") {
		t.Fatalf("yaml: %v %q", y.Err, y.Stdout)
	}

	tbl := leaftest.Run(t, c, "", false, "esm", "message", "browse", "orders", "--connection", conn, "--limit", "10")
	if tbl.Err != nil || strings.Count(tbl.Stdout, "\n") != 4 || !strings.Contains(tbl.Stdout, "PARTITION") {
		t.Fatalf("table: %v %q", tbl.Err, tbl.Stdout)
	}
}
