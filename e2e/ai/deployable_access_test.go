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
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

// P11.7 (G0-write, O-10 default 2026-12-15):
// the access and configuration leaves of `gctl ai deployable` on a
// run-owned MCP proxy, each checked against a raw GET after the write, its
// idempotent re-run, and its refusals: groups, group set (and --none),
// member list|add|update|remove, metadata list|set|delete, notification
// add|remove, lineage. A disposable user and environment group of this run
// stand in for the second user (cleanups are LIFO: proxy, group, user).
func TestP117_DeployableAccessLeaves(t *testing.T) {
	requireWrite(t)

	userID := userFixture(t, "p117-u")
	groupID := groupFixture(t, "p117-g", userID)
	apiID := mcpFixture(t, "p117")
	dep := gammaBase + "/modules/aim/deployable/" + url.PathEscape(apiID)

	p117Groups(t, dep, apiID, groupID)
	p117Members(t, dep, apiID, userID)
	p117Metadata(t, dep, apiID)
	p117Notifications(t, dep, apiID)
	p117Lineage(t, dep, apiID)
}

// p117Exit runs a command that must exit with code and send no write.
func p117Exit(t *testing.T, code int, args ...string) Result {
	t.Helper()

	before := len(mutating(t))

	r := ai(t, "P11.7", args...)
	if r.Code != code {
		t.Fatalf("%s: exit %d (%s), want %d", strings.Join(args[:min(3, len(args))], " "), r.Code, errorCode(r.Stderr), code)
	}

	if n := len(mutating(t)) - before; n != 0 {
		t.Fatalf("%s sent %d mutating request(s), want 0", strings.Join(args[:min(3, len(args))], " "), n)
	}

	return r
}

// p117List decodes the CLI list envelope of a read leaf.
func p117List(t *testing.T, args ...string) (data []map[string]any, total int) {
	t.Helper()

	return platformList(t, "P11.7", args...)
}

// platformList decodes the CLI list envelope of a read leaf run for e2e id.
func platformList(t *testing.T, id string, args ...string) (data []map[string]any, total int) {
	t.Helper()

	var env struct {
		Data       []map[string]any `json:"data"`
		Pagination struct {
			TotalCount int `json:"totalCount"`
		} `json:"pagination"`
	}

	r := ai(t, id, args...)
	if r.Code != 0 || json.Unmarshal([]byte(r.Stdout), &env) != nil {
		t.Fatalf("%s: exit %d (%s)", strings.Join(args[:min(3, len(args))], " "), r.Code, errorCode(r.Stderr))
	}

	return env.Data, env.Pagination.TotalCount
}

// p117RawGroups reads the groups of the API from the raw general section.
func p117RawGroups(t *testing.T, dep string) []string {
	t.Helper()

	var gen struct {
		Groups []string `json:"groups"`
	}

	platformRawJSON(t, dep+"/general", &gen)

	return gen.Groups
}

// p117Groups: `deployable groups` lists the run group like the raw GET
// (sandwich); group set (W) puts it on the API (raw read-back), the re-run
// sends nothing; --none clears the groups (raw read-back) and its re-run
// sends nothing.
func p117Groups(t *testing.T, dep, apiID, groupID string) {
	t.Helper()

	sandwich(t, func() string {
		var raw []map[string]any

		platformRawJSON(t, gammaBase+"/modules/aim/deployable/groups", &raw)

		return strconv.Itoa(len(raw))
	}, func() string {
		data, _ := p117List(t, "deployable", "groups")

		return strconv.Itoa(len(data))
	})

	listed := false

	data, _ := p117List(t, "deployable", "groups")
	for _, g := range data {
		listed = listed || platformStr(g, "id") == groupID
	}

	if !listed {
		t.Fatal("deployable groups does not list the run group")
	}

	if s := aiOK(t, "P11.7", "deployable", "group", "set", apiID, "--group", groupID); platformStr(s, "status") != "updated" {
		t.Fatalf("group set: %s", platformStr(s, "status"))
	}

	if g := p117RawGroups(t, dep); len(g) != 1 || g[0] != groupID {
		t.Fatalf("raw groups after group set: %d group(s), run group first: %v", len(g), len(g) > 0 && g[0] == groupID)
	}

	noMutation(t, "P11.7", "deployable", "group", "set", apiID, "--group", groupID)

	if s := aiOK(t, "P11.7", "deployable", "group", "set", apiID, "--none"); platformStr(s, "status") != "updated" {
		t.Fatalf("group set --none: %s", platformStr(s, "status"))
	}

	if g := p117RawGroups(t, dep); len(g) != 0 {
		t.Fatalf("raw groups after --none: %d", len(g))
	}

	noMutation(t, "P11.7", "deployable", "group", "set", apiID, "--none")
}

