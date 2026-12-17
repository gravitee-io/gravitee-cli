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
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// live tests (O12.*). Reads run in every mode; the N1 searches need
// nonpersist or write mode; writes need write mode and touch only this
// run's dr-e2e-<runid8>- objects.

// observeCLI runs gctl ai … -o json, requires exit 0 and scans the output for
// secrets.
func observeCLI(t *testing.T, id string, args ...string) (map[string]any, Result) {
	t.Helper()

	r := runCLI(t, id, CLIOpts{}, "gctl", append(append([]string{"ai"}, args...), "-o", "json")...)
	if r.Code != 0 {
		t.Fatalf("%v: exit %d, stderr first line %q", args, r.Code, firstLine(r.Stderr))
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	var doc map[string]any
	if err := json.Unmarshal([]byte(r.Stdout), &doc); err != nil {
		t.Fatalf("%v: stdout is not one JSON object", args)
	}

	return doc, r
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")

	return line
}

// requireN1 skips the read-only POST searches unless the fence allows them
// (nonpersist or write mode; the owner's N1 decision).
func requireN1(t *testing.T) {
	t.Helper()
	requireLive(t)

	if proxy.mode != modeNonpersist && proxy.mode != modeWrite {
		t.Skip("N1 searches need E2E_MODE=nonpersist (E2E_ALLOW_NONPERSIST=1) or write mode")
	}
}

// total reads pagination.totalCount, or the length of data or of a bare
// array.
func total(body []byte) string {
	var arr []any
	if json.Unmarshal(body, &arr) == nil {
		return fmt.Sprint(len(arr))
	}

	var doc struct {
		Data       []any `json:"data"`
		Pagination struct {
			TotalCount *int `json:"totalCount"`
		} `json:"pagination"`
	}

	if json.Unmarshal(body, &doc) != nil {
		return "unparsable"
	}

	if doc.Pagination.TotalCount != nil {
		return fmt.Sprint(*doc.Pagination.TotalCount)
	}

	return fmt.Sprint(len(doc.Data))
}

func cliTotal(doc map[string]any) string {
	if p, ok := doc["pagination"].(map[string]any); ok {
		return fmt.Sprint(p["totalCount"])
	}

	return "missing"
}

// sandwichCount compares the raw total of a GET with the CLI's.
func sandwichCount(t *testing.T, rawPath string, args ...string) {
	t.Helper()

	sandwich(t, func() string {
		status, body := rawGet(t, rawPath)
		if status != http.StatusOK {
			t.Fatalf("raw GET: %d", status)
		}

		return total(body)
	}, func() string {
		doc, _ := observeCLI(t, "O12.1", args...)

		return cliTotal(doc)
	})
}

// TestO12_1_ReadOnlySandwich: the observe, approval and esm reads agree
// with raw GETs (sandwich rule) and print no secret.
func TestO12_1_ReadOnlySandwich(t *testing.T) {
	requireLive(t)

	obs := gammaBase + "/observability"
	aim := gammaBase + "/modules/aim"
	esm := gammaBase + "/modules/esm/kafka-explorer"

	sandwichCount(t, obs+"/filters/definition", "observe", "filter", "list")
	sandwichCount(t, obs+"/traces/filters/definition", "observe", "trace", "filters")
	sandwichCount(t, obs+"/dashboards?page=1&perPage=10", "observe", "dashboard", "list")
	sandwichCount(t, obs+"/metric-definitions", "observe", "metric", "list")
	sandwichCount(t, aim+"/approvals?page=1&perPage=10", "approval", "list")
	sandwichCount(t, aim+"/approval-rules?page=1&perPage=10", "approval", "rule", "list")
	sandwichCount(t, aim+"/approval-rules/_catalog-tools?page=1&perPage=10", "approval", "rule", "info", "--catalog-tools")
	sandwichCount(t, aim+"/approval-rules/_saved-notifications?page=1&perPage=10", "approval", "rule", "info", "--saved-notifications")
	sandwichCount(t, aim+"/approval-notifications?page=1&perPage=10", "approval", "notification", "list")
	sandwichCount(t, esm+"/connections?page=1&perPage=10", "esm", "connection", "list")

	for _, c := range []struct {
		raw  string
		args []string
	}{
		{obs + "/capabilities", []string{"observe", "capabilities"}},
		{obs + "/analytics/definition?apiType=LLM", []string{"observe", "analytics", "definition", "--api-type", "LLM"}},
		{aim + "/approval-rules/_capabilities", []string{"approval", "rule", "info", "--capabilities"}},
		{aim + "/approval-notifications/_capabilities", []string{"approval", "notification", "capabilities"}},
	} {
		sandwich(t, func() string {
			_, body := rawGet(t, c.raw)

			return keySet(body)
		}, func() string {
			_, r := observeCLI(t, "O12.1", c.args...)

			return keySet([]byte(r.Stdout))
		})
	}

	observeSchemaMatchesRaw(t)

	sandwichCount(t, obs+"/filters/AUTHZ_DECISION/values?page=1&perPage=10", "observe", "filter", "values", "AUTHZ_DECISION")
	sandwichCount(t, obs+"/filters/values?name=API&page=1&perPage=10", "observe", "filter", "values", "--names", "API")

	// metric get of the first listed definition.
	_, mbody := rawGet(t, obs+"/metric-definitions")

	var metrics struct {
		Data []struct {
			Name   string `json:"name"`
			Origin string `json:"origin"`
		} `json:"data"`
	}

	if json.Unmarshal(mbody, &metrics) == nil {
		for _, m := range metrics.Data {
			// A discovered metric has no record (GET …/record → 404):
			// only a declared one can be read back.
			if m.Origin == "DECLARED" {
				doc, _ := observeCLI(t, "O12.1", "observe", "metric", "get", m.Name)
				if doc["name"] != m.Name {
					t.Fatalf("metric get: name matches %v", doc["name"] == m.Name)
				}

				break
			}
		}
	}

	// approval export (not in gctl-ro): a 0600 file whose row count matches a raw export.
	out := filepath.Join(t.TempDir(), "approvals.json")
	sandwich(t, func() string {
		_, b := rawGet(t, aim+"/approvals/_export?format=json")

		return total(b)
	}, func() string {
		doc, _ := observeCLI(t, "O12.1", "approval", "export", "-f", out, "--force")

		return fmt.Sprint(doc["rows"])
	})

	if r := runCLI(t, "O12.1", CLIOpts{}, "gctl-ro", "ai", "approval", "export", "-f", out); r.Code != 2 {
		t.Fatalf("gctl-ro approval export: exit %d, want 2 (not in the read-only tree)", r.Code)
	}

	observeExportChecks(t, aim)

	// approval get of an existing approval, when there is one.
	_, body := rawGet(t, aim+"/approvals?page=1&perPage=1")

	var page struct {
		Data []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"data"`
	}

	if json.Unmarshal(body, &page) == nil && len(page.Data) == 1 {
		id := page.Data[0].ID
		sandwich(t, func() string {
			_, b := rawGet(t, aim+"/approvals/"+url.PathEscape(id))
			var a struct{ Status string }
			_ = json.Unmarshal(b, &a)

			return a.Status
		}, func() string {
			doc, _ := observeCLI(t, "O12.1", "approval", "get", id)

			return fmt.Sprint(doc["status"])
		})
	}
}

// keySet is the sorted top-level key set of a JSON object.
func keySet(body []byte) string {
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return "unparsable"
	}

	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	return strings.Join(keys, ",")
}

// observeWindow is a fixed past window that ends 10 minutes ago.
func observeWindow() (from, to string) {
	end := time.Now().UTC().Add(-10 * time.Minute).Truncate(time.Minute)

	return end.Add(-30 * 24 * time.Hour).Format(time.RFC3339), end.Format(time.RFC3339)
}

// TestO12_2_SearchesOnAnExistingAPI: logs, decisions, traces, analytics and
// tokens over a fixed past window; log and decision details of
// returned ids carry no secret.
func TestO12_2_SearchesOnAnExistingAPI(t *testing.T) {
	requireN1(t)

	from, to := observeWindow()
	obs := gammaBase + "/observability"
	window := map[string]any{"from": from, "to": to}

	rawPost := func(path string, body map[string]any) []byte {
		status, out := rawDoJSON(t, http.MethodPost, path, body)
		if status != http.StatusOK {
			t.Fatalf("raw POST %s: %d %s", path, status, technicalCode(out))
		}

		return out
	}

	// logs: count sandwich, then a log detail of a returned request id.
	sandwich(t, func() string {
		return total(rawPost(obs+"/logs/search?page=1&perPage=5", map[string]any{"timeRange": window}))
	}, func() string {
		doc, _ := observeCLI(t, "O12.2", "observe", "logs", "--from", from, "--to", to, "--per-page", "5")

		return cliTotal(doc)
	})

	doc, _ := observeCLI(t, "O12.2", "observe", "logs", "--from", from, "--to", to, "--per-page", "50")
	items, _ := doc["data"].([]any)

	var traced map[string]any

	for i, it := range items {
		m, _ := it.(map[string]any)
		if i == 0 {
			observeCLI(t, "O12.2", "observe", "log", "get", fmt.Sprint(m["requestId"]), "--api", fmt.Sprint(m["apiId"]))
			observeCLI(t, "O12.2", "observe", "log", "messages", fmt.Sprint(m["requestId"]), "--api", fmt.Sprint(m["apiId"]))

			resolve := observeFile(t, map[string]any{"entries": []any{map[string]any{"filterName": "API", "ids": []any{m["apiId"]}}}})
			if resolved, _ := observeCLI(t, "O12.2", "observe", "filter", "resolve", "-f", resolve); resolved["entries"] == nil {
				t.Fatal("filter resolve: no entries")
			}
		}

		if traced == nil && m["traceId"] != nil {
			traced = m
		}
	}

	// decisions: count sandwich and one decision detail.
	decisionBody := map[string]any{"timeRange": window, "filters": []any{map[string]any{"name": "RECORD_TYPE", "operator": "EQ", "value": "AUTHZ_DECISION"}}}
	sandwich(t, func() string {
		return total(rawPost(obs+"/logs/search?page=1&perPage=5", decisionBody))
	}, func() string {
		d, _ := observeCLI(t, "O12.2", "observe", "decisions", "--from", from, "--to", to, "--per-page", "5")

		return cliTotal(d)
	})

	doc, _ = observeCLI(t, "O12.2", "observe", "decisions", "--from", from, "--to", to, "--per-page", "1")
	if items, _ = doc["data"].([]any); len(items) == 1 {
		m, _ := items[0].(map[string]any)
		authz, _ := m["authz"].(map[string]any)
		observeCLI(t, "O12.2", "observe", "decision", fmt.Sprint(authz["eventId"]), "--api", fmt.Sprint(m["apiId"]))
	}

	// traces of an API that has them.
	if traced != nil {
		api := fmt.Sprint(traced["apiId"])
		doc, _ = observeCLI(t, "O12.2", "observe", "trace", "search", "--api", api, "--from", from, "--to", to, "--per-page", "1")

		if items, _ = doc["data"].([]any); len(items) == 1 {
			m, _ := items[0].(map[string]any)
			observeCLI(t, "O12.2", "observe", "trace", "get", fmt.Sprint(m["traceId"]), "--api", api)
		}
	}

	// analytics measures sandwich.
	measures := map[string]any{"timeRange": window, "metrics": []any{map[string]any{"name": "HTTP_REQUESTS", "measures": []any{"COUNT"}}}}
	sandwich(t, func() string {
		return measureValue(rawPost(obs+"/analytics/measures", measures))
	}, func() string {
		_, r := observeCLI(t, "O12.2", "observe", "analytics", "query", "--type", "measures", "--metric", "HTTP_REQUESTS:COUNT", "--from", from, "--to", to)

		return measureValue([]byte(r.Stdout))
	})

	observeCLI(t, "O12.2", "observe", "analytics", "query", "--type", "facets", "--metric", "HTTP_REQUESTS", "--by", "API", "--from", from, "--to", to)

	observeAnalyticsTables(t, from, to, window, rawPost)
	observeTokens(t, from, to, window, rawPost)
}

func measureValue(body []byte) string {
	var doc struct {
		Metrics []struct {
			Measures []struct {
				Value any `json:"value"`
			} `json:"measures"`
		} `json:"metrics"`
	}

	if json.Unmarshal(body, &doc) != nil || len(doc.Metrics) == 0 || len(doc.Metrics[0].Measures) == 0 {
		return "none"
	}

	return fmt.Sprint(doc.Metrics[0].Measures[0].Value)
}

// observeTokens: observe tokens agrees with a raw v2 measures query over the
// same LLM proxies.
func observeTokens(t *testing.T, from, to string, window map[string]any, rawPost func(string, map[string]any) []byte) {
	t.Helper()

	_, body := rawGet(t, v2Base+"/apis?perPage=100")

	var apis struct {
		Data []struct {
			ID   string `json:"id"`
			Type string `json:"type"`
		} `json:"data"`
	}

	_ = json.Unmarshal(body, &apis)

	var llm []string

	for _, a := range apis.Data {
		if a.Type == "LLM_PROXY" {
			llm = append(llm, a.ID)
		}
	}

	if len(llm) == 0 {
		t.Log("no LLM proxy on the stack: tokens not cross-checked")

		return
	}

	raw := map[string]any{"timeRange": window, "metrics": []any{map[string]any{"name": "LLM_PROMPT_TOTAL_TOKEN", "measures": []any{"SUM"}}},
		"filters": []any{map[string]any{"name": "API", "operator": "IN", "value": llm}}}
	args := []string{"observe", "tokens", "--api", strings.Join(llm, ","), "--from", from, "--to", to, "--by", "model"}

	sandwich(t, func() string {
		return measureValue(rawPost(v2Base+"/analytics/measures", raw))
	}, func() string {
		doc, _ := observeCLI(t, "O12.2", args...)
		totals, _ := json.Marshal(doc["totals"])

		var metrics []struct {
			Name     string `json:"name"`
			Measures []struct {
				Value any `json:"value"`
			} `json:"measures"`
		}

		_ = json.Unmarshal(totals, &metrics)

		for _, m := range metrics {
			if m.Name == "LLM_PROMPT_TOTAL_TOKEN" && len(m.Measures) > 0 {
				return fmt.Sprint(m.Measures[0].Value)
			}
		}

		return "none"
	})
}

// observeFile writes a body file for a CLI -f flag.
func observeFile(t *testing.T, v any) string {
	t.Helper()

	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}

	p := filepath.Join(t.TempDir(), "body.json")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

// observeToken returns the confirm token of a --dry-run plan and its tier.
func observeToken(t *testing.T, id string, args ...string) (token, tier string) {
	t.Helper()

	doc, _ := observeCLI(t, id, append(args, "--dry-run")...)
	token, _ = doc["confirmToken"].(string)
	tier, _ = doc["tier"].(string)

	if !strings.HasPrefix(token, "gct1.") {
		t.Fatalf("%v: no confirm token in the plan", args)
	}

	return token, tier
}

// methodsSince counts this test's forwarded requests of a method after mark.
func methodsSince(t *testing.T, mark int, method string) int {
	t.Helper()

	n := 0

	for i, rec := range requestsOf(t) {
		if i >= mark && rec.Method == method && !rec.Blocked {
			n++
		}
	}

	return n
}

// TestO12_3_DashboardRoundTrip: create → read back → a second create finds
// it ("exists", no POST), another title on the id is exit 6 → delete needs
// its token → gone.
func TestO12_3_DashboardRoundTrip(t *testing.T) {
	requireWrite(t)

	id := runPrefix() + "1"
	// The filter has no "editable": the server stores editable false, and
	// the second create below must still be "exists".
	file := observeFile(t, map[string]any{"id": id, "title": id, "description": "gctl ai e2e; deleted by its run", "widgets": []any{},
		"filters": []any{map[string]any{"name": "API", "operator": "IN", "value": []any{}}}})
	obsPath := gammaBase + "/observability/dashboards/" + url.PathEscape(id)

	t.Cleanup(func() {
		if status, _ := rawGet(t, obsPath); status == http.StatusOK {
			code, _ := rawDoJSON(t, http.MethodDelete, obsPath, nil)
			t.Logf("cleanup delete: %d", code)
		}
	})

	doc, _ := observeCLI(t, "O12.3", "observe", "dashboard", "create", "-f", file, "--module", "aim")
	if doc["status"] != "created" || doc["id"] != id || doc["title"] != id {
		t.Fatalf("create result: status %v, id matches %v", doc["status"], doc["id"] == id)
	}

	got, _ := observeCLI(t, "O12.3", "observe", "dashboard", "get", id)
	if got["title"] != id || got["module"] != "aim" {
		t.Fatalf("read back: title matches %v, module %v", got["title"] == id, got["module"])
	}

	observeDashboardGetMatchesRaw(t, got, obsPath)
	observeDashboardListed(t, id)
	observeDashboardListedUnfiltered(t, id)

	// A second create of the same file finds the dashboard: "exists", no
	// POST (the server would answer a second POST with a 500).
	mark := len(requestsOf(t))
	if doc, _ = observeCLI(t, "O12.3", "observe", "dashboard", "create", "-f", file); doc["status"] != "exists" {
		t.Fatalf("second create: status %v, want exists", doc["status"])
	}

	if n := methodsSince(t, mark, http.MethodPost); n != 0 {
		t.Fatalf("second create sent %d POSTs, want 0", n)
	}

	// The same id with another title is a conflict (exit 6), no POST.
	other := observeFile(t, map[string]any{"id": id, "title": id + "-other", "widgets": []any{}})

	mark = len(requestsOf(t))
	if r := runCLI(t, "O12.3", CLIOpts{}, "gctl", "ai", "observe", "dashboard", "create", "-f", other, "-o", "json"); r.Code != 6 {
		t.Fatalf("create of a taken id with another title: exit %d, want 6", r.Code)
	}

	if n := methodsSince(t, mark, http.MethodPost); n != 0 {
		t.Fatalf("conflicting create sent %d POSTs", n)
	}

	observeDashboardEveryField(t, id, obsPath)
	observeDashboardUpdate(t, id, obsPath)

	mark = len(requestsOf(t))
	if r := runCLI(t, "O12.3", CLIOpts{}, "gctl", "ai", "observe", "dashboard", "delete", id, "-o", "json"); r.Code != 2 {
		t.Fatalf("delete without a token: exit %d, want 2", r.Code)
	}

	if n := methodsSince(t, mark, http.MethodDelete); n != 0 {
		t.Fatalf("delete without a token sent %d DELETEs", n)
	}

	token, tier := observeToken(t, "O12.3", "observe", "dashboard", "delete", id)
	if tier != "dangerous" {
		t.Fatalf("delete tier %q", tier)
	}

	if doc, _ = observeCLI(t, "O12.3", "observe", "dashboard", "delete", id, "--confirm", token); doc["status"] != "deleted" {
		t.Fatalf("delete result %v", doc["status"])
	}

	if status, _ := rawGet(t, obsPath); status != http.StatusNotFound {
		t.Fatalf("after delete: %d, want 404", status)
	}

	observeDeleteAgain(t, "O12.3", "observe", "dashboard", "delete", id)
	observeDashboardDerivedID(t)

	assertNoFenceBlocks(t)
}

// observeDashboardUpdate: update (If-Match) → raw read-back → the same patch
// again is "unchanged" with 0 PUT → an unknown key and a module change exit
// 2 with 0 PUT → a concurrent change between the leaf's GET and its PUT is
// not simulated live (unit: TestDashboardUpdateConflictsAndRefusals, 412 →
// exit 6).
func observeDashboardUpdate(t *testing.T, id, obsPath string) {
	t.Helper()

	_, before := rawGet(t, obsPath)

	var was struct {
		Version int `json:"version"`
	}

	_ = json.Unmarshal(before, &was)

	patch := observeFile(t, map[string]any{"description": "gctl ai e2e; updated by its run", "timeRange": map[string]any{"type": "relative", "period": "1h"}})

	token, tier := observeToken(t, "O12.3", "observe", "dashboard", "update", id, "-f", patch)
	if tier != "write" {
		t.Fatalf("update tier %q", tier)
	}

	mark := len(requestsOf(t))
	if doc, _ := observeCLI(t, "O12.3", "observe", "dashboard", "update", id, "-f", patch, "--confirm", token); doc["status"] != "updated" {
		t.Fatalf("update result %v", doc["status"])
	}

	if n := methodsSince(t, mark, http.MethodPut); n != 1 {
		t.Fatalf("update sent %d PUTs, want 1", n)
	}

	status, after := rawGet(t, obsPath)

	var got struct {
		Title       string         `json:"title"`
		Module      string         `json:"module"`
		Description string         `json:"description"`
		Version     int            `json:"version"`
		TimeRange   map[string]any `json:"timeRange"`
	}

	if status != http.StatusOK || json.Unmarshal(after, &got) != nil {
		t.Fatalf("raw read-back: %d", status)
	}

	if got.Title != id || got.Module != "aim" || got.Description != "gctl ai e2e; updated by its run" || got.TimeRange["period"] != "1h" || got.Version != was.Version+1 {
		t.Fatalf("raw read-back: title kept %v, module %q, description set %v, period %v, version %d after %d",
			got.Title == id, got.Module, got.Description == "gctl ai e2e; updated by its run", got.TimeRange["period"], got.Version, was.Version)
	}

	mark = len(requestsOf(t))
	if doc, _ := observeCLI(t, "O12.3", "observe", "dashboard", "update", id, "-f", patch); doc["status"] != "unchanged" {
		t.Fatalf("second update: status %v, want unchanged", doc["status"])
	}

	for _, bad := range []map[string]any{{"titel": "x"}, {"module": "edge"}} {
		if r := runCLI(t, "O12.3", CLIOpts{}, "gctl", "ai", "observe", "dashboard", "update", id, "-f", observeFile(t, bad), "-o", "json"); r.Code != 2 {
			t.Fatalf("update %v: exit %d, want 2", bad, r.Code)
		}
	}

	if n := methodsSince(t, mark, http.MethodPut); n != 0 {
		t.Fatalf("no-op and refused updates sent %d PUTs", n)
	}
}

// TestO12_7_MetricDefinitionRoundTrip: declare a run-named custom metric →
// read back → a second declare of the same file is "exists" with 0 POST,
// another label exit 6 with 0 POST, a field the server refuses exit 2 with
// 0 requests → update the label (1 PUT) → the same update again 0 PUT →
// hide it: the label survives (the server's PUT is a full replace) → delete
// needs its token → gone (raw GET 404). Live since the owned-write fence
// rule; before, unit-only.
func TestO12_7_MetricDefinitionRoundTrip(t *testing.T) {
	requireWrite(t)

	name := "custom." + runPrefix() + "7"
	record := gammaBase + "/observability/metric-definitions/record?name=" + url.QueryEscape(name)

	t.Cleanup(func() {
		if status, _ := rawGet(t, record); status == http.StatusOK {
			code, _ := rawDoJSON(t, http.MethodDelete, record, nil)
			t.Logf("cleanup delete: %d", code)
		}
	})

	file := observeFile(t, map[string]any{"name": name, "label": "gctl ai e2e", "exposed": false})

	doc, _ := observeCLI(t, "O12.7", "observe", "metric", "declare", "-f", file)
	if doc["status"] != "declared" || doc["id"] != name || doc["exposed"] != false {
		t.Fatalf("declare: status %v, id matches %v, exposed %v", doc["status"], doc["id"] == name, doc["exposed"])
	}

	got, _ := observeCLI(t, "O12.7", "observe", "metric", "get", name)
	if got["label"] != "gctl ai e2e" || got["valueType"] != "KEYWORD" {
		t.Fatalf("get: label set %v, valueType %v", got["label"] == "gctl ai e2e", got["valueType"])
	}

	if raw := observeRaw(t, http.MethodGet, record, nil); !observeJSONEqual(got, raw) {
		t.Fatal("metric get differs from the raw record")
	}

	observeMetricListed(t, name)

	mark := len(requestsOf(t))
	if doc, _ = observeCLI(t, "O12.7", "observe", "metric", "declare", "-f", file); doc["status"] != "exists" {
		t.Fatalf("second declare: status %v, want exists", doc["status"])
	}

	other := observeFile(t, map[string]any{"name": name, "label": "another"})
	if r := runCLI(t, "O12.7", CLIOpts{}, "gctl", "ai", "observe", "metric", "declare", "-f", other, "-o", "json"); r.Code != 6 {
		t.Fatalf("declare with another label: exit %d, want 6", r.Code)
	}

	refused := observeFile(t, map[string]any{"name": name, "valueType": "LONG"})
	if r := runCLI(t, "O12.7", CLIOpts{}, "gctl", "ai", "observe", "metric", "declare", "-f", refused, "-o", "json"); r.Code != 2 {
		t.Fatalf("declare with valueType: exit %d, want 2", r.Code)
	}

	if n := methodsSince(t, mark, http.MethodPost); n != 0 {
		t.Fatalf("idempotent and refused declares sent %d POSTs", n)
	}

	observeMetricDeclareDefaults(t, name, record, "gctl ai e2e")
	observeMetricUpdates(t, name)
	observeMetricDelete(t, name, record)
	observeDeleteAgain(t, "O12.7", "observe", "metric", "delete", name)
	assertNoFenceBlocks(t)
}

// observeMetricListed: metric list holds the run's metric exactly once, as
// DECLARED.
func observeMetricListed(t *testing.T, name string) {
	t.Helper()

	doc, _ := observeCLI(t, "O12.7", "observe", "metric", "list")

	n := 0

	for _, it := range observeItems(doc) {
		if it["name"] == name {
			n++

			if it["origin"] != "DECLARED" {
				t.Fatalf("metric list: origin %v, want DECLARED", it["origin"])
			}
		}
	}

	if n != 1 {
		t.Fatalf("metric list holds the run metric %d times", n)
	}
}

// observeMetricUpdates: relabel (1 PUT, exposed kept) → again 0 PUT → expose:
// the label is kept.
func observeMetricUpdates(t *testing.T, name string) {
	t.Helper()

	relabel := observeFile(t, map[string]any{"label": "gctl ai e2e, relabelled"})

	mark := len(requestsOf(t))
	if doc, _ := observeCLI(t, "O12.7", "observe", "metric", "update", name, "-f", relabel); doc["status"] != "updated" || doc["exposed"] != false {
		t.Fatalf("update: status %v, exposed %v (a PUT without exposed would reset it to true)", doc["status"], doc["exposed"])
	}

	if doc, _ := observeCLI(t, "O12.7", "observe", "metric", "update", name, "-f", relabel); doc["status"] != "unchanged" {
		t.Fatalf("second update: status %v", doc["status"])
	}

	if n := methodsSince(t, mark, http.MethodPut); n != 1 {
		t.Fatalf("updates sent %d PUTs, want 1", n)
	}

	if doc, _ := observeCLI(t, "O12.7", "observe", "metric", "update", name, "-f", observeFile(t, map[string]any{"exposed": true})); doc["label"] != "gctl ai e2e, relabelled" || doc["exposed"] != true {
		t.Fatalf("expose: the label was not kept (%v) or exposed %v", doc["label"] == "gctl ai e2e, relabelled", doc["exposed"])
	}
}

// observeMetricDelete: refused without its token (0 DELETE) → deleted → 404.
func observeMetricDelete(t *testing.T, name, record string) {
	t.Helper()

	mark := len(requestsOf(t))
	if r := runCLI(t, "O12.7", CLIOpts{}, "gctl", "ai", "observe", "metric", "delete", name, "-o", "json"); r.Code != 2 {
		t.Fatalf("delete without a token: exit %d, want 2", r.Code)
	}

	if n := methodsSince(t, mark, http.MethodDelete); n != 0 {
		t.Fatalf("delete without a token sent %d DELETEs", n)
	}

	token, tier := observeToken(t, "O12.7", "observe", "metric", "delete", name)
	if tier != "dangerous" {
		t.Fatalf("delete tier %q", tier)
	}

	if doc, _ := observeCLI(t, "O12.7", "observe", "metric", "delete", name, "--confirm", token); doc["status"] != "deleted" {
		t.Fatalf("delete result %v", doc["status"])
	}

	if status, _ := rawGet(t, record); status != http.StatusNotFound {
		t.Fatalf("after delete: %d, want 404", status)
	}
}

func assertNoFenceBlocks(t *testing.T) {
	t.Helper()

	for _, rec := range requestsOf(t) {
		if rec.Blocked {
			t.Fatalf("the fence blocked %s %s", rec.Method, rec.Path)
		}
	}
}
