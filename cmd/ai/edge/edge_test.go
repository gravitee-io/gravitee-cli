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

package edge

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	kit "gravitee.io/gctl/internal/aileaf/aileaftest"
)

const (
	cfgPath   = kit.Edge + "/configuration"
	valPath   = kit.Edge + "/configuration/validation"
	draftPath = kit.Edge + "/configuration/_validate"
	authPath  = kit.Edge + "/daemon-authentication"
)

const currentCfg = `{"gatewayUrl":"https://gw.example.com","reactorUrl":"https://r.example.com",` +
	`"proxy":{"apps":[{"name":"a","routes":[{"path":"/v1/messages","apiId":"api1","planId":"p1"}]}],"dnsDomains":[],"routes":[]},` +
	`"shadowAi":{"domains":[{"name":"x.example.com"}],"reportInterval":"PT1M"}}`

const changedCfg = `{"gatewayUrl":"https://gw.example.com","reactorUrl":"https://r.example.com",` +
	`"proxy":{"apps":[{"name":"a","routes":[{"path":"/v2","apiId":"api1","planId":"p1"}]}],"dnsDomains":[],"routes":[]},` +
	`"shadowAi":{"domains":[{"name":"x.example.com"}],"reportInterval":"PT1M"}}`

const passingValidation = `{"apps":[{"name":"a","routes":[{"path":"/v1/messages","apiId":"api1","status":"MET",` +
	`"outcomes":[{"id":"c1","severity":"FAIL","status":"MET"},{"id":"c2","severity":"FAIL","status":"NOT_APPLICABLE"},` +
	`{"id":"c3","severity":"WARNING","status":"NOT_MET"}]}]}]}`

const failingValidation = `{"apps":[{"name":"a","routes":[{"path":"/v1/messages","outcomes":[{"id":"c1","severity":"FAIL","status":"NOT_MET"}]}]}]}`

func newEnv(srv *kit.Server) (*kit.Env, func() *cobra.Command) {
	e := kit.New(srv)

	return e, func() *cobra.Command { return NewEdgeCmd(e.F) }
}

func writeFile(t *testing.T, content string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "in.json")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

func keys(m map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}

	return out
}

func TestConfigGetRoute(t *testing.T) {
	e, root := newEnv(kit.NewServer().On("GET", cfgPath, kit.OK(currentCfg)))

	if code := e.Run(t, root(), "config", "get"); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	if got := strings.Join(e.Calls(), ","); got != "GET "+cfgPath {
		t.Fatalf("calls = %s", got)
	}

	if e.JSON(t)["gatewayUrl"] != "https://gw.example.com" {
		t.Fatalf("output = %s", e.Out.String())
	}
}

// F9: FAIL+NOT_APPLICABLE and WARNING+NOT_MET are not failures.
func TestConfigValidateNotApplicableIsNotAFailure(t *testing.T) {
	e, root := newEnv(kit.NewServer().On("GET", valPath, kit.OK(passingValidation)))

	if code := e.Run(t, root(), "config", "validate"); code != 0 {
		t.Fatalf("exit = %d, want 0", code)
	}
}

func TestConfigValidateFailNotMetExits10(t *testing.T) {
	e, root := newEnv(kit.NewServer().On("GET", valPath, kit.OK(failingValidation)))

	if code := e.Run(t, root(), "config", "validate"); code != 10 {
		t.Fatalf("exit = %d, want 10", code)
	}

	if e.JSON(t)["apps"] == nil {
		t.Fatal("the validation document was not printed before exit 10")
	}
}

func TestConfigValidateDraftSendsTheProxySection(t *testing.T) {
	srv := kit.NewServer().On("POST", draftPath, kit.OK(passingValidation))
	e, root := newEnv(srv)

	if code := e.Run(t, root(), "config", "validate", "-f", writeFile(t, currentCfg)); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	bodies := srv.Bodies("POST", draftPath)
	if len(bodies) != 1 {
		t.Fatalf("bodies = %v", bodies)
	}

	m, _ := bodies[0].(map[string]any)
	if _, ok := m["apps"]; !ok || m["gatewayUrl"] != nil {
		t.Fatalf("the draft body must be the proxy section, got keys %v", keys(m))
	}
}