// p117RawRole is the role of userID in the raw member list ("" = absent).
func p117RawRole(t *testing.T, dep, userID string) (role string, count int) {
	t.Helper()

	var raw struct {
		Members []map[string]any `json:"members"`
	}

	platformRawJSON(t, dep+"/members", &raw)

	for _, m := range raw.Members {
		if platformStr(m, "id") == userID {
			role = platformStr(m, "roleName")
		}
	}

	return role, len(raw.Members)
}

// p117Members: member list equals the raw list (sandwich); PRIMARY_OWNER
// is refused before any call; add (W), update (W) and remove (D) are read
// back raw, the W re-runs send nothing and the D re-run is exit 5 with no
// write.
func p117Members(t *testing.T, dep, apiID, userID string) {
	t.Helper()

	sandwich(t, func() string {
		_, n := p117RawRole(t, dep, userID)

		return strconv.Itoa(n)
	}, func() string {
		data, _ := p117List(t, "deployable", "member", "list", apiID)

		return strconv.Itoa(len(data))
	})

	p117Exit(t, 2, "deployable", "member", "add", apiID, "--user", userID, "--role", "PRIMARY_OWNER")

	if a := aiOK(t, "P11.7", "deployable", "member", "add", apiID, "--user", userID, "--role", "USER"); platformStr(a, "status") != "added" {
		t.Fatalf("member add: %s", platformStr(a, "status"))
	}

	if role, _ := p117RawRole(t, dep, userID); role != "USER" {
		t.Fatalf("raw role after add: %q", role)
	}

	noMutation(t, "P11.7", "deployable", "member", "add", apiID, "--user", userID, "--role", "USER")

	if u := aiOK(t, "P11.7", "deployable", "member", "update", apiID, userID, "--role", "REVIEWER"); platformStr(u, "status") != "updated" {
		t.Fatalf("member update: %s", platformStr(u, "status"))
	}

	if role, _ := p117RawRole(t, dep, userID); role != "REVIEWER" {
		t.Fatalf("raw role after update: %q", role)
	}

	noMutation(t, "P11.7", "deployable", "member", "update", apiID, userID, "--role", "REVIEWER")
	p117Exit(t, 2, "deployable", "member", "update", apiID, userID, "--role", "PRIMARY_OWNER")

	if r := platformConfirmed(t, "P11.7", "deployable", "member", "remove", apiID, userID); platformStr(r, "status") != "removed" {
		t.Fatalf("member remove: %s", platformStr(r, "status"))
	}

	if role, _ := p117RawRole(t, dep, userID); role != "" {
		t.Fatalf("raw role after remove: %q", role)
	}

	p117Exit(t, 5, "deployable", "member", "remove", apiID, userID)
	p117Exit(t, 5, "deployable", "member", "update", apiID, userID, "--role", "USER")
}

// p117RawMetadata reads the raw metadata page (first 100 entries).
func p117RawMetadata(t *testing.T, dep string) (entries []map[string]any, total int) {
	t.Helper()

	var raw struct {
		Data       []map[string]any `json:"data"`
		TotalCount int              `json:"totalCount"`
	}

	platformRawJSON(t, dep+"/metadata?page=1&perPage=100", &raw)

	return raw.Data, raw.TotalCount
}

