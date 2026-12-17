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

package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/testutil"
)

const (
	searchP   = "POST " + v2 + "/apis/_search?page=1&perPage=100"
	verifyP   = "POST " + v2 + "/apis/_verify/paths"
	createP   = "POST " + v2 + "/apis"
	importP   = "POST " + v2 + "/apis/_import/definition"
	pluginErr = `{"httpStatus":404,"message":"Plugin [no-such] cannot be found.","technicalCode":"plugin.notFound","parameters":{"plugin":"no-such"}}`
)

// writes are the calls that change something (search and path checks
// persist nothing).
func writes(r *routeFake) []string {
	var out []string

	for _, c := range r.mutating() {
		if !strings.Contains(c, "/_search") && !strings.HasSuffix(c, "/_verify/paths") {
			out = append(out, c)
		}
	}

	return out
}

func flagCreateArgs(extra ...string) []string {
	return append([]string{"--name", "weather", "--context-path", "/weather", "--target", "https://api.example.com/v1"}, extra...)
}

func TestCreateFromFlagsBuildsAV4ProxyAndChecksThePath(t *testing.T) {
	tc, r := newTC(t, map[string][]reply{
		verifyP: ok(`{"ok":true}`),
		createP: ok(`{"id":"api-9","name":"weather","state":"STOPPED","definitionVersion":"V4","type":"PROXY"}`),
	}, "table")

	if err := testutil.Execute(newCreateCmd(tc.Factory), flagCreateArgs("--http-proxy", "--description", "d")...); err != nil {
		t.Fatal(err)
	}

	if string(r.bodies[verifyP]) != `{"paths":[{"path":"/weather/"}]}` {
		t.Errorf("verify body %s", r.bodies[verifyP])
	}

	var body map[string]any
	_ = json.Unmarshal(r.bodies[createP], &body)

	groups, _ := body["endpointGroups"].([]any)
	eg, _ := groups[0].(map[string]any)
	eps, _ := eg["endpoints"].([]any)
	ep, _ := eps[0].(map[string]any)
	cfg, _ := ep["configuration"].(map[string]any)

	if body["type"] != "PROXY" || body["definitionVersion"] != "V4" || body["description"] != "d" ||
		cfg["target"] != "https://api.example.com/v1" || eg["name"] == ep["name"] {
		t.Errorf("body %s", r.bodies[createP])
	}

	if !strings.Contains(tc.Out.String(), "api-9") || !strings.Contains(tc.Out.String(), "plan create") {
		t.Errorf("out %q", tc.Out.String())
	}
}

func TestCreateFromFlagsRerunIsAConflictWithNoWrite(t *testing.T) {
	tc, r := newTC(t, map[string][]reply{verifyP: ok(`{"ok":false,"reason":"Path [/weather/] already exists"}`)}, "json")

	err := testutil.Execute(newCreateCmd(tc.Factory), flagCreateArgs()...)
	if exitCode(err) != 6 || len(writes(r)) != 0 {
		t.Fatalf("exit %d, writes %v", exitCode(err), writes(r))
	}
}

func TestCreateFromFlagsDryRunSendsNoWrite(t *testing.T) {
	tc, r := newTC(t, map[string][]reply{verifyP: ok(`{"ok":true}`)}, "json")

	if err := testutil.Execute(newCreateCmd(tc.Factory), flagCreateArgs("--dry-run")...); err != nil {
		t.Fatal(err)
	}

	var plan map[string]any
	if err := json.Unmarshal(tc.Out.Bytes(), &plan); err != nil || plan["dryRun"] != true || plan["contextPathFree"] != true ||
		plan["method"] != "POST" || len(writes(r)) != 0 {
		t.Fatalf("plan %s, writes %v", tc.Out.String(), writes(r))
	}

	tc, _ = newTC(t, map[string][]reply{verifyP: ok(`{"ok":true}`)}, "table")
	if err := testutil.Execute(newCreateCmd(tc.Factory), flagCreateArgs("--dry-run")...); err != nil || !strings.Contains(tc.Out.String(), "Would create") {
		t.Fatalf("table dry run: %v %q", err, tc.Out.String())
	}
}

