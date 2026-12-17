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
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// P11.8 (G0-write, O-10 default 2026-12-15): the
// lifecycle and settings leaves of `gctl ai deployable` and the guardrail
// create/apis/delete leaves on run-owned objects, each checked against a
// raw GET after the write, its re-run and its refusals: roles,
// request-deployment, set, notification update, start, stop, rollback,
// score, transfer-ownership (--group), guardrail create, apis, delete. A
// disposable user and environment group of this run stand in for the new
// primary owner (cleanups are LIFO: proxy, group, user).
func TestP118_DeployableLifecycleLeaves(t *testing.T) {
	requireWrite(t)

	userID := userFixture(t, "p118-u")
	groupID := groupFixture(t, "p118-g", userID)
	apiID := mcpFixture(t, "p118")
	dep := gammaBase + "/modules/aim/deployable/" + url.PathEscape(apiID)

	p118Roles(t)
	p118Deploy(t, dep, apiID)
	p118Notification(t, dep, apiID)
	p118StartStop(t, dep, apiID)
	p118Rollback(t, dep, apiID)
	p118Score(t, dep, apiID)
	p118Transfer(t, dep, apiID, groupID, userID)
	p118Guardrail(t)
}

// p118Exit runs a command that must exit with code and send no write.
func p118Exit(t *testing.T, code int, args ...string) {
	t.Helper()

	before := len(mutating(t))

	r := ai(t, "P11.8", args...)
	if r.Code != code {
		t.Fatalf("%s: exit %d (%s), want %d", strings.Join(args[:min(3, len(args))], " "), r.Code, errorCode(r.Stderr), code)
	}

	if n := len(mutating(t)) - before; n != 0 {
		t.Fatalf("%s sent %d mutating request(s), want 0", strings.Join(args[:min(3, len(args))], " "), n)
	}
}

// p118General reads the raw general section.
func p118General(t *testing.T, dep string) map[string]any {
	t.Helper()

	var g map[string]any

	platformRawJSON(t, dep+"/general", &g)

	return g
}

// p118Roles: roles equals the raw GET of the role names (sandwich).
func p118Roles(t *testing.T) {
	t.Helper()

	raw := func() []string {
		var roles []string

		platformRawJSON(t, gammaBase+"/modules/aim/deployable/api-roles", &roles)
		sort.Strings(roles)

		return roles
	}

	before := raw()
	data, total := platformList(t, "P11.8", "deployable", "roles")

	got := make([]string, 0, len(data))
	for _, r := range data {
		got = append(got, platformStr(r, "id"))
	}

	sort.Strings(got)

	if after := raw(); strings.Join(before, ",") != strings.Join(after, ",") || strings.Join(got, ",") != strings.Join(before, ",") || total != len(before) {
		t.Fatalf("roles: cli %v (total %d), raw %v / %v", got, total, before, after)
	}
}

// p118Deploy: request-deployment (W) read back raw DEPLOYED, re-run 0
// writes; set properties (W) read back raw, re-run 0 writes; the pending
// change makes NEED_REDEPLOY and a second deployment (two PUBLISH_API
// events for the rollback).
func p118Deploy(t *testing.T, dep, apiID string) {
	t.Helper()

	if d := aiOK(t, "P11.8", "deployable", "request-deployment", apiID); platformStr(d, "status") != "deployed" {
		t.Fatalf("request-deployment: %s", platformStr(d, "status"))
	}

	if s := platformStr(p118General(t, dep), "deploymentState"); s != "DEPLOYED" {
		t.Fatalf("raw deploymentState after request-deployment: %s", s)
	}

	noMutation(t, "P11.8", "deployable", "request-deployment", apiID)

	key := runPrefix() + "p118"
	props := writeTemp(t, "p118-props.json", map[string]any{"properties": []any{
		map[string]any{"key": key, "value": "v1", "encrypted": false},
	}})

	if s := aiOK(t, "P11.8", "deployable", "set", apiID, "--section", "properties", "-f", props); platformStr(s, "status") != "updated" {
		t.Fatalf("set: %s", platformStr(s, "status"))
	}

	if !p118HasProperty(t, dep, key) {
		t.Fatal("raw properties after set: the property is missing")
	}

	if again := noMutation(t, "P11.8", "deployable", "set", apiID, "--section", "properties", "-f", props); platformStr(again, "status") != "unchanged" {
		t.Fatalf("set re-run: %s", platformStr(again, "status"))
	}

	if s := platformStr(p118General(t, dep), "deploymentState"); s != "NEED_REDEPLOY" {
		t.Fatalf("raw deploymentState after set: %s", s)
	}

	aiOK(t, "P11.8", "deployable", "request-deployment", apiID)
}

