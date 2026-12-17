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
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// P11.1 (G0-write, SB-PLAN-1, SB-SUB-1): the plan and subscription lifecycle
// of a run-owned MCP proxy, end to end through `gctl ai`.
func TestP111_PlanAndSubscriptionLifecycle(t *testing.T) {
	requireWrite(t)

	apiID := mcpFixture(t, "p111")
	appID := appFixture(t, "p111-app")
	plansPath := gammaBase + "/modules/aim/mcp-proxies/" + url.PathEscape(apiID) + "/plans"

	// plan create (W), read back, idempotent re-run.
	planName := runPrefix() + "p111-gold"
	created := aiOK(t, "P11.1", "plan", "create", "--api", apiID, "--name", planName, "--security", "api-key", "--validation", "auto")
	planID := wp11Str(created, "id")

	if wp11Str(created, "status") != "created" || wp11Str(created, "security") != "API_KEY" || planID == "" {
		t.Fatalf("plan create: status %s security %s", wp11Str(created, "status"), wp11Str(created, "security"))
	}

	if again := noMutation(t, "P11.1", "plan", "create", "--api", apiID, "--name", planName, "--security", "api-key"); wp11Str(again, "id") != planID {
		t.Fatal("the re-run did not return the existing plan")
	}

	// plan list equals the raw list (sandwich).
	sandwich(t, func() string {
		var plans []map[string]any
		wp11RawJSON(t, plansPath, &plans)

		return planIDs(plans)
	}, func() string {
		var env struct {
			Data []map[string]any `json:"data"`
		}

		_ = json.Unmarshal([]byte(ai(t, "P11.1", "plan", "list", "--api", apiID).Stdout), &env)

		return planIDs(env.Data)
	})

	// plan update (W): description; the re-run sends nothing.
	desc := writeTemp(t, "desc.json", map[string]any{"description": "gctl ai e2e"})
	if u := aiOK(t, "P11.1", "plan", "update", "--api", apiID, planID, "-f", desc); wp11Str(u, "status") != "updated" {
		t.Fatalf("plan update: %s", wp11Str(u, "status"))
	}

	noMutation(t, "P11.1", "plan", "update", "--api", apiID, planID, "-f", desc)

	// Validation MANUAL is a write; back to AUTO removes the review: dangerous.
	// A changed security configuration (same type) is dangerous too
	// (WP11-SEC-02).
	manual := writeTemp(t, "manual.json", map[string]any{"validation": "MANUAL"})
	auto := writeTemp(t, "auto.json", map[string]any{"validation": "AUTO"})
	aiOK(t, "P11.1", "plan", "update", "--api", apiID, planID, "-f", manual)
	wp11Confirmed(t, "P11.1", "plan", "update", "--api", apiID, planID, "-f", auto)

	query := writeTemp(t, "query.json", map[string]any{"security": map[string]any{"type": "API_KEY", "configuration": map[string]any{"source": "QUERY_PARAMETER"}}})
	wp11Confirmed(t, "P11.1", "plan", "update", "--api", apiID, planID, "-f", query)

	// A -f security type in another spelling is a usage error before any
	// write, without a plan (V11-02).
	for _, typ := range []string{"keyless", "KEY_LESS"} {
		body := writeTemp(t, "open-"+typ+".json", map[string]any{"name": runPrefix() + "p111-x", "validation": "AUTO", "security": map[string]any{"type": typ}})
		if plan := refused(t, "P11.1", "plan", "create", "--api", apiID, "-f", body); plan != nil {
			t.Fatalf("security.type %s: a plan was offered", typ)
		}
	}

	// A keyless plan is dangerous: refused without a token, created with it.
	keyless := wp11Confirmed(t, "P11.1", "plan", "create", "--api", apiID, "--name", runPrefix()+"p111-open", "--security", "keyless")
	if wp11Str(keyless, "security") != "KEYLESS" {
		t.Fatalf("keyless plan security %s", wp11Str(keyless, "security"))
	}

	// Publishing a keyless plan opens the API to unauthenticated callers:
	// dangerous (WP11-SEC-01). The fixture proxy is never deployed.
	if p := wp11Confirmed(t, "P11.1", "plan", "publish", "--api", apiID, wp11Str(keyless, "id")); wp11Str(p, "state") != "PUBLISHED" {
		t.Fatalf("keyless publish: state %s", wp11Str(p, "state"))
	}

	wp11Confirmed(t, "P11.1", "plan", "close", "--api", apiID, wp11Str(keyless, "id"))

	// publish (W), idempotent.
	if p := aiOK(t, "P11.1", "plan", "publish", "--api", apiID, planID); wp11Str(p, "state") != "PUBLISHED" {
		t.Fatalf("publish: state %s", wp11Str(p, "state"))
	}

	noMutation(t, "P11.1", "plan", "publish", "--api", apiID, planID)

	subID := subscriptionSteps(t, apiID, planID, appID)

	// close (D), then retire the plan: deprecate (D), close (D).
	if c := wp11Confirmed(t, "P11.1", "subscription", "close", "--api", apiID, subID); wp11Str(c, "state") != "CLOSED" {
		t.Fatalf("close: %s", wp11Str(c, "state"))
	}

	if d := wp11Confirmed(t, "P11.1", "plan", "deprecate", "--api", apiID, planID); wp11Str(d, "state") != "DEPRECATED" {
		t.Fatalf("deprecate: %s", wp11Str(d, "state"))
	}

	if c := wp11Confirmed(t, "P11.1", "plan", "close", "--api", apiID, planID); wp11Str(c, "state") != "CLOSED" {
		t.Fatalf("plan close: %s", wp11Str(c, "state"))
	}
}

