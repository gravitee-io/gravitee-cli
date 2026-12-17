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
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Dashboard create and update compare every field
// with the server's defaults applied, create refuses keys the server drops,
// and a module the server rejects is exit 2.

// observeDashboardRaw is the raw GET of a run dashboard, decoded.
func observeDashboardRaw(t *testing.T, obsPath string) map[string]any {
	t.Helper()

	status, body := rawGet(t, obsPath)

	var raw map[string]any
	if status != http.StatusOK || json.Unmarshal(body, &raw) != nil {
		t.Fatalf("raw dashboard get: %d", status)
	}

	return raw
}

// observeDashboardEveryField runs on O12.3's dashboard, created from a file
// whose filter has no "editable" (the server stores editable false):
//   - the same id and title with another description is exit 6 naming
//     description, 0 POST, the stored dashboard unchanged (before: "exists");
//   - an update whose filters carry no "editable" is "updated" with 1 PUT
//     and the raw filter value read back (before: the PUT went through and
//     the leaf answered exit 6 on its own read-back, and a re-run PUT again);
//     its re-run is "unchanged" with 0 PUT;
//   - a create file with a key the server drops, a bad --module and a
//     list --module the server rejects are exit 2 with no request.
func observeDashboardEveryField(t *testing.T, id, obsPath string) {
	t.Helper()

	before := observeDashboardRaw(t, obsPath)

	other := observeFile(t, map[string]any{"id": id, "title": id, "description": "another description", "widgets": []any{},
		"filters": []any{map[string]any{"name": "API", "operator": "IN", "value": []any{}}}})

	r := observeRefusedRun(t, "O12.3", 6, []string{http.MethodPost, http.MethodPut}, "observe", "dashboard", "create", "-f", other)
	if !strings.Contains(r.Stderr, `"description"`) || !strings.Contains(r.Stderr, "dashboard update") {
		t.Fatalf("create with another description: the error names neither the field nor update: %q", firstLine(r.Stderr))
	}

	if after := observeDashboardRaw(t, obsPath); !observeJSONEqual(before, after) {
		t.Fatal("a refused create changed the dashboard")
	}

	patch := observeFile(t, map[string]any{"filters": []any{map[string]any{"name": "API", "operator": "IN", "value": []any{"dr-e2e-none"}}}})

	mark := len(requestsOf(t))
	if doc, _ := observeCLI(t, "O12.3", "observe", "dashboard", "update", id, "-f", patch); doc["status"] != "updated" {
		t.Fatalf("update of the filters: status %v", doc["status"])
	}

	if n := methodsSince(t, mark, http.MethodPut); n != 1 {
		t.Fatalf("update of the filters sent %d PUTs, want 1", n)
	}

	raw := observeDashboardRaw(t, obsPath)
	filters, _ := raw["filters"].([]any)

	first := map[string]any{}
	if len(filters) == 1 {
		first, _ = filters[0].(map[string]any)
	}

	if len(filters) != 1 || !observeJSONEqual(first["value"], []any{"dr-e2e-none"}) || first["editable"] != false {
		t.Fatalf("raw filters after the update: %d filters, editable %v", len(filters), first["editable"])
	}

	mark = len(requestsOf(t))
	if doc, _ := observeCLI(t, "O12.3", "observe", "dashboard", "update", id, "-f", patch); doc["status"] != "unchanged" {
		t.Fatalf("re-run of the filters update: status %v, want unchanged", doc["status"])
	}

	if n := methodsSince(t, mark, http.MethodPut); n != 0 {
		t.Fatalf("re-run of the filters update sent %d PUTs", n)
	}

	dropped := observeFile(t, map[string]any{"id": id + "x", "title": id + "x", "widget": []any{}})
	observeRefusedRun(t, "O12.3", 2, nil, "observe", "dashboard", "create", "-f", dropped)
	clean := observeFile(t, map[string]any{"id": id + "x", "title": id + "x"})
	observeRefusedRun(t, "O12.3", 2, nil, "observe", "dashboard", "create", "-f", clean, "--module", "Not_A_Module")
	observeRefusedRun(t, "O12.3", 2, nil, "observe", "dashboard", "list", "--module", "BOGUS")
}