func TestCreateUsageErrors(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a.json")
	_ = os.WriteFile(file, []byte(`{}`), 0o600)

	for _, args := range [][]string{
		{"--name", "w", "--context-path", "weather", "--target", "https://a.example.com"},
		{"--name", "w", "--context-path", "/w", "--target", "ftp://a.example.com"},
		{"--name", " ", "--context-path", "/w", "--target", "https://a.example.com"},
		{"--name", "w", "-f", file},
		{"--example", "--name", "w"},
		{"--dry-run", "-f", file},
	} {
		tc, r := newTC(t, nil, "json")
		if err := testutil.Execute(newCreateCmd(tc.Factory), args...); exitCode(err) != 2 || len(r.calls) != 0 {
			t.Errorf("%v: exit %d, calls %v", args, exitCode(err), r.calls)
		}
	}
}

func TestCreateExampleIsAValidBodyAndNeedsNoContext(t *testing.T) {
	tc := testutil.NewFactory(&testutil.NoOpClient)
	tc.Factory.Resolved = nil

	if err := testutil.Execute(newCreateCmd(tc.Factory), "--example"); err != nil {
		t.Fatal(err)
	}

	var body map[string]any
	if err := json.Unmarshal(tc.Out.Bytes(), &body); err != nil || body["definitionVersion"] != "V4" || body["type"] != "PROXY" {
		t.Fatalf("example %s", tc.Out.String())
	}

	if !strings.Contains(newCreateCmd(tc.Factory).Long, `"definitionVersion": "V4"`) {
		t.Error("the long help lacks the V4 skeleton")
	}
}

func TestUnknownPluginIsAnInvalidDefinition(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a.json")
	_ = os.WriteFile(file, []byte(`{"name":"x"}`), 0o600)

	tc, _ := newTC(t, map[string][]reply{createP: {{status: 404, body: pluginErr}}}, "json")

	err := testutil.Execute(newCreateCmd(tc.Factory), "-f", file)
	if exitCode(err) != 7 || !strings.Contains(err.Error(), "no-such") {
		t.Fatalf("exit %d: %v", exitCode(err), err)
	}

	tc, _ = newTC(t, map[string][]reply{createP: {{status: 400, body: `{"message":"Path [/x/] already exists"}`}}}, "json")
	if err := testutil.Execute(newCreateCmd(tc.Factory), "-f", file); exitCode(err) != 6 {
		t.Fatalf("path taken: exit %d", exitCode(err))
	}

	tc, _ = newTC(t, map[string][]reply{createP: {{status: 404, body: `{"technicalCode":"api.notFound"}`}}}, "json")
	if err := testutil.Execute(newCreateCmd(tc.Factory), "-f", file); exitCode(err) != 5 {
		t.Fatalf("other 404: exit %d", exitCode(err))
	}
}

const envelope = `{"export":{},"api":{"name":"weather","type":"PROXY","definitionVersion":"V4","crossId":"x-1","description":"d",` +
	`"listeners":[{"type":"HTTP","paths":[{"path":"/weather/"}]}]},"plans":[{"name":"p","security":{"type":"KEY_LESS"}}]}`

func writeFile(t *testing.T, content string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "doc.json")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

func TestImportDryRun(t *testing.T) {
	file := writeFile(t, envelope)

	tc, r := newTC(t, map[string][]reply{verifyP: ok(`{"ok":true}`)}, "json")
	if err := testutil.Execute(newImportCmd(tc.Factory), "-f", file, "--dry-run"); err != nil {
		t.Fatal(err)
	}

	var plan map[string]any
	if json.Unmarshal(tc.Out.Bytes(), &plan) != nil || plan["plans"] != float64(1) || plan["contextPathsFree"] != true || len(writes(r)) != 0 {
		t.Fatalf("plan %s writes %v", tc.Out.String(), writes(r))
	}

	tc, r = newTC(t, map[string][]reply{verifyP: ok(`{"ok":false,"reason":"taken"}`)}, "json")
	if err := testutil.Execute(newImportCmd(tc.Factory), "-f", file, "--dry-run"); exitCode(err) != 6 || len(writes(r)) != 0 {
		t.Fatalf("taken: exit %d", exitCode(err))
	}

	tc, _ = newTC(t, nil, "table")
	if err := testutil.Execute(newImportCmd(tc.Factory), "-f", writeFile(t, `{"name":"x","definitionVersion":"V4"}`), "--dry-run"); exitCode(err) != 2 {
		t.Fatalf("API object: exit %d", exitCode(err))
	}

	tc, _ = newTC(t, map[string][]reply{verifyP: ok(`{"ok":true}`)}, "table")
	if err := testutil.Execute(newImportCmd(tc.Factory), "-f", file, "--dry-run"); err != nil || !strings.Contains(tc.Out.String(), "Would import") {
		t.Fatalf("table: %v %q", err, tc.Out.String())
	}

	tc, _ = newTC(t, map[string][]reply{importP: {{status: 404, body: pluginErr}}}, "json")
	if err := testutil.Execute(newImportCmd(tc.Factory), "-f", file); exitCode(err) != 7 {
		t.Fatalf("import unknown plugin: exit %d", exitCode(err))
	}
}

