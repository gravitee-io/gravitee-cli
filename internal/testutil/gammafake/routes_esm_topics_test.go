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

package gammafake

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// describe-topic and browse-messages follow the 4.14.3 rules recorded in
// spike WP12-R2S4.
func TestESMTopicRules(t *testing.T) {
	s := New(t)
	base := s.URL + "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/esm/kafka-explorer"
	do := func(path, body string) (int, map[string]any) {
		req, err := http.NewRequest(http.MethodPost, base+path, bytes.NewReader([]byte(body))) //nolint:noctx // local test server
		if err != nil {
			t.Fatal(err)
		}

		req.Header.Set("Authorization", "Bearer "+DefaultToken)
		req.Header.Set("Content-Type", "application/json")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}

		defer func() { _ = resp.Body.Close() }()

		var doc map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&doc)

		return resp.StatusCode, doc
	}

	_, created := do("/connections", `{"name":"dr-plain","target":{"type":"DIRECT_BROKER","bootstrapServers":"broker.example.com:9092"},"security":{"protocol":"PLAINTEXT"}}`)
	conn := `"connectionId":"` + fmt.Sprint(created["id"]) + `"`

	keys := func(doc map[string]any) string {
		data, _ := doc["data"].([]any)
		out := []string{}

		for _, d := range data {
			m, _ := d.(map[string]any)
			out = append(out, fmt.Sprint(m["key"]))
		}

		return strings.Join(out, ",") + fmt.Sprintf(" fetched %v", doc["totalFetched"])
	}

	for _, c := range []struct {
		path, body string
		status     int
		code, keys string
	}{
		{"/describe-topic", `{` + conn + `,"topicName":"orders"}`, 200, "", ""},
		{"/describe-topic", `{` + conn + `,"topicName":"nope"}`, 502, "CONNECTION_FAILED", ""},
		{"/describe-topic", `{` + conn + `}`, 400, "INVALID_PARAMETERS", ""},
		{"/browse-messages?limit=10", `{` + conn + `,"topicName":"nope"}`, 502, "TOPIC_NOT_FOUND", ""},
		{"/browse-messages?limit=0", `{` + conn + `,"topicName":"orders"}`, 400, "INVALID_PARAMETERS", ""},
		{"/browse-messages?limit=10", `{` + conn + `,"topicName":"orders","partition":99}`, 400, "INVALID_PARAMETERS", ""},
		{"/browse-messages?limit=10", `{` + conn + `,"topicName":"orders","offsetMode":"SPECIFIC"}`, 400, "INVALID_PARAMETERS", ""},
		{"/browse-messages?limit=2", `{` + conn + `,"topicName":"orders"}`, 200, "", "k1,k2 fetched 3"},
		{"/browse-messages?limit=10", `{` + conn + `,"topicName":"orders","keyFilter":"K1"}`, 200, "", "k1 fetched 3"},
		{"/browse-messages?limit=3", `{` + conn + `,"topicName":"events","keyFilter":"e1"}`, 200, "", " fetched 3"},
		{"/browse-messages?limit=3", `{` + conn + `,"topicName":"events","offsetMode":"SPECIFIC","offsetValue":50}`, 200, "", "e0,e1,e2 fetched 3"},
		{"/browse-messages?limit=4", `{` + conn + `,"topicName":"skewed"}`, 200, "", "b0,a2,a3,a4 fetched 5"},
		{"/browse-messages?limit=4", `{` + conn + `,"topicName":"skewed","partition":0}`, 200, "", "a2,a3,a4,a5 fetched 4"},
		{"/browse-messages?limit=10", `{` + conn + `,"topicName":"skewed","offsetMode":"TIMESTAMP","offsetValue":1004}`, 200, "", "b0,a4,a5 fetched 3"},
	} {
		status, doc := do(c.path, c.body)
		if status != c.status || fmt.Sprint(doc["technicalCode"]) != map[bool]string{true: "<nil>", false: c.code}[c.code == ""] {
			t.Errorf("%s %s: %d %v; want %d %s", c.path, c.body, status, doc["technicalCode"], c.status, c.code)
		}

		if c.keys != "" && keys(doc) != c.keys {
			t.Errorf("%s %s: %s; want %s", c.path, c.body, keys(doc), c.keys)
		}
	}
}
