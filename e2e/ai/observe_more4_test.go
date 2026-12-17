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
	"strings"
	"testing"
)

// Topic list|describe and message browse agree
// with the raw explorer, an unknown topic is exit 5 (the server answers
// 502), and browse keeps totalFetched and warns when its answer is not
// the window the flags describe. Called from O12.8.

// observeTopicsAndMessages runs every more4 check on a connection of the run.
func observeTopicsAndMessages(t *testing.T, conn string) {
	t.Helper()

	observeTopicListMatchesRaw(t, conn)
	observeTopicDescribeMatchesRaw(t, conn, kafkaFixtureTopic)
	observeUnknownTopic(t, conn)
	observeBrowseMatchesRaw(t, conn)
	observeBrowseWindows(t, conn)
}

// observeTopicListMatchesRaw: the name filter (case ignored, a part of the
// name) gives the raw topics.
func observeTopicListMatchesRaw(t *testing.T, conn string) {
	t.Helper()

	for _, filter := range []string{"GCTL-E2E-ORD", "e2e"} {
		raw := observeRaw(t, http.MethodPost, gammaBase+esmBase+"/list-topics?page=1&perPage=100", map[string]any{"connectionId": conn, "nameFilter": filter})
		cli, _ := observeCLI(t, "O12.8", "esm", "topic", "list", "--connection", conn, "--name-filter", filter, "--all")

		if observeNames(observeItems(cli)) != observeNames(observeItems(raw)) || len(observeItems(cli)) == 0 {
			t.Fatalf("topic list --name-filter %s: CLI %s, raw %s", filter, observeNames(observeItems(cli)), observeNames(observeItems(raw)))
		}

		for _, it := range observeItems(cli) {
			for _, r := range observeItems(raw) {
				if r["name"] == it["name"] && !observeJSONEqual(r, it) {
					t.Fatalf("topic list: %v differs from the raw item", it["name"])
				}
			}
		}
	}
}

// observeTopicDescribeMatchesRaw: every key of the CLI answer equals the raw
// describe-topic.
func observeTopicDescribeMatchesRaw(t *testing.T, conn, topic string) {
	t.Helper()

	raw := observeRaw(t, http.MethodPost, gammaBase+esmBase+"/describe-topic", map[string]any{"connectionId": conn, "topicName": topic})
	cli, _ := observeCLI(t, "O12.8", "esm", "topic", "describe", topic, "--connection", conn)

	if !observeJSONEqual(cli, raw) {
		t.Fatal("topic describe differs from the raw describe-topic")
	}
}

// observeUnknownTopic: controls first (raw describe-topic 502
// CONNECTION_FAILED, raw browse 502 TOPIC_NOT_FOUND), then the CLI exits 5
// with one describe + one list POST, and one browse POST.
func observeUnknownTopic(t *testing.T, conn string) {
	t.Helper()

	unknown := runPrefix() + "no-topic"

	for op, want := range map[string]string{"describe-topic": "CONNECTION_FAILED", "browse-messages?limit=10": "TOPIC_NOT_FOUND"} {
		status, body := rawDoJSON(t, http.MethodPost, gammaBase+esmBase+"/"+op, map[string]any{"connectionId": conn, "topicName": unknown})

		var doc map[string]any
		_ = json.Unmarshal(body, &doc)
		t.Logf("A live probe: %s of an unknown topic -> %d %v", op, status, doc["technicalCode"])

		if status != http.StatusBadGateway || doc["technicalCode"] != want {
			t.Fatalf("%s of an unknown topic: raw %d %v, want 502 %s (the control)", op, status, doc["technicalCode"], want)
		}
	}

	for _, args := range [][]string{
		{"esm", "topic", "describe", unknown, "--connection", conn},
		{"esm", "topic", "describe", strings.ToUpper(kafkaFixtureTopic), "--connection", conn},
		{"esm", "message", "browse", unknown, "--connection", conn},
	} {
		mark := len(requestsOf(t))

		r := observeRefusedRun(t, "O12.8", 5, []string{http.MethodPut, http.MethodDelete}, args...)
		if !strings.Contains(r.Stderr, "esm topic list") {
			t.Fatalf("%v: no hint naming topic list", args[1:3])
		}

		want := 1
		if args[1] == "topic" {
			want = 2 // describe-topic + the list-topics look-up
		}

		if n := methodsSince(t, mark, http.MethodPost); n != want {
			t.Fatalf("%v: %d POSTs, want %d", args[1:3], n, want)
		}
	}

	r := observeRefusedRun(t, "O12.8", 7, []string{http.MethodPut, http.MethodDelete}, "esm", "message", "browse", kafkaFixtureTopic, "--connection", conn, "--partition", "99")
	if !strings.Contains(r.Stderr, "esm topic describe") {
		t.Fatal("browse --partition 99: no hint naming topic describe")
	}
}

