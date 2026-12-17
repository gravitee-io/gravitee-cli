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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/observe/leaf/leaftest"
	"gravitee.io/gctl/internal/testutil"
)

func writeFile(t *testing.T, body string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "body.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

const dashboard = `{"id":"dash-1","title":"t1","module":"aim","version":1,"widgets":[],"filters":[],"timeRange":{"type":"relative","period":"24h"}}`

// notFound is the GET answer before the create.
const notFound = `{"message":"Dashboard not found","http_status":404}`

// dashboardServer answers the existence GET with 404 (one per run), the
// POST, and the read-back GET with the dashboard.
func dashboardServer() *leaftest.Server {
	return leaftest.New(
		leaftest.R("POST", gRE+"/dashboards$", dashboard),
		leaftest.Route{Method: "GET", Pattern: gRE + "/dashboards/dash-1$", Bodies: []string{notFound, dashboard}, Statuses: []int{404, 0}},
	)
}

// TestDashboardCreate: --dry-run plans without a mutating call, the token
// confirms the same plan, the run reports the read-back (05 §4.2 Read-back).
func TestDashboardCreate(t *testing.T) {
	file := writeFile(t, `{"id":"dash-1","title":"t1"}`)

	// Two existence GETs (the dry run and the run) answer 404.
	s := leaftest.New(
		leaftest.R("POST", gRE+"/dashboards$", dashboard),
		leaftest.Route{Method: "GET", Pattern: gRE + "/dashboards/dash-1$", Bodies: []string{notFound, notFound, dashboard}, Statuses: []int{404, 404, 0}},
	)
	tok, plan := leaftest.Token(t, s, "", "observe", "dashboard", "create", "-f", file)

	if len(s.Mutating()) != 0 || plan["tier"] != "write" {
		t.Fatalf("dry run made %v, tier %v", s.Mutating(), plan["tier"])
	}

	r := leaftest.Run(t, s, "", false, "observe", "dashboard", "create", "-f", file, "--confirm", tok, "-o", "json")
	if r.Err != nil {
		t.Fatalf("%v %s", r.Err, r.Stderr)
	}

	if got := s.Mutating(); len(got) != 1 || got[0] != "POST "+g+"/dashboards" {
		t.Fatalf("mutating calls = %v", got)
	}

	body := s.LastBody(t)
	if body["module"] != "aim" || body["timeRange"] == nil || body["widgets"] == nil {
		t.Fatalf("defaults not filled: %v", body)
	}

	out := leaftest.JSON(t, r)
	if out["id"] != "dash-1" || out["status"] != "created" || out["title"] != "t1" {
		t.Fatalf("result = %v", out)
	}

	testutil.Golden(t, "testdata/dashboard.create.golden.json", []byte(r.Stdout))

	// A write needs no token on an unprotected context; it does on a
	// protected one, and --yes is refused without a terminal.
	s = dashboardServer()
	if r = leaftest.Run(t, s, "", false, "observe", "dashboard", "create", "-f", file, "-o", "json"); r.Err != nil {
		t.Fatalf("unprotected write: %v", r.Err)
	}

	for _, extra := range [][]string{{}, {"--yes"}} {
		s = dashboardServer()
		r = leaftest.Run(t, s, "", true, append([]string{"observe", "dashboard", "create", "-f", file}, extra...)...)

		if r.Code() != 2 || len(s.Mutating()) != 0 {
			t.Fatalf("protected %v: exit %d, mutating %v", extra, r.Code(), s.Mutating())
		}
	}
}

func TestDashboardCreateDerivesAStableID(t *testing.T) {
	file := writeFile(t, `{"title":"t1"}`)

	_, p1 := leaftest.Token(t, dashboardServer(), "", "observe", "dashboard", "create", "-f", file)
	_, p2 := leaftest.Token(t, dashboardServer(), "", "observe", "dashboard", "create", "-f", file)

	itemID := func(plan map[string]any) string {
		items, _ := plan["items"].([]any)
		first, _ := items[0].(map[string]any)
		id, _ := first["id"].(string)

		return id
	}

	id1, id2 := itemID(p1), itemID(p2)
	if id1 != id2 || len(id1) != 36 {
		t.Fatalf("ids %v and %v", id1, id2)
	}
}

func TestDashboardCreateReadBackMismatchIsExit6(t *testing.T) {
	s := leaftest.New(
		leaftest.R("POST", "dashboards$", dashboard),
		leaftest.Route{Method: "GET", Pattern: "dashboards/dash-1$", Bodies: []string{notFound, `{"id":"dash-1","title":"someone else's","module":"aim"}`}, Statuses: []int{404, 0}},
	)

	r := leaftest.Run(t, s, "", false, "observe", "dashboard", "create", "-f", writeFile(t, `{"id":"dash-1","title":"t1"}`))
	if r.Code() != 6 {
		t.Fatalf("exit %d, want 6", r.Code())
	}
}

func TestDashboardCreateRefusals(t *testing.T) {
	for _, body := range []string{`{"description":"no title"}`, `[1,2]`, `not json: [`} {
		s := leaftest.New()
		if r := leaftest.Run(t, s, "", false, "observe", "dashboard", "create", "-f", writeFile(t, body)); r.Code() != 2 || len(s.Calls()) != 0 {
			t.Errorf("%s: exit %d, calls %v", body, r.Code(), s.Strings())
		}
	}

	s := leaftest.New()
	if r := leaftest.Run(t, s, "", false, "observe", "dashboard", "create"); r.Code() != 2 || len(s.Calls()) != 0 {
		t.Errorf("no -f: exit %d", r.Code())
	}
}

// TestDashboardDelete: dangerous; without a token only the plan's GET is
// made; with it the DELETE is verified by a 404 (05 §4.2 Refusal, Read-back).
func TestDashboardDelete(t *testing.T) {
	gone := leaftest.Route{Method: "GET", Pattern: "dashboards/dash-1$", Status: 0, Bodies: []string{dashboard}}

	s := leaftest.New(gone, leaftest.R("DELETE", "dashboards/dash-1$", ``))
	if r := leaftest.Run(t, s, "", false, "observe", "dashboard", "delete", "dash-1", "--yes"); r.Code() != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("no token: exit %d, mutating %v", r.Code(), s.Mutating())
	}

	tok, plan := leaftest.Token(t, s, "", "observe", "dashboard", "delete", "dash-1")
	if plan["tier"] != "dangerous" {
		t.Fatalf("tier = %v", plan["tier"])
	}

	// After the DELETE the GET answers 404.
	s = leaftest.New(
		leaftest.Route{Method: "GET", Pattern: "dashboards/dash-1$", Status: 0, Bodies: []string{dashboard}},
		leaftest.R("DELETE", "dashboards/dash-1$", ``),
	)
	s2 := &deleteThen404{Server: s}

	r := leaftest.Run(t, s2, "", false, "observe", "dashboard", "delete", "dash-1", "--confirm", tok, "-o", "json")
	if r.Err != nil {
		t.Fatalf("%v %s", r.Err, r.Stderr)
	}

	if out := leaftest.JSON(t, r); out["status"] != "deleted" {
		t.Fatalf("result = %v", out)
	}

	// Still there after the DELETE: exit 6.
	s = leaftest.New(leaftest.R("GET", "dashboards/dash-1$", dashboard), leaftest.R("DELETE", "dashboards/dash-1$", ``))
	if r = leaftest.Run(t, s, "", false, "observe", "dashboard", "delete", "dash-1", "--confirm", tok); r.Code() != 6 {
		t.Fatalf("still there: exit %d (%v)", r.Code(), r.Err)
	}

	// A stale token (the dashboard changed) is refused before the DELETE.
	s = leaftest.New(leaftest.R("GET", "dashboards/dash-1$", strings.Replace(dashboard, `"version":1`, `"version":2`, 1)))
	if r = leaftest.Run(t, s, "", false, "observe", "dashboard", "delete", "dash-1", "--confirm", tok); r.Code() != 6 || len(s.Mutating()) != 0 {
		t.Fatalf("stale token: exit %d, mutating %v", r.Code(), s.Mutating())
	}
}

