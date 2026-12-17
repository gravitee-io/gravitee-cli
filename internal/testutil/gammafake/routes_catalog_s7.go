// Copyright (C) 2015 The Gravitee team (http://gravitee.io)
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package gammafake

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Sync-run reads of one fake (owner: wp5-agent), with the live 4.14.3 rules
// of spike WP5-R7:
//   - the environment list holds the runs of the fake's sources (newest
//     first, with sourceId, sourceName, sourceProvider) then the recorded
//     ones; q, status and sourceId combine; trigger is ignored there;
//   - a source's list takes q, status and trigger; a deleted source is a
//     404 {http_status, message};
//   - status names a run outcome (any case) or the answer is 400
//     {code: bad-request, message}; q is a substring, any case, of the
//     outcome as the console shows it, of the trigger and (environment list
//     only) of the source name;
//   - a run read narrows and pages only its agent records (q on agentName,
//     providerAgentId, reason; status on result; page, perPage up to 200);
//     an id that is not a UUID is a 400 {http_status, message}; an unknown
//     run of a known source a 404; a run of a source the fake does not hold
//     answers the synthetic run WP5SyntheticRunID with two records.

// WP5SyntheticRunID is the run the fake answers for a source it does not hold.
const WP5SyntheticRunID = "9a1c7e52-0000-4000-8000-0000000000bb"

