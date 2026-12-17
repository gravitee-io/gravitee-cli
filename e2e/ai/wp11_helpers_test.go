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
	"time"
)

// wp11-platform e2e helpers. Fixtures that another WP's leaf would create
// (an MCP proxy, an application) are made with rawDoJSON through the fence
// (07 P1b-11), with the request shapes recorded in spikes.md (WP11).

// ai runs `gctl ai <args> -o json`.
func ai(t *testing.T, id string, args ...string) Result {
	t.Helper()

	return runCLI(t, id, CLIOpts{}, "gctl", append(append([]string{"ai"}, args...), "-o", "json")...)
}

// aiOK runs a command that must succeed and returns its JSON document.
func aiOK(t *testing.T, id string, args ...string) map[string]any {
	t.Helper()

	return okDoc(t, ai(t, id, args...), args)
}

// errorCode returns the envelope code and technical code (never the message).
func errorCode(stderr string) string {
	var env map[string]map[string]any
	if json.Unmarshal([]byte(stderr), &env) != nil {
		return "no envelope"
	}

	return asString(env["error"]["code"]) + " " + asString(env["error"]["technicalCode"])
}

func asString(v any) string {
	s, _ := v.(string)

	return s
}

// confirmed runs a W/D command that needs confirmation: the first run must
// refuse with exit 2 and make no mutating request; the second runs with the
// token from error.details.confirmToken.
//
// A confirm token lives 10 minutes of wall-clock time. When the host was
// suspended between the refusal and the confirmation (run f0931ca7: idle
// sleep of 15 minutes, `pmset -g log`), the token has expired for a reason
// that is not the CLI's: the step is refused again once, with a fresh token,
// and the sleep is logged. Any other failure fails the test.
func wp11Confirmed(t *testing.T, id string, args ...string) map[string]any {
	t.Helper()

	for attempt := 0; ; attempt++ {
		start := time.Now()
		token := wp11RefusedToken(t, id, args...)

		r := ai(t, id, append(args, "--confirm", token)...)
		if r.Code == 0 || attempt > 0 || !tokenExpired(r) {
			return okDoc(t, r, args)
		}

		if slept := hostSlept(start); slept > 0 {
			t.Logf("%s: the host slept %s after the token was minted (exit %d); confirming again with a fresh token",
				strings.Join(args[:min(3, len(args))], " "), slept.Round(time.Second), r.Code)

			continue
		}

		return okDoc(t, r, args)
	}
}

// tokenExpired reports whether r is the confirm-token expiry refusal
// (exit 6, internal/aicmd verifyToken): the only failure wp11Confirmed
// retries. Any other failure, a post-write read-back mismatch included, is
// reported, never hidden by a second write (WP11-SEC-R1-02).
func tokenExpired(r Result) bool {
	var env struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}

	return r.Code == 6 && json.Unmarshal([]byte(r.Stderr), &env) == nil && env.Error.Message == "the confirm token has expired"
}

// hostSlept returns how much longer the wall clock ran than the monotonic
// clock since start (0 below 30 seconds): the time the host was suspended.
func hostSlept(start time.Time) time.Duration {
	wall := time.Now().Round(0).Sub(start.Round(0))
	if d := wall - time.Since(start); d > 30*time.Second {
		return d
	}

	return 0
}

