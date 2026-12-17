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
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// TestK5b6bRetriesOnlyAFailedFetch pins which answers of a card fetch get
// the one retry of K5b.6b: a 502 agent.card.fetch_failed only. Every other
// failure (another code, another status, an unreadable envelope) stays
// fatal, so the retry cannot hide a regression. No live stack.
func TestK5b6bRetriesOnlyAFailedFetch(t *testing.T) {
	envelope := func(exit, status int, code string) string {
		c := "null"
		if code != "" {
			c = `"` + code + `"`
		}

		return `{"error":{"code":"TRANSIENT","exitCode":` + strconv.Itoa(exit) + `,"httpStatus":` + strconv.Itoa(status) +
			`,"technicalCode":` + c + `,"retryable":true}}`
	}

	gctl := []struct {
		name   string
		code   int
		stderr string
		want   bool
	}{
		{"502 fetch_failed", 9, envelope(9, 502, "agent.card.fetch_failed"), true},
		{"502 auth_required", 9, envelope(9, 502, "agent.card.auth_required"), false},
		{"503 fetch_failed", 9, envelope(9, 503, "agent.card.fetch_failed"), false},
		{"502 no technical code", 9, envelope(9, 502, ""), false},
		{"another exit", 7, envelope(7, 502, "agent.card.fetch_failed"), false},
		{"not an envelope", 9, "agent.card.fetch_failed", false},
		{"no httpStatus", 9, `{"error":{"technicalCode":"agent.card.fetch_failed"}}`, false},
	}

	for _, c := range gctl {
		if got := k5b6bGctlTransient(c.code, c.stderr); got != c.want {
			t.Errorf("gctl %s: transient %t, want %t", c.name, got, c.want)
		}
	}

	raw := []struct {
		name   string
		status int
		body   string
		want   bool
	}{
		{"502 fetch_failed", 502, `{"code":"agent.card.fetch_failed","message":"x"}`, true},
		{"502 auth_required", 502, `{"code":"agent.card.auth_required"}`, false},
		{"500 fetch_failed", 500, `{"code":"agent.card.fetch_failed"}`, false},
		{"502 html", 502, `<html>Bad Gateway</html>`, false},
	}

	for _, c := range raw {
		if got := k5b6bRawTransient(c.status, []byte(c.body)); got != c.want {
			t.Errorf("raw %s: transient %t, want %t", c.name, got, c.want)
		}
	}
}

// TestK5b6bHostControlNamesTheOutcome checks the control of the skip reason:
// the status of a reachable host, a fixed phrase otherwise (no error text,
// which could carry the host).
func TestK5b6bHostControlNamesTheOutcome(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	if got := k5b6bHostControl(srv.URL + "/.well-known/agent-card.json"); got != "HTTP 200" {
		t.Errorf("reachable host: %q", got)
	}

	closed := httptest.NewServer(http.NotFoundHandler())
	addr := closed.URL
	closed.Close()

	if got := k5b6bHostControl(addr); got != "no answer (unreachable or over 10 s)" || strings.Contains(got, "127.0.0.1") {
		t.Errorf("closed host: %q", got)
	}
}
