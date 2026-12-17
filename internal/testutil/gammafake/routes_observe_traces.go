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

// Observe traces and LLM token analytics (owner: wp12-observe), with the
// 4.14.3 rules recorded in spikes.md (SB-OBS-1, WP12-C6-1). Every string is
// a placeholder. The trace and v2 analytics routes are wired from
// routes_observe.go (the first registration of a template wins).

// WP12TraceAPI holds three traces (one GET, two POST, one of them 500);
// WP12BusyTraceAPI holds more traces than one search finds.
const (
	WP12TraceAPI     = "api-1"
	WP12BusyTraceAPI = "api-busy"
	// WP12LLMAPI is an LLM proxy with token usage; WP12AbsentAPI is unknown.
	WP12LLMAPI    = "llm-api-1"
	WP12AbsentAPI = "absent-api"
	// wp12TraceCap is the most traces one 4.14.3 search finds.
	wp12TraceCap = 200
)

type wp12Trace struct {
	id, api, method, route string
	status                 int
}

func wp12TraceStore() []wp12Trace {
	traces := []wp12Trace{
		{"trace-1", WP12TraceAPI, "POST", "/placeholder", 200},
		{"trace-2", WP12TraceAPI, "POST", "/placeholder", 500},
		{"trace-3", WP12TraceAPI, "GET", "/placeholder/items", 200},
	}

	for i := range wp12TraceCap + 5 {
		traces = append(traces, wp12Trace{fmt.Sprintf("busy-%03d", i), WP12BusyTraceAPI, "POST", "/busy", 200})
	}

	return traces
}

func (tr wp12Trace) summary() map[string]any {
	status := "unset"
	if tr.status >= 500 {
		status = "error"
	}

	return map[string]any{"traceId": tr.id, "startTimeEpochMs": 1765000000000, "durationNanos": 1000,
		"rootOperationName": tr.method + " " + tr.route, "rootServiceName": "placeholder-gateway", "status": status, "spanCount": 2}
}

// wp12TraceFilters are the trace filter definitions of 4.14.3: EQ only.
var wp12TraceFilters = []map[string]any{
	{"name": "HTTP_METHOD", "label": "HTTP method", "type": "enum", "operators": []string{"EQ"},
		"enumValues": []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"}},
	{"name": "HTTP_STATUS_CODE", "label": "HTTP status code", "type": "number", "operators": []string{"EQ"},
		"range": map[string]any{"min": 100, "max": 599}},
	{"name": "HTTP_ROUTE", "label": "HTTP route", "type": "string", "operators": []string{"EQ"}},
}

func wp12TraceFilter(name string) (map[string]any, bool) {
	for _, f := range wp12TraceFilters {
		if f["name"] == name {
			return f, true
		}
	}

	return nil, false
}

func wp12PageOf(items []any, r *http.Request) map[string]any {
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

		if _, ok := wp12TraceFilter(name); !ok {
			return nil, wp12BadRequest("tracing.filter.unknown_name", "Filter '"+name+"' is not supported by this backend"), false
		}

		if !strings.EqualFold(op, "EQ") {
			return nil, wp12BadRequest("tracing.filter.unsupported_operator",
				"Operator '"+strings.ToLower(op)+"' is not supported yet for filter '"+name+"'"), false
		}

		conds[name] = fmt.Sprint(f["value"])
	}

	return conds, Response{}, true
}

func (tr wp12Trace) matches(conds map[string]string) bool {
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
// wp12TraceCap traces: totalCount stops there.
func searchTraces(r *http.Request) Response {
	body := wp12Body(r)

	api, _ := body["apiId"].(string)
	if api == "" {
		return wp12BadRequest("tracing.scope.missing", "Required scope dimension 'apiId' is missing")
	}

	conds, resp, ok := traceConditions(body)
	if !ok {
		return resp
	}

	found := []any{}

	for _, tr := range wp12TraceStore() {
		if tr.api == api && tr.matches(conds) && len(found) < wp12TraceCap {
			found = append(found, tr.summary())
		}
	}

	return wp12JSON(http.StatusOK, wp12PageOf(found, r))
}

// getTrace needs apiId; a trace of another API is not found.
func getTrace(r *http.Request) Response {
	api := r.URL.Query().Get("apiId")
	if api == "" {
		return wp12BadRequest("tracing.scope.missing", "Required scope dimension 'apiId' is missing")
	}

	id := wp12Seg(r, 7)

	for _, tr := range wp12TraceStore() {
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

			return wp12JSON(http.StatusOK, doc)
		}
	}

	return wp12JSON(http.StatusNotFound, map[string]any{"message": "Trace " + id + " not found for API " + api, "http_status": http.StatusNotFound})
}

func traceFilterDefinitions(*http.Request) Response {
	data := make([]any, 0, len(wp12TraceFilters))
	for _, f := range wp12TraceFilters {
		data = append(data, f)
	}

	return wp12JSON(http.StatusOK, map[string]any{"data": data})
}

