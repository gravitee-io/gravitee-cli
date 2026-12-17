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
	"fmt"
	"net/url"
	"os"
	"sort"
	"strings"
	"testing"
)

// P11.11: subscription list, pause, reject,
// resume and transfer to the full DoD: every write read back from the raw
// API, W re-runs and D re-runs send nothing, list equals the raw API
// (status filter included), the 4.14.3 refusals and the transfer of an
// ended subscription stop before any write, and the transfer of a live
// subscription to a MANUAL plan needs a confirmation. The
// pause/resume/transfer/list leaves also run on a run-owned LLM and A2A
// proxy. more6: a transfer onto a plan the application holds stops before
// any write and moves once the held one is CLOSED; export and list leave
// ended subscriptions out unless --status names them.
func TestP1111_SubscriptionTransitionLeaves(t *testing.T) {
	requireWrite(t)

	t.Run("mcp", p1111MCP)
	t.Run("llm", func(t *testing.T) { p1111Proxy(t, p119LLM(t), "llm-proxies") })
	t.Run("a2a", func(t *testing.T) { p1111Proxy(t, p119A2A(t), "a2a-proxies") })
}

const p1111 = "P11.11"

// p1111Plan creates (and publishes) a run plan with the CLI.
func p1111Plan(t *testing.T, apiID, name, security, validation string, publish bool) string {
	t.Helper()

	args := []string{"plan", "create", "--api", apiID, "--name", runPrefix() + name, "--security", security}
	if validation != "" {
		args = append(args, "--validation", validation)
	}

	id := platformStr(aiOK(t, p1111, args...), "id")
	if publish {
		aiOK(t, p1111, "plan", "publish", "--api", apiID, id)
	}

	return id
}

// p1111Raw is the raw "status planId" of a subscription.
func p1111Raw(t *testing.T, p p1110Paths, sid string) string {
	t.Helper()

	m := p.sub(t, sid)

	return platformStr(m, "status") + " " + platformStr(m, "planId")
}

// p1111Step runs a W step (no token), checks the CLI result and the raw
// state, then re-runs it (unchanged, zero writes).
func p1111Step(t *testing.T, p p1110Paths, sid, want string, args ...string) {
	t.Helper()

	r := aiOK(t, p1111, args...)
	if got := platformStr(r, "state") + " " + platformStr(r, "planId"); got != want || p1111Raw(t, p, sid) != want {
		t.Fatalf("%s: cli %s, raw %s, want %s", args[1], got, p1111Raw(t, p, sid), want)
	}

	platformUnchanged(t, p1111, args...)
}

// p1111D runs a D step (refused without a token, then confirmed), checks the
// raw state and re-runs it (unchanged, zero writes, no token needed).
func p1111D(t *testing.T, p p1110Paths, sid, want string, args ...string) {
	t.Helper()

	r := platformConfirmed(t, p1111, args...)
	if got := platformStr(r, "state") + " " + platformStr(r, "planId"); got != want || p1111Raw(t, p, sid) != want {
		t.Fatalf("%s: cli %s, raw %s, want %s", args[1], got, p1111Raw(t, p, sid), want)
	}

	platformUnchanged(t, p1111, args...)
}

// p1111List: list equals the raw list (ids and statuses), with and without
// a status filter (sandwich).
func p1111List(t *testing.T, p p1110Paths, status string) {
	t.Helper()

	query, args := "?page=0&perPage=100", []string{"subscription", "list", "--api", p.apiID, "--all"}
	if status != "" {
		query += "&status=" + status
		args = append(args, "--status", strings.ToLower(status))
	}

	ids := func(items []map[string]any) string {
		out := make([]string, 0, len(items))
		for _, m := range items {
			out = append(out, platformStr(m, "id")+"="+platformStr(m, "status"))
		}

		sort.Strings(out)

		return fmt.Sprint(len(out), out)
	}

	sandwich(t, func() string {
		var page struct {
			Content []map[string]any `json:"content"`
		}

		platformRawJSON(t, p.subs()+query, &page)

		return ids(page.Content)
	}, func() string {
		data, total := platformList(t, p1111, args...)
		for _, m := range data {
			if _, ok := m["apiKeys"]; ok {
				t.Fatal("list: an item carries apiKeys")
			}
		}

		if total != len(data) {
			t.Fatalf("list: totalCount %d, %d items", total, len(data))
		}

		return ids(data)
	})
}

