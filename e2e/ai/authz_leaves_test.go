//go:build e2e_gamma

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

package aie2e

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A2b.10: policy get|list|update|disable|validate and schema base
// get|create|get|list|validate end to end on objects of this run (07 §19
// DoD): create -> read-back -> idempotent rerun -> refusal without a token
// -> confirmed -> rerun -> gone (exit 5) -> teardown.
func TestA2b_10_PolicyAndSchemaLeaves(t *testing.T) {
	requireWrite(t)

	_, target := runPDP(t, "A2b.10", "a210-pdp")

	id, text := a210PolicyReads(t, target)
	a210PolicyValidate(t, target, text)
	a210PolicyUpdate(t, id)
	a210PolicyDisable(t, id)
	a210SchemaReads(t)
	schemaID := a210SchemaCreate(t, target)
	a210SchemaGone(t, schemaID)
}

// a210PolicyReads creates a DRAFT policy (W) and reads it back through get
// (JSON and --text) and list (--status/--type filters, -o id).
func a210PolicyReads(t *testing.T, target string) (string, string) {
	t.Helper()

	file := harmlessPolicy(t)
	name := runPrefix() + "a210"

	created := authzMustJSON(t, "A2b.10", "ai", "authz", "policy", "create", "--name", name, "--type", "MCP", "--text-file", file, "--target", target)
	id, _ := created["id"].(string)
	cleanupPolicy(t, id)

	got := authzMustJSON(t, "A2b.10", "ai", "authz", "policy", "get", id)
	if got["name"] != name || got["status"] != "DRAFT" || got["policyType"] != "MCP" || !strings.Contains(strings.Join(anyStrings(got["targets"]), ","), target) {
		t.Fatalf("get: %v %v %v %v", got["name"], got["status"], got["policyType"], got["targets"])
	}

	raw, _ := os.ReadFile(file)
	if r := runCLI(t, "A2b.10", CLIOpts{}, "gctl", "ai", "authz", "policy", "get", id, "--text"); r.Code != 0 || strings.TrimSpace(r.Stdout) != strings.TrimSpace(string(raw)) {
		t.Fatalf("get --text: exit %d, text matches %v", r.Code, strings.TrimSpace(r.Stdout) == strings.TrimSpace(string(raw)))
	}

	list := authzMustJSON(t, "A2b.10", "ai", "authz", "policy", "list", "--status", "DRAFT", "--type", "MCP", "--all")
	if !listHasID(list["data"], id) {
		t.Fatal("list --status DRAFT --type MCP --all: the policy is not listed")
	}

	for _, item := range anySlice(list["data"]) {
		if field(item, "status") != "DRAFT" || field(item, "policyType") != "MCP" {
			t.Fatalf("list filters: an item is %v/%v", field(item, "status"), field(item, "policyType"))
		}
	}

	if r := runCLI(t, "A2b.10", CLIOpts{}, "gctl", "ai", "authz", "policy", "list", "--status", "DRAFT", "--all", "-o", "id"); r.Code != 0 || !strings.Contains(r.Stdout, id) {
		t.Fatalf("list -o id: exit %d", r.Code)
	}

	return id, file
}

// a210PolicyValidate: a valid text exits 0 (the policy list is unchanged);
// a syntax error and an unknown target exit 10 with valid false.
func a210PolicyValidate(t *testing.T, target, file string) {
	t.Helper()

	before := rawPolicies(t)

	if out := authzMustJSON(t, "A2b.10", "ai", "authz", "policy", "validate", "--text-file", file, "--target", target); out["valid"] != true {
		t.Fatalf("validate: valid %v", out["valid"])
	}

	bad := filepath.Join(t.TempDir(), "bad.gapl")
	_ = os.WriteFile(bad, []byte("permit(\n"), 0o600)

	for _, c := range [][]string{{"--text-file", bad, "--target", target}, {"--text-file", file, "--target", runPrefix() + "no-such-target"}} {
		r, out := jsonOut(t, "A2b.10", append([]string{"ai", "authz", "policy", "validate"}, c...)...)
		if r.Code != 10 || out["valid"] != false {
			t.Fatalf("validate %v: exit %d, valid %v", c[len(c)-1], r.Code, out["valid"])
		}
	}

	if rawPolicies(t) != before {
		t.Fatal("policy validate changed the stored policies")
	}
}