func planIDs(plans []map[string]any) string {
	ids := make([]string, 0, len(plans))
	for _, p := range plans {
		ids = append(ids, wp11Str(p, "id")+":"+wp11Str(p, "status"))
	}

	return strings.Join(sortStrings(ids), ",")
}

func sortStrings(s []string) []string {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}

	return s
}

// subscriptionSteps runs create, get, pause, resume, key reveal, renew and
// revoke; it returns the subscription id.
func subscriptionSteps(t *testing.T, apiID, planID, appID string) string {
	t.Helper()

	sub := aiOK(t, "P11.1", "subscription", "create", "--api", apiID, "--plan", planID, "--application", appID)
	subID := wp11Str(sub, "id")

	if wp11Str(sub, "status") != "created" || subID == "" {
		t.Fatalf("subscription create: %s", wp11Str(sub, "status"))
	}

	noMutation(t, "P11.1", "subscription", "create", "--api", apiID, "--plan", planID, "--application", appID)

	// The raw key list is read in memory only, to prove no value leaks.
	keysPath := v2Base + "/apis/" + url.PathEscape(apiID) + "/subscriptions/" + url.PathEscape(subID) + "/api-keys"

	var keys struct {
		Data []struct {
			ID  string `json:"id"`
			Key string `json:"key"`
		} `json:"data"`
	}

	wp11RawJSON(t, keysPath, &keys)

	if len(keys.Data) == 0 || keys.Data[0].Key == "" {
		t.Fatal("the subscription has no API key")
	}

	firstKey := keys.Data[0]

	// The key was created with the subscription, under this run's proxy:
	// register its id so the fence lets the run revoke it.
	proxy.Register(firstKey.ID)
	noKey := func(r Result) {
		t.Helper()

		if strings.Contains(r.Stdout+r.Stderr, firstKey.Key) {
			t.Fatalf("an API key value reached the CLI output (rule: subscription-key)")
		}
	}

	noKey(ai(t, "P11.1", "subscription", "get", "--api", apiID, subID))
	noKey(ai(t, "P11.1", "subscription", "list", "--api", apiID, "--all"))

	if p := aiOK(t, "P11.1", "subscription", "pause", "--api", apiID, subID); wp11Str(p, "state") != "PAUSED" {
		t.Fatalf("pause: %s", wp11Str(p, "state"))
	}

	noMutation(t, "P11.1", "subscription", "pause", "--api", apiID, subID)

	if r := wp11Confirmed(t, "P11.1", "subscription", "resume", "--api", apiID, subID); wp11Str(r, "state") != "ACCEPTED" {
		t.Fatalf("resume: %s", wp11Str(r, "state"))
	}

	revealKey(t, apiID, subID, firstKey.Key, noKey)

	renewed := aiOK(t, "P11.1", "subscription", "key", "renew", "--api", apiID, subID)
	if wp11Str(renewed, "id") == "" || wp11Str(renewed, "id") == firstKey.ID {
		t.Fatal("renew returned no new key id")
	}

	// A first expiry is a write; moving it later is dangerous (WP11-SEC-07).
	newKey := wp11Str(renewed, "id")
	proxy.Register(newKey)

	soon, later := time.Now().Add(30*24*time.Hour).UTC().Format(time.RFC3339), time.Now().Add(60*24*time.Hour).UTC().Format(time.RFC3339)
	aiOK(t, "P11.1", "subscription", "key", "set-expiry", "--api", apiID, subID, newKey, "--at", soon)
	wp11Confirmed(t, "P11.1", "subscription", "key", "set-expiry", "--api", apiID, subID, newKey, "--at", later)

	aiOK(t, "P11.1", "subscription", "change-end-date", "--api", apiID, subID, "--at", soon)
	wp11Confirmed(t, "P11.1", "subscription", "change-end-date", "--api", apiID, subID, "--at", later)

	if r := wp11Confirmed(t, "P11.1", "subscription", "key", "revoke", "--api", apiID, subID, firstKey.ID); r["revoked"] != true {
		t.Fatal("the revoked key is not revoked on read-back")
	}

	noMutation(t, "P11.1", "subscription", "key", "revoke", "--api", apiID, subID, firstKey.ID)

	return subID
}

// revealKey writes the key to a 0600 file and checks no stream carries it.
func revealKey(t *testing.T, apiID, subID, want string, noKey func(Result)) {
	t.Helper()

	out := filepath.Join(t.TempDir(), "key.txt")
	args := []string{"subscription", "key", "reveal", "--api", apiID, subID, "-f", out}

	r := ai(t, "P11.1", args...)
	noKey(r)

	if r.Code != 2 {
		t.Fatalf("reveal without --confirm: exit %d", r.Code)
	}

	if _, err := os.Stat(out); err == nil {
		t.Fatal("reveal wrote the file before confirmation")
	}

	details, _ := envelope(t, r.Stderr)["details"].(map[string]any)

	r = ai(t, "P11.1", append(args, "--confirm", asString(details["confirmToken"]))...)
	noKey(r)

	if r.Code != 0 {
		t.Fatalf("reveal: exit %d (%s)", r.Code, errorCode(r.Stderr))
	}

	info, err := os.Stat(out)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode %v (%v)", info.Mode().Perm(), err)
	}

	data, _ := os.ReadFile(out) //nolint:gosec // test temp file
	if strings.TrimSpace(string(data)) != want {
		t.Fatal("the key file does not hold the newest usable key")
	}
}
