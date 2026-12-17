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
	"testing"
)

// The observe search, detail, filter and metric
// reads agree with the raw API, field by field (O12.2 only proved they exit
// 0).

func observeRaw(t *testing.T, method, path string, body any) map[string]any {
	t.Helper()

	status, out := rawDoJSON(t, method, path, body)
	if status != http.StatusOK {
		t.Fatalf("raw %s %s: %d %s", method, path, status, technicalCode(out))
	}

	var doc map[string]any
	if json.Unmarshal(out, &doc) != nil {
		t.Fatalf("raw %s %s: not a JSON object", method, path)
	}

	return doc
}

func observeItems(doc map[string]any) []map[string]any {
	data, _ := doc["data"].([]any)
	out := make([]map[string]any, 0, len(data))

	for _, it := range data {
		if m, ok := it.(map[string]any); ok {
			out = append(out, m)
		}
	}

	return out
}

// observeField lists one field of every item, in order.
func observeField(items []map[string]any, key string) string {
	vals := make([]any, 0, len(items))
	for _, it := range items {
		vals = append(vals, it[key])
	}

	b, _ := json.Marshal(vals)

	return string(b)
}

// observeNames is the sorted JSON list of the items' names.
func observeNames(items []map[string]any) string {
	names := make([]string, 0, len(items))
	for _, it := range items {
		names = append(names, fmt.Sprint(it["name"]))
	}

	sort.Strings(names)

	b, _ := json.Marshal(names)

	return string(b)
}

// observeSameFields fails when a CLI object and a raw object differ on keys.
func observeSameFields(t *testing.T, what string, cli, raw map[string]any, keys ...string) {
	t.Helper()

	for _, k := range keys {
		if !observeJSONEqual(cli[k], raw[k]) {
			t.Fatalf("%s: %q differs from the raw API (cli %v, raw %v)", what, k, cli[k] != nil, raw[k] != nil)
		}
	}
}

// TestO12_12_ObserveReadsAgreeWithRaw: logs, log get|messages, decisions,
// decision, filter list|values|resolve and metric get against raw calls
// over the same fixed window.
func TestO12_12_ObserveReadsAgreeWithRaw(t *testing.T) {
	requireN1(t)

	from, to := observeWindow()
	obs := gammaBase + "/observability"
	window := map[string]any{"from": from, "to": to}

	logs := observeO12Logs(t, obs, from, to, window)
	observeO12LogDetail(t, obs, logs[0])
	observeO12Decisions(t, obs, from, to, window)
	observeO12Filters(t, obs, logs[0])
	observeO12MetricGet(t, obs)
}

// observeO12Logs: the first page's request ids equal the raw search's; the
// --api and --status totals equal the raw totals; two --status codes are
// exit 2 with no request (the server refuses a repeated HTTP_STATUS).
func observeO12Logs(t *testing.T, obs, from, to string, window map[string]any) []map[string]any {
	t.Helper()

	search := func(filters ...any) map[string]any {
		body := map[string]any{"timeRange": window}
		if len(filters) > 0 {
			body["filters"] = filters
		}

		return observeRaw(t, http.MethodPost, obs+"/logs/search?page=1&perPage=5", body)
	}

	var cliItems []map[string]any

	sandwich(t, func() string { return observeField(observeItems(search()), "requestId") }, func() string {
		doc, _ := observeCLI(t, "O12.12", "observe", "logs", "--from", from, "--to", to, "--per-page", "5")
		cliItems = observeItems(doc)

		return observeField(cliItems, "requestId")
	})

	if len(cliItems) == 0 {
		t.Fatal("no request logs in the window: O12.12 needs gateway traffic on the stack")
	}

	first := cliItems[0]
	api, status := fmt.Sprint(first["apiId"]), fmt.Sprint(first["status"])

	sandwich(t, func() string {
		return total(observeBytes(search(map[string]any{"name": "API", "operator": "EQ", "value": api})))
	}, func() string {
		doc, _ := observeCLI(t, "O12.12", "observe", "logs", "--api", api, "--from", from, "--to", to, "--per-page", "1")

		return cliTotal(doc)
	})

	sandwich(t, func() string {
		return total(observeBytes(search(map[string]any{"name": "HTTP_STATUS", "operator": "EQ", "value": status})))
	}, func() string {
		doc, _ := observeCLI(t, "O12.12", "observe", "logs", "--status", status, "--from", from, "--to", to, "--per-page", "1")

		return cliTotal(doc)
	})

	mark := len(requestsOf(t))
	if r := runCLI(t, "O12.12", CLIOpts{}, "gctl", "ai", "observe", "logs", "--status", "401", "--status", "200", "-o", "json"); r.Code != 2 {
		t.Fatalf("two --status codes: exit %d, want 2", r.Code)
	}

	if n := len(requestsOf(t)) - mark; n != 0 {
		t.Fatalf("two --status codes sent %d requests", n)
	}

	return cliItems
}

