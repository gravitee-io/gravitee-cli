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
	"net/url"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// L4.5: provider list/get/services exit 0, services lists openai; L4.6:
// model list counts equal the raw counts (sandwich).
func TestL45_ProviderReads(t *testing.T) {
	requireLive(t)

	list := doc(t, gctl(t, "L4.5", 0, "provider", "list", "--all"))
	sandwich(t, func() string {
		return rawTotal(t, gammaBase+"/modules/aim/providers?page=1&perPage=1")
	}, func() string {
		return totalOf(gctl(t, "L4.5", 0, "provider", "list", "--per-page", "1"))
	})

	// get reads a provider that is not an e2e object: another run (any
	// session) may delete its own provider between the list and the get.
	if id := stableID(listOf(list["data"])); id != "" {
		gctl(t, "L4.5", 0, "provider", "get", id)
	}

	svc := doc(t, gctl(t, "L4.5", 0, "provider", "services"))

	found := false

	for _, s := range listOf(svc["services"]) {
		if strOf(objOf(s), "id") == "openai" {
			found = true
		}
	}

	if !found {
		t.Fatal("provider services does not list openai")
	}

	// services equals the raw _services ids (sandwich on the sorted ids).
	sandwich(t, func() string {
		return idsOf(rawObject(t, gammaBase+"/modules/aim/providers/_services")["services"])
	}, func() string {
		return idsOf(doc(t, gctl(t, "L4.5", 0, "provider", "services"))["services"])
	})
}

// idsOf is the sorted, comma-joined ids of a JSON list of objects.
func idsOf(v any) string {
	var ids []string
	for _, x := range listOf(v) {
		ids = append(ids, strOf(objOf(x), "id"))
	}

	sort.Strings(ids)

	return strings.Join(ids, ",")
}

// stableID is the id of the first listed object whose name is not an e2e
// run's (dr-e2e-…), else the first id.
func stableID(data []any) string {
	for _, d := range data {
		if !strings.HasPrefix(strOf(objOf(d), "name"), "dr-e2e-") {
			return strOf(objOf(d), "id")
		}
	}

	if len(data) > 0 {
		return strOf(objOf(data[0]), "id")
	}

	return ""
}

func TestL46_ModelListCount(t *testing.T) {
	requireLive(t)

	sandwich(t, func() string {
		return rawTotal(t, gammaBase+"/modules/aim/providers/models?page=1&perPage=1")
	}, func() string {
		return totalOf(gctl(t, "L4.6", 0, "model", "list", "--per-page", "2"))
	})
}

func rawTotal(t *testing.T, path string) string {
	t.Helper()

	m := rawObject(t, path)

	return jsonNumber(objOf(m["pagination"])["totalCount"])
}

func totalOf(r Result) string {
	var m map[string]any
	_ = jsonUnmarshal(r.Stdout, &m)

	return jsonNumber(objOf(m["pagination"])["totalCount"])
}