func TestConfigValidateTable(t *testing.T) {
	e, root := newEnv(kit.NewServer().On("GET", valPath, kit.OK(passingValidation)))
	e.F.OutputFormat = "table"

	if code := e.Run(t, root(), "config", "validate"); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	if !strings.Contains(e.Out.String(), "NOT_APPLICABLE") || !strings.HasPrefix(e.Out.String(), "APP") {
		t.Fatalf("table = %q", e.Out.String())
	}
}

func applyServer(after string) *kit.Server {
	return kit.NewServer().
		On("GET", cfgPath, kit.OK(currentCfg), kit.OK(after)).
		On("POST", draftPath, kit.OK(passingValidation)).
		On("PUT", cfgPath, kit.OK(after)).
		On("GET", valPath, kit.OK(passingValidation))
}

// W1b.2 in unit form: the GET body applied back is a no-op with no PUT.
func TestApplyUnchangedIsANoOpWithoutPUT(t *testing.T) {
	e, root := newEnv(applyServer(currentCfg))
	file := writeFile(t, currentCfg)

	if code := e.Run(t, root(), "config", "apply", "-f", file, "--dry-run"); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	plan := e.JSON(t)
	if items, _ := plan["items"].([]any); len(items) != 0 {
		t.Fatalf("a no-op plan has items: %v", items)
	}

	if e.Count("PUT", cfgPath) != 0 || e.Count("POST", draftPath) != 1 {
		t.Fatalf("calls = %v", e.Calls())
	}

	e2, root2 := newEnv(applyServer(currentCfg))
	if code := e2.Run(t, root2(), "config", "apply", "-f", file); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	if e2.JSON(t)["status"] != "unchanged" || e2.Count("PUT", cfgPath) != 0 {
		t.Fatalf("status/calls = %s %v", e2.Out.String(), e2.Calls())
	}
}

// W1b.8: without a confirmation, a dangerous apply makes zero PUTs and exits 2.
func TestApplyWithoutConfirmMakesNoPUT(t *testing.T) {
	e, root := newEnv(applyServer(changedCfg))

	if code := e.Run(t, root(), "config", "apply", "-f", writeFile(t, changedCfg)); code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}

	if e.Count("PUT", cfgPath) != 0 {
		t.Fatalf("a PUT was sent without confirmation: %v", e.Calls())
	}

	env := e.ErrorEnvelope(t)
	if d, _ := env["details"].(map[string]any); d["reason"] != "confirmation-required" {
		t.Fatalf("envelope = %v", env)
	}
}

// W1b.8: a valid token runs exactly the planned calls, then reads back.
func TestApplyWithConfirmRunsExactlyThePlan(t *testing.T) {
	e, root := newEnv(applyServer(changedCfg))
	file := writeFile(t, changedCfg)
	tok := e.ConfirmToken(t, root, "config", "apply", "-f", file)

	e2, root2 := newEnv(applyServer(changedCfg))
	if code := e2.Run(t, root2(), "config", "apply", "-f", file, "--confirm", tok); code != 0 {
		t.Fatalf("exit = %d: %s", code, e2.Err.String())
	}

	want := []string{"GET " + cfgPath, "POST " + draftPath, "PUT " + cfgPath, "GET " + cfgPath, "GET " + valPath}
	if got := e2.Calls(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("calls = %v, want %v", got, want)
	}

	if out := e2.JSON(t); out["status"] != "applied" {
		t.Fatalf("output = %v", out)
	}
}