func observeBytes(v any) []byte {
	b, _ := json.Marshal(v)

	return b
}

// observeO12LogDetail: log get equals the raw GET on its identity fields;
// log messages has the raw total.
func observeO12LogDetail(t *testing.T, obs string, item map[string]any) {
	t.Helper()

	id, api := fmt.Sprint(item["requestId"]), fmt.Sprint(item["apiId"])
	q := "?apiId=" + url.QueryEscape(api)

	cli, _ := observeCLI(t, "O12.12", "observe", "log", "get", id, "--api", api)
	raw := observeRaw(t, http.MethodGet, obs+"/logs/"+url.PathEscape(id)+q, nil)
	observeSameFields(t, "log get", cli, raw, "requestId", "apiId", "status", "method", "timestampEpochMs", "gatewayResponseTime")

	msgs, _ := observeCLI(t, "O12.12", "observe", "log", "messages", id, "--api", api)
	if got, want := cliTotal(msgs), total(observeBytes(observeRaw(t, http.MethodGet, obs+"/logs/"+url.PathEscape(id)+"/messages"+q+"&page=1&perPage=10", nil))); got != want {
		t.Fatalf("log messages total %s, raw %s", got, want)
	}

	observeLogMessagesUnknown(t, obs, api)
}

// observeO12Decisions: --outcome and --subject totals equal the raw search;
// decision equals the raw GET on its authz fields.
func observeO12Decisions(t *testing.T, obs, from, to string, window map[string]any) {
	t.Helper()

	record := map[string]any{"name": "RECORD_TYPE", "operator": "EQ", "value": "AUTHZ_DECISION"}
	search := func(extra map[string]any) []byte {
		return observeBytes(observeRaw(t, http.MethodPost, obs+"/logs/search?page=1&perPage=1",
			map[string]any{"timeRange": window, "filters": []any{record, extra}}))
	}

	sandwich(t, func() string {
		return total(search(map[string]any{"name": "AUTHZ_DECISION", "operator": "IN", "value": []string{"FORBID", "NOT_APPLICABLE"}}))
	}, func() string {
		doc, _ := observeCLI(t, "O12.12", "observe", "decisions", "--outcome", "FORBID,NOT_APPLICABLE", "--from", from, "--to", to, "--per-page", "1")

		return cliTotal(doc)
	})

	doc, _ := observeCLI(t, "O12.12", "observe", "decisions", "--from", from, "--to", to, "--per-page", "1")

	items := observeItems(doc)
	if len(items) == 0 {
		t.Fatal("no decision records in the window: O12.12 needs GAPL decisions on the stack")
	}

	authz, _ := items[0]["authz"].(map[string]any)
	subject, event, api := fmt.Sprint(authz["subjectId"]), fmt.Sprint(authz["eventId"]), fmt.Sprint(items[0]["apiId"])

	sandwich(t, func() string {
		return total(search(map[string]any{"name": "AUTHZ_SUBJECT_ID", "operator": "IN", "value": []string{subject}}))
	}, func() string {
		d, _ := observeCLI(t, "O12.12", "observe", "decisions", "--subject", subject, "--from", from, "--to", to, "--per-page", "1")

		return cliTotal(d)
	})

	cli, _ := observeCLI(t, "O12.12", "observe", "decision", event, "--api", api)
	raw := observeRaw(t, http.MethodGet, obs+"/logs/decisions/"+url.PathEscape(event)+"?apiId="+url.QueryEscape(api), nil)
	observeSameFields(t, "decision", cli, raw, "requestId", "apiId", "timestampEpochMs")

	cliAuthz, _ := cli["authz"].(map[string]any)
	rawAuthz, _ := raw["authz"].(map[string]any)
	observeSameFields(t, "decision authz", cliAuthz, rawAuthz, "eventId", "decision", "outcome", "subjectId", "action", "resourceId", "enforced")
}

