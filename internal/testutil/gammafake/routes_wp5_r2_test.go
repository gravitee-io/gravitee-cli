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
	"sort"
	"strings"
	"testing"
)

// TestWP5FetchCardKeepsTheLiveRules pins the _fetchCard answers recorded
// live (spikes WP5-R1, WP5-R9): a public host answers the prefilled
// definition with the live key set and an entrypoint on the card's host;
// a host that is not public, and example.com (no card), answer 502
// agent.card.fetch_failed; a URL that is not http(s) answers 400.
func TestWP5FetchCardKeepsTheLiveRules(t *testing.T) {
	s := New(t)
	fetch := s.URL + "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim/catalog/agents/_fetchCard"

	do := func(u string) (int, map[string]any) {
		t.Helper()

		b, _ := json.Marshal(map[string]string{"url": u})
		req, _ := http.NewRequest(http.MethodPost, fetch, bytes.NewReader(b)) //nolint:noctx // local test server
		req.Header.Set("Authorization", "Bearer "+DefaultToken)
		req.Header.Set("Content-Type", "application/json")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()

		var m map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&m)

		return resp.StatusCode, m
	}

	status, m := do("https://agents.example.com/billing")
	keys := make([]string, 0, len(m))

	for k := range m {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	if status != http.StatusOK || strings.Join(keys, ",") != "a2aCard,capabilities,description,entrypoints,metadata,models,name,tools,version" {
		t.Fatalf("public host: %d keys %v", status, keys)
	}

	eps, _ := m["entrypoints"].([]any)
	ep, _ := eps[0].(map[string]any)

	var card map[string]any

	raw, _ := m["a2aCard"].(string)
	if ep["url"] != "https://agents.example.com/a2a/v1" || json.Unmarshal([]byte(raw), &card) != nil {
		t.Fatalf("entrypoint %v, card %v", ep["url"], m["a2aCard"])
	}

	for _, u := range []string{"http://localhost:8083/x.json", "http://127.0.0.1/", "http://10.0.0.1/", "http://[::1]/", "http://app.localhost/", "https://example.com"} {
		if status, m := do(u); status != http.StatusBadGateway || m["code"] != "agent.card.fetch_failed" {
			t.Fatalf("%s: %d %v, want 502 agent.card.fetch_failed", u, status, m["code"])
		}
	}

	for _, u := range []string{"ftp://agents.example.com", "", "https://"} {
		if status, m := do(u); status != http.StatusBadRequest || m["code"] != "agent.card.invalid_url" {
			t.Fatalf("%q: %d %v, want 400 agent.card.invalid_url", u, status, m["code"])
		}
	}
}

// TestWP5FilterValuesFollowTheAgents pins the live rule of spike WP5-R10:
// _filterValues is drawn from the agents that exist now. A created agent
// adds its source (named when the fake holds it, else "") and its risk
// classification; a deleted one adds nothing.
func TestWP5FilterValuesFollowTheAgents(t *testing.T) {
	s := New(t)
	agents := s.URL + "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim/catalog/agents"

	do := func(method, u, body string) map[string]any {
		t.Helper()

		req, _ := http.NewRequest(method, u, strings.NewReader(body)) //nolint:noctx // local test server
		req.Header.Set("Authorization", "Bearer "+DefaultToken)
		req.Header.Set("Content-Type", "application/json")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()

		var m map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&m)

		return m
	}

	fv := func() string {
		b, _ := json.Marshal(do(http.MethodGet, agents+"/_filterValues", ""))

		return string(b)
	}

	base := `{"catalogStates":["REGISTERED"],"riskClassifications":["UNCLASSIFIED"],"sources":[{"id":"s-1","name":"source"}],"sponsors":[]}`
	if got := fv(); got != base {
		t.Fatalf("no agent created: %s", got)
	}

	created := do(http.MethodPost, agents, `{"sourceId":"src-unknown","riskClassification":"HIGH","definition":{"name":"x"}}`)
	id, _ := created["id"].(string)

	want := `{"catalogStates":["REGISTERED"],"riskClassifications":["UNCLASSIFIED","HIGH"],"sources":[{"id":"s-1","name":"source"},{"id":"src-unknown","name":""}],"sponsors":[]}`
	if got := fv(); got != want {
		t.Fatalf("after create:\n%s\nwant\n%s", got, want)
	}

	do(http.MethodDelete, agents+"/"+id, "")

	if got := fv(); got != base {
		t.Fatalf("after delete: %s", got)
	}
}