func TestApplyReadBackMismatchExits6(t *testing.T) {
	e, root := newEnv(applyServer(currentCfg))
	file := writeFile(t, changedCfg)
	tok := e.ConfirmToken(t, root, "config", "apply", "-f", file)

	// The server "ignores" the PUT: the read-back still shows the old route.
	e2, root2 := newEnv(applyServer(currentCfg))
	if code := e2.Run(t, root2(), "config", "apply", "-f", file, "--confirm", tok); code != 6 {
		t.Fatalf("exit = %d, want 6", code)
	}
}

// Mutant guard: a change to gatewayUrl is refused with exit 2 and no PUT.
func TestApplyRefusesAChangedGatewayURL(t *testing.T) {
	e, root := newEnv(applyServer(currentCfg))
	moved := strings.Replace(currentCfg, "https://gw.example.com", "https://other.example.com", 1)

	if code := e.Run(t, root(), "config", "apply", "-f", writeFile(t, moved), "--dry-run"); code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}

	if len(e.Mutating()) != 0 {
		t.Fatalf("calls after the refusal: %v", e.Calls())
	}
}

func TestApplyRefusesAChangedReactorURLInTheURLsSection(t *testing.T) {
	e, root := newEnv(applyServer(currentCfg))

	if code := e.Run(t, root(), "config", "apply", "--section", "urls", "-f",
		writeFile(t, `{"reactorUrl":"https://moved.example.com"}`), "--dry-run"); code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}

	if len(e.Mutating()) != 0 {
		t.Fatalf("calls = %v", e.Calls())
	}
}

func TestApplyKeepsLockedURLsWhenTheFileOmitsThem(t *testing.T) {
	e, root := newEnv(applyServer(currentCfg))
	file := writeFile(t, `{"proxy":{"apps":[{"name":"a","routes":[{"path":"/v1/messages","apiId":"api1","planId":"p1"}]}],`+
		`"dnsDomains":[],"routes":[]},"shadowAi":{"domains":[{"name":"x.example.com"}],"reportInterval":"PT1M"}}`)

	if code := e.Run(t, root(), "config", "apply", "-f", file, "--dry-run"); code != 0 {
		t.Fatalf("exit = %d: %s", code, e.Err.String())
	}

	if items, _ := e.JSON(t)["items"].([]any); len(items) != 0 {
		t.Fatalf("omitting the locked URLs must not plan a change: %v", items)
	}
}

// Mutant guard: apply never skips the _validate pre-flight.
func TestApplyFailingDraftExits10WithoutPUT(t *testing.T) {
	srv := kit.NewServer().On("GET", cfgPath, kit.OK(currentCfg)).On("POST", draftPath, kit.OK(failingValidation))
	e, root := newEnv(srv)

	if code := e.Run(t, root(), "config", "apply", "-f", writeFile(t, changedCfg), "--dry-run"); code != 10 {
		t.Fatalf("exit = %d, want 10", code)
	}

	if e.Count("POST", draftPath) != 1 || e.Count("PUT", cfgPath) != 0 {
		t.Fatalf("calls = %v", e.Calls())
	}
}

func TestApplyRefusesMaskedValues(t *testing.T) {
	e, root := newEnv(applyServer(currentCfg))

	if code := e.Run(t, root(), "config", "apply", "-f", writeFile(t, `{"proxy":{"apps":[],"token":"********"}}`)); code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}

	if len(e.Calls()) != 0 {
		t.Fatalf("calls = %v", e.Calls())
	}
}

func shadowServer() *kit.Server {
	return kit.NewServer().
		On("GET", cfgPath, kit.OK(currentCfg), kit.OK(strings.Replace(currentCfg, "PT1M", "PT5M", 1))).
		On("PUT", cfgPath+"/shadow-ai", kit.OK("{}")).
		On("GET", valPath, kit.OK(passingValidation))
}

