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
	"strings"
	"testing"
	"time"
)

// P11.10: the subscription accept,
// change-end-date, close, create, export, get and key
// reveal|renew|revoke|set-expiry leaves and plan deprecate|reorder to the
// full DoD: every write read back from the raw API, W re-runs and D re-runs
// send nothing, reads equal the raw API, the 4.14.3 refusals and silent
// no-ops stop before any write. The subscription leaves also run on a
// run-owned LLM and A2A proxy.
func TestP1110_SubscriptionAndPlanLeaves(t *testing.T) {
	requireWrite(t)

	t.Run("mcp", p1110MCP)
	t.Run("llm", func(t *testing.T) { p1110Proxy(t, p119LLM(t), "llm-proxies") })
	t.Run("a2a", func(t *testing.T) { p1110Proxy(t, p119A2A(t), "a2a-proxies") })
}

// p1110Exit runs a command that must exit with code, send no write and,
// when hint is set, carry it on stderr.
func p1110Exit(t *testing.T, code int, hint string, args ...string) {
	t.Helper()
	platformExit(t, "P11.10", code, hint, args...)
}

// platformExit is p1110Exit for any e2e id.
func platformExit(t *testing.T, id string, code int, hint string, args ...string) {
	t.Helper()

	before := len(mutating(t))
	what := strings.Join(args[:min(3, len(args))], " ")

	r := ai(t, id, args...)
	if r.Code != code {
		t.Fatalf("%s: exit %d (%s), want %d", what, r.Code, errorCode(r.Stderr), code)
	}

	if n := len(mutating(t)) - before; n != 0 {
		t.Fatalf("%s sent %d mutating request(s), want 0", what, n)
	}

	if hint != "" && !strings.Contains(r.Stderr, hint) {
		t.Fatalf("%s: stderr does not name %q", what, hint)
	}
}

// p1110Unchanged is an idempotent re-run: zero writes, status unchanged/exists.
func p1110Unchanged(t *testing.T, args ...string) map[string]any {
	t.Helper()

	return platformUnchanged(t, "P11.10", args...)
}

// platformUnchanged is p1110Unchanged for any e2e id.
func platformUnchanged(t *testing.T, id string, args ...string) map[string]any {
	t.Helper()

	doc := noMutation(t, id, args...)
	if s := platformStr(doc, "status"); s != "unchanged" && s != "exists" {
		t.Fatalf("re-run of %s: status %s", strings.Join(args[:min(3, len(args))], " "), s)
	}

	return doc
}

// p1110Paths are the raw routes of one proxy.
type p1110Paths struct{ apiID, coll string }

func (p p1110Paths) plans() string {
	return gammaBase + "/modules/aim/" + p.coll + "/" + url.PathEscape(p.apiID) + "/plans"
}

func (p p1110Paths) subs() string {
	return gammaBase + "/modules/aim/" + p.coll + "/" + url.PathEscape(p.apiID) + "/subscriptions"
}

func (p p1110Paths) sub(t *testing.T, id string) map[string]any {
	t.Helper()

	var m map[string]any

	platformRawJSON(t, p.subs()+"/"+url.PathEscape(id), &m)

	return m
}

// keys reads the raw key list in memory (values never leave this test).
func (p p1110Paths) keys(t *testing.T, sid string) []map[string]any {
	t.Helper()

	var env struct {
		Data []map[string]any `json:"data"`
	}

	platformRawJSON(t, v2Base+"/apis/"+url.PathEscape(p.apiID)+"/subscriptions/"+url.PathEscape(sid)+"/api-keys?perPage=100", &env)

	for _, k := range env.Data {
		proxy.Register(platformStr(k, "id"))
	}

	return env.Data
}

func p1110Key(keys []map[string]any, id string) map[string]any {
	for _, k := range keys {
		if platformStr(k, "id") == id {
			return k
		}
	}

	return nil
}

