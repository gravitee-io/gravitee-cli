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

//go:build e2e_gamma

package aie2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"
)

// wp12 completion r1s6: trace search|get|filters, tokens and metric list
// agree with the raw API (O12.1/O12.2 only proved counts and exit 0), and
// metric update is proved live on an additional metric with a unit.

// wp12Refused runs a leaf that must exit with code before sending more
// than allowed requests of the given methods (nil: no request at all).
func wp12RefusedRun(t *testing.T, id string, code int, methods []string, args ...string) Result {
	t.Helper()

	mark := len(requestsOf(t))

	r := runCLI(t, id, CLIOpts{}, "gctl", append(append([]string{"ai"}, args...), "-o", "json")...)
	if r.Code != code {
		t.Fatalf("%v: exit %d, want %d (stderr first line %q)", args, r.Code, code, firstLine(r.Stderr))
	}

	// A refusal prints its JSON error envelope on stderr and nothing on stdout.
	if r.Stdout == "" {
		assertNoSecrets(t, r.Stderr, "")
	} else {
		assertNoSecrets(t, r.Stdout, r.Stderr)
	}

	for i, rec := range requestsOf(t) {
		if i < mark || rec.Blocked {
			continue
		}

		if methods == nil || containsString(methods, rec.Method) {
			t.Fatalf("%v: sent %s %s", args, rec.Method, rec.Path)
		}
	}

	return r
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}

	return false
}

// TestO12_13_TracesTokensAndMetricListAgreeWithRaw: the GET reads in every
// mode, the searches with N1 (nonpersist or write) over a fixed window.
func TestO12_13_TracesTokensAndMetricListAgreeWithRaw(t *testing.T) {
	requireLive(t)

	obs := gammaBase + "/observability"

	wp12O13TraceFilters(t, obs)
	wp12TraceFiltersPaging(t, obs)
	wp12O13MetricList(t, obs)
	wp12MetricListRefreshedAt(t, obs)
	wp12MetricTypePrefix(t, obs)
	wp12O13TokensRefusals(t)

	if proxy.mode != modeNonpersist && proxy.mode != modeWrite {
		t.Log("N1 searches skipped: E2E_MODE=nonpersist or write runs them")

		return
	}

	from, to := wp12Window()
	window := map[string]any{"from": from, "to": to}

	wp12O13Traces(t, obs, from, to, window)
	wp12O13Tokens(t, from, to, window)
}

// wp12O13TraceFilters: definitions and enum values = raw; a number filter's
// values are the server's 400 (exit 7, technical code kept, hint added); an
// unknown filter is exit 5.
func wp12O13TraceFilters(t *testing.T, obs string) {
	t.Helper()

	sandwich(t, func() string {
		items := wp12Items(wp12Raw(t, http.MethodGet, obs+"/traces/filters/definition", nil))

		return wp12Field(items, "name") + wp12Field(items, "type") + wp12Field(items, "operators")
	}, func() string {
		doc, _ := wp12CLI(t, "O12.13", "observe", "trace", "filters")
		items := wp12Items(doc)

		return wp12Field(items, "name") + wp12Field(items, "type") + wp12Field(items, "operators")
	})

	sandwich(t, func() string {
		return wp12Field(wp12Items(wp12Raw(t, http.MethodGet, obs+"/traces/filters/HTTP_METHOD/values?page=1&perPage=10", nil)), "value")
	}, func() string {
		doc, _ := wp12CLI(t, "O12.13", "observe", "trace", "filters", "--values", "HTTP_METHOD")

		return wp12Field(wp12Items(doc), "value")
	})

	status, body := rawGet(t, obs+"/traces/filters/HTTP_STATUS_CODE/values?page=1&perPage=10")
	if status != http.StatusBadRequest || !strings.HasSuffix(technicalCode(body), "tracing.filter.value_listing_not_supported") {
		t.Fatalf("control: number filter values %d %s", status, technicalCode(body))
	}

	r := wp12RefusedRun(t, "O12.13", 7, []string{http.MethodPost, http.MethodPut, http.MethodDelete}, "observe", "trace", "filters", "--values", "HTTP_STATUS_CODE")
	if !strings.Contains(r.Stderr, "tracing.filter.value_listing_not_supported") || !strings.Contains(r.Stderr, "only enum trace filters") {
		t.Fatal("number filter values: the technical code or the hint is missing")
	}

	if status, _ = rawGet(t, obs+"/traces/filters/"+runPrefix()+"NOPE/values?page=1&perPage=10"); status != http.StatusNotFound {
		t.Fatalf("control: unknown filter %d", status)
	}

	wp12RefusedRun(t, "O12.13", 5, []string{http.MethodPost}, "observe", "trace", "filters", "--values", runPrefix()+"NOPE")
}

