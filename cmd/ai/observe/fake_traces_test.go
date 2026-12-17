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

package observe_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/observe/leaf"
	"gravitee.io/gctl/cmd/ai/observe/leaf/leaftest"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// fakeRun runs `gctl ai observe …` against the fake and counts the
// requests it sent.
func fakeRun(t *testing.T, fake *gammafake.Server, c client.GraviteeClient, args ...string) (leaftest.Result, int) {
	t.Helper()

	before := len(fake.Requests())
	r := leaftest.Run(t, c, "", false, append([]string{"observe"}, args...)...)

	return r, len(fake.Requests()) - before
}

// TestTraceLeavesAgainstTheFake: trace search, get and filters over HTTP
// with the 4.14.3 trace rules.
func TestTraceLeavesAgainstTheFake(t *testing.T) {
	fake, c := fakeClient(t)

	r, _ := fakeRun(t, fake, c, "trace", "search", "--api", gammafake.ObserveTraceAPI, "--since", "1h", "-o", "json")
	if doc := leaftest.JSON(t, r); r.Err != nil || leaf.Dig(doc, "pagination.totalCount") != float64(3) || strings.Contains(r.Stderr, "Warning") {
		t.Fatalf("search: %v %v %q", r.Err, doc["pagination"], r.Stderr)
	}

	r, _ = fakeRun(t, fake, c, "trace", "search", "--api", gammafake.ObserveTraceAPI, "--filter", "HTTP_METHOD=GET", "--filter", "HTTP_STATUS_CODE=200", "-o", "json")
	if doc := leaftest.JSON(t, r); r.Err != nil || leaf.Dig(doc, "pagination.totalCount") != float64(1) {
		t.Fatalf("search with two filters: %v %v", r.Err, doc["pagination"])
	}

	// The server would answer 400 (IN, GTE, LTE) or silently keep the last
	// condition (a repeated name): refused before any request.
	for _, filters := range [][]string{
		{"HTTP_METHOD=GET,POST"}, {"HTTP_STATUS_CODE>=400"}, {"HTTP_STATUS_CODE<=499"},
		{"HTTP_METHOD=GET", "HTTP_METHOD=POST"}, {"bad name=x"},
	} {
		args := []string{"trace", "search", "--api", gammafake.ObserveTraceAPI}
		for _, f := range filters {
			args = append(args, "--filter", f)
		}

		if refused, n := fakeRun(t, fake, c, args...); refused.Code() != 2 || n != 0 {
			t.Errorf("%v: exit %d, %d requests, want 2 and 0", filters, refused.Code(), n)
		}
	}

	// At the server's cap the total may hide more traces: one warning line,
	// the JSON keeps the server's pagination.
	r, _ = fakeRun(t, fake, c, "trace", "search", "--api", gammafake.ObserveBusyTraceAPI, "--per-page", "5", "-o", "json")
	if doc := leaftest.JSON(t, r); r.Err != nil || leaf.Dig(doc, "pagination.totalCount") != float64(200) ||
		strings.Count(r.Stderr, "Warning: the server finds at most 200 traces") != 1 {
		t.Fatalf("capped search: %v %v %q", r.Err, doc["pagination"], r.Stderr)
	}

	if r, _ = fakeRun(t, fake, c, "trace", "search", "--api", gammafake.ObserveTraceAPI); r.Err != nil || !strings.HasPrefix(r.Stdout, "TRACE ID") {
		t.Fatalf("table: %v %q", r.Err, r.Stdout)
	}

	r, _ = fakeRun(t, fake, c, "trace", "get", "trace-2", "--api", gammafake.ObserveTraceAPI, "-o", "json")
	if doc := leaftest.JSON(t, r); r.Err != nil || doc["traceId"] != "trace-2" || doc["status"] != "error" || len(spans(doc)) != 2 {
		t.Fatalf("get: %v %v", r.Err, doc)
	}

	if r, _ = fakeRun(t, fake, c, "trace", "get", "trace-2", "--api", gammafake.ObserveBusyTraceAPI); r.Code() != 5 {
		t.Fatalf("get of another API's trace: exit %d, want 5", r.Code())
	}

	traceFiltersAgainstTheFake(t, fake, c)
}

func spans(doc map[string]any) []any {
	out, _ := doc["spans"].([]any)

	return out
}

func traceFiltersAgainstTheFake(t *testing.T, fake *gammafake.Server, c client.GraviteeClient) {
	t.Helper()

	r, _ := fakeRun(t, fake, c, "trace", "filters", "-o", "json")
	if doc := leaftest.JSON(t, r); r.Err != nil || leaf.Dig(doc, "pagination.totalCount") != float64(3) {
		t.Fatalf("filters: %v %v", r.Err, doc)
	}

	r, _ = fakeRun(t, fake, c, "trace", "filters", "--values", "HTTP_METHOD", "-o", "json")
	if doc := leaftest.JSON(t, r); r.Err != nil || leaf.Dig(doc, "pagination.totalCount") != float64(7) {
		t.Fatalf("values: %v %v", r.Err, doc)
	}

	r, _ = fakeRun(t, fake, c, "trace", "filters", "--values", "HTTP_STATUS_CODE", "-o", "json")
	if r.Code() != 7 || !strings.Contains(r.Stderr, "only enum trace filters list their values") ||
		!strings.Contains(r.Stderr, "tracing.filter.value_listing_not_supported") {
		t.Fatalf("values of a number filter: exit %d %s", r.Code(), r.Stderr)
	}

	if r, _ = fakeRun(t, fake, c, "trace", "filters", "--values", "NOPE"); r.Code() != 5 {
		t.Fatalf("values of an unknown filter: exit %d", r.Code())
	}
}

