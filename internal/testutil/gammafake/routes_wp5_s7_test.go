// Copyright (C) 2015 The Gravitee team (http://gravitee.io)
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package gammafake

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// TestWP5SyncRunReadsKeepTheLiveRules pins the sync-run read rules of the
// fake (spike WP5-R7): filters on both lists (trigger only on a source's
// list), the 400 on an unknown status, the run read's record filters and
// paging, the non-UUID 400 and the 404s.
func TestWP5SyncRunReadsKeepTheLiveRules(t *testing.T) { //nolint:funlen // one scenario, step by step
	s := New(t)
	cat := s.URL + "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim/catalog"

	do := func(method, url string, body any) (int, map[string]any) {
		t.Helper()

		var r *strings.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = strings.NewReader(string(b))
		} else {
			r = strings.NewReader("")
		}

		req, _ := http.NewRequest(method, url, r) //nolint:noctx // local test server
		req.Header.Set("Authorization", "Bearer "+DefaultToken)
		req.Header.Set("Content-Type", "application/json")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()

		var m map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&m)

		return resp.StatusCode, m
	}

	want := func(what string, got, exp any) {
		t.Helper()

		if got != exp {
			t.Fatalf("%s: got %v, want %v", what, got, exp)
		}
	}

	total := func(url string) any {
		t.Helper()

		status, m := do(http.MethodGet, url, nil)
		want("status of "+url, status, http.StatusOK)

		pg, _ := m["pagination"].(map[string]any)

		return pg["totalCount"]
	}

	recorded, _ := total(cat + "/sync-runs").(float64)
	if recorded == 0 {
		t.Fatal("the recorded runs are not listed")
	}

	_, src := do(http.MethodPost, cat+"/sources", map[string]any{"sourceKind": "agent.provider.google-agent",
		"definition": map[string]any{"type": "agent-provider", "name": "fake-runs", "providerId": "google-agent"}})
	id, _ := src["id"].(string)

	var runs []string

	for range 2 {
		_, started := do(http.MethodPost, cat+"/sources/"+id+"/_sync", nil)
		run, _ := started["runId"].(string)
		runs = append(runs, run)
	}

	own := cat + "/sources/" + id + "/sync-runs"
	want("runs of the source", total(own), float64(2))
	want("environment runs", total(cat+"/sync-runs"), recorded+2)
	want("status any case", total(own+"?status=failed"), float64(2))
	want("status success", total(own+"?status=SUCCESS"), float64(0))
	want("trigger", total(own+"?trigger=manual"), float64(2))
	want("other trigger", total(own+"?trigger=Scheduled"), float64(0))
	want("q on the console label", total(own+"?q=FAIL"), float64(2))
	want("q on the source name (source list)", total(own+"?q=fake-runs"), float64(0))
	want("q on the source name (environment)", total(cat+"/sync-runs?q=FAKE-RUNS"), float64(2))
	want("sourceId any case", total(cat+"/sync-runs?sourceId="+strings.ToUpper(id)), float64(2))
	want("trigger ignored on the environment list", total(cat+"/sync-runs?trigger=nope"), recorded+2)

	_, first := do(http.MethodGet, cat+"/sync-runs?sourceId="+id, nil)
	data, _ := first["data"].([]any)
	newest, _ := data[0].(map[string]any)
	want("newest first", newest["id"], runs[1])
	want("source name", newest["sourceName"], "fake-runs")
	want("source provider", newest["sourceProvider"], "google-agent")

	for _, url := range []string{own + "?status=bogus", cat + "/sync-runs?status=bogus", own + "/" + runs[0] + "?status=SUCCESS"} {
		status, m := do(http.MethodGet, url, nil)
		want("status of "+url, status, http.StatusBadRequest)
		want("code of "+url, m["code"], "bad-request")
	}

	status, run := do(http.MethodGet, own+"/"+strings.ToUpper(runs[0]), nil)
	want("run read, upper-case id", status, http.StatusOK)
	want("canonical id", run["id"], runs[0])
	want("position of the older run", run["position"], float64(2))

	status, m := do(http.MethodGet, own+"/not-a-uuid", nil)
	want("non-UUID run", status, http.StatusBadRequest)
	want("non-UUID body", m["http_status"], float64(400))

	status, _ = do(http.MethodGet, own+"/9a1c7e52-0000-4000-8000-00000000ffff", nil)
	want("unknown run of a known source", status, http.StatusNotFound)

	other := cat + "/sources/9a1c7e52-0000-4000-8000-0000000000aa/sync-runs/" + WP5SyntheticRunID
	records := func(query string) map[string]any {
		t.Helper()

		code, m := do(http.MethodGet, other+query, nil)
		want("synthetic run "+query, code, http.StatusOK)

		r, _ := m["records"].(map[string]any)

		return r
	}

	pagination := func(r map[string]any) map[string]any {
		pg, _ := r["pagination"].(map[string]any)

		return pg
	}
	count := func(r map[string]any) any { return pagination(r)["totalCount"] }

	want("records", count(records("")), float64(2))
	want("records by result", count(records("?status=created")), float64(1))
	want("records by reason", count(records("?q=NO%20CHANGE")), float64(1))
	paged := records("?page=2&perPage=1")
	pagedData, _ := paged["data"].([]any)
	want("records page 2", len(pagedData), 1)
	want("records perPage", pagination(paged)["perPage"], float64(1))
	want("records perPage clamp", pagination(records("?perPage=500"))["perPage"], float64(200))

	status, _ = do(http.MethodDelete, cat+"/sources/"+id, nil)
	want("delete", status, http.StatusNoContent)

	for _, url := range []string{own, own + "/" + runs[0]} {
		status, m := do(http.MethodGet, url, nil)
		want("after delete "+url, status, http.StatusNotFound)
		want("404 body", m["http_status"], float64(404))
	}

	want("environment runs after delete", total(cat+"/sync-runs"), recorded)
}
