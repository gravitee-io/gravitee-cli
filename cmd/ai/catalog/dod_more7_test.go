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
	"strings"
	"testing"

	kt "gravitee.io/gctl/cmd/ai/agent/leafkit/leafkittest"
)

// Completion r2 s7: the table of 'catalog sync-run get' shows the run's
// nested counters and progress and its page of agent records (the generic
// get text printed "records: {2 field(s)}" and hid every record).

func more7Run(records string) string {
	return `{"id":"` + s7Run + `","outcome":"PARTIAL","trigger":"Manual","position":2,"total":2,"nextRunId":"n1",` +
		`"counters":{"created":1,"failed":1},"progress":{"agentsRead":3,"total":3}` + records + `}`
}

func more7Get(t *testing.T, body string, flags ...string) kt.Result {
	t.Helper()

	fk := kt.New().On("GET", sources+"/"+s7Source+"/sync-runs/"+s7Run+`(\?.*)?`, kt.OK(body))

	return kt.Run(t, fk, kt.Opts{}, append([]string{"catalog", "sync-run", "get", s7Source, s7Run, "-o", "table"}, flags...)...)
}

func TestSyncRunGetTable(t *testing.T) {
	recs := `,"records":{"data":[` +
		`{"id":"r1","agentName":"Sales","providerAgentId":"p1","result":"CREATED","catalogAgentId":"c1"},` +
		`{"id":"r2","agentName":"Ops","providerAgentId":"p2","result":"FAILED","reason":"no card"}],` +
		`"pagination":{"page":1,"perPage":2,"totalCount":3}}`

	res := more7Get(t, more7Run(recs))
	if res.Err != nil {
		t.Fatalf("sync-run get: %v", res.Err)
	}

	runLines := "counters.created: 1\ncounters.failed: 1\nid: " + s7Run + "\nnextRunId: n1\noutcome: PARTIAL\nposition: 2\n" +
		"progress.agentsRead: 3\nprogress.total: 3\ntotal: 2\ntrigger: Manual\n\n"
	if !strings.HasPrefix(res.Out, runLines) {
		t.Fatalf("run lines (sorted, nested objects flattened, records left out):\n%s", res.Out)
	}

	table := strings.Split(strings.TrimSpace(strings.TrimPrefix(res.Out, runLines)), "\n")
	if len(table) != 3 || strings.Join(strings.Fields(table[0]), " ") != "AGENT RESULT REASON PROVIDER-AGENT-ID CATALOG-AGENT-ID ID" ||
		strings.Join(strings.Fields(table[1]), " ") != "Sales CREATED p1 c1 r1" ||
		strings.Join(strings.Fields(table[2]), " ") != "Ops FAILED no card p2 r2" {
		t.Fatalf("records table:\n%s", strings.Join(table, "\n"))
	}

	if !strings.Contains(res.Stderr, "Showing records 1-2 of 3. Read the next ones with --page 2.") {
		t.Fatalf("record range hint: %q", res.Stderr)
	}

	if strings.Contains(res.Out, "field(s)") || strings.Contains(res.Out, "records") {
		t.Fatalf("the records object is summarised in the run lines:\n%s", res.Out)
	}

	// The last page names its range without a next page.
	last := strings.Replace(recs, `"page":1,"perPage":2,"totalCount":3`, `"page":2,"perPage":2,"totalCount":3`, 1)
	last = strings.Replace(last, `,{"id":"r2","agentName":"Ops","providerAgentId":"p2","result":"FAILED","reason":"no card"}`, "", 1)

	if res := more7Get(t, more7Run(last), "--page", "2", "--per-page", "2"); res.Err != nil ||
		!strings.Contains(res.Stderr, "Showing records 3-3 of 3.") || strings.Contains(res.Stderr, "--page 3") {
		t.Fatalf("last page: %v %q", res.Err, res.Stderr)
	}

	// --no-headers drops the records header only; -q prints nothing.
	if res := more7Get(t, more7Run(recs), "--no-headers"); res.Err != nil || strings.Contains(res.Out, "AGENT") || !strings.Contains(res.Out, "Sales") {
		t.Fatalf("--no-headers: %v\n%s", res.Err, res.Out)
	}

	if res := more7Get(t, more7Run(recs), "-q"); res.Err != nil || res.Out != "" {
		t.Fatalf("-q: %v %q", res.Err, res.Out)
	}
}

// A page past the last, a filter matching nothing and a document without
// records: no table, and a hint only where the server names records.
func TestSyncRunGetTableWithoutRecords(t *testing.T) {
	for _, c := range []struct {
		name, records, out, hint string
	}{
		{"past the last page", `,"records":{"data":[],"pagination":{"page":9,"perPage":20,"totalCount":2}}`,
			"\nNo agent records.\n", "Page 9 is past the last page of records: the run has 2 record(s), 20 per page."},
		{"nothing matches", `,"records":{"data":[],"pagination":{"page":1,"perPage":20,"totalCount":0}}`, "\nNo agent records.\n", ""},
		{"no pagination", `,"records":{"data":[]}`, "\nNo agent records.\n", ""},
		{"no records object", ``, "trigger: Manual\n", ""},
	} {
		res := more7Get(t, more7Run(c.records))
		if res.Err != nil || !strings.HasSuffix(res.Out, c.out) {
			t.Fatalf("%s: %v\n%s", c.name, res.Err, res.Out)
		}

		if (c.hint == "") != (strings.TrimSpace(res.Stderr) == "") || !strings.Contains(res.Stderr, c.hint) {
			t.Fatalf("%s: stderr %q, want %q", c.name, res.Stderr, c.hint)
		}
	}
}

// Server strings are sanitised in both parts of the table, and a secret
// in a failure message or a record reason is redacted as in json.
func TestSyncRunGetTableSanitisedAndRedacted(t *testing.T) {
	jwt := "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJyMnM3In0.c2lnbmF0dXJlcjJzNw"
	body := `{"id":"` + s7Run + `","outcome":"FAILED","failureMessage":"call https://u:s3cr3tR2S7@example.com/t failed\nAuthorization: Bearer ` + jwt + `",` +
		`"counters":{"note":"a\u001b[31mred"},"records":{"data":[{"id":"r1","agentName":"Evil\u001b]0;title\u0007","result":"FAILED","reason":"token ` + jwt + `"}],` +
		`"pagination":{"page":1,"perPage":20,"totalCount":1}}}`

	res := more7Get(t, body)
	if res.Err != nil {
		t.Fatalf("sync-run get: %v", res.Err)
	}

	for _, leak := range []string{"s3cr3tR2S7", jwt, "\u001b", "\u0007"} {
		if strings.Contains(res.Out, leak) || strings.Contains(res.Stderr, leak) {
			t.Fatalf("table prints %q:\n%s", leak, res.Out)
		}
	}

	if !strings.Contains(res.Out, "⏎") || !strings.Contains(res.Out, "Evil") || !strings.Contains(res.Out, "counters.note: a") {
		t.Fatalf("sanitised table:\n%s", res.Out)
	}
}
