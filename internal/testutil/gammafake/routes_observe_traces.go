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
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// Observe traces and LLM token analytics, with the 4.14.3 rules recorded live. Every string is a placeholder. The trace and v2 analytics
// routes are wired from routes_observe.go (the first registration of a
// template wins).

// ObserveTraceAPI holds three traces (one GET, two POST, one of them 500);
// ObserveBusyTraceAPI holds more traces than one search finds.
const (
	ObserveTraceAPI     = "api-1"
	ObserveBusyTraceAPI = "api-busy"
	// ObserveLLMAPI is an LLM proxy with token usage; ObserveAbsentAPI is unknown.
	ObserveLLMAPI    = "llm-api-1"
	ObserveAbsentAPI = "absent-api"
	// observeTraceCap is the most traces one 4.14.3 search finds.
	observeTraceCap = 200
)

type observeTrace struct {
	id, api, method, route string
	status                 int
}

func observeTraceStore() []observeTrace {
	traces := []observeTrace{
		{"trace-1", ObserveTraceAPI, "POST", "/placeholder", 200},
		{"trace-2", ObserveTraceAPI, "POST", "/placeholder", 500},
		{"trace-3", ObserveTraceAPI, "GET", "/placeholder/items", 200},
	}

	for i := range observeTraceCap + 5 {
		traces = append(traces, observeTrace{fmt.Sprintf("busy-%03d", i), ObserveBusyTraceAPI, "POST", "/busy", 200})
	}

	return traces
}

func (tr observeTrace) summary() map[string]any {
	status := "unset"
	if tr.status >= 500 {
		status = "error"
	}

	return map[string]any{"traceId": tr.id, "startTimeEpochMs": 1765000000000, "durationNanos": 1000,
		"rootOperationName": tr.method + " " + tr.route, "rootServiceName": "placeholder-gateway", "status": status, "spanCount": 2}
}

