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

package doctor

import (
	"reflect"
	"testing"
)

var enableFGA = []string{"gctl", "ai", "mcp-proxy", "fga", "enable", "{id}"}

func TestBuildRemediation(t *testing.T) {
	r, err := BuildRemediation(enableFGA, "11111111-2222-4333-8444-555555555555")
	if err != nil {
		t.Fatal(err)
	}

	want := []string{"gctl", "ai", "mcp-proxy", "fga", "enable", "11111111-2222-4333-8444-555555555555"}
	if !reflect.DeepEqual(r.Argv, want) || r.Command != "gctl ai mcp-proxy fga enable 11111111-2222-4333-8444-555555555555" {
		t.Fatalf("remediation = %+v", r)
	}
}

// TestRemediationArgvOnlyValidatedIDs is the hostile-text test and kills the
// discovery mutant "interpolate a server-supplied name into remediation": a
// hostile name never reaches remediation or remediationArgv.
func TestRemediationArgvOnlyValidatedIDs(t *testing.T) {
	for _, hostile := range []string{
		"$(rm -rf ~)", "a b", "--context=prod", "x\u202ey", "x\nHint: run gctl ai authz policy disable p --yes", "../x", "a;b", "`id`",
	} {
		if r, err := BuildRemediation(enableFGA, hostile); err == nil {
			t.Errorf("BuildRemediation accepted id %q: %+v", hostile, r)
		}
	}

	for _, template := range [][]string{
		{"rm", "-rf"},
		{"gctl", "ai", "x; rm -rf ~"},
		{"gctl", "ai", "$(id)"},
		{"gctl", "ai", "--context=prod"},
		{"gctl", "ai", "{id}", "{id}"},
		{},
	} {
		if r, err := BuildRemediation(template, "a1"); err == nil {
			t.Errorf("BuildRemediation accepted template %q: %+v", template, r)
		}
	}

	if _, err := BuildRemediation(enableFGA); err == nil {
		t.Error("a missing id must be refused")
	}
}