var (
	wp5UUID        = regexp.MustCompile(`^(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	wp5RunOutcomes = []string{"RUNNING", "SUCCESS", "PARTIAL", "FAILED", "CANCELED"}
	wp5RecordKinds = []string{"CREATED", "UPDATED", "UNCHANGED", "SKIPPED", "FAILED"}
	wp5RunLabels   = map[string]string{
		"RUNNING": "In progress", "SUCCESS": "Success", "PARTIAL": "Partial", "FAILED": "Failed", "CANCELED": "Canceled",
	}
)

// wp5Enum checks a status filter; ok is false with the 400 answer.
func wp5Enum(value string, allowed []string) (string, Response, bool) {
	up := strings.ToUpper(strings.TrimSpace(value))
	if up == "" || slices.Contains(allowed, up) {
		return up, Response{}, true
	}

	return "", wp5Error(http.StatusBadRequest, "bad-request",
		"Unknown status "+value+"; expected one of "+strings.Join(allowed, ", ")), false
}

// wp5RunKeeps reports whether a run passes the list filters.
func wp5RunKeeps(run map[string]any, q url.Values, status string, withTrigger bool, sourceName string) bool {
	outcome, _ := run["outcome"].(string)
	trigger, _ := run["trigger"].(string)

	if status != "" && outcome != status {
		return false
	}

	if t := strings.TrimSpace(q.Get("trigger")); withTrigger && t != "" && !strings.EqualFold(trigger, t) {
		return false
	}

	if text := strings.ToLower(strings.TrimSpace(q.Get("q"))); text != "" {
		hay := strings.ToLower(wp5RunLabels[outcome] + "\x00" + trigger + "\x00" + sourceName)

		return strings.Contains(hay, text)
	}

	return true
}

func wp5RunPage(data []any) Response {
	return wp5JSON(http.StatusOK, map[string]any{"data": data, "pagination": map[string]any{"page": 1, "perPage": max(len(data), 20), "totalCount": len(data)}})
}

func (st *wp5SourceStore) runList(r *http.Request) Response {
	segs := split(r.URL.EscapedPath())
	id := segs[len(segs)-2]
	q := r.URL.Query()

	status, bad, ok := wp5Enum(q.Get("status"), wp5RunOutcomes)
	if !ok {
		return bad
	}

	st.mu.Lock()
	defer st.mu.Unlock()

	if st.gone[id] {
		return wp5Plain(http.StatusNotFound, "Catalog source not found.")
	}

	data := []any{}

	for i := len(st.runs[id]) - 1; i >= 0; i-- {
		if wp5RunKeeps(st.runs[id][i], q, status, true, "") {
			data = append(data, st.runs[id][i])
		}
	}

	return wp5RunPage(data)
}

// envRuns lists the runs of every source the fake holds, then the
// recorded runs.
func (st *wp5SourceStore) envRuns(r *http.Request) Response {
	q := r.URL.Query()

	status, bad, ok := wp5Enum(q.Get("status"), wp5RunOutcomes)
	if !ok {
		return bad
	}

	st.mu.Lock()
	defer st.mu.Unlock()

	data := []any{}
	keep := func(run map[string]any, sourceID, sourceName string) {
		if want := strings.TrimSpace(q.Get("sourceId")); want != "" && !strings.EqualFold(want, sourceID) {
			return
		}

		if wp5RunKeeps(run, q, status, false, sourceName) {
			data = append(data, run)
		}
	}

	for _, s := range st.all() {
		id, _ := s["id"].(string)
		for i := len(st.runs[id]) - 1; i >= 0; i-- {
			run := map[string]any{"sourceId": id, "sourceName": wp5Def(s, "name")}
			if p := wp5Def(s, "providerId"); p != "" {
				run["sourceProvider"] = p
			}

			for k, v := range st.runs[id][i] {
				run[k] = v
			}

			keep(run, id, wp5Def(s, "name"))
		}
	}

	for _, run := range wp5RecordedRuns() {
		id, _ := run["sourceId"].(string)
		name, _ := run["sourceName"].(string)
		keep(run, id, name)
	}

	return wp5RunPage(data)
}

// wp5RecordedRuns are the runs of the recorded environment list.
func wp5RecordedRuns() []map[string]any {
	resp, err := LoadFixture("aim.catalog.sync-runs")
	if err != nil {
		return nil
	}

	var pg struct {
		Data []map[string]any `json:"data"`
	}

	_ = json.Unmarshal(resp.Body, &pg)

	return pg.Data
}

func (st *wp5SourceStore) run(r *http.Request) Response {
	segs := split(r.URL.EscapedPath())
	id, runID := segs[len(segs)-3], strings.ToLower(segs[len(segs)-1])
	q := r.URL.Query()

	if !wp5UUID.MatchString(runID) {
		return wp5Plain(http.StatusBadRequest, "Path parameter runId does not have a valid format")
	}

	status, bad, ok := wp5Enum(q.Get("status"), wp5RecordKinds)
	if !ok {
		return bad
	}

	st.mu.Lock()
	defer st.mu.Unlock()

	if st.gone[id] {
		return wp5Plain(http.StatusNotFound, "Catalog source not found.")
	}

	var run map[string]any

	records := []map[string]any{}

	for i, stored := range st.runs[id] {
		if stored["id"] == runID {
			run = map[string]any{"position": len(st.runs[id]) - i, "total": len(st.runs[id])}
			for k, v := range stored {
				run[k] = v
			}
		}
	}

	switch _, held := st.find(id); {
	case run != nil:
	case held:
		return wp5Plain(http.StatusNotFound, "Sync run not found.")
	default:
		run = map[string]any{
			"id": WP5SyntheticRunID, "outcome": "SUCCESS", "trigger": "Manual", "startedAt": "2026-01-01T00:00:00Z",
			"progress": map[string]any{"agentsRead": 2, "total": 2}, "position": 1, "total": 1,
			"counters": map[string]any{"created": 1, "updated": 0, "unchanged": 1, "skipped": 0, "failed": 0},
		}
		records = []map[string]any{
			{"id": "9a1c7e52-0000-4000-8000-0000000000c1", "agentName": "Sales assistant", "providerAgentId": "sales-1", "result": "CREATED", "catalogAgentId": "9a1c7e52-0000-4000-8000-0000000000c3"},
			{"id": "9a1c7e52-0000-4000-8000-0000000000c2", "agentName": "Support assistant", "providerAgentId": "support-1", "result": "UNCHANGED", "reason": "no change"},
		}
	}

	run["records"] = wp5Records(records, q, status)

	return wp5JSON(http.StatusOK, run)
}

// wp5Records filters and pages a run's agent records.
func wp5Records(records []map[string]any, q url.Values, status string) map[string]any {
	kept := []any{}
	text := strings.ToLower(strings.TrimSpace(q.Get("q")))

	for _, rec := range records {
		if status != "" && rec["result"] != status {
			continue
		}

		name, _ := rec["agentName"].(string)
		pid, _ := rec["providerAgentId"].(string)
		reason, _ := rec["reason"].(string)

		if text != "" && !strings.Contains(strings.ToLower(name+"\x00"+pid+"\x00"+reason), text) {
			continue
		}

		kept = append(kept, rec)
	}

	page, perPage := 1, 20
	if n, err := strconv.Atoi(q.Get("page")); err == nil && n > 0 {
		page = n
	}

	if n, err := strconv.Atoi(q.Get("perPage")); err == nil && n > 0 {
		perPage = min(n, 200)
	}

	lo := min((page-1)*perPage, len(kept))
	hi := min(lo+perPage, len(kept))

	return map[string]any{"data": kept[lo:hi], "pagination": map[string]any{"page": page, "perPage": perPage, "totalCount": len(kept)}}
}