// observeO12Filters: filter list names, one filter's values, several filters'
// values (one request per name: the raw two-name GET answers the first
// name only) and resolve all equal the raw API.
func observeO12Filters(t *testing.T, obs string, logItem map[string]any) {
	t.Helper()

	list, _ := observeCLI(t, "O12.12", "observe", "filter", "list")
	// The names are compared as a set: the server's order of the filter
	// definitions differed between two reads once in a full write run
	// (review later), and the CLI
	// does not promise an order. Names are not secret.
	got, want := observeNames(observeItems(list)), observeNames(observeItems(observeRaw(t, http.MethodGet, obs+"/filters/definition", nil)))
	if got != want {
		t.Fatalf("filter list names differ from the raw definition: cli %s, raw %s", got, want)
	}

	values := func(name string) string {
		return observeField(observeItems(observeRaw(t, http.MethodGet, obs+"/filters/values?name="+url.QueryEscape(name)+"&page=1&perPage=100", nil)), "value")
	}

	one, _ := observeCLI(t, "O12.12", "observe", "filter", "values", "RECORD_TYPE")
	if got := observeField(observeItems(one), "value"); got != values("RECORD_TYPE") {
		t.Fatalf("filter values RECORD_TYPE: %s", got)
	}

	both := observeRaw(t, http.MethodGet, obs+"/filters/values?name=AUTHZ_DECISION&name=RECORD_TYPE&page=1&perPage=100", nil)
	t.Logf("control: a raw GET with two names answers %d values, the first name's only: %v",
		len(observeItems(both)), observeField(observeItems(both), "value") == values("AUTHZ_DECISION"))

	several, _ := observeCLI(t, "O12.12", "observe", "filter", "values", "--names", "AUTHZ_DECISION,RECORD_TYPE")
	per := map[string][]map[string]any{}

	for _, it := range observeItems(several) {
		f := fmt.Sprint(it["filter"])
		per[f] = append(per[f], it)
	}

	for _, name := range []string{"AUTHZ_DECISION", "RECORD_TYPE"} {
		if got := observeField(per[name], "value"); got != values(name) || len(per[name]) == 0 {
			t.Fatalf("filter values --names: %s values %s", name, got)
		}
	}

	body := map[string]any{"entries": []any{map[string]any{"filterName": "API", "ids": []any{logItem["apiId"]}}}}
	resolve := observeFile(t, body)

	cli, _ := observeCLI(t, "O12.12", "observe", "filter", "resolve", "-f", resolve)
	if raw := observeRaw(t, http.MethodPost, obs+"/filters/resolve", body); !observeJSONEqual(cli, raw) {
		t.Fatal("filter resolve differs from the raw POST")
	}

	observeResolveTable(t, obs, fmt.Sprint(logItem["apiId"]))
}

// observeO12MetricGet: metric get of a declared metric equals the raw record.
func observeO12MetricGet(t *testing.T, obs string) {
	t.Helper()

	for _, it := range observeItems(observeRaw(t, http.MethodGet, obs+"/metric-definitions", nil)) {
		if it["origin"] != "DECLARED" {
			continue
		}

		name := fmt.Sprint(it["name"])

		cli, _ := observeCLI(t, "O12.12", "observe", "metric", "get", name)
		if raw := observeRaw(t, http.MethodGet, obs+"/metric-definitions/record?name="+url.QueryEscape(name), nil); !observeJSONEqual(cli, raw) {
			t.Fatal("metric get differs from the raw record")
		}

		return
	}

	t.Log("no DECLARED metric on the stack: metric get = raw is proved by O12.7 on the run's own metric")
}
