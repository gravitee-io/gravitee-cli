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
	"net/http"
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/observe/leaf/leaftest"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/testutil"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// dashV3 is a dashboard as the server returns it (SB-OBS-2 keys).
const dashV3 = `{"id":"dash-1","module":"aim","title":"t1","description":"d1","filters":[],` +
	`"timeRange":{"type":"relative","period":"24h"},"widgets":[],"version":3,"createdAt":1,"updatedAt":2}`

// TestDashboardUpdateAgainstTheFake drives the leaf over HTTP against
// gammafake, whose dashboards PUT needs If-Match (428 without it, 412 when
// stale, as SB-OBS-2 saw live): create → update → the same update again is
// "unchanged" with no PUT → get shows the new title.
func TestDashboardUpdateAgainstTheFake(t *testing.T) {
	fake := gammafake.New(t)
	c := client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken})

	r := leaftest.Run(t, c, "", false, "observe", "dashboard", "create", "-f", writeFile(t, `{"id":"dash-1","title":"t1"}`), "-o", "json")
	if r.Err != nil {
		t.Fatalf("create: %v %s", r.Err, r.Stderr)
	}

	patch := writeFile(t, `{"title":"t2","description":"after"}`)

	r = leaftest.Run(t, c, "", false, "observe", "dashboard", "update", "dash-1", "-f", patch, "-o", "json")
	if r.Err != nil {
		t.Fatalf("update: %v %s", r.Err, r.Stderr)
	}

	out := leaftest.JSON(t, r)
	if out["status"] != "updated" || out["title"] != "t2" || out["module"] != "aim" {
		t.Fatalf("update result = %v", out)
	}

	puts := 0

	for _, req := range fake.MutatingRequests() {
		if req.Method == http.MethodPut {
			puts++
		}
	}

	if puts != 1 {
		t.Fatalf("PUTs = %d, want 1", puts)
	}

	// The same patch again changes nothing: no request is made.
	r = leaftest.Run(t, c, "", false, "observe", "dashboard", "update", "dash-1", "-f", patch, "-o", "json")
	if r.Err != nil || leaftest.JSON(t, r)["status"] != "unchanged" || len(fake.MutatingRequests()) != 2 {
		t.Fatalf("second update: %v, mutating %v", r.Err, fake.MutatingRequests())
	}

	r = leaftest.Run(t, c, "", false, "observe", "dashboard", "get", "dash-1", "-o", "json")
	if got := leaftest.JSON(t, r); got["title"] != "t2" || got["description"] != "after" {
		t.Fatalf("get after update = %v", got)
	}
}

