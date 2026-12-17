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

package mcpproxy

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

const subsR = "/management/v2/environments/DEFAULT/apis/p1/subscriptions"

// Enabling FGA on a studio that has a JWT plan AND an API key
// plan counts the API key subscriptions it locks out.
func TestFgaEnableCountsTheSubscriptionsItLocksOut(t *testing.T) {
	plans := `{"data":[{"id":"pj","status":"PUBLISHED","security":{"type":"JWT"}},` +
		`{"id":"pk","status":"PUBLISHED","security":{"type":"API_KEY"}},{"id":"pc","status":"CLOSED","security":{"type":"API_KEY"}},` +
		`{"id":"pl","status":"PUBLISHED","security":{"type":"KEY_LESS"}}]}`

	for name, tc := range map[string]struct {
		subs func(*mcpclitest.Server) *mcpclitest.Server
		note string
		warn bool
	}{
		"three subscribers": {func(s *mcpclitest.Server) *mcpclitest.Server {
			return s.On("GET", subsR, `{"data":[],"pagination":{"page":1,"perPage":1,"pageCount":3,"totalCount":3,"pageItemsCount":1}}`)
		}, "3 live subscription(s) on the plan(s) of this studio that carry no user", true},
		"none": {func(s *mcpclitest.Server) *mcpclitest.Server {
			return s.On("GET", subsR, `{"data":[],"pagination":{"totalCount":0}}`)
		}, "2 plan(s) without a user (API key, keyless or mTLS) have no live subscription", false},
		"count unreadable": {func(s *mcpclitest.Server) *mcpclitest.Server {
			return s.Fail("GET", subsR, 403, `{}`)
		}, "could not be counted", true},
	} {
		t.Run(name, func(t *testing.T) {
			s := tc.subs(fgaServer("STUDIO", false).On("GET", v2P+"/apis/p1/plans", plans))

			plan := mcpclitest.Plan(t, s, NewMCPProxyCmd, "fga", "enable", "p1")
			if !strings.Contains(notesOf(plan), tc.note) || strings.Contains(notesOf(plan), "empty subject") {
				t.Fatalf("notes:\n%s", notesOf(plan))
			}

			e := s.Factory("json")
			if err := e.Run(NewMCPProxyCmd, "fga", "enable", "p1", "--dry-run"); err != nil {
				t.Fatal(err)
			}

			if got := strings.Contains(e.Err.String(), "Warning: "); got != tc.warn {
				t.Fatalf("warned %t: %q", got, e.Err.String())
			}
		})
	}

	s := fgaServer("STUDIO", false).On("GET", v2P+"/apis/p1/plans", plans).On("GET", subsR, `{"data":[],"pagination":{"totalCount":1}}`)
	if err := s.Factory("json").Run(NewMCPProxyCmd, "fga", "enable", "p1", "--dry-run"); err != nil {
		t.Fatal(err)
	}

	found := false

	for _, c := range s.Calls() {
		if strings.HasPrefix(c, "GET "+subsR) {
			found = true

			if !strings.Contains(c, "planIds=pk%2Cpl") || !strings.Contains(c, "statuses=ACCEPTED%2CPAUSED%2CPENDING") {
				t.Fatalf("subscription query %s", c)
			}
		}
	}

	if !found {
		t.Fatalf("no subscription count in %v", s.Calls())
	}
}