// wp12O13MetricList: names in order and truncated = raw; --origin DECLARED
// and a two-origin filter = the raw origin query; an unknown origin is exit 2
// with no request (raw control: 400).
func wp12O13MetricList(t *testing.T, obs string) {
	t.Helper()

	list := func(q string) map[string]any { return wp12Raw(t, http.MethodGet, obs+"/metric-definitions"+q, nil) }

	sandwich(t, func() string {
		doc := list("")

		return wp12Field(wp12Items(doc), "name") + fmt.Sprint(doc["truncated"])
	}, func() string {
		doc, _ := wp12CLI(t, "O12.13", "observe", "metric", "list")

		return wp12Field(wp12Items(doc), "name") + fmt.Sprint(doc["truncated"])
	})

	for q, args := range map[string][]string{
		"?origin=DECLARED":                   {"--origin", "DECLARED"},
		"?origin=DECLARED&origin=DISCOVERED": {"--origin", "declared,DISCOVERED"},
	} {
		sandwich(t, func() string { return wp12Field(wp12Items(list(q)), "name") }, func() string {
			doc, _ := wp12CLI(t, "O12.13", append([]string{"observe", "metric", "list"}, args...)...)
			for _, it := range wp12Items(doc) {
				if it["origin"] != "DECLARED" && it["origin"] != "DISCOVERED" {
					t.Fatalf("--origin %v listed origin %v", args, it["origin"])
				}
			}

			return wp12Field(wp12Items(doc), "name")
		})
	}

	if status, _ := rawGet(t, obs+"/metric-definitions?origin=BOGUS"); status != http.StatusBadRequest {
		t.Fatalf("control: unknown origin %d", status)
	}

	wp12RefusedRun(t, "O12.13", 2, nil, "observe", "metric", "list", "--origin", "BOGUS")
}

// wp12V2APIs lists the environment's v2 APIs by type.
func wp12V2APIs(t *testing.T) map[string][]string {
	t.Helper()

	doc := wp12Raw(t, http.MethodGet, v2Base+"/apis?perPage=100", nil)
	out := map[string][]string{}

	for _, it := range wp12Items(doc) {
		typ := fmt.Sprint(it["type"])
		out[typ] = append(out[typ], fmt.Sprint(it["id"]))
	}

	return out
}

// wp12O13TokensRefusals: an unknown API id is exit 5 and a non-LLM API exit
// 2, each after one GET of the API and before any analytics POST.
func wp12O13TokensRefusals(t *testing.T) {
	t.Helper()

	// A UUID no API has: zeros and this run's id (the raw GET below proves it).
	absent := "00000000-0000-4000-8000-0000" + runID[:8]
	if status, _ := rawGet(t, v2Base+"/apis/"+absent); status != http.StatusNotFound {
		t.Fatalf("control: unknown API %d", status)
	}

	wp12RefusedRun(t, "O12.13", 5, []string{http.MethodPost}, "observe", "tokens", "--api", absent)

	apis := wp12V2APIs(t)
	if len(apis["MCP_PROXY"]) == 0 {
		t.Log("no MCP proxy on the stack: the non-LLM refusal is not checked live")

		return
	}

	r := wp12RefusedRun(t, "O12.13", 2, []string{http.MethodPost}, "observe", "tokens", "--api", apis["MCP_PROXY"][0])
	if !strings.Contains(r.Stderr, "MCP_PROXY") {
		t.Fatal("non-LLM API: the refusal does not name the type")
	}
}