// SEC-WP15R2-03: the export-envelope form of update replaces plans, pages
// and metadata (the call promote tiers dangerous), so it is dangerous: no
// write without a confirmation, a dry run that lists the plan, page and
// metadata changes, and the confirmed run sends one PUT.
func TestUpdateTakesTheEnvelopeAndDryRunListsChanges(t *testing.T) {
	putImport := "PUT " + v2 + "/apis/api-1/_import/definition"

	current := `{"api":{"name":"weather","type":"PROXY","definitionVersion":"V4","description":"old"},"plans":[` +
		`{"id":"pl-1","name":"p","security":{"type":"JWT"}},{"id":"pl-2","name":"gold","security":{"type":"API_KEY"}}],` +
		`"pages":[{"id":"pg-1","name":"Home","content":"old"}],"metadata":[{"key":"team","value":"a"}]}`
	next := `{"export":{},"api":{"name":"weather","type":"PROXY","definitionVersion":"V4","crossId":"x-1","description":"d",` +
		`"listeners":[{"type":"HTTP","paths":[{"path":"/weather/"}]}]},` +
		`"plans":[{"id":"pl-1","name":"p","security":{"type":"KEY_LESS"}}],"pages":[{"id":"pg-1","name":"Home","content":"new"}],` +
		`"metadata":[{"key":"team","value":"a"},{"key":"owner","value":"b"}]}`
	file := writeFile(t, next)

	routes := func() map[string][]reply {
		return map[string][]reply{
			"GET " + v2 + "/apis/api-1/_export/definition": ok(current),
			verifyP:   ok(`{"ok":true}`),
			putImport: ok(`{"id":"api-1","name":"weather","state":"STOPPED"}`),
		}
	}

	tc, r := newTC(t, routes(), "json")
	if err := testutil.Execute(newUpdateCmd(tc.Factory), "api-1", "-f", file); exitCode(err) != 2 || len(writes(r)) != 0 {
		t.Fatalf("no confirmation: exit %d writes %v", exitCode(err), writes(r))
	}

	tc, r = newTC(t, routes(), "json")
	if err := testutil.Execute(newUpdateCmd(tc.Factory), "api-1", "-f", file, "--dry-run"); err != nil || len(writes(r)) != 0 {
		t.Fatalf("dry run: %v writes %v", err, writes(r))
	}

	var plan struct {
		Tier  string `json:"tier"`
		Token string `json:"confirmToken"`
		Items []struct {
			Path string `json:"path"`
		} `json:"items"`
		Notes []string `json:"notes"`
	}

	if json.Unmarshal(tc.Out.Bytes(), &plan) != nil || plan.Tier != "dangerous" || plan.Token == "" || len(plan.Items) != 1 ||
		!strings.HasSuffix(plan.Items[0].Path, "/apis/api-1/_import/definition") {
		t.Fatalf("plan %s", tc.Out.String())
	}

	notes := strings.Join(plan.Notes, "\n")
	for _, want := range []string{
		"input: export-envelope", "changed API fields: crossId, description, listeners",
		"plans removed: gold (API_KEY)", "plans with another security: p JWT -> KEY_LESS",
		"pages changed: pg-1", "metadata added: owner", "context paths free: true",
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes lack %q:\n%s", want, notes)
		}
	}

	if string(r.bodies[verifyP]) != `{"apiId":"api-1","paths":[{"path":"/weather/"}]}` {
		t.Errorf("verify body %s", r.bodies[verifyP])
	}

	tc, r = newTC(t, routes(), "json")
	if err := testutil.Execute(newUpdateCmd(tc.Factory), "api-1", "-f", file, "--confirm", plan.Token); err != nil {
		t.Fatal(err)
	}

	if m := writes(r); len(m) != 1 || m[0] != putImport || !strings.Contains(tc.Out.String(), `"updated"`) {
		t.Fatalf("confirmed: writes %v out %s", m, tc.Out.String())
	}
}

