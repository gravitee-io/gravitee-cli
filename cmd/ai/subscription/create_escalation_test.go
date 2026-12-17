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

package subscription_test

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/aiop/aioptest"
)

// WP11-SEC-R1-01: the server accepts at once a subscription made by an API
// owner or admin, also on a MANUAL plan, so `subscription create` on a plan
// that is not explicitly AUTO is dangerous: refused without a token, with a
// malformed or another leaf's token, and a write token minted while the plan
// was AUTO does not confirm it once the plan is MANUAL.
func TestCreateOnAPlanWithoutAutoValidationIsDangerous(t *testing.T) {
	create := func(plan string) []string { return subArgs("create", "--plan", plan, "--application", "app1") }

	for name, c := range map[string]struct {
		plan, want string
	}{
		"AUTO plan":           {"p1", "write"},
		"MANUAL plan":         {"p5", "dangerous"},
		"plan, no validation": {"p8", "dangerous"},
	} {
		srv := newStore("CLOSED").server()

		r := aioptest.Run(t, srv, append(create(c.plan), "--dry-run", "-o", "json")...)
		if r.Err != nil || aioptest.DecodeJSON(t, r)["tier"] != c.want || len(srv.Mutating()) != 0 {
			t.Errorf("%s: %v %s", name, r.Err, r.Stdout)
		}

		if skipped := strings.Contains(r.Stdout, "approval is skipped"); skipped != (c.want == "dangerous") {
			t.Errorf("%s: the plan note on the skipped approval: %s", name, r.Stdout)
		}
	}

	other := aioptest.Token(t, aioptest.Run(t, newStore("PAUSED").server(), subArgs("resume", "s1")...))

	for extra, code := range map[string]int{"": 2, "not-a-token": 6, other: 6} {
		args := create("p5")
		if extra != "" {
			args = append(args, "--confirm", extra)
		}

		srv := newStore("CLOSED").server()
		if r := aioptest.Run(t, srv, args...); r.Code != code || len(srv.Mutating()) != 0 {
			t.Errorf("token %q: exit %d (want %d), writes %v", extra, r.Code, code, srv.Mutating())
		}

		for _, call := range srv.Calls() {
			if !strings.HasPrefix(call, "GET ") {
				t.Errorf("token %q: a refused run sent %s", extra, call)
			}
		}
	}

	if r := confirmRun(t, newStore("CLOSED").server(), create("p5")...); r.Err != nil || aioptest.DecodeJSON(t, r)["planId"] != "p5" {
		t.Errorf("MANUAL plan, confirmed: %v %s", r.Err, r.Stdout)
	}

	// Escalation fixture: the token of the AUTO-plan write does not confirm
	// the same command once p1 validates manually.
	st := newStore("CLOSED")
	tok, _ := aioptest.DecodeJSON(t, aioptest.Run(t, st.server(), append(create("p1"), "--dry-run", "-o", "json")...))["confirmToken"].(string)

	st.p1Validation = "MANUAL"
	srv := st.server()

	if r := aioptest.Run(t, srv, append(create("p1"), "--confirm", tok)...); r.Code != 6 || len(srv.Mutating()) != 0 {
		t.Errorf("write token on the escalated create: exit %d, writes %v", r.Code, srv.Mutating())
	}

	// Lower-case auto is AUTO; an existing live subscription is "exists"
	// whatever the plan's validation (nothing is sent, no token).
	st = newStore("CLOSED")
	st.p1Validation = "auto"

	if r := aioptest.Run(t, st.server(), append(create("p1"), "--dry-run", "-o", "json")...); aioptest.DecodeJSON(t, r)["tier"] != "write" {
		t.Errorf("lower-case auto: %s", r.Stdout)
	}

	st = newStore("ACCEPTED")
	st.sub["planId"] = "p5"
	srv = st.server()

	if r := aioptest.Run(t, srv, append(create("p5"), "-o", "json")...); r.Err != nil || aioptest.DecodeJSON(t, r)["status"] != "exists" || len(srv.Mutating()) != 0 {
		t.Errorf("existing subscription on a MANUAL plan: %v %s", r.Err, r.Stdout)
	}
}
