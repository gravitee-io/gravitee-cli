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

// wp6 completion round 2 (live): the PROXY bundle template, and the apply
// Subscription escalation on a MANUAL plan (WP11-SEC-R1-01 for apply).

// wp6Reasons returns the tier reasons of every item of an ApplyResult.
func wp6Reasons(t *testing.T, r Result) map[string][]string {
	t.Helper()

	var res struct {
		Items []struct {
			Kind        string   `json:"kind"`
			Tier        string   `json:"tier"`
			TierReasons []string `json:"tierReasons"`
		} `json:"items"`
	}

	if err := json.Unmarshal([]byte(r.Stdout), &res); err != nil {
		t.Fatalf("stdout is not one ApplyResult (exit %d)", r.Code)
	}

	out := map[string][]string{}
	for _, it := range res.Items {
		out[it.Kind] = append([]string{it.Tier}, it.TierReasons...)
	}

	return out
}

// wp6PlanAndSub returns the v2 validation of the API's plan named plan and
// the status of its one subscription.
func wp6PlanAndSub(t *testing.T, apiHrid, plan string) (string, string) {
	t.Helper()

	status, body := rawGet(t, autoBase+"/apis/"+url.PathEscape(apiHrid))
	if status != http.StatusOK {
		t.Fatalf("GET api %s: %d", apiHrid, status)
	}

	var api struct {
		ID string `json:"id"`
	}

	_ = json.Unmarshal(body, &api)

	var page struct {
		Data []map[string]any `json:"data"`
	}

	if s, b := rawGet(t, v2Base+"/apis/"+api.ID+"/plans"); s != http.StatusOK || json.Unmarshal(b, &page) != nil {
		t.Fatalf("v2 plans: %d", s)
	}

	validation := ""

	for _, p := range page.Data {
		if p["name"] == plan {
			validation, _ = p["validation"].(string)
		}
	}

	page.Data = nil
	if s, b := rawGet(t, v2Base+"/apis/"+api.ID+"/subscriptions"); s != http.StatusOK || json.Unmarshal(b, &page) != nil {
		t.Fatalf("v2 subscriptions: %d", s)
	}

	if len(page.Data) != 1 {
		t.Fatalf("v2 subscriptions: %d, want 1", len(page.Data))
	}

	st, _ := page.Data[0]["status"].(string)

	return validation, st
}