func p1111MCP(t *testing.T) {
	p := p1110Paths{apiID: mcpFixture(t, "p1111"), coll: "mcp-proxies"}
	a1, a2 := appFixture(t, "p1111-a1"), appFixture(t, "p1111-a2")

	var plans []map[string]any
	platformRawJSON(t, p.plans(), &plans)
	pa := platformStr(plans[0], "id") // the fixture's API_KEY plan (created without a validation)

	pb := p1111Plan(t, p.apiID, "p1111-b", "api-key", "auto", true)
	pm := p1111Plan(t, p.apiID, "p1111-m", "api-key", "manual", true)
	ps := p1111Plan(t, p.apiID, "p1111-s", "api-key", "auto", false)
	pt := p1111Plan(t, p.apiID, "p1111-t", "mtls", "", true)

	p1111List(t, p, "")

	s1 := p1110Create(t, p, pa, a1)
	keys := p.keys(t, s1)

	// pause (W); list --status PAUSED equals the raw filter.
	p1111Step(t, p, s1, "PAUSED "+pa, "subscription", "pause", "--api", p.apiID, s1)
	p1111List(t, p, "PAUSED")

	// transfer of a PAUSED subscription to a MANUAL plan (D: it keeps its
	// access without that plan's approval); the API keys stay.
	p1111D(t, p, s1, "PAUSED "+pm, "subscription", "transfer", "--api", p.apiID, s1, "--plan", pm)

	// resume (D: it can undo a kill switch).
	p1111D(t, p, s1, "ACCEPTED "+pm, "subscription", "resume", "--api", p.apiID, s1)

	// transfer to an AUTO plan (W, no token).
	p1111Step(t, p, s1, "ACCEPTED "+pb, "subscription", "transfer", "--api", p.apiID, s1, "--plan", pb)

	after := p.keys(t, s1)
	if len(after) != len(keys) || platformStr(after[0], "id") != platformStr(keys[0], "id") || after[0]["revoked"] == true {
		t.Fatal("transfer: the API keys of the subscription changed")
	}

	// 4.14.3 refusals stop before the POST: a STAGING plan, another security
	// type (400 plan.transferNotAllowed), an unknown plan (404).
	tr := func(plan string) []string {
		return []string{"subscription", "transfer", "--api", p.apiID, s1, "--plan", plan}
	}
	platformExit(t, p1111, 6, "plan publish", tr(ps)...)
	platformExit(t, p1111, 6, "same security type", tr(pt)...)
	platformExit(t, p1111, 5, "plan list", tr("00000000-0000-4000-8000-000000001111")...)

	// reject of an ACCEPTED subscription (4.14.3: 500) names close.
	platformExit(t, p1111, 6, "subscription close", "subscription", "reject", "--api", p.apiID, s1, "--reason", "gctl ai e2e")

	// A PENDING subscription (application side): transfer to an AUTO plan
	// is W and it stays PENDING; pause and resume name accept.
	s2 := pendingSubscription(t, a2, pm)
	p1111Step(t, p, s2, "PENDING "+pa, "subscription", "transfer", "--api", p.apiID, s2, "--plan", pa)
	platformExit(t, p1111, 6, "subscription accept", "subscription", "pause", "--api", p.apiID, s2)
	platformExit(t, p1111, 6, "subscription accept", "subscription", "resume", "--api", p.apiID, s2)

	// reject (W) with a reason: raw REJECTED, the reason stored as the v2
	// publisherMessage; re-run zero writes.
	reason := "gctl ai e2e " + runPrefix() + "p1111"
	p1111Step(t, p, s2, "REJECTED "+pa, "subscription", "reject", "--api", p.apiID, s2, "--reason", reason)

	var v2 map[string]any
	platformRawJSON(t, v2Base+"/apis/"+url.PathEscape(p.apiID)+"/subscriptions/"+url.PathEscape(s2), &v2)

	if platformStr(v2, "publisherMessage") != reason {
		t.Fatal("reject: the reason is not stored as the v2 publisherMessage")
	}

	// 4.14.3 moves a REJECTED subscription to another plan (200); gctl
	// refuses before the POST.
	platformExit(t, p1111, 6, "subscription create", "subscription", "transfer", "--api", p.apiID, s2, "--plan", pb)
	platformExit(t, p1111, 6, "", "subscription", "pause", "--api", p.apiID, s2)

	p1111List(t, p, "")
	p1111List(t, p, "REJECTED")

	p1111Held(t, p, s1, a1, pb, pm)
	p1111List(t, p, "CLOSED")

	for _, status := range []string{"", "REJECTED", "CLOSED"} {
		p1111Export(t, p, status)
	}
}