// TestDashboardUpdatePlanAndBody: the dry run plans write with the If-Match
// version and makes no mutating call; the PUT sends only the writable
// fields, merged; the read-back is reported.
func TestDashboardUpdatePlanAndBody(t *testing.T) {
	changed := strings.Replace(strings.Replace(dashV3, `"t1"`, `"t9"`, 1), `"version":3`, `"version":4`, 1)
	s := leaftest.New(
		leaftest.Route{Method: "GET", Pattern: "dashboards/dash-1$", Bodies: []string{dashV3, dashV3, changed}},
		leaftest.R("PUT", "dashboards/dash-1$", changed),
	)
	patch := writeFile(t, `{"title":"t9","id":"dash-1","version":3}`)

	tok, plan := leaftest.Token(t, s, "", "observe", "dashboard", "update", "dash-1", "-f", patch)
	if plan["tier"] != "write" || len(s.Mutating()) != 0 {
		t.Fatalf("plan tier %v, mutating %v", plan["tier"], s.Mutating())
	}

	items, _ := plan["items"].([]any)
	first, _ := items[0].(map[string]any)

	desc, _ := first["description"].(string)
	if first["method"] != "PUT" || !strings.Contains(desc, "If-Match version 3") {
		t.Fatalf("plan item = %v", first)
	}

	r := leaftest.Run(t, s, "", false, "observe", "dashboard", "update", "dash-1", "-f", patch, "--confirm", tok, "-o", "json")
	if r.Err != nil {
		t.Fatalf("%v %s", r.Err, r.Stderr)
	}

	body := s.LastBody(t)
	for _, k := range []string{"id", "module", "version", "createdAt", "updatedAt"} {
		if _, sent := body[k]; sent {
			t.Fatalf("read-only %q sent: %v", k, body)
		}
	}

	if body["title"] != "t9" || body["description"] != "d1" || body["timeRange"] == nil || len(body) != 5 {
		t.Fatalf("PUT body = %v", body)
	}

	out := leaftest.JSON(t, r)
	if out["status"] != "updated" || out["title"] != "t9" {
		t.Fatalf("result = %v", out)
	}

	testutil.Golden(t, "testdata/dashboard.update.golden.json", []byte(r.Stdout))

	// On a protected context the write needs its token (and --yes is
	// refused without a terminal).
	for _, extra := range [][]string{{}, {"--yes"}} {
		s = leaftest.New(leaftest.R("GET", "dashboards/dash-1$", dashV3), leaftest.R("PUT", "dashboards/dash-1$", changed))

		r = leaftest.Run(t, s, "", true, append([]string{"observe", "dashboard", "update", "dash-1", "-f", patch}, extra...)...)
		if r.Code() != 2 || len(s.Mutating()) != 0 {
			t.Fatalf("protected %v: exit %d, mutating %v", extra, r.Code(), s.Mutating())
		}
	}
}

// TestDashboardUpdateConflictsAndRefusals covers the exits: a stale version
// (412) and a read-back that differs are 6; a module change, an unknown
// key, a cleared title, a mask and a bad id are 2 before any mutating call;
// an absent dashboard is 5; a GET without a version is 6.
func TestDashboardUpdateConflictsAndRefusals(t *testing.T) {
	get := leaftest.R("GET", "dashboards/dash-1$", dashV3)

	s := leaftest.New(get, leaftest.E("PUT", "dashboards/dash-1$", 412, `{"message":"modified","http_status":412,"currentVersion":4}`))
	if r := leaftest.Run(t, s, "", false, "observe", "dashboard", "update", "dash-1", "-f", writeFile(t, `{"title":"t2"}`)); r.Code() != 6 {
		t.Fatalf("412: exit %d (%v)", r.Code(), r.Err)
	}

	s = leaftest.New(get, leaftest.E("PUT", "dashboards/dash-1$", 400, `{"message":"bad","http_status":400}`))
	if r := leaftest.Run(t, s, "", false, "observe", "dashboard", "update", "dash-1", "-f", writeFile(t, `{"title":"t2"}`)); r.Code() != 7 {
		t.Fatalf("400: exit %d (%v)", r.Code(), r.Err)
	}

	s = leaftest.New(get, leaftest.R("PUT", "dashboards/dash-1$", dashV3))
	if r := leaftest.Run(t, s, "", false, "observe", "dashboard", "update", "dash-1", "-f", writeFile(t, `{"title":"t2"}`)); r.Code() != 6 {
		t.Fatalf("read-back mismatch: exit %d (%v)", r.Code(), r.Err)
	}

	for name, body := range map[string]string{
		"module":  `{"module":"edge"}`,
		"unknown": `{"titel":"t2"}`,
		"title":   `{"title":""}`,
		"mask":    `{"description":"********"}`,
	} {
		s = leaftest.New(get, leaftest.R("PUT", "dashboards/dash-1$", dashV3))
		if r := leaftest.Run(t, s, "", false, "observe", "dashboard", "update", "dash-1", "-f", writeFile(t, body)); r.Code() != 2 || len(s.Mutating()) != 0 {
			t.Errorf("%s: exit %d, mutating %v", name, r.Code(), s.Mutating())
		}
	}

	// The same module is accepted (and not sent).
	s = leaftest.New(get)
	if r := leaftest.Run(t, s, "", false, "observe", "dashboard", "update", "dash-1", "-f", writeFile(t, `{"module":"aim"}`), "-o", "json"); r.Err != nil || len(s.Mutating()) != 0 {
		t.Fatalf("same module: %v, mutating %v", r.Err, s.Mutating())
	}

	s = leaftest.New()
	if r := leaftest.Run(t, s, "", false, "observe", "dashboard", "update", "../x", "-f", writeFile(t, `{"title":"t2"}`)); r.Code() != 2 || len(s.Calls()) != 0 {
		t.Fatalf("bad id: exit %d, calls %v", r.Code(), s.Strings())
	}

	s = leaftest.New()
	if r := leaftest.Run(t, s, "", false, "observe", "dashboard", "update", "dash-1", "-f", writeFile(t, `{"title":"t2"}`)); r.Code() != 5 {
		t.Fatalf("absent: exit %d", r.Code())
	}

	s = leaftest.New(leaftest.R("GET", "dashboards/dash-1$", `{"id":"dash-1","title":"t1","module":"aim"}`))
	if r := leaftest.Run(t, s, "", false, "observe", "dashboard", "update", "dash-1", "-f", writeFile(t, `{"title":"t2"}`)); r.Code() != 6 || len(s.Mutating()) != 0 {
		t.Fatalf("no version: exit %d", r.Code())
	}

	s = leaftest.New(get)
	if r := leaftest.Run(t, s, "", false, "observe", "dashboard", "update", "dash-1"); r.Code() != 2 || len(s.Calls()) != 0 {
		t.Fatalf("no -f: exit %d", r.Code())
	}
}

