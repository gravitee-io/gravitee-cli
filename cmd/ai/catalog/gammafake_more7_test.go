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
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// Completion r2 s7 over HTTP: the sync-run get table of the fake's
// synthetic run (two records) pages its records like live: a range hint,
// the next page, a page past the last; json stays the server document.
func TestCatalogR2S7SyncRunTableAgainstGammafake(t *testing.T) {
	srv := gammafake.New(t)
	c := client.NewHTTPClient(client.HTTPClientConfig{BaseURL: srv.URL, Token: gammafake.DefaultToken, Version: "test", Hardened: true})
	get := []string{"catalog", "sync-run", "get", "9a1c7e52-0000-4000-8000-0000000000b7", gammafake.AgentSyntheticRunID, "-o", "table"}

	for _, tc := range []struct {
		flags      []string
		rows, hint string
	}{
		{nil, "Sales assistant|Support assistant", "Showing records 1-2 of 2."},
		{[]string{"--per-page", "1"}, "Sales assistant", "Showing records 1-1 of 2. Read the next ones with --page 2."},
		{[]string{"--per-page", "1", "--page", "2"}, "Support assistant", "Showing records 2-2 of 2."},
		{[]string{"--page", "9"}, "", "Page 9 is past the last page of records: the run has 2 record(s), 20 per page."},
		{[]string{"--status", "unchanged"}, "Support assistant", "Showing records 1-1 of 1."},
		{[]string{"--q", "nothing-more7"}, "", ""},
	} {
		res := kt.RunClient(t, c, kt.Opts{}, append(get, tc.flags...)...)
		if res.Err != nil || !strings.Contains(res.Out, "counters.created: 1") || !strings.Contains(res.Out, "progress.agentsRead: 2") {
			t.Fatalf("%v: %v\n%s", tc.flags, res.Err, res.Out)
		}

		for _, name := range []string{"Sales assistant", "Support assistant"} {
			if want := strings.Contains(tc.rows, name); strings.Contains(res.Out, name) != want {
				t.Fatalf("%v: row %q shown %v, want %v\n%s", tc.flags, name, !want, want, res.Out)
			}
		}

		if tc.rows == "" && !strings.Contains(res.Out, "No agent records.") {
			t.Fatalf("%v: no records note\n%s", tc.flags, res.Out)
		}

		if strings.TrimSpace(res.Stderr) != tc.hint {
			t.Fatalf("%v: stderr %q, want %q", tc.flags, res.Stderr, tc.hint)
		}
	}

	if got := len(srv.MutatingRequests()); got != 0 {
		t.Fatalf("the reads wrote %d times", got)
	}
}