// deleteThen404 answers GETs with 404 once a DELETE went through.
type deleteThen404 struct {
	*leaftest.Server
	deleted bool
}

func (d *deleteThen404) Get(path string) ([]byte, error) {
	if d.deleted {
		return leaftest.New().Get(path)
	}

	return d.Server.Get(path)
}

func (d *deleteThen404) Delete(path string) error {
	err := d.Server.Delete(path)
	d.deleted = err == nil

	return err
}

const metric = `{"name":"custom.actor","rawKey":"keyword_actor","valueType":"KEYWORD","label":"Actor","exposed":true}`

func TestMetricWrites(t *testing.T) {
	// Declare: the existence GET (404), the POST, then the read-back GET.
	s := leaftest.New(leaftest.R("POST", "metric-definitions$", metric),
		leaftest.Route{Method: "GET", Pattern: "record", Bodies: []string{notFound, metric}, Statuses: []int{404, 0}})

	r := leaftest.Run(t, s, "", false, "observe", "metric", "declare", "-f", writeFile(t, `{"name":"custom.actor","label":"Actor"}`), "-o", "json")
	if r.Err != nil || leaftest.JSON(t, r)["status"] != "declared" {
		t.Fatalf("declare: %v %s", r.Err, r.Stdout)
	}

	if got := s.Strings(); got[1] != "POST "+g+"/metric-definitions" || got[2] != "GET "+g+"/metric-definitions/record?name=custom.actor" {
		t.Fatalf("calls = %v", got)
	}

	// Update with the same values: zero PUTs (idempotent second run).
	s = leaftest.New(leaftest.R("GET", "record", metric), leaftest.R("PUT", "record", metric))

	r = leaftest.Run(t, s, "", false, "observe", "metric", "update", "custom.actor", "-f", writeFile(t, `{"label":"Actor"}`), "-o", "json")
	if r.Err != nil || len(s.Mutating()) != 0 || leaftest.JSON(t, r)["status"] != "unchanged" {
		t.Fatalf("no-op update: %v, mutating %v, %s", r.Err, s.Mutating(), r.Stdout)
	}

	// A real change: one PUT with the merged record.
	changed := strings.Replace(metric, `"Actor"`, `"Who"`, 1)
	s = leaftest.New(leaftest.Route{Method: "GET", Pattern: "record", Bodies: []string{metric, changed}}, leaftest.R("PUT", "record", changed))

	r = leaftest.Run(t, s, "", false, "observe", "metric", "update", "custom.actor", "-f", writeFile(t, `{"label":"Who"}`), "-o", "json")
	if r.Err != nil || len(s.Mutating()) != 1 {
		t.Fatalf("update: %v, mutating %v", r.Err, s.Mutating())
	}

	// The PUT carries only the writable fields (the server refuses name,
	// rawKey and valueType, SB-OBS-3b), merged: label and exposed.
	if b := s.LastBody(t); b["label"] != "Who" || b["exposed"] != true || len(b) != 2 {
		t.Fatalf("PUT body = %v", b)
	}

	// Delete is dangerous.
	s = leaftest.New(leaftest.R("GET", "record", metric), leaftest.R("DELETE", "record", ``))
	if r = leaftest.Run(t, s, "", false, "observe", "metric", "delete", "custom.actor"); r.Code() != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("delete without token: exit %d", r.Code())
	}
}