// wp6EditFile replaces old with new in the bundle file once.
func wp6EditFile(t *testing.T, path, old, new string) {
	t.Helper()

	data, err := os.ReadFile(path) //nolint:gosec // the test's own temp file
	if err != nil || !strings.Contains(string(data), old) {
		t.Fatalf("%s has no %q: %v", path, old, err)
	}

	if err := os.WriteFile(path, []byte(strings.Replace(string(data), old, new, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
}

// D6b.8 (R2-D1): the PROXY bundle template applies as a write (its plan
// omits validation: the Automation API stores AUTO), reads back as a PROXY
// API with an ACCEPTED subscription, re-applies with zero writes, deletes.
func TestD6b8_ProxyBundle(t *testing.T) {
	requireWrite(t)

	name := runPrefix() + "p"
	dir := wp6Bundle(t, "D6b.8", "proxy", name)

	t.Cleanup(func() { wp6CleanupBundle(t, dir) })

	d := runCLI(t, "D6b.8", CLIOpts{}, "gctl", "ai", "diff", "-f", dir, "--exit-code", "-o", "json")
	if res := wp6Result(t, d); d.Code != 10 || res.Summary.Create != 3 || res.Tier != "write" {
		t.Fatalf("diff exit %d tier %s summary %+v", d.Code, res.Tier, res.Summary)
	}

	r := runCLI(t, "D6b.8", CLIOpts{}, "gctl", "ai", "apply", "-f", dir, "-o", "json")
	if r.Code != 0 || wp6Result(t, r).Summary.Create != 3 {
		t.Fatalf("apply exit %d", r.Code)
	}

	if typ := wp6APIType(t, name+"-proxy"); typ != "PROXY" {
		t.Fatalf("v2 type = %q, want PROXY", typ)
	}

	if v, st := wp6PlanAndSub(t, name+"-proxy", name+"-proxy-plan"); v != "AUTO" || st != "ACCEPTED" {
		t.Fatalf("plan validation %q, subscription %q; want AUTO, ACCEPTED", v, st)
	}

	before := len(wp6Writes(t))

	if r2 := runCLI(t, "D6b.8", CLIOpts{}, "gctl", "ai", "apply", "-f", dir, "-o", "json"); r2.Code != 0 || wp6Result(t, r2).Summary.Noop != 3 {
		t.Fatalf("re-apply exit %d", r2.Code)
	}

	if after := len(wp6Writes(t)); after != before {
		t.Fatalf("the second apply sent %d write(s)", after-before)
	}

	if res := wp6DeleteBundle(t, "D6b.8", dir); res.Summary.Delete != 3 {
		t.Fatalf("delete summary %+v", res.Summary)
	}

	if s := wp6RawStatus(t, autoBase+"/apis/"+name+"-proxy"); s != http.StatusNotFound {
		t.Fatalf("the API survived: %d", s)
	}

	wp6NoBlocked(t)
}

// D6b.9 (WP11-SEC-R1-01 for apply, spike WP6R2-1): a Subscription on a
// MANUAL plan is accepted at once, so apply plans it dangerous: refused
// without a token (zero writes), runs with the dry run's token, the server
// shows the subscription ACCEPTED on the MANUAL plan (the approval the
// escalation names), the rerun is a noop without a token. Then a manifest
// that omits the plan's validation (AUTO) over the stored MANUAL is T2.
func TestD6b9_SubscriptionOnAManualPlanIsDangerous(t *testing.T) {
	requireWrite(t)

	name := runPrefix() + "m"
	dir := wp6Bundle(t, "D6b.9", "proxy", name)
	api := filepath.Join(dir, "20-proxy.yaml")

	t.Cleanup(func() { wp6CleanupBundle(t, dir) })

	wp6EditFile(t, api, "      status: PUBLISHED\n", "      status: PUBLISHED\n      validation: MANUAL\n")

	wp6ManualPlanApply(t, dir)

	v, st := wp6PlanAndSub(t, name+"-proxy", name+"-proxy-plan")
	t.Logf("plan validation %s, subscription %s", v, st)

	if v != "MANUAL" || st != "ACCEPTED" {
		t.Fatalf("plan validation %q, subscription %q; want MANUAL, ACCEPTED (the approval is skipped)", v, st)
	}

	before := len(wp6Writes(t))

	if r2 := runCLI(t, "D6b.9", CLIOpts{}, "gctl", "ai", "apply", "-f", dir, "-o", "json"); r2.Code != 0 || wp6Result(t, r2).Summary.Noop != 3 {
		t.Fatalf("re-apply exit %d", r2.Code)
	}

	if after := len(wp6Writes(t)); after != before {
		t.Fatalf("the second apply sent %d write(s)", after-before)
	}

	wp6ValidationResetIsT2(t, dir, api)

	if v, _ := wp6PlanAndSub(t, name+"-proxy", name+"-proxy-plan"); v != "AUTO" {
		t.Fatalf("an omitted validation left the plan %q, want AUTO", v)
	}

	if res := wp6DeleteBundle(t, "D6b.9", dir); res.Summary.Delete != 3 {
		t.Fatalf("delete summary %+v", res.Summary)
	}

	if s := wp6RawStatus(t, autoBase+"/apis/"+name+"-proxy"); s != http.StatusNotFound {
		t.Fatalf("the API survived: %d", s)
	}

	wp6NoBlocked(t)
}

// wp6ManualPlanApply: refused without a token (exit 2, zero writes), the
// dry run is dangerous for the Subscription only, the token applies.
func wp6ManualPlanApply(t *testing.T, dir string) {
	t.Helper()

	before := len(wp6Writes(t))

	if r := runCLI(t, "D6b.9", CLIOpts{}, "gctl", "ai", "apply", "-f", dir, "-o", "json"); r.Code != 2 {
		t.Fatalf("unconfirmed apply exit %d, want 2", r.Code)
	}

	if after := len(wp6Writes(t)); after != before {
		t.Fatalf("the refused apply sent %d write(s)", after-before)
	}

	dry := runCLI(t, "D6b.9", CLIOpts{}, "gctl", "ai", "apply", "-f", dir, "--dry-run", "-o", "json")
	token := wp6TokenRE.FindString(dry.Stdout)

	reasons := wp6Reasons(t, dry)
	if dry.Code != 0 || token == "" || wp6Result(t, dry).Tier != "dangerous" || reasons["Subscription"][0] != "dangerous" ||
		!strings.Contains(strings.Join(reasons["Subscription"], "\n"), "this plan's approval is skipped") {
		t.Fatalf("dry run exit %d, reasons %v", dry.Code, reasons)
	}

	if reasons["ApiV4Definition"][0] != "write" || reasons["Application"][0] != "write" {
		t.Fatalf("other items escalated: %v", reasons)
	}

	r := runCLI(t, "D6b.9", CLIOpts{}, "gctl", "ai", "apply", "-f", dir, "--confirm", token, "-o", "json")
	if r.Code != 0 || wp6Result(t, r).Summary.Create != 3 {
		t.Fatalf("confirmed apply exit %d", r.Code)
	}
}

// wp6ValidationResetIsT2 drops the validation line and changes the version
// (so the API is PUT): the diff names T2 on the API, the token applies it.
func wp6ValidationResetIsT2(t *testing.T, dir, api string) {
	t.Helper()

	wp6EditFile(t, api, "      validation: MANUAL\n", "")
	wp6EditFile(t, api, "  version: \"1.0\"\n", "  version: \"1.1\"\n")

	d := runCLI(t, "D6b.9", CLIOpts{}, "gctl", "ai", "diff", "-f", dir, "--exit-code", "-o", "json")

	reasons := wp6Reasons(t, d)
	if d.Code != 10 || reasons["ApiV4Definition"][0] != "dangerous" ||
		!strings.Contains(strings.Join(reasons["ApiV4Definition"], "\n"), "validation MANUAL to AUTO (T2)") {
		t.Fatalf("diff exit %d, reasons %v", d.Code, reasons)
	}

	dry := runCLI(t, "D6b.9", CLIOpts{}, "gctl", "ai", "apply", "-f", dir, "--dry-run", "-o", "json")

	r := runCLI(t, "D6b.9", CLIOpts{}, "gctl", "ai", "apply", "-f", dir, "--confirm", wp6TokenRE.FindString(dry.Stdout), "-o", "json")
	if r.Code != 0 || wp6Result(t, r).Summary.Update != 1 {
		t.Fatalf("T2 apply exit %d", r.Code)
	}
}