// p118HasProperty reports whether the raw properties section holds key=v1.
func p118HasProperty(t *testing.T, dep, key string) bool {
	t.Helper()

	var sec struct {
		Properties []map[string]any `json:"properties"`
	}

	platformRawJSON(t, dep+"/properties", &sec)

	for _, p := range sec.Properties {
		if platformStr(p, "key") == key && platformStr(p, "value") == "v1" {
			return true
		}
	}

	return false
}

// p118Notification: update (W) of a run notification is read back raw (all
// hooks), its re-run sends nothing, an unknown id is exit 5 with no write.
func p118Notification(t *testing.T, dep, apiID string) {
	t.Helper()

	body := map[string]any{"name": runPrefix() + "p118-n", "notifier": "default-webhook",
		"config": "https://example.com/" + runPrefix() + "hook", "hooks": []any{"API_STARTED"}}

	added := aiOK(t, "P11.8", "deployable", "notification", "add", apiID, "-f", writeTemp(t, "p118-n1.json", body))
	nid := platformStr(added, "id")

	if nid == "" {
		t.Fatal("notification add: no id")
	}

	proxy.Register(nid)

	body["hooks"] = []any{"API_STARTED", "API_STOPPED"}
	n2 := writeTemp(t, "p118-n2.json", body)

	if u := aiOK(t, "P11.8", "deployable", "notification", "update", apiID, nid, "-f", n2); platformStr(u, "status") != "updated" {
		t.Fatalf("notification update: %s", platformStr(u, "status"))
	}

	raw := p117RawNotification(t, dep, nid)
	if hooks, _ := raw["hooks"].([]any); len(hooks) != 2 || asString(hooks[1]) != "API_STOPPED" {
		t.Fatalf("raw hooks after update: %v", raw["hooks"])
	}

	if again := noMutation(t, "P11.8", "deployable", "notification", "update", apiID, nid, "-f", n2); platformStr(again, "status") != "unchanged" {
		t.Fatalf("notification update re-run: %s", platformStr(again, "status"))
	}

	p118Exit(t, 5, "deployable", "notification", "update", apiID, runPrefix()+"nope", "-f", n2)
}

// p118StartStop: start and stop (D), each refused without a token (0
// writes), read back raw, and re-run with no write.
func p118StartStop(t *testing.T, dep, apiID string) {
	t.Helper()

	for _, c := range []struct {
		verb    string
		started bool
	}{{"start", true}, {"stop", false}} {
		if r := platformConfirmed(t, "P11.8", "deployable", c.verb, apiID); r["started"] != c.started {
			t.Fatalf("%s: started %v", c.verb, r["started"])
		}

		if got := p118General(t, dep)["started"]; got != c.started {
			t.Fatalf("raw started after %s: %v", c.verb, got)
		}

		if again := noMutation(t, "P11.8", "deployable", c.verb, apiID); platformStr(again, "status") != "unchanged" {
			t.Fatalf("%s re-run: %s", c.verb, platformStr(again, "status"))
		}
	}
}

// p118PublishEvents lists the raw PUBLISH_API event ids, newest first.
func p118PublishEvents(t *testing.T, apiID string) []string {
	t.Helper()

	var events struct {
		Data []map[string]any `json:"data"`
	}

	platformRawJSON(t, v2Base+"/apis/"+url.PathEscape(apiID)+"/events?types=PUBLISH_API&page=1&perPage=20", &events)

	ids := make([]string, 0, len(events.Data))
	for _, e := range events.Data {
		ids = append(ids, platformStr(e, "id"))
	}

	return ids
}

// p118Rollback: an event the API does not have is exit 5 with no write;
// rollback (D) to the oldest PUBLISH_API event is read back raw (the
// property set since is gone, general.updatedAt moved and is the one
// reported, NEED_REDEPLOY); the re-run is refused without a token. The API
// has START/STOP history here, so 4.14.3 records no new PUBLISH_API event
// The event count stays the same.
func p118Rollback(t *testing.T, dep, apiID string) {
	t.Helper()

	before := p118PublishEvents(t, apiID)
	if len(before) < 2 {
		t.Fatalf("PUBLISH_API events: %d, want 2", len(before))
	}

	p118Exit(t, 5, "deployable", "rollback", apiID, "--to", runPrefix()+"no-event")

	oldest := before[len(before)-1]
	was := p118Updated(p118General(t, dep))

	r := platformConfirmed(t, "P11.8", "deployable", "rollback", apiID, "--to", oldest)
	if platformStr(r, "status") != "rolled-back" || platformStr(r, "restoredFrom") != oldest {
		t.Fatalf("rollback: %s from %s", platformStr(r, "status"), platformStr(r, "restoredFrom"))
	}

	g := p118General(t, dep)
	if now := p118Updated(g); now == was || now != platformStr(r, "updatedAt") {
		t.Fatalf("raw updatedAt after rollback: moved %v, reported %v", now != was, now == platformStr(r, "updatedAt"))
	}

	if p118HasProperty(t, dep, runPrefix()+"p118") {
		t.Fatal("raw properties after rollback: the property set after the first deployment is still there")
	}

	if s := platformStr(g, "deploymentState"); s != "NEED_REDEPLOY" || platformStr(r, "deploymentState") != s {
		t.Fatalf("raw deploymentState after rollback: %s (reported %s)", s, platformStr(r, "deploymentState"))
	}

	t.Logf("rollback: PUBLISH_API events %d before, %d after", len(before), len(p118PublishEvents(t, apiID)))

	refused(t, "P11.8", "deployable", "rollback", apiID, "--to", oldest)
}

