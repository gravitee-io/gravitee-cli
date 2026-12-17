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
	"sort"
	"strings"
	"sync"
)

// Observe metric definitions and filter values, with the 4.14.3 rules
// recorded live. Every string is a placeholder.

// observeMetrics is the metric-definitions collection of one fake, keyed by
// name. It starts with one built-in and one declared metric; the list also
// shows one discovered metric, which has no record (GET …/record → 404, as
// 4.14.3 answers for a discovered name).
type observeMetrics struct {
	items map[string]map[string]any
	mu    sync.Mutex
}

// observeDiscovered is listed with origin DISCOVERED and has no record.
var observeDiscovered = map[string]any{"name": "additional-metrics.keyword_placeholder-discovered", "origin": "DISCOVERED",
	"rawKey": "keyword_placeholder-discovered", "valueType": "KEYWORD", "type": "keyword", "exposed": true}

const (
	observeMetricInvalidName = "observability.metric_definition.invalid_name"
	observeMetricInvalidBody = "observability.metric_definition.invalid_body"
	observeMetricDuplicate   = "observability.metric_definition.duplicate"
	observeMetricUnit        = "observability.metric_definition.unit_not_allowed"
	observeMetricTypePrefix  = "observability.metric_definition.unknown_type_prefix"
)

// observeMetricTypes are the type words of an additional metric name; another
// word is 400 unknown_type_prefix on every route.
var observeMetricTypes = []string{"long", "int", "double", "bool", "keyword", "string", "json"}

func observeUnknownTypePrefix(name string) Response {
	return observeBadRequest(observeMetricTypePrefix, "'"+name+"' has no known type prefix: use long_, int_, double_, bool_, keyword_, string_ or json_")
}

func newObserveMetrics() *observeMetrics {
	return &observeMetrics{items: map[string]map[string]any{
		"HTTP_REQUESTS": {"name": "HTTP_REQUESTS", "origin": "BUILT_IN", "valueType": "LONG", "exposed": true, "label": "Requests"},
		"custom.actor": {"name": "custom.actor", "rawKey": "custom.actor", "valueType": "KEYWORD", "label": "Actor",
			"exposed": true, "createdAt": "2026-01-01T00:00:00Z", "updatedAt": "2026-01-01T00:00:00Z"},
	}}
}

// observeBadRequest is a 400 with a technical code, as the observability
// routes answer.
func observeBadRequest(code, msg string) Response {
	return observeJSON(http.StatusBadRequest, map[string]any{"message": msg, "technicalCode": code, "http_status": http.StatusBadRequest})
}

// derive returns the raw key and value type the server derives from a
// name: custom.* keeps the name and is a KEYWORD; additional-metrics.<type>_x
// is keyed <type>_x and typed by <type>.
func (*observeMetrics) derive(name string) (rawKey, valueType string, ok bool) {
	if strings.HasPrefix(name, "custom.") && len(name) > len("custom.") {
		return name, "KEYWORD", true
	}

	rest, found := strings.CutPrefix(name, "additional-metrics.")
	if typ, _, typed := strings.Cut(rest, "_"); found && typed && slices.Contains(observeMetricTypes, typ) {
		return rest, strings.ToUpper(typ), true
	}

	return "", "", false
}

// typedWrongly reports an additional-metrics name whose type word is not
// one of observeMetricTypes.
func typedWrongly(name string) bool {
	rest, found := strings.CutPrefix(name, "additional-metrics.")
	typ, _, _ := strings.Cut(rest, "_")

	return found && !slices.Contains(observeMetricTypes, typ)
}

// checkBody applies the body rules shared by POST and PUT: only the listed
// properties, and a unit only on an additional metric.
func (*observeMetrics) checkBody(body map[string]any, name string, allowed ...string) (Response, bool) {
	for k := range body {
		if !slices.Contains(allowed, k) {
			return observeBadRequest(observeMetricInvalidBody, "Property ["+k+"] is not recognized"), true
		}
	}

	if _, unit := body["unit"]; unit && strings.HasPrefix(name, "custom.") {
		return observeBadRequest(observeMetricUnit, "a unit only applies to an additional metric"), true
	}

	return Response{}, false
}

