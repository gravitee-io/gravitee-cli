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
	"strings"
	"testing"
	"time"
)

// Metric declare and update compare the stored
// state (a live probe: no label, exposed true and no unit when left out; a
// blank label and an empty unit are not stored; other JSON types are
// coerced), an unknown type prefix is refused before any call, metric list
// keeps refreshedAt, and trace filters is honest about paging and names.

// observeErrorDetails is the details object of a refusal's JSON error.
func observeErrorDetails(t *testing.T, r Result) map[string]any {
	t.Helper()

	var env struct {
		Error struct {
			Details map[string]any `json:"details"`
			Hint    string         `json:"hint"`
		} `json:"error"`
	}

	if json.Unmarshal([]byte(r.Stderr), &env) != nil {
		t.Fatalf("stderr is not one JSON error: %q", firstLine(r.Stderr))
	}

	env.Error.Details["hint"] = env.Error.Hint

	return env.Error.Details
}

// observeMetricDeclareDefaults (O12.7, on a declared {label, exposed false}
// metric): a file that leaves exposed out is exit 6 naming exposed with no
// POST (raw record unchanged: exposed false), one that spells the defaults
// (empty unit) is "exists", and a label or exposed of another JSON type is
// exit 2 with no request at all.
func observeMetricDeclareDefaults(t *testing.T, name, record, label string) {
	t.Helper()

	mark := len(requestsOf(t))

	r := observeRefusedRun(t, "O12.7", 6, []string{http.MethodPost, http.MethodPut, http.MethodDelete}, "observe", "metric", "declare", "-f",
		observeFile(t, map[string]any{"name": name, "label": label}))
	if d := observeErrorDetails(t, r); fmt.Sprint(d["differs"]) != "[exposed]" || !strings.Contains(fmt.Sprint(d["hint"]), "metric update "+name) {
		t.Fatalf("exposed left out: details %v", d)
	}

	if raw := observeRaw(t, http.MethodGet, record, nil); raw["exposed"] != false || raw["label"] != label {
		t.Fatalf("raw record changed: exposed %v, label kept %v", raw["exposed"], raw["label"] == label)
	}

	if doc, _ := observeCLI(t, "O12.7", "observe", "metric", "declare", "-f", observeFile(t, map[string]any{"name": name, "label": label, "exposed": false, "unit": ""})); doc["status"] != "exists" {
		t.Fatalf("defaults spelled out: status %v, want exists", doc["status"])
	}

	for _, bad := range []map[string]any{{"name": name, "label": 5}, {"name": name, "exposed": "false"}} {
		observeRefusedRun(t, "O12.7", 2, nil, "observe", "metric", "declare", "-f", observeFile(t, bad))
	}

	observeRefusedRun(t, "O12.7", 2, nil, "observe", "metric", "update", name, "-f", observeFile(t, map[string]any{"exposed": "false"}))

	if n := methodsSince(t, mark, http.MethodPost) + methodsSince(t, mark, http.MethodPut); n != 0 {
		t.Fatalf("refused and exists declares sent %d writes", n)
	}
}

// observeMetricClears (O12.14, on an additional metric with a label and unit
// TOKENS): a blank label clears it (1 PUT; raw: no label, unit and exposed
// kept), a null label again is unchanged; a null unit clears it (1 PUT;
// raw: no unit), an empty unit again is unchanged.
func observeMetricClears(t *testing.T, name, record string) {
	t.Helper()

	mark := len(requestsOf(t))

	for _, s := range []struct {
		patch  map[string]any
		status string
	}{
		{map[string]any{"label": ""}, "updated"},
		{map[string]any{"label": nil}, "unchanged"},
	} {
		if doc, _ := observeCLI(t, "O12.14", "observe", "metric", "update", name, "-f", observeFile(t, s.patch)); doc["status"] != s.status {
			t.Fatalf("%v: status %v, want %s", s.patch, doc["status"], s.status)
		}
	}

	if raw := observeRaw(t, http.MethodGet, record, nil); raw["label"] != nil || raw["unit"] != "TOKENS" || raw["exposed"] != true {
		t.Fatalf("raw after the label clear: label %v, unit %v, exposed %v", raw["label"] != nil, raw["unit"], raw["exposed"])
	}

	for _, s := range []struct {
		patch  map[string]any
		status string
	}{
		{map[string]any{"unit": nil}, "updated"},
		{map[string]any{"unit": ""}, "unchanged"},
	} {
		if doc, _ := observeCLI(t, "O12.14", "observe", "metric", "update", name, "-f", observeFile(t, s.patch)); doc["status"] != s.status {
			t.Fatalf("%v: status %v, want %s", s.patch, doc["status"], s.status)
		}
	}

	if raw := observeRaw(t, http.MethodGet, record, nil); raw["unit"] != nil || raw["label"] != nil || raw["exposed"] != true {
		t.Fatalf("raw after the unit clear: unit %v, label %v, exposed %v", raw["unit"], raw["label"] != nil, raw["exposed"])
	}

	if n := methodsSince(t, mark, http.MethodPut); n != 2 {
		t.Fatalf("clears and their re-runs sent %d PUTs, want 2", n)
	}
}

