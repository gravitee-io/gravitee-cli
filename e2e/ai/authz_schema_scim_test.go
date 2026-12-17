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
	"strings"
	"testing"
)

// A2b.11: schema update|delete|impact|delete-impact and scim connection
// create|get|delete|limits|capabilities|discover end to end on objects of
// this run, plus the agent path of the base schema singleton up to the
// write (07 P1b-8: schema base set|delete are never confirmed live).
func TestA2b_11_SchemaAndScimLeaves(t *testing.T) {
	requireWrite(t)

	t.Run("schema", a211Schema)
	t.Run("base schema", a211BaseSchema)
	t.Run("scim connection", a211Scim)
}

// a211Schema: impact persists nothing → two schemas on two run PDPs →
// delete-impact equals the raw read → update (D) refused, then confirmed
// and read back raw → rerun unchanged → a name or target the other schema
// holds, or two gateways, exit 6 / 6 / 2 with no write → delete refused,
// then confirmed → delete-impact, update and the delete rerun exit 5.
func a211Schema(t *testing.T) {
	_, ta := runPDP(t, "A2b.11", "a211-pdp-a")
	_, tb := runPDP(t, "A2b.11", "a211-pdp-b")
	file := filepath.Join("testdata", "authz", "harmless.schema")
	name := runPrefix() + "a211-a"

	before := rawSchemas(t)
	if out := authzMustJSON(t, "A2b.11", "ai", "authz", "schema", "impact", "--name", name, "--schema-file", file, "--target", ta); out["brokenTotal"] == nil {
		t.Fatalf("schema impact: no brokenTotal in %v", keys(out))
	}

	if rawSchemas(t) != before {
		t.Fatal("schema impact persisted something")
	}

	ida := a211CreateSchema(t, name, file, ta)
	idb := a211CreateSchema(t, runPrefix()+"a211-b", file, tb)

	_, raw := rawGet(t, authzBase()+"/schemas/"+url.PathEscape(ida)+"/delete-impact")

	var want any
	_ = json.Unmarshal(raw, &want)

	if out := authzMustJSON(t, "A2b.11", "ai", "authz", "schema", "delete-impact", ida); fingerprintJSON(out) != fingerprintJSON(want) {
		t.Fatal("schema delete-impact differs from the raw read")
	}

	a211SchemaUpdate(t, ida, ta, tb)
	a211ServerOneGateway(t, ta)

	del := []string{"ai", "authz", "schema", "delete", ida}
	refusedWithPreviewsOnly(t, "A2b.11", del...)

	if out := authzConfirmed(t, "A2b.11", del...); out["status"] != "deleted" {
		t.Fatalf("schema delete: %v", out["status"])
	}

	if listHasID(authzRawJSON(t, authzBase()+"/schemas"), ida) {
		t.Fatal("the deleted schema is still listed")
	}

	zeroWrites(t, "schema leaves on a deleted schema", func() {
		for _, args := range [][]string{
			{"schema", "delete-impact", ida},
			{"schema", "update", ida, "--schema-file", file},
			{"schema", "update", ida, "--schema-file", file, "--dry-run"},
		} {
			if r, _ := jsonOut(t, "A2b.11", append([]string{"ai", "authz"}, args...)...); r.Code != 5 {
				t.Fatalf("%v after the delete: exit %d, want 5", args[:2], r.Code)
			}
		}
	})

	goneAndRerunExits5(t, "A2b.11", del...)

	if out := authzConfirmed(t, "A2b.11", "ai", "authz", "schema", "delete", idb); out["status"] != "deleted" {
		t.Fatalf("schema delete b: %v", out["status"])
	}
}

// a211CreateSchema creates a schema of this run (D, confirmed) and deletes
// it at cleanup if it is still there.
func a211CreateSchema(t *testing.T, name, file, target string) string {
	t.Helper()

	out := authzConfirmed(t, "A2b.11", "ai", "authz", "schema", "create", "--name", name, "--schema-file", file, "--target", target)
	id, _ := out["id"].(string)

	if id == "" || out["status"] != "created" {
		t.Fatalf("schema create: %v", out["status"])
	}

	t.Cleanup(func() {
		if status, _ := rawGet(t, authzBase()+"/schemas/"+url.PathEscape(id)+"/parsed"); status == http.StatusOK {
			code, _ := rawDoJSON(t, http.MethodDelete, authzBase()+"/schemas/"+url.PathEscape(id), nil)
			t.Logf("cleanup schema: %d", code)
		}
	})

	return id
}

