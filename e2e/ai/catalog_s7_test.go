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
	"net/url"
	"strings"
	"testing"
)

// k5b13SyncRunReads (K5b.13, completion r1 session 7, spike WP5-R7) runs
// inside K5b.11 on its run-owned google-agent source, which already holds
// one FAILED run (first): a second sync --wait adds a newer FAILED run with
// no outbound call; then, GET only, every answer checked against the raw
// route with the same query:
//   - sync-run list --source: both runs, newest first; a rerun answers the
//     same ids; --status (any case), --trigger, --q on the console label
//     narrow it as the server does;
//   - sync-run list (environment) --q <source name> [--status failed]: the
//     two runs of the source only;
//   - sync-run get of the older run: position 2, total 2, nextRunId = the
//     newer run, an upper-case id answers the canonical one, --status
//     created / --q narrow only the records;
//   - client refusals (no request at all): --status bogus, --trigger
//     without --source, get --per-page 201;
//   - server answers: an unknown run or source exit 5, a non-UUID run id 7.
func k5b13SyncRunReads(t *testing.T, p, id, first string) { //nolint:cyclop,funlen // one live scenario, checked step by step (05 §6)
	t.Helper()

	cat := gammaBase + "/modules/aim/catalog/"
	own := cat + "sources/" + url.PathEscape(id) + "/sync-runs"

	second := wp5Run(t, "K5b.13", "catalog", "source", "sync", id, "--wait", "--timeout", "2m")
	newer := str(second, "runId")

	if str(second, "runStatus") != "FAILED" || newer == "" || newer == first {
		t.Fatalf("second sync --wait: runStatus %q, new run %t", str(second, "runStatus"), newer != "" && newer != first)
	}

	before := len(requestsOf(t))

	ids := func(args ...string) []string {
		t.Helper()

		data, _ := wp5Run(t, "K5b.13", append([]string{"catalog", "sync-run", "list", "--all"}, args...)...)["data"].([]any)

		out := make([]string, 0, len(data))
		for _, d := range data {
			m, _ := d.(map[string]any)
			out = append(out, str(m, "id"))
		}

		return out
	}

	got := ids("--source", id)
	if len(got) != 2 || got[0] != newer || got[1] != first || totalCount(t, own) != 2 {
		t.Fatalf("sync-run list --source: %d run(s), newest first %t, raw total %d", len(got), len(got) == 2 && got[0] == newer, totalCount(t, own))
	}

	if again := ids("--source", id); strings.Join(again, ",") != strings.Join(got, ",") {
		t.Fatal("sync-run list --source rerun answered other runs")
	}

	for _, c := range []struct {
		flags []string
		raw   string
		want  int
	}{
		{[]string{"--status", "failed"}, "?status=FAILED", 2},
		{[]string{"--status", "Success"}, "?status=SUCCESS", 0},
		{[]string{"--trigger", "MANUAL"}, "?trigger=MANUAL", 2},
		{[]string{"--trigger", "scheduled"}, "?trigger=scheduled", 0},
		{[]string{"--q", "fail"}, "?q=fail", 2},
		{[]string{"--q", "in progress"}, "?q=in+progress", 0},
	} {
		n := len(ids(append([]string{"--source", id}, c.flags...)...))
		if raw := totalCount(t, own+c.raw); n != c.want || raw != c.want {
			t.Fatalf("sync-run list --source %v: %d run(s), raw %d, want %d", c.flags, n, raw, c.want)
		}
	}

	name := p + "gsrc"
	for _, flags := range [][]string{{"--q", strings.ToUpper(name)}, {"--q", name, "--status", "failed"}} {
		data, _ := wp5Run(t, "K5b.13", append([]string{"catalog", "sync-run", "list", "--all"}, flags...)...)["data"].([]any)

		raw := totalCount(t, cat+"sync-runs?"+url.Values{"q": {name}}.Encode())
		if len(data) != 2 || raw != 2 {
			t.Fatalf("sync-run list %v: %d run(s), raw %d; want the 2 runs of the source", flags, len(data), raw)
		}

		for _, d := range data {
			if m, _ := d.(map[string]any); str(m, "sourceId") != id || str(m, "sourceName") != name {
				t.Fatalf("sync-run list %v: a run of another source", flags)
			}
		}
	}

	older := wp5Run(t, "K5b.13", "catalog", "sync-run", "get", id, strings.ToUpper(first))
	if str(older, "id") != first || older["position"] != float64(2) || older["total"] != float64(2) || str(older, "nextRunId") != newer {
		t.Fatalf("sync-run get of the older run: same id %t, position %v, total %v, next is the newer %t",
			str(older, "id") == first, older["position"], older["total"], str(older, "nextRunId") == newer)
	}

	raw := rawJSON(t, own+"/"+url.PathEscape(first))
	if str(raw, "outcome") != str(older, "outcome") || str(raw, "failureMessage") != str(older, "failureMessage") {
		t.Fatal("sync-run get differs from the raw run")
	}

	for _, flags := range [][]string{{"--status", "created"}, {"--q", p + "none", "--per-page", "1"}} {
		got := wp5Run(t, "K5b.13", append([]string{"catalog", "sync-run", "get", id, first}, flags...)...)
		records, _ := got["records"].(map[string]any)

		if k5b12Total(records) != 0 || str(got, "outcome") != "FAILED" {
			t.Fatalf("sync-run get %v: %d record(s), outcome %q", flags, k5b12Total(records), str(got, "outcome"))
		}
	}

	// r2 s7: the table of the run-owned FAILED run (no records) agrees with raw.
	k5b18RunTable(t, "K5b.13", id, first)

	if n := nonGET(t, before); n != 0 {
		t.Fatalf("the sync-run reads sent %d non-GET request(s)", n)
	}

	for _, bad := range [][]string{
		{"list", "--status", "bogus"}, {"list", "--trigger", "manual"}, {"get", id, first, "--per-page", "201"}, {"get", id, first, "--status", "SUCCESS"},
	} {
		before := len(requestsOf(t))
		if code := wp5Code(t, "K5b.13", append([]string{"catalog", "sync-run"}, bad...)...); code != 2 || len(requestsOf(t)) != before {
			t.Fatalf("sync-run %v: exit %d, %d request(s); want 2 and none", bad[:2], code, len(requestsOf(t))-before)
		}
	}

	for _, c := range []struct {
		args []string
		code int
	}{
		{[]string{"get", id, "00000000-0000-4000-8000-000000000000"}, 5},
		{[]string{"get", id, "not-a-uuid"}, 7},
		{[]string{"list", "--source", "00000000-0000-4000-8000-000000000000"}, 5},
	} {
		if code := wp5Code(t, "K5b.13", append([]string{"catalog", "sync-run"}, c.args...)...); code != c.code {
			t.Fatalf("sync-run %v: exit %d, want %d", c.args[:2], code, c.code)
		}
	}
}
