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

package gamma

import (
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/config"
)

func testService(c client.GraviteeClient) *service {
	return &service{client: c, resolved: &config.ResolvedContext{Org: "DEFAULT", Env: "DEFAULT"}}
}

// TestPathBases pins every surface base (01 §2.1: modules live under /gamma,
// not /management).
func TestPathBases(t *testing.T) {
	s := testService(nil)

	tests := map[string]*client.PathBuilder{
		"/gamma/organizations/DEFAULT/environments/DEFAULT":                                    s.gamma(),
		"/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim":                        s.aim(),
		"/gamma/organizations/DEFAULT/environments/DEFAULT/modules/authz":                      s.authz(),
		"/gamma/organizations/DEFAULT/environments/DEFAULT/modules/edge":                       s.edge(),
		"/management/v2/organizations/DEFAULT/environments/DEFAULT":                            s.v2(),
		"/management/organizations/DEFAULT":                                                    s.v1org(),
		"/automation/organizations/DEFAULT/environments/DEFAULT":                               s.auto(),
		"/gamma/organizations/DEFAULT":                                                         s.orgGamma(),
		"/gamma/organizations/DEFAULT/environments/DEFAULT/modules/platform":                   s.module("platform"),
		"/gamma/organizations/DEFAULT/environments/DEFAULT/modules/esm":                        s.module("esm"),
		"/gamma/organizations/DEFAULT/environments/DEFAULT/modules/authz/entities/policy.a::b": s.authz().Lit("entities").ID("policy.a::b"),
	}

	for want, b := range tests {
		got, err := b.Build()
		if err != nil || got != want {
			t.Errorf("path = %q (%v), want %q", got, err, want)
		}
	}
}

func TestOrgAndEnvAreValidated(t *testing.T) {
	s := &service{resolved: &config.ResolvedContext{Org: "../x", Env: "DEFAULT"}}

	if _, err := s.aim().Build(); err == nil {
		t.Fatal("an org with a dot segment must not build a path")
	}
}
