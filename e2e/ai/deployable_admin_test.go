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
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// P11.5 (G0-write, SB-DEP-1, O-10 default 2026-12-15): the administration
// leaves of `gctl ai deployable` on a run-owned MCP proxy, with a disposable
// second user and environment group of this run: alerts, notifications,
// members, groups, a real redeploy, a rollback to a PUBLISH_API event, the
// scoring evaluation and the transfer of ownership, ending with the delete.
func TestP115_DeployableAdmin(t *testing.T) {
	requireWrite(t)

	// Cleanups run last-in first-out: the proxy goes before the group it
	// references and the user who may own it.
	userID := userFixture(t, "p115-u")
	groupID := groupFixture(t, "p115-g", userID)
	apiID := mcpFixture(t, "p115")

	alertSteps(t, apiID)
	notificationSteps(t, apiID)
	memberSteps(t, apiID, userID)
	groupSteps(t, apiID, groupID)
	deploymentSteps(t, apiID)

	// Transfer the primary ownership to the run user (D); the PAT owner
	// stays an OWNER member. The re-run sends nothing.
	if tr := wp11Confirmed(t, "P11.5", "deployable", "transfer-ownership", apiID, "--user", userID); wp11Str(tr, "primaryOwner") != userID {
		t.Fatalf("transfer-ownership: primary owner %s", wp11Str(tr, "primaryOwner"))
	}

	noMutation(t, "P11.5", "deployable", "transfer-ownership", apiID, "--user", userID)

	// The PAT owner (an OWNER member now) still deletes the API (D).
	if d := wp11Confirmed(t, "P11.5", "deployable", "delete", apiID); wp11Str(d, "status") != "deleted" {
		t.Fatalf("delete: %s", wp11Str(d, "status"))
	}
}

// alertSteps: info --status (licence), create (W) and its idempotent re-run,
// list, get, update (W) and re-run, events, delete (D), get after → 5.
func alertSteps(t *testing.T, apiID string) {
	t.Helper()

	if st := aiOK(t, "P11.5", "deployable", "alert", "info", apiID, "--status"); st["alertEngineLicensed"] != true {
		t.Skip("pending S-alert-engine: the alert engine is not licensed on this installation")
	}

	name := runPrefix() + "p115-al"
	body := map[string]any{"name": name, "severity": "INFO", "enabled": false, "source": "REQUEST", "type": "MISSING_DATA",
		"conditions": []any{map[string]any{"type": "MISSING_DATA", "duration": 5, "timeUnit": "MINUTES"}}}
	al := writeTemp(t, "alert.json", body)

	created := aiOK(t, "P11.5", "deployable", "alert", "create", apiID, "-f", al)
	alertID := wp11Str(created, "id")

	if wp11Str(created, "status") != "created" || alertID == "" {
		t.Fatalf("alert create: %s", wp11Str(created, "status"))
	}

	proxy.Register(alertID)

	if again := noMutation(t, "P11.5", "deployable", "alert", "create", apiID, "-f", al); wp11Str(again, "id") != alertID {
		t.Fatal("alert create re-run did not return the existing alert")
	}

	if l := ai(t, "P11.5", "deployable", "alert", "list", apiID); l.Code != 0 || !strings.Contains(l.Stdout, alertID) {
		t.Fatalf("alert list: exit %d, alert listed %v", l.Code, strings.Contains(l.Stdout, alertID))
	}

	if g := aiOK(t, "P11.5", "deployable", "alert", "get", apiID, alertID); wp11Str(g, "name") != name || wp11Str(g, "severity") != "INFO" {
		t.Fatalf("alert get: %s %s", wp11Str(g, "name"), wp11Str(g, "severity"))
	}

	// The raw alert holds every field sent (read by the test, not the CLI).
	rawAlert := gammaBase + "/modules/aim/deployable/" + url.PathEscape(apiID) + "/alerts/" + url.PathEscape(alertID)
	p115AlertHolds(t, rawAlert, body)

	// update changes the severity and the conditions; the raw alert holds both.
	body["severity"] = "WARNING"
	body["conditions"] = []any{map[string]any{"type": "MISSING_DATA", "duration": 10, "timeUnit": "MINUTES"}}
	al2 := writeTemp(t, "alert2.json", body)

	if u := aiOK(t, "P11.5", "deployable", "alert", "update", apiID, alertID, "-f", al2); wp11Str(u, "status") != "updated" || wp11Str(u, "severity") != "WARNING" {
		t.Fatalf("alert update: %s %s", wp11Str(u, "status"), wp11Str(u, "severity"))
	}

	p115AlertHolds(t, rawAlert, body)
	noMutation(t, "P11.5", "deployable", "alert", "update", apiID, alertID, "-f", al2)

	if ev := aiOK(t, "P11.5", "deployable", "alert", "events", apiID, alertID); ev["data"] == nil {
		t.Fatal("alert events: no data")
	}

	if d := wp11Confirmed(t, "P11.5", "deployable", "alert", "delete", apiID, alertID); wp11Str(d, "status") != "deleted" {
		t.Fatalf("alert delete: %s", wp11Str(d, "status"))
	}

	if r := ai(t, "P11.5", "deployable", "alert", "get", apiID, alertID); r.Code != 5 {
		t.Fatalf("alert get after delete: exit %d, want 5", r.Code)
	}

	if st, _ := rawGet(t, rawAlert); st != http.StatusNotFound {
		t.Fatalf("raw GET after alert delete: %d, want 404", st)
	}

	// The re-run of delete: exit 5, no write.
	wp11Exit(t, "P11.5", 5, "", "deployable", "alert", "delete", apiID, alertID)
}