// total is the raw subscription count of the default list: 4.14.3 lists
// (and exports) only PENDING, ACCEPTED and PAUSED subscriptions unless a
// status is named.
func (p p1110Paths) total(t *testing.T) int {
	t.Helper()

	var page struct {
		TotalElements int `json:"totalElements"`
	}

	platformRawJSON(t, p.subs()+"?page=0&perPage=100", &page)

	return page.TotalElements
}

func p1110SameInstant(a, b string) bool {
	ta, errA := time.Parse(time.RFC3339Nano, a)
	tb, errB := time.Parse(time.RFC3339Nano, b)

	return errA == nil && errB == nil && ta.Equal(tb)
}

// noKeyIn fails when any raw key value of the subscription reaches s.
func noKeyIn(t *testing.T, keys []map[string]any, s string) {
	t.Helper()

	for _, k := range keys {
		if v := platformStr(k, "key"); v != "" && strings.Contains(s, v) {
			t.Fatal("an API key value reached the output (rule: subscription-key)")
		}
	}
}

// p1110Create subscribes appID to planID with the CLI, reads it back raw and
// re-runs it (exists, zero writes). On a plan the raw API does not list as
// AUTO the create is D (the token owner's subscription is accepted at
// once, skipping the approval): refused without a token, with the skipped
// approval in the plan, then confirmed.
func p1110Create(t *testing.T, p p1110Paths, planID, appID string) string {
	t.Helper()

	args := []string{"subscription", "create", "--api", p.apiID, "--plan", planID, "--application", appID}

	var c map[string]any

	if p1110RawValidation(t, p, planID) == "AUTO" {
		c = aiOK(t, "P11.10", args...)
	} else {
		plan := refused(t, "P11.10", args...)
		if b, _ := json.Marshal(plan); platformStr(plan, "tier") != "dangerous" || !strings.Contains(string(b), "approval is skipped") {
			t.Fatalf("create on a plan without AUTO validation: tier %s", platformStr(plan, "tier"))
		}

		c = platformConfirmed(t, "P11.10", args...)
	}
	sid := platformStr(c, "id")
	raw := p.sub(t, sid)

	if platformStr(c, "status") != "created" || platformStr(raw, "status") != "ACCEPTED" || platformStr(raw, "planId") != planID ||
		platformStr(raw, "applicationId") != appID || platformStr(c, "state") != "ACCEPTED" {
		t.Fatalf("create: cli %s/%s raw %s", platformStr(c, "status"), platformStr(c, "state"), platformStr(raw, "status"))
	}

	if again := p1110Unchanged(t, args...); platformStr(again, "id") != sid {
		t.Fatal("create re-run returned another subscription")
	}

	return sid
}

// p1110RawValidation is the validation of planID as the raw plan list
// gives it ("" when absent).
func p1110RawValidation(t *testing.T, p p1110Paths, planID string) string {
	t.Helper()

	var plans []map[string]any
	platformRawJSON(t, p.plans(), &plans)

	for _, pl := range plans {
		if platformStr(pl, "id") == planID {
			return strings.ToUpper(platformStr(pl, "validation"))
		}
	}

	t.Fatalf("plan %s is not in the raw plan list", planID)

	return ""
}

// p1110Get: get equals the raw detail (sandwich) and masks every key.
func p1110Get(t *testing.T, p p1110Paths, sid string) {
	t.Helper()

	keys := p.keys(t, sid)

	sandwich(t, func() string {
		m := p.sub(t, sid)
		k, _ := m["apiKeys"].([]any)

		return fmt.Sprint(platformStr(m, "id"), platformStr(m, "status"), platformStr(m, "planId"), platformStr(m, "applicationId"), len(k))
	}, func() string {
		r := ai(t, "P11.10", "subscription", "get", "--api", p.apiID, sid)
		noKeyIn(t, keys, r.Stdout+r.Stderr)

		var m map[string]any
		_ = json.Unmarshal([]byte(r.Stdout), &m)
		k, _ := m["apiKeys"].([]any)

		return fmt.Sprint(platformStr(m, "id"), platformStr(m, "status"), platformStr(m, "planId"), platformStr(m, "applicationId"), len(k))
	})

	p1110Exit(t, 5, "", "subscription", "get", "--api", p.apiID, "00000000-0000-4000-8000-000000001110")
}