// TestMetricDeclareIsIdempotent: a declared name with the same values is
// "exists" with no POST, other values exit 6, a field the server refuses
// (rawKey, valueType) exit 2 before any call.
func TestMetricDeclareIsIdempotent(t *testing.T) {
	file := writeFile(t, `{"name":"custom.actor","label":"Actor"}`)

	s := leaftest.New(leaftest.R("GET", "record", metric))
	if r := leaftest.Run(t, s, "", false, "observe", "metric", "declare", "-f", file, "-o", "json"); r.Err != nil || leaftest.JSON(t, r)["status"] != "exists" || len(s.Mutating()) != 0 {
		t.Fatalf("same values: %v, mutating %v", r.Err, s.Mutating())
	}

	s = leaftest.New(leaftest.R("GET", "record", metric))
	if r := leaftest.Run(t, s, "", false, "observe", "metric", "declare", "-f", writeFile(t, `{"name":"custom.actor","label":"Other"}`)); r.Code() != 6 || len(s.Mutating()) != 0 {
		t.Fatalf("other values: exit %d, mutating %v", r.Code(), s.Mutating())
	}

	for _, body := range []string{`{"name":"custom.actor","rawKey":"x"}`, `{"name":"custom.actor","valueType":"LONG"}`, `{"label":"no name"}`} {
		s = leaftest.New()
		if r := leaftest.Run(t, s, "", false, "observe", "metric", "declare", "-f", writeFile(t, body)); r.Code() != 2 || len(s.Calls()) != 0 {
			t.Errorf("%s: exit %d, calls %v", body, r.Code(), s.Strings())
		}
	}

	// A dry run of a new name plans write and makes no mutating call.
	s = leaftest.New(leaftest.E("GET", "record", 404, notFound))
	if _, plan := leaftest.Token(t, s, "", "observe", "metric", "declare", "-f", file); plan["tier"] != "write" || len(s.Mutating()) != 0 {
		t.Fatalf("dry run: tier %v, mutating %v", plan["tier"], s.Mutating())
	}
}