// list answers the whole collection; each origin query value keeps that
// origin (repeated values OR, case ignored); an unknown or comma-joined
// value is 400.
func (st *observeMetrics) list(r *http.Request) Response {
	keep := map[string]bool{}

	for _, o := range r.URL.Query()["origin"] {
		o = strings.ToUpper(o)
		if !slices.Contains([]string{"BUILT_IN", "DISCOVERED", "DECLARED"}, o) {
			return observeJSON(http.StatusBadRequest, map[string]any{"message": "Unknown origin value '" + o + "'", "http_status": http.StatusBadRequest})
		}

		keep[o] = true
	}

	st.mu.Lock()
	defer st.mu.Unlock()

	names := make([]string, 0, len(st.items))
	for n := range st.items {
		names = append(names, n)
	}

	sort.Strings(names)

	data := make([]any, 0, len(names)+1)

	for _, n := range names {
		item := map[string]any{"origin": "DECLARED"}
		for k, v := range st.items[n] {
			if k != "createdAt" && k != "updatedAt" {
				item[k] = v
			}
		}

		data = append(data, item)
	}

	data = append(data, observeDiscovered)

	if len(keep) > 0 {
		data = slices.DeleteFunc(data, func(v any) bool {
			o, _ := v.(map[string]any)["origin"].(string)

			return !keep[o]
		})
	}

	return observeJSON(http.StatusOK, map[string]any{"data": data, "refreshedAt": "2026-01-01T00:00:00Z", "truncated": false})
}

func (st *observeMetrics) declare(r *http.Request) Response {
	body := observeBody(r)
	name, _ := body["name"].(string)

	rawKey, valueType, ok := st.derive(name)

	switch {
	case typedWrongly(name):
		return observeUnknownTypePrefix(name)
	case !ok:
		return observeBadRequest(observeMetricInvalidName, "a metric name starts with custom. or additional-metrics.")
	}

	if resp, refused := st.checkBody(body, name, "name", "label", "exposed", "unit"); refused {
		return resp
	}

	st.mu.Lock()
	defer st.mu.Unlock()

	if _, taken := st.items[name]; taken {
		return observeBadRequest(observeMetricDuplicate, "the metric definition already exists")
	}

	m := st.record(name, rawKey, valueType, body)
	st.items[name] = m

	return observeJSON(http.StatusCreated, m)
}

// record builds a stored record: a full replace of label, exposed and unit,
// as 4.14.3 stores them: a blank or null label and an empty or null unit
// are not stored, exposed left out or null is true, and other JSON types
// are coerced (label 5 → "5", exposed "false" → false).
func (*observeMetrics) record(name, rawKey, valueType string, body map[string]any) map[string]any {
	m := map[string]any{"name": name, "rawKey": rawKey, "valueType": valueType, "exposed": true,
		"createdAt": "2026-01-01T00:00:00Z", "updatedAt": "2026-01-02T00:00:00Z"}

	if v, ok := body["label"]; ok && v != nil && strings.TrimSpace(fmt.Sprint(v)) != "" {
		m["label"] = fmt.Sprint(v)
	}

	if v, ok := body["unit"]; ok && v != nil && fmt.Sprint(v) != "" {
		m["unit"] = fmt.Sprint(v)
	}

	switch v := body["exposed"].(type) {
	case bool:
		m["exposed"] = v
	case string:
		m["exposed"] = strings.EqualFold(v, "true")
	}

	return m
}

func (st *observeMetrics) one(r *http.Request) (string, Response, bool) {
	name := r.URL.Query().Get("name")
	if name == "" {
		return "", observeBadRequest("observability.metric_definition.name_required", "name is required"), false
	}

	if !strings.HasPrefix(name, "custom.") && !strings.HasPrefix(name, "additional-metrics.") {
		return name, observeBadRequest(observeMetricInvalidName, "'"+name+"' is not an additional or custom metric field"), false
	}

	if typedWrongly(name) {
		return name, observeUnknownTypePrefix(name), false
	}

	st.mu.Lock()
	_, ok := st.items[name]
	st.mu.Unlock()

	if !ok {
		return name, Response{Status: http.StatusNotFound,
			Body: []byte(`{"message":"No metric definition in this environment","http_status":404}`)}, false
	}

	return name, Response{}, true
}

func (st *observeMetrics) get(r *http.Request) Response {
	name, resp, ok := st.one(r)
	if !ok {
		return resp
	}

	st.mu.Lock()
	defer st.mu.Unlock()

	return observeJSON(http.StatusOK, st.items[name])
}