// p1111Held: sid (ACCEPTED on from) cannot move to plan to while its
// application app holds a subscription there (4.14.3: 400 plan.subscribed;
// gctl: exit 6 before any write, the close hint, raw unchanged); once that
// one is CLOSED the transfer (D: to is MANUAL) moves it.
func p1111Held(t *testing.T, p p1110Paths, sid, app, from, to string) {
	t.Helper()

	other := p1110Create(t, p, to, app)
	args := []string{"subscription", "transfer", "--api", p.apiID, sid, "--plan", to}

	platformExit(t, p1111, 6, "gctl ai subscription close", args...)
	platformExit(t, p1111, 6, other, append(args, "--dry-run")...)

	if got := p1111Raw(t, p, sid); got != "ACCEPTED "+from {
		t.Fatalf("held transfer: raw %s, want ACCEPTED %s", got, from)
	}

	if c := platformConfirmed(t, p1111, "subscription", "close", "--api", p.apiID, other); platformStr(c, "state") != "CLOSED" ||
		platformStr(p.sub(t, other), "status") != "CLOSED" {
		t.Fatalf("close of the held subscription: cli %s", platformStr(c, "state"))
	}

	p1111D(t, p, sid, "ACCEPTED "+to, args...)
}

// p1111Export: the CSV has one row per raw list item of the same status
// filter (none: PENDING, ACCEPTED and PAUSED only), each in that status.
func p1111Export(t *testing.T, p p1110Paths, status string) {
	t.Helper()

	out := t.TempDir() + "/subs.csv"
	args, query := []string{"subscription", "export", "--api", p.apiID, "-f", out}, "?page=0&perPage=100"

	if status != "" {
		args = append(args, "--status", strings.ToLower(status))
		query += "&status=" + status
	}

	var page struct {
		Content []map[string]any `json:"content"`
	}

	platformRawJSON(t, p.subs()+query, &page)

	want := map[string]int{}
	for _, m := range page.Content {
		want[platformStr(m, "status")]++
	}

	if e := aiOK(t, p1111, args...); platformStr(e, "status") != "exported" {
		t.Fatalf("export %s: %s", status, platformStr(e, "status"))
	}

	data, err := os.ReadFile(out) //nolint:gosec // test temp file
	if err != nil {
		t.Fatalf("export %s: %v", status, err)
	}

	got := map[string]int{}
	for _, l := range strings.Split(strings.TrimSpace(string(data)), "\n")[1:] {
		f := strings.Split(l, ";")
		got[strings.TrimSpace(f[len(f)-1])]++
	}

	if fmt.Sprint(got) != fmt.Sprint(want) || len(page.Content) == 0 {
		t.Fatalf("export %q: rows by status %v, raw list %v", status, got, want)
	}

	for st := range got {
		if status == "" && (st == "CLOSED" || st == "REJECTED") || status != "" && st != status {
			t.Fatalf("export %q: a %s row", status, st)
		}
	}
}

// p1111Proxy: list, pause, transfer, resume on an LLM or A2A proxy.
func p1111Proxy(t *testing.T, apiID, coll string) {
	p := p1110Paths{apiID: apiID, coll: coll}
	app := appFixture(t, "p1111-"+coll[:3])

	pa := p1111Plan(t, apiID, "p1111-"+coll[:3]+"a", "api-key", "auto", true)
	pb := p1111Plan(t, apiID, "p1111-"+coll[:3]+"b", "api-key", "auto", true)

	s := p1110Create(t, p, pa, app)

	p1111Step(t, p, s, "PAUSED "+pa, "subscription", "pause", "--api", apiID, s)
	p1111List(t, p, "PAUSED")
	p1111Step(t, p, s, "PAUSED "+pb, "subscription", "transfer", "--api", apiID, s, "--plan", pb)
	p1111D(t, p, s, "ACCEPTED "+pb, "subscription", "resume", "--api", apiID, s)
	p1111List(t, p, "")
	p1110Close(t, p, s)
}