// TestMetricUpdateSendsTheMergedWritableFields: the PUT is a full replace on
// the server, so it always carries the current label when only exposed
// changes; read-only keys of the GET shape are accepted and never sent;
// an unknown key exits 2 before any call.
func TestMetricUpdateSendsTheMergedWritableFields(t *testing.T) {
	hidden := strings.Replace(metric, `"exposed":true`, `"exposed":false`, 1)
	s := leaftest.New(leaftest.Route{Method: "GET", Pattern: "record", Bodies: []string{metric, hidden}}, leaftest.R("PUT", "record", hidden))

	r := leaftest.Run(t, s, "", false, "observe", "metric", "update", "custom.actor", "-f", writeFile(t, `{"exposed":false,"name":"custom.actor","valueType":"KEYWORD"}`), "-o", "json")
	if r.Err != nil {
		t.Fatalf("%v %s", r.Err, r.Stderr)
	}

	if b := s.LastBody(t); b["label"] != "Actor" || b["exposed"] != false || len(b) != 2 {
		t.Fatalf("PUT body = %v", b)
	}

	s = leaftest.New(leaftest.R("GET", "record", metric))
	if r = leaftest.Run(t, s, "", false, "observe", "metric", "update", "custom.actor", "-f", writeFile(t, `{"lable":"x"}`)); r.Code() != 2 || len(s.Calls()) != 0 {
		t.Fatalf("unknown key: exit %d, calls %v", r.Code(), s.Strings())
	}
}

// TestDashboardLifeCycleAgainstTheFake drives create (id derived from the
// file) → the same file again is "exists" with no POST → list and get find
// it → delete refused without a token → confirmed delete → a second delete
// is exit 5 from its before-read with no DELETE.
func TestDashboardLifeCycleAgainstTheFake(t *testing.T) {
	fake := gammafake.New(t)
	c := client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken})
	file := writeFile(t, `{"title":"derived","description":"no id in the file"}`)

	r := leaftest.Run(t, c, "", false, "observe", "dashboard", "create", "-f", file, "-o", "json")
	if r.Err != nil {
		t.Fatalf("create: %v %s", r.Err, r.Stderr)
	}

	out := leaftest.JSON(t, r)
	id, _ := out["id"].(string)

	if out["status"] != "created" || len(id) != 36 || out["title"] != "derived" {
		t.Fatalf("create result = %v", out)
	}

	r = leaftest.Run(t, c, "", false, "observe", "dashboard", "create", "-f", file, "-o", "json")
	if got := leaftest.JSON(t, r); r.Err != nil || got["status"] != "exists" || got["id"] != id || len(fake.MutatingRequests()) != 1 {
		t.Fatalf("second create: %v %v, mutating %v", r.Err, got, fake.MutatingRequests())
	}

	r = leaftest.Run(t, c, "", false, "observe", "dashboard", "list", "--module", "aim", "-o", "json")
	if r.Err != nil || !strings.Contains(r.Stdout, `"id": "`+id+`"`) {
		t.Fatalf("list: %v, holds the id %v", r.Err, strings.Contains(r.Stdout, id))
	}

	r = leaftest.Run(t, c, "", false, "observe", "dashboard", "get", id, "-o", "json")
	if got := leaftest.JSON(t, r); got["title"] != "derived" || got["module"] != "aim" {
		t.Fatalf("get = %v", got)
	}

	if r = leaftest.Run(t, c, "", false, "observe", "dashboard", "delete", id); r.Code() != 2 || len(fake.MutatingRequests()) != 1 {
		t.Fatalf("delete without a token: exit %d, mutating %v", r.Code(), fake.MutatingRequests())
	}

	tok, plan := leaftest.Token(t, c, "", "observe", "dashboard", "delete", id)
	if plan["tier"] != "dangerous" {
		t.Fatalf("delete tier %v", plan["tier"])
	}

	r = leaftest.Run(t, c, "", false, "observe", "dashboard", "delete", id, "--confirm", tok, "-o", "json")
	if got := leaftest.JSON(t, r); r.Err != nil || got["status"] != "deleted" {
		t.Fatalf("delete: %v %v", r.Err, got)
	}

	if r = leaftest.Run(t, c, "", false, "observe", "dashboard", "delete", id, "--dry-run"); r.Code() != 5 || len(fake.MutatingRequests()) != 2 {
		t.Fatalf("second delete: exit %d, mutating %v", r.Code(), fake.MutatingRequests())
	}
}
