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

// The 4.14.3 storage rules of a metric definition (spike WP12-R2S6): a blank
// or null label and an empty unit are not stored, exposed null is true,
// other JSON types are coerced, and an unknown type word of an additional
// metric is 400 unknown_type_prefix on POST and on the record routes.
func TestMetricStorageRules(t *testing.T) {
	s := New(t)
	base := s.URL + "/gamma/organizations/DEFAULT/environments/DEFAULT/observability/metric-definitions"
	record := base + "/record?name="

	for _, c := range []struct {
		body string
		want map[string]any
	}{
		{`{"name":"custom.a","label":"  ","exposed":null}`, map[string]any{"label": nil, "exposed": true}},
		{`{"name":"custom.b","label":5,"exposed":"false"}`, map[string]any{"label": "5", "exposed": false}},
		{`{"name":"additional-metrics.long_c","unit":""}`, map[string]any{"unit": nil, "exposed": true}},
		{`{"name":"additional-metrics.json_d","unit":"BOGUS"}`, map[string]any{"unit": "BOGUS", "valueType": "JSON"}},
	} {
		status, doc := wp12Do(t, http.MethodPost, base, c.body)
		for k, v := range c.want {
			if status != http.StatusCreated || doc[k] != v {
				t.Errorf("POST %s: %d, %s = %v, want %v", c.body, status, k, doc[k], v)
			}
		}
	}

	if status, doc := wp12Do(t, http.MethodPut, record+"custom.b", `{"label":"","exposed":false}`); status != http.StatusOK || doc["label"] != nil {
		t.Errorf("PUT blank label: %d %v", status, doc)
	}

	if status, doc := wp12Do(t, http.MethodPost, base, `{"name":"additional-metrics.boolean_x"}`); status != http.StatusBadRequest || doc["technicalCode"] != wp12MetricTypePrefix {
		t.Errorf("POST boolean_: %d %v", status, doc["technicalCode"])
	}

	for _, name := range []string{"additional-metrics.bogus_x", "additional-metrics.x"} {
		for _, m := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
			if status, doc := wp12Do(t, m, record+name, `{}`); status != http.StatusBadRequest || doc["technicalCode"] != wp12MetricTypePrefix {
				t.Errorf("%s %s: %d %v", m, name, status, doc["technicalCode"])
			}
		}
	}
}
