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
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// The reads of the approval
// notification, export and ESM connection leaves agree with raw calls, and
// their writes are proved through every DoD step (re-run, refusal, second
// delete).

// observeExportIDs is the sorted id list of a raw export (a bare array).
func observeExportIDs(body []byte) string {
	var rows []map[string]any
	if json.Unmarshal(body, &rows) != nil {
		return "unparsable"
	}

	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, fmt.Sprint(r["id"]))
	}

	sort.Strings(ids)

	return strings.Join(ids, ",")
}

// observeExportChecks: the export file holds the ids a raw export holds (a
// sandwich, so a concurrent decision only retries), its mode is 0600, a
// repeated --status is an OR like the raw query, and an existing file
// without --force is refused before any request.
func observeExportChecks(t *testing.T, aim string) {
	t.Helper()

	out := filepath.Join(t.TempDir(), "export-ids.json")
	raw := func(query string) string {
		status, b := rawGet(t, aim+"/approvals/_export?format=json"+query)
		if status != http.StatusOK {
			t.Fatalf("raw export%s: %d", query, status)
		}

		return observeExportIDs(b)
	}

	sandwich(t, func() string { return raw("") }, func() string {
		observeCLI(t, "O12.1", "approval", "export", "-f", out, "--force")

		b, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}

		return observeExportIDs(b)
	})

	if info, err := os.Stat(out); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("export file mode %v (%v), want 0600", info.Mode().Perm(), err)
	}

	sandwich(t, func() string {
		status, b := rawGet(t, aim+"/approvals/_export?format=json&status=REJECTED&status=APPROVED")
		if status != http.StatusOK {
			t.Fatalf("raw export of two statuses: %d", status)
		}

		return total(b)
	}, func() string {
		doc, _ := observeCLI(t, "O12.1", "approval", "export", "-f", out, "--force", "--status", "REJECTED", "--status", "APPROVED")

		b, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}

		if fmt.Sprint(doc["rows"]) != total(b) {
			t.Fatalf("export rows %v, the file holds %s", doc["rows"], total(b))
		}

		return total(b)
	})

	observeRefusedRun(t, "O12.1", 2, nil, "approval", "export", "-f", out)
}

// observeNotificationGetMatchesRaw: notification get prints what a raw GET of
// the same notification holds.
func observeNotificationGetMatchesRaw(t *testing.T, id, path string) {
	t.Helper()

	cli, _ := observeCLI(t, "O12.4", "approval", "notification", "get", id)
	raw := observeRaw(t, http.MethodGet, path, nil)

	observeSameFields(t, "notification get", cli, raw, "id", "name", "channel", "target", "events", "enabled", "useSystemProxy", "version")
}

// observeNotificationChange: a real change is one PUT whose result a raw GET
// holds; the same change again is unchanged with no PUT.
func observeNotificationChange(t *testing.T, id, path string) {
	t.Helper()

	events := []any{"HITL_APPROVAL_REQUIRED", "HITL_REJECTED"}
	patch := observeFile(t, map[string]any{"events": events})

	mark := len(requestsOf(t))
	if doc, _ := observeCLI(t, "O12.4", "approval", "notification", "update", id, "-f", patch); doc["status"] != "updated" {
		t.Fatalf("notification update: %v", doc["status"])
	}

	if c := methodsSince(t, mark, http.MethodPut); c != 1 {
		t.Fatalf("notification update sent %d PUTs", c)
	}

	if raw := observeRaw(t, http.MethodGet, path, nil); !observeJSONEqual(raw["events"], events) {
		t.Fatal("raw read-back of the notification events differs from the update")
	}

	mark = len(requestsOf(t))
	if doc, _ := observeCLI(t, "O12.4", "approval", "notification", "update", id, "-f", patch); doc["status"] != "unchanged" {
		t.Fatalf("notification update again: %v", doc["status"])
	}

	if c := methodsSince(t, mark, http.MethodPut); c != 0 {
		t.Fatalf("notification update again sent %d PUTs", c)
	}
}

// observeNotificationDelete: a disabled rule of the run sends to the
// notification (INHERIT). The delete is refused without its token (no
// DELETE); its plan names the rule; once deleted the raw GET is 404, the
// rule is left as it was (spec deleteApprovalNotification: it keeps the id
// and sends nothing more to it) and a second delete is exit 5 with no
// DELETE.
func observeNotificationDelete(t *testing.T, aim, id, path string) {
	t.Helper()

	rule := map[string]any{
		"name": runPrefix() + "rule-n", "description": "gctl ai e2e; deleted by its run", "enabled": false,
		"toolPattern": runPrefix() + "tool-n", "approvers": []any{map[string]any{"type": "USER", "id": currentUserID(t)}},
		"timeToDecideSeconds": 300, "timeToRunSeconds": 300, "priority": 100,
		"notifications": map[string]any{"mode": "INHERIT", "destinationIds": []any{id}},
	}

	doc, _ := observeCLI(t, "O12.4", "approval", "rule", "create", "-f", observeFile(t, rule))
	ruleID, _ := doc["id"].(string)

	if doc["status"] != "created" || ruleID == "" {
		t.Fatalf("rule create: %v", doc["status"])
	}

	proxy.Register(ruleID)
	rulePath := aim + "/approval-rules/" + url.PathEscape(ruleID)

	t.Cleanup(func() {
		if status, _ := rawGet(t, rulePath); status == http.StatusOK {
			code, _ := rawDoJSON(t, http.MethodDelete, rulePath, nil)
			t.Logf("cleanup delete rule: %d", code)
		}
	})

	observeRefusedRun(t, "O12.4", 2, []string{http.MethodDelete}, "approval", "notification", "delete", id)

	plan, _ := observeCLI(t, "O12.4", "approval", "notification", "delete", id, "--dry-run")
	token, _ := plan["confirmToken"].(string)
	notes, _ := json.Marshal(plan["notes"])

	if want := "1 approval rule(s) send to this notification: " + runPrefix() + "rule-n (" + ruleID + ")"; !strings.Contains(string(notes), want) {
		t.Fatal("the delete plan does not name the run rule that sends to the notification")
	}

	if doc, _ = observeCLI(t, "O12.4", "approval", "notification", "delete", id, "--confirm", token); doc["status"] != "deleted" {
		t.Fatalf("notification delete: %v", doc["status"])
	}

	if status, _ := rawGet(t, path); status != http.StatusNotFound {
		t.Fatalf("notification after delete: %d", status)
	}

	after := observeRaw(t, http.MethodGet, rulePath, nil)
	n, _ := after["notifications"].(map[string]any)
	t.Logf("Rule after its notification's delete: mode %v, destinationIds %v holds the deleted id %v",
		n["mode"], n["destinationIds"] != nil, observeJSONEqual(n["destinationIds"], []any{id}))

	observeDeleteAgain(t, "O12.4", "approval", "notification", "delete", id)

	token, _ = observeToken(t, "O12.4", "approval", "rule", "delete", ruleID)
	if doc, _ = observeCLI(t, "O12.4", "approval", "rule", "delete", ruleID, "--confirm", token); doc["status"] != "deleted" {
		t.Fatalf("rule delete: %v", doc["status"])
	}
}

