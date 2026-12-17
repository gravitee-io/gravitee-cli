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
	"strings"
	"testing"
	"time"
)

// B1 `ai explain` live acceptance (12-proposals-vetting, "Approved build
// list"). B1.1 makes its own refused call: a keyless call to a dr-e2e LLM
// proxy that has only an API-key plan (401), then explains it with gctl-ro.
// B1.2 reads only: it explains an FGA-denied MCP request already in the
// decision log (setting up FGA on a dr-e2e proxy is not cheap: a studio, a
// GAPL policy, a PDP commit and a user token), and skips when there is none.

func init() {
	// The environment log search reads only (SEC-S2 evidence: spikes B1-2).
	registerNonpersist(http.MethodPost, `^/management/v2/organizations/[^/]+/environments/[^/]+/logs/search$`)
}

// explainResult is the part of `ai explain -o json` the tests read.
type explainResult struct {
	ID        string `json:"id"`
	MatchedBy string `json:"matchedBy"`
	Log       struct {
		Plan *struct {
			ID string `json:"id"`
		} `json:"plan"`
		RequestID     string `json:"requestId"`
		TransactionID string `json:"transactionId"`
		APIID         string `json:"apiId"`
		ErrorKey      string `json:"errorKey"`
		Status        int    `json:"status"`
	} `json:"log"`
	Authz struct {
		Decisions []struct {
			EventID          string `json:"eventId"`
			Decision         string `json:"decision"`
			PolicyGeneration string `json:"policyGeneration"`
			MatchedRules     []struct {
				Name   string `json:"name"`
				Effect string `json:"effect"`
			} `json:"matchedRules"`
		} `json:"decisions"`
		Found bool `json:"found"`
	} `json:"authz"`
	LikelyCause struct {
		Code string `json:"code"`
		Text string `json:"text"`
	} `json:"likelyCause"`
	Next []string `json:"next"`
}

// explain runs `<bin> ai explain <id> --wait 30s -o json` and checks that
// it sent only GETs and the two allow-listed searches.
func explain(t *testing.T, acc, bin, id string) (explainResult, Result) {
	t.Helper()

	mark := len(requestsOf(t))
	r := runCLI(t, acc, CLIOpts{}, bin, "ai", "explain", id, "--wait", "30s", "-o", "json")

	assertNoSecrets(t, r.Stdout, r.Stderr)

	for i, rec := range requestsOf(t) {
		if i < mark || rec.Method == http.MethodGet || strings.HasPrefix(rec.Path, "gateway:") {
			continue
		}

		if rec.Method != http.MethodPost || !strings.HasSuffix(rec.Path, "/logs/search") || rec.Blocked {
			t.Fatalf("%s: ai explain sent %s %s (blocked %v)", acc, rec.Method, rec.Path, rec.Blocked)
		}
	}

	var res explainResult
	if r.Code == 0 {
		if err := json.Unmarshal([]byte(r.Stdout), &res); err != nil {
			t.Fatalf("%s: ai explain printed no result: %v", acc, err)
		}
	}

	return res, r
}