// a210PolicyUpdate: update of a DRAFT is W (read back, rerun sends
// nothing); --allow-broad-permit plans dangerous and sends nothing on a dry
// run; an update of a policy that is gone exits 5 with no write.
func a210PolicyUpdate(t *testing.T, id string) {
	t.Helper()

	name := runPrefix() + "a210-renamed"
	if out := authzMustJSON(t, "A2b.10", "ai", "authz", "policy", "update", id, "--name", name); out["status"] != "updated" || out["name"] != name {
		t.Fatalf("update --name: %v %v", out["status"], out["name"])
	}

	if field(authzRawJSON(t, authzBase()+"/policies/"+url.PathEscape(id)), "name") != name {
		t.Fatal("update --name: the stored name is not the new one")
	}

	zeroWrites(t, "policy update --name again", func() {
		if out := authzMustJSON(t, "A2b.10", "ai", "authz", "policy", "update", id, "--name", name); out["status"] != "unchanged" {
			t.Fatalf("update again: %v", out["status"])
		}
	})

	broad := filepath.Join(t.TempDir(), "broad.gapl")
	_ = os.WriteFile(broad, []byte("permit(principal, action, resource);\n"), 0o600)

	zeroWrites(t, "policy update --allow-broad-permit --dry-run", func() {
		if plan := authzMustJSON(t, "A2b.10", "ai", "authz", "policy", "update", id, "--text-file", broad, "--allow-broad-permit", "--dry-run"); plan["tier"] != "dangerous" {
			t.Fatalf("broad permit plan tier: %v", plan["tier"])
		}

		if r, _ := jsonOut(t, "A2b.10", "ai", "authz", "policy", "update", id, "--text-file", broad); r.Code != 10 {
			t.Fatalf("broad permit without --allow-broad-permit: exit %d, want 10", r.Code)
		}
	})

	gone := "99999999-9999-4999-8999-999999999999"
	zeroWrites(t, "policy update of a missing policy", func() {
		if r, _ := jsonOut(t, "A2b.10", "ai", "authz", "policy", "update", gone, "--name", name); r.Code != 5 {
			t.Fatalf("update of a missing policy: exit %d, want 5", r.Code)
		}
	})
}

// a210PolicyDisable: disable of a DRAFT exits 6 with no write (the server
// refuses that transition); after a deploy, disable is refused without a
// token, then confirmed (stored DISABLED); a rerun is unchanged with no
// write; after the delete it exits 5 with no write.
func a210PolicyDisable(t *testing.T, id string) {
	t.Helper()

	zeroWrites(t, "policy disable of a DRAFT", func() {
		for _, extra := range [][]string{nil, {"--dry-run"}} {
			if r, _ := jsonOut(t, "A2b.10", append([]string{"ai", "authz", "policy", "disable", id}, extra...)...); r.Code != 6 {
				t.Fatalf("disable of a DRAFT %v: exit %d, want 6", extra, r.Code)
			}
		}
	})

	authzConfirmed(t, "A2b.10", "ai", "authz", "policy", "deploy", id)
	eventually(t, 30*time.Second, time.Second, func() (bool, string) {
		s, _ := field(authzRawJSON(t, authzBase()+"/policies/"+url.PathEscape(id)), "status").(string)

		return s == "DEPLOYED", s
	})

	refusedAndUnchanged(t, "A2b.10", "ai", "authz", "policy", "disable", id)

	if out := authzConfirmed(t, "A2b.10", "ai", "authz", "policy", "disable", id); out["status"] != "disabled" || out["policyStatus"] != "DISABLED" {
		t.Fatalf("disable: %v %v", out["status"], out["policyStatus"])
	}

	if field(authzRawJSON(t, authzBase()+"/policies/"+url.PathEscape(id)), "status") != "DISABLED" {
		t.Fatal("disable: the stored policy is not DISABLED")
	}

	zeroWrites(t, "policy disable again", func() {
		if out := authzMustJSON(t, "A2b.10", "ai", "authz", "policy", "disable", id); out["status"] != "unchanged" {
			t.Fatalf("disable again: %v", out["status"])
		}
	})

	if out := authzConfirmed(t, "A2b.10", "ai", "authz", "policy", "delete", id); out["status"] != "deleted" {
		t.Fatalf("delete: %v", out["status"])
	}

	goneAndRerunExits5(t, "A2b.10", "ai", "authz", "policy", "disable", id)
	zeroWrites(t, "policy disable of a deleted policy", func() {
		if r, _ := jsonOut(t, "A2b.10", "ai", "authz", "policy", "disable", id); r.Code != 5 {
			t.Fatalf("disable after delete: exit %d, want 5", r.Code)
		}
	})
}

// a210SchemaReads: base get (and --parsed) equal the raw reads; schema
// validate of a valid text exits 0 and of an invalid one exits 10, and
// neither changes the base schema.
func a210SchemaReads(t *testing.T) {
	t.Helper()

	before := rawBaseSchema(t)

	if out := authzMustJSON(t, "A2b.10", "ai", "authz", "schema", "base", "get"); fingerprintJSON(out) != before {
		t.Fatal("schema base get differs from the raw read")
	}

	authzMustJSON(t, "A2b.10", "ai", "authz", "schema", "base", "get", "--parsed")

	bad := filepath.Join(t.TempDir(), "bad.schema")
	_ = os.WriteFile(bad, []byte("entity ;;\n"), 0o600)

	if r, out := jsonOut(t, "A2b.10", "ai", "authz", "schema", "validate", "-f", bad); r.Code != 10 || out["valid"] != false || len(anySlice(out["errors"])) == 0 {
		t.Fatalf("schema validate of an invalid text: exit %d, valid %v", r.Code, out["valid"])
	}

	if out := authzMustJSON(t, "A2b.10", "ai", "authz", "schema", "validate", "-f", filepath.Join("testdata", "authz", "harmless.schema")); out["valid"] != true {
		t.Fatalf("schema validate: valid %v", out["valid"])
	}

	if rawBaseSchema(t) != before {
		t.Fatal("schema validate changed the base schema")
	}
}