// p115AlertHolds reads the alert raw and fails unless it holds every field
// of want (objects may hold more keys raw; arrays have the same length).
func p115AlertHolds(t *testing.T, path string, want map[string]any) {
	t.Helper()

	var got map[string]any
	wp11RawJSON(t, path, &got)

	for k, v := range want {
		var w any

		b, _ := json.Marshal(v)
		if json.Unmarshal(b, &w) != nil || !subsetOf(w, got[k]) {
			t.Fatalf("raw alert %s does not hold the value sent", k)
		}
	}
}

func subsetOf(w, g any) bool {
	switch wv := w.(type) {
	case map[string]any:
		gv, ok := g.(map[string]any)
		if !ok {
			return false
		}

		for k := range wv {
			if !subsetOf(wv[k], gv[k]) {
				return false
			}
		}

		return true
	case []any:
		gv, ok := g.([]any)
		if !ok || len(gv) != len(wv) {
			return false
		}

		for i := range wv {
			if !subsetOf(wv[i], gv[i]) {
				return false
			}
		}

		return true
	}

	return reflect.DeepEqual(w, g)
}

// notificationSteps: add (W) and re-run, update (W) and re-run, remove (D).
func notificationSteps(t *testing.T, apiID string) {
	t.Helper()

	body := map[string]any{"name": runPrefix() + "p115-n", "notifier": "default-webhook",
		"config": "https://example.com/" + runPrefix() + "hook", "hooks": []any{"API_STARTED"}, "useSystemProxy": false}
	n1 := writeTemp(t, "notification.json", body)

	added := aiOK(t, "P11.5", "deployable", "notification", "add", apiID, "-f", n1)
	nid := wp11Str(added, "id")

	if wp11Str(added, "status") != "added" || nid == "" {
		t.Fatalf("notification add: %s", wp11Str(added, "status"))
	}

	proxy.Register(nid)
	noMutation(t, "P11.5", "deployable", "notification", "add", apiID, "-f", n1)

	body["hooks"] = []any{"API_STARTED", "API_STOPPED"}
	n2 := writeTemp(t, "notification2.json", body)

	if u := aiOK(t, "P11.5", "deployable", "notification", "update", apiID, nid, "-f", n2); wp11Str(u, "status") != "updated" {
		t.Fatalf("notification update: %s", wp11Str(u, "status"))
	}

	noMutation(t, "P11.5", "deployable", "notification", "update", apiID, nid, "-f", n2)

	if r := wp11Confirmed(t, "P11.5", "deployable", "notification", "remove", apiID, nid); wp11Str(r, "status") != "removed" {
		t.Fatalf("notification remove: %s", wp11Str(r, "status"))
	}

	if g := ai(t, "P11.5", "deployable", "get", apiID, "--section", "notifications"); g.Code != 0 || strings.Contains(g.Stdout, nid) {
		t.Fatal("the removed notification is still listed")
	}
}

