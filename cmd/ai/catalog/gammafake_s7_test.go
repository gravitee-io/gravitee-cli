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
	"time"

	kt "gravitee.io/gctl/cmd/ai/agent/leafkit/leafkittest"
	"gravitee.io/gctl/cmd/ai/catalog"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// TestCatalogS7SyncRunLeavesAgainstGammafake drives catalog sync-run
// list|get over a real HTTP client against gammafake, whose sync runs keep
// the live rules (WP5-R7): every example; then an agent-provider source
// synced twice → list --source newest first, --status / --trigger / --q
// filters on both routes, get of each run (position, total, the same id
// back, records narrowed), an unknown run exit 5, a non-UUID run exit 7;
// after the source delete both reads exit 5. No read writes.
func TestCatalogS7SyncRunLeavesAgainstGammafake(t *testing.T) { //nolint:cyclop,funlen // one scenario, step by step
	defer catalog.SetPollInterval(time.Millisecond)()

	srv := gammafake.New(t)
	c := client.NewHTTPClient(client.HTTPClientConfig{BaseURL: srv.URL, Token: gammafake.DefaultToken, Version: "test", Hardened: true})

	// A source the fake does not hold: its runs list is empty and <runId>
	// reads the fake's synthetic run.
	examplesAgainstGammafake(t, c, []string{"sync-run list", "sync-run get"}, nil, "9a1c7e52-0000-4000-8000-0000000000a7", nil)

	src := confirmed(t, c, "created", "catalog", "source", "create", "--kind", "agent.provider.google-agent",
		"--definition-file", writeFile(t, "gp.yaml", "type: agent-provider\nname: fake-s7-runs\nproviderId: google-agent\n"))

	var runs []string

	for range 2 {
		res := kt.RunClient(t, c, kt.Opts{}, "catalog", "source", "sync", src, "--confirm",
			kt.TokenClient(t, c, kt.Opts{}, "catalog", "source", "sync", src))
		if res.Err != nil {
			t.Fatalf("sync: %v %s", res.Err, res.Out)
		}

		run, _ := kt.Doc(t, res.Out)["runId"].(string)
		runs = append(runs, run)
	}

	writes := len(srv.MutatingRequests())
	ids := func(args ...string) []string {
		t.Helper()

		res := kt.RunClient(t, c, kt.Opts{}, append([]string{"catalog", "sync-run", "list"}, append(args, "-o", "id")...)...)
		if res.Err != nil {
			t.Fatalf("sync-run list %v: %v", args, res.Err)
		}

		return strings.Fields(res.Out)
	}

	if got := ids("--source", src); len(got) != 2 || got[0] != runs[1] || got[1] != runs[0] {
		t.Fatalf("sync-run list --source: %v, want newest first %v", got, runs)
	}

	for _, c := range []struct {
		args []string
		want int
	}{
		{[]string{"--source", src, "--status", "failed"}, 2},
		{[]string{"--source", src, "--status", "success"}, 0},
		{[]string{"--source", src, "--trigger", "MANUAL"}, 2},
		{[]string{"--source", src, "--trigger", "scheduled"}, 0},
		{[]string{"--q", "FAKE-S7-RUNS"}, 2},
		{[]string{"--q", "FAKE-S7-RUNS", "--status", "running"}, 0},
		{[]string{"--source", src, "--q", "fail"}, 2},
	} {
		if got := ids(c.args...); len(got) != c.want {
			t.Fatalf("sync-run list %v: %d runs, want %d", c.args, len(got), c.want)
		}
	}

	for i, run := range runs {
		res := kt.RunClient(t, c, kt.Opts{}, "catalog", "sync-run", "get", src, strings.ToUpper(run), "--status", "created")
		doc := kt.Doc(t, res.Out)

		if res.Err != nil || doc["id"] != run || doc["position"] != float64(2-i) || doc["total"] != float64(2) {
			t.Fatalf("sync-run get %s: %v %s", run, res.Err, res.Out)
		}
	}

	for code, run := range map[int]string{5: "9a1c7e52-0000-4000-8000-00000000ffff", 7: "not-a-uuid"} {
		if res := kt.RunClient(t, c, kt.Opts{}, "catalog", "sync-run", "get", src, run); res.Code != code {
			t.Fatalf("sync-run get %s: exit %d, want %d", run, res.Code, code)
		}
	}

	if got := len(srv.MutatingRequests()); got != writes {
		t.Fatalf("the reads wrote %d times", got-writes)
	}

	confirmed(t, c, "deleted", "catalog", "source", "delete", src)

	for _, args := range [][]string{{"list", "--source", src}, {"get", src, runs[0]}} {
		if res := kt.RunClient(t, c, kt.Opts{}, append([]string{"catalog", "sync-run"}, args...)...); res.Code != 5 {
			t.Fatalf("sync-run %v after the delete: exit %d, want 5", args, res.Code)
		}
	}

	for _, r := range srv.Requests() {
		if !r.HasAuth {
			t.Fatalf("%s was sent without the bearer", r)
		}
	}
}