// TestB1_1_ExplainKeylessCall is acceptance criterion 1: a keyless call to
// a keyed API is explained with its status 401, GATEWAY_PLAN_UNRESOLVABLE
// and the plan cause, found by the transaction id the gateway returned.
func TestB1_1_ExplainKeylessCall(t *testing.T) {
	requireWrite(t)

	p := runPrefix() + "b1"
	aim := gammaBase + "/modules/aim"

	created := doc(t, gctl(t, "B1.1", 0, "llm-proxy", "create", "--name", p, "--context-path", "/"+p,
		"--target", "https://llm.example.com/v1", "--model", p+"-m"))
	id := strOf(created, "id")
	xTeardown(t, "LLM proxy", aim+"/llm-proxies/"+url.PathEscape(id), "llm-proxy", "delete", id)

	// llm-proxy create makes the API with one API-key plan: a call without
	// a key resolves no plan.
	if dep := doc(t, gctl(t, "B1.1", 0, "llm-proxy", "deploy", id)); dep["deploymentState"] != "DEPLOYED" {
		t.Fatalf("B1.1: deploy: %v", dep["deploymentState"])
	}

	wp11Confirmed(t, "B1.1", "deployable", "start", id)

	path := "/" + p + "/chat/completions"
	body := map[string]any{"model": p + "-m", "messages": []any{map[string]any{"role": "user", "content": "hi"}}}

	var (
		status int
		header http.Header
	)

	eventually(t, 60*time.Second, 2*time.Second, func() (bool, string) {
		status, header, _ = gatewayCall(t, path, nil, body)

		return status != http.StatusNotFound && status != 0, http.StatusText(status)
	})

	tx, req := header.Get("X-Gravitee-Transaction-Id"), header.Get("X-Gravitee-Request-Id")
	t.Logf("B1.1 gateway: keyless call %d, transaction id header %v, request id header %v", status, tx != "", req != "")

	if status != http.StatusUnauthorized || tx == "" {
		t.Fatalf("B1.1: the keyless call answered %d (transaction id present: %v), want 401 with one", status, tx != "")
	}

	b11Check(t, id, tx, req)
}

// b11Check explains the keyless call by its transaction id (gctl-ro) and
// its request id (gctl), and an id that is never indexed.
func b11Check(t *testing.T, id, tx, req string) {
	t.Helper()

	res, r := explain(t, "B1.1", "gctl-ro", tx)
	if r.Code != 0 {
		t.Fatalf("B1.1: gctl-ro ai explain: exit %d (%s)", r.Code, errCode(r.Stderr))
	}

	// The log may be indexed between the transaction id search and the
	// request id search of one poll: when the two ids are equal, either
	// search may be the one that finds it.
	matched := res.MatchedBy == "TRANSACTION_ID" || (res.MatchedBy == "REQUEST_ID" && req == tx)

	if !matched || res.Log.TransactionID != tx || res.Log.APIID != id || res.Log.Status != 401 ||
		res.Log.ErrorKey != "GATEWAY_PLAN_UNRESOLVABLE" || res.LikelyCause.Code != "PLAN_UNRESOLVABLE" || res.Authz.Found {
		t.Fatalf("B1.1: explanation %+v", res)
	}

	if req != "" && res.Log.RequestID != req {
		t.Fatalf("B1.1: request id %q, the gateway answered %q", res.Log.RequestID, req)
	}

	if len(res.Next) == 0 || !strings.HasPrefix(res.Next[0], "gctl-ro ai observe log get ") {
		t.Fatalf("B1.1: next %v", res.Next)
	}

	b11ByRequestIDAndUnknown(t, tx, req)
}

// b11ByRequestIDAndUnknown explains the call by its request id with the
// write binary, then an id that is never indexed (AC3 live: exit 5).
func b11ByRequestIDAndUnknown(t *testing.T, tx, req string) {
	t.Helper()

	if req != "" {
		byReq, r := explain(t, "B1.1", "gctl", req)
		if r.Code != 0 || byReq.Log.TransactionID != tx || byReq.LikelyCause.Code != "PLAN_UNRESOLVABLE" {
			t.Fatalf("B1.1: explain by request id: exit %d, %+v", r.Code, byReq)
		}
	}

	r := runCLI(t, "B1.1", CLIOpts{}, "gctl-ro", "ai", "explain", runPrefix()+"b1-never", "--wait", "3s", "-o", "json")
	if r.Code != 5 || !strings.Contains(r.Stderr, "no log found within 3s; indexing can lag, or logging may be disabled on the API") {
		t.Fatalf("B1.1: unknown id: exit %d (%s)", r.Code, errCode(r.Stderr))
	}
}

