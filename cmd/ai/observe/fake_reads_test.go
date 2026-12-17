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

func fakeClient(t *testing.T) (*gammafake.Server, client.GraviteeClient) {
	t.Helper()

	fake := gammafake.New(t)

	return fake, client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken})
}

// TestReadsAgainstTheFake drives the search, detail, filter and metric
// reads over HTTP against gammafake (4.14.3 answer keys).
func TestReadsAgainstTheFake(t *testing.T) {
	_, c := fakeClient(t)

	run := func(args ...string) map[string]any {
		t.Helper()

		r := leaftest.Run(t, c, "", false, append(append([]string{"observe"}, args...), "-o", "json")...)
		if r.Err != nil {
			t.Fatalf("%v: %v %s", args, r.Err, r.Stderr)
		}

		return leaftest.JSON(t, r)
	}

	items := func(doc map[string]any) []any {
		data, _ := doc["data"].([]any)

		return data
	}

	if got := items(run("logs", "--api", "api-1", "--since", "1h")); len(got) != 2 {
		t.Fatalf("logs: %v", got)
	}

	if got := run("log", "get", "req-1", "--api", "api-1"); got["requestId"] != "req-1" || got["status"] != float64(200) {
		t.Fatalf("log get: %v", got)
	}

	if got := run("log", "messages", "req-1", "--api", "api-1"); len(items(got)) != 0 {
		t.Fatalf("log messages: %v", got)
	}

	if got := items(run("decisions", "--api", "api-1", "--outcome", "FORBID")); len(got) == 0 {
		t.Fatal("decisions: none")
	}

	if got := run("decision", "ev-1", "--api", "api-1"); leaf.Dig(got, "authz.outcome") != "FORBID" || leaf.Dig(got, "authz.eventId") != "ev-1" {
		t.Fatalf("decision: %v", got)
	}

	if got := items(run("filter", "list")); len(got) != 1 {
		t.Fatalf("filter list: %v", got)
	}

	if got := items(run("filter", "values", "AUTHZ_DECISION")); len(got) != 1 {
		t.Fatalf("filter values: %v", got)
	}

	if got := items(run("filter", "values", "--names", "custom.actor")); len(got) != 1 {
		t.Fatalf("filter values --names one: %v", got)
	}

	resolve := writeFile(t, `{"entries":[{"filterName":"API","ids":["api-1","api-x"]}]}`)
	if got := run("filter", "resolve", "-f", resolve); !strings.Contains(jsonText(got), `"api-1":"placeholder-api"`) {
		t.Fatalf("filter resolve: %v", got)
	}

	if got := run("metric", "get", "custom.actor"); got["label"] != "Actor" || got["valueType"] != "KEYWORD" {
		t.Fatalf("metric get: %v", got)
	}

	if r := leaftest.Run(t, c, "", false, "observe", "metric", "get", "custom.absent"); r.Code() != 5 {
		t.Fatalf("metric get of an absent name: exit %d", r.Code())
	}
}

// TestSeveralFilterNamesAgainstTheFake: the fake answers only the first
// name of a request, as 4.14.3 does (WP12-C5-1); --names a,b sends one
// request per name and prints every value with its filter name.
func TestSeveralFilterNamesAgainstTheFake(t *testing.T) {
	_, c := fakeClient(t)

	r := leaftest.Run(t, c, "", false, "observe", "filter", "values", "--names", "AUTHZ_DECISION,RECORD_TYPE", "-o", "json")
	if r.Err != nil {
		t.Fatalf("%v %s", r.Err, r.Stderr)
	}

	doc := leaftest.JSON(t, r)
	data, _ := doc["data"].([]any)
	per := map[string]int{}

	for _, it := range data {
		m, _ := it.(map[string]any)
		f, _ := m["filter"].(string)
		per[f]++
	}

	if per["AUTHZ_DECISION"] != 3 || per["RECORD_TYPE"] != 3 || leaf.Dig(doc, "pagination.totalCount") != float64(6) {
		t.Fatalf("values per filter %v, pagination %v", per, doc["pagination"])
	}

	r = leaftest.Run(t, c, "", false, "observe", "filter", "values", "--names", "AUTHZ_DECISION,RECORD_TYPE")
	if r.Err != nil || !strings.HasPrefix(r.Stdout, "FILTER") || !strings.Contains(r.Stdout, "RECORD_TYPE") {
		t.Fatalf("table: %v %q", r.Err, r.Stdout)
	}
}