// p1110Export: a 0600 CSV with one row per raw default-list subscription,
// no key value, never overwritten without --force.
func p1110Export(t *testing.T, p p1110Paths, keys []map[string]any) {
	t.Helper()

	out := filepath.Join(t.TempDir(), "subs.csv")
	before := p.total(t)

	if e := aiOK(t, "P11.10", "subscription", "export", "--api", p.apiID, "-f", out); platformStr(e, "status") != "exported" {
		t.Fatalf("export: %s", platformStr(e, "status"))
	}

	info, err := os.Stat(out)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("export file mode (%v)", err)
	}

	data, _ := os.ReadFile(out) //nolint:gosec // test temp file
	rows := 0

	for _, l := range strings.Split(strings.TrimSpace(string(data)), "\n")[1:] {
		if strings.TrimSpace(l) != "" {
			rows++
		}
	}

	if !strings.HasPrefix(string(data), "Plan;Application;") || rows != before || p.total(t) != before {
		t.Fatalf("export: %d rows, raw total %d", rows, before)
	}

	noKeyIn(t, keys, string(data))
	p1110Exit(t, 2, "", "subscription", "export", "--api", p.apiID, "-f", out)
}

func p1110MCP(t *testing.T) {
	p := p1110Paths{apiID: mcpFixture(t, "p1110"), coll: "mcp-proxies"}
	a1, a2, a3 := appFixture(t, "p1110-a1"), appFixture(t, "p1110-a2"), appFixture(t, "p1110-a3")

	planArgs := func(name, validation string) []string {
		return []string{"plan", "create", "--api", p.apiID, "--name", runPrefix() + name, "--security", "api-key", "--validation", validation}
	}

	pa := platformStr(aiOK(t, "P11.10", planArgs("p1110-a", "auto")...), "id")
	pm := platformStr(aiOK(t, "P11.10", planArgs("p1110-m", "manual")...), "id")
	ps := platformStr(aiOK(t, "P11.10", planArgs("p1110-s", "auto")...), "id")

	aiOK(t, "P11.10", "plan", "publish", "--api", p.apiID, pa)
	aiOK(t, "P11.10", "plan", "publish", "--api", p.apiID, pm)

	// create: a STAGING plan and an unknown plan stop before the POST.
	p1110Exit(t, 6, "plan publish", "subscription", "create", "--api", p.apiID, "--plan", ps, "--application", a1)
	p1110Exit(t, 5, "plan list", "subscription", "create", "--api", p.apiID, "--plan", "00000000-0000-4000-8000-000000001110", "--application", a1)

	sid := p1110Create(t, p, pa, a1)
	p1110Get(t, p, sid)

	k1 := platformStr(p.keys(t, sid)[0], "id")

	p1110Keys(t, p, sid, k1)
	p1110EndDate(t, p, sid)
	p1110Export(t, p, p.keys(t, sid))

	// accept (D) of a PENDING subscription (application side); raw
	// ACCEPTED; re-run zero writes.
	s2 := pendingSubscription(t, a2, pm)
	if a := platformConfirmed(t, "P11.10", "subscription", "accept", "--api", p.apiID, s2); platformStr(a, "state") != "ACCEPTED" ||
		platformStr(p.sub(t, s2), "status") != "ACCEPTED" {
		t.Fatalf("accept: cli %s raw %s", platformStr(a, "state"), platformStr(p.sub(t, s2), "status"))
	}

	p1110Unchanged(t, "subscription", "accept", "--api", p.apiID, s2)

	// close of a PENDING subscription: 4.14.3 would REJECT it; gctl stops
	// with exit 6 and names reject, which then ends it (W, re-run 0).
	s3 := pendingSubscription(t, a3, pm)
	p1110Exit(t, 6, "subscription reject", "subscription", "close", "--api", p.apiID, s3)
	p1110Exit(t, 6, "", "subscription", "key", "renew", "--api", p.apiID, s3)
	aiOK(t, "P11.10", "subscription", "reject", "--api", p.apiID, s3, "--reason", "gctl ai e2e")

	p1110Close(t, p, sid)
	p1110Plans(t, p, pa, pm, ps, s2)
}

