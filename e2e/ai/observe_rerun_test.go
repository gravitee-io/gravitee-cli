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
	"testing"
)

// The live list, permission and re-run
// checks of the approval-rule and ESM-connection leaves.

// observeListFinds runs a list leaf with --search name and requires exactly
// one item, the object id, and the same total as a raw GET of the
// collection with q=name.
func observeListFinds(t *testing.T, acceptanceID, collection, name, id string, args ...string) {
	t.Helper()

	doc, _ := observeCLI(t, acceptanceID, append(args, "--search", name, "--all")...)
	items, _ := doc["data"].([]any)

	var found []string

	for _, it := range items {
		m, _ := it.(map[string]any)
		if m["name"] == name {
			s, _ := m["id"].(string)
			found = append(found, s)
		}
	}

	if len(found) != 1 || found[0] != id {
		t.Fatalf("%v --search: %d items named like the object, id matches %v", args, len(found), len(found) == 1 && found[0] == id)
	}

	status, raw := rawGet(t, collection+"?q="+url.QueryEscape(name)+"&page=1&perPage=100")
	if status != http.StatusOK {
		t.Fatalf("raw list: %d", status)
	}

	if cli, server := cliTotal(doc), total(raw); cli != server {
		t.Fatalf("%v --search: total %s, raw %s", args, cli, server)
	}
}

// observeDeleteAgain runs a delete leaf on an object already deleted: exit 5
// (not found) from its before-read, and no DELETE is sent.
func observeDeleteAgain(t *testing.T, acceptanceID string, args ...string) {
	t.Helper()

	mark := len(requestsOf(t))
	if r := runCLI(t, acceptanceID, CLIOpts{}, "gctl", append(append([]string{"ai"}, args...), "--dry-run", "-o", "json")...); r.Code != 5 {
		t.Fatalf("%v again: exit %d, want 5", args, r.Code)
	}

	if n := methodsSince(t, mark, http.MethodDelete); n != 0 {
		t.Fatalf("%v again sent %d DELETEs", args, n)
	}
}

// observeCreateExists re-runs a create of a file whose object exists with
// the same values: status "exists", the same id, and no POST.
func observeCreateExists(t *testing.T, acceptanceID, id, file string, args ...string) {
	t.Helper()

	mark := len(requestsOf(t))

	doc, _ := observeCLI(t, acceptanceID, append(args, "-f", file)...)
	if doc["status"] != "exists" || doc["id"] != id {
		t.Fatalf("%v of the same file: status %v, id matches %v", args, doc["status"], doc["id"] == id)
	}

	if n := methodsSince(t, mark, http.MethodPost); n != 0 {
		t.Fatalf("%v of the same file sent %d POSTs", args, n)
	}
}

// observeRefusedCreate runs a create that must be refused as a conflict
// (exit 6) before any POST.
func observeRefusedCreate(t *testing.T, acceptanceID, stdin string, args ...string) {
	t.Helper()

	mark := len(requestsOf(t))

	argv := append(append([]string{"ai"}, args...), "-o", "json")
	if r := runCLIStdin(t, acceptanceID, stdin, append([]string{}, argv...)...); r.Code != 6 {
		t.Fatalf("%v: exit %d, want 6 (%q)", args, r.Code, firstLine(r.Stderr))
	}

	if n := methodsSince(t, mark, http.MethodPost); n != 0 {
		t.Fatalf("%v sent %d POSTs", args, n)
	}
}

// observePermissions checks that connection permissions prints what a raw GET
// answers (keys CONFIGURATION and MEMBER).
func observePermissions(t *testing.T, acceptanceID, path, id string) {
	t.Helper()

	doc, _ := observeCLI(t, acceptanceID, "esm", "connection", "permissions", id)

	status, raw := rawGet(t, path+"/permissions")
	if status != http.StatusOK {
		t.Fatalf("raw permissions: %d", status)
	}

	var want map[string]any
	_ = json.Unmarshal(raw, &want)

	if doc["CONFIGURATION"] == nil || doc["MEMBER"] == nil || len(doc) != len(want) {
		t.Fatalf("permissions keys: CONFIGURATION %v, MEMBER %v, count %d raw %d", doc["CONFIGURATION"] != nil, doc["MEMBER"] != nil, len(doc), len(want))
	}

	for k, v := range want {
		a, _ := json.Marshal(v)
		b, _ := json.Marshal(doc[k])

		if string(a) != string(b) {
			t.Fatalf("permissions %s differ from the raw GET", k)
		}
	}
}

// observeRuleDescriptionUpdate: a description change stays a write (negative
// escalation fixture, live): it runs without a token on the e2e context,
// sends one PUT, and the raw read-back holds it.
func observeRuleDescriptionUpdate(t *testing.T, id, rulePath string) {
	t.Helper()

	patch := observeFile(t, map[string]any{"description": "gctl ai e2e; updated; deleted by its run"})
	if _, tier := observeToken(t, "O12.4", "approval", "rule", "update", id, "-f", patch); tier != "write" {
		t.Fatalf("a description change plans as %q, want write", tier)
	}

	mark := len(requestsOf(t))
	if doc, _ := observeCLI(t, "O12.4", "approval", "rule", "update", id, "-f", patch); doc["status"] != "updated" {
		t.Fatalf("description update: %v", doc["status"])
	}

	if n := methodsSince(t, mark, http.MethodPut); n != 1 {
		t.Fatalf("description update sent %d PUTs, want 1", n)
	}

	_, raw := rawGet(t, rulePath)

	var back map[string]any
	_ = json.Unmarshal(raw, &back)

	if back["description"] != "gctl ai e2e; updated; deleted by its run" {
		t.Fatal("the raw read-back lacks the new description")
	}
}