// memberSteps: add (W) and re-run, update (W) and re-run, list shows the
// role, remove (D), and add again for the ownership transfer.
func memberSteps(t *testing.T, apiID, userID string) {
	t.Helper()

	if a := aiOK(t, "P11.5", "deployable", "member", "add", apiID, "--user", userID, "--role", "USER"); wp11Str(a, "status") != "added" {
		t.Fatalf("member add: %s", wp11Str(a, "status"))
	}

	noMutation(t, "P11.5", "deployable", "member", "add", apiID, "--user", userID, "--role", "USER")

	if u := aiOK(t, "P11.5", "deployable", "member", "update", apiID, userID, "--role", "REVIEWER"); wp11Str(u, "role") != "REVIEWER" {
		t.Fatalf("member update: role %s", wp11Str(u, "role"))
	}

	noMutation(t, "P11.5", "deployable", "member", "update", apiID, userID, "--role", "REVIEWER")

	if role := memberRole(t, apiID, userID); role != "REVIEWER" {
		t.Fatalf("member list: role %q", role)
	}

	if r := wp11Confirmed(t, "P11.5", "deployable", "member", "remove", apiID, userID); wp11Str(r, "status") != "removed" {
		t.Fatalf("member remove: %s", wp11Str(r, "status"))
	}

	if role := memberRole(t, apiID, userID); role != "" {
		t.Fatalf("the removed member is still listed (%s)", role)
	}

	aiOK(t, "P11.5", "deployable", "member", "add", apiID, "--user", userID, "--role", "USER")
}

func memberRole(t *testing.T, apiID, userID string) string {
	t.Helper()

	var env struct {
		Data []map[string]any `json:"data"`
	}

	if json.Unmarshal([]byte(ai(t, "P11.5", "deployable", "member", "list", apiID).Stdout), &env) != nil {
		t.Fatal("member list: stdout is not JSON")
	}

	for _, m := range env.Data {
		if wp11Str(m, "id") == userID {
			return wp11Str(m, "roleName")
		}
	}

	return ""
}

// groupSteps: group set (W) and re-run, group members (all groups and one).
func groupSteps(t *testing.T, apiID, groupID string) {
	t.Helper()

	if s := aiOK(t, "P11.5", "deployable", "group", "set", apiID, "--group", groupID); wp11Str(s, "status") != "updated" {
		t.Fatalf("group set: %s", wp11Str(s, "status"))
	}

	noMutation(t, "P11.5", "deployable", "group", "set", apiID, "--group", groupID)

	all := ai(t, "P11.5", "deployable", "group", "members", apiID)
	if all.Code != 0 || !strings.Contains(all.Stdout, groupID) {
		t.Fatalf("group members: exit %d, group listed %v", all.Code, strings.Contains(all.Stdout, groupID))
	}

	// The raw page and the CLI agree on the group's members (the run user).
	sandwich(t, func() string {
		var raw struct {
			Data []any `json:"data"`
		}

		wp11RawJSON(t, gammaBase+"/modules/aim/deployable/"+url.PathEscape(apiID)+"/groups/"+url.PathEscape(groupID)+"/members", &raw)

		return strings.Repeat("m", len(raw.Data))
	}, func() string {
		var env struct {
			Data []any `json:"data"`
		}

		_ = json.Unmarshal([]byte(ai(t, "P11.5", "deployable", "group", "members", apiID, "--group", groupID).Stdout), &env)

		return strings.Repeat("m", len(env.Data))
	})
}

// deploymentSteps: a real request-deployment (W) and its re-run, a rollback
// (D) to the first PUBLISH_API event, and the scoring evaluation (the
// environment has scoring disabled: exit 7 deployable.scoring.disabled, no
// score stored).
func deploymentSteps(t *testing.T, apiID string) {
	t.Helper()

	if d := aiOK(t, "P11.5", "deployable", "request-deployment", apiID); wp11Str(d, "deploymentState") != "DEPLOYED" {
		t.Fatalf("request-deployment: deploymentState %s", wp11Str(d, "deploymentState"))
	}

	noMutation(t, "P11.5", "deployable", "request-deployment", apiID)

	// A second deployment, so there is an older definition to go back to.
	props := writeTemp(t, "props.json", map[string]any{"properties": []any{
		map[string]any{"key": runPrefix() + "p115", "value": "v1", "encrypted": false},
	}})
	aiOK(t, "P11.5", "deployable", "set", apiID, "--section", "properties", "-f", props)
	aiOK(t, "P11.5", "deployable", "request-deployment", apiID)

	var events struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}

	wp11RawJSON(t, v2Base+"/apis/"+url.PathEscape(apiID)+"/events?types=PUBLISH_API&perPage=10", &events)

	if len(events.Data) < 2 {
		t.Fatalf("PUBLISH_API events: %d, want 2", len(events.Data))
	}

	first := events.Data[len(events.Data)-1].ID
	if r := wp11Confirmed(t, "P11.5", "deployable", "rollback", apiID, "--to", first); wp11Str(r, "status") != "rolled-back" {
		t.Fatalf("rollback: %s", wp11Str(r, "status"))
	}

	// Scoring is disabled on this environment: the documented refusal, and
	// nothing stored (product gap PG-WP11-SCORE, claims.yaml).
	// Exit 9 scoring_unavailable is the stack, not gctl: the installation
	// cannot reach the API Score service (as in AF.2).
	if r := ai(t, "P11.5", "deployable", "score", apiID); r.Code != 0 {
		switch {
		case scoringUnavailable(r):
			t.Logf("score: exit 9 scoring_unavailable (external: this installation does not reach the API Score service)")
		case r.Code != 7 || !strings.Contains(errorCode(r.Stderr), "deployable.scoring.disabled"):
			t.Fatalf("score: exit %d (%s)", r.Code, errorCode(r.Stderr))
		default:
			t.Logf("score: exit 7 deployable.scoring.disabled (scoring is off on this environment)")
		}
	}
}

