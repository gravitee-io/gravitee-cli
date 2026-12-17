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
	"io"
	"net/http"
	"strings"
	"testing"
)

func observeDo(t *testing.T, method, url, body string) (int, map[string]any) {
	t.Helper()

	req, err := http.NewRequest(method, url, bytes.NewReader([]byte(body))) //nolint:noctx // local test server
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

	data, _ := io.ReadAll(resp.Body)

	var doc map[string]any
	_ = json.Unmarshal(data, &doc)

	return resp.StatusCode, doc
}

// The metric-definitions rules of 4.14.3: name prefixes, the derived raw
// key and value type, 400 duplicate, a full-replace PUT, unit only on
// additional metrics, DELETE 204 then 404.
func TestMetricDefinitionRules(t *testing.T) {
	s := New(t)
	base := s.URL + "/gamma/organizations/DEFAULT/environments/DEFAULT/observability/metric-definitions"
	record := base + "/record?name="

	refusals := []struct{ body, code string }{
		{`{"name":"plain"}`, observeMetricInvalidName},
		{`{"name":"custom.x","valueType":"LONG"}`, observeMetricInvalidBody},
		{`{"name":"custom.x","unit":"COUNT"}`, observeMetricUnit},
		{`{"name":"custom.actor"}`, observeMetricDuplicate},
	}

	for _, c := range refusals {
		if status, doc := observeDo(t, http.MethodPost, base, c.body); status != http.StatusBadRequest || doc["technicalCode"] != c.code {
			t.Errorf("POST %s: %d %v, want 400 %s", c.body, status, doc["technicalCode"], c.code)
		}
	}

	status, doc := observeDo(t, http.MethodPost, base, `{"name":"additional-metrics.long_x","unit":"COUNT","label":"l"}`)
	if status != http.StatusCreated || doc["rawKey"] != "long_x" || doc["valueType"] != "LONG" || doc["exposed"] != true {
		t.Fatalf("declare: %d %v", status, doc)
	}

	if status, doc = observeDo(t, http.MethodPut, record+"additional-metrics.long_x", `{"exposed":false}`); status != http.StatusOK ||
		doc["label"] != nil || doc["exposed"] != false || doc["unit"] != nil {
		t.Fatalf("PUT is a full replace: %d %v", status, doc)
	}

	if status, _ = observeDo(t, http.MethodPut, record+"additional-metrics.long_x", `{"name":"x"}`); status != http.StatusBadRequest {
		t.Fatalf("PUT with name: %d, want 400", status)
	}

	status, doc = observeDo(t, http.MethodGet, base, "")
	if data, _ := doc["data"].([]any); status != http.StatusOK || len(data) != 4 {
		t.Fatalf("list (built-in, two declared, one discovered): %d %v", status, doc)
	}

	if status, _ = observeDo(t, http.MethodDelete, record+"additional-metrics.long_x", ""); status != http.StatusNoContent {
		t.Fatalf("delete: %d", status)
	}

	for _, m := range []string{http.MethodGet, http.MethodDelete} {
		if status, _ = observeDo(t, m, record+"additional-metrics.long_x", ""); status != http.StatusNotFound {
			t.Fatalf("%s after delete: %d, want 404", m, status)
		}
	}
}

// GET …/filters/values answers the first name only; resolve labels
// known ids, leaves unknown ids out and refuses "values".
func TestFilterValuesAndResolve(t *testing.T) {
	s := New(t)
	obs := s.URL + "/gamma/organizations/DEFAULT/environments/DEFAULT/observability"

	_, doc := observeDo(t, http.MethodGet, obs+"/filters/values?name=AUTHZ_DECISION&name=RECORD_TYPE", "")
	if data, _ := doc["data"].([]any); len(data) != 3 || !strings.Contains(observeAsJSON(data), "PERMIT") || strings.Contains(observeAsJSON(data), "REQUEST") {
		t.Fatalf("first name only: %v", doc)
	}

	if status, _ := observeDo(t, http.MethodGet, obs+"/filters/values", ""); status != http.StatusBadRequest {
		t.Fatalf("no name: %d, want 400", status)
	}

	_, doc = observeDo(t, http.MethodPost, obs+"/filters/resolve", `{"entries":[{"filterName":"API","ids":["api-1","api-x"]}]}`)
	if got := observeAsJSON(doc); got != `{"entries":[{"filterName":"API","labels":{"api-1":"placeholder-api"}}]}` {
		t.Fatalf("resolve: %s", got)
	}

	if status, _ := observeDo(t, http.MethodPost, obs+"/filters/resolve", `{"entries":[{"filterName":"API","values":["a"]}]}`); status != http.StatusBadRequest {
		t.Fatalf("values: %d, want 400", status)
	}
}

func observeAsJSON(v any) string {
	b, _ := json.Marshal(v)

	return string(b)
}

// The list keeps the requested origins (repeated values OR, case ignored)
// and refuses an unknown or comma-joined one; a discovered metric is
// listed but has no record; a built-in name is 400 invalid_name on the
// record routes.
func TestMetricListOriginsAndRecords(t *testing.T) {
	s := New(t)
	base := s.URL + "/gamma/organizations/DEFAULT/environments/DEFAULT/observability/metric-definitions"

	for q, want := range map[string]int{"origin=DECLARED": 1, "origin=declared": 1, "origin=DECLARED&origin=BUILT_IN": 2, "origin=DISCOVERED": 1, "": 3} {
		status, doc := observeDo(t, http.MethodGet, base+"?"+q, "")
		if data, _ := doc["data"].([]any); status != http.StatusOK || len(data) != want {
			t.Errorf("?%s: %d, %d items, want %d", q, status, len(data), want)
		}
	}

	for _, q := range []string{"origin=BOGUS", "origin=DECLARED,BUILT_IN"} {
		if status, _ := observeDo(t, http.MethodGet, base+"?"+q, ""); status != http.StatusBadRequest {
			t.Errorf("?%s: %d, want 400", q, status)
		}
	}

	if status, _ := observeDo(t, http.MethodGet, base+"/record?name=additional-metrics.keyword_placeholder-discovered", ""); status != http.StatusNotFound {
		t.Errorf("discovered record: %d, want 404", status)
	}

	if status, doc := observeDo(t, http.MethodPut, base+"/record?name=HTTP_REQUESTS", `{"label":"x"}`); status != http.StatusBadRequest || doc["technicalCode"] != observeMetricInvalidName {
		t.Errorf("built-in record: %d %v, want 400 invalid_name", status, doc["technicalCode"])
	}
}