// a211SchemaUpdate: a text update is D (refused without a token, the plan
// is dangerous), confirmed and read back from the raw list; the rerun is
// unchanged with no write; conflicts are refused before the plan.
func a211SchemaUpdate(t *testing.T, id, own, other string) {
	t.Helper()

	text := "entity DrE2eThing;\nentity DrE2eOther;\n"
	file := filepath.Join(t.TempDir(), "updated.schema")
	_ = os.WriteFile(file, []byte(text), 0o600)
	args := []string{"ai", "authz", "schema", "update", id, "--schema-file", file}

	refusedWithPreviewsOnly(t, "A2b.11", args...)

	if _, plan := jsonOut(t, "A2b.11", append(args, "--dry-run")...); plan["tier"] != "dangerous" {
		t.Fatalf("schema update plan tier %v, want dangerous", plan["tier"])
	}

	if out := authzConfirmed(t, "A2b.11", args...); out["status"] != "updated" {
		t.Fatalf("schema update: %v", out["status"])
	}

	stored := a211RawSchema(t, id)
	if stored["schema"] != text || strings.Join(anyStrings(stored["targets"]), ",") != own {
		t.Fatalf("raw read-back: text matches %v, targets %v", stored["schema"] == text, stored["targets"])
	}

	zeroWrites(t, "schema update rerun and refused updates", func() {
		if out := authzMustJSON(t, "A2b.11", args...); out["status"] != "unchanged" {
			t.Fatalf("schema update rerun: %v", out["status"])
		}

		for _, c := range []struct {
			args []string
			code int
		}{
			{[]string{"--target", other}, 6},
			{[]string{"--name", runPrefix() + "a211-b"}, 6},
			{[]string{"--target", own, "--target", other}, 2},
			// Two tag forms of one targetPdpId are two gateways to the
			// server (a211ServerOneGateway), so gctl refuses them too.
			{[]string{"--target", own + "@t1", "--target", own + "@t2"}, 2},
			{[]string{"--target", own, "--target", own + "@t1"}, 2},
		} {
			if r, _ := jsonOut(t, "A2b.11", append([]string{"ai", "authz", "schema", "update", id, "--dry-run"}, c.args...)...); r.Code != c.code {
				t.Fatalf("schema update %v: exit %d, want %d", c.args, r.Code, c.code)
			}
		}
	})

	if fingerprintJSON(a211RawSchema(t, id)) != fingerprintJSON(stored) {
		t.Fatal("a refused update changed the schema")
	}
}

// a211ServerOneGateway is the server control for gctl's one-gateway rule
// (nonpersist impact preview, raw): a targetPdpId with a tag form of
// itself is refused as two gateways (400 InvalidArgument), while the same
// target named twice is one gateway.
func a211ServerOneGateway(t *testing.T, own string) {
	t.Helper()

	text, _ := os.ReadFile(filepath.Join("testdata", "authz", "harmless.schema"))
	impact := func(targets ...string) (int, map[string]any) {
		code, raw := rawDoJSON(t, http.MethodPost, authzBase()+"/schemas/impact",
			map[string]any{"name": runPrefix() + "a211-gw", "schema": string(text), "targets": targets})

		var m map[string]any
		_ = json.Unmarshal(raw, &m)

		return code, m
	}

	if code, m := impact(own, own+"@t1"); code != http.StatusBadRequest || m["error"] != "InvalidArgument" {
		t.Fatalf("server: a target with its own tag form: %d %v, want 400 InvalidArgument", code, m["error"])
	}

	code, m := impact(own, own)
	t.Logf("server: one target named twice: %d %v", code, m["error"])

	if r, _ := jsonOut(t, "A2b.11", "ai", "authz", "schema", "impact", "--name", runPrefix()+"a211-gw",
		"--schema-file", filepath.Join("testdata", "authz", "harmless.schema"), "--target", own, "--target", own); (r.Code == 0) != (code == http.StatusOK) {
		t.Fatalf("gctl impact with one target named twice: exit %d, server %d", r.Code, code)
	}
}

func a211RawSchema(t *testing.T, id string) map[string]any {
	t.Helper()

	for _, item := range anySlice(authzRawJSON(t, authzBase()+"/schemas")) {
		if m, _ := item.(map[string]any); m["id"] == id {
			return m
		}
	}

	t.Fatalf("schema %s is not listed", id)

	return nil
}