// P11.6 (G0-write, SB-SUB-1, O-10 default 2026-12-15): approval of
// subscriptions on a MANUAL plan. The PAT owner's own subscribe auto-accepts
// (spikes.md WP11), so a PENDING subscription is made from the application
// side (management v1 POST …/applications/{appId}/subscriptions?plan=), as
// a consumer does. Then accept (D) / reject (W), transfer, export and
// plan reorder.
func TestP116_SubscriptionApproval(t *testing.T) {
	requireWrite(t)

	apiID := mcpFixture(t, "p116")
	app1 := appFixture(t, "p116-a1")
	app2 := appFixture(t, "p116-a2")

	manual := aiOK(t, "P11.6", "plan", "create", "--api", apiID, "--name", runPrefix()+"p116-man", "--security", "api-key", "--validation", "manual")
	planID := wp11Str(manual, "id")
	aiOK(t, "P11.6", "plan", "publish", "--api", apiID, planID)

	// accept (D: the approval gate of a MANUAL plan); the re-run sends
	// nothing.
	sub1 := pendingSubscription(t, app1, planID)
	if a := wp11Confirmed(t, "P11.6", "subscription", "accept", "--api", apiID, sub1, "--reason", "gctl ai e2e"); wp11Str(a, "state") != "ACCEPTED" {
		t.Fatalf("accept: %s", wp11Str(a, "state"))
	}

	noMutation(t, "P11.6", "subscription", "accept", "--api", apiID, sub1)

	// reject (W) needs a reason; the re-run sends nothing.
	sub2 := pendingSubscription(t, app2, planID)
	if r := aiOK(t, "P11.6", "subscription", "reject", "--api", apiID, sub2, "--reason", "gctl ai e2e"); wp11Str(r, "state") != "REJECTED" {
		t.Fatalf("reject: %s", wp11Str(r, "state"))
	}

	noMutation(t, "P11.6", "subscription", "reject", "--api", apiID, sub2, "--reason", "gctl ai e2e")

	// transfer the accepted subscription to the fixture's first plan.
	var plans []map[string]any
	wp11RawJSON(t, gammaBase+"/modules/aim/mcp-proxies/"+url.PathEscape(apiID)+"/plans", &plans)

	other, manualTarget := "", false

	for _, p := range plans {
		if id := wp11Str(p, "id"); id != planID && wp11Str(p, "status") == "PUBLISHED" {
			other, manualTarget = id, wp11Str(p, "validation") == "MANUAL"
		}
	}

	if other == "" {
		t.Fatal("the fixture has no other published plan")
	}

	// An ACCEPTED subscription moved to a MANUAL plan keeps its access
	// without that plan's approval: dangerous (wp11 r1s6).
	t.Logf("transfer: target plan validation MANUAL=%v", manualTarget)

	transfer := aiOK
	if manualTarget {
		transfer = wp11Confirmed
	}

	if tr := transfer(t, "P11.6", "subscription", "transfer", "--api", apiID, sub1, "--plan", other); wp11Str(tr, "planId") != other {
		t.Fatalf("transfer: plan %s", wp11Str(tr, "planId"))
	}

	noMutation(t, "P11.6", "subscription", "transfer", "--api", apiID, sub1, "--plan", other)

	exportSteps(t, apiID)

	// reorder (W): move the manual plan, the re-run sends nothing.
	order := "1"
	if wp11Str(manual, "order") == "1" {
		order = "2"
	}

	if o := aiOK(t, "P11.6", "plan", "reorder", "--api", apiID, planID, "--order", order); wp11Str(o, "status") != "reordered" {
		t.Fatalf("reorder: %s", wp11Str(o, "status"))
	}

	noMutation(t, "P11.6", "plan", "reorder", "--api", apiID, planID, "--order", order)
}

