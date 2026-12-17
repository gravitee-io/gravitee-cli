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

// The analytics answers of 4.14.3: the timings have no P50 in the
// definition and the query refuses it with a 400 without a technical code;
// an unknown metric carries one; facets nest one level per dimension.
func TestAnalyticsRules(t *testing.T) {
	s := New(t)
	obs := s.URL + "/gamma/organizations/DEFAULT/environments/DEFAULT/observability/analytics/"

	status, def := observeDo(t, http.MethodGet, obs+"definition?apiType=HTTP_PROXY", "")
	if status != http.StatusOK || len(asSlice(def["families"])) != 1 || len(asSlice(def["dimensions"])) != 2 {
		t.Fatalf("definition: %d %v", status, def)
	}

	status, doc := observeDo(t, http.MethodPost, obs+"measures", `{"metrics":[{"name":"HTTP_GATEWAY_LATENCY","measures":["P50"]}]}`)
	if status != http.StatusBadRequest || doc["technicalCode"] != nil || doc["message"] != "Measure P50 is not supported for metric HTTP_GATEWAY_LATENCY" {
		t.Fatalf("P50: %d %v", status, doc)
	}

	if status, doc = observeDo(t, http.MethodPost, obs+"measures", `{"metrics":[{"name":"NOPE","measures":["AVG"]}]}`); status != http.StatusBadRequest ||
		doc["technicalCode"] != "observability.query.unknown_metric" {
		t.Fatalf("unknown metric: %d %v", status, doc)
	}

	status, doc = observeDo(t, http.MethodPost, obs+"facets",
		`{"metrics":[{"name":"HTTP_REQUESTS","measures":["COUNT"]}],"by":["API","HTTP_STATUS_CODE_GROUP"]}`)
	metric, _ := asSlice(doc["metrics"])[0].(map[string]any)
	outer, _ := asSlice(metric["buckets"])[0].(map[string]any)

	if status != http.StatusOK || metric["metric"] != "HTTP_REQUESTS" || outer["type"] != "GROUP" || len(asSlice(outer["buckets"])) != 2 {
		t.Fatalf("facets: %d %v", status, doc)
	}

	status, doc = observeDo(t, http.MethodPost, obs+"time-series", `{"metrics":[{"name":"HTTP_REQUESTS","measures":["COUNT"]}],"interval":3600000}`)
	if metric, _ = asSlice(doc["metrics"])[0].(map[string]any); status != http.StatusOK || len(asSlice(metric["buckets"])) != 2 {
		t.Fatalf("time-series: %d %v", status, doc)
	}
}