// a211BaseSchema: the agent path of the base schema singleton up to the
// write. set and delete plan as dangerous with a token, are refused
// without one, an invalid text exits 10; only the validate preview is
// sent and the base schema is unchanged (P1b-8: never confirmed live).
func a211BaseSchema(t *testing.T) {
	before := rawBaseSchema(t)
	stored, _ := field(authzRawJSON(t, authzBase()+"/schema"), "schema").(string)
	file := filepath.Join("testdata", "authz", "harmless.schema")
	text, _ := os.ReadFile(file)

	bad := filepath.Join(t.TempDir(), "bad.schema")
	_ = os.WriteFile(bad, []byte("entity ;;\n"), 0o600)

	t.Logf("base schema: stored text set %v, equals the harmless file %v", stored != "", stored == string(text))

	start := authzNonGET(t)

	for _, args := range [][]string{{"set", "-f", file}, {"delete"}} {
		full := append([]string{"ai", "authz", "schema", "base"}, args...)

		_, plan := jsonOut(t, "A2b.11", append(full, "--dry-run")...)
		if tok, _ := plan["confirmToken"].(string); plan["tier"] != "dangerous" || !strings.HasPrefix(tok, "gct1.") {
			t.Fatalf("schema base %s --dry-run: tier %v, token %v", args[0], plan["tier"], strings.HasPrefix(tok, "gct1."))
		}

		// Already in the wanted state: unchanged, nothing to refuse.
		noop := (args[0] == "set" && stored == string(text)) || (args[0] == "delete" && stored == "")

		r, out := jsonOut(t, "A2b.11", full...)
		if (noop && (r.Code != 0 || out["status"] != "unchanged")) || (!noop && r.Code != 2) {
			t.Fatalf("schema base %s without a token: exit %d (stored state matches: %v)", args[0], r.Code, noop)
		}
	}

	if r, _ := jsonOut(t, "A2b.11", "ai", "authz", "schema", "base", "set", "-f", bad); r.Code != 10 {
		t.Fatalf("schema base set of an invalid text: exit %d, want 10", r.Code)
	}

	if n := authzNonGET(t) - start; n != previewPOSTs(t, start) {
		t.Fatalf("the base schema leaves sent %d write(s) besides the validate previews", n-previewPOSTs(t, start))
	}

	if rawBaseSchema(t) != before {
		t.Fatal("the base schema changed")
	}
}

// a211Scim: limits equal the raw read → create (W) dry run sends nothing →
// create (token from -f, never printed) → raw and get read-back (no token
// key) → rerun exit 6 → capabilities and discover <id> agree with the raw
// stored capabilities → discover of a draft URL → delete refused, then
// confirmed → get, capabilities, discover and the delete rerun exit 5.
func a211Scim(t *testing.T) {
	_, raw := rawGet(t, authzBase()+"/scim/connections/_limits")

	var limits any
	_ = json.Unmarshal(raw, &limits)

	if out := authzMustJSON(t, "A2b.11", "ai", "authz", "scim", "connection", "limits"); fingerprintJSON(out) != fingerprintJSON(limits) {
		t.Fatal("scim connection limits differs from the raw read")
	}

	name := runPrefix() + "a211-scim"
	token := "dr-e2e-synthetic-" + runID + "-a211-token"
	file := filepath.Join(t.TempDir(), "conn.json")
	body, _ := json.Marshal(map[string]any{
		"name": name, "slug": name, "baseUrl": "https://example.com/scim", "authType": "BEARER", "enabled": false, "token": token,
	})
	_ = os.WriteFile(file, body, 0o600)
	create := []string{"ai", "authz", "scim", "connection", "create", "-f", file}

	zeroWrites(t, "scim connection create --dry-run", func() {
		if _, plan := jsonOut(t, "A2b.11", append(create, "--dry-run")...); plan["tier"] != "write" {
			t.Fatalf("create plan tier %v, want write", plan["tier"])
		}
	})

	r, out := jsonOut(t, "A2b.11", create...)
	if r.Code != 0 || out["status"] != "created" || strings.Contains(r.Stdout+r.Stderr, token) {
		t.Fatalf("create: exit %d, status %v, token printed %v", r.Code, out["status"], strings.Contains(r.Stdout+r.Stderr, token))
	}

	id, _ := out["id"].(string)
	conn := authzBase() + "/scim/connections/" + url.PathEscape(id)

	t.Cleanup(func() {
		if status, _ := rawGet(t, conn); status == http.StatusOK {
			code, _ := rawDoJSON(t, http.MethodDelete, conn, nil)
			t.Logf("cleanup scim connection: %d", code)
		}
	})

	a211ScimReadBack(t, id, name, token)

	zeroWrites(t, "scim connection create again", func() {
		if r, _ := jsonOut(t, "A2b.11", create...); r.Code != 6 {
			t.Fatalf("create again: exit %d, want 6", r.Code)
		}
	})

	a211ScimProbes(t, id)

	del := []string{"ai", "authz", "scim", "connection", "delete", id}
	refusedAndUnchanged(t, "A2b.11", del...)

	if out := authzConfirmed(t, "A2b.11", del...); out["status"] != "deleted" {
		t.Fatalf("delete: %v", out["status"])
	}

	if status, _ := rawGet(t, conn); status != http.StatusNotFound {
		t.Fatalf("raw GET after the delete: %d, want 404", status)
	}

	zeroWrites(t, "scim leaves on a deleted connection", func() {
		for _, args := range [][]string{{"get", id}, {"capabilities", id}, {"discover", id}, {"discover", id, "--dry-run"}} {
			if r, _ := jsonOut(t, "A2b.11", append([]string{"ai", "authz", "scim", "connection"}, args...)...); r.Code != 5 {
				t.Fatalf("connection %s after the delete: exit %d, want 5", args[0], r.Code)
			}
		}
	})

	goneAndRerunExits5(t, "A2b.11", del...)
}

