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
	"net/http"
	"net/url"
	"regexp"
	"testing"
)

// wp12 completion r1s4 helpers: the dashboard get/list read-backs and the
// create whose id the CLI derives from the file.

// wp12UUID is the shape of the id dashboard create derives from a file.
var wp12UUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// wp12DashboardGetMatchesRaw: dashboard get reports what a raw GET of the
// same dashboard holds (title, module, description, version).
func wp12DashboardGetMatchesRaw(t *testing.T, cli map[string]any, obsPath string) {
	t.Helper()

	status, body := rawGet(t, obsPath)

	var raw map[string]any
	if status != http.StatusOK || json.Unmarshal(body, &raw) != nil {
		t.Fatalf("raw get: %d", status)
	}

	for _, k := range []string{"id", "title", "module", "description", "version"} {
		if !wp12JSONEqual(cli[k], raw[k]) {
			t.Fatalf("dashboard get %s differs from the raw GET", k)
		}
	}
}

// wp12JSONEqual compares two decoded JSON values.
func wp12JSONEqual(a, b any) bool {
	x, err1 := json.Marshal(a)
	y, err2 := json.Marshal(b)

	return err1 == nil && err2 == nil && string(x) == string(y)
}

// wp12DashboardListed: dashboard list --module aim --all holds the id
// exactly once.
func wp12DashboardListed(t *testing.T, id string) {
	t.Helper()

	doc, _ := wp12CLI(t, "O12.3", "observe", "dashboard", "list", "--module", "aim", "--all")

	n := 0

	for _, it := range listData(doc) {
		if it["id"] == id {
			n++
		}
	}

	if n != 1 {
		t.Fatalf("dashboard list --all holds the run dashboard %d times, want 1", n)
	}
}

// wp12DashboardDerivedID: a file without an id. The dry run plans a UUID
// derived from the file, the same on a second dry run. The id carries no
// run prefix, so the fence cannot see it is this run's: the test registers
// it with the proxy only after a raw GET shows no dashboard holds it (the
// title, and so the derived id, is unique to the run). create → raw
// read-back → the same file again "exists" with 0 POST → delete (D) → raw
// 404 → a second delete exit 5 with 0 DELETE. The sweep finds a leftover
// by its run-prefixed title.
func wp12DashboardDerivedID(t *testing.T) {
	t.Helper()

	title := runPrefix() + "3"
	file := wp12File(t, map[string]any{"title": title, "description": "gctl ai e2e, id derived from the file; deleted by its run", "widgets": []any{}})

	plannedID := func() string {
		plan, _ := wp12CLI(t, "O12.3", "observe", "dashboard", "create", "-f", file, "--dry-run")
		items, _ := plan["items"].([]any)

		if len(items) != 1 {
			t.Fatalf("create plan: %d items, want 1", len(items))
		}

		first, _ := items[0].(map[string]any)
		id, _ := first["id"].(string)

		return id
	}

	id := plannedID()
	if !wp12UUID.MatchString(id) {
		t.Fatalf("planned id is not a derived UUID")
	}

	if again := plannedID(); again != id {
		t.Fatal("a second dry run planned another id")
	}

	obsPath := gammaBase + "/observability/dashboards/" + url.PathEscape(id)
	if status, _ := rawGet(t, obsPath); status != http.StatusNotFound {
		t.Fatalf("derived id already answers %d: not this run's, not touched", status)
	}

	proxy.Register(id)

	t.Cleanup(func() {
		if status, _ := rawGet(t, obsPath); status == http.StatusOK {
			code, _ := rawDoJSON(t, http.MethodDelete, obsPath, nil)
			t.Logf("cleanup delete: %d", code)
		}
	})

	mark := len(requestsOf(t))

	doc, _ := wp12CLI(t, "O12.3", "observe", "dashboard", "create", "-f", file)
	if doc["status"] != "created" || doc["id"] != id || doc["title"] != title {
		t.Fatalf("derived create: status %v, id matches %v", doc["status"], doc["id"] == id)
	}

	if n := methodsSince(t, mark, http.MethodPost); n != 1 {
		t.Fatalf("derived create sent %d POSTs, want 1", n)
	}

	status, body := rawGet(t, obsPath)

	var raw struct {
		ID     string `json:"id"`
		Title  string `json:"title"`
		Module string `json:"module"`
	}

	if status != http.StatusOK || json.Unmarshal(body, &raw) != nil || raw.ID != id || raw.Title != title || raw.Module != "aim" {
		t.Fatalf("raw read-back: %d, id matches %v, title matches %v, module %q", status, raw.ID == id, raw.Title == title, raw.Module)
	}

	wp12CreateExists(t, "O12.3", id, file, "observe", "dashboard", "create")

	token, tier := wp12Token(t, "O12.3", "observe", "dashboard", "delete", id)
	if tier != "dangerous" {
		t.Fatalf("delete tier %q", tier)
	}

	if doc, _ = wp12CLI(t, "O12.3", "observe", "dashboard", "delete", id, "--confirm", token); doc["status"] != "deleted" {
		t.Fatalf("delete result %v", doc["status"])
	}

	if status, _ = rawGet(t, obsPath); status != http.StatusNotFound {
		t.Fatalf("after delete: %d, want 404", status)
	}

	wp12DeleteAgain(t, "O12.3", "observe", "dashboard", "delete", id)
}