// The API-object form of update keeps the house behaviour: a write that
// runs at once, and a dry run that lists the changed fields.
func TestUpdateWithTheAPIObject(t *testing.T) {
	routes := map[string][]reply{
		apiGet:  ok(`{"id":"api-1","name":"weather","type":"PROXY","definitionVersion":"V4","description":"old","updatedAt":"x"}`),
		verifyP: ok(`{"ok":true}`),
	}

	tc, _ := newTC(t, routes, "table")
	obj := writeFile(t, `{"id":"api-1","name":"weather","type":"PROXY","definitionVersion":"V4","description":"old"}`)

	if err := testutil.Execute(newUpdateCmd(tc.Factory), "api-1", "-f", obj, "--dry-run"); err != nil || !strings.Contains(tc.Out.String(), "Changed fields: none") {
		t.Fatalf("object dry run: %v %q", err, tc.Out.String())
	}

	tc, r := newTC(t, map[string][]reply{"PUT " + v2 + "/apis/api-1": ok(`{"id":"api-1","name":"weather"}`)}, "json")
	if err := testutil.Execute(newUpdateCmd(tc.Factory), "api-1", "-f", obj); err != nil || len(writes(r)) != 1 {
		t.Fatalf("object form runs at once: %v writes %v", err, writes(r))
	}

	tc, _ = newTC(t, nil, "table")
	if err := testutil.Execute(newUpdateCmd(tc.Factory), "api-1", "-f", writeFile(t, `[1]`)); exitCode(err) != 2 {
		t.Fatalf("array input: exit %d", exitCode(err))
	}

	tc, r = newTC(t, nil, "json")
	if err := testutil.Execute(newUpdateCmd(tc.Factory), "..", "-f", obj); exitCode(err) != 2 || len(r.calls) != 0 {
		t.Fatalf("dot-segment id: exit %d calls %v", exitCode(err), r.calls)
	}
}

func TestGetByNameAndHrid(t *testing.T) {
	one := page(`{"id":"api-1","name":"weather"}`, `{"id":"api-2","name":"weather-v2"}`)
	two := page(`{"id":"api-1","name":"weather"}`, `{"id":"api-3","name":"weather"}`)

	tc, _ := newTC(t, map[string][]reply{searchP: ok(one), apiGet: ok(apiJSON)}, "json")
	if err := testutil.Execute(newGetCmd(tc.Factory), "--name", "weather"); err != nil || !strings.Contains(tc.Out.String(), "api-1") {
		t.Fatalf("by name: %v %s", err, tc.Out.String())
	}

	tc, _ = newTC(t, map[string][]reply{searchP: ok(two)}, "json")
	if err := testutil.Execute(newGetCmd(tc.Factory), "--name", "weather"); exitCode(err) != 6 || !strings.Contains(err.Error(), "2 APIs") {
		t.Fatalf("two: exit %d %v", exitCode(err), err)
	}

	tc, _ = newTC(t, map[string][]reply{searchP: ok(page())}, "json")
	if err := testutil.Execute(newGetCmd(tc.Factory), "--name", "nope"); exitCode(err) != 5 {
		t.Fatalf("none: exit %d", exitCode(err))
	}

	auto := "GET /automation/organizations/DEFAULT/environments/DEFAULT/apis/weather"

	tc, _ = newTC(t, map[string][]reply{auto: ok(`{"id":"api-1","hrid":"weather"}`), apiGet: ok(apiJSON)}, "json")
	if err := testutil.Execute(newGetCmd(tc.Factory), "--hrid", "weather"); err != nil || !strings.Contains(tc.Out.String(), "Weather") {
		t.Fatalf("by hrid: %v %s", err, tc.Out.String())
	}

	tc, _ = newTC(t, map[string][]reply{auto: {{status: 404, body: `{"technicalCode":"hrid.notFound"}`}}}, "json")
	if err := testutil.Execute(newGetCmd(tc.Factory), "--hrid", "weather"); exitCode(err) != 5 {
		t.Fatalf("hrid absent: exit %d", exitCode(err))
	}

	for _, args := range [][]string{{}, {"api-1", "--name", "x"}, {"--name", " "}, {"--hrid", "Bad Hrid!"}} {
		tc, _ = newTC(t, nil, "json")
		if err := testutil.Execute(newGetCmd(tc.Factory), args...); exitCode(err) != 2 {
			t.Errorf("%v: exit %d", args, exitCode(err))
		}
	}
}