// L4b.1: the provider chain: auth profile, custom provider (no outbound
// call: models declared), models, price, credential rotation and teardown,
// all through the write fence on this run's objects.
func TestL4b1_ProviderChain(t *testing.T) {
	requireWrite(t)

	name := runPrefix() + "1"
	secret := secretValue(t)
	ap := doc(t, gctlIn(t, "L4b.1", secret, 0, "auth-profile", "create", "--name", name, "--strategy", "BEARER", "--secret-stdin"))
	apID := strOf(ap, "id")

	deletedAP := false

	t.Cleanup(func() {
		if !deletedAP {
			cleanupDelete(t, gammaBase+"/modules/aim/auth-profiles/"+url.PathEscape(apID))
		}
	})

	got := gctl(t, "L4b.1", 0, "auth-profile", "get", apID)
	if strings.Contains(got.Stdout+got.Stderr, secret) {
		t.Fatal("auth-profile get printed the secret")
	}

	doc(t, got)
	authProfileCreateRerun(t, apID, name, func() {
		gctlIn(t, "L4b.1", secretValue(t), 6, "auth-profile", "create", "--name", name, "--strategy", "BEARER", "--secret-stdin")
	})

	pname := runPrefix() + "1p"
	p := doc(t, gctl(t, "L4b.1", 0, "provider", "create", "--name", pname, "--target-uri", "https://example.com/v1",
		"--model", runPrefix()+"m1", "--auth-profile", apID))
	pid := strOf(p, "id")

	deletedP := false

	t.Cleanup(func() {
		if !deletedP {
			cleanupDelete(t, gammaBase+"/modules/aim/providers/"+url.PathEscape(pid))
		}
	})

	providerReadBack(t, p, pid, pname, apID)

	// A second create of the same slug stops at the verify: no create.
	if m := mutationsDuring(func() {
		gctl(t, "L4b.1", 6, "provider", "create", "--name", pname, "--target-uri", "https://example.com/v1")
	}); len(m) != 1 {
		t.Fatalf("second create forwarded %d mutation(s), want only the verify", len(m))
	}

	registerModels(t, pid)
	authProfileUsages(t, apID, pid)
	providerModels(t, pid, pname)
	providerCredential(t, pid, apID, secret)

	// delete is dangerous: refused without a token (no call), then
	// confirmed; the raw GET is 404 and a second run stops at the read
	// (exit 5, no call).
	assertNoMutation(t, func() { gctl(t, "L4b.1", 2, "provider", "delete", pid) })

	del := confirmed(t, "L4b.1", "", "provider", "delete", pid)
	if strOf(doc(t, del), "status") != "deleted" {
		t.Fatal("provider delete")
	}

	deletedP = true

	if status, _ := rawGet(t, gammaBase+"/modules/aim/providers/"+url.PathEscape(pid)); status != 404 {
		t.Fatalf("provider still readable: %d", status)
	}

	assertNoMutation(t, func() { gctl(t, "L4b.1", 5, "provider", "delete", pid, "--confirm", "x") })

	authProfileDelete(t, "L4b.1", apID)

	deletedAP = true
}

// authProfileCreateRerun (F1, wp4 completion r1): the create read back
// equals the raw GET; a second create of the same name stops with exit 6
// and forwards nothing, and the server still holds one profile of that name.
func authProfileCreateRerun(t *testing.T, apID, name string, rerun func()) {
	t.Helper()

	raw := rawObject(t, gammaBase+"/modules/aim/auth-profiles/"+url.PathEscape(apID))
	if strOf(raw, "name") != name || strOf(raw, "id") != apID {
		t.Fatal("auth-profile create: the raw profile differs from the request")
	}

	assertNoMutation(t, rerun)

	if n := rawAuthProfilesNamed(t, name); n != 1 {
		t.Fatalf("auth-profile create rerun: the server holds %d profiles named after this run's profile, want 1", n)
	}
}

// authProfileDelete (F2): delete is refused without a token (no call), then
// confirmed; the raw GET is 404 and a second run stops at the read (exit 5,
// no call).
func authProfileDelete(t *testing.T, id, apID string) {
	t.Helper()

	assertNoMutation(t, func() { gctl(t, id, 2, "auth-profile", "delete", apID) })

	if strOf(doc(t, confirmed(t, id, "", "auth-profile", "delete", apID)), "status") != "deleted" {
		t.Fatal("auth-profile delete")
	}

	if status, _ := rawGet(t, gammaBase+"/modules/aim/auth-profiles/"+url.PathEscape(apID)); status != 404 {
		t.Fatalf("auth profile still readable: %d", status)
	}

	assertNoMutation(t, func() { gctl(t, id, 5, "auth-profile", "delete", apID, "--confirm", "x") })
}

// rawAuthProfilesNamed counts the stored auth profiles with a name, over
// every page of the raw list (the server has no name filter).
func rawAuthProfilesNamed(t *testing.T, name string) int {
	t.Helper()

	n := 0

	for page := 1; page <= 100; page++ {
		data := listOf(rawObject(t, gammaBase+"/modules/aim/auth-profiles?page="+strconv.Itoa(page)+"&perPage=100")["data"])
		for _, p := range data {
			if strOf(objOf(p), "name") == name {
				n++
			}
		}

		if len(data) < 100 {
			return n
		}
	}

	t.Fatal("the raw auth profile list has more than 100 pages")

	return n
}

