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
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// publicCardEnv names the URL of a public A2A agent card (no credential, a
// static document) that the control plane may fetch. The control plane
// fetches only public hosts and example.com serves no card, so the repo
// names no such host: the private e2e environment file sets it.
const publicCardEnv = "E2E_PUBLIC_CARD_URL"

// K5b.6b (G0-write): the success path of card fetch. Dry run (token, no
// write, the plan names the host) → confirmed: one POST, the prefilled
// definition (name, endpoints, the card) equal to a raw _fetchCard of the
// same URL → a re-run answers the same definition → card parse of the
// fetched card yields the same endpoints → nothing was stored (agent count).
// Then the fetched card is used: a run agent of the manual source takes it
// (renamed to the run prefix, so the agent stays this run's) through card
// set, the raw read-back has the card's endpoint, a second set sends nothing,
// and the agent is deleted (404).
func TestK5b6b_CardFetchSuccessPath(t *testing.T) { //nolint:cyclop,funlen // one live scenario, checked step by step
	requireWrite(t)

	target := os.Getenv(publicCardEnv)
	if target == "" {
		t.Skip("pending: set " + publicCardEnv + " to a public A2A card URL (the control plane fetches only public hosts)")
	}

	u, err := url.Parse(target)
	if err != nil || u.Host == "" {
		t.Fatal(publicCardEnv + " is not an absolute URL")
	}

	agentsPath := gammaBase + "/modules/aim/catalog/agents?perPage=1"
	countBefore := totalCount(t, agentsPath)
	args := []string{"agent", "card", "fetch", "--url", target}

	start := len(requestsOf(t))
	plan := agentRun(t, "K5b.6b", append(args, "--dry-run")...)

	token, _ := plan["confirmToken"].(string)
	if token == "" || nonGET(t, start) != 0 || !strings.Contains(fmt.Sprint(plan), u.Host) {
		t.Fatalf("dry run: token %t, %d non-GET, plan names the host: %t", token != "", nonGET(t, start), strings.Contains(fmt.Sprint(plan), u.Host))
	}

	fetched, n := k5b6bFetch(t, target, append(args, "--confirm", token)...)
	if n != 1 {
		t.Fatalf("confirmed fetch: %d non-GET, want 1", n)
	}

	endpoints := k5b6bEndpoints(fetched)
	card := str(fetched, "a2aCard")

	var cardDoc map[string]any
	if str(fetched, "name") == "" || len(endpoints) == 0 || json.Unmarshal([]byte(card), &cardDoc) != nil {
		t.Fatalf("confirmed fetch: name set %t, %d endpoint(s), card is a JSON object %t", str(fetched, "name") != "", len(endpoints), cardDoc != nil)
	}

	// Sandwich: the raw route answers the same definition.
	raw := k5b6bRawFetch(t, target)

	if str(raw, "name") != str(fetched, "name") || strings.Join(k5b6bEndpoints(raw), ",") != strings.Join(endpoints, ",") {
		t.Fatal("gctl and the raw _fetchCard answer different definitions")
	}

	// A W leaf without a token runs; the re-run answers the same definition.
	if again, n := k5b6bFetch(t, target, args...); str(again, "name") != str(fetched, "name") ||
		strings.Join(k5b6bEndpoints(again), ",") != strings.Join(endpoints, ",") || n != 1 {
		t.Fatalf("re-run: a different definition or %d non-GET", n)
	}

	// The fetched card goes through the server's parser to the same endpoints.
	cardFile := agentFile(t, "fetched.json", card)
	if parsed := agentRun(t, "K5b.6b", "agent", "card", "parse", "-f", cardFile); strings.Join(k5b6bEndpoints(parsed), ",") != strings.Join(endpoints, ",") {
		t.Fatal("card parse of the fetched card yields other endpoints")
	}

	if after := totalCount(t, agentsPath); after != countBefore {
		t.Skipf("external-drift: the agent count moved %d -> %d during the fetches (other writers on the stack)", countBefore, after)
	}

	k5b6bSetFetchedCard(t, cardDoc, endpoints[0])
}