// TestB1_2_ExplainForbiddenToolCall is acceptance criterion 2, read-only: an
// MCP request the GAPL policy refused (FORBID in the decision log of the
// last 30 days) is explained with decision FORBID, its matched rules and
// policy generation, and the same request id as its log.
func TestB1_2_ExplainForbiddenToolCall(t *testing.T) {
	requireN1(t)

	// observe decisions is a read leaf of gctl only (its search sends a page
	// query, which the gctl-ro guard refuses).
	list := ai(t, "B1.2", "observe", "decisions", "--outcome", "FORBID", "--since", "30d", "--per-page", "20")

	if list.Code != 0 {
		t.Fatalf("B1.2: observe decisions: exit %d (%s)", list.Code, errCode(list.Stderr))
	}

	var page struct {
		Data []struct {
			RequestID string `json:"requestId"`
			APIID     string `json:"apiId"`
			APIType   string `json:"apiType"`
			Authz     struct {
				EventID string `json:"eventId"`
			} `json:"authz"`
		} `json:"data"`
	}

	if err := json.Unmarshal([]byte(list.Stdout), &page); err != nil {
		t.Fatalf("B1.2: observe decisions printed no page: %v", err)
	}

	// Prefer a refused call (403, a tools/call); a tools/list that GAPL
	// filtered (200 with a FORBID record) is the fallback.
	var (
		fallback       *explainResult
		fallbackReq    string
		fallbackAPI    string
		tried, request int
	)

	for _, d := range page.Data {
		if d.APIType != "MCP" || d.RequestID == "" || tried == 8 {
			continue
		}

		tried++

		res, r := explain(t, "B1.2", "gctl-ro", d.RequestID)
		if r.Code == 5 {
			continue // its connection log is older or not kept
		}

		if r.Code != 0 {
			t.Fatalf("B1.2: gctl-ro ai explain: exit %d (%s)", r.Code, errCode(r.Stderr))
		}

		if res.Log.Status == http.StatusForbidden {
			b12Check(t, res, d.RequestID, d.APIID)

			return
		}

		if fallback == nil {
			fallback, fallbackReq, fallbackAPI = &res, d.RequestID, d.APIID
		}

		request++
	}

	if fallback != nil {
		t.Logf("B1.2: no refused call among %d candidates; checking a filtered one", request)
		b12Check(t, *fallback, fallbackReq, fallbackAPI)

		return
	}

	t.Skip("B1.2: no FGA-denied MCP request with a connection log in the last 30 days")
}

func b12Check(t *testing.T, res explainResult, requestID, apiID string) {
	t.Helper()

	if res.Log.RequestID != requestID || res.Log.APIID != apiID || !res.Authz.Found || len(res.Authz.Decisions) == 0 {
		t.Fatalf("B1.2: explanation %+v", res)
	}

	d := res.Authz.Decisions[0]
	forbidRule := false

	for _, r := range d.MatchedRules {
		forbidRule = forbidRule || r.Effect == "FORBID"
	}

	if d.Decision != "FORBID" || !forbidRule || d.PolicyGeneration == "" {
		t.Fatalf("B1.2: first decision %+v", d)
	}

	want := "AUTHZ_FORBID"
	if res.Log.Status >= 200 && res.Log.Status < 300 {
		want = "AUTHZ_FILTERED"
	}

	if res.LikelyCause.Code != want {
		t.Fatalf("B1.2: status %d, likely cause %s, want %s", res.Log.Status, res.LikelyCause.Code, want)
	}

	// The decision is the one `observe decision` reads for that event.
	raw := aiOK(t, "B1.2", "observe", "decision", d.EventID, "--api", apiID)
	authz, _ := raw["authz"].(map[string]any)

	if asString(raw["requestId"]) != requestID || asString(authz["decision"]) != "FORBID" {
		t.Fatalf("B1.2: observe decision %s: request %q decision %q", d.EventID, asString(raw["requestId"]), asString(authz["decision"]))
	}

	t.Logf("B1.2: request status %d, decision FORBID at generation %s, %d matched rules", res.Log.Status, d.PolicyGeneration, len(d.MatchedRules))
}