func p117RawEntry(t *testing.T, dep, key string) map[string]any {
	t.Helper()

	entries, _ := p117RawMetadata(t, dep)
	for _, m := range entries {
		if platformStr(m, "key") == key {
			return m
		}
	}

	return nil
}

// p117Metadata: metadata list equals the raw page (sandwich) and -o id
// prints keys; set (W, create then update) is read back raw and re-runs
// send nothing; delete (D) is read back raw and its re-run is exit 5; a
// dry run on an environment key shows the environment-default note and
// writes nothing.
func p117Metadata(t *testing.T, dep, apiID string) {
	t.Helper()

	key := runPrefix() + "p117-m"

	if m := aiOK(t, "P11.7", "deployable", "metadata", "set", apiID, key, "--value", "one"); platformStr(m, "status") != "created" {
		t.Fatalf("metadata set: %s", platformStr(m, "status"))
	}

	if e := p117RawEntry(t, dep, key); platformStr(e, "value") != "one" || platformStr(e, "format") != "STRING" {
		t.Fatal("raw entry after create: not the value set")
	}

	noMutation(t, "P11.7", "deployable", "metadata", "set", apiID, key, "--value", "one")

	if m := aiOK(t, "P11.7", "deployable", "metadata", "set", apiID, key, "--value", "two", "--format", "string"); platformStr(m, "status") != "updated" {
		t.Fatalf("metadata update: %s", platformStr(m, "status"))
	}

	if e := p117RawEntry(t, dep, key); platformStr(e, "value") != "two" {
		t.Fatal("raw entry after update: not the value set")
	}

	noMutation(t, "P11.7", "deployable", "metadata", "set", apiID, key, "--value", "two")

	sandwich(t, func() string {
		_, total := p117RawMetadata(t, dep)

		return strconv.Itoa(total)
	}, func() string {
		_, total := p117List(t, "deployable", "metadata", "list", apiID, "--all")

		return strconv.Itoa(total)
	})

	ids := runCLI(t, "P11.7", CLIOpts{}, "gctl", "ai", "deployable", "metadata", "list", apiID, "--all", "-o", "id")
	if ids.Code != 0 || !strings.Contains("\n"+ids.Stdout, "\n"+key+"\n") {
		t.Fatalf("metadata list -o id: exit %d, key listed %v", ids.Code, strings.Contains(ids.Stdout, key))
	}

	// An environment key (listed with a defaultValue): the plan says only
	// the API's value would go. Dry run only: the environment entry is not
	// this run's (and the fence refuses a write under its key).
	envKey := ""

	entries, _ := p117RawMetadata(t, dep)
	for _, e := range entries {
		if envKey == "" && platformStr(e, "defaultValue") != "" {
			envKey = platformStr(e, "key")
		}
	}

	if envKey == "" {
		t.Log("metadata: the environment defines no metadata key; the environment-default plan note is unit-tested only")
	} else {
		r := p117Exit(t, 0, "deployable", "metadata", "delete", apiID, envKey, "--dry-run")
		if !strings.Contains(r.Stdout, "environment default") {
			t.Fatal("metadata delete --dry-run of an environment key: no environment-default note")
		}

		t.Log("metadata: the dry run on an environment key shows the environment-default note, 0 writes")
	}

	if d := platformConfirmed(t, "P11.7", "deployable", "metadata", "delete", apiID, key); platformStr(d, "status") != "deleted" || d["environmentDefault"] != false {
		t.Fatalf("metadata delete: %s environmentDefault=%v", platformStr(d, "status"), d["environmentDefault"])
	}

	if p117RawEntry(t, dep, key) != nil {
		t.Fatal("raw entry after delete: still listed")
	}

	p117Exit(t, 5, "deployable", "metadata", "delete", apiID, key)
}