// TestTokensAgainstTheFake: each --api is read first; an LLM proxy's totals
// and breakdown come from the v2 analytics; an unknown id is exit 5 and a
// non-LLM API exit 2, both before any analytics query (the analytics would
// answer 0 tokens).
func TestTokensAgainstTheFake(t *testing.T) {
	fake, c := fakeClient(t)

	r, _ := fakeRun(t, fake, c, "tokens", "--api", gammafake.ObserveLLMAPI, "--since", "7d", "--by", "model", "-o", "json")
	if r.Err != nil {
		t.Fatalf("%v %s", r.Err, r.Stderr)
	}

	var report struct {
		Totals []struct {
			Name     string `json:"name"`
			Unit     string `json:"unit"`
			Measures []struct {
				Value float64 `json:"value"`
			} `json:"measures"`
		} `json:"totals"`
		Breakdown []struct {
			Buckets []struct {
				Key string `json:"key"`
			} `json:"buckets"`
		} `json:"breakdown"`
		By string `json:"by"`
	}

	if err := json.Unmarshal([]byte(r.Stdout), &report); err != nil || len(report.Totals) != 4 || report.By != "model" {
		t.Fatalf("report: %v %s", err, r.Stdout)
	}

	for _, m := range report.Totals {
		if m.Name == "LLM_PROMPT_TOTAL_TOKEN" && (m.Unit != "TOKENS" || m.Measures[0].Value != 897) {
			t.Fatalf("total tokens: %+v", m)
		}
	}

	if len(report.Breakdown) != 4 || report.Breakdown[0].Buckets[0].Key != "placeholder-model" {
		t.Fatalf("breakdown: %+v", report.Breakdown)
	}

	for api, code := range map[string]int{gammafake.ObserveAbsentAPI: 5, gammafake.ObserveTraceAPI: 2} {
		before := len(fake.MutatingRequests())
		if r, _ = fakeRun(t, fake, c, "tokens", "--api", gammafake.ObserveLLMAPI, "--api", api); r.Code() != code || len(fake.MutatingRequests()) != before {
			t.Errorf("--api %s: exit %d, want %d, analytics queries %d", api, r.Code(), code, len(fake.MutatingRequests())-before)
		}
	}

	if r, _ = fakeRun(t, fake, c, "tokens", "--api", gammafake.ObserveLLMAPI); r.Err != nil || !strings.Contains(r.Stdout, "LLM_PROMPT_TOTAL_TOKEN") {
		t.Fatalf("table: %v %q", r.Err, r.Stdout)
	}
}

// TestMetricListAgainstTheFake: --origin sends one origin value per origin
// (case folded, deduplicated) and keeps those origins; an unknown origin
// is exit 2 before any request.
func TestMetricListAgainstTheFake(t *testing.T) {
	fake, c := fakeClient(t)

	origins := func(doc map[string]any) map[string]int {
		out := map[string]int{}

		data, _ := doc["data"].([]any)
		for _, it := range data {
			o, _ := it.(map[string]any)["origin"].(string)
			out[o]++
		}

		return out
	}

	r, _ := fakeRun(t, fake, c, "metric", "list", "-o", "json")
	if got := origins(leaftest.JSON(t, r)); r.Err != nil || got["BUILT_IN"] != 1 || got["DECLARED"] != 1 || got["DISCOVERED"] != 1 {
		t.Fatalf("list: %v %v", r.Err, got)
	}

	r, _ = fakeRun(t, fake, c, "metric", "list", "--origin", "declared,DISCOVERED", "--origin", "DECLARED", "-o", "json")
	if got := origins(leaftest.JSON(t, r)); r.Err != nil || len(got) != 2 || got["DECLARED"] != 1 || got["DISCOVERED"] != 1 {
		t.Fatalf("--origin: %v %v", r.Err, got)
	}

	reqs := fake.Requests()
	if last := reqs[len(reqs)-1]; last.Query != "origin=DECLARED&origin=DISCOVERED" {
		t.Fatalf("query = %q", last.Query)
	}

	if r, n := fakeRun(t, fake, c, "metric", "list", "--origin", "BOGUS"); r.Code() != 2 || n != 0 {
		t.Fatalf("--origin BOGUS: exit %d, %d requests", r.Code(), n)
	}
}

