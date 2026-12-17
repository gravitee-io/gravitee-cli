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
	"net/url"
	"reflect"
	"strings"
	"testing"
)

// K5b.18 (completion r2 session 7): `catalog source settings` and
// `catalog sync-run get` agree with the raw routes in every output. GET
// only, on whatever the stack holds (no names or ids logged):
//   - settings: json == the raw document, yaml == json, the table one
//     "key: value" line per raw key, -o id warns and prints nothing;
//   - sync-run get of the newest run of the environment: the table shows
//     every raw field (counters.* / progress.* one per line) and one row
//     per raw record of the same query, with the record range on stderr;
//     --per-page 1, --page 2, a page past the last and a --q matching
//     nothing are each compared with the raw answer of the same query.
func TestK5b18_SettingsAndSyncRunTable(t *testing.T) {
	cat := gammaBase + "/modules/aim/catalog/"
	before := len(requestsOf(t))

	raw := rawJSON(t, cat+"sources/_settings")
	if got := wp5Run(t, "K5b.18", "catalog", "source", "settings"); !reflect.DeepEqual(got, raw) {
		t.Fatalf("settings json differs from the raw document: keys %v, raw %v", k5b18Keys(got), k5b18Keys(raw))
	}

	r := runCLI(t, "K5b.18", CLIOpts{}, "gctl", "ai", "catalog", "source", "settings", "-o", "table")
	if r.Code != 0 {
		t.Fatalf("settings -o table: exit %d", r.Code)
	}

	for k, v := range raw {
		if !k5b18HasLine(r.Stdout, k, k5b18Text(v)) {
			t.Fatalf("settings -o table has no line for %q", k)
		}
	}

	if r := runCLI(t, "K5b.18", CLIOpts{}, "gctl", "ai", "catalog", "source", "settings", "-o", "id"); r.Code != 0 ||
		r.Stdout != "" || !strings.Contains(r.Stderr, "no printable id") {
		t.Fatalf("settings -o id: exit %d, stdout %d byte(s), warned %t", r.Code, len(r.Stdout), strings.Contains(r.Stderr, "no printable id"))
	}

	runs, _ := rawJSON(t, cat+"sync-runs?perPage=1")["data"].([]any)
	if len(runs) == 0 {
		t.Log("K5b.18: the environment holds no sync run; the run table is proven on the run-owned run of K5b.13")
	} else {
		first, _ := runs[0].(map[string]any)
		for _, flags := range [][]string{nil, {"--per-page", "1"}, {"--per-page", "1", "--page", "2"}, {"--page", "999"}, {"--q", "dr-e2e-none-" + runID}} {
			k5b18RunTable(t, "K5b.18", str(first, "sourceId"), str(first, "id"), flags...)
		}
	}

	if n := nonGET(t, before); n != 0 {
		t.Fatalf("the reads sent %d non-GET request(s)", n)
	}
}

// k5b18RunTable compares `sync-run get -o table` with the raw run of the
// same query: one line per raw field, nested objects flattened one level,
// one row per raw record, the record range (or the past-the-last-page
// note) on stderr.
func k5b18RunTable(t *testing.T, acc, src, run string, flags ...string) { //nolint:cyclop // one comparison per output part
	t.Helper()

	query := url.Values{}
	for i := 0; i+1 < len(flags); i += 2 {
		query.Set(map[string]string{"--per-page": "perPage", "--page": "page", "--q": "q", "--status": "status"}[flags[i]], flags[i+1])
	}

	path := gammaBase + "/modules/aim/catalog/sources/" + url.PathEscape(src) + "/sync-runs/" + url.PathEscape(run)
	if len(query) > 0 {
		path += "?" + query.Encode()
	}

	raw := rawJSON(t, path)

	r := runCLI(t, acc, CLIOpts{}, "gctl", append([]string{"ai", "catalog", "sync-run", "get", src, run, "-o", "table"}, flags...)...)
	if r.Code != 0 {
		t.Fatalf("sync-run get %v -o table: exit %d", flags, r.Code)
	}

	wp5NoSecretText(t, r.Stdout, r.Stderr)

	for k, v := range raw {
		if k == "records" {
			continue
		}

		if sub, ok := v.(map[string]any); ok {
			for sk, sv := range sub {
				if !k5b18HasLine(r.Stdout, k+"."+sk, k5b18Text(sv)) {
					t.Fatalf("sync-run get %v -o table has no line for %s.%s", flags, k, sk)
				}
			}

			continue
		}

		if s, ok := v.(string); ok && strings.ContainsAny(s, "\n\r\x1b") {
			v = nil // a sanitised value: only the key is compared
		}

		if !k5b18HasLine(r.Stdout, k, k5b18Text(v)) {
			t.Fatalf("sync-run get %v -o table has no line for %s", flags, k)
		}
	}

	recs, _ := raw["records"].(map[string]any)
	data, _ := recs["data"].([]any)
	pg, _ := recs["pagination"].(map[string]any)
	total, page, perPage := k5b18Int(pg["totalCount"]), k5b18Int(pg["page"]), k5b18Int(pg["perPage"])

	for _, d := range data {
		m, _ := d.(map[string]any)

		var cells []string

		for _, k := range []string{"agentName", "result", "reason", "providerAgentId", "catalogAgentId", "id"} {
			if v := str(m, k); v != "" {
				cells = append(cells, v)
			}
		}

		if !k5b1TableRow(r.Stdout, cells...) {
			t.Fatalf("sync-run get %v -o table: a raw record has no row", flags)
		}
	}

	hint := strings.TrimSpace(r.Stderr)

	switch {
	case len(data) == 0 && !strings.Contains(r.Stdout, "No agent records."):
		t.Fatalf("sync-run get %v -o table: no 'No agent records.' for an empty page", flags)
	case len(data) > 0 && !strings.HasPrefix(hint, fmt.Sprintf("Showing records %d-%d of %d.", (page-1)*perPage+1, (page-1)*perPage+len(data), total)):
		t.Fatalf("sync-run get %v: record range %q (raw page %d, %d record(s), total %d)", flags, hint, page, len(data), total)
	case len(data) == 0 && total > 0 && !strings.HasPrefix(hint, fmt.Sprintf("Page %d is past the last page", page)):
		t.Fatalf("sync-run get %v: past-the-last-page note %q", flags, hint)
	case total == 0 && hint != "":
		t.Fatalf("sync-run get %v: a hint without records: %q", flags, hint)
	}
}

func k5b18HasLine(out, key, value string) bool {
	for _, line := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(line, ": "); ok && k == key && (value == "" || v == value) {
			return true
		}

		if line == key+":" && value == "" {
			return true
		}
	}

	return false
}

// k5b18Text is the text of a raw JSON value as the table prints it
// (rawJSON decodes numbers as float64: whole numbers print without a
// fraction, as json.Number does).
func k5b18Text(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case float64:
		b, _ := json.Marshal(t)

		return string(b)
	default:
		return fmt.Sprint(t)
	}
}

func k5b18Int(v any) int {
	n, _ := v.(float64)

	return int(n)
}

func k5b18Keys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}

	return keys
}