// wp12TracedAPI returns the API with the most traced request logs in the
// window (traces are scoped to one API).
func wp12TracedAPI(t *testing.T, obs string, window map[string]any) string {
	t.Helper()

	doc := wp12Raw(t, http.MethodPost, obs+"/logs/search?page=1&perPage=100", map[string]any{"timeRange": window})
	count := map[string]int{}

	for _, it := range wp12Items(doc) {
		if it["traceId"] != nil {
			count[fmt.Sprint(it["apiId"])]++
		}
	}

	best := ""
	for api, n := range count {
		if best == "" || n > count[best] || (n == count[best] && api < best) {
			best = api
		}
	}

	if best == "" {
		t.Fatal("no traced request logs in the window: O12.13 needs traced gateway traffic on the stack (N1)")
	}

	return best
}

// wp12O13Traces: the first page = raw; filter totals = raw; IN, GTE and a
// repeated name are exit 2 with no request (controls: raw 400 and the
// server keeping the last repeated condition); the cap warning appears
// exactly when the raw total is the cap; trace get = raw on its summary
// keys and span ids; an unknown trace or another API's trace is exit 5.
func wp12O13Traces(t *testing.T, obs, from, to string, window map[string]any) {
	t.Helper()

	api := wp12TracedAPI(t, obs, window)
	search := func(perPage int, filters ...any) map[string]any {
		body := map[string]any{"apiId": api, "timeRange": window}
		if len(filters) > 0 {
			body["filters"] = filters
		}

		return wp12Raw(t, http.MethodPost, fmt.Sprintf("%s/traces/search?page=1&perPage=%d", obs, perPage), body)
	}
	cli := []string{"observe", "trace", "search", "--api", api, "--from", from, "--to", to}

	var first map[string]any

	sandwich(t, func() string { return wp12Field(wp12Items(search(5)), "traceId") }, func() string {
		doc, _ := wp12CLI(t, "O12.13", append(cli, "--per-page", "5")...)
		first = wp12Items(doc)[0]

		return wp12Field(wp12Items(doc), "traceId")
	})

	for _, f := range []struct{ name, value, flag string }{
		{"HTTP_METHOD", "GET", "HTTP_METHOD=GET"},
		{"HTTP_STATUS_CODE", "200", "HTTP_STATUS_CODE=200"},
	} {
		sandwich(t, func() string {
			return total(wp12Bytes(search(1, map[string]any{"name": f.name, "operator": "EQ", "value": f.value})))
		}, func() string {
			doc, _ := wp12CLI(t, "O12.13", append(cli, "--per-page", "1", "--filter", f.flag)...)

			return cliTotal(doc)
		})
	}

	wp12O13TraceRefusals(t, api, cli, search)
	wp12O13TraceCap(t, obs, api, from, to)
	wp12O13TraceGet(t, obs, api, fmt.Sprint(first["traceId"]))
}

func wp12O13TraceRefusals(t *testing.T, api string, cli []string, search func(int, ...any) map[string]any) {
	t.Helper()

	status, body := rawDoJSON(t, http.MethodPost, gammaBase+"/observability/traces/search?page=1&perPage=1",
		map[string]any{"apiId": api, "filters": []any{map[string]any{"name": "HTTP_METHOD", "operator": "IN", "value": []string{"GET", "POST"}}}})
	if status != http.StatusBadRequest || !strings.HasSuffix(technicalCode(body), "tracing.filter.unsupported_operator") {
		t.Fatalf("control: IN %d %s", status, technicalCode(body))
	}

	get := map[string]any{"name": "HTTP_METHOD", "operator": "EQ", "value": "GET"}
	post := map[string]any{"name": "HTTP_METHOD", "operator": "EQ", "value": "POST"}
	t.Logf("control: HTTP_METHOD=POST then GET total %s, GET alone %s, POST alone %s (the server keeps the last condition)",
		total(wp12Bytes(search(1, post, get))), total(wp12Bytes(search(1, get))), total(wp12Bytes(search(1, post))))

	for _, filters := range [][]string{{"HTTP_METHOD=GET,POST"}, {"HTTP_STATUS_CODE>=400"}, {"HTTP_METHOD=POST", "HTTP_METHOD=GET"}} {
		args := append([]string{}, cli...)
		for _, f := range filters {
			args = append(args, "--filter", f)
		}

		wp12RefusedRun(t, "O12.13", 2, nil, args...)
	}
}