func TestAuditRedactsThePatchAndFiltersEvents(t *testing.T) {
	auditQ := "GET " + v2 + "/apis/api-1/audits?events=API_UPDATED&page=1&perPage=10"
	entry := `{"id":"au-1","event":"API_UPDATED","createdAt":"2026-12-01T10:00:00Z","user":{"displayName":"admin"},` +
		`"patch":"[{\"op\":\"replace\",\"path\":\"/endpointGroups/0/endpoints/0/configuration\",\"value\":{\"password\":\"CANARY-s3cr3t\"}}]"}`

	for _, format := range []string{"json", "table"} {
		tc, _ := newTC(t, map[string][]reply{auditQ: ok(page(entry))}, format)
		if err := testutil.Execute(newAuditCmd(tc.Factory), "api-1", "--event", "API_UPDATED"); err != nil {
			t.Fatal(err)
		}

		if strings.Contains(tc.Out.String(), "CANARY") || !strings.Contains(tc.Out.String(), "au-1") {
			t.Fatalf("%s: %s", format, tc.Out.String())
		}

		if format == "table" {
			testutil.Golden(t, filepath.Join("testdata", "audit.table.golden"), tc.Out.Bytes())
		}
	}

	tc, _ := newTC(t, map[string][]reply{
		"GET " + v2 + "/apis/api-1/audits?page=1&perPage=10": ok(page(entry)),
		"GET " + v2 + "/apis/api-1/audits/events":            ok(`{"data":["API_UPDATED"]}`),
	}, "json")

	if err := testutil.Execute(newAuditCmd(tc.Factory), "api-1", "--all"); err != nil || strings.Contains(tc.Out.String(), "CANARY") {
		t.Fatalf("--all: %v", err)
	}

	tc2, _ := newTC(t, map[string][]reply{"GET " + v2 + "/apis/api-1/audits/events": ok(`{"data":["API_UPDATED"]}`)}, "json")
	if err := testutil.Execute(newAuditCmd(tc2.Factory), "api-1", "--types"); err != nil || !strings.Contains(tc2.Out.String(), "API_UPDATED") {
		t.Fatalf("--types: %v", err)
	}
}

func TestDeployWarnsWhenNoRunningGatewayCarriesTheTags(t *testing.T) {
	instQ := "GET /management/organizations/DEFAULT/environments/DEFAULT/instances?includeStopped=false&page=0&size=100"

	cases := []struct {
		api, instances, want string
	}{
		{`{"id":"api-1","tags":["internal"]}`, `{"content":[{"id":"g1","tags":["external"]}],"totalElements":1}`, "no running gateway deploys this API"},
		{`{"id":"api-1","tags":["internal"]}`, `{"content":[{"id":"g1"}],"totalElements":1}`, ""},
		{`{"id":"api-1"}`, `{"content":[],"totalElements":0}`, "no running gateway instance is registered"},
		{`{"id":"api-1","tags":["internal"]}`, `{"content":[{"id":"g1","tags":["internal"]}],"totalElements":1}`, ""},
	}

	for _, c := range cases {
		tc, _ := newTC(t, map[string][]reply{deployP: ok(""), apiGet: ok(c.api), instQ: ok(c.instances)}, "json")
		if err := testutil.Execute(newDeployCmd(tc.Factory), "api-1"); err != nil {
			t.Fatal(err)
		}

		got := stderrOf(tc)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("api %s, instances %s: stderr %q", c.api, c.instances, got)
		}
	}
}

func TestRollbackEventIDPrintsADeprecationWarning(t *testing.T) {
	tc, r := newTC(t, map[string][]reply{rbPost: ok("")}, "table")

	if err := testutil.Execute(newRollbackCmd(tc.Factory), "api-1", "--event-id", "e-1"); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(stderrOf(tc), "--event-id is deprecated") || len(r.mutating()) != 1 {
		t.Fatalf("stderr %q", stderrOf(tc))
	}
}

// promoteTC wires the promotion target to the same route fake (the
// --to-env form: same install, another environment).
func promoteTC(t *testing.T, routes map[string][]reply) (*testutil.TestContext, *routeFake) {
	t.Helper()

	return newTC(t, routes, "json")
}

