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
	"net/http"
	"testing"
)

// The explorer lists page, filter and refuse a page size above 100; a
// group id the cluster does not have is described DEAD and empty (spike
// WP12-R2S3).
func TestESMExplorerListsAndGroups(t *testing.T) {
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

	status, created := do("/connections", `{"name":"dr-plain","target":{"type":"DIRECT_BROKER","bootstrapServers":"broker.example.com:9092"},"security":{"protocol":"PLAINTEXT"}}`)
	if status != http.StatusCreated {
		t.Fatalf("create: %d", status)
	}

	id, _ := created["id"].(string)
	conn := `"connectionId":"` + id + `"`
	count := func(doc map[string]any) (int, float64) {
		data, _ := doc["data"].([]any)
		p, _ := doc["pagination"].(map[string]any)
		total, _ := p["totalCount"].(float64)

		return len(data), total
	}

	for _, c := range []struct {
		path, body string
		status     int
		items      int
		total      float64
	}{
		{"/list-consumer-groups", `{` + conn + `}`, 200, 25, WP12ConsumerGroups},
		{"/list-consumer-groups?page=2", `{` + conn + `}`, 200, 5, WP12ConsumerGroups},
		{"/list-consumer-groups?page=1&perPage=100", `{` + conn + `}`, 200, WP12ConsumerGroups, WP12ConsumerGroups},
		{"/list-consumer-groups?perPage=101", `{` + conn + `}`, 400, 0, 0},
		{"/list-consumer-groups", `{` + conn + `,"nameFilter":"BILL"}`, 200, 1, 1},
		{"/list-consumer-groups", `{` + conn + `,"topicFilter":"ord"}`, 200, 1, 1},
		{"/list-consumer-groups", `{` + conn + `,"topicFilter":"nope"}`, 200, 0, 0},
		{"/list-topics", `{` + conn + `}`, 200, 3, 3},
		{"/list-topics?perPage=1&page=2", `{` + conn + `}`, 200, 1, 3},
	} {
		got, doc := do(c.path, c.body)
		if items, total := count(doc); got != c.status || items != c.items || total != c.total {
			t.Errorf("%s %s: %d, %d items, total %v; want %d, %d, %v", c.path, c.body, got, items, total, c.status, c.items, c.total)
		}
	}

	status, doc := do("/describe-consumer-group", `{`+conn+`,"groupId":"nope"}`)
	if offsets, _ := doc["offsets"].([]any); status != 200 || doc["state"] != "DEAD" || len(offsets) != 0 {
		t.Fatalf("unknown group: %d %v", status, doc["state"])
	}

	if status, doc := do("/describe-consumer-group", `{`+conn+`,"groupId":"billing"}`); status != 200 || doc["state"] != "EMPTY" {
		t.Fatalf("known group: %d %v", status, doc["state"])
	}

	if status, _ := do("/describe-consumer-group", `{`+conn+`}`); status != http.StatusBadRequest {
		t.Fatalf("no group id: %d", status)
	}
}