// okDoc checks a command result that must succeed and decodes its JSON.
func okDoc(t *testing.T, r Result, args []string) map[string]any {
	t.Helper()

	if r.Code != 0 {
		t.Fatalf("%s: exit %d (%s)", strings.Join(args[:min(3, len(args))], " "), r.Code, errorCode(r.Stderr))
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	var doc map[string]any
	if err := json.Unmarshal([]byte(r.Stdout), &doc); err != nil {
		t.Fatalf("%s: stdout is not a JSON object", args[0])
	}

	return doc
}

// wp11RefusedToken runs a W/D command without --confirm: it must refuse with
// exit 2 and no mutating request; it returns error.details.confirmToken.
func wp11RefusedToken(t *testing.T, id string, args ...string) string {
	t.Helper()

	before := len(mutating(t))

	r := ai(t, id, args...)
	if r.Code != 2 {
		t.Fatalf("%s without --confirm: exit %d, want 2", strings.Join(args[:min(3, len(args))], " "), r.Code)
	}

	if n := len(mutating(t)) - before; n != 0 {
		t.Fatalf("%s without --confirm made %d mutating request(s)", args[0], n)
	}

	details, _ := envelope(t, r.Stderr)["details"].(map[string]any)

	token := asString(details["confirmToken"])
	if token == "" {
		t.Fatal("no confirm token in the refusal")
	}

	return token
}

// refused runs a command that must stop before any write with exit 2 and
// returns the plan of the refusal ("" when the refusal is a usage error
// without a plan).
func refused(t *testing.T, id string, args ...string) map[string]any {
	t.Helper()

	before := len(mutating(t))

	r := ai(t, id, args...)
	if r.Code != 2 {
		t.Fatalf("%s: exit %d, want 2", strings.Join(args[:min(3, len(args))], " "), r.Code)
	}

	if n := len(mutating(t)) - before; n != 0 {
		t.Fatalf("%s made %d mutating request(s) before its refusal", args[0], n)
	}

	// A refusal prints nothing on stdout; its stderr envelope is checked.
	if r.Stdout != "" {
		t.Fatalf("%s: the refusal printed to stdout", args[0])
	}

	assertNoSecrets(t, "{}", r.Stderr)

	details, _ := envelope(t, r.Stderr)["details"].(map[string]any)
	plan, _ := details["plan"].(map[string]any)

	return plan
}

// mutating returns the non-GET requests of the current test.
func mutating(t *testing.T) []ProxyRecord {
	t.Helper()

	var out []ProxyRecord

	for _, r := range requestsOf(t) {
		if r.Method != http.MethodGet {
			out = append(out, r)
		}
	}

	return out
}

// noMutation runs a command expected to change nothing (an idempotent
// re-run) and fails when it sent any non-GET request.
func noMutation(t *testing.T, id string, args ...string) map[string]any {
	t.Helper()

	before := len(mutating(t))
	doc := aiOK(t, id, args...)

	if n := len(mutating(t)) - before; n != 0 {
		t.Fatalf("re-run of %s sent %d mutating request(s), want 0", strings.Join(args[:min(3, len(args))], " "), n)
	}

	return doc
}

// rawJSON decodes a raw GET that must answer 200.
func wp11RawJSON(t *testing.T, path string, v any) {
	t.Helper()

	status, body := rawGet(t, path)
	if status != http.StatusOK || json.Unmarshal(body, v) != nil {
		t.Fatalf("raw GET: %d", status)
	}
}

// mcpFixture creates a run-owned MCP PROXY proxy (never deployed, one
// API_KEY plan) and deletes it when the test ends.
func mcpFixture(t *testing.T, suffix string) string {
	t.Helper()

	name := runPrefix() + suffix
	body := map[string]any{
		"name": name, "contextPath": "/" + name, "serverUrl": "https://api.example.com/mcp", "mode": "PROXY", "deploy": false,
		"description": "gctl ai e2e fixture; deleted by the run that created it",
		"plans":       []any{map[string]any{"name": name + "-p0", "security": map[string]any{"type": "API_KEY", "configuration": map[string]any{"source": "HEADER"}}}},
	}

	status, out := rawDoJSON(t, http.MethodPost, gammaBase+"/modules/aim/mcp-proxies", body)
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("fixture MCP proxy: %d %s", status, technicalCode(out))
	}

	var created struct {
		ID string `json:"id"`
	}

	if json.Unmarshal(out, &created) != nil || created.ID == "" {
		t.Fatal("fixture MCP proxy: no id")
	}

	t.Cleanup(func() {
		if st, _ := rawGet(t, v2Base+"/apis/"+url.PathEscape(created.ID)); st == http.StatusNotFound {
			return
		}

		code, _ := rawDoJSON(t, http.MethodDelete, gammaBase+"/modules/aim/deployable/"+url.PathEscape(created.ID)+"?kind=MCP", nil)
		t.Logf("cleanup fixture proxy: %d", code)
	})

	return created.ID
}

// v1Base is the management v1 env base.
func v1Base() string {
	return strings.Replace(v2Base, "/management/v2/", "/management/", 1)
}

// appFixture creates a run-owned application and deletes (archives) it when
// the test ends.
func appFixture(t *testing.T, suffix string) string {
	t.Helper()

	body := map[string]any{"name": runPrefix() + suffix, "description": "gctl ai e2e fixture; deleted by the run that created it"}

	status, out := rawDoJSON(t, http.MethodPost, v1Base()+"/applications", body)
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("fixture application: %d %s", status, technicalCode(out))
	}

	var created struct {
		ID string `json:"id"`
	}

	if json.Unmarshal(out, &created) != nil || created.ID == "" {
		t.Fatal("fixture application: no id")
	}

	t.Cleanup(func() {
		code, _ := rawDoJSON(t, http.MethodDelete, v1Base()+"/applications/"+url.PathEscape(created.ID), nil)
		t.Logf("cleanup fixture application: %d", code)
	})

	return created.ID
}

// writeTemp writes a JSON document to a temp file.
func writeTemp(t *testing.T, name string, v any) string {
	t.Helper()

	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}

	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

func wp11Str(m map[string]any, k string) string {
	return asString(m[k])
}
