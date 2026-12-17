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
	"slices"
	"strconv"
)

// Observe analytics, with the 4.14.3 answers recorded live: the
// definition lists each metric's measures (the gateway timings have no
// P50), a measure a metric does not support is a 400 with no technical
// code, an unknown metric a 400 observability.query.unknown_metric;
// facets nest one bucket level per --by dimension (GROUP, then LEAF),
// time-series buckets carry key and timestamp. Every string is a
// placeholder.

// observeAnalyticsMeasures are the measures of each defined metric.
var observeAnalyticsMeasures = map[string][]string{
	"HTTP_REQUESTS":               {"COUNT"},
	"HTTP_GATEWAY_LATENCY":        {"AVG", "MIN", "MAX", "P90", "P95", "P99"},
	"HTTP_ENDPOINT_RESPONSE_TIME": {"AVG", "MIN", "MAX", "P90", "P95", "P99"},
}

// observeAnalyticsOrder is the definition's metric order.
var observeAnalyticsOrder = []string{"HTTP_REQUESTS", "HTTP_ENDPOINT_RESPONSE_TIME", "HTTP_GATEWAY_LATENCY"}

// observeAnalyticsUnits are the units of the defined metrics.
var observeAnalyticsUnits = map[string]string{
	"HTTP_REQUESTS": "COUNT", "HTTP_GATEWAY_LATENCY": "MILLISECONDS", "HTTP_ENDPOINT_RESPONSE_TIME": "MILLISECONDS",
}

// observeFacetKeys are the bucket keys and names of each facet dimension.
var observeFacetKeys = map[string][][2]string{
	"API":                    {{"api-1", "placeholder-api"}, {"api-2", "placeholder-api-2"}},
	"HTTP_STATUS_CODE_GROUP": {{"2xx", "2xx Success"}, {"5xx", "5xx Server Error"}},
}

func analyticsDefinition(*http.Request) Response {
	metrics := make([]any, 0, len(observeAnalyticsOrder))
	for _, name := range observeAnalyticsOrder {
		metrics = append(metrics, map[string]any{"name": name, "label": name, "unit": observeAnalyticsUnits[name],
			"measures": observeAnalyticsMeasures[name], "origin": "BUILT_IN", "facets": []string{"API", "HTTP_STATUS_CODE_GROUP"}})
	}

	return observeJSON(http.StatusOK, map[string]any{
		"families": []any{map[string]any{"name": "GATEWAY", "label": "Gateway", "metrics": metrics}},
		"dimensions": []any{
			map[string]any{"name": "API", "label": "API", "origin": "BUILT_IN"},
			map[string]any{"name": "HTTP_STATUS_CODE_GROUP", "label": "Status group", "origin": "BUILT_IN"},
		},
		"truncated": false,
	})
}

// analyticsMeasures answers name=value for each asked measure (COUNT 5,
// any timing 2).
func analyticsMeasures(name string, measures []any) []any {
	out := make([]any, 0, len(measures))

	for _, m := range measures {
		value := 2.0
		if name == "HTTP_REQUESTS" {
			value = 5
		}

		out = append(out, map[string]any{"name": m, "value": value})
	}

	return out
}

// analyticsBuckets nests one level per dimension of by.
func analyticsBuckets(name string, measures []any, by []string) []any {
	if len(by) == 0 {
		return nil
	}

	out := []any{}

	for _, kv := range observeFacetKeys[by[0]] {
		b := map[string]any{"key": kv[0], "name": kv[1]}
		if len(by) > 1 {
			b["type"], b["buckets"] = "GROUP", analyticsBuckets(name, measures, by[1:])
		} else {
			b["type"], b["measures"] = "LEAF", analyticsMeasures(name, measures)
		}

		out = append(out, b)
	}

	return out
}

// analyticsMetric answers one metric of a query, or the 400 of an unknown
// metric or of a measure the metric does not support.
func analyticsMetric(kind, name string, measures []any, by []string) (map[string]any, *Response) {
	supported, known := observeAnalyticsMeasures[name]
	if !known {
		r := observeBadRequest("observability.query.unknown_metric", "Metric '"+name+"' is not supported")

		return nil, &r
	}

	for _, ms := range measures {
		if s, _ := ms.(string); !slices.Contains(supported, s) {
			r := observeJSON(http.StatusBadRequest, map[string]any{"message": "Measure " + s + " is not supported for metric " + name,
				"http_status": http.StatusBadRequest})

			return nil, &r
		}
	}

	metric := map[string]any{"unit": observeAnalyticsUnits[name]}

	switch kind {
	case "facets":
		metric["metric"], metric["buckets"] = name, analyticsBuckets(name, measures, by)
	case "time-series":
		buckets := []any{}
		for i := range 2 {
			ts := 1765000000000 + int64(i)*3600000
			buckets = append(buckets, map[string]any{"key": "placeholder-t" + strconv.Itoa(i), "timestamp": ts, "type": "LEAF",
				"measures": analyticsMeasures(name, measures)})
		}

		metric["name"], metric["buckets"] = name, buckets
	default:
		metric["name"], metric["measures"] = name, analyticsMeasures(name, measures)
	}

	return metric, nil
}

func analyticsQuery(kind string) func(r *http.Request) Response {
	return func(r *http.Request) Response {
		body := observeBody(r)

		var by []string

		for _, d := range asSlice(body["by"]) {
			if s, ok := d.(string); ok {
				by = append(by, s)
			}
		}

		out := []any{}

		for _, x := range asSlice(body["metrics"]) {
			m, _ := x.(map[string]any)
			name, _ := m["name"].(string)

			metric, refused := analyticsMetric(kind, name, asSlice(m["measures"]), by)
			if refused != nil {
				return *refused
			}

			out = append(out, metric)
		}

		return observeJSON(http.StatusOK, map[string]any{"metrics": out})
	}
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

// observeAnalyticsRoutes registers the analytics definition and queries.
func observeAnalyticsRoutes(s *Server, obs string) {
	s.Handle(http.MethodGet, obs+"/analytics/definition", analyticsDefinition)

	for _, k := range []string{"measures", "facets", "time-series"} {
		s.Handle(http.MethodPost, obs+"/analytics/"+k, analyticsQuery(k))
	}
}