// L4b.1a: auth-profile create from -f (F2): created, the raw GET holds the
// file's name and strategy, a second run stops with exit 6 and forwards
// nothing, then the delete sequence (refusal, 404, exit-5 rerun).
func TestL4b1a_AuthProfileCreateFromFile(t *testing.T) {
	requireWrite(t)

	name := runPrefix() + "1a"
	secret := secretValue(t)
	body := writeFile(t, "profile.json", map[string]any{
		"name": name, "strategy": "BEARER", "credentials": map[string]any{"type": "bearer", "token": secret},
	})

	r := gctl(t, "L4b.1a", 0, "auth-profile", "create", "-f", body)
	if strings.Contains(r.Stdout+r.Stderr, secret) {
		t.Fatal("auth-profile create -f printed the secret")
	}

	ap := doc(t, r)
	apID := strOf(ap, "id")

	t.Cleanup(func() { cleanupIfPresent(t, gammaBase+"/modules/aim/auth-profiles/"+url.PathEscape(apID)) })

	if strOf(ap, "status") != "created" {
		t.Fatalf("auth-profile create -f: status %q", strOf(ap, "status"))
	}

	if raw := rawObject(t, gammaBase+"/modules/aim/auth-profiles/"+url.PathEscape(apID)); strOf(raw, "strategy") != "BEARER" {
		t.Fatal("auth-profile create -f: the raw strategy differs from the file")
	}

	authProfileCreateRerun(t, apID, name, func() { gctl(t, "L4b.1a", 6, "auth-profile", "create", "-f", body) })
	authProfileDelete(t, "L4b.1a", apID)
}