// observeConnectionGetMatchesRaw: connection get prints every field a raw GET
// of the connection holds.
func observeConnectionGetMatchesRaw(t *testing.T, id, path string) {
	t.Helper()

	cli, _ := observeCLI(t, "O12.5", "esm", "connection", "get", id)
	raw := observeRaw(t, http.MethodGet, path, nil)

	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}

	sort.Strings(keys)
	observeSameFields(t, "connection get", cli, raw, keys...)
}

// observeExplorerOnAGoneConnection: cluster and broker describe through a
// deleted connection exit with the class of the raw answer (control: the
// same raw POST).
func observeExplorerOnAGoneConnection(t *testing.T, conn string) {
	t.Helper()

	for _, c := range []struct {
		op   string
		body map[string]any
		args []string
	}{
		{"describe-cluster", map[string]any{"connectionId": conn}, []string{"esm", "cluster", "describe", "--connection", conn}},
		{"describe-broker", map[string]any{"connectionId": conn, "brokerId": 0}, []string{"esm", "broker", "describe", "--connection", conn, "--broker", "0"}},
	} {
		status, body := rawDoJSON(t, http.MethodPost, gammaBase+esmBase+"/"+c.op, c.body)
		t.Logf("A live probe: %s on a deleted connection -> %d %s", c.op, status, technicalCode(body))

		if status != http.StatusNotFound {
			t.Fatalf("%s on a deleted connection: raw %d, want 404", c.op, status)
		}

		observeRefusedRun(t, "O12.5", 5, []string{http.MethodPut, http.MethodDelete}, c.args...)
	}
}

// observeDescribesMatchRaw: cluster and broker describe agree with the same
// raw POSTs on the stable fields; an unknown broker id exits with the
// class of the raw answer.
func observeDescribesMatchRaw(t *testing.T, conn string, cluster map[string]any, broker string) {
	t.Helper()

	raw := observeRaw(t, http.MethodPost, gammaBase+esmBase+"/describe-cluster", map[string]any{"connectionId": conn})
	observeSameFields(t, "cluster describe", cluster, raw, "clusterId", "controller", "totalTopics")

	nodeIDs := func(doc map[string]any) string {
		nodes, _ := doc["nodes"].([]any)
		ids := make([]string, 0, len(nodes))

		for _, n := range nodes {
			m, _ := n.(map[string]any)
			ids = append(ids, fmt.Sprint(m["id"], "@", m["host"], ":", m["port"]))
		}

		sort.Strings(ids)

		return strings.Join(ids, ",")
	}

	if nodeIDs(cluster) != nodeIDs(raw) {
		t.Fatal("cluster describe nodes differ from the raw POST")
	}

	cli, _ := observeCLI(t, "O12.8", "esm", "broker", "describe", "--connection", conn, "--broker", broker)

	var id int
	_, _ = fmt.Sscan(broker, &id)

	rawBroker := observeRaw(t, http.MethodPost, gammaBase+esmBase+"/describe-broker", map[string]any{"connectionId": conn, "brokerId": id})
	observeSameFields(t, "broker describe", cli, rawBroker, "id", "host", "port", "isController")

	status, body := rawDoJSON(t, http.MethodPost, gammaBase+esmBase+"/describe-broker", map[string]any{"connectionId": conn, "brokerId": 999})
	t.Logf("Describe-broker of an unknown broker id -> %d %s", status, technicalCode(body))

	// 4.14.3 answers 400 INVALID_PARAMETERS (not 404); gctl keeps exit 7
	// and adds a hint naming cluster describe.
	if status != http.StatusBadRequest || !strings.HasSuffix(technicalCode(body), "INVALID_PARAMETERS") {
		t.Fatalf("unknown broker: raw %d %s, want 400 INVALID_PARAMETERS", status, technicalCode(body))
	}

	r := observeRefusedRun(t, "O12.8", 7, []string{http.MethodPut, http.MethodDelete}, "esm", "broker", "describe", "--connection", conn, "--broker", "999")
	if !strings.Contains(r.Stderr, "esm cluster describe --connection") {
		t.Fatal("unknown broker: no hint naming cluster describe")
	}
}
