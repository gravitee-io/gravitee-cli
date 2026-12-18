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
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	kit "gravitee.io/gctl/internal/aileaf/aileaftest"
	"gravitee.io/gctl/internal/testutil"
)

func capsCmd(e *kit.Env) func() *cobra.Command {
	return func() *cobra.Command {
		for _, c := range NewCommands(e.F) {
			if c.Name() == "capabilities" {
				return c
			}
		}

		return nil
	}
}

func capsServer(t *testing.T, settings kit.Reply) *kit.Server {
	t.Helper()

	return kit.NewServer().
		On("GET", kit.Gamma+"/modules", kit.OK(string(recordedModules(t)))).
		On("GET", kit.AIM+"/_settings", settings).
		On("GET", kit.Gamma+"/observability/capabilities",
			kit.OK(`{"observability.logs.read":true,"observability.dashboards.write":false,"observability.label":"text"}`))
}

func TestCapabilitiesThroughTheRealService(t *testing.T) {
	e := kit.New(capsServer(t, kit.OK(`{"features":{},"licensedFeatures":["gamma-aim-hitl","gamma-aim"]}`)))
	e.F.Version = "0.0.0-test"

	if code := e.Run(t, capsCmd(e)()); code != 0 {
		t.Fatalf("exit = %d: %s", code, e.Err.String())
	}

	var out CapabilitiesOutput
	if err := json.Unmarshal(e.Out.Bytes(), &out); err != nil {
		t.Fatal(err)
	}

	// W1.6 in unit form: licensedFeatures is the server's list (sorted).
	if strings.Join(out.LicensedFeatures, ",") != "gamma-aim,gamma-aim-hitl" || !out.Verified {
		t.Fatalf("output = %+v", out)
	}

	// Only booleans are kept, without the "observability." prefix.
	if len(out.Observability) != 2 || !out.Observability["logs.read"] {
		t.Fatalf("observability = %v", out.Observability)
	}

	if out.Surfaces["gamma"] != "https://apim.example.com/gamma/organizations/DEFAULT/environments/DEFAULT" {
		t.Fatalf("surfaces = %v", out.Surfaces)
	}

	testutil.Golden(t, filepath.Join("testdata", "capabilities.golden.json"), e.Out.Bytes())
}

func TestCapabilitiesForbiddenSettingsIsANoteNotAFailure(t *testing.T) {
	e := kit.New(capsServer(t, kit.Status(403, `{"message":"forbidden"}`)))

	if code := e.Run(t, capsCmd(e)()); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	var out CapabilitiesOutput
	_ = json.Unmarshal(e.Out.Bytes(), &out)

	if len(out.LicensedFeatures) != 0 || len(out.Notes) != 1 || !strings.Contains(out.Notes[0], "FORBIDDEN") {
		t.Fatalf("output = %+v", out)
	}
}

func TestCapabilitiesGroupAvailability(t *testing.T) {
	srv := kit.NewServer().
		On("GET", kit.Gamma+"/modules", kit.OK(`[{"id":"apim","version":"4.14.3"},{"id":"aim","version":"6.0.0"}]`)).
		On("GET", kit.AIM+"/_settings", kit.OK(`{"licensedFeatures":[]}`)).
		On("GET", kit.Gamma+"/observability/capabilities", kit.OK(`{}`))
	e := kit.New(srv)

	if code := e.Run(t, capsCmd(e)()); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	var out CapabilitiesOutput
	_ = json.Unmarshal(e.Out.Bytes(), &out)

	avail := map[string]bool{}
	for _, g := range out.Groups {
		avail[g.Group] = g.Available
	}

	if !avail["mcp-proxy"] || avail["authz"] || avail["edge"] || !avail["credential"] || out.Verified {
		t.Fatalf("groups = %v verified = %v", avail, out.Verified)
	}
}

func TestCapabilitiesRefusesIDOutput(t *testing.T) {
	e := kit.New(kit.NewServer())
	e.F.OutputFormat = "id"

	if code := e.Run(t, capsCmd(e)()); code != 2 || len(e.Calls()) != 0 {
		t.Fatalf("exit %d calls %v", code, e.Calls())
	}
}

func TestCapabilitiesTable(t *testing.T) {
	e := kit.New(capsServer(t, kit.OK(`{"licensedFeatures":["gamma-aim"]}`)))
	e.F.OutputFormat = "table"
	e.F.Version = "0.0.0-test"

	if code := e.Run(t, capsCmd(e)()); code != 0 {
		t.Fatalf("exit = %d: %s", code, e.Err.String())
	}

	out := e.Out.String()
	for _, want := range []string{"CLI", "0.0.0-test", "LICENSED", "gamma-aim", "OBSERVE",
		"dashboards.write=false, logs.read=true", "VERIFIED"} {
		if !strings.Contains(out, want) {
			t.Errorf("table misses %q:\n%s", want, out)
		}
	}

	// Every group is available on the recorded modules: no empty UNAVAIL row.
	if strings.Contains(out, "UNAVAIL") {
		t.Errorf("table prints an UNAVAIL row with nothing unavailable:\n%s", out)
	}
}