// p117RawNotification finds a generic notification by id in the raw
// notifications section.
func p117RawNotification(t *testing.T, dep, nid string) map[string]any {
	t.Helper()

	var sec struct {
		Generic []map[string]any `json:"generic"`
	}

	platformRawJSON(t, dep+"/notifications", &sec)

	for _, n := range sec.Generic {
		if platformStr(n, "id") == nid {
			return n
		}
	}

	return nil
}

// p117Notifications: a notifier or hook the API does not offer is refused
// before any write (the server would store it); add (W) is read back raw
// and its re-run is `exists`; remove (D) is read back raw and its re-run is
// exit 5 with no write.
func p117Notifications(t *testing.T, dep, apiID string) {
	t.Helper()

	body := map[string]any{"name": runPrefix() + "p117-n", "notifier": "default-webhook",
		"config": "https://example.com/" + runPrefix() + "hook", "hooks": []any{"API_STARTED", "API_DEPLOYED"}}

	bad := map[string]any{"name": body["name"], "notifier": runPrefix() + "nope", "config": body["config"]}
	p117Exit(t, 2, "deployable", "notification", "add", apiID, "-f", writeTemp(t, "bad-notifier.json", bad))

	bad = map[string]any{"name": body["name"], "notifier": "default-webhook", "hooks": []any{"API_EXPLODED"}}
	p117Exit(t, 2, "deployable", "notification", "add", apiID, "-f", writeTemp(t, "bad-hook.json", bad))

	n := writeTemp(t, "p117-notification.json", body)

	added := aiOK(t, "P11.7", "deployable", "notification", "add", apiID, "-f", n)
	nid := platformStr(added, "id")

	if platformStr(added, "status") != "added" || nid == "" {
		t.Fatalf("notification add: %s", platformStr(added, "status"))
	}

	proxy.Register(nid)

	raw := p117RawNotification(t, dep, nid)
	if raw == nil || platformStr(raw, "name") != asString(body["name"]) || platformStr(raw, "notifier") != "default-webhook" {
		t.Fatal("raw notification after add: not the one added")
	}

	if again := noMutation(t, "P11.7", "deployable", "notification", "add", apiID, "-f", n); platformStr(again, "status") != "exists" || platformStr(again, "id") != nid {
		t.Fatalf("notification add re-run: %s", platformStr(again, "status"))
	}

	if r := platformConfirmed(t, "P11.7", "deployable", "notification", "remove", apiID, nid); platformStr(r, "status") != "removed" {
		t.Fatalf("notification remove: %s", platformStr(r, "status"))
	}

	if p117RawNotification(t, dep, nid) != nil {
		t.Fatal("raw notification after remove: still listed")
	}

	p117Exit(t, 5, "deployable", "notification", "remove", apiID, nid)
}

// p117Lineage: lineage over a fixed window ending 10 minutes ago equals the
// raw GET over the same window (nodes, edges, window).
func p117Lineage(t *testing.T, dep, apiID string) {
	t.Helper()

	to := time.Now().Add(-10 * time.Minute).UnixMilli()
	from := to - time.Hour.Milliseconds()
	fs, ts := strconv.FormatInt(from, 10), strconv.FormatInt(to, 10)

	shape := func(m map[string]any) string {
		nodes, _ := m["nodes"].([]any)
		edges, _ := m["edges"].([]any)
		w, _ := json.Marshal(m["window"])

		return strconv.Itoa(len(nodes)) + "/" + strconv.Itoa(len(edges)) + "/" + string(w)
	}

	sandwich(t, func() string {
		var raw map[string]any

		platformRawJSON(t, dep+"/lineage?from="+fs+"&to="+ts, &raw)

		return shape(raw)
	}, func() string {
		return shape(aiOK(t, "P11.7", "deployable", "lineage", apiID, "--from", fs, "--to", ts))
	})
}
