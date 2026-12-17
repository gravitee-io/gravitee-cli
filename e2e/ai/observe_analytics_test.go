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
	"net/http"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/redact"
)

// observeAnalyticsTables (R2-D3): the analytics definition table has
// one row per metric and per dimension of the raw definition; a facets
// table has one row per raw leaf bucket with a BUCKET column; a P50 on the
// gateway timings is the server's 400 (exit 7) and the hint names the
// measures it supports, read with one definition GET (no other request).
func observeAnalyticsTables(t *testing.T, from, to string, window map[string]any, rawPost func(string, map[string]any) []byte) {
	t.Helper()

	obs := gammaBase + "/observability"

	_, raw := rawGet(t, obs+"/analytics/definition?apiType=HTTP_PROXY")

	var def struct {
		Families []struct {
			Metrics []json.RawMessage `json:"metrics"`
		} `json:"families"`
		Dimensions []json.RawMessage `json:"dimensions"`
	}

	if err := json.Unmarshal(raw, &def); err != nil {
		t.Fatalf("raw definition: %v", err)
	}

	want := len(def.Dimensions)
	for _, f := range def.Families {
		want += len(f.Metrics)
	}

	r := runCLI(t, "O12.2", CLIOpts{}, "gctl", "ai", "observe", "analytics", "definition", "--api-type", "HTTP_PROXY", "-o", "table")
	observeCleanText(t, r)
	if rows := tableRows(r.Stdout); r.Code != 0 || rows != want || !strings.HasPrefix(r.Stdout, "TYPE") {
		t.Fatalf("definition table: exit %d, %d rows, want %d", r.Code, rows, want)
	}

	facets := map[string]any{"timeRange": window, "by": []any{"HTTP_STATUS_CODE_GROUP"},
		"metrics": []any{map[string]any{"name": "HTTP_REQUESTS", "measures": []any{"COUNT"}}}}
	leaves := leafBuckets(rawPost(obs+"/analytics/facets", facets))

	r = runCLI(t, "O12.2", CLIOpts{}, "gctl", "ai", "observe", "analytics", "query", "--type", "facets", "--metric", "HTTP_REQUESTS:COUNT",
		"--by", "HTTP_STATUS_CODE_GROUP", "--from", from, "--to", to, "-o", "table")
	observeCleanText(t, r)
	if rows := tableRows(r.Stdout); r.Code != 0 || rows != max(leaves, 1) || !strings.Contains(firstLine(r.Stdout), "BUCKET") {
		t.Fatalf("facets table: exit %d, %d rows, raw leaf buckets %d", r.Code, rows, leaves)
	}

	mark := len(requestsOf(t))
	r = runCLI(t, "O12.2", CLIOpts{}, "gctl", "ai", "observe", "analytics", "query", "--metric", "HTTP_GATEWAY_LATENCY:P50,AVG",
		"--metric", "HTTP_ENDPOINT_RESPONSE_TIME:AVG", "--from", from, "--to", to, "-o", "json")
	observeCleanText(t, r)

	if r.Code != 7 || !strings.Contains(r.Stderr, "HTTP_GATEWAY_LATENCY supports AVG, MIN, MAX, P90, P95, P99 (not P50)") ||
		strings.Contains(r.Stderr, "HTTP_ENDPOINT_RESPONSE_TIME supports") {
		t.Fatalf("P50: exit %d, stderr %q", r.Code, r.Stderr)
	}

	if posts, gets := methodsSince(t, mark, http.MethodPost), methodsSince(t, mark, http.MethodGet); posts != 1 || gets != 1 {
		t.Fatalf("P50 hint: %d POST and %d GET, want 1 query and 1 definition read", posts, gets)
	}

	// R2-D3: the documented split example runs (measures exist for both).
	r = runCLI(t, "O12.2", CLIOpts{}, "gctl", "ai", "observe", "analytics", "query", "--type", "measures", "--from", from, "--to", to,
		"--metric", "HTTP_GATEWAY_LATENCY:AVG,P90,P99,MAX", "--metric", "HTTP_ENDPOINT_RESPONSE_TIME:AVG,P90,P99,MAX", "-o", "json")
	if r.Code != 0 || strings.Count(r.Stdout, `"name": "P99"`)+strings.Count(r.Stdout, `"name":"P99"`) != 2 {
		t.Fatalf("latency split example: exit %d", r.Code)
	}
}

// observeCleanText is the secret scan of a run whose stdout is not one JSON
// document (a table, or nothing on a refusal): neither stream may hold the
// live token or match a secret value pattern.
func observeCleanText(t *testing.T, r Result) {
	t.Helper()

	for name, s := range map[string]string{"stdout": r.Stdout, "stderr": r.Stderr} {
		if (liveToken != "" && strings.Contains(s, liveToken)) || redact.String(s) != s {
			t.Errorf("%s matches a secret rule (length %d)", name, len(s))
		}
	}
}

// tableRows counts the rows of a table on stdout (lines after the header).
func tableRows(stdout string) int {
	lines := strings.Split(strings.TrimSpace(stdout), "\n")

	return len(lines) - 1
}

// leafBuckets counts the leaf buckets of a raw facets answer.
func leafBuckets(body []byte) int {
	var doc struct {
		Metrics []struct {
			Buckets []any `json:"buckets"`
		} `json:"metrics"`
	}

	_ = json.Unmarshal(body, &doc)

	var count func([]any) int
	count = func(buckets []any) int {
		n := 0

		for _, x := range buckets {
			b, _ := x.(map[string]any)
			if inner, ok := b["buckets"].([]any); ok {
				n += count(inner)
			} else {
				n++
			}
		}

		return n
	}

	total := 0
	for _, m := range doc.Metrics {
		total += count(m.Buckets)
	}

	return total
}