// wp12O13TraceCap: the warning appears when the raw total is the server's
// cap of 200 and never below it, over the whole window and the last 5 days
// of it.
func wp12O13TraceCap(t *testing.T, obs, api, from, to string) {
	t.Helper()

	end, err := time.Parse(time.RFC3339, to)
	if err != nil {
		t.Fatal(err)
	}

	for _, start := range []string{from, end.Add(-5 * 24 * time.Hour).Format(time.RFC3339)} {
		body := map[string]any{"apiId": api, "timeRange": map[string]any{"from": start, "to": to}}
		rawTotal := total(wp12Bytes(wp12Raw(t, http.MethodPost, obs+"/traces/search?page=1&perPage=1", body)))

		_, r := wp12CLI(t, "O12.13", "observe", "trace", "search", "--api", api, "--from", start, "--to", to, "--per-page", "1")

		warned := strings.Contains(r.Stderr, "the server finds at most 200 traces")
		if warned != (rawTotal == "200") {
			t.Fatalf("from %s: raw total %s, cap warning %v", start, rawTotal, warned)
		}

		t.Logf("trace search from %s: total %s, cap warning %v", start, rawTotal, warned)
	}
}

func wp12O13TraceGet(t *testing.T, obs, api, traceID string) {
	t.Helper()

	raw := wp12Raw(t, http.MethodGet, obs+"/traces/"+url.PathEscape(traceID)+"?apiId="+url.QueryEscape(api), nil)
	doc, _ := wp12CLI(t, "O12.13", "observe", "trace", "get", traceID, "--api", api)

	wp12SameFields(t, "trace get", doc, raw, "traceId", "spanCount", "status", "durationNanos", "rootOperationName", "rootServiceName", "startTimeEpochMs")

	spanIDs := func(d map[string]any) string {
		spans, _ := d["spans"].([]any)
		ids := make([]string, 0, len(spans))

		for _, s := range spans {
			m, _ := s.(map[string]any)
			ids = append(ids, fmt.Sprint(m["spanId"], "/", m["operationName"]))
		}

		return strings.Join(ids, ",")
	}

	if spanIDs(doc) != spanIDs(raw) || spanIDs(doc) == "" {
		t.Fatal("trace get: the spans differ from the raw trace")
	}

	unknown := strings.Repeat("0", 32)
	if status, _ := rawGet(t, obs+"/traces/"+unknown+"?apiId="+url.QueryEscape(api)); status != http.StatusNotFound {
		t.Fatalf("control: unknown trace %d", status)
	}

	wp12RefusedRun(t, "O12.13", 5, []string{http.MethodPost}, "observe", "trace", "get", unknown, "--api", api)
}

// wp12TokenValues maps metric (and bucket key) to the SUM value.
func wp12TokenValues(metrics any) string {
	b, _ := json.Marshal(metrics)

	var ms []struct {
		Name     string `json:"name"`
		Measures []struct {
			Value any `json:"value"`
		} `json:"measures"`
		Buckets []struct {
			Key      string `json:"key"`
			Measures []struct {
				Value any `json:"value"`
			} `json:"measures"`
		} `json:"buckets"`
	}

	_ = json.Unmarshal(b, &ms)

	var out []string

	for _, m := range ms {
		for _, v := range m.Measures {
			out = append(out, fmt.Sprint(m.Name, "=", v.Value))
		}

		for _, bk := range m.Buckets {
			for _, v := range bk.Measures {
				out = append(out, fmt.Sprint(m.Name, "/", bk.Key, "=", v.Value))
			}
		}
	}

	sort.Strings(out)

	return strings.Join(out, ";")
}