// p1110Keys: renew (W), set-expiry (past exit 2; first date W; later D),
// reveal (D), revoke (D), revoke of an expired key (unchanged).
func p1110Keys(t *testing.T, p p1110Paths, sid, k1 string) {
	t.Helper()

	// renew: a new key, listed raw; the server gives the previous key an
	// expiry (a live probe: about 2 hours).
	r := aiOK(t, "P11.10", "subscription", "key", "renew", "--api", p.apiID, sid)
	k2 := platformStr(r, "id")
	keys := p.keys(t, sid)

	if k2 == "" || k2 == k1 || p1110Key(keys, k2) == nil || platformStr(p1110Key(keys, k1), "expireAt") == "" {
		t.Fatal("renew: the new key is not listed raw, or the previous key got no expiry")
	}

	p1110Exit(t, 2, "key revoke", "subscription", "key", "set-expiry", "--api", p.apiID, sid, k2, "--at", "2020-01-31T00:00:00Z")

	soon := time.Now().Add(30 * 24 * time.Hour).UTC().Format(time.RFC3339)
	later := time.Now().Add(60 * 24 * time.Hour).UTC().Format(time.RFC3339)

	if s := aiOK(t, "P11.10", "subscription", "key", "set-expiry", "--api", p.apiID, sid, k2, "--at", soon); platformStr(s, "status") != "updated" ||
		!p1110SameInstant(platformStr(p1110Key(p.keys(t, sid), k2), "expireAt"), soon) {
		t.Fatal("set-expiry: raw expireAt")
	}

	p1110Unchanged(t, "subscription", "key", "set-expiry", "--api", p.apiID, sid, k2, "--at", soon)
	platformConfirmed(t, "P11.10", "subscription", "key", "set-expiry", "--api", p.apiID, sid, k2, "--at", later)

	if !p1110SameInstant(platformStr(p1110Key(p.keys(t, sid), k2), "expireAt"), later) {
		t.Fatal("set-expiry later: raw expireAt")
	}

	p1110Unchanged(t, "subscription", "key", "set-expiry", "--api", p.apiID, sid, k2, "--at", later)

	// reveal (D): the newest usable key (k2) in a 0600 file, never on a stream.
	keys = p.keys(t, sid)
	out := filepath.Join(t.TempDir(), "key.txt")
	args := []string{"subscription", "key", "reveal", "--api", p.apiID, sid, "-f", out}

	tok := platformRefusedToken(t, "P11.10", args...)

	rv := ai(t, "P11.10", append(args, "--confirm", tok)...)
	noKeyIn(t, keys, rv.Stdout+rv.Stderr)

	data, _ := os.ReadFile(out) //nolint:gosec // test temp file
	if info, err := os.Stat(out); rv.Code != 0 || err != nil || info.Mode().Perm() != 0o600 ||
		strings.TrimSpace(string(data)) != platformStr(p1110Key(keys, k2), "key") {
		t.Fatalf("reveal: exit %d (%s)", rv.Code, errorCode(rv.Stderr))
	}

	p1110Exit(t, 2, "", append(args, "--confirm", tok)...)

	// revoke (D): raw revoked; re-run zero writes.
	if rk := platformConfirmed(t, "P11.10", "subscription", "key", "revoke", "--api", p.apiID, sid, k2); rk["revoked"] != true ||
		p1110Key(p.keys(t, sid), k2)["revoked"] != true {
		t.Fatal("revoke: raw revoked")
	}

	p1110Unchanged(t, "subscription", "key", "revoke", "--api", p.apiID, sid, k2)
	other := time.Now().Add(61 * 24 * time.Hour).UTC().Format(time.RFC3339)
	p1110Exit(t, 6, "key renew", "subscription", "key", "set-expiry", "--api", p.apiID, sid, k2, "--at", other)

	// A key expired by a raw past expiry (run-owned key): 4.14.3 answers 204
	// to its revoke and keeps it revoked=false; gctl sends nothing.
	path := p.subs() + "/" + url.PathEscape(sid) + "/api-keys/" + url.PathEscape(k1) + "/_set_expiry"
	if st, _ := rawDoJSON(t, http.MethodPost, path, map[string]any{"expireAt": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)}); st >= 500 {
		t.Fatalf("raw past expiry: %d", st)
	}

	if k := p1110Key(p.keys(t, sid), k1); k["expired"] != true {
		t.Fatal("the raw past expiry did not expire the key")
	}

	if rk := p1110Unchanged(t, "subscription", "key", "revoke", "--api", p.apiID, sid, k1); rk["expired"] != true {
		t.Fatal("revoke of an expired key: not reported expired")
	}
}