// a210SchemaCreate: schema create (D) is refused without a token (only the
// impact preview is sent), then confirmed; get and list read it back (name,
// targets, text); a second create of the same name, or of another name on
// the same target, exits 6 with no write.
func a210SchemaCreate(t *testing.T, target string) string {
	t.Helper()

	name := runPrefix() + "a210-schema"
	file := filepath.Join("testdata", "authz", "harmless.schema")
	args := []string{"ai", "authz", "schema", "create", "--name", name, "--schema-file", file, "--target", target}

	before := authzNonGET(t)
	if r, _ := jsonOut(t, "A2b.10", args...); r.Code != 2 {
		t.Fatalf("schema create without a token: exit %d, want 2", r.Code)
	}

	if n := authzNonGET(t) - before; n != previewPOSTs(t, before) {
		t.Fatalf("schema create without a token sent %d write(s) besides the impact preview", n-previewPOSTs(t, before))
	}

	out := authzConfirmed(t, "A2b.10", args...)
	id, _ := out["id"].(string)

	t.Cleanup(func() {
		if status, _ := rawGet(t, authzBase()+"/schemas/"+url.PathEscape(id)+"/parsed"); status == http.StatusOK {
			code, _ := rawDoJSON(t, http.MethodDelete, authzBase()+"/schemas/"+url.PathEscape(id), nil)
			t.Logf("cleanup schema: %d", code)
		}
	})

	if out["status"] != "created" || out["name"] != name {
		t.Fatalf("create: %v %v", out["status"], out["name"])
	}

	raw, _ := os.ReadFile(file)
	got := authzMustJSON(t, "A2b.10", "ai", "authz", "schema", "get", id)

	if got["name"] != name || got["schema"] != string(raw) || strings.Join(anyStrings(got["targets"]), ",") != target {
		t.Fatalf("get: name %v, text matches %v, targets %v", got["name"], got["schema"] == string(raw), got["targets"])
	}

	if !listHasID(authzMustJSON(t, "A2b.10", "ai", "authz", "schema", "list")["data"], id) {
		t.Fatal("schema list: the schema is not listed")
	}

	zeroWrites(t, "schema create again", func() {
		if r, _ := jsonOut(t, "A2b.10", args...); r.Code != 6 {
			t.Fatalf("schema create again: exit %d, want 6", r.Code)
		}

		other := []string{"ai", "authz", "schema", "create", "--name", name + "-2", "--schema-file", file, "--target", target, "--dry-run"}
		if r, _ := jsonOut(t, "A2b.10", other...); r.Code != 6 {
			t.Fatalf("schema create on a taken target: exit %d, want 6", r.Code)
		}
	})

	return id
}

// a210SchemaGone: after the delete, get and get --parsed exit 5 and the
// delete rerun exits 5, with no write.
func a210SchemaGone(t *testing.T, id string) {
	t.Helper()

	if out := authzConfirmed(t, "A2b.10", "ai", "authz", "schema", "delete", id); out["status"] != "deleted" {
		t.Fatalf("schema delete: %v", out["status"])
	}

	zeroWrites(t, "schema reads after the delete", func() {
		for _, extra := range [][]string{nil, {"--parsed"}} {
			if r, _ := jsonOut(t, "A2b.10", append([]string{"ai", "authz", "schema", "get", id}, extra...)...); r.Code != 5 {
				t.Fatalf("schema get %v after delete: exit %d, want 5", extra, r.Code)
			}
		}
	})

	goneAndRerunExits5(t, "A2b.10", "ai", "authz", "schema", "delete", id)
}

func rawPolicies(t *testing.T) string {
	t.Helper()

	b, _ := json.Marshal(authzRawJSON(t, authzBase()+"/policies?page=1&perPage=100"))

	return fingerprint(string(b))
}

func rawBaseSchema(t *testing.T) string {
	t.Helper()

	return fingerprintJSON(authzRawJSON(t, authzBase()+"/schema"))
}

func fingerprintJSON(v any) string {
	b, _ := json.Marshal(v)

	return fingerprint(string(b))
}

func anySlice(v any) []any {
	s, _ := v.([]any)

	return s
}

func anyStrings(v any) []string {
	var out []string

	for _, x := range anySlice(v) {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}

	return out
}

func listHasID(items any, id string) bool {
	for _, item := range anySlice(items) {
		if field(item, "id") == id {
			return true
		}
	}

	return false
}