// wp12O13Tokens: every token metric total, the --by model and --by provider
// breakdowns and a single-API report = raw v2 analytics; a non-LLM API's
// raw total is 0 (why the CLI refuses it).
func wp12O13Tokens(t *testing.T, from, to string, window map[string]any) {
	t.Helper()

	apis := wp12V2APIs(t)

	llm := apis["LLM_PROXY"]
	if len(llm) == 0 {
		t.Log("no LLM proxy on the stack: tokens not cross-checked")

		return
	}

	metrics := make([]any, 0, 4)
	for _, m := range []string{"LLM_PROMPT_TOKEN_SENT", "LLM_PROMPT_TOKEN_RECEIVED", "LLM_PROMPT_TOTAL_TOKEN", "LLM_PROMPT_TOKEN_TOTAL_COST"} {
		metrics = append(metrics, map[string]any{"name": m, "measures": []string{"SUM"}})
	}

	raw := func(kind string, ids []string, by ...string) string {
		filter := map[string]any{"name": "API", "operator": "IN", "value": ids}
		if len(ids) == 1 {
			filter = map[string]any{"name": "API", "operator": "EQ", "value": ids[0]}
		}

		body := map[string]any{"timeRange": window, "metrics": metrics, "filters": []any{filter}}
		if len(by) > 0 {
			body["by"] = by
		}

		return wp12TokenValues(wp12Raw(t, http.MethodPost, v2Base+"/analytics/"+kind, body)["metrics"])
	}

	cli := func(ids []string, by string) map[string]any {
		args := []string{"observe", "tokens", "--from", from, "--to", to}
		for _, id := range ids {
			args = append(args, "--api", id)
		}

		if by != "" {
			args = append(args, "--by", by)
		}

		doc, _ := wp12CLI(t, "O12.13", args...)

		return doc
	}

	sandwich(t, func() string { return raw("measures", llm) }, func() string { return wp12TokenValues(cli(llm, "")["totals"]) })
	sandwich(t, func() string { return raw("facets", llm, "LLM_PROXY_MODEL") }, func() string { return wp12TokenValues(cli(llm, "model")["breakdown"]) })
	sandwich(t, func() string { return raw("facets", llm, "LLM_PROXY_PROVIDER") }, func() string {
		return wp12TokenValues(cli(llm, "provider")["breakdown"])
	})
	sandwich(t, func() string { return raw("measures", llm[:1]) }, func() string { return wp12TokenValues(cli(llm[:1], "")["totals"]) })

	t.Logf("tokens over %d LLM proxies: %s", len(llm), raw("measures", llm))

	if len(apis["MCP_PROXY"]) > 0 {
		t.Logf("control: a non-LLM API's raw token totals are %s (the CLI refuses it with exit 2)", raw("measures", apis["MCP_PROXY"][:1]))
	}
}