// observeTraceFilters are the trace filter definitions of 4.14.3: EQ only.
var observeTraceFilters = []map[string]any{
	{"name": "HTTP_METHOD", "label": "HTTP method", "type": "enum", "operators": []string{"EQ"},
		"enumValues": []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"}},
	{"name": "HTTP_STATUS_CODE", "label": "HTTP status code", "type": "number", "operators": []string{"EQ"},
		"range": map[string]any{"min": 100, "max": 599}},
	{"name": "HTTP_ROUTE", "label": "HTTP route", "type": "string", "operators": []string{"EQ"}},
}

func observeTraceFilter(name string) (map[string]any, bool) {
	for _, f := range observeTraceFilters {
		if f["name"] == name {
			return f, true
		}
	}

	return nil, false
}

func observePageOf(items []any, r *http.Request) map[string]any {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	perPage, _ := strconv.Atoi(r.URL.Query().Get("perPage"))
	page, perPage = max(page, 1), max(perPage, 1)

	from := min((page-1)*perPage, len(items))
	to := min(from+perPage, len(items))

	return map[string]any{"data": items[from:to], "pagination": map[string]any{"page": page, "perPage": perPage,
		"pageCount": (len(items) + perPage - 1) / perPage, "pageItemsCount": to - from, "totalCount": len(items)}}
}

// traceConditions reads the filters of a search body: a known name, the EQ
// operator only; a later condition on a name replaces the earlier one
// (4.14.3 keeps the last, silently).
func traceConditions(body map[string]any) (map[string]string, Response, bool) {
	conds := map[string]string{}
	filters, _ := body["filters"].([]any)

	for _, raw := range filters {
		f, _ := raw.(map[string]any)
		name, _ := f["name"].(string)
		op, _ := f["operator"].(string)

		if _, ok := observeTraceFilter(name); !ok {
			return nil, observeBadRequest("tracing.filter.unknown_name", "Filter '"+name+"' is not supported by this backend"), false
		}

		if !strings.EqualFold(op, "EQ") {
			return nil, observeBadRequest("tracing.filter.unsupported_operator",
				"Operator '"+strings.ToLower(op)+"' is not supported yet for filter '"+name+"'"), false
		}

		conds[name] = fmt.Sprint(f["value"])
	}

	return conds, Response{}, true
}

func (tr observeTrace) matches(conds map[string]string) bool {
	for name, v := range conds {
		switch name {
		case "HTTP_METHOD":
			if tr.method != v {
				return false
			}
		case "HTTP_STATUS_CODE":
			if strconv.Itoa(tr.status) != v {
				return false
			}
		case "HTTP_ROUTE":
			if tr.route != v {
				return false
			}
		}
	}

	return true
}

// searchTraces needs apiId (400 tracing.scope.missing) and finds at most
// observeTraceCap traces: totalCount stops there.
func searchTraces(r *http.Request) Response {
	body := observeBody(r)

	api, _ := body["apiId"].(string)
	if api == "" {
		return observeBadRequest("tracing.scope.missing", "Required scope dimension 'apiId' is missing")
	}

	conds, resp, ok := traceConditions(body)
	if !ok {
		return resp
	}

	found := []any{}

	for _, tr := range observeTraceStore() {
		if tr.api == api && tr.matches(conds) && len(found) < observeTraceCap {
			found = append(found, tr.summary())
		}
	}

	return observeJSON(http.StatusOK, observePageOf(found, r))
}

// getTrace needs apiId; a trace of another API is not found.
func getTrace(r *http.Request) Response {
	api := r.URL.Query().Get("apiId")
	if api == "" {
		return observeBadRequest("tracing.scope.missing", "Required scope dimension 'apiId' is missing")
	}

	id := observeSeg(r, 7)

	for _, tr := range observeTraceStore() {
		if tr.id == id && tr.api == api {
			doc := tr.summary()
			doc["spans"] = []any{
				map[string]any{"spanId": "span-1", "traceId": id, "operationName": tr.method + " " + tr.route, "kind": "SERVER",
					"serviceName": "placeholder-gateway", "startTimeEpochMs": 1765000000000, "durationNanos": 1000, "status": doc["status"],
					"attributes": map[string]any{"http.request.method": tr.method, "http.response.status_code": tr.status}, "events": []any{}, "payloadLogs": []any{}},
				map[string]any{"spanId": "span-2", "traceId": id, "operationName": "policy", "kind": "INTERNAL",
					"serviceName": "placeholder-gateway", "startTimeEpochMs": 1765000000000, "durationNanos": 500, "status": "unset",
					"attributes": map[string]any{}, "events": []any{}, "payloadLogs": []any{}},
			}

			return observeJSON(http.StatusOK, doc)
		}
	}

	return observeJSON(http.StatusNotFound, map[string]any{"message": "Trace " + id + " not found for API " + api, "http_status": http.StatusNotFound})
}

func traceFilterDefinitions(*http.Request) Response {
	data := make([]any, 0, len(observeTraceFilters))
	for _, f := range observeTraceFilters {
		data = append(data, f)
	}

	return observeJSON(http.StatusOK, map[string]any{"data": data})
}

// traceFilterValues lists an enum filter's values; a number or string
// filter is 400 value_listing_not_supported; an unknown name 404.
func traceFilterValues(r *http.Request) Response {
	name := observeSeg(r, 8)

	f, ok := observeTraceFilter(name)
	if !ok {
		return observeJSON(http.StatusNotFound, map[string]any{"message": "Trace filter '" + name + "' not found", "http_status": http.StatusNotFound})
	}

	values, enum := f["enumValues"].([]string)
	if !enum {
		return observeBadRequest("tracing.filter.value_listing_not_supported",
			"Filter type '"+strings.ToUpper(fmt.Sprint(f["type"]))+"' does not support value listing (filter '"+name+"')")
	}

	items := make([]any, 0, len(values))
	for _, v := range values {
		items = append(items, map[string]any{"value": v})
	}

	return observeJSON(http.StatusOK, observePageOf(items, r))
}

// observeTokenUsage is the token usage of ObserveLLMAPI per model and provider.
var observeTokenUsage = map[string]float64{
	"LLM_PROMPT_TOKEN_SENT": 209, "LLM_PROMPT_TOKEN_RECEIVED": 688, "LLM_PROMPT_TOTAL_TOKEN": 897, "LLM_PROMPT_TOKEN_TOTAL_COST": 0.01585,
}

var observeTokenUnits = map[string]string{
	"LLM_PROMPT_TOKEN_SENT": "TOKENS", "LLM_PROMPT_TOKEN_RECEIVED": "TOKENS", "LLM_PROMPT_TOTAL_TOKEN": "TOKENS", "LLM_PROMPT_TOKEN_TOTAL_COST": "CURRENCY",
}

var observeTokenFacets = map[string]string{
	"LLM_PROXY_MODEL": "placeholder-model", "LLM_PROXY_PROVIDER": "placeholder-provider",
	"APPLICATION": "app-1", "PLAN": "plan-1", "API": ObserveLLMAPI,
}

// observeAsksForLLM reports whether the API filter of an analytics body names
// ObserveLLMAPI (EQ value or IN list).
func observeAsksForLLM(body map[string]any) bool {
	filters, _ := body["filters"].([]any)

	for _, raw := range filters {
		f, _ := raw.(map[string]any)
		if f["name"] != "API" {
			continue
		}

		switch v := f["value"].(type) {
		case string:
			if v == ObserveLLMAPI {
				return true
			}
		case []any:
			if slices.Contains(v, any(ObserveLLMAPI)) {
				return true
			}
		}
	}

	return false
}

// observeAnalyticsMetric answers one requested metric: an LLM token metric
// counts only for the LLM proxy; other metrics keep the placeholder COUNT 5.
func observeAnalyticsMetric(name, kind string, by []any, llm bool) map[string]any {
	unit, value := "COUNT", 5.0

	if u, token := observeTokenUnits[name]; token {
		unit, value = u, 0
		if llm {
			value = observeTokenUsage[name]
		}
	}

	measures := []any{map[string]any{"name": "SUM", "value": value}}
	item := map[string]any{"name": name, "unit": unit}

	if kind != "facets" || len(by) == 0 {
		item["measures"] = measures

		return item
	}

	buckets := []any{}

	if value != 0 {
		key := observeTokenFacets[fmt.Sprint(by[0])]
		buckets = append(buckets, map[string]any{"key": key, "name": key, "type": "LEAF", "measures": measures})
	}

	item["buckets"] = buckets

	return item
}

// v2Analytics answers the v2 measures and facets: the LLM token metrics
// count only for ObserveLLMAPI (any other or unknown API is 0, as 4.14.3
// answers).
func v2Analytics(kind string) Handler {
	return func(r *http.Request) Response {
		body := observeBody(r)
		llm := observeAsksForLLM(body)
		by, _ := body["by"].([]any)

		requested, _ := body["metrics"].([]any)
		out := make([]any, 0, len(requested))

		for _, raw := range requested {
			m, _ := raw.(map[string]any)
			name, _ := m["name"].(string)
			out = append(out, observeAnalyticsMetric(name, kind, by, llm))
		}

		return observeJSON(http.StatusOK, map[string]any{"metrics": out})
	}
}

// observeTraceRoutes registers the trace routes, the v2 token analytics and
// the v2 API details the tokens leaf reads (literal ids, so the generic
// v2 API detail of other areas keeps answering every other id).
func observeTraceRoutes(s *Server, obs string) {
	s.Handle(http.MethodPost, obs+"/traces/search", searchTraces)
	s.Handle(http.MethodGet, obs+"/traces/filters/definition", traceFilterDefinitions)
	s.Handle(http.MethodGet, obs+"/traces/filters/{name}/values", traceFilterValues)
	s.Handle(http.MethodGet, obs+"/traces/{id}", getTrace)

	v2 := "/management/v2/organizations/{org}/environments/{env}"
	for _, k := range []string{"measures", "facets", "time-series"} {
		s.Handle(http.MethodPost, v2+"/analytics/"+k, v2Analytics(k))
	}

	s.Handle(http.MethodGet, v2+"/apis/"+ObserveLLMAPI, JSON(`{"id":"`+ObserveLLMAPI+`","name":"placeholder-llm","type":"LLM_PROXY"}`))
	s.Handle(http.MethodGet, v2+"/apis/"+ObserveTraceAPI, JSON(`{"id":"`+ObserveTraceAPI+`","name":"placeholder-mcp","type":"MCP_PROXY"}`))
	s.Handle(http.MethodGet, v2+"/apis/"+ObserveAbsentAPI, func(*http.Request) Response {
		return observeJSON(http.StatusNotFound, map[string]any{"httpStatus": http.StatusNotFound,
			"message": "Api [" + ObserveAbsentAPI + "] cannot be found.", "technicalCode": "api.notFound"})
	})
}