// observeMetricTypePrefix (O12.13): an additional metric name with an unknown
// type word is exit 2 with no request on every record leaf (raw control:
// 400 unknown_type_prefix).
func observeMetricTypePrefix(t *testing.T, obs string) {
	t.Helper()

	name := "additional-metrics.boolean_" + runPrefix() + "13"

	status, body := rawGet(t, obs+"/metric-definitions/record?name="+url.QueryEscape(name))
	if status != http.StatusBadRequest || !strings.HasSuffix(technicalCode(body), "observability.metric_definition.unknown_type_prefix") {
		t.Fatalf("control: unknown type prefix %d %s", status, technicalCode(body))
	}

	for _, args := range [][]string{
		{"get", name},
		{"update", name, "-f", observeFile(t, map[string]any{"label": "x"})},
		{"delete", name, "--dry-run"},
		{"declare", "-f", observeFile(t, map[string]any{"name": name})},
	} {
		observeRefusedRun(t, "O12.13", 2, nil, append([]string{"observe", "metric"}, args...)...)
	}
}

// observeMetricListRefreshedAt (O12.13): the JSON keeps refreshedAt, a time
// between two raw reads' refreshedAt.
func observeMetricListRefreshedAt(t *testing.T, obs string) {
	t.Helper()

	at := func(doc map[string]any) time.Time {
		v, err := time.Parse(time.RFC3339Nano, fmt.Sprint(doc["refreshedAt"]))
		if err != nil {
			t.Fatalf("refreshedAt %q does not parse", doc["refreshedAt"])
		}

		return v
	}

	before := at(observeRaw(t, http.MethodGet, obs+"/metric-definitions", nil))
	doc, _ := observeCLI(t, "O12.13", "observe", "metric", "list")
	cli := at(doc)
	after := at(observeRaw(t, http.MethodGet, obs+"/metric-definitions", nil))

	if cli.Before(before) || cli.After(after) {
		t.Fatalf("CLI refreshedAt %s is not between the raw reads (%s, %s)", cli, before, after)
	}
}

// observeTraceFiltersPaging (O12.13): the JSON definitions = raw; the table's
// VALUES column holds the raw enum values and range; the definitions ignore
// paging on the server (raw control), so paging flags without --values are
// exit 2 with no request; a value page = the raw page; a wrongly cased
// name is exit 5 with the case hint (raw control 404).
func observeTraceFiltersPaging(t *testing.T, obs string) {
	t.Helper()

	def := obs + "/traces/filters/definition"
	raw := observeRaw(t, http.MethodGet, def, nil)

	doc, _ := observeCLI(t, "O12.13", "observe", "trace", "filters")
	if !observeJSONEqual(doc["data"], raw["data"]) {
		t.Fatal("trace filters JSON differs from the raw definitions")
	}

	if paged := observeRaw(t, http.MethodGet, def+"?page=2&perPage=1", nil); !observeJSONEqual(paged["data"], raw["data"]) {
		t.Fatal("control: the raw definitions honour paging now; the CLI refusal is stale")
	}

	table := runCLI(t, "O12.13", CLIOpts{}, "gctl", "ai", "observe", "trace", "filters")
	if table.Code != 0 || !strings.Contains(table.Stdout, "VALUES") {
		t.Fatalf("table: exit %d", table.Code)
	}

	for _, it := range observeItems(raw) {
		if vals, ok := it["enumValues"].([]any); ok && len(vals) > 0 && !strings.Contains(table.Stdout, fmt.Sprint(vals[0])+",") {
			t.Fatalf("table: %v's values are missing", it["name"])
		}

		if r, ok := it["range"].(map[string]any); ok && !strings.Contains(table.Stdout, fmt.Sprintf("%v..%v", r["min"], r["max"])) {
			t.Fatalf("table: %v's range is missing", it["name"])
		}
	}

	for _, flags := range [][]string{{"--page", "2"}, {"--all"}} {
		observeRefusedRun(t, "O12.13", 2, nil, append([]string{"observe", "trace", "filters"}, flags...)...)
	}

	sandwich(t, func() string {
		return observeField(observeItems(observeRaw(t, http.MethodGet, obs+"/traces/filters/HTTP_METHOD/values?page=2&perPage=2", nil)), "value")
	}, func() string {
		doc, _ := observeCLI(t, "O12.13", "observe", "trace", "filters", "--values", "HTTP_METHOD", "--page", "2", "--per-page", "2")

		return observeField(observeItems(doc), "value")
	})

	if status, _ := rawGet(t, obs+"/traces/filters/http_method/values?page=1&perPage=10"); status != http.StatusNotFound {
		t.Fatalf("control: lower-case filter %d, want 404", status)
	}

	r := observeRefusedRun(t, "O12.13", 5, []string{http.MethodPost}, "observe", "trace", "filters", "--values", "http_method")
	if !strings.Contains(r.Stderr, "case-sensitive") {
		t.Fatal("lower-case filter: no case hint")
	}
}