// observeDashboardListedUnfiltered: list without --module holds the run
// dashboard once and agrees with the raw unfiltered list (ids, page 1).
func observeDashboardListedUnfiltered(t *testing.T, id string) {
	t.Helper()

	doc, _ := observeCLI(t, "O12.3", "observe", "dashboard", "list", "--all")

	n := 0

	for _, it := range listData(doc) {
		if it["id"] == id {
			n++
		}
	}

	if n != 1 {
		t.Fatalf("dashboard list (no module) --all holds the run dashboard %d times, want 1", n)
	}

	cli, _ := observeCLI(t, "O12.3", "observe", "dashboard", "list", "--per-page", "100")
	raw := observeRaw(t, http.MethodGet, gammaBase+"/observability/dashboards?page=1&perPage=100", nil)

	ids := func(items []map[string]any) []any {
		out := make([]any, 0, len(items))
		for _, it := range items {
			out = append(out, it["id"])
		}

		return out
	}

	if !observeJSONEqual(ids(listData(cli)), ids(observeItems(raw))) {
		t.Fatal("dashboard list ids differ from the raw list")
	}
}

// observeResolveTable: filter resolve's table has one row per id sent; the
// label of a known API equals the raw POST's, an id the server leaves out
// reads "-" and is counted in the stderr warning (control: the raw answer
// has no label for it); a body the server refuses ("values") is exit 2 with
// no request.
func observeResolveTable(t *testing.T, obs, apiID string) {
	t.Helper()

	unknown := runPrefix() + "no-such-api"
	body := map[string]any{"entries": []any{map[string]any{"filterName": "API", "ids": []any{apiID, unknown}}}}

	raw := observeRaw(t, http.MethodPost, obs+"/filters/resolve", body)
	entries, _ := raw["entries"].([]any)

	labels := map[string]any{}
	if len(entries) == 1 {
		first, _ := entries[0].(map[string]any)
		labels, _ = first["labels"].(map[string]any)
	}

	if _, has := labels[unknown]; has || labels[apiID] == nil {
		t.Fatalf("control: the raw resolve labels %d of the 2 ids (want the known one only)", len(labels))
	}

	r := runCLI(t, "O12.12", CLIOpts{}, "gctl", "ai", "observe", "filter", "resolve", "-f", observeFile(t, body))
	if r.Code != 0 {
		t.Fatalf("filter resolve table: exit %d", r.Code)
	}

	observeCleanText(t, r)

	lines := strings.Split(strings.TrimSpace(r.Stdout), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "FILTER") || !strings.Contains(lines[1], apiID) ||
		!strings.HasSuffix(strings.TrimSpace(lines[1]), fmt.Sprint(labels[apiID])) ||
		!strings.Contains(lines[2], unknown) || !strings.HasSuffix(strings.TrimSpace(lines[2]), " -") ||
		!strings.Contains(r.Stderr, "1 of 2 ids have no label") {
		t.Fatalf("filter resolve table: %d lines, warning %v", len(lines), strings.Contains(r.Stderr, "1 of 2 ids have no label"))
	}

	bad := observeFile(t, map[string]any{"entries": []any{map[string]any{"filterName": "API", "values": []any{apiID}}}})
	observeRefusedRun(t, "O12.12", 2, nil, "observe", "filter", "resolve", "-f", bad)
}

// observeLogMessagesUnknown: log messages of a request id no log has. Control:
// the raw messages GET answers 200 with no message and the raw log GET 404.
// The CLI is exit 5 with a hint after exactly those 2 GETs (before: exit 0,
// an empty list, indistinguishable from a request without messages).
func observeLogMessagesUnknown(t *testing.T, obs, api string) {
	t.Helper()

	id := runPrefix() + "no-such-request"
	q := "?apiId=" + url.QueryEscape(api)

	if got := total(observeBytes(observeRaw(t, http.MethodGet, obs+"/logs/"+url.PathEscape(id)+"/messages"+q+"&page=1&perPage=10", nil))); got != "0" {
		t.Fatalf("control: raw messages of an unknown request total %s, want 0", got)
	}

	if status, _ := rawGet(t, obs+"/logs/"+url.PathEscape(id)+q); status != http.StatusNotFound {
		t.Fatalf("control: raw log of an unknown request %d, want 404", status)
	}

	mark := len(requestsOf(t))

	r := observeRefusedRun(t, "O12.12", 5, []string{http.MethodPost, http.MethodPut, http.MethodDelete}, "observe", "log", "messages", id, "--api", api)
	if !strings.Contains(r.Stderr, "observe logs --api") {
		t.Fatalf("log messages of an unknown request: no hint naming observe logs: %q", firstLine(r.Stderr))
	}

	if n := methodsSince(t, mark, http.MethodGet); n != 2 {
		t.Fatalf("log messages of an unknown request sent %d GETs, want 2", n)
	}
}