// p1110EndDate: past exit 2; first date W; re-run; later D; re-run.
func p1110EndDate(t *testing.T, p p1110Paths, sid string) {
	t.Helper()

	p1110Exit(t, 2, "subscription close", "subscription", "change-end-date", "--api", p.apiID, sid, "--at", "2020-01-31T00:00:00Z")

	soon := time.Now().Add(30 * 24 * time.Hour).UTC().Format(time.RFC3339)
	later := time.Now().Add(60 * 24 * time.Hour).UTC().Format(time.RFC3339)
	args := func(at string) []string {
		return []string{"subscription", "change-end-date", "--api", p.apiID, sid, "--at", at}
	}

	if c := aiOK(t, "P11.10", args(soon)...); platformStr(c, "status") != "updated" || !p1110SameInstant(platformStr(p.sub(t, sid), "endingAt"), soon) {
		t.Fatal("change-end-date: raw endingAt")
	}

	p1110Unchanged(t, args(soon)...)
	platformConfirmed(t, "P11.10", args(later)...)

	if !p1110SameInstant(platformStr(p.sub(t, sid), "endingAt"), later) || platformStr(p.sub(t, sid), "status") != "ACCEPTED" {
		t.Fatal("change-end-date later: raw endingAt / status")
	}

	p1110Unchanged(t, args(later)...)
}

// p1110Close: close (D) raw CLOSED with every key revoked or expired;
// re-run zero writes; the closed subscription refuses changes.
func p1110Close(t *testing.T, p p1110Paths, sid string) {
	t.Helper()

	if c := platformConfirmed(t, "P11.10", "subscription", "close", "--api", p.apiID, sid); platformStr(c, "state") != "CLOSED" ||
		platformStr(p.sub(t, sid), "status") != "CLOSED" {
		t.Fatalf("close: cli %s", platformStr(c, "state"))
	}

	for _, k := range p.keys(t, sid) {
		if k["revoked"] != true && k["expired"] != true {
			t.Fatal("close: a key of the closed subscription is still usable")
		}
	}

	p1110Unchanged(t, "subscription", "close", "--api", p.apiID, sid)

	at := time.Now().Add(90 * 24 * time.Hour).UTC().Format(time.RFC3339)
	p1110Exit(t, 6, "", "subscription", "change-end-date", "--api", p.apiID, sid, "--at", at)
	p1110Exit(t, 6, "", "subscription", "key", "renew", "--api", p.apiID, sid)
}

