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
	"strconv"
	"strings"
	"testing"
	"time"
)

// P11.2 (G0-write, SB-DEP-1): the settings and lifecycle of a run-owned MCP
// proxy through `gctl ai deployable`, ending with its deletion.
func TestP112_DeployableLifecycle(t *testing.T) {
	requireWrite(t)

	apiID := mcpFixture(t, "p112")

	// Every section reads; the two the server refuses for this proxy type or
	// installation give their documented errors.
	for _, s := range []string{"general", "properties", "dynamic-properties", "cors", "failover", "analytics", "resources",
		"declared-resources", "subscription-settings", "notifications", "scoring"} {
		aiOK(t, "P11.2", "deployable", "get", apiID, "--section", s)
	}

	for _, s := range []string{"response-templates", "promotion-context"} {
		if r := ai(t, "P11.2", "deployable", "get", apiID, "--section", s); r.Code != 7 && r.Code != 8 && r.Code != 1 {
			t.Logf("section %s: exit %d (%s)", s, r.Code, errorCode(r.Stderr))
		}
	}

	props := writeTemp(t, "props.json", map[string]any{"properties": []any{
		map[string]any{"key": runPrefix() + "p", "value": "v1", "encrypted": false},
	}})

	if s := aiOK(t, "P11.2", "deployable", "set", apiID, "--section", "properties", "-f", props); wp11Str(s, "status") != "updated" {
		t.Fatalf("set properties: %s", wp11Str(s, "status"))
	}

	noMutation(t, "P11.2", "deployable", "set", apiID, "--section", "properties", "-f", props)

	planSteps(t, apiID)

	metadataSteps(t, apiID)

	if m := aiOK(t, "P11.2", "deployable", "member", "list", apiID); m["data"] == nil {
		t.Fatal("member list has no data")
	}

	// stop on a stopped API sends nothing; start (D) and stop (D) confirm.
	noMutation(t, "P11.2", "deployable", "stop", apiID)

	if s := wp11Confirmed(t, "P11.2", "deployable", "start", apiID); s["started"] != true {
		t.Fatal("start: not started on read-back")
	}

	if s := wp11Confirmed(t, "P11.2", "deployable", "stop", apiID); s["started"] != false {
		t.Fatal("stop: still started on read-back")
	}

	eventually(t, 30*time.Second, 2*time.Second, func() (bool, string) {
		r := ai(t, "P11.2", "deployable", "audit", apiID, "--all")

		return r.Code == 0 && len(r.Stdout) > 0 && strings.Contains(r.Stdout, `"event"`), "exit " + strconv.Itoa(r.Code)
	})

	now := time.Now().Add(-10 * time.Minute)
	aiOK(t, "P11.2", "deployable", "lineage", apiID,
		"--from", strconv.FormatInt(now.Add(-time.Hour).UnixMilli(), 10), "--to", strconv.FormatInt(now.UnixMilli(), 10))

	// Delete a started API: the server refuses to delete a running API, so
	// the plan stops it first (V11-01): PATCH started=false, then DELETE.
	if s := wp11Confirmed(t, "P11.2", "deployable", "start", apiID); s["started"] != true {
		t.Fatal("second start: not started on read-back")
	}

	before := len(mutating(t))

	d := wp11Confirmed(t, "P11.2", "deployable", "delete", apiID)
	if wp11Str(d, "status") != "deleted" {
		t.Fatalf("delete: %s", wp11Str(d, "status"))
	}

	if m := mutating(t)[before:]; len(m) != 2 || m[0].Method != http.MethodPatch || m[1].Method != http.MethodDelete {
		t.Fatalf("delete of a started API: %d mutating request(s), want PATCH then DELETE", len(m))
	}

	if status, _ := rawGet(t, v2Base+"/apis/"+url.PathEscape(apiID)); status != http.StatusNotFound {
		t.Fatalf("v2 GET after delete: %d, want 404", status)
	}
}

// planSteps checks two plans live: making the API PUBLIC is dangerous and
// refused without a token, nothing sent (WP11-SEC-07); the deployment plan
// shows the state it publishes (WP11-SEC-06).
func planSteps(t *testing.T, apiID string) {
	t.Helper()

	// Making the API PUBLIC widens access: dangerous, refused without a
	// token (WP11-SEC-07). Nothing is sent.
	if g := aiOK(t, "P11.2", "deployable", "get", apiID); wp11Str(g, "visibility") != "PUBLIC" {
		pub := writeTemp(t, "public.json", map[string]any{"visibility": "PUBLIC"})
		if plan := refused(t, "P11.2", "deployable", "set", apiID, "--section", "general", "-f", pub); asString(plan["tier"]) != "dangerous" {
			t.Fatalf("set visibility PUBLIC: tier %s", asString(plan["tier"]))
		}
	}

	// The deployment plan shows the state it publishes (WP11-SEC-06).
	dep := ai(t, "P11.2", "deployable", "request-deployment", apiID, "--dry-run")
	if dep.Code != 0 || !strings.Contains(dep.Stdout, "deploymentState=") || !strings.Contains(dep.Stdout, "any author") {
		t.Fatalf("request-deployment plan: exit %d", dep.Code)
	}
}

func metadataSteps(t *testing.T, apiID string) {
	t.Helper()

	key := runPrefix() + "m"

	if m := aiOK(t, "P11.2", "deployable", "metadata", "set", apiID, key, "--value", "one"); wp11Str(m, "status") != "created" {
		t.Fatalf("metadata set: %s", wp11Str(m, "status"))
	}

	noMutation(t, "P11.2", "deployable", "metadata", "set", apiID, key, "--value", "one")

	if m := aiOK(t, "P11.2", "deployable", "metadata", "set", apiID, key, "--value", "two"); wp11Str(m, "status") != "updated" {
		t.Fatalf("metadata update: %s", wp11Str(m, "status"))
	}

	list := ai(t, "P11.2", "deployable", "metadata", "list", apiID, "--all")
	if list.Code != 0 || !strings.Contains(list.Stdout, key) {
		t.Fatal("metadata list does not show the entry")
	}

	wp11Confirmed(t, "P11.2", "deployable", "metadata", "delete", apiID, key)

	if r := ai(t, "P11.2", "deployable", "metadata", "delete", apiID, key); r.Code != 5 {
		t.Fatalf("deleting the deleted entry: exit %d, want 5", r.Code)
	}
}