// k5b6bSetFetchedCard gives a run agent of the manual source the fetched
// card. card set replaces the agent's name with the card's, so the card is
// renamed to the agent's run-prefixed name first.
func k5b6bSetFetchedCard(t *testing.T, cardDoc map[string]any, endpoint string) {
	t.Helper()

	p := runPrefix()
	manualID, _ := k5bManualSource(t, p)

	agent := agentRun(t, "K5b.6b", "agent", "create", "--source", manualID, "--origin", "CUSTOM", "--name", p+"ag6", "--description", "gctl e2e fetched card")
	agentID := str(agent, "id")

	if str(agent, "status") != "created" || agentID == "" {
		t.Fatalf("agent create: %v", agent["status"])
	}

	agentPath := gammaBase + "/modules/aim/catalog/agents/" + url.PathEscape(agentID)

	t.Cleanup(func() {
		if agentCode(t, "K5b.6b", "agent", "get", agentID) == 0 {
			_ = agentCode(t, "K5b.6b", "agent", "delete", agentID, "--confirm", agentToken(t, "agent", "delete", agentID))
		}
	})

	cardDoc["name"] = p + "ag6"

	renamed, err := json.Marshal(cardDoc)
	if err != nil {
		t.Fatal(err)
	}

	file := agentFile(t, "card6.json", string(renamed))

	if set := agentRun(t, "K5b.6b", "agent", "card", "set", agentID, "-f", file); str(set, "status") != "card-set" || set["entrypoints"] == float64(0) {
		t.Fatalf("card set of the fetched card: %v with %v entrypoint(s)", set["status"], set["entrypoints"])
	}

	got := rawJSON(t, agentPath)
	def, _ := got["definition"].(map[string]any)

	if str(def, "name") != p+"ag6" || !strings.Contains(strings.Join(k5b6bEndpoints(def), ","), endpoint) {
		t.Fatalf("raw read-back: run name kept %t, the card's endpoint present %t", str(def, "name") == p+"ag6",
			strings.Contains(strings.Join(k5b6bEndpoints(def), ","), endpoint))
	}

	if again := agentUnchanged(t, "K5b.6b", "agent", "card", "set", agentID, "-f", file); str(again, "status") != "unchanged" {
		t.Fatalf("card set re-run: %v", again["status"])
	}

	if del := agentConfirmed(t, "K5b.6b", 0, "agent", "delete", agentID); str(del, "status") != "deleted" {
		t.Fatalf("delete: %v", del["status"])
	}

	agentGone(t, agentPath)
}

// k5b6bEndpoints lists the entrypoint URLs of a definition.
func k5b6bEndpoints(def map[string]any) []string {
	eps, _ := def["entrypoints"].([]any)
	out := make([]string, 0, len(eps))

	for _, e := range eps {
		m, _ := e.(map[string]any)
		out = append(out, str(m, "url"))
	}

	return out
}

// The public card host is a third party: the control plane gives it 10 s and
// answers 502 agent.card.fetch_failed when it is slow (run 8ed6c943, while a
// GET of the same URL from the test host answered 200). Each fetch of K5b.6b
// therefore gets one retry on exactly that answer; a second one is
// external-drift with the controls in the skip reason. Any other
// failure stays fatal, and the failure path itself stays asserted by K5b.6.

// k5b6bRetryPause is the wait before the one retry of a fetch.
const k5b6bRetryPause = 5 * time.Second

// k5b6bFetchFailed is the server code of a card fetch the control plane
// could not complete (unreachable, slow, non-2xx).
const k5b6bFetchFailed = "agent.card.fetch_failed"

// k5b6bGctlTransient tells a gctl card fetch that may pass on a retry: exit
// 9 with the error envelope of a 502 agent.card.fetch_failed.
func k5b6bGctlTransient(code int, stderr string) bool {
	var env struct {
		Error struct {
			HTTPStatus    *int    `json:"httpStatus"`
			TechnicalCode *string `json:"technicalCode"`
		} `json:"error"`
	}

	if code != 9 || json.Unmarshal([]byte(stderr), &env) != nil {
		return false
	}

	e := env.Error

	return e.HTTPStatus != nil && *e.HTTPStatus == http.StatusBadGateway &&
		e.TechnicalCode != nil && *e.TechnicalCode == k5b6bFetchFailed
}