// p118Updated renders general.updatedAt (epoch millis, a JSON number) like
// the CLI does.
func p118Updated(g map[string]any) string {
	if f, ok := g["updatedAt"].(float64); ok {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}

	return platformStr(g, "updatedAt")
}

// p118Score: API Score is disabled for this environment (raw settings
// apiScore.enabled false; control: GET …/scoring 200): score is exit 7
// deployable.scoring.disabled and the scoring section is unchanged.
func p118Score(t *testing.T, dep, apiID string) {
	t.Helper()

	var settings struct {
		APIScore struct {
			Enabled bool `json:"enabled"`
		} `json:"apiScore"`
	}

	platformRawJSON(t, v1Base()+"/settings", &settings)

	status, before := rawGet(t, dep+"/scoring")
	if status != http.StatusOK {
		t.Fatalf("control GET scoring: %d", status)
	}

	r := ai(t, "P11.8", "deployable", "score", apiID)

	if scoringUnavailable(r) {
		t.Logf("score: exit 9 scoring_unavailable (external: this installation does not reach the API Score service)")

		return
	}

	if settings.APIScore.Enabled {
		if r.Code != 0 {
			t.Fatalf("score with API Score enabled: exit %d (%s)", r.Code, errorCode(r.Stderr))
		}

		return
	}

	if r.Code != 7 || !strings.Contains(errorCode(r.Stderr), "deployable.scoring.disabled") {
		t.Fatalf("score: exit %d (%s)", r.Code, errorCode(r.Stderr))
	}

	if _, after := rawGet(t, dep+"/scoring"); string(after) != string(before) {
		t.Fatal("the refused score changed the scoring section")
	}

	t.Logf("score: exit 7 deployable.scoring.disabled (apiScore.enabled=false on this environment)")
}

// p118Transfer: a group without a member holding the API PRIMARY_OWNER role
// is refused by the server (exit 7 api.transferNotAllowed, with the hint;
// primary owner unchanged); once the run user holds that role in the group,
// transfer-ownership --group (D) is read back raw (primaryOwner is the
// group) and its re-run sends nothing.
func p118Transfer(t *testing.T, dep, apiID, groupID, userID string) {
	t.Helper()

	owner := func() (string, string) {
		po, _ := p118General(t, dep)["primaryOwner"].(map[string]any)

		return platformStr(po, "id"), platformStr(po, "type")
	}

	was, _ := owner()
	tok := platformRefusedToken(t, "P11.8", "deployable", "transfer-ownership", apiID, "--group", groupID)

	r := ai(t, "P11.8", "deployable", "transfer-ownership", apiID, "--group", groupID, "--confirm", tok)
	if r.Code != 7 || !strings.Contains(errorCode(r.Stderr), "api.transferNotAllowed") || !strings.Contains(r.Stderr, "PRIMARY_OWNER") {
		t.Fatalf("transfer to a group without a primary owner member: exit %d (%s)", r.Code, errorCode(r.Stderr))
	}

	if now, _ := owner(); now != was {
		t.Fatal("the refused transfer changed the primary owner")
	}

	members := []any{map[string]any{"id": userID, "roles": []any{map[string]any{"scope": "API", "name": "PRIMARY_OWNER"}}}}
	if st, _ := rawDoJSON(t, http.MethodPost, v1Base()+"/configuration/groups/"+url.PathEscape(groupID)+"/members", members); st != http.StatusOK && st != http.StatusCreated {
		t.Fatalf("group member role PRIMARY_OWNER: %d", st)
	}

	if tr := platformConfirmed(t, "P11.8", "deployable", "transfer-ownership", apiID, "--group", groupID); platformStr(tr, "primaryOwner") != groupID || platformStr(tr, "type") != "GROUP" {
		t.Fatalf("transfer-ownership --group: %s %s", platformStr(tr, "primaryOwner"), platformStr(tr, "type"))
	}

	if id, typ := owner(); id != groupID || typ != "GROUP" {
		t.Fatalf("raw primary owner after transfer: type %s, is the group %v", typ, id == groupID)
	}

	if again := noMutation(t, "P11.8", "deployable", "transfer-ownership", apiID, "--group", groupID); platformStr(again, "status") != "unchanged" {
		t.Fatalf("transfer re-run: %s", platformStr(again, "status"))
	}
}

