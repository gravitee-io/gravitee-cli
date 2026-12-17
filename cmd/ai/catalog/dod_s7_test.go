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

package catalog_test

import (
	"encoding/json"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	kt "gravitee.io/gctl/cmd/ai/agent/leafkit/leafkittest"
)

// Per-leaf DoD classes (05 §4.2) of catalog sync-run list|get (completion
// r1 session 7). Live shapes and codes: spike WP5-R7.

const (
	s7Source = "5c31ce64-63a3-5726-b593-d5b0f1e85fe0"
	s7Run    = "6ff5d707-8022-5ebd-ad37-b5945b30d9a7"
)

func s7RunPage() string {
	return page(`{"id":"`+s7Run+`","outcome":"FAILED","trigger":"Manual","startedAt":"2026-01-01T00:00:00Z","sourceId":"`+s7Source+`","sourceName":"n"}`,
		`{"id":"6ff5d707-8022-5ebd-ad37-b5945b30d9a8","outcome":"SUCCESS","trigger":"Scheduled","startedAt":"2026-01-01T00:00:00Z","sourceId":"`+s7Source+`","sourceName":"n"}`)
}

// sync-run list: the environment route or a source's route with the spec
// filters (status upper-cased, trigger only with --source), checked before
// any call; paging; every format; HTTP errors to 05 §7.3.
func TestS7SyncRunListFiltersAndErrors(t *testing.T) {
	envRoute := "GET " + cat + "/sync-runs?"
	srcRoute := "GET " + sources + "/" + s7Source + "/sync-runs?"

	for _, c := range []struct {
		args []string
		want string
	}{
		{nil, envRoute + "page=1&perPage=10"},
		{[]string{"--status", "failed", "--q", "Manual", "--page", "2", "--per-page", "5"}, envRoute + "page=2&perPage=5&q=Manual&status=FAILED"},
		{[]string{"--source", s7Source, "--trigger", "manual", "--status", "Success"}, srcRoute + "page=1&perPage=10&status=SUCCESS&trigger=manual"},
		{[]string{"--source", s7Source, "--q", "in progress"}, srcRoute + "page=1&perPage=10&q=in+progress"},
	} {
		fk := kt.New().On("GET", `.*`, kt.OK(s7RunPage()))
		if res := kt.Run(t, fk, kt.Opts{}, append([]string{"catalog", "sync-run", "list"}, c.args...)...); res.Err != nil {
			t.Fatalf("%v: %v", c.args, res.Err)
		}

		kt.WantCalls(t, fk, c.want)
	}

	for _, bad := range [][]string{
		{"--status", "done"}, {"--status", "CREATED"}, {"--trigger", "manual"}, {"--page", "0"}, {"--per-page", "0"}, {"extra"},
	} {
		fk := kt.New()
		res := kt.Run(t, fk, kt.Opts{}, append([]string{"catalog", "sync-run", "list"}, bad...)...)

		if res.Code != 2 || len(fk.Calls()) != 0 {
			t.Fatalf("sync-run list %v: exit %d, calls %v; want 2 and none", bad, res.Code, fk.Calls())
		}

		if bad[0] == "--status" && !strings.Contains(res.Stderr, "RUNNING, SUCCESS, PARTIAL, FAILED, CANCELED") {
			t.Fatalf("sync-run list %v: the hint does not list the outcomes: %s", bad, res.Stderr)
		}
	}

	setup := func() *kt.Fake { return kt.New().On("GET", `.*`, kt.OK(s7RunPage())) }
	checkListFormats(t, setup, []string{"catalog", "sync-run", "list"})

	if res := kt.Run(t, setup(), kt.Opts{}, "catalog", "sync-run", "list", "-o", "table"); res.Err != nil ||
		!strings.Contains(res.Out, "OUTCOME") || !strings.Contains(res.Out, "FAILED") || !strings.Contains(res.Out, s7Source) {
		t.Fatalf("sync-run list -o table: %v %q", res.Err, res.Out)
	}

	for status, code := range map[int]int{400: 7, 401: 3, 403: 4, 404: 5, 500: 9, 503: 9} {
		fk := kt.New().On("GET", `.*`, kt.Status(status, `{"code":"bad-request","message":"m"}`))
		if res := kt.Run(t, fk, kt.Opts{}, "catalog", "sync-run", "list", "--source", s7Source); res.Code != code || !strings.Contains(res.Stderr, `"error"`) {
			t.Fatalf("sync-run list on HTTP %d: exit %d, want %d", status, res.Code, code)
		}
	}
}

