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

package apitool

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

const (
	aimP     = mcpclitest.AIM
	v2P      = mcpclitest.V2
	settings = "/management/organizations/DEFAULT/environments/DEFAULT/settings"
)

// generateServer answers a generate of API a1 (context path /orders/) in an
// environment whose portal entrypoint is entrypoint.
func generateServer(entrypoint string) *mcpclitest.Server {
	return mcpclitest.New().On("POST", aimP+"/catalog/api-tools/_generateCapabilities",
		`{"data":[{"apiId":"a1","tools":[{"toolDefinition":{"name":"getThing"}}],"errors":[]}]}`).
		On("GET", settings, `{"portal":{"entrypoint":"`+entrypoint+`"}}`).
		On("GET", v2P+"/apis/a1", `{"id":"a1","listeners":[{"type":"HTTP","paths":[{"path":"/orders/"}]}]}`)
}

func TestSourcesListAndPaging(t *testing.T) {
	s := mcpclitest.New().On("GET", aimP+"/catalog/api-tools/sources",
		`{"data":[{"id":"a1","name":"identity","apiVersion":"1","planSecurityTypes":["KEY_LESS","API_KEY"]}],"pagination":{"page":1,"perPage":10,"totalCount":1}}`)

	e := s.Factory("table")
	if err := e.Run(NewAPIToolCmd, "sources"); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(e.Out.String(), "KEY_LESS,API_KEY") || s.Calls()[0] != "GET "+aimP+"/catalog/api-tools/sources?page=1&perPage=10" {
		t.Fatalf("out %q calls %v", e.Out.String(), s.Calls())
	}

	if code := mcpclitest.Code(s.Factory("json").Run(NewAPIToolCmd, "sources", "--per-page", "0")); code != 2 {
		t.Fatalf("--per-page 0 exit = %d", code)
	}
}

func TestGenerateIsAWriteTierPostThatPrintsTheResult(t *testing.T) {
	s := generateServer("https://gw.example.com/")
	e := s.Factory("json")

	if err := e.Run(NewAPIToolCmd, "generate", "--api", "a1", "--api", "a2"); err != nil {
		t.Fatal(err)
	}

	if ids, _ := s.Body(t, "POST", aimP+"/catalog/api-tools/_generateCapabilities")["apiIds"].([]any); len(ids) != 2 {
		t.Fatalf("body apiIds = %v", ids)
	}

	if !strings.Contains(e.Out.String(), "getThing") {
		t.Fatalf("out = %s", e.Out.String())
	}

	plan := mcpclitest.Plan(t, s, NewAPIToolCmd, "generate", "--api", "a1")
	if plan.Tier != "write" || len(plan.Items) != 1 {
		t.Fatalf("plan = %+v", plan)
	}

	if code := mcpclitest.Code(s.Factory("json").Run(NewAPIToolCmd, "generate")); code != 2 {
		t.Fatalf("no --api exit = %d", code)
	}
}

// R2-C10: every result shows the target a studio calls; the placeholder
// entrypoint is warned about in the plan and on stderr, and --gateway-url
// replaces it (checked before any call).
func TestGenerateTargetsAndThePlaceholderEntrypoint(t *testing.T) {
	cases := map[string]struct {
		entrypoint, flag, target string
		warn                     bool
	}{
		"placeholder":  {"https://api.company.com", "", "https://api.company.com/orders", true},
		"real gateway": {"https://gw.example.com/", "", "https://gw.example.com/orders", false},
		"flag wins":    {"https://api.company.com", "http://localhost:8082/", "http://localhost:8082/orders", false},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := generateServer(tc.entrypoint)
			args := []string{"generate", "--api", "a1"}

			if tc.flag != "" {
				args = append(args, "--gateway-url", tc.flag)
			}

			e := s.Factory("json")
			if err := e.Run(NewAPIToolCmd, args...); err != nil {
				t.Fatal(err)
			}

			if !strings.Contains(e.Out.String(), `"target": "`+tc.target+`"`) {
				t.Fatalf("out = %s", e.Out.String())
			}

			if got := strings.Contains(e.Err.String(), "placeholder api.company.com"); got != tc.warn {
				t.Fatalf("warning %t, stderr %q", got, e.Err.String())
			}

			plan := mcpclitest.Plan(t, s, NewAPIToolCmd, args...)
			if got := strings.Contains(strings.Join(plan.Notes, "\n"), "placeholder"); got != tc.warn {
				t.Fatalf("plan notes %v", plan.Notes)
			}
		})
	}

	// SEC-WP3R2-03: the target drops user info, query and fragment.
	cred := generateServer("https://u:canarypw@gw.example.com")
	ce := cred.Factory("json")

	if err := ce.Run(NewAPIToolCmd, "generate", "--api", "a1"); err != nil || strings.Contains(ce.Out.String()+ce.Err.String(), "canary") ||
		!strings.Contains(ce.Out.String(), `"target": "https://gw.example.com/orders"`) {
		t.Fatalf("credential in the entrypoint: err %v, out %s", err, ce.Out.String())
	}

	s := generateServer("https://api.company.com")
	for _, bad := range []string{"ftp://gw.example.com", "http://user:pw@gw.example.com", "http://gw.example.com/?a=1", "gw.example.com"} {
		if code := mcpclitest.Code(s.Factory("json").Run(NewAPIToolCmd, "generate", "--api", "a1", "--gateway-url", bad)); code != 2 {
			t.Fatalf("--gateway-url %s exit = %d", bad, code)
		}
	}

	if len(s.Calls()) != 0 {
		t.Fatalf("a refused --gateway-url sent %v", s.Calls())
	}
}