// The JSON output keeps every group, available or not, whatever the table
// omits.
func TestCapabilitiesJSONKeepsEveryGroup(t *testing.T) {
	e := kit.New(capsServer(t, kit.OK(`{"licensedFeatures":["gamma-aim"]}`)))

	if code := e.Run(t, capsCmd(e)()); code != 0 {
		t.Fatalf("exit = %d: %s", code, e.Err.String())
	}

	var out CapabilitiesOutput
	if err := json.Unmarshal(e.Out.Bytes(), &out); err != nil {
		t.Fatal(err)
	}

	if len(out.Groups) == 0 {
		t.Fatalf("groups = %v", out.Groups)
	}

	for _, g := range out.Groups {
		if !g.Available {
			t.Errorf("group %s unavailable on the recorded modules", g.Group)
		}
	}
}

func TestCapabilitiesTableQuietPrintsNothing(t *testing.T) {
	e := kit.New(capsServer(t, kit.OK(`{"licensedFeatures":[]}`)))
	e.F.OutputFormat = "table"
	e.F.Quiet = true

	if code := e.Run(t, capsCmd(e)()); code != 0 || e.Out.Len() != 0 {
		t.Fatalf("exit = %d, out = %q", code, e.Out.String())
	}
}

func TestCapabilitiesTableListsNotesAndUnavailableGroups(t *testing.T) {
	srv := kit.NewServer().
		On("GET", kit.Gamma+"/modules", kit.OK(`[{"id":"apim","version":"4.14.3"}]`)).
		On("GET", kit.Gamma+"/observability/capabilities", kit.Status(500, `{"message":"boom"}`))
	e := kit.New(srv)
	e.F.OutputFormat = "table"

	if code := e.Run(t, capsCmd(e)()); code != 0 {
		t.Fatalf("exit = %d: %s", code, e.Err.String())
	}

	out := e.Out.String()
	for _, want := range []string{"NOTE", "licensedFeatures need the aim module", "observability capabilities could not be read",
		"UNAVAIL", "mcp-proxy"} {
		if !strings.Contains(out, want) {
			t.Errorf("table misses %q:\n%s", want, out)
		}
	}

	// Without aim, _settings is never read.
	if e.Count("GET", kit.AIM+"/_settings") != 0 {
		t.Errorf("calls = %v", e.Calls())
	}
}

func TestCapabilitiesMalformedBodiesBecomeNotes(t *testing.T) {
	srv := kit.NewServer().
		On("GET", kit.Gamma+"/modules", kit.OK(`[{"id":"apim","version":"4.14.3"},{"id":"aim","version":"6.0.0"}]`)).
		On("GET", kit.AIM+"/_settings", kit.OK(`[1,2]`)).
		On("GET", kit.Gamma+"/observability/capabilities", kit.OK(`[true]`))
	e := kit.New(srv)

	if code := e.Run(t, capsCmd(e)()); code != 0 {
		t.Fatalf("exit = %d: %s", code, e.Err.String())
	}

	var out CapabilitiesOutput
	if err := json.Unmarshal(e.Out.Bytes(), &out); err != nil {
		t.Fatal(err)
	}

	if len(out.Notes) != 2 || len(out.LicensedFeatures) != 0 || len(out.Observability) != 0 {
		t.Fatalf("output = %+v", out)
	}
}

func TestCapabilitiesModulesErrorFails(t *testing.T) {
	e := kit.New(kit.NewServer().On("GET", kit.Gamma+"/modules", kit.Status(403, `{"message":"forbidden"}`)))

	if code := e.Run(t, capsCmd(e)()); code != 4 {
		t.Fatalf("exit = %d, want 4 (forbidden): %s", code, e.Err.String())
	}
}

func TestCapabilitiesWithoutContextIsAuth(t *testing.T) {
	e := kit.New(kit.NewServer())
	e.F.Resolved = nil

	if code := e.Run(t, capsCmd(e)()); code != 3 || len(e.Calls()) != 0 {
		t.Fatalf("exit = %d calls = %v", code, e.Calls())
	}
}

func TestSurfacesStripUserinfoAndQuery(t *testing.T) {
	e := kit.New(kit.NewServer())
	e.F.Resolved.URL = "https://user:pw@apim.example.com/?x=1#frag"
	e.F.Resolved.Org = "my org"

	got := surfaces(e.F)
	if got["management"] != "https://apim.example.com/management/v2/organizations/my%20org/environments/DEFAULT" {
		t.Fatalf("surfaces = %v", got)
	}

	e.F.Resolved = nil
	if len(surfaces(e.F)) != 0 {
		t.Fatal("no context must give no surfaces")
	}
}