// sync-run get: one GET on the escaped ids, json == yaml == the server
// document, -o id / table; the record filters reach the route only when
// set (status upper-cased) and are checked before any call; '/' and a
// missing id exit 2 with no call; HTTP errors to 05 §7.3.
func TestS7SyncRunGetRecordsAndErrors(t *testing.T) { //nolint:cyclop // one class per block
	body := `{"id":"` + s7Run + `","outcome":"SUCCESS","trigger":"Manual","position":1,"total":3,"counters":{"created":1},` +
		`"records":{"data":[{"id":"r1","agentName":"Sales","providerAgentId":"p1","result":"CREATED"}],"pagination":{"page":1,"perPage":20,"totalCount":1}}}`
	route := sources + "/" + s7Source + "/sync-runs/" + s7Run
	args := []string{"catalog", "sync-run", "get", s7Source, s7Run}
	setup := func() *kt.Fake { return kt.New().On("GET", route+`(\?.*)?`, kt.OK(body)) }

	j := kt.Run(t, setup(), kt.Opts{}, append(args, "-o", "json")...)
	y := kt.Run(t, setup(), kt.Opts{}, append(args, "-o", "yaml")...)

	var fromJSON, fromYAML, want any
	if j.Err != nil || y.Err != nil || json.Unmarshal([]byte(j.Out), &fromJSON) != nil || yaml.Unmarshal([]byte(y.Out), &fromYAML) != nil {
		t.Fatalf("sync-run get: json %v, yaml %v", j.Err, y.Err)
	}

	_ = json.Unmarshal([]byte(body), &want)
	jb, _ := json.Marshal(fromJSON)
	yb, _ := json.Marshal(fromYAML)
	wb, _ := json.Marshal(want)

	if string(jb) != string(yb) || string(jb) != string(wb) {
		t.Fatalf("sync-run get: json, yaml and the server document differ\n%s\n%s\n%s", jb, yb, wb)
	}

	if res := kt.Run(t, setup(), kt.Opts{}, append(args, "-o", "id")...); res.Err != nil || strings.TrimSpace(res.Out) != s7Run {
		t.Fatalf("sync-run get -o id: %v %q", res.Err, res.Out)
	}

	if res := kt.Run(t, setup(), kt.Opts{}, append(args, "-o", "table")...); res.Err != nil ||
		!strings.Contains(res.Out, "outcome: SUCCESS") || !strings.Contains(res.Out, "counters.created: 1") ||
		!strings.Contains(res.Out, "Sales") || strings.Contains(res.Out, "field(s)") {
		t.Fatalf("sync-run get -o table: %v %q", res.Err, res.Out)
	}

	for _, c := range []struct {
		flags []string
		want  string
	}{
		{nil, "GET " + route},
		{[]string{"--status", "failed", "--q", "sales agent"}, "GET " + route + "?q=sales+agent&status=FAILED"},
		{[]string{"--page", "2", "--per-page", "200"}, "GET " + route + "?page=2&perPage=200"},
		{[]string{"--page", "1"}, "GET " + route + "?page=1"},
	} {
		fk := setup()
		if res := kt.Run(t, fk, kt.Opts{}, append(args, c.flags...)...); res.Err != nil {
			t.Fatalf("sync-run get %v: %v", c.flags, res.Err)
		}

		kt.WantCalls(t, fk, c.want)
	}

	for _, bad := range [][]string{
		append(args, "--status", "SUCCESS"), append(args, "--status", "nope"), append(args, "--page", "0"),
		append(args, "--per-page", "0"), append(args, "--per-page", "201"),
		{"catalog", "sync-run", "get", s7Source}, {"catalog", "sync-run", "get", "a/b", s7Run}, {"catalog", "sync-run", "get", s7Source, "a/b"},
	} {
		fk := kt.New()
		if res := kt.Run(t, fk, kt.Opts{}, bad...); res.Code != 2 || len(fk.Calls()) != 0 {
			t.Fatalf("%v: exit %d, calls %v; want 2 and none", bad[3:], res.Code, fk.Calls())
		}
	}

	if res := kt.Run(t, kt.New(), kt.Opts{}, append(args, "--status", "nope")...); !strings.Contains(res.Stderr, "CREATED, UPDATED, UNCHANGED, SKIPPED, FAILED") {
		t.Fatalf("sync-run get --status nope: the hint does not list the record results: %s", res.Stderr)
	}

	for status, code := range map[int]int{400: 7, 401: 3, 403: 4, 404: 5, 500: 9, 503: 9} {
		fk := kt.New().On("GET", route, kt.Status(status, `{"http_status":0,"message":"m"}`))
		if res := kt.Run(t, fk, kt.Opts{}, args...); res.Code != code || !strings.Contains(res.Stderr, `"error"`) {
			t.Fatalf("sync-run get on HTTP %d: exit %d, want %d", status, res.Code, code)
		}
	}
}