// TestMetricListKeepsTheServerTruncation: the list is one document; when
// the server says it is truncated, so does the envelope (with the one
// stderr warning of a truncated list).
func TestMetricListKeepsTheServerTruncation(t *testing.T) {
	s := leaftest.New(leaftest.R("GET", "metric-definitions", `{"data":[`+metric+`],"refreshedAt":"2026-01-01T00:00:00Z","truncated":true}`))

	r := leaftest.Run(t, s, "", false, "observe", "metric", "list", "-o", "json")
	if doc := leaftest.JSON(t, r); r.Err != nil || doc["truncated"] != true || !strings.Contains(r.Stderr, "truncated") {
		t.Fatalf("truncated: %v %v %q", r.Err, doc["truncated"], r.Stderr)
	}

	s = leaftest.New(leaftest.R("GET", "metric-definitions", `{"data":[`+metric+`],"truncated":false}`))
	if r = leaftest.Run(t, s, "", false, "observe", "metric", "list", "-o", "json"); leaftest.JSON(t, r)["truncated"] != false || r.Stderr != "" {
		t.Fatalf("not truncated: %v %q", r.Stdout, r.Stderr)
	}
}

// TestMetricUpdateAgainstTheFake: the W leaf's refusals before any call
// (built-in name, a unit on a custom metric, an unknown key), a discovered
// or absent name is exit 5 with the declare hint and no PUT, the plan is
// write for every writable field (no escalation), and a protected context
// needs the plan's token.
func TestMetricUpdateAgainstTheFake(t *testing.T) {
	fake, c := fakeClient(t)

	for _, args := range [][]string{
		{"HTTP_REQUESTS", "-f", writeFile(t, `{"label":"x"}`)},
		{"custom.actor", "-f", writeFile(t, `{"unit":"COUNT"}`)},
		{"custom.actor", "-f", writeFile(t, `{"labels":"x"}`)},
	} {
		if r, n := fakeRun(t, fake, c, append([]string{"metric", "update"}, args...)...); r.Code() != 2 || n != 0 {
			t.Errorf("%v: exit %d, %d requests, want 2 and 0", args, r.Code(), n)
		}
	}

	for _, name := range []string{"additional-metrics.keyword_placeholder-discovered", "custom.absent"} {
		r, _ := fakeRun(t, fake, c, "metric", "update", name, "-f", writeFile(t, `{"label":"x"}`))
		if r.Code() != 5 || !strings.Contains(r.Stderr, "observe metric declare") || len(fake.MutatingRequests()) != 0 {
			t.Errorf("%s: exit %d, mutating %v, stderr %q", name, r.Code(), fake.MutatingRequests(), r.Stderr)
		}
	}

	name := "additional-metrics.long_placeholder"
	if r, _ := fakeRun(t, fake, c, "metric", "declare", "-f", writeFile(t, `{"name":"`+name+`","label":"l1","unit":"COUNT"}`)); r.Err != nil {
		t.Fatal(r.Err)
	}

	for _, patch := range []string{`{"label":"l2"}`, `{"exposed":false}`, `{"unit":"TOKENS"}`} {
		if _, plan := leaftest.Token(t, c, "", "observe", "metric", "update", name, "-f", writeFile(t, patch)); plan["tier"] != "write" {
			t.Errorf("%s: plan tier %v, want write", patch, plan["tier"])
		}
	}

	metricUpdateOnAProtectedContext(t, fake, c, name)
}

func metricUpdateOnAProtectedContext(t *testing.T, fake *gammafake.Server, c client.GraviteeClient, name string) {
	t.Helper()

	patch := writeFile(t, `{"unit":"TOKENS","label":"l2"}`)
	puts := func() int {
		n := 0

		for _, r := range fake.MutatingRequests() {
			if r.Method == http.MethodPut {
				n++
			}
		}

		return n
	}

	for _, extra := range [][]string{{}, {"--yes"}} {
		if r := leaftest.Run(t, c, "", true, append([]string{"observe", "metric", "update", name, "-f", patch}, extra...)...); r.Code() != 2 || puts() != 0 {
			t.Fatalf("protected %v: exit %d, PUTs %d", extra, r.Code(), puts())
		}
	}

	dry := leaftest.Run(t, c, "", true, "observe", "metric", "update", name, "-f", patch, "--dry-run", "-o", "json")
	tok, _ := leaftest.JSON(t, dry)["confirmToken"].(string)

	r := leaftest.Run(t, c, "", true, "observe", "metric", "update", name, "-f", patch, "--confirm", tok, "-o", "json")
	if got := leaftest.JSON(t, r); r.Err != nil || got["status"] != "updated" || got["unit"] != "TOKENS" || got["label"] != "l2" || puts() != 1 {
		t.Fatalf("confirmed: %v %v, PUTs %d", r.Err, got, puts())
	}

	// The same patch again: unchanged, no PUT (also on a protected context).
	r = leaftest.Run(t, c, "", true, "observe", "metric", "update", name, "-f", patch, "-o", "json")
	if got := leaftest.JSON(t, r); r.Err != nil || got["status"] != "unchanged" || puts() != 1 {
		t.Fatalf("re-run: %v %v, PUTs %d", r.Err, got, puts())
	}
}