// TestO12_14_MetricUpdateOnAnAdditionalMetric: declare a run-named
// additional metric with a unit → update the unit (1 PUT; raw record: unit
// changed, label and exposed kept) → the same update again 0 PUT → update
// the label and exposed (raw: unit kept) → refusals before any call
// (built-in name, a unit on a custom metric) → a discovered name is exit 5
// with no PUT → delete with its token → raw 404.
func TestO12_14_MetricUpdateOnAnAdditionalMetric(t *testing.T) {
	requireWrite(t)

	name := "additional-metrics.long_" + runPrefix() + "14"
	obs := gammaBase + "/observability"
	record := obs + "/metric-definitions/record?name=" + url.QueryEscape(name)

	t.Cleanup(func() {
		if status, _ := rawGet(t, record); status == http.StatusOK {
			code, _ := rawDoJSON(t, http.MethodDelete, record, nil)
			t.Logf("cleanup delete: %d", code)
		}
	})

	file := wp12File(t, map[string]any{"name": name, "label": "gctl ai e2e", "unit": "COUNT", "exposed": false})
	if doc, _ := wp12CLI(t, "O12.14", "observe", "metric", "declare", "-f", file); doc["status"] != "declared" || doc["unit"] != "COUNT" {
		t.Fatalf("declare: status %v, unit %v", doc["status"], doc["unit"])
	}

	unit := wp12File(t, map[string]any{"unit": "TOKENS"})
	if _, tier := wp12Token(t, "O12.14", "observe", "metric", "update", name, "-f", unit); tier != "write" {
		t.Fatalf("update plan tier %q, want write", tier)
	}

	mark := len(requestsOf(t))

	doc, _ := wp12CLI(t, "O12.14", "observe", "metric", "update", name, "-f", unit)
	if doc["status"] != "updated" {
		t.Fatalf("update: status %v", doc["status"])
	}

	got := wp12Raw(t, http.MethodGet, record, nil)
	if got["unit"] != "TOKENS" || got["label"] != "gctl ai e2e" || got["exposed"] != false || !wp12JSONEqual(doc["unit"], got["unit"]) {
		t.Fatalf("raw after the unit update: unit %v, label kept %v, exposed %v", got["unit"], got["label"] == "gctl ai e2e", got["exposed"])
	}

	if doc, _ = wp12CLI(t, "O12.14", "observe", "metric", "update", name, "-f", unit); doc["status"] != "unchanged" {
		t.Fatalf("second update: status %v", doc["status"])
	}

	if n := methodsSince(t, mark, http.MethodPut); n != 1 {
		t.Fatalf("update and its re-run sent %d PUTs, want 1", n)
	}

	wp12CLI(t, "O12.14", "observe", "metric", "update", name, "-f", wp12File(t, map[string]any{"label": "gctl ai e2e, relabelled", "exposed": true}))

	if got = wp12Raw(t, http.MethodGet, record, nil); got["unit"] != "TOKENS" || got["label"] != "gctl ai e2e, relabelled" || got["exposed"] != true {
		t.Fatalf("raw after the label update: unit %v, label set %v, exposed %v", got["unit"], got["label"] == "gctl ai e2e, relabelled", got["exposed"])
	}

	wp12O14Refusals(t, obs)
	wp12MetricClears(t, name, record)

	token, tier := wp12Token(t, "O12.14", "observe", "metric", "delete", name)
	if tier != "dangerous" {
		t.Fatalf("delete tier %q", tier)
	}

	if doc, _ = wp12CLI(t, "O12.14", "observe", "metric", "delete", name, "--confirm", token); doc["status"] != "deleted" {
		t.Fatalf("delete: status %v", doc["status"])
	}

	if status, _ := rawGet(t, record); status != http.StatusNotFound {
		t.Fatalf("after delete: %d, want 404", status)
	}

	assertNoFenceBlocks(t)
}

// wp12O14Refusals: a built-in name and a unit on a custom metric are exit 2
// with no request (raw controls: 400); a discovered metric has no record
// (raw 404): update is exit 5 with the declare hint and no PUT.
func wp12O14Refusals(t *testing.T, obs string) {
	t.Helper()

	if status, body := rawGet(t, obs+"/metric-definitions/record?name=HTTP_REQUESTS"); status != http.StatusBadRequest ||
		!strings.HasSuffix(technicalCode(body), "observability.metric_definition.invalid_name") {
		t.Fatalf("control: built-in record %d %s", status, technicalCode(body))
	}

	label := wp12File(t, map[string]any{"label": "x"})
	wp12RefusedRun(t, "O12.14", 2, nil, "observe", "metric", "update", "HTTP_REQUESTS", "-f", label)
	wp12RefusedRun(t, "O12.14", 2, nil, "observe", "metric", "update", "custom."+runPrefix()+"14", "-f", wp12File(t, map[string]any{"unit": "COUNT"}))

	discovered := wp12Items(wp12Raw(t, http.MethodGet, obs+"/metric-definitions?origin=DISCOVERED", nil))
	if len(discovered) == 0 {
		t.Log("no discovered metric on the stack: the not-declared update is not checked live")

		return
	}

	name := fmt.Sprint(discovered[0]["name"])
	if status, _ := rawGet(t, obs+"/metric-definitions/record?name="+url.QueryEscape(name)); status != http.StatusNotFound {
		t.Fatalf("control: discovered record %d, want 404", status)
	}

	r := wp12RefusedRun(t, "O12.14", 5, []string{http.MethodPut, http.MethodPost, http.MethodDelete}, "observe", "metric", "update", name, "-f", label)
	if !strings.Contains(r.Stderr, "observe metric declare") {
		t.Fatal("discovered metric update: no declare hint")
	}
}