// browseRaw is one raw browse-messages answer.
func browseRaw(t *testing.T, conn string, limit int, body map[string]any) map[string]any {
	t.Helper()

	body["connectionId"] = conn

	return observeRaw(t, http.MethodPost, gammaBase+esmBase+fmt.Sprintf("/browse-messages?limit=%d", limit), body)
}

// observeBrowseMatchesRaw: data and totalFetched equal the raw answer, with
// and without a (case-insensitive) key filter.
func observeBrowseMatchesRaw(t *testing.T, conn string) {
	t.Helper()

	for _, c := range []struct {
		body map[string]any
		args []string
	}{
		{map[string]any{"topicName": kafkaFixtureTopic, "offsetMode": "OLDEST"}, []string{"--offset-mode", "OLDEST"}},
		{map[string]any{"topicName": kafkaFixtureTopic, "offsetMode": "OLDEST", "keyFilter": "K1"}, []string{"--offset-mode", "OLDEST", "--key-filter", "K1"}},
	} {
		raw := browseRaw(t, conn, 10, c.body)
		cli, _ := observeCLI(t, "O12.8", append([]string{"esm", "message", "browse", kafkaFixtureTopic, "--connection", conn, "--limit", "10"}, c.args...)...)

		if !observeJSONEqual(cli["data"], raw["data"]) || !observeJSONEqual(cli["totalFetched"], raw["totalFetched"]) {
			t.Fatalf("browse %v differs from the raw answer", c.args)
		}
	}
}

// observeBrowseWindows: the skewed topic (6 + 1 messages). NEWEST over both
// partitions: the raw answer leaves fetched messages out, the CLI prints
// the same data and warns; NEWEST on partition 0 is the exact window
// (a2..a5), no warning; SPECIFIC past the end reads from offset 0, warned.
func observeBrowseWindows(t *testing.T, conn string) {
	t.Helper()

	if raw := observeRaw(t, http.MethodPost, gammaBase+esmBase+"/list-topics", map[string]any{"connectionId": conn, "nameFilter": kafkaFixtureSkew}); len(observeItems(raw)) == 0 {
		t.Logf("the broker has no %s topic (an operator's fixture): browse window checks not run", kafkaFixtureSkew)

		return
	}

	browse := func(raw map[string]any, args ...string) (map[string]any, Result) {
		cli, r := observeCLI(t, "O12.8", append([]string{"esm", "message", "browse", kafkaFixtureSkew, "--connection", conn}, args...)...)
		if !observeJSONEqual(cli["data"], raw["data"]) || !observeJSONEqual(cli["totalFetched"], raw["totalFetched"]) {
			t.Fatalf("browse %v differs from the raw answer", args)
		}

		return cli, r
	}

	raw := browseRaw(t, conn, 4, map[string]any{"topicName": kafkaFixtureSkew, "offsetMode": "NEWEST"})
	fetched, _ := raw["totalFetched"].(float64)
	t.Logf("NEWEST limit 4 over 6+1 messages -> keys %s, totalFetched %v", observeField(observeItems(raw), "key"), raw["totalFetched"])

	_, r := browse(raw, "--limit", "4")
	if warned := strings.Contains(r.Stderr, "Warning: the server read"); warned != (int(fetched) > len(observeItems(raw))) {
		t.Fatalf("NEWEST over two partitions: warned %v, totalFetched %v, returned %d", warned, fetched, len(observeItems(raw)))
	}

	raw = browseRaw(t, conn, 4, map[string]any{"topicName": kafkaFixtureSkew, "offsetMode": "NEWEST", "partition": 0})

	cli, r := browse(raw, "--limit", "4", "--partition", "0")
	if got := observeField(observeItems(cli), "key"); got != `["a2","a3","a4","a5"]` || strings.Contains(r.Stderr, "Warning") {
		t.Fatalf("NEWEST on partition 0: keys %s, warned %v", got, strings.Contains(r.Stderr, "Warning"))
	}

	raw = browseRaw(t, conn, 3, map[string]any{"topicName": kafkaFixtureSkew, "offsetMode": "SPECIFIC", "offsetValue": 50, "partition": 0})

	cli, r = browse(raw, "--limit", "3", "--partition", "0", "--offset-mode", "SPECIFIC", "--offset", "50")
	if got := observeField(observeItems(cli), "offset"); got != "[0,1,2]" || !strings.Contains(r.Stderr, "offset 50 is past the end") {
		t.Fatalf("SPECIFIC past the end: offsets %s, warned %v", got, strings.Contains(r.Stderr, "past the end"))
	}
}