// p1110Order is the raw "name=order" list of the published plans.
func p1110Order(t *testing.T, p p1110Paths) map[string]string {
	t.Helper()

	var list []map[string]any

	platformRawJSON(t, p.plans(), &list)

	out := map[string]string{}

	for _, pl := range list {
		out[platformStr(pl, "id")] = fmt.Sprint(pl["order"]) + "/" + platformStr(pl, "status")
	}

	return out
}

// p1110Plans: reorder (W) and deprecate (D) with raw read-back and re-runs.
// s2 is an ACCEPTED subscription on pm.
func p1110Plans(t *testing.T, p p1110Paths, pa, pm, ps, s2 string) {
	t.Helper()

	published := 0

	for _, v := range p1110Order(t, p) {
		if strings.HasSuffix(v, "/PUBLISHED") {
			published++
		}
	}

	// reorder: past the last published plan (4.14.3: 200, nothing changes)
	// and a STAGING plan (400) stop before any write.
	p1110Exit(t, 2, "", "plan", "reorder", "--api", p.apiID, pm, "--order", fmt.Sprint(published+1))
	p1110Exit(t, 6, "", "plan", "reorder", "--api", p.apiID, ps, "--order", "1")

	before := p1110Order(t, p)

	if o := aiOK(t, "P11.10", "plan", "reorder", "--api", p.apiID, pm, "--order", "1"); platformStr(o, "status") != "reordered" {
		t.Fatalf("reorder: %s", platformStr(o, "status"))
	}

	after := p1110Order(t, p)
	if after[pm] != "1/PUBLISHED" || after[pa] == before[pa] {
		t.Fatalf("reorder raw: pm %s, pa %s → %s", after[pm], before[pa], after[pa])
	}

	p1110Unchanged(t, "plan", "reorder", "--api", p.apiID, pm, "--order", "1")

	// deprecate (D): raw DEPRECATED, the accepted subscription stays
	// ACCEPTED; re-run zero writes; no new subscription, no reorder.
	if d := platformConfirmed(t, "P11.10", "plan", "deprecate", "--api", p.apiID, pm); platformStr(d, "state") != "DEPRECATED" ||
		!strings.HasSuffix(p1110Order(t, p)[pm], "/DEPRECATED") {
		t.Fatalf("deprecate: %s", platformStr(d, "state"))
	}

	if s := platformStr(p.sub(t, s2), "status"); s != "ACCEPTED" {
		t.Fatalf("subscription on the deprecated plan: %s", s)
	}

	p1110Unchanged(t, "plan", "deprecate", "--api", p.apiID, pm)
	p1110Exit(t, 6, "", "subscription", "create", "--api", p.apiID, "--plan", pm, "--application", appFixture(t, "p1110-a4"))
	p1110Exit(t, 6, "", "plan", "reorder", "--api", p.apiID, pm, "--order", "2")
	p1110Exit(t, 6, "", "plan", "deprecate", "--api", p.apiID, ps)
}

// p1110Proxy: the subscription leaves on an LLM or A2A proxy (closes
// CMD-subscription-llm-a2a-live for the subscription leaves).
func p1110Proxy(t *testing.T, apiID, coll string) {
	p := p1110Paths{apiID: apiID, coll: coll}
	app := appFixture(t, "p1110-"+coll[:3])

	plan := platformStr(aiOK(t, "P11.10", "plan", "create", "--api", apiID, "--name", runPrefix()+"p1110-"+coll[:3],
		"--security", "api-key", "--validation", "auto"), "id")
	aiOK(t, "P11.10", "plan", "publish", "--api", apiID, plan)

	sid := p1110Create(t, p, plan, app)
	p1110Get(t, p, sid)

	k1 := platformStr(p.keys(t, sid)[0], "id")

	if r := aiOK(t, "P11.10", "subscription", "key", "renew", "--api", apiID, sid); p1110Key(p.keys(t, sid), platformStr(r, "id")) == nil || platformStr(r, "id") == k1 {
		t.Fatal("renew: the new key is not listed raw")
	}

	p1110Export(t, p, p.keys(t, sid))
	p1110Close(t, p, sid)
}