// k5b6bRawTransient is k5b6bGctlTransient for a raw _fetchCard answer.
func k5b6bRawTransient(status int, body []byte) bool {
	var doc struct {
		Code string `json:"code"`
	}

	return status == http.StatusBadGateway && json.Unmarshal(body, &doc) == nil && doc.Code == k5b6bFetchFailed
}

// k5b6bFetch runs gctl ai <args> -o json (a card fetch of target) and
// returns its document and the non-GET count of the attempt that answered.
// Every attempt must send exactly one POST.
func k5b6bFetch(t *testing.T, target string, args ...string) (map[string]any, int) {
	t.Helper()

	full := append(append([]string{"ai"}, args...), "-o", "json")

	for attempt := 1; ; attempt++ {
		start := len(requestsOf(t))
		r := runCLI(t, "K5b.6b", CLIOpts{}, "gctl", full...)
		n := nonGET(t, start)

		if r.Code == 0 {
			assertNoSecrets(t, r.Stdout, r.Stderr)

			var doc map[string]any
			if err := json.Unmarshal([]byte(r.Stdout), &doc); err != nil {
				t.Fatalf("gctl ai %s: stdout is not one JSON object", strings.Join(args, " "))
			}

			return doc, n
		}

		assertNoSecretsOnStderr(t, r.Stderr)

		if !k5b6bGctlTransient(r.Code, r.Stderr) || n != 1 {
			first, _, _ := strings.Cut(r.Stderr, "\n")
			t.Fatalf("gctl ai %s: exit %d, %d non-GET (%s)", strings.Join(args, " "), r.Code, n, first)
		}

		k5b6bRetryOrSkip(t, target, "gctl ai agent card fetch", attempt)
	}
}

// k5b6bRawFetch is the raw POST _fetchCard of target, with the same retry.
func k5b6bRawFetch(t *testing.T, target string) map[string]any {
	t.Helper()

	for attempt := 1; ; attempt++ {
		status, body := rawDoJSON(t, "POST", gammaBase+"/modules/aim/catalog/agents/_fetchCard", map[string]any{"url": target})

		var raw map[string]any
		if status == http.StatusOK && json.Unmarshal(body, &raw) == nil {
			return raw
		}

		if !k5b6bRawTransient(status, body) {
			t.Fatalf("raw _fetchCard: %d", status)
		}

		k5b6bRetryOrSkip(t, target, "raw _fetchCard", attempt)
	}
}

// k5b6bRetryOrSkip waits before the one retry, or after the second 502
// skips as external-drift with two controls: the stack itself answers (a
// read of the agents) and a GET of the card URL from the test host.
func k5b6bRetryOrSkip(t *testing.T, target, what string, attempt int) {
	t.Helper()

	if attempt == 1 {
		t.Logf("K5b.6b: %s answered 502 %s (the third-party card host was slow or unreachable); one retry", what, k5b6bFetchFailed)
		time.Sleep(k5b6bRetryPause)

		return
	}

	totalCount(t, gammaBase+"/modules/aim/catalog/agents?perPage=1") // fatal unless the stack answers

	t.Skipf("external-drift: %s answered 502 %s twice (the control plane could not fetch the third-party card host); "+
		"controls: the stack answers reads, a GET of the card URL from the test host gave %s", what, k5b6bFetchFailed, k5b6bHostControl(target))
}

// k5b6bHostControl GETs the card URL from the test host (no credential, the
// body is discarded) and names the outcome; the error text is not echoed.
func k5b6bHostControl(target string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "no request (the URL does not parse)"
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "no answer (unreachable or over 10 s)"
	}

	_ = resp.Body.Close()

	return "HTTP " + fmt.Sprint(resp.StatusCode)
}