func TestApplySectionShadowAIPutsTheSectionOnly(t *testing.T) {
	e, root := newEnv(shadowServer())
	file := writeFile(t, `{"domains":[{"name":"x.example.com"}],"reportInterval":"PT5M"}`)
	tok := e.ConfirmToken(t, root, "config", "apply", "-f", file, "--section", "shadow-ai")

	srv := shadowServer()
	e2, root2 := newEnv(srv)

	if code := e2.Run(t, root2(), "config", "apply", "-f", file, "--section", "shadow-ai", "--confirm", tok); code != 0 {
		t.Fatalf("exit = %d: %s", code, e2.Err.String())
	}

	if e2.Count("PUT", cfgPath+"/shadow-ai") != 1 || e2.Count("PUT", cfgPath) != 0 || e2.Count("POST", draftPath) != 0 {
		t.Fatalf("calls = %v", e2.Calls())
	}

	body, _ := srv.Bodies("PUT", cfgPath+"/shadow-ai")[0].(map[string]any)
	if body["reportInterval"] != "PT5M" {
		t.Fatalf("section body = %v", body)
	}
}

func TestApplyBadSectionIsUsage(t *testing.T) {
	e, root := newEnv(kit.NewServer())

	if code := e.Run(t, root(), "config", "apply", "-f", writeFile(t, "{}"), "--section", "bogus"); code != 2 {
		t.Fatalf("exit = %d", code)
	}

	if len(e.Calls()) != 0 {
		t.Fatalf("calls = %v", e.Calls())
	}
}

func TestApplyTokenForAnotherFileIsRefused(t *testing.T) {
	e, root := newEnv(applyServer(changedCfg))
	tok := e.ConfirmToken(t, root, "config", "apply", "-f", writeFile(t, changedCfg))

	other := strings.Replace(changedCfg, "/v2", "/v3", 1)
	e2, root2 := newEnv(applyServer(other))

	if code := e2.Run(t, root2(), "config", "apply", "-f", writeFile(t, other), "--confirm", tok); code != 6 {
		t.Fatalf("exit = %d, want 6 (token for another body)", code)
	}

	if e2.Count("PUT", cfgPath) != 0 {
		t.Fatalf("PUT sent with a mismatched token: %v", e2.Calls())
	}
}

func TestApplyYesWithoutATerminalIsRefused(t *testing.T) {
	e, root := newEnv(applyServer(changedCfg))

	if code := e.Run(t, root(), "config", "apply", "-f", writeFile(t, changedCfg), "--yes"); code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}

	if e.Count("PUT", cfgPath) != 0 {
		t.Fatalf("calls = %v", e.Calls())
	}
}

// SR-WP1-02: 'edge config get' masks in place, so a get → edit → apply round
// trip carries partly masked strings (userinfo, "Bearer ********",
// "?token=********"). Each one, at any depth, and a masked map key, is
// refused before anything is sent.
func TestApplyRefusesPartlyMaskedValues(t *testing.T) {
	for _, doc := range []string{
		`{"proxy":{"apps":[{"name":"a","routes":[{"path":"/v1","url":"https://********@up.example.com"}]}]}}`,
		`{"proxy":{"apps":[{"name":"a","headers":{"Authorization":"Bearer ********"}}]}}`,
		`{"proxy":{"apps":[{"name":"a","url":"https://up.example.com/x?token=********"}]}}`,
		`{"proxy":{"apps":[{"name":"a","headers":{"x-********":"v"}}]}}`,
	} {
		e, root := newEnv(applyServer(currentCfg))

		if code := e.Run(t, root(), "config", "apply", "-f", writeFile(t, doc)); code != 2 || len(e.Calls()) != 0 {
			t.Fatalf("%s: exit %d calls %v", doc, code, e.Calls())
		}

		if !strings.Contains(e.Err.String(), "proxy.apps[0].") {
			t.Fatalf("%s: the refusal does not name the field: %s", doc, e.Err.String())
		}
	}
}

