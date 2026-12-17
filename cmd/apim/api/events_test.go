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

package api

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/testutil"
)

const (
	pubQ  = "GET " + v2 + "/apis/api-1/events?page=1&perPage=10&types=PUBLISH_API"
	allQ  = "GET " + v2 + "/apis/api-1/events?page=1&perPage=10"
	twoEv = "e-2"
)

func deploymentsRoutes() map[string][]reply {
	return map[string][]reply{
		pubQ: ok(page(publishEvent("e-2", "2", "release 2"), publishEvent("e-1", "1", ""))),
	}
}

func TestDeploymentsTableGolden(t *testing.T) {
	tc, _ := newTC(t, deploymentsRoutes(), "table")

	if err := testutil.Execute(newDeploymentsCmd(tc.Factory), "api-1"); err != nil {
		t.Fatal(err)
	}

	testutil.Golden(t, filepath.Join("testdata", "deployments.table.golden"), tc.Out.Bytes())

	if e := stderrOf(tc); !strings.Contains(e, "gctl apim api rollback api-1 --to <ID> --dry-run") {
		t.Errorf("no rollback hint: %q", e)
	}
}

func TestDeploymentsJSONNeverShowsPayload(t *testing.T) {
	tc, _ := newTC(t, deploymentsRoutes(), "json")

	if err := testutil.Execute(newDeploymentsCmd(tc.Factory), "api-1"); err != nil {
		t.Fatal(err)
	}

	testutil.Golden(t, filepath.Join("testdata", "deployments.json.golden"), tc.Out.Bytes())

	if strings.Contains(tc.Out.String(), "SECRET-PAYLOAD") || strings.Contains(tc.Out.String(), "payload") {
		t.Fatal("the payload was printed")
	}
}

func TestDeploymentsAllIsAnArray(t *testing.T) {
	tc, r := newTC(t, deploymentsRoutes(), "json")

	if err := testutil.Execute(newDeploymentsCmd(tc.Factory), "api-1", "--all"); err != nil {
		t.Fatal(err)
	}

	var arr []map[string]any
	if err := json.Unmarshal(tc.Out.Bytes(), &arr); err != nil || len(arr) != 2 {
		t.Fatalf("--all output: %s", tc.Out.String())
	}

	if r.count("GET ") != 1 {
		t.Errorf("calls = %v", r.calls)
	}

	tc, _ = newTC(t, deploymentsRoutes(), "table")
	if err := testutil.Execute(newDeploymentsCmd(tc.Factory), "api-1", "--all"); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(tc.Out.String(), "release 2") || !strings.Contains(stderrOf(tc), "Showing 2 results.") {
		t.Errorf("table --all: %q / %q", tc.Out.String(), stderrOf(tc))
	}
}

func TestEventsTableAndFilters(t *testing.T) {
	start := `{"id":"e-3","type":"START_API","createdAt":"2026-12-01T11:00:00Z","properties":{"USER":"u-9"},"payload":"x"}`
	tc, r := newTC(t, map[string][]reply{
		allQ: ok(page(start, publishEvent(twoEv, "2", "release 2"))),
		"GET " + v2 + "/apis/api-1/events?from=5&page=2&perPage=3&to=9&types=START_API%2CSTOP_API": ok(page()),
	}, "table")

	if err := testutil.Execute(newEventsCmd(tc.Factory), "api-1"); err != nil {
		t.Fatal(err)
	}

	testutil.Golden(t, filepath.Join("testdata", "events.table.golden"), tc.Out.Bytes())

	tc.Out.Reset()

	err := testutil.Execute(newEventsCmd(tc.Factory), "api-1", "--type", "START_API", "--type", "STOP_API",
		"--from", "5", "--to", "9", "--page", "2", "--per-page", "3")
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(tc.Out.String(), "No results found.") || r.count("GET ") != 2 {
		t.Errorf("filtered: %q, calls %v", tc.Out.String(), r.calls)
	}
}

func TestEventsErrors(t *testing.T) {
	tc, _ := newTC(t, map[string][]reply{allQ: {{status: 404, body: "api not found"}}}, "table")

	if err := testutil.Execute(newEventsCmd(tc.Factory), "api-1"); exitCode(err) != 5 {
		t.Errorf("404: %v", err)
	}

	tc, _ = newTC(t, map[string][]reply{allQ: {{status: 500, body: "boom"}}}, "table")
	if err := testutil.Execute(newEventsCmd(tc.Factory), "api-1", "--all"); err == nil {
		t.Error("--all with a 500: no error")
	}

	tc, _ = newTC(t, nil, "table")
	if err := testutil.Execute(newEventsCmd(tc.Factory), "api-1", "--per-page", "0"); err == nil {
		t.Error("--per-page 0: no error")
	}

	tc, _ = newTC(t, nil, "xml")
	if err := testutil.Execute(newEventsCmd(tc.Factory), "api-1"); err == nil {
		t.Error("-o xml: no error")
	}

	tc, _ = newTC(t, nil, "table")
	tc.Factory.Resolved = nil

	if err := testutil.Execute(newEventsCmd(tc.Factory), "api-1"); err == nil || !strings.Contains(err.Error(), "no context") {
		t.Errorf("no context: %v", err)
	}
}

func TestEventColumnsFallBackToUserID(t *testing.T) {
	ev := map[string]any{"properties": map[string]any{"USER": "u-9"}}
	if got := eventUser(ev); got != "u-9" {
		t.Errorf("eventUser = %q", got)
	}

	if eventProperty("not a map", "X") != "" || eventUser("x") != "" {
		t.Error("non-map items must give empty cells")
	}
}