// a211ScimReadBack: the stored connection holds what was sent, has no
// token key, and get prints the same plain fields.
func a211ScimReadBack(t *testing.T, id, name, token string) {
	t.Helper()

	stored, _ := authzRawJSON(t, authzBase()+"/scim/connections/"+url.PathEscape(id)).(map[string]any)
	if _, ok := stored["token"]; ok || stored["name"] != name || stored["slug"] != name || stored["baseUrl"] != "https://example.com/scim" || stored["enabled"] != false {
		t.Fatalf("raw read-back: name %v, slug %v, baseUrl %v, enabled %v, token key %v", stored["name"], stored["slug"], stored["baseUrl"], stored["enabled"], ok)
	}

	r, got := jsonOut(t, "A2b.11", "ai", "authz", "scim", "connection", "get", id)
	if r.Code != 0 || strings.Contains(r.Stdout+r.Stderr, token) {
		t.Fatalf("get: exit %d", r.Code)
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	for _, k := range []string{"id", "name", "slug", "source", "baseUrl", "authType", "enabled", "scope"} {
		if got[k] != stored[k] {
			t.Fatalf("get %s = %v, raw %v", k, got[k], stored[k])
		}
	}
}

// a211ScimProbes: capabilities equals the raw stored view; discover <id>
// (W, no token) refreshes it and reads it back (the CLI checks; here the
// raw view must agree with the refresh's read); discover of a draft URL
// stores nothing.
func a211ScimProbes(t *testing.T, id string) {
	t.Helper()

	path := authzBase() + "/scim/connections/" + url.PathEscape(id) + "/_capabilities"

	caps := authzMustJSON(t, "A2b.11", "ai", "authz", "scim", "connection", "capabilities", id)
	if raw, _ := authzRawJSON(t, path).(map[string]any); caps["outcome"] == nil || caps["outcome"] != raw["outcome"] || caps["discovered"] != raw["discovered"] {
		t.Fatalf("capabilities: outcome %v (raw %v)", caps["outcome"], raw["outcome"])
	}

	refreshed := authzMustJSON(t, "A2b.11", "ai", "authz", "scim", "connection", "discover", id)
	read, _ := refreshed["read"].(map[string]any)

	if raw, _ := authzRawJSON(t, path).(map[string]any); read == nil || read["outcome"] != raw["outcome"] {
		t.Fatalf("discover <id>: read %v, stored outcome %v", read != nil, raw["outcome"])
	}

	list := authzBase() + "/scim/connections"
	before := fingerprintJSON(authzRawJSON(t, list))

	if out := authzMustJSON(t, "A2b.11", "ai", "authz", "scim", "connection", "discover", "--base-url", "https://example.com/scim"); out["outcome"] == nil {
		t.Fatalf("discover --base-url: no outcome in %v", keys(out))
	}

	if fingerprintJSON(authzRawJSON(t, list)) != before {
		t.Fatal("discover of a draft URL changed the stored connections")
	}
}

// refusedWithPreviewsOnly runs a D leaf without a token: exit 2, and the
// only non-GET requests are non-persisting previews (impact, validate).
func refusedWithPreviewsOnly(t *testing.T, id string, args ...string) {
	t.Helper()

	start := authzNonGET(t)
	if r, _ := jsonOut(t, id, args...); r.Code != 2 {
		t.Fatalf("%s without a token: exit %d, want 2", strings.Join(args[2:min(5, len(args))], " "), r.Code)
	}

	if n := authzNonGET(t) - start; n != previewPOSTs(t, start) {
		t.Fatalf("%s without a token sent %d write(s) besides the previews", strings.Join(args[2:min(5, len(args))], " "), n-previewPOSTs(t, start))
	}
}