// SR-WP1-02: a locked URL the file omits is filled in from the (redacted)
// current configuration; if it reads back masked, the merged body is refused
// before the draft validation or any PUT.
func TestApplyRefusesAMaskedValueMergedFromTheCurrentConfiguration(t *testing.T) {
	cur := strings.Replace(currentCfg, "https://gw.example.com", "https://svc:synthetic-pw-0123456789@gw.example.com", 1)
	srv := kit.NewServer().
		On("GET", cfgPath, kit.OK(cur)).
		On("POST", draftPath, kit.OK(passingValidation)).
		On("PUT", cfgPath, kit.OK(cur))
	e, root := newEnv(srv)

	doc := `{"proxy":{"apps":[{"name":"a","routes":[{"path":"/v2","apiId":"api1","planId":"p1"}]}],"dnsDomains":[],"routes":[]}}`
	if code := e.Run(t, root(), "config", "apply", "-f", writeFile(t, doc)); code != 2 ||
		e.Count("POST", draftPath) != 0 || e.Count("PUT", cfgPath) != 0 {
		t.Fatalf("exit %d calls %v", code, e.Calls())
	}

	if !strings.Contains(e.Err.String(), "gatewayUrl") {
		t.Fatalf("the refusal does not name the field: %s", e.Err.String())
	}
}

// firstServer is a fresh environment: no edge configuration yet (GET 404,
// as the edge 3.0.1 module answers "No edge configuration for environment"),
// then the saved document on the read-back.
func firstServer() *kit.Server {
	return kit.NewServer().
		On("GET", cfgPath, kit.Status(404, `{"message":"No edge configuration for environment \"DEFAULT\"."}`), kit.OK(currentCfg)).
		On("POST", draftPath, kit.OK(passingValidation)).
		On("PUT", cfgPath, kit.OK(currentCfg)).
		On("GET", valPath, kit.OK(passingValidation))
}

// Drift check 4.14.3 (scratch stack): on a fresh environment the first
// whole-document apply plans one PUT and runs it after a valid token.
func TestApplyCreatesTheFirstConfiguration(t *testing.T) {
	e, root := newEnv(firstServer())
	file := writeFile(t, currentCfg)

	if code := e.Run(t, root(), "config", "apply", "-f", file, "--dry-run"); code != 0 {
		t.Fatalf("dry run exit = %d: %s", code, e.Err.String())
	}

	if items, _ := e.JSON(t)["items"].([]any); len(items) != 3 || !strings.Contains(e.Out.String(), "first save") {
		t.Fatalf("plan = %s", e.Out.String())
	}

	if e.Count("PUT", cfgPath) != 0 || e.Count("POST", draftPath) != 1 {
		t.Fatalf("the dry run sent %v (only the nonpersist _validate is allowed)", e.Calls())
	}

	et, rootT := newEnv(firstServer())
	tok := et.ConfirmToken(t, rootT, "config", "apply", "-f", file)

	e2, root2 := newEnv(firstServer())
	if code := e2.Run(t, root2(), "config", "apply", "-f", file, "--confirm", tok); code != 0 {
		t.Fatalf("exit = %d: %s", code, e2.Err.String())
	}

	if e2.Count("PUT", cfgPath) != 1 || e2.JSON(t)["status"] != "applied" {
		t.Fatalf("calls = %v output %s", e2.Calls(), e2.Out.String())
	}
}

// A section has nothing to merge into on a fresh environment: exit 5 with a
// hint, nothing sent.
func TestApplySectionWithoutAConfigurationExits5(t *testing.T) {
	e, root := newEnv(firstServer())

	code := e.Run(t, root(), "config", "apply", "--section", "shadow-ai", "-f",
		writeFile(t, `{"domains":[],"reportInterval":"PT1M"}`), "--dry-run")
	if code != 5 || len(e.Mutating()) != 0 {
		t.Fatalf("exit = %d, calls %v", code, e.Calls())
	}

	if env := e.ErrorEnvelope(t); !strings.Contains(fmt.Sprint(env["hint"]), "apply the whole configuration first") {
		t.Fatalf("envelope = %v", env)
	}
}