// providerModels: model add/update/price/clear/remove and provider update,
// each with a second run that forwards no PUT.
func providerModels(t *testing.T, pid, pname string) {
	t.Helper()

	m2 := doc(t, gctl(t, "L4b.1", 0, "model", "add", pid, "--name", runPrefix()+"m2"))
	m2ID := strOf(m2, "id")
	registerModels(t, pid)

	assertNoMutation(t, func() { gctl(t, "L4b.1", 0, "model", "add", pid, "--name", runPrefix()+"m2") })

	// model add read-back: the raw provider lists the model under the id
	// the CLI reported; model list --provider holds exactly the provider's
	// raw models (sandwich on the sorted names).
	if modelID(t, pid, runPrefix()+"m2") != m2ID {
		t.Fatal("model add: the raw provider does not list the reported id")
	}

	sandwich(t, func() string {
		var names []string
		for _, m := range listOf(rawObject(t, gammaBase+"/modules/aim/providers/"+url.PathEscape(pid))["models"]) {
			names = append(names, strOf(objOf(m), "name"))
		}

		sort.Strings(names)

		return strings.Join(names, ",")
	}, func() string {
		var names []string
		for _, m := range listOf(doc(t, gctl(t, "L4b.1", 0, "model", "list", "--provider", pid))["data"]) {
			names = append(names, strOf(objOf(m), "name"))
		}

		sort.Strings(names)

		return strings.Join(names, ",")
	})

	gctl(t, "L4b.1", 0, "model", "update", pid, m2ID, "--task-type", "EMBEDDING")

	// model update read-back: the raw model GET holds the new task type.
	if tt := strOf(rawObject(t, gammaBase+"/modules/aim/providers/"+url.PathEscape(pid)+"/models/"+url.PathEscape(m2ID)), "taskType"); tt != "EMBEDDING" {
		t.Fatalf("model update: raw taskType %q, want EMBEDDING", tt)
	}

	assertNoMutation(t, func() { gctl(t, "L4b.1", 0, "model", "update", pid, m2ID, "--task-type", "EMBEDDING") })

	m1ID := modelID(t, pid, runPrefix()+"m1")

	// model get equals the raw model GET (sandwich on the id and name).
	got := doc(t, gctl(t, "L4b.1", 0, "model", "get", pid, m1ID))
	raw1 := rawObject(t, gammaBase+"/modules/aim/providers/"+url.PathEscape(pid)+"/models/"+url.PathEscape(m1ID))

	if strOf(got, "id") != m1ID || strOf(got, "name") != strOf(raw1, "name") || strOf(got, "providerId") != pid {
		t.Fatal("model get differs from the raw model GET")
	}

	priced := doc(t, gctl(t, "L4b.1", 0, "model", "price", pid, m1ID, "--input-per-1m", "1.5", "--output-per-1m", "2"))

	// The after state equals the provider GET read-back (SB-LLM-3).
	raw := rawObject(t, gammaBase+"/modules/aim/providers/"+url.PathEscape(pid))
	for _, m := range listOf(raw["models"]) {
		if mm := objOf(m); strOf(mm, "id") == m1ID {
			po, after := objOf(mm["pricingOverride"]), objOf(priced["after"])
			if jsonNumber(po["inputPer1M"]) != jsonNumber(after["inputPer1M"]) || po["currency"] != after["currency"] {
				t.Fatal("model price after differs from the provider read-back")
			}
		}
	}

	assertNoMutation(t, func() {
		gctl(t, "L4b.1", 0, "model", "price", pid, m1ID, "--input-per-1m", "1.5", "--output-per-1m", "2")
	})

	// --clear is dangerous: refused without a token, then confirmed.
	assertNoMutation(t, func() { gctl(t, "L4b.1", 2, "model", "price", pid, m1ID, "--clear") })

	if r := confirmed(t, "L4b.1", "", "model", "price", pid, m1ID, "--clear"); doc(t, r)["after"] != nil {
		t.Fatal("price not cleared")
	}

	// model remove is dangerous: refused without a token (no call), then
	// confirmed; the raw provider no longer lists it and a second run
	// stops at the read (exit 5, no call).
	assertNoMutation(t, func() { gctl(t, "L4b.1", 2, "model", "remove", pid, m2ID) })

	if r := confirmed(t, "L4b.1", "", "model", "remove", pid, m2ID); strOf(doc(t, r), "status") != "removed" {
		t.Fatal("model remove")
	}

	for _, m := range listOf(rawObject(t, gammaBase+"/modules/aim/providers/"+url.PathEscape(pid))["models"]) {
		if strOf(objOf(m), "id") == m2ID {
			t.Fatal("model remove: the raw provider still lists the model")
		}
	}

	assertNoMutation(t, func() { gctl(t, "L4b.1", 5, "model", "remove", pid, m2ID, "--confirm", "x") })

	gctl(t, "L4b.1", 0, "provider", "update", pid, "--name", pname+"x")

	// provider update read-back: the raw provider holds the new name.
	if n := strOf(rawObject(t, gammaBase+"/modules/aim/providers/"+url.PathEscape(pid)), "name"); n != pname+"x" {
		t.Fatalf("provider update: raw name %q", n)
	}

	assertNoMutation(t, func() { gctl(t, "L4b.1", 0, "provider", "update", pid, "--name", pname+"x") })
}

// providerReadBack: the create answer and provider get both equal the raw
// provider GET (name, slug, target, auth profile, model names).
func providerReadBack(t *testing.T, created map[string]any, pid, pname, apID string) {
	t.Helper()

	raw := rawObject(t, gammaBase+"/modules/aim/providers/"+url.PathEscape(pid))
	conn := objOf(raw["connection"])

	if strOf(raw, "name") != pname || strOf(conn, "targetUri") != "https://example.com/v1" || strOf(raw, "authProfileId") != apID {
		t.Fatal("provider create: the raw provider differs from the request")
	}

	if names := namesOf(raw["models"]); len(names) != 1 || names[0] != runPrefix()+"m1" {
		t.Fatal("provider create: the raw provider does not hold exactly the declared model")
	}

	if strOf(created, "targetUri") != strOf(conn, "targetUri") || strOf(created, "slug") != strOf(raw, "slug") {
		t.Fatal("provider create: the answer differs from the raw read-back")
	}

	got := doc(t, gctl(t, "L4b.1", 0, "provider", "get", pid))
	if strOf(got, "id") != pid || strOf(got, "name") != pname || strOf(got, "slug") != strOf(raw, "slug") ||
		strOf(objOf(got["connection"]), "targetUri") != strOf(conn, "targetUri") {
		t.Fatal("provider get differs from the raw provider GET")
	}
}