func (st *observeMetrics) save(r *http.Request) Response {
	name, resp, ok := st.one(r)
	if !ok {
		return resp
	}

	body := observeBody(r)
	if resp, refused := st.checkBody(body, name, "label", "exposed", "unit"); refused {
		return resp
	}

	st.mu.Lock()
	defer st.mu.Unlock()

	cur := st.items[name]
	rawKey, _ := cur["rawKey"].(string)
	valueType, _ := cur["valueType"].(string)
	m := st.record(name, rawKey, valueType, body)
	m["createdAt"] = cur["createdAt"]
	st.items[name] = m

	return observeJSON(http.StatusOK, m)
}

func (st *observeMetrics) del(r *http.Request) Response {
	name, resp, ok := st.one(r)
	if !ok {
		return resp
	}

	st.mu.Lock()
	delete(st.items, name)
	st.mu.Unlock()

	return Response{Status: http.StatusNoContent}
}

// observeFilterValues are the values GET …/filters/values?name= knows.
var observeFilterValues = map[string][]map[string]any{
	"RECORD_TYPE":    {{"value": "REQUEST", "label": "Request"}, {"value": "AUTHZ_DECISION", "label": "Authz decision"}, {"value": "GUARDRAIL_DECISION", "label": "Guardrail decision"}},
	"AUTHZ_DECISION": {{"value": "PERMIT", "label": "Permit"}, {"value": "FORBID", "label": "Forbid"}, {"value": "NOT_APPLICABLE", "label": "Not applicable"}},
	"custom.actor":   {{"value": "placeholder-user", "label": "placeholder-user"}},
}

// observeLabels are the ids POST …/filters/resolve knows, per filter.
var observeLabels = map[string]map[string]string{"API": {"api-1": "placeholder-api"}, "APPLICATION": {"app-1": "placeholder-app"}}

// filterValuesByName answers only the FIRST name parameter and ignores the
// others, as 4.14.3 does; an unknown name is an empty page.
func filterValuesByName(r *http.Request) Response {
	names := r.URL.Query()["name"]
	if len(names) == 0 {
		return observeBadRequest("observability.filter.name_required", "The name of the filter is required")
	}

	values := observeFilterValues[names[0]]

	data := make([]any, 0, len(values))
	for _, v := range values {
		data = append(data, v)
	}

	return observeJSON(http.StatusOK, map[string]any{"data": data, "pagination": map[string]any{
		"page": 1, "perPage": 10, "pageCount": min(len(data), 1), "pageItemsCount": len(data), "totalCount": len(data)}})
}

// resolveFilters maps known ids to labels and leaves unknown ids out; an
// entry carrying "values" is refused.
func resolveFilters(r *http.Request) Response {
	entries, _ := observeBody(r)["entries"].([]any)
	out := make([]any, 0, len(entries))

	for _, raw := range entries {
		e, _ := raw.(map[string]any)
		if _, bad := e["values"]; bad {
			return observeBadRequest("observability.filter.invalid_body", "Property [values] is not recognized")
		}

		name, _ := e["filterName"].(string)
		ids, _ := e["ids"].([]any)
		labels := map[string]any{}

		for _, id := range ids {
			if s, _ := id.(string); observeLabels[name][s] != "" {
				labels[s] = observeLabels[name][s]
			}
		}

		out = append(out, map[string]any{"filterName": name, "labels": labels})
	}

	return observeJSON(http.StatusOK, map[string]any{"entries": out})
}

func init() {
	register("observe-metrics", func(s *Server) {
		obs := observeGamma + "/observability"
		metrics := newObserveMetrics()

		s.Handle(http.MethodGet, obs+"/metric-definitions", metrics.list)
		s.Handle(http.MethodPost, obs+"/metric-definitions", metrics.declare)
		s.Handle(http.MethodGet, obs+"/metric-definitions/record", metrics.get)
		s.Handle(http.MethodPut, obs+"/metric-definitions/record", metrics.save)
		s.Handle(http.MethodDelete, obs+"/metric-definitions/record", metrics.del)
		s.Handle(http.MethodGet, obs+"/filters/values", filterValuesByName)
		s.Handle(http.MethodPost, obs+"/filters/resolve", resolveFilters)
	})
}