// traceFilterValues lists an enum filter's values; a number or string
// filter is 400 value_listing_not_supported; an unknown name 404.
func traceFilterValues(r *http.Request) Response {
	name := wp12Seg(r, 8)

	f, ok := wp12TraceFilter(name)
	if !ok {
		return wp12JSON(http.StatusNotFound, map[string]any{"message": "Trace filter '" + name + "' not found", "http_status": http.StatusNotFound})
	}

	values, enum := f["enumValues"].([]string)
	if !enum {
		return wp12BadRequest("tracing.filter.value_listing_not_supported",
			"Filter type '"+strings.ToUpper(fmt.Sprint(f["type"]))+"' does not support value listing (filter '"+name+"')")
	}

	items := make([]any, 0, len(values))
	for _, v := range values {
		items = append(items, map[string]any{"value": v})
	}

	return wp12JSON(http.StatusOK, wp12PageOf(items, r))
}

// wp12TokenUsage is the token usage of WP12LLMAPI per model and provider.
var wp12TokenUsage = map[string]float64{
	"LLM_PROMPT_TOKEN_SENT": 209, "LLM_PROMPT_TOKEN_RECEIVED": 688, "LLM_PROMPT_TOTAL_TOKEN": 897, "LLM_PROMPT_TOKEN_TOTAL_COST": 0.01585,
}

var wp12TokenUnits = map[string]string{
	"LLM_PROMPT_TOKEN_SENT": "TOKENS", "LLM_PROMPT_TOKEN_RECEIVED": "TOKENS", "LLM_PROMPT_TOTAL_TOKEN": "TOKENS", "LLM_PROMPT_TOKEN_TOTAL_COST": "CURRENCY",
}

var wp12TokenFacets = map[string]string{"LLM_PROXY_MODEL": "placeholder-model", "LLM_PROXY_PROVIDER": "placeholder-provider"}

// wp12AsksForLLM reports whether the API filter of an analytics body names
// WP12LLMAPI (EQ value or IN list).
func wp12AsksForLLM(body map[string]any) bool {
	filters, _ := body["filters"].([]any)

	for _, raw := range filters {
		f, _ := raw.(map[string]any)
		if f["name"] != "API" {
			continue
		}

		switch v := f["value"].(type) {
		case string:
			if v == WP12LLMAPI {
				return true
			}
		case []any:
			if slices.Contains(v, any(WP12LLMAPI)) {
				return true
			}
		}
	}

	return false
}

// wp12AnalyticsMetric answers one requested metric: an LLM token metric
// counts only for the LLM proxy; other metrics keep the placeholder COUNT 5.
func wp12AnalyticsMetric(name, kind string, by []any, llm bool) map[string]any {
	unit, value := "COUNT", 5.0

	if u, token := wp12TokenUnits[name]; token {
		unit, value = u, 0
		if llm {
			value = wp12TokenUsage[name]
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
		key := wp12TokenFacets[fmt.Sprint(by[0])]
		buckets = append(buckets, map[string]any{"key": key, "name": key, "type": "LEAF", "measures": measures})
	}

	item["buckets"] = buckets

	return item
}

// v2Analytics answers the v2 measures and facets: the LLM token metrics
// count only for WP12LLMAPI (any other or unknown API is 0, as 4.14.3
// answers).
func v2Analytics(kind string) Handler {
	return func(r *http.Request) Response {
		body := wp12Body(r)
		llm := wp12AsksForLLM(body)
		by, _ := body["by"].([]any)

		requested, _ := body["metrics"].([]any)
		out := make([]any, 0, len(requested))

		for _, raw := range requested {
			m, _ := raw.(map[string]any)
			name, _ := m["name"].(string)
			out = append(out, wp12AnalyticsMetric(name, kind, by, llm))
		}

		return wp12JSON(http.StatusOK, map[string]any{"metrics": out})
	}
}

// wp12TraceRoutes registers the trace routes, the v2 token analytics and
// the v2 API details the tokens leaf reads (literal ids, so the generic
// v2 API detail of other areas keeps answering every other id).
func wp12TraceRoutes(s *Server, obs string) {
	s.Handle(http.MethodPost, obs+"/traces/search", searchTraces)
	s.Handle(http.MethodGet, obs+"/traces/filters/definition", traceFilterDefinitions)
	s.Handle(http.MethodGet, obs+"/traces/filters/{name}/values", traceFilterValues)
	s.Handle(http.MethodGet, obs+"/traces/{id}", getTrace)

	v2 := "/management/v2/organizations/{org}/environments/{env}"
	for _, k := range []string{"measures", "facets", "time-series"} {
		s.Handle(http.MethodPost, v2+"/analytics/"+k, v2Analytics(k))
	}

	s.Handle(http.MethodGet, v2+"/apis/"+WP12LLMAPI, JSON(`{"id":"`+WP12LLMAPI+`","name":"placeholder-llm","type":"LLM_PROXY"}`))
	s.Handle(http.MethodGet, v2+"/apis/"+WP12TraceAPI, JSON(`{"id":"`+WP12TraceAPI+`","name":"placeholder-mcp","type":"MCP_PROXY"}`))
	s.Handle(http.MethodGet, v2+"/apis/"+WP12AbsentAPI, func(*http.Request) Response {
		return wp12JSON(http.StatusNotFound, map[string]any{"httpStatus": http.StatusNotFound,
			"message": "Api [" + WP12AbsentAPI + "] cannot be found.", "technicalCode": "api.notFound"})
	})
}