// TestMetricLifeCycleAgainstTheFake: declare → read-back → the same file
// again is "exists" (no POST) → other values exit 6 (no POST) → update →
// delete refused without a token → confirmed delete → a second delete is
// exit 5 from its before-read with no DELETE.
func TestMetricLifeCycleAgainstTheFake(t *testing.T) {
	fake, c := fakeClient(t)
	name := "additional-metrics.long_dr"
	file := writeFile(t, `{"name":"`+name+`","label":"l1","unit":"COUNT","exposed":false}`)

	r := leaftest.Run(t, c, "", false, "observe", "metric", "declare", "-f", file, "-o", "json")
	if got := leaftest.JSON(t, r); r.Err != nil || got["status"] != "declared" || got["valueType"] != "LONG" || got["rawKey"] != "long_dr" {
		t.Fatalf("declare: %v %v", r.Err, got)
	}

	r = leaftest.Run(t, c, "", false, "observe", "metric", "declare", "-f", file, "-o", "json")
	if got := leaftest.JSON(t, r); r.Err != nil || got["status"] != "exists" || len(fake.MutatingRequests()) != 1 {
		t.Fatalf("second declare: %v %v, mutating %v", r.Err, got, fake.MutatingRequests())
	}

	other := writeFile(t, `{"name":"`+name+`","label":"l2"}`)
	if r = leaftest.Run(t, c, "", false, "observe", "metric", "declare", "-f", other); r.Code() != 6 || len(fake.MutatingRequests()) != 1 {
		t.Fatalf("declare with other values: exit %d, mutating %v", r.Code(), fake.MutatingRequests())
	}

	r = leaftest.Run(t, c, "", false, "observe", "metric", "update", name, "-f", writeFile(t, `{"label":"l3"}`), "-o", "json")
	if got := leaftest.JSON(t, r); r.Err != nil || got["status"] != "updated" || got["label"] != "l3" || got["exposed"] != false || got["unit"] != "COUNT" {
		t.Fatalf("update keeps exposed and unit: %v %v", r.Err, got)
	}

	metricDeleteAgainstTheFake(t, fake, c, name)
}

// metricDeleteAgainstTheFake: refused without a token → confirmed → a
// second delete is exit 5 with no DELETE (two mutations came before).
func metricDeleteAgainstTheFake(t *testing.T, fake *gammafake.Server, c client.GraviteeClient, name string) {
	t.Helper()

	if r := leaftest.Run(t, c, "", false, "observe", "metric", "delete", name); r.Code() != 2 || len(fake.MutatingRequests()) != 2 {
		t.Fatalf("delete without a token: exit %d, mutating %v", r.Code(), fake.MutatingRequests())
	}

	tok, plan := leaftest.Token(t, c, "", "observe", "metric", "delete", name)
	if plan["tier"] != "dangerous" {
		t.Fatalf("delete tier %v", plan["tier"])
	}

	r := leaftest.Run(t, c, "", false, "observe", "metric", "delete", name, "--confirm", tok, "-o", "json")
	if got := leaftest.JSON(t, r); r.Err != nil || got["status"] != "deleted" {
		t.Fatalf("delete: %v %v", r.Err, got)
	}

	deletes := 0

	for _, req := range fake.MutatingRequests() {
		if req.Method == http.MethodDelete {
			deletes++
		}
	}

	if r = leaftest.Run(t, c, "", false, "observe", "metric", "delete", name, "--dry-run"); r.Code() != 5 || deletes != 1 || len(fake.MutatingRequests()) != 3 {
		t.Fatalf("second delete: exit %d, deletes %d, mutating %v", r.Code(), deletes, fake.MutatingRequests())
	}
}

func jsonText(v any) string {
	b, _ := json.Marshal(v)

	return string(b)
}