const (
	stg       = "/management/v2/environments/STAGING"
	exportG   = "GET " + v2 + "/apis/api-1/_export/definition"
	stgSearch = "POST " + stg + "/apis/_search?page=1&perPage=100"
	stgVerify = "POST " + stg + "/apis/_verify/paths"
	stgImport = "POST " + stg + "/apis/_import/definition"
	stgExport = "GET " + stg + "/apis/t-1/_export/definition"
	stgPut    = "PUT " + stg + "/apis/t-1/_import/definition"
)

func TestPromoteCreatesInTheTargetEnvironment(t *testing.T) {
	tc, r := promoteTC(t, map[string][]reply{
		exportG: ok(envelope), stgSearch: ok(page(`{"id":"o-1","name":"other","crossId":"x-9"}`)),
		stgVerify: ok(`{"ok":true}`), stgImport: ok(`{"id":"t-1"}`),
	})

	err := testutil.Execute(newPromoteCmd(tc.Factory), "api-1", "--to-env", "STAGING",
		"--set", "api.listeners.0.paths.0.path=/weather-stg/", "--set", `api.description="staging copy"`)
	if err != nil {
		t.Fatal(err)
	}

	if m := writes(r); len(m) != 1 || m[0] != stgImport {
		t.Fatalf("writes %v", m)
	}

	var sent map[string]any
	_ = json.Unmarshal(r.bodies[stgImport], &sent)

	api, _ := sent["api"].(map[string]any)
	if api["description"] != "staging copy" || !strings.Contains(string(r.bodies[stgVerify]), "/weather-stg/") {
		t.Errorf("overrides not applied: %s", r.bodies[stgImport])
	}

	var res map[string]any
	if json.Unmarshal(tc.Out.Bytes(), &res) != nil || res["status"] != "created" || res["id"] != "t-1" {
		t.Fatalf("result %s", tc.Out.String())
	}
}

func TestPromoteUpdateEscalatesToDangerous(t *testing.T) {
	routes := func() map[string][]reply {
		return map[string][]reply{
			exportG: ok(envelope), stgSearch: ok(page(`{"id":"t-1","name":"weather","crossId":"x-1"}`)),
			stgVerify: ok(`{"ok":true}`), stgExport: ok(strings.Replace(envelope, `"description":"d"`, `"description":"old"`, 1)),
			stgPut: ok(`{"id":"t-1"}`),
		}
	}

	tc, r := promoteTC(t, routes())
	if err := testutil.Execute(newPromoteCmd(tc.Factory), "api-1", "--to-env", "STAGING"); exitCode(err) != 2 || len(writes(r)) != 0 {
		t.Fatalf("no token: exit %d writes %v", exitCode(err), writes(r))
	}

	tc, r = promoteTC(t, routes())
	if err := testutil.Execute(newPromoteCmd(tc.Factory), "api-1", "--to-env", "STAGING", "--dry-run"); err != nil || len(writes(r)) != 0 {
		t.Fatalf("dry run: %v %v", err, writes(r))
	}

	var plan struct {
		Tier  string `json:"tier"`
		Token string `json:"confirmToken"`
	}

	if json.Unmarshal(tc.Out.Bytes(), &plan) != nil || plan.Tier != "dangerous" || plan.Token == "" {
		t.Fatalf("plan %s", tc.Out.String())
	}

	tc, r = promoteTC(t, routes())
	if err := testutil.Execute(newPromoteCmd(tc.Factory), "api-1", "--to-env", "STAGING", "--confirm", plan.Token); err != nil {
		t.Fatal(err)
	}

	if m := writes(r); len(m) != 1 || m[0] != stgPut || !strings.Contains(tc.Out.String(), `"updated"`) {
		t.Fatalf("writes %v out %s", m, tc.Out.String())
	}
}

func TestPromoteUnchangedSendsNothing(t *testing.T) {
	tc, r := promoteTC(t, map[string][]reply{
		exportG: ok(envelope), stgSearch: ok(page(`{"id":"t-1","name":"weather","crossId":"x-1"}`)),
		stgVerify: ok(`{"ok":true}`), stgExport: ok(envelope),
	})

	if err := testutil.Execute(newPromoteCmd(tc.Factory), "api-1", "--to-env", "STAGING"); err != nil {
		t.Fatal(err)
	}

	if len(writes(r)) != 0 || !strings.Contains(tc.Out.String(), `"unchanged"`) {
		t.Fatalf("writes %v out %s", writes(r), tc.Out.String())
	}
}

