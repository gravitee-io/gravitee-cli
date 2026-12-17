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
	"net/http"
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/observe/leaf/leaftest"
	"gravitee.io/gctl/internal/clierr"
)

// hintOf is the hint of a failed run ("" when it succeeded).
func hintOf(r leaftest.Result) string {
	if r.Err == nil {
		return ""
	}

	return clierr.Classify(r.Err).Hint
}

// R2-C20: facets and time-series answers are one table row per metric and
// bucket (nested buckets as 'outer / inner'); a measures answer keeps one
// row per metric. JSON stays the server document.
func TestAnalyticsTablesAgainstTheFake(t *testing.T) {
	fake, c := fakeClient(t)

	r, _ := fakeRun(t, fake, c, "analytics", "query", "--type", "facets", "--metric", "HTTP_REQUESTS",
		"--metric", "HTTP_GATEWAY_LATENCY:AVG,P99", "--by", "API,HTTP_STATUS_CODE_GROUP", "--since", "1h")
	lines := strings.Split(strings.TrimSpace(r.Stdout), "\n")

	if r.Err != nil || len(lines) != 9 || !strings.HasPrefix(lines[0], "METRIC") || !strings.Contains(lines[0], "BUCKET") ||
		!strings.Contains(r.Stdout, "placeholder-api / 2xx Success") || !strings.Contains(r.Stdout, "AVG=2 P99=2") {
		t.Fatalf("facets table: %v\n%s", r.Err, r.Stdout)
	}

	r, _ = fakeRun(t, fake, c, "analytics", "query", "--type", "facets", "--metric", "HTTP_REQUESTS", "--by", "API", "-o", "json")
	if doc := leaftest.JSON(t, r); r.Err != nil || !strings.Contains(jsonText(doc), `"key":"api-1"`) {
		t.Fatalf("facets json: %v %v", r.Err, doc)
	}

	r, _ = fakeRun(t, fake, c, "analytics", "query", "--type", "time-series", "--metric", "HTTP_REQUESTS", "--interval", "1h")
	if r.Err != nil || strings.Count(r.Stdout, "placeholder-t") != 2 || !strings.Contains(r.Stdout, "COUNT=5") {
		t.Fatalf("time-series table: %v\n%s", r.Err, r.Stdout)
	}

	r, _ = fakeRun(t, fake, c, "analytics", "query", "--metric", "HTTP_REQUESTS:COUNT")
	if r.Err != nil || strings.Contains(r.Stdout, "BUCKET") || !strings.Contains(r.Stdout, "COUNT=5") {
		t.Fatalf("measures table: %v\n%s", r.Err, r.Stdout)
	}
}

// R2-C20: the analytics definition table is one row per metric (with its
// measures) and per dimension; JSON stays the server document.
func TestAnalyticsDefinitionTableAgainstTheFake(t *testing.T) {
	fake, c := fakeClient(t)

	r, _ := fakeRun(t, fake, c, "analytics", "definition", "--api-type", "HTTP_PROXY")
	if r.Err != nil || !strings.HasPrefix(r.Stdout, "TYPE") || strings.Count(r.Stdout, "\nmetric ") != 3 ||
		strings.Count(r.Stdout, "\ndimension ") != 2 || !strings.Contains(r.Stdout, "AVG,MIN,MAX,P90,P95,P99") {
		t.Fatalf("definition table: %v\n%s", r.Err, r.Stdout)
	}

	r, _ = fakeRun(t, fake, c, "analytics", "definition", "--api-type", "HTTP_PROXY", "-o", "json")
	if doc := leaftest.JSON(t, r); r.Err != nil || doc["families"] == nil || doc["dimensions"] == nil {
		t.Fatalf("definition json: %v %v", r.Err, doc)
	}
}

// R2-C20: a measure the metric does not support is the server's 400 (exit
// 7); the hint names the measures each refused metric supports, read from
// the analytics definition (one GET). Other errors keep no such hint.
func TestUnsupportedMeasureHintAgainstTheFake(t *testing.T) {
	fake, c := fakeClient(t)

	r, n := fakeRun(t, fake, c, "analytics", "query", "--metric", "HTTP_GATEWAY_LATENCY:P50,AVG",
		"--metric", "HTTP_ENDPOINT_RESPONSE_TIME:P50", "--metric", "HTTP_REQUESTS:COUNT", "-o", "json")
	hint := hintOf(r)

	if r.Code() != 7 || n != 2 ||
		!strings.Contains(hint, "HTTP_GATEWAY_LATENCY supports AVG, MIN, MAX, P90, P95, P99 (not P50)") ||
		!strings.Contains(hint, "HTTP_ENDPOINT_RESPONSE_TIME supports AVG, MIN, MAX, P90, P95, P99 (not P50)") ||
		strings.Contains(hint, "HTTP_REQUESTS") {
		t.Fatalf("exit %d, %d requests, hint %q", r.Code(), n, hint)
	}

	if got := fake.Requests()[len(fake.Requests())-1]; got.Method != http.MethodGet || !strings.Contains(got.Path, "analytics/definition") {
		t.Fatalf("last request %s %s, want the definition GET", got.Method, got.Path)
	}

	r, n = fakeRun(t, fake, c, "analytics", "query", "--metric", "NOPE:AVG", "-o", "json")
	if r.Code() != 7 || n != 1 || strings.Contains(hintOf(r), "supports") {
		t.Fatalf("unknown metric: exit %d, %d requests, hint %q", r.Code(), n, hintOf(r))
	}
}
