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
	"net/http"
	"testing"
)

func observeSpans(doc map[string]any) []any {
	out, _ := doc["spans"].([]any)

	return out
}

func observeTotal(doc map[string]any) any {
	p, _ := doc["pagination"].(map[string]any)

	return p["totalCount"]
}

// The 4.14.3 trace rules: apiId required, EQ only, a repeated name keeps
// the last condition, at most 200 traces found; get needs apiId and 404s
// a trace of another API; only enum filters list values.
func TestTraceRules(t *testing.T) {
	s := New(t)
	obs := s.URL + "/gamma/organizations/DEFAULT/environments/DEFAULT/observability"
	search := obs + "/traces/search?page=1&perPage=2"

	cases := []struct {
		body   string
		status int
		want   any
	}{
		{`{"timeRange":{}}`, http.StatusBadRequest, "tracing.scope.missing"},
		{`{"apiId":"api-1"}`, http.StatusOK, float64(3)},
		{`{"apiId":"api-1","filters":[{"name":"HTTP_METHOD","operator":"EQ","value":"GET"}]}`, http.StatusOK, float64(1)},
		{`{"apiId":"api-1","filters":[{"name":"HTTP_STATUS_CODE","operator":"EQ","value":500}]}`, http.StatusOK, float64(1)},
		{`{"apiId":"api-1","filters":[{"name":"HTTP_METHOD","operator":"EQ","value":"GET"},{"name":"HTTP_METHOD","operator":"EQ","value":"POST"}]}`, http.StatusOK, float64(2)},
		{`{"apiId":"api-1","filters":[{"name":"HTTP_METHOD","operator":"IN","value":["GET","POST"]}]}`, http.StatusBadRequest, "tracing.filter.unsupported_operator"},
		{`{"apiId":"api-1","filters":[{"name":"API","operator":"EQ","value":"x"}]}`, http.StatusBadRequest, "tracing.filter.unknown_name"},
		{`{"apiId":"api-busy"}`, http.StatusOK, float64(200)},
	}

	for _, c := range cases {
		status, doc := observeDo(t, http.MethodPost, search, c.body)

		got := doc["technicalCode"]
		if status == http.StatusOK {
			got = observeTotal(doc)
		}

		if status != c.status || got != c.want {
			t.Errorf("%s: %d %v, want %d %v", c.body, status, got, c.status, c.want)
		}
	}

	if status, doc := observeDo(t, http.MethodGet, obs+"/traces/trace-2?apiId=api-1", ""); status != http.StatusOK || len(observeSpans(doc)) != 2 {
		t.Errorf("get: %d %v", status, doc)
	}

	for url, want := range map[string]int{
		obs + "/traces/trace-2":                                                          http.StatusBadRequest,
		obs + "/traces/trace-2?apiId=api-busy":                                           http.StatusNotFound,
		obs + "/traces/filters/HTTP_METHOD/values":                                       http.StatusOK,
		obs + "/traces/filters/HTTP_STATUS_CODE/values":                                  http.StatusBadRequest,
		obs + "/traces/filters/HTTP_ROUTE/values?page=1":                                 http.StatusBadRequest,
		obs + "/traces/filters/NOPE/values":                                              http.StatusNotFound,
		obs + "/traces/filters/definition":                                               http.StatusOK,
		s.URL + "/management/v2/organizations/D/environments/D/apis/" + ObserveAbsentAPI: http.StatusNotFound,
		s.URL + "/management/v2/organizations/D/environments/D/apis/" + ObserveLLMAPI:    http.StatusOK,
	} {
		if status, _ := observeDo(t, http.MethodGet, url, ""); status != want {
			t.Errorf("GET %s: %d, want %d", url, status, want)
		}
	}
}

// The v2 token analytics count only the LLM proxy's usage; any other API
// answers 0 (as 4.14.3 does for an unknown id).
func TestV2TokenAnalytics(t *testing.T) {
	s := New(t)
	v2 := s.URL + "/management/v2/organizations/DEFAULT/environments/DEFAULT/analytics/"
	metric := `"metrics":[{"name":"LLM_PROMPT_TOTAL_TOKEN","measures":["SUM"]}]`

	value := func(doc map[string]any) any {
		m, _ := doc["metrics"].([]any)
		first, _ := m[0].(map[string]any)
		ms, _ := first["measures"].([]any)
		v, _ := ms[0].(map[string]any)

		return v["value"]
	}

	_, doc := observeDo(t, http.MethodPost, v2+"measures", `{`+metric+`,"filters":[{"name":"API","operator":"IN","value":["`+ObserveLLMAPI+`","other"]}]}`)
	if value(doc) != float64(897) {
		t.Fatalf("LLM proxy: %v", doc)
	}

	_, doc = observeDo(t, http.MethodPost, v2+"measures", `{`+metric+`,"filters":[{"name":"API","operator":"EQ","value":"`+ObserveAbsentAPI+`"}]}`)
	if value(doc) != float64(0) {
		t.Fatalf("unknown API: %v", doc)
	}

	_, doc = observeDo(t, http.MethodPost, v2+"facets", `{`+metric+`,"by":["LLM_PROXY_MODEL"],"filters":[{"name":"API","operator":"EQ","value":"`+ObserveLLMAPI+`"}]}`)
	if got := observeAsJSON(doc); got != `{"metrics":[{"buckets":[{"key":"placeholder-model","measures":[{"name":"SUM","value":897}],"name":"placeholder-model","type":"LEAF"}],"name":"LLM_PROMPT_TOTAL_TOKEN","unit":"TOKENS"}]}` {
		t.Fatalf("facets: %s", got)
	}
}