// providerCredential: auth-profile test/update/rotate and provider
// rotate-key (the example.com provider refuses any key, so the rotation
// runs with --allow-failed-test; credentialsRotatedAt must advance).
func providerCredential(t *testing.T, pid, apID, secret string) {
	t.Helper()

	r := gctlIn(t, "L4b.1", secretValue(t), 0, "auth-profile", "test", apID, "--provider", pid, "--secret-stdin")
	if strOf(doc(t, r), "status") != "refused" {
		t.Fatal("auth-profile test against example.com should be refused")
	}

	rename := writeFile(t, "rename.json", map[string]any{"name": runPrefix() + "1b"})
	gctl(t, "L4b.1", 0, "auth-profile", "update", apID, "-f", rename)
	assertNoMutation(t, func() { gctl(t, "L4b.1", 0, "auth-profile", "update", apID, "-f", rename) })

	before := rawObject(t, gammaBase+"/modules/aim/auth-profiles/"+url.PathEscape(apID))["credentialsRotatedAt"]
	newSecret := secretValue(t)

	// rotate is dangerous: refused without a token, no call (F2).
	assertNoMutation(t, func() { gctlIn(t, "L4b.1", newSecret, 2, "auth-profile", "rotate", apID, "--secret-stdin") })

	rot := confirmed(t, "L4b.1", newSecret, "auth-profile", "rotate", apID, "--secret-stdin")
	if strings.Contains(rot.Stdout+rot.Stderr, newSecret) || strings.Contains(rot.Stdout, secret) {
		t.Fatal("rotate printed a secret")
	}

	mid := rawObject(t, gammaBase+"/modules/aim/auth-profiles/"+url.PathEscape(apID))["credentialsRotatedAt"]
	if mid == nil || mid == before {
		t.Fatal("credentialsRotatedAt did not advance after auth-profile rotate")
	}

	gctl(t, "L4b.1", 7, "provider", "test", "--provider", pid) // example.com lists no models

	// F2(c): the stored credential sent to another host is dangerous:
	// refused without a token, no call.
	assertNoMutation(t, func() {
		gctl(t, "L4b.1", 2, "provider", "test", "--target-uri", "https://"+runPrefix()+"elsewhere.example.com/v1", "--auth-profile", apID)
	})
	assertNoMutation(t, func() {
		gctl(t, "L4b.1", 2, "provider", "update", pid, "--target-uri", "https://"+runPrefix()+"elsewhere.example.com/v1")
	})

	key := secretValue(t)
	rk := confirmed(t, "L4b.1", key, "provider", "rotate-key", pid, "--key-stdin", "--allow-failed-test")

	if strings.Contains(rk.Stdout+rk.Stderr, key) {
		t.Fatal("rotate-key printed the key")
	}

	after := rawObject(t, gammaBase+"/modules/aim/auth-profiles/"+url.PathEscape(apID))["credentialsRotatedAt"]
	if after == nil || after == mid {
		t.Fatal("credentialsRotatedAt did not advance after rotate-key")
	}
}