// p118Guardrail: create (W) is read back raw (phase, apiTypes, the policy)
// and its re-run is `exists`; apis equals the raw reach (sandwich; a new
// guardrail reaches none); delete (D) is refused without a token, read back
// raw (404), and its re-run is exit 5 with no write.
func p118Guardrail(t *testing.T) {
	t.Helper()

	name := runPrefix() + "p118-gr"
	policies := writeTemp(t, "p118-policies.json", []any{map[string]any{
		"name": "dr-e2e marker", "policy": "guardrail-llm-rule", "enabled": true,
		"configuration": map[string]any{"action": "BLOCK", "pattern": "dr-e2e-never-matches-[0-9]{14}"},
	}})
	// APIM 4.14.3 supports llm-proxy guardrails only (a live probe
	// r1s3): an mcp-proxy guardrail is refused (exit 7) and nothing is
	// created.
	r := ai(t, "P11.8", "guardrail", "create", "--name", name, "--phase", "RESPONSE", "--api-type", "mcp-proxy", "--policy-file", policies)
	if r.Code != 7 {
		t.Fatalf("guardrail create --api-type mcp-proxy: exit %d (%s), want 7", r.Code, errorCode(r.Stderr))
	}

	if all, _ := platformList(t, "P11.8", "guardrail", "list", "--all"); p118Named(all, name) {
		t.Fatal("the refused guardrail was created")
	}

	args := []string{"guardrail", "create", "--name", name, "--phase", "RESPONSE", "--api-type", "llm-proxy", "--policy-file", policies}

	created := aiOK(t, "P11.8", args...)
	id := platformStr(created, "id")

	if platformStr(created, "status") != "created" || id == "" {
		t.Fatalf("guardrail create: %s", platformStr(created, "status"))
	}

	gr := gammaBase + "/guardrails/" + url.PathEscape(id)

	t.Cleanup(func() {
		if st, _ := rawGet(t, gr); st == http.StatusOK {
			del, _ := rawDoJSON(t, http.MethodDelete, gr, nil)
			t.Logf("cleanup guardrail: delete %d", del)
		}
	})

	var raw map[string]any

	platformRawJSON(t, gr, &raw)

	types, _ := raw["apiTypes"].([]any)
	pols, _ := raw["policies"].([]any)

	if platformStr(raw, "name") != name || platformStr(raw, "phase") != "RESPONSE" || len(types) != 1 || asString(types[0]) != "llm-proxy" ||
		len(pols) != 1 || platformStr(raw, "lifecycleState") != "UNDEPLOYED" {
		t.Fatalf("raw guardrail after create: phase %s, apiTypes %v, %d policies, %s", platformStr(raw, "phase"), types, len(pols), platformStr(raw, "lifecycleState"))
	}

	if again := noMutation(t, "P11.8", args...); platformStr(again, "status") != "exists" || platformStr(again, "id") != id {
		t.Fatalf("guardrail create re-run: %s", platformStr(again, "status"))
	}

	rawReach := func() int {
		var env struct {
			Data []map[string]any `json:"data"`
		}

		platformRawJSON(t, gr+"/apis", &env)

		return len(env.Data)
	}

	before := rawReach()
	data, total := platformList(t, "P11.8", "guardrail", "apis", id)

	if after := rawReach(); len(data) != before || total != before || after != before {
		t.Fatalf("guardrail apis: cli %d (total %d), raw %d / %d", len(data), total, before, after)
	}

	if d := platformConfirmed(t, "P11.8", "guardrail", "delete", id); platformStr(d, "status") != "deleted" {
		t.Fatalf("guardrail delete: %s", platformStr(d, "status"))
	}

	if st, _ := rawGet(t, gr); st != http.StatusNotFound {
		t.Fatalf("raw GET after guardrail delete: %d, want 404", st)
	}

	p118Exit(t, 5, "guardrail", "delete", id)
}

// p118Named reports whether a list holds an item called name.
func p118Named(items []map[string]any, name string) bool {
	for _, g := range items {
		if platformStr(g, "name") == name {
			return true
		}
	}

	return false
}
