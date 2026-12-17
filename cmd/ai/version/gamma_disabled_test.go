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

package version

import (
	"encoding/json"
	"strings"
	"testing"

	kit "gravitee.io/gctl/internal/aileaf/aileaftest"
)

// FB-02: the server answers but no Gamma module is loaded -> gammaDisabled,
// a note with the remediation, and the group reasons say why.
func TestCapabilitiesReportsGammaDisabled(t *testing.T) {
	srv := kit.NewServer().
		On("GET", kit.Gamma+"/modules", kit.OK(`[{"id":"platform","version":"4.14.3"},{"id":"portals","version":"4.14.3"}]`)).
		On("GET", kit.Gamma+"/observability/capabilities", kit.OK(`{}`))
	e := kit.New(srv)

	if code := e.Run(t, capsCmd(e)()); code != 0 {
		t.Fatalf("exit = %d: %s", code, e.Err.String())
	}

	var out CapabilitiesOutput
	if err := json.Unmarshal(e.Out.Bytes(), &out); err != nil {
		t.Fatal(err)
	}

	if !out.GammaDisabled || !strings.Contains(strings.Join(out.Notes, "\n"), "gravitee_gamma_enabled=true") {
		t.Fatalf("output = %+v", out)
	}

	for _, g := range out.Groups {
		if g.Group == "authz" && !strings.Contains(g.Reason, "Gamma is disabled") {
			t.Fatalf("authz reason = %q", g.Reason)
		}
	}

	// the table prints the note
	e2 := kit.New(srv)
	e2.F.OutputFormat = "table"

	if code := e2.Run(t, capsCmd(e2)()); code != 0 || !strings.Contains(e2.Out.String(), "installed but disabled") {
		t.Fatalf("table: %d %s", code, e2.Out.String())
	}
}

// A Gamma API that does not answer (404) exits 5 with a hint naming the
// switch.
func TestCapabilitiesGammaNotFoundHint(t *testing.T) {
	e := kit.New(kit.NewServer().On("GET", kit.Gamma+"/modules", kit.Status(404, `{}`)))

	if code := e.Run(t, capsCmd(e)()); code != 5 || !strings.Contains(e.Err.String(), "gravitee_gamma_enabled=true") {
		t.Fatalf("exit = %d: %s", code, e.Err.String())
	}
}