// authProfileUsages: the provider that references the auth profile is
// listed by auth-profile usages, and the CLI list equals the raw one.
func authProfileUsages(t *testing.T, apID, pid string) {
	t.Helper()

	path := gammaBase + "/modules/aim/auth-profiles/" + url.PathEscape(apID) + "/usages"
	raw := listOf(rawObject(t, path)["usages"])
	cli := listOf(doc(t, gctl(t, "L4b.1", 0, "auth-profile", "usages", apID))["usages"])

	if len(cli) != len(raw) || len(cli) == 0 {
		t.Fatalf("auth-profile usages: cli %d, raw %d (want the same, at least the provider)", len(cli), len(raw))
	}

	found := false

	for _, u := range cli {
		if strOf(objOf(u), "id") == pid {
			found = true
		}
	}

	if !found {
		t.Fatal("auth-profile usages does not list the provider that references it")
	}
}

// registerModels registers the model ids of this run's provider with the
// fence (ids found under an owned object).
func registerModels(t *testing.T, pid string) {
	t.Helper()

	for _, m := range listOf(rawObject(t, gammaBase+"/modules/aim/providers/"+url.PathEscape(pid))["models"]) {
		proxy.Register(strOf(objOf(m), "id"))
	}
}

func modelID(t *testing.T, pid, name string) string {
	t.Helper()

	for _, m := range listOf(rawObject(t, gammaBase+"/modules/aim/providers/"+url.PathEscape(pid))["models"]) {
		if strOf(objOf(m), "name") == name {
			return strOf(objOf(m), "id")
		}
	}

	t.Fatalf("no model %s", name)

	return ""
}

func assertNoMutation(t *testing.T, fn func()) {
	t.Helper()

	if m := mutationsDuring(fn); len(m) != 0 {
		t.Fatalf("a second run forwarded %d mutation(s): %s %s", len(m), m[0].Method, m[0].Path)
	}
}

// cleanupDelete deletes an object of this run after a failure (fenced).
func cleanupDelete(t *testing.T, path string) {
	status, _ := rawDoJSON(t, "DELETE", path, nil)
	t.Logf("cleanup delete: %d", status)
}

// L4b.1f: provider create from -f (a custom provider with no credential and
// one declared model, so the server makes no outbound call): created, the
// raw GET holds the file's fields, a second run stops at the slug verify
// (exit 6, only the verify forwarded), then the delete (D) tears it down.
func TestL4b1f_ProviderCreateFromFile(t *testing.T) {
	requireWrite(t)

	name := runPrefix() + "1f"
	body := writeFile(t, "provider.json", map[string]any{
		"name": name, "slug": name, "visibility": "RESTRICTED",
		"connection": map[string]any{"type": "openai-compatible", "targetUri": "https://example.com/v1"},
		"models":     []any{map[string]any{"name": runPrefix() + "mf", "taskType": "CHAT"}},
	})

	p := doc(t, gctl(t, "L4b.1f", 0, "provider", "create", "-f", body))
	pid := strOf(p, "id")

	t.Cleanup(func() { cleanupIfPresent(t, gammaBase+"/modules/aim/providers/"+url.PathEscape(pid)) })

	if strOf(p, "status") != "created" {
		t.Fatalf("provider create -f: status %q", strOf(p, "status"))
	}

	raw := rawObject(t, gammaBase+"/modules/aim/providers/"+url.PathEscape(pid))
	if strOf(raw, "name") != name || strOf(raw, "slug") != name ||
		strOf(objOf(raw["connection"]), "targetUri") != "https://example.com/v1" || strOf(raw, "visibility") != "RESTRICTED" {
		t.Fatal("provider create -f: the raw provider differs from the file")
	}

	if names := namesOf(raw["models"]); len(names) != 1 || names[0] != runPrefix()+"mf" {
		t.Fatal("provider create -f: the raw provider does not hold exactly the file's model")
	}

	if m := mutationsDuring(func() { gctl(t, "L4b.1f", 6, "provider", "create", "-f", body) }); len(m) != 1 {
		t.Fatalf("second create -f forwarded %d mutation(s), want only the verify", len(m))
	}

	if d := doc(t, confirmed(t, "L4b.1f", "", "provider", "delete", pid)); strOf(d, "status") != "deleted" {
		t.Fatal("provider delete")
	}
}