// pendingSubscription subscribes a run application to a run plan from the
// application side and checks the subscription is PENDING.
func pendingSubscription(t *testing.T, appID, planID string) string {
	t.Helper()

	status, out := rawDoJSON(t, http.MethodPost, v1Base()+"/applications/"+url.PathEscape(appID)+"/subscriptions?plan="+url.QueryEscape(planID), map[string]any{})
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("application-side subscribe: %d %s", status, technicalCode(out))
	}

	var sub struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}

	if json.Unmarshal(out, &sub) != nil || sub.ID == "" || sub.Status != "PENDING" {
		t.Fatalf("application-side subscribe: status %q, want PENDING", sub.Status)
	}

	return sub.ID
}

// exportSteps: subscription export writes a private CSV file, never a key.
func exportSteps(t *testing.T, apiID string) {
	t.Helper()

	out := filepath.Join(t.TempDir(), "subscriptions.csv")

	e := aiOK(t, "P11.6", "subscription", "export", "--api", apiID, "-f", out)
	if wp11Str(e, "status") != "exported" {
		t.Fatalf("export: %s", wp11Str(e, "status"))
	}

	info, err := os.Stat(out)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("export file mode (%v)", err)
	}

	data, _ := os.ReadFile(out) //nolint:gosec // test temp file
	if !strings.HasPrefix(string(data), "Plan;Application;") || !strings.Contains(string(data), runPrefix()+"p116-a1") {
		t.Fatal("export: not the subscription CSV of this API")
	}

	if r := ai(t, "P11.6", "subscription", "export", "--api", apiID, "-f", out); r.Code != 2 && r.Code != 6 {
		t.Fatalf("export over an existing file without --force: exit %d", r.Code)
	}
}

// userFixture creates a disposable user of this run (no password, no
// organization role) and deletes it when the test ends; the server keeps
// it ARCHIVED (no purge route, like applications).
func userFixture(t *testing.T, suffix string) string {
	t.Helper()

	org, _ := orgEnv()
	users := "/management/organizations/" + url.PathEscape(org) + "/users"
	name := runPrefix() + suffix

	status, out := rawDoJSON(t, http.MethodPost, users, map[string]any{"firstname": name, "lastname": "e2e", "email": name + "@example.com"})
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("fixture user: %d %s", status, technicalCode(out))
	}

	var created struct {
		ID string `json:"id"`
	}

	if json.Unmarshal(out, &created) != nil || created.ID == "" {
		t.Fatal("fixture user: no id")
	}

	t.Cleanup(func() {
		code, _ := rawDoJSON(t, http.MethodDelete, users+"/"+url.PathEscape(created.ID), nil)
		t.Logf("cleanup fixture user: %d", code)
	})

	return created.ID
}

// groupFixture creates an environment group of this run with userID as an
// API USER member, and deletes it when the test ends.
func groupFixture(t *testing.T, suffix, userID string) string {
	t.Helper()

	groups := v1Base() + "/configuration/groups"

	status, out := rawDoJSON(t, http.MethodPost, groups, map[string]any{"name": runPrefix() + suffix})
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("fixture group: %d %s", status, technicalCode(out))
	}

	var created struct {
		ID string `json:"id"`
	}

	if json.Unmarshal(out, &created) != nil || created.ID == "" {
		t.Fatal("fixture group: no id")
	}

	t.Cleanup(func() {
		code, _ := rawDoJSON(t, http.MethodDelete, groups+"/"+url.PathEscape(created.ID), nil)
		t.Logf("cleanup fixture group: %d", code)
	})

	members := []any{map[string]any{"id": userID, "roles": []any{map[string]any{"scope": "API", "name": "USER"}}}}
	if st, _ := rawDoJSON(t, http.MethodPost, groups+"/"+url.PathEscape(created.ID)+"/members", members); st != http.StatusOK && st != http.StatusCreated {
		t.Fatalf("fixture group member: %d", st)
	}

	return created.ID
}