func TestPromoteRefusals(t *testing.T) {
	tc, _ := promoteTC(t, nil)
	if err := testutil.Execute(newPromoteCmd(tc.Factory), "api-1", "--to-env", "DEFAULT"); exitCode(err) != 2 {
		t.Errorf("same env: exit %d", exitCode(err))
	}

	tc, _ = promoteTC(t, nil)
	if err := testutil.Execute(newPromoteCmd(tc.Factory), "api-1"); exitCode(err) != 2 {
		t.Errorf("no target: exit %d", exitCode(err))
	}

	for _, set := range []string{"nokey", "api.nope.x=1", "api.listeners.5.paths=1", "api.name.x=1"} {
		stc, sr := promoteTC(t, map[string][]reply{exportG: ok(envelope)})
		if err := testutil.Execute(newPromoteCmd(stc.Factory), "api-1", "--to-env", "STAGING", "--set", set); exitCode(err) != 2 || len(writes(sr)) != 0 {
			t.Errorf("--set %s: exit %d", set, exitCode(err))
		}
	}

	tc, r := promoteTC(t, map[string][]reply{
		exportG: ok(envelope), stgSearch: ok(page(`{"id":"t-1","crossId":"x-1"}`, `{"id":"t-2","crossId":"x-1"}`)),
	})
	if err := testutil.Execute(newPromoteCmd(tc.Factory), "api-1", "--to-env", "STAGING"); exitCode(err) != 6 || len(writes(r)) != 0 {
		t.Errorf("two matches: exit %d", exitCode(err))
	}

	tc, r = promoteTC(t, map[string][]reply{
		exportG: ok(envelope), stgSearch: ok(page()), stgVerify: ok(`{"ok":false,"reason":"taken"}`),
	})
	if err := testutil.Execute(newPromoteCmd(tc.Factory), "api-1", "--to-env", "STAGING"); exitCode(err) != 6 || len(writes(r)) != 0 {
		t.Errorf("path taken: exit %d", exitCode(err))
	}
}

func TestPromoteToAProtectedContextNeedsConfirmation(t *testing.T) {
	tc, r := promoteTC(t, map[string][]reply{
		exportG: ok(envelope), stgSearch: ok(page()), stgVerify: ok(`{"ok":true}`), stgImport: ok(`{"id":"t-1"}`),
	})

	prev := promoteTarget
	t.Cleanup(func() { promoteTarget = prev })

	promoteTarget = func(f *factory.Factory, _, env string) (apim.Service, *config.ResolvedContext, error) {
		rc := &config.ResolvedContext{Name: "prod", URL: "https://apim.example.com", Org: "DEFAULT", Env: env, Protected: true}

		return apim.NewService(f.Client, rc), rc, nil
	}

	if err := testutil.Execute(newPromoteCmd(tc.Factory), "api-1", "--to-context", "prod", "--to-env", "STAGING"); exitCode(err) != 2 || len(writes(r)) != 0 {
		t.Fatalf("protected: exit %d writes %v", exitCode(err), writes(r))
	}
}

func TestDefaultPromoteTargetResolvesContexts(t *testing.T) {
	tc := testutil.NewFactory(&testutil.NoOpClient)

	svc, rc, err := defaultPromoteTarget(tc.Factory, "", "STAGING")
	if err != nil || svc == nil || rc.Env != "STAGING" || tc.Factory.Resolved.Env == "STAGING" {
		t.Fatalf("env form: %v %+v", err, rc)
	}

	tc.Factory.Config = &config.Config{Contexts: map[string]*config.Context{
		"prod": {APIM: &config.ProductConfig{URL: "https://apim.example.com", Token: "t"}, Protected: true},
	}}

	if _, rc, err = defaultPromoteTarget(tc.Factory, "prod", "PROD"); err != nil || rc.URL != "https://apim.example.com" || rc.Env != "PROD" || !rc.Protected {
		t.Fatalf("context form: %v %+v", err, rc)
	}

	if _, _, err = defaultPromoteTarget(tc.Factory, "nope", ""); exitCode(err) != 2 {
		t.Fatalf("unknown context: %v", err)
	}

	tc.Factory.Config = nil
	if _, _, err = defaultPromoteTarget(tc.Factory, "prod", ""); exitCode(err) != 2 {
		t.Fatalf("no config: %v", err)
	}
}
