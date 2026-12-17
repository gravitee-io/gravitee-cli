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

package agent_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	kt "gravitee.io/gctl/cmd/ai/agent/leafkit/leafkittest"
)

// Fixture shapes follow the live keys recorded by spike SB-AG-1
// (design/spikes.md); every value is synthetic.

const agents = kt.AIM + "/catalog/agents"

func agentJSON(id, catalogState, switchState string, canStop bool) string {
	return kt.Sprintf(`{"id":%q,"kind":"agent","catalogState":%q,"switchState":%q,"canStop":%t,"ownerId":"u-1",
		"sourceId":"s-1","sourceKind":"mcp.server","entityId":"agent.demo","slug":"demo",
		"definition":{"name":"demo","description":"d","entrypoints":[]}}`, id, catalogState, switchState, canStop)
}

func switchJSON(stored, state string) string {
	return kt.Sprintf(`{"stored":%q,"state":%q,"levers":[{"lever":"A2A_PROXY","stopApplies":true,"pulled":%t}]}`,
		stored, state, stored == "STOPPED")
}

func page(items ...string) string {
	return `{"data":[` + strings.Join(items, ",") + kt.Sprintf(`],"pagination":{"page":1,"perPage":10,"totalCount":%d}}`, len(items))
}

func writeFile(t *testing.T, name, content string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

// --- reads: route, paging, output, errors, refusal ---

func TestListRouteFiltersAndPageBase(t *testing.T) {
	fk := kt.New().On("GET", agents+`\?.*`, kt.OK(page(agentJSON("a1", "PUBLISHED", "RUNNING", true))))

	res := kt.Run(t, fk, kt.Opts{}, "agent", "list", "--page", "2", "--per-page", "5", "--catalog-state", "PUBLISHED",
		"--switch-state", "RUNNING", "--risk", "HIGH", "--source", "s-1", "--q", "bill", "--sort", "-name")
	if res.Err != nil {
		t.Fatal(res.Err)
	}

	kt.WantCalls(t, fk, "GET "+agents+"?catalogState=PUBLISHED&page=2&perPage=5&q=bill&riskClassification=HIGH&sortBy=-name&sourceId=s-1&switchState=RUNNING")

	env := kt.Doc(t, res.Out)
	if data, _ := env["data"].([]any); len(data) != 1 {
		t.Fatalf("data = %v", env["data"])
	}
}

func TestListRefusesBadInputBeforeAnyCall(t *testing.T) {
	for _, args := range [][]string{
		{"--catalog-state", "GONE"}, {"--switch-state", "PAUSED"}, {"--risk", "EXTREME"}, {"--sort", "price"},
		{"--page", "0"}, {"--per-page", "0"},
	} {
		fk := kt.New()

		res := kt.Run(t, fk, kt.Opts{}, append([]string{"agent", "list"}, args...)...)
		if res.Code != 2 || len(fk.Calls()) != 0 {
			t.Fatalf("%v: exit %d, calls %v; want exit 2 and none", args, res.Code, fk.Calls())
		}
	}
}

func TestListOutputFormats(t *testing.T) {
	setup := func() *kt.Fake {
		return kt.New().On("GET", agents+`\?.*`, kt.OK(page(agentJSON("a1", "REGISTERED", "RUNNING", false), agentJSON("a2", "PUBLISHED", "STOPPED", true))))
	}

	j := kt.Run(t, setup(), kt.Opts{}, "agent", "list", "-o", "json")
	y := kt.Run(t, setup(), kt.Opts{}, "agent", "list", "-o", "yaml")

	var fromJSON, fromYAML any
	if err := json.Unmarshal([]byte(j.Out), &fromJSON); err != nil {
		t.Fatal(err)
	}

	if err := yaml.Unmarshal([]byte(y.Out), &fromYAML); err != nil {
		t.Fatal(err)
	}

	jb, _ := json.Marshal(fromJSON)
	yb, _ := json.Marshal(fromYAML)

	if string(jb) != string(yb) {
		t.Fatalf("json and yaml carry different data\n%s\n%s", jb, yb)
	}

	if id := kt.Run(t, setup(), kt.Opts{}, "agent", "list", "-o", "id"); id.Out != "a1\na2\n" {
		t.Fatalf("-o id = %q", id.Out)
	}

	table := kt.Run(t, setup(), kt.Opts{}, "agent", "list", "-o", "table")
	if !strings.HasPrefix(table.Out, "NAME") || !strings.Contains(table.Out, "CAN-STOP") {
		t.Fatalf("table = %q", table.Out)
	}
}

func TestGetErrorsMapToExitCodes(t *testing.T) {
	for status, want := range map[int]int{404: 5, 403: 4, 400: 7, 409: 6, 503: 9, 401: 3} {
		fk := kt.New().On("GET", agents+"/a1", kt.Status(status, `{"message":"x"}`))
		if res := kt.Run(t, fk, kt.Opts{}, "agent", "get", "a1"); res.Code != want {
			t.Fatalf("HTTP %d: exit %d, want %d", status, res.Code, want)
		}
	}
}

func TestGetPrintsTheRedactedObject(t *testing.T) {
	fk := kt.New().On("GET", agents+"/a1", kt.OK(`{"id":"a1","definition":{"name":"x","metadata":{"apiKey":"plain-value-123"}}}`))

	res := kt.Run(t, fk, kt.Opts{}, "agent", "get", "a1")
	if strings.Contains(res.Out, "plain-value-123") || !strings.Contains(res.Out, "********") {
		t.Fatalf("get did not redact: %s", res.Out)
	}

	if idOut := kt.Run(t, kt.New().On("GET", agents+"/a1", kt.OK(agentJSON("a1", "REGISTERED", "RUNNING", true))), kt.Opts{}, "agent", "get", "a1", "-o", "id"); idOut.Out != "a1\n" {
		t.Fatalf("-o id = %q", idOut.Out)
	}
}

func TestLineageWindowAndSubscriptionsType(t *testing.T) {
	fk := kt.New().On("GET", agents+`/a1/lineage\?from=1000&to=2000`, kt.OK(`{"nodes":[],"edges":[]}`))
	if res := kt.Run(t, fk, kt.Opts{}, "agent", "lineage", "a1", "--from", "1000", "--to", "2000"); res.Err != nil {
		t.Fatal(res.Err)
	}

	for _, args := range [][]string{{"--from", "2000", "--to", "1000"}, {"--since", "-1h"}, {"--from", "yesterday"}} {
		fk = kt.New()
		if res := kt.Run(t, fk, kt.Opts{}, append([]string{"agent", "lineage", "a1"}, args...)...); res.Code != 2 || len(fk.Calls()) != 0 {
			t.Fatalf("lineage %v: exit %d, calls %v", args, res.Code, fk.Calls())
		}
	}

	fk = kt.New().On("GET", agents+`/a1/gateway-subscriptions\?type=mcp`, kt.OK(`{"subscriptions":[]}`))
	if res := kt.Run(t, fk, kt.Opts{}, "agent", "subscriptions", "a1", "--type", "mcp"); res.Err != nil {
		t.Fatal(res.Err)
	}

	fk = kt.New()
	if res := kt.Run(t, fk, kt.Opts{}, "agent", "subscriptions", "a1", "--type", "grpc"); res.Code != 2 || len(fk.Calls()) != 0 {
		t.Fatalf("bad --type: exit %d, calls %v", res.Code, fk.Calls())
	}
}

func TestIdentityGetNoContent(t *testing.T) {
	fk := kt.New().On("GET", agents+"/a1/identity", kt.NoContent())

	res := kt.Run(t, fk, kt.Opts{}, "agent", "identity", "get", "a1")
	if res.Err != nil || strings.TrimSpace(res.Out) != "{}" || !strings.Contains(res.Stderr, "no identity") {
		t.Fatalf("identity get 204: err %v out %q stderr %q", res.Err, res.Out, res.Stderr)
	}
}

// --- the kill switch ---

func stopFake(canStop bool, before, after string) func() *kt.Fake {
	return func() *kt.Fake {
		return kt.New().
			On("GET", agents+"/a1", kt.OK(agentJSON("a1", "REGISTERED", "RUNNING", canStop))).
			On("GET", agents+"/a1/switch", kt.OK(before), kt.OK(after)).
			On("POST", agents+"/a1/_stop", kt.OK(`{"action":"STOP","outcome":"APPLIED","tasks":[]}`)).
			On("POST", agents+"/a1/_start", kt.OK(`{"action":"START","outcome":"APPLIED","tasks":[]}`))
	}
}

func TestStopConfirmationAndObservedState(t *testing.T) {
	kt.CheckFlow(t, kt.Flow{
		Name: "stop", Dangerous: true, Args: []string{"agent", "stop", "a1"},
		Setup:        stopFake(true, switchJSON("RUNNING", "RUNNING"), switchJSON("STOPPED", "STOPPED")),
		WantMutating: []string{"POST " + agents + "/a1/_stop"}, WantStatus: "stopped",
	})

	fk := stopFake(true, switchJSON("RUNNING", "RUNNING"), switchJSON("STOPPED", "PARTLY_STOPPED"))()
	token := kt.Token(t, fk, kt.Opts{}, "agent", "stop", "a1")
	fk = stopFake(true, switchJSON("RUNNING", "RUNNING"), switchJSON("STOPPED", "PARTLY_STOPPED"))()
	res := kt.Run(t, fk, kt.Opts{}, "agent", "stop", "a1", "--confirm", token)

	sw, _ := kt.Doc(t, res.Out)["switch"].(map[string]any)
	if sw["state"] != "PARTLY_STOPPED" || sw["stored"] != "STOPPED" {
		t.Fatalf("the action must report the OBSERVED switch, got %v", sw)
	}
}

func TestStopReadBackMismatchIsConflict(t *testing.T) {
	setup := stopFake(true, switchJSON("RUNNING", "RUNNING"), switchJSON("RUNNING", "RUNNING"))
	token := kt.Token(t, setup(), kt.Opts{}, "agent", "stop", "a1")

	fk := setup()
	if res := kt.Run(t, fk, kt.Opts{}, "agent", "stop", "a1", "--confirm", token); res.Code != 6 {
		t.Fatalf("stop whose read-back is still RUNNING: exit %d, want 6", res.Code)
	}
}

func TestStopRefusesWhenCanStopIsFalse(t *testing.T) {
	// The switch reads RUNNING (a lever applies): only the canStop check
	// can refuse here (mutant "skip the canStop check").
	fk := stopFake(false, switchJSON("RUNNING", "RUNNING"), switchJSON("STOPPED", "STOPPED"))()

	res := kt.Run(t, fk, kt.Opts{}, "agent", "stop", "a1", "--yes")
	if res.Code != 8 || len(fk.Mutating()) != 0 {
		t.Fatalf("canStop=false: exit %d, mutating %v; want 8 and none", res.Code, fk.Mutating())
	}
}

func TestStopAlreadyStoppedSendsNothing(t *testing.T) {
	fk := stopFake(true, switchJSON("STOPPED", "STOPPED"), "")()

	res := kt.Run(t, fk, kt.Opts{}, "agent", "stop", "a1")
	if res.Err != nil || len(fk.Mutating()) != 0 || kt.Doc(t, res.Out)["changed"] != false {
		t.Fatalf("stop of a stopped agent: err %v, mutating %v, out %s", res.Err, fk.Mutating(), res.Out)
	}
}

func TestStartIsDangerousAndReadsBack(t *testing.T) {
	kt.CheckFlow(t, kt.Flow{
		Name: "start", Dangerous: true, Args: []string{"agent", "start", "a1"},
		Setup:        stopFake(true, switchJSON("STOPPED", "STOPPED"), switchJSON("RUNNING", "RUNNING")),
		WantMutating: []string{"POST " + agents + "/a1/_start"}, WantStatus: "started",
	})

	fk := stopFake(true, switchJSON("RUNNING", "RUNNING"), "")()
	if res := kt.Run(t, fk, kt.Opts{}, "agent", "start", "a1"); res.Err != nil || len(fk.Mutating()) != 0 {
		t.Fatalf("start of a running agent: err %v, mutating %v", res.Err, fk.Mutating())
	}
}

// --- create, update, delete ---

func TestCreateFromFlags(t *testing.T) {
	setup := func() *kt.Fake {
		return kt.New().
			On("POST", agents, kt.OK(`{"id":"a9"}`)).
			On("GET", agents+"/a9", kt.OK(agentJSON("a9", "REGISTERED", "RUNNING", false)))
	}

	kt.CheckFlow(t, kt.Flow{
		Name: "create", Args: []string{"agent", "create", "--source", "s-1", "--name", "demo", "--description", "d", "--risk", "LIMITED"},
		Setup: setup, WantMutating: []string{"POST " + agents}, WantStatus: "created",
	})

	fk := setup()
	if res := kt.Run(t, fk, kt.Opts{}, "agent", "create", "--source", "s-1", "--name", "demo", "--description", "d"); res.Err != nil {
		t.Fatal(res.Err)
	}

	want := map[string]any{"sourceId": "s-1", "definition": map[string]any{"name": "demo", "description": "d"}}
	if !reflect.DeepEqual(fk.Bodies[0], want) {
		t.Fatalf("create body = %v, want %v", fk.Bodies[0], want)
	}
}

func TestCreateFromCardFileTakesTheCardName(t *testing.T) {
	card := writeFile(t, "card.json", `{"name":"from-card","url":"https://agents.example.com/a"}`)
	fk := kt.New().On("POST", agents, kt.OK(`{"id":"a9"}`)).On("GET", agents+"/a9", kt.OK(agentJSON("a9", "REGISTERED", "RUNNING", false)))

	if res := kt.Run(t, fk, kt.Opts{}, "agent", "create", "--source", "s-1", "--card-file", card, "--origin", "AGENT_CARD"); res.Err != nil {
		t.Fatal(res.Err)
	}

	body, _ := fk.Bodies[0].(map[string]any)
	def, _ := body["definition"].(map[string]any)

	if card, _ := def["a2aCard"].(string); def["name"] != "from-card" || body["origin"] != "AGENT_CARD" || !strings.Contains(card, "from-card") {
		t.Fatalf("create body = %v", body)
	}
}

func TestCreateRefusals(t *testing.T) {
	masked := writeFile(t, "a.yaml", "sourceId: s-1\ndefinition:\n  name: x\n  metadata:\n    apiKey: '********'\n")
	notCard := writeFile(t, "card.json", `["not","an","object"]`)
	doc := writeFile(t, "a.yaml", "sourceId: s-1\ndefinition: {name: x}\n")

	for _, args := range [][]string{
		{"-f", masked},
		{"-f", doc, "--name", "y"},
		{"--name", "x"},
		{"--source", "s-1"},
		{"--source", "s-1", "--name", "x", "--risk", "EXTREME"},
		{"--source", "s-1", "--name", "x", "--origin", "OTHER"},
		{"--source", "s-1", "--card-file", notCard},
		{"-f", filepath.Join(t.TempDir(), "missing.yaml")},
	} {
		fk := kt.New()
		if res := kt.Run(t, fk, kt.Opts{}, append([]string{"agent", "create"}, args...)...); res.Code != 2 || len(fk.Calls()) != 0 {
			t.Fatalf("create %v: exit %d, calls %v; want 2 and none", args, res.Code, fk.Calls())
		}
	}
}

func TestCreateRegistersFileSecretsBeforeAnyCall(t *testing.T) {
	const secret = "file-secret-Zq8xW3rT9vLm2"

	doc := writeFile(t, "a.yaml", "sourceId: s-1\ndefinition:\n  name: x\n  metadata:\n    apiKey: "+secret+"\n")
	fk := kt.New().On("POST", agents, kt.Status(400, `{"code":"x","message":"bad value `+secret+`"}`))

	res := kt.Run(t, fk, kt.Opts{}, "agent", "create", "-f", doc, "-o", "table")
	if res.Code != 7 {
		t.Fatalf("exit %d, want 7", res.Code)
	}

	if strings.Contains(res.Stderr+res.Out, secret) {
		t.Fatal("a secret from the -f file reached the streams")
	}
}

func TestUpdateMergesKeepsOmittedFieldsAndSkipsNoop(t *testing.T) {
	current := `{"id":"a1","sourceId":"s-1","ownerId":"u-1","catalogState":"REGISTERED","definition":{"name":"demo","description":"old"}}`
	setup := func() *kt.Fake {
		return kt.New().
			On("GET", agents+"/a1", kt.OK(current)).
			On("PUT", agents+"/a1", kt.OK(current))
	}

	patch := writeFile(t, "p.yaml", "definition:\n  description: new\n")
	kt.CheckFlow(t, kt.Flow{
		Name: "update", Args: []string{"agent", "update", "a1", "-f", patch}, Setup: setup,
		WantMutating: []string{"PUT " + agents + "/a1"}, WantStatus: "updated",
	})

	fk := setup()
	if res := kt.Run(t, fk, kt.Opts{}, "agent", "update", "a1", "-f", patch); res.Err != nil {
		t.Fatal(res.Err)
	}

	want := map[string]any{"sourceId": "s-1", "ownerId": "u-1", "definition": map[string]any{"name": "demo", "description": "new"}}
	if !reflect.DeepEqual(fk.Bodies[0], want) {
		t.Fatalf("PUT body = %v, want %v (the patch merged into the request fields only)", fk.Bodies[0], want)
	}

	same := writeFile(t, "same.yaml", "definition:\n  description: old\n")
	fk = setup()

	res := kt.Run(t, fk, kt.Opts{}, "agent", "update", "a1", "-f", same)
	if res.Err != nil || len(fk.Mutating()) != 0 || kt.Doc(t, res.Out)["status"] != "unchanged" {
		t.Fatalf("no-op update: err %v, mutating %v, out %s", res.Err, fk.Mutating(), res.Out)
	}

	readOnly := writeFile(t, "ro.yaml", "catalogState: PUBLISHED\n")
	fk = setup()

	if res := kt.Run(t, fk, kt.Opts{}, "agent", "update", "a1", "-f", readOnly); res.Code != 2 || len(fk.Calls()) != 0 {
		t.Fatalf("patch of a read-only field: exit %d, calls %v", res.Code, fk.Calls())
	}
}

func TestUpdateSendsBackStoredSecretsNotMasks(t *testing.T) {
	current := `{"id":"a1","sourceId":"s-1","definition":{"name":"demo","metadata":{"apiKey":"stored-raw-secret-1"}}}`
	fk := kt.New().On("GET", agents+"/a1", kt.OK(current)).On("PUT", agents+"/a1", kt.OK(current))
	patch := writeFile(t, "p.yaml", "definition:\n  description: new\n")

	res := kt.Run(t, fk, kt.Opts{}, "agent", "update", "a1", "-f", patch)
	if res.Err != nil {
		t.Fatal(res.Err)
	}

	body, _ := json.Marshal(fk.Bodies[0])
	if !strings.Contains(string(body), "stored-raw-secret-1") || strings.Contains(string(body), "********") {
		t.Fatalf("the PUT must carry the stored secret, never a mask: %s", body)
	}

	if strings.Contains(res.Out+res.Stderr, "stored-raw-secret-1") {
		t.Fatal("the stored secret reached the output")
	}
}

func TestDeleteConfirmsAndProvesTheAgentGone(t *testing.T) {
	setup := func() *kt.Fake {
		return kt.New().
			On("GET", agents+"/a1", kt.OK(agentJSON("a1", "REGISTERED", "RUNNING", false)), kt.Status(404, `{}`)).
			On("GET", agents+`/a1/gateway-subscriptions`, kt.OK(`{"subscriptions":[{"proxy":{"id":"p"}}]}`)).
			On("GET", agents+"/a1/identity", kt.NoContent()).
			On("DELETE", agents+"/a1", kt.OK(""))
	}

	kt.CheckFlow(t, kt.Flow{
		Name: "delete", Dangerous: true, Args: []string{"agent", "delete", "a1"}, Setup: setup,
		WantMutating: []string{"DELETE " + agents + "/a1"}, WantStatus: "deleted",
	})

	still := func() *kt.Fake {
		return kt.New().
			On("GET", agents+"/a1", kt.OK(agentJSON("a1", "REGISTERED", "RUNNING", false))).
			On("GET", agents+`/a1/gateway-subscriptions`, kt.OK(`{"subscriptions":[]}`)).
			On("GET", agents+"/a1/identity", kt.NoContent()).
			On("DELETE", agents+"/a1", kt.OK(""))
	}
	token := kt.Token(t, still(), kt.Opts{}, "agent", "delete", "a1")

	if res := kt.Run(t, still(), kt.Opts{}, "agent", "delete", "a1", "--confirm", token); res.Code != 6 {
		t.Fatalf("delete whose read-back still finds the agent: exit %d, want 6", res.Code)
	}

	fk := kt.New().On("GET", agents+"/a1", kt.Status(404, `{}`))
	if res := kt.Run(t, fk, kt.Opts{}, "agent", "delete", "a1", "--yes"); res.Code != 5 || len(fk.Mutating()) != 0 {
		t.Fatalf("delete of an absent agent: exit %d, mutating %v", res.Code, fk.Mutating())
	}
}

// Live 4.14.3 (spikes WP5-R2): DELETE of an agent with an identity answers
// 409 agent.identity.present. The leaf refuses it before any call, also
// with a token, and points at unlink.
func TestDeleteRefusesAnAgentWithAnIdentity(t *testing.T) {
	bound := func() *kt.Fake {
		return kt.New().
			On("GET", agents+"/a1", kt.OK(agentJSON("a1", "REGISTERED", "RUNNING", false))).
			On("GET", agents+`/a1/gateway-subscriptions`, kt.OK(`{"subscriptions":[]}`)).
			On("GET", agents+"/a1/identity", kt.OK(`{"source":"EXTERNAL_PROVIDER","clientId":"c-1","application":{"id":"app-1","name":"x"}}`)).
			On("DELETE", agents+"/a1", kt.OK(""))
	}

	for _, extra := range [][]string{nil, {"--dry-run"}, {"--confirm", "forged"}} {
		fk := bound()

		res := kt.Run(t, fk, kt.Opts{}, append([]string{"agent", "delete", "a1"}, extra...)...)
		if res.Code != 6 || len(fk.Mutating()) != 0 || !strings.Contains(res.Stderr, "identity unlink a1") {
			t.Fatalf("delete %v of a bound agent: exit %d, mutating %v, stderr %s", extra, res.Code, fk.Mutating(), res.Stderr)
		}
	}
}

// --- catalog lifecycle ---

func lifecycleFake(before, after string) func() *kt.Fake {
	return func() *kt.Fake {
		return kt.New().
			On("GET", agents+"/a1", kt.OK(agentJSON("a1", before, "RUNNING", false)), kt.OK(agentJSON("a1", after, "RUNNING", false))).
			On("POST", agents+`/a1/_(publish|unpublish|retire)`, kt.OK(agentJSON("a1", after, "RUNNING", false)))
	}
}

func TestLifecycleTransitions(t *testing.T) {
	for _, c := range []struct {
		verb, before, after, status string
		dangerous                   bool
	}{
		{"publish", "REGISTERED", "PUBLISHED", "published", false},
		{"unpublish", "PUBLISHED", "REGISTERED", "unpublished", false},
		{"retire", "PUBLISHED", "RETIRED", "retired", true},
	} {
		kt.CheckFlow(t, kt.Flow{
			Name: c.verb, Dangerous: c.dangerous, Args: []string{"agent", c.verb, "a1"}, Setup: lifecycleFake(c.before, c.after),
			WantMutating: []string{"POST " + agents + "/a1/_" + c.verb}, WantStatus: c.status,
		})

		fk := lifecycleFake(c.after, c.after)()
		if res := kt.Run(t, fk, kt.Opts{}, "agent", c.verb, "a1", "--confirm", "unused"); len(fk.Mutating()) != 0 || res.Err != nil {
			t.Fatalf("%s of an agent already %s: err %v, mutating %v", c.verb, c.after, res.Err, fk.Mutating())
		}
	}
}

func TestLifecycleRefusalsAndReadBack(t *testing.T) {
	fk := lifecycleFake("RETIRED", "RETIRED")()
	if res := kt.Run(t, fk, kt.Opts{}, "agent", "unpublish", "a1"); res.Code != 6 || len(fk.Mutating()) != 0 {
		t.Fatalf("unpublish of a retired agent: exit %d, mutating %v", res.Code, fk.Mutating())
	}

	fk = lifecycleFake("REGISTERED", "REGISTERED")()
	fk.On("GET", agents+"/a1", kt.OK(agentJSON("a1", "REGISTERED", "RUNNING", false)))

	if res := kt.Run(t, fk, kt.Opts{}, "agent", "publish", "a1"); res.Code != 6 {
		t.Fatalf("publish whose read-back is still REGISTERED: exit %d, want 6", res.Code)
	}
}

// --- cards ---

func TestCardSetRemoveAndNoop(t *testing.T) {
	card := `{"name":"c","url":"https://agents.example.com/a"}`
	file := writeFile(t, "card.json", card)

	withCard := kt.Sprintf(`{"id":"a1","catalogState":"REGISTERED","definition":{"name":"c","a2aCard":%s,"entrypoints":[{"protocol":"A2A","url":"https://agents.example.com/a"}]}}`, kt.Q(card))
	noCard := `{"id":"a1","catalogState":"REGISTERED","definition":{"name":"c","entrypoints":[]}}`

	kt.CheckFlow(t, kt.Flow{
		Name: "card set", Args: []string{"agent", "card", "set", "a1", "-f", file},
		Setup: func() *kt.Fake {
			return kt.New().On("GET", agents+"/a1", kt.OK(noCard), kt.OK(withCard)).On("PUT", agents+"/a1/a2aCard", kt.OK(withCard))
		},
		WantMutating: []string{"PUT " + agents + "/a1/a2aCard"}, WantStatus: "card-set",
	})

	kt.CheckFlow(t, kt.Flow{
		Name: "card remove", Dangerous: true, Args: []string{"agent", "card", "remove", "a1"},
		Setup: func() *kt.Fake {
			return kt.New().On("GET", agents+"/a1", kt.OK(withCard), kt.OK(noCard)).On("DELETE", agents+"/a1/a2aCard", kt.OK(""))
		},
		WantMutating: []string{"DELETE " + agents + "/a1/a2aCard"}, WantStatus: "card-removed",
	})

	fk := kt.New().On("GET", agents+"/a1", kt.OK(withCard))
	if res := kt.Run(t, fk, kt.Opts{}, "agent", "card", "set", "a1", "-f", file); res.Err != nil || len(fk.Mutating()) != 0 {
		t.Fatalf("setting the same card: err %v, mutating %v", res.Err, fk.Mutating())
	}

	fk = kt.New()
	if res := kt.Run(t, fk, kt.Opts{}, "agent", "card", "set", "a1", "-f", writeFile(t, "x.json", "not json")); res.Code != 2 || len(fk.Calls()) != 0 {
		t.Fatalf("a non-JSON card: exit %d, calls %v", res.Code, fk.Calls())
	}
}

func TestCardParseIsAReadPostInRO(t *testing.T) {
	file := writeFile(t, "card.json", `{"name":"c","url":"https://agents.example.com/a"}`)
	fk := kt.New().On("POST", agents+"/_parseCard", kt.OK(`{"name":"c","entrypoints":[]}`))

	res := kt.Run(t, fk, kt.Opts{}, "agent", "card", "parse", "-f", file)
	if res.Err != nil || kt.Doc(t, res.Out)["name"] != "c" {
		t.Fatalf("parse: %v %s", res.Err, res.Out)
	}

	body, _ := fk.Bodies[0].(map[string]any)
	if card, _ := body["card"].(string); !strings.Contains(card, `"name":"c"`) {
		t.Fatalf("parse body = %v", body)
	}

	// N-6: agents/_parseCard is on the gctl-ro POST allow-list (SEC-S2:
	// K5b.4, SB-AG-1), so gctl-ro offers the leaf and its POST goes
	// through the read-only guard.
	fk = kt.New().On("POST", agents+"/_parseCard", kt.OK(`{"name":"c","entrypoints":[]}`))
	if res := kt.Run(t, fk, kt.Opts{ReadOnly: true}, "agent", "card", "parse", "-f", file); res.Err != nil || strings.Join(fk.Calls(), ",") != "POST "+agents+"/_parseCard" {
		t.Fatalf("gctl-ro card parse: %v, calls %v", res.Err, fk.Calls())
	}

	// Control: card fetch (W, an outbound call by the control plane) is
	// not in gctl-ro at all.
	fk = kt.New()
	if res := kt.Run(t, fk, kt.Opts{ReadOnly: true}, "agent", "card", "fetch", "--url", "https://agents.example.com/a", "--dry-run"); res.Code != 2 || len(fk.Calls()) != 0 {
		t.Fatalf("gctl-ro card fetch: exit %d, calls %v; want the unknown-command usage error", res.Code, fk.Calls())
	}
}

// SR-WP5-05: the plan's body digest of a card fetch never depends on the
// credential (the redactor masks authHeaderValue before hashing).
func TestCardFetchDigestIgnoresTheCredential(t *testing.T) {
	digest := func(cred string) string {
		res := kt.Run(t, kt.New(), kt.Opts{Stdin: cred + "\n"}, "agent", "card", "fetch", "--url", "https://agents.example.com/a",
			"--auth-header-name", "Authorization", "--auth-header-stdin", "--dry-run")
		if res.Err != nil {
			t.Fatalf("card fetch --dry-run: %v", res.Err)
		}

		items, _ := kt.Doc(t, res.Out)["items"].([]any)
		item, _ := items[0].(map[string]any)
		d, _ := item["bodyDigest"].(string)

		return d
	}

	if a, b := digest("one-Zq8xW3rT"), digest("two-Hk4pQ7sN"); a == "" || a != b {
		t.Fatalf("the body digest depends on the credential: %q vs %q", a, b)
	}
}

func TestCardFetchTakesTheCredentialFromStdinOnly(t *testing.T) {
	const credential = "stdin-cred-Zq8xW3rT9vLm2"

	setup := func() *kt.Fake {
		return kt.New().On("POST", agents+"/_fetchCard", kt.Status(502, `{"code":"agent.card.auth_required","message":"echo `+credential+`"}`))
	}

	fk := setup()

	res := kt.Run(t, fk, kt.Opts{Stdin: credential + "\n"}, "agent", "card", "fetch", "--url", "https://agents.example.com/a",
		"--auth-header-name", "Authorization", "--auth-header-stdin", "-o", "table")
	if res.Code != 9 || strings.Contains(res.Out+res.Stderr, "stdin-cred-Zq8xW3rT9vLm2") {
		t.Fatalf("fetch: exit %d; the stdin credential must be scrubbed from every stream", res.Code)
	}

	body, _ := fk.Bodies[0].(map[string]any)
	if body["authHeaderValue"] != credential || body["authHeaderName"] != "Authorization" {
		t.Fatalf("fetch body keys = %v", reflect.ValueOf(body).MapKeys())
	}

	for _, args := range [][]string{
		{"--url", "ftp://agents.example.com"}, {"--url", "https://u:p@agents.example.com"}, {"--url", "https://agents.example.com", "--auth-header-stdin"},
		{},
	} {
		fk = kt.New()
		if res := kt.Run(t, fk, kt.Opts{}, append([]string{"agent", "card", "fetch"}, args...)...); res.Code != 2 || len(fk.Calls()) != 0 {
			t.Fatalf("fetch %v: exit %d, calls %v", args, res.Code, fk.Calls())
		}
	}
}

// K5b.6 / O-7: the three documented 502 codes keep exit 9; only
// fetch_failed stays retryable, auth_required is not (it needs a credential),
// and each names what to do.
func TestCardFetchErrorsNameTheCause(t *testing.T) {
	for code, want := range map[string]struct {
		hint      string
		retryable bool
	}{
		"agent.card.auth_required": {"--auth-header-stdin", false},
		"agent.card.fetch_failed":  {"not public", true},
		"agent.card.invalid":       {"not an A2A agent card", false},
	} {
		status := 502
		if code == "agent.card.invalid" {
			status = 400
		}

		fk := kt.New().On("POST", agents+"/_fetchCard", kt.Status(status, `{"code":"`+code+`","message":"x"}`))

		res := kt.Run(t, fk, kt.Opts{}, "agent", "card", "fetch", "--url", "https://agents.example.com/a")

		var env struct {
			Error struct {
				Hint      string `json:"hint"`
				Retryable bool   `json:"retryable"`
				Technical string `json:"technicalCode"`
			} `json:"error"`
		}

		if err := json.Unmarshal([]byte(res.Stderr), &env); err != nil {
			t.Fatalf("%s: stderr is not the envelope: %q", code, res.Stderr)
		}

		if env.Error.Technical != code || env.Error.Retryable != want.retryable || !strings.Contains(env.Error.Hint, want.hint) {
			t.Errorf("%s: exit %d, envelope %+v", code, res.Code, env.Error)
		}
	}
}

// --- identity ---

func TestIdentityLinkUnlink(t *testing.T) {
	bound := `{"source":"EXTERNAL_PROVIDER","clientId":"c-1","provider":{"id":"idp-1"},"application":{"id":"app-1","name":"x"}}`

	kt.CheckFlow(t, kt.Flow{
		Name: "identity link", Args: []string{"agent", "identity", "link", "a1", "--provider", "idp-1", "--client-id", "c-1"},
		Setup: func() *kt.Fake {
			return kt.New().On("GET", agents+"/a1/identity", kt.NoContent(), kt.OK(bound)).On("POST", agents+"/a1/identity", kt.OK(bound))
		},
		WantMutating: []string{"POST " + agents + "/a1/identity"}, WantStatus: "linked",
	})

	kt.CheckFlow(t, kt.Flow{
		Name: "identity link-am", Args: []string{"agent", "identity", "link-am", "a1", "--identity-id", "am-1"},
		Setup: func() *kt.Fake {
			return kt.New().On("GET", agents+"/a1/identity", kt.NoContent(), kt.OK(bound)).
				On("POST", agents+"/a1/identity/access-management/_link", kt.OK(bound))
		},
		WantMutating: []string{"POST " + agents + "/a1/identity/access-management/_link"}, WantStatus: "linked",
	})

	kt.CheckFlow(t, kt.Flow{
		Name: "identity unlink", Dangerous: true, Args: []string{"agent", "identity", "unlink", "a1"},
		Setup: func() *kt.Fake {
			return kt.New().On("GET", agents+"/a1/identity", kt.OK(bound), kt.NoContent()).On("DELETE", agents+"/a1/identity", kt.OK(""))
		},
		WantMutating: []string{"DELETE " + agents + "/a1/identity"}, WantStatus: "unlinked",
	})

	fk := kt.New().On("GET", agents+"/a1/identity", kt.OK(bound))
	if res := kt.Run(t, fk, kt.Opts{}, "agent", "identity", "link", "a1", "--provider", "p", "--client-id", "c"); res.Code != 6 || len(fk.Mutating()) != 0 {
		t.Fatalf("link of a bound agent: exit %d, mutating %v", res.Code, fk.Mutating())
	}

	// The same binding again is a no-op (the server would answer 409
	// agent.identity.exists, WP5-R3); another client of the provider is not.
	for _, c := range []struct {
		args []string
		want int
	}{
		{[]string{"link", "a1", "--provider", "idp-1", "--client-id", "c-1"}, 0},
		{[]string{"link", "a1", "--provider", "idp-1", "--client-id", "c-2"}, 6},
		{[]string{"link", "a1", "--provider", "idp-2", "--client-id", "c-1"}, 6},
		{[]string{"link-am", "a1", "--identity-id", "am-1"}, 6},
	} {
		fk = kt.New().On("GET", agents+"/a1/identity", kt.OK(bound))

		res := kt.Run(t, fk, kt.Opts{}, append([]string{"agent", "identity"}, c.args...)...)
		if res.Code != c.want || len(fk.Mutating()) != 0 {
			t.Fatalf("%v on an agent bound to idp-1/c-1: exit %d, mutating %v; want %d and none", c.args, res.Code, fk.Mutating(), c.want)
		}

		if c.want == 0 && kt.Doc(t, res.Out)["status"] != "unchanged" {
			t.Fatalf("same link: %s", res.Out)
		}
	}

	amIdentity := func(client, identityID string) string {
		return kt.Sprintf(`{"source":"ACCESS_MANAGEMENT","accessManagementClient":%q,"accessManagementIdentityId":%q,"clientId":"cid","application":{"id":"app-1"}}`, client, identityID)
	}

	for _, c := range []struct {
		identity string
		want     int
	}{
		{amIdentity("LINKED", "am-1"), 0},
		{amIdentity("LINKED", "am-2"), 6},
		{amIdentity("CREATED", "am-1"), 6}, // create-am's client: its unlink deletes it, not the same binding
	} {
		fk = kt.New().On("GET", agents+"/a1/identity", kt.OK(c.identity))
		if res := kt.Run(t, fk, kt.Opts{}, "agent", "identity", "link-am", "a1", "--identity-id", "am-1"); res.Code != c.want || len(fk.Mutating()) != 0 {
			t.Fatalf("link-am am-1 on %s: exit %d, mutating %v; want %d and none", c.identity, res.Code, fk.Mutating(), c.want)
		}
	}

	fk = kt.New().On("GET", agents+"/a1/identity", kt.NoContent())
	if res := kt.Run(t, fk, kt.Opts{}, "agent", "identity", "unlink", "a1"); res.Err != nil || len(fk.Mutating()) != 0 {
		t.Fatalf("unlink of an unbound agent: err %v, mutating %v", res.Err, fk.Mutating())
	}

	fk = kt.New()
	if res := kt.Run(t, fk, kt.Opts{}, "agent", "identity", "link", "a1", "--provider", "p"); res.Code != 2 || len(fk.Calls()) != 0 {
		t.Fatalf("link without --client-id: exit %d, calls %v", res.Code, fk.Calls())
	}
}

const amSecret = "synthetic-am-client-secret-Zq8xW3rT9vLm2"

func createAMFake(answer string) func() *kt.Fake {
	identity := `{"source":"ACCESS_MANAGEMENT","accessManagementClient":"CREATED","clientId":"cid-1","application":{"id":"app-1","name":"a1"}}`

	return func() *kt.Fake {
		return kt.New().
			On("GET", agents+"/a1/identity", kt.NoContent(), kt.OK(identity)).
			On("POST", agents+"/a1/identity/access-management", kt.Status(201, answer))
	}
}

// create-am (07 P1b-6): W + securityRelevant; the one-time client secret
// goes only to --secret-file (0600) and never to a stream; the identity is
// read back.
func TestIdentityCreateAMWritesTheSecretOnlyToTheFile(t *testing.T) {
	out := filepath.Join(t.TempDir(), "agent.secret")
	answer := `{"identity":{"source":"ACCESS_MANAGEMENT","accessManagementClient":"CREATED","clientId":"cid-1"},"clientSecret":"` + amSecret + `"}`

	kt.CheckFlow(t, kt.Flow{
		Name: "identity create-am", Args: []string{"agent", "identity", "create-am", "a1", "--agent-type", "AUTONOMOUS", "--secret-file", out, "--force"},
		Setup:        createAMFake(answer),
		WantMutating: []string{"POST " + agents + "/a1/identity/access-management"},
		WantStatus:   "created",
	})

	data, err := os.ReadFile(out) //nolint:gosec // test file
	fi, _ := os.Stat(out)

	if err != nil || strings.TrimSpace(string(data)) != amSecret || fi.Mode().Perm() != 0o600 {
		t.Fatalf("secret file: err %v, mode %v", err, fi.Mode().Perm())
	}

	fresh := filepath.Join(t.TempDir(), "fresh.secret")
	fk := createAMFake(answer)()

	res := kt.Run(t, fk, kt.Opts{}, "agent", "identity", "create-am", "a1", "--agent-type", "AUTONOMOUS", "--secret-file", fresh, "-o", "yaml")
	if res.Err != nil || strings.Contains(res.Out+res.Stderr, amSecret) {
		t.Fatalf("create-am: exit %d; the secret must never reach a stream", res.Code)
	}

	body, _ := fk.Bodies[0].(map[string]any)
	if body["agentType"] != "AUTONOMOUS" || len(body) != 1 {
		t.Fatalf("create-am body = %v", body)
	}

	if !strings.Contains(res.Out, fresh) || !strings.Contains(res.Out, "ACCESS_MANAGEMENT") {
		t.Fatalf("create-am output names neither the file nor the source: %s", res.Out)
	}
}

// SEC-WP5C1-04: the confirm token of create-am binds --secret-file and
// --force (a plan note): a token minted for one file, or without --force,
// confirms no run that writes, or replaces, another file (exit 6, no POST,
// the files untouched); the same file and flags confirm.
func TestIdentityCreateAMTokenBindsTheSecretFile(t *testing.T) {
	dir := t.TempDir()
	planned := filepath.Join(dir, "planned.secret")
	other := filepath.Join(dir, "other.secret")
	existing := filepath.Join(dir, "existing.secret")

	if err := os.WriteFile(existing, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	answer := `{"identity":{"source":"ACCESS_MANAGEMENT","accessManagementClient":"CREATED","clientId":"cid-1"},"clientSecret":"` + amSecret + `"}`
	args := func(file string, extra ...string) []string {
		return append([]string{"agent", "identity", "create-am", "a1", "--agent-type", "AUTONOMOUS", "--secret-file", file}, extra...)
	}
	opts := kt.Opts{Protected: true}
	// The dry run and the confirmed run each read the identity before the
	// POST; the read-back after it finds the new one.
	fresh := func() *kt.Fake {
		return kt.New().
			On("GET", agents+"/a1/identity", kt.NoContent(), kt.NoContent(), kt.OK(`{"source":"ACCESS_MANAGEMENT","accessManagementClient":"CREATED","clientId":"cid-1"}`)).
			On("POST", agents+"/a1/identity/access-management", kt.Status(201, answer))
	}

	for name, c := range map[string]struct{ plan, run []string }{
		"another file":             {args(planned), args(other)},
		"--force added":            {args(planned), args(planned, "--force")},
		"another file replaced":    {args(planned, "--force"), args(existing, "--force")},
		"no --secret-file in plan": {[]string{"agent", "identity", "create-am", "a1", "--agent-type", "AUTONOMOUS"}, args(other)},
	} {
		fk := fresh()
		token := kt.Token(t, fk, opts, c.plan...)

		res := kt.Run(t, fk, opts, append(c.run, "--confirm", token)...)
		if res.Code != 6 || len(fk.Mutating()) != 0 || !strings.Contains(res.Stderr, "token") {
			t.Fatalf("%s: exit %d, mutating %v: %v", name, res.Code, fk.Mutating(), res.Err)
		}

		for _, p := range []string{planned, other} {
			if _, err := os.Stat(p); err == nil {
				t.Fatalf("%s: %s was written", name, p)
			}
		}

		if data, _ := os.ReadFile(existing); string(data) != "keep" { //nolint:gosec // test file
			t.Fatalf("%s: the existing file changed", name)
		}
	}

	fk := fresh()
	if res := kt.Run(t, fk, opts, append(args(planned), "--confirm", kt.Token(t, fk, opts, args(planned)...))...); res.Err != nil || len(fk.Mutating()) != 1 {
		t.Fatalf("the planned file: exit %d: %v", res.Code, res.Err)
	}
}

func TestIdentityCreateAMRefusesBeforeAnyCall(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "a.secret")
	existing := filepath.Join(dir, "existing.secret")
	link := filepath.Join(dir, "link.secret")

	if err := os.WriteFile(existing, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(existing, link); err != nil {
		t.Fatal(err)
	}

	doc := func(content string) string {
		p := filepath.Join(t.TempDir(), "am.yaml")
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}

		return p
	}

	for _, c := range []struct {
		args []string
		code int
	}{
		{[]string{"--secret-file", out}, 2},                                           // no agent type
		{[]string{"--agent-type", "ROBOT", "--secret-file", out}, 2},                  // unknown agent type
		{[]string{"--agent-type", "AUTONOMOUS"}, 2},                                   // no --secret-file
		{[]string{"--agent-type", "AUTONOMOUS", "--secret-file", link, "--force"}, 2}, // a symbolic link, even with --force
		{[]string{"--agent-type", "AUTONOMOUS", "--secret-file", existing}, 6},        // an existing file without --force
		{[]string{"-f", doc("agentType: AUTONOMOUS\nclientSecret: mine\n"), "--secret-file", out}, 2},
		{[]string{"-f", doc("agentType: AUTONOMOUS\n"), "--agent-type", "AUTONOMOUS", "--secret-file", out}, 2},
		{[]string{"-f", doc("agentType: AUTONOMOUS\ncimdUrl: https://a.example.com/m\njwksUri: https://a.example.com/j\n"), "--secret-file", out}, 2},
	} {
		fk := createAMFake(`{}`)()

		res := kt.Run(t, fk, kt.Opts{}, append([]string{"agent", "identity", "create-am", "a1"}, c.args...)...)
		if res.Code != c.code || len(fk.Calls()) != 0 {
			t.Errorf("create-am %v: exit %d, calls %v; want exit %d and no call", c.args, res.Code, fk.Calls(), c.code)
		}
	}

	// An agent that already has an identity: exit 6, no POST.
	fk := kt.New().On("GET", agents+"/a1/identity", kt.OK(`{"source":"EXTERNAL_PROVIDER","clientId":"c"}`))
	if res := kt.Run(t, fk, kt.Opts{}, "agent", "identity", "create-am", "a1", "--agent-type", "AUTONOMOUS", "--secret-file", out); res.Code != 6 || len(fk.Mutating()) != 0 {
		t.Fatalf("create-am on a bound agent: exit %d, mutating %v", res.Code, fk.Mutating())
	}

	// A dry run needs no --secret-file.
	if res := kt.Run(t, createAMFake(`{}`)(), kt.Opts{}, "agent", "identity", "create-am", "a1", "--agent-type", "AUTONOMOUS", "--dry-run"); res.Err != nil {
		t.Fatalf("create-am --dry-run without --secret-file: exit %d", res.Code)
	}

	if _, err := os.Stat(out); err == nil {
		t.Fatal("a refused or dry run wrote the secret file")
	}
}

// A client that authenticates without a secret: created, nothing written.
func TestIdentityCreateAMWithoutASecretWritesNothing(t *testing.T) {
	out := filepath.Join(t.TempDir(), "none.secret")
	fk := createAMFake(`{"identity":{"source":"ACCESS_MANAGEMENT","accessManagementClient":"CREATED"}}`)()

	res := kt.Run(t, fk, kt.Opts{}, "agent", "identity", "create-am", "a1", "--agent-type", "AUTONOMOUS", "--secret-file", out)
	if res.Err != nil || kt.Doc(t, res.Out)["status"] != "created" {
		t.Fatalf("create-am: exit %d: %s", res.Code, res.Out)
	}

	if _, err := os.Stat(out); err == nil {
		t.Fatal("a secret file was written without a secret")
	}
}

// gctl-ro holds every wp5 read leaf and none of the writes (RO-1, 07 T8:
// card fetch is a write because the control plane makes an outbound call).
func TestReadOnlyTreeKeepsOnlyTheReads(t *testing.T) {
	for _, args := range [][]string{
		{"agent", "card", "fetch", "--url", "https://agents.example.com/a"}, {"agent", "stop", "a1"}, {"agent", "start", "a1"},
		{"agent", "create", "--source", "s", "--name", "n"}, {"agent", "retire", "a1"}, {"agent", "identity", "link", "a1"},
		{"catalog", "source", "test", "-f", "x"}, {"catalog", "source", "resync-models"}, {"catalog", "knowledge", "fetch-remote", "--uri", "https://docs.example.com"},
		{"a2a-proxy", "set-connection", "p", "-f", "x"}, {"a2a-proxy", "deploy", "p"}, {"a2a-proxy", "create"},
	} {
		fk := kt.New()
		if res := kt.Run(t, fk, kt.Opts{ReadOnly: true}, args...); res.Code != 2 || len(fk.Calls()) != 0 {
			t.Fatalf("gctl-ro %v: exit %d, calls %v; want the unknown-command usage error", args, res.Code, fk.Calls())
		}
	}

	fk := kt.New().On("GET", agents+"/a1/switch", kt.OK(switchJSON("RUNNING", "RUNNING")))
	if res := kt.Run(t, fk, kt.Opts{ReadOnly: true}, "agent", "switch", "a1"); res.Err != nil {
		t.Fatalf("gctl-ro agent switch: %v", res.Err)
	}
}

// A retired agent is read-only for good (live: PUT → 409 agent.retired):
// a change exits 6 before the PUT; a patch that changes nothing is still
// "unchanged".
func TestUpdateRefusesARetiredAgent(t *testing.T) {
	retired := `{"id":"a1","sourceId":"s-1","catalogState":"RETIRED","definition":{"name":"demo","description":"old"}}`
	setup := func() *kt.Fake {
		return kt.New().On("GET", agents+"/a1", kt.OK(retired)).On("PUT", agents+"/a1", kt.Status(409, `{"code":"agent.retired","message":"x"}`))
	}

	change := writeFile(t, "p.yaml", "definition:\n  description: new\n")
	for _, extra := range [][]string{nil, {"--dry-run"}} {
		fk := setup()

		res := kt.Run(t, fk, kt.Opts{}, append([]string{"agent", "update", "a1", "-f", change}, extra...)...)
		if res.Code != 6 || len(fk.Mutating()) != 0 || !strings.Contains(res.Stderr, "RETIRED") {
			t.Fatalf("update %v of a retired agent: exit %d, mutating %v, stderr %s", extra, res.Code, fk.Mutating(), res.Stderr)
		}
	}

	fk := setup()

	res := kt.Run(t, fk, kt.Opts{}, "agent", "update", "a1", "-f", writeFile(t, "same.yaml", "definition:\n  description: old\n"))
	if res.Err != nil || len(fk.Mutating()) != 0 || kt.Doc(t, res.Out)["status"] != "unchanged" {
		t.Fatalf("no-op update of a retired agent: err %v, mutating %v, out %s", res.Err, fk.Mutating(), res.Out)
	}
}

// The read leaves of the agent group that print one server document
// (switch, lineage, subscriptions, identity suggest): the Route, Output
// and Errors classes of 05 §4.2 on one table.
func TestDocumentReadLeavesRouteOutputAndErrors(t *testing.T) {
	suggestion := `{"clientId":"client-5","blueprintId":"bp-5","issuerUrl":"https://login.example.com/t/v2.0","provider":{"id":"idp-5","name":"t","issuerUrl":"https://login.example.com/t/v2.0"}}`
	leaves := []struct {
		name, route, body string
		args              []string
	}{
		{"switch", "/switch", switchJSON("RUNNING", "RUNNING"), []string{"agent", "switch"}},
		{"lineage", `/lineage\?from=1000&to=2000`, `{"nodes":[{"id":"agent:x","kind":"AGENT"}],"edges":[],"trafficKnown":true}`, []string{"agent", "lineage"}},
		{"subscriptions", "/gateway-subscriptions", `{"application":{"id":"app-1","name":"x"},"subscriptions":[{"id":"s1","status":"ACCEPTED","planId":"p1","proxy":{"id":"px","type":"MCP","name":"m","running":true,"models":[]}}]}`, []string{"agent", "subscriptions"}},
		{"suggest", "/identity/suggestion", suggestion, []string{"agent", "identity", "suggest"}},
	}

	// An id with ':' and '.' stays one path segment; one with '/' is refused
	// before any call (below).
	const id, escaped = "a:b.c", "a:b.c"

	for _, l := range leaves {
		args := append(append([]string{}, l.args...), id)
		if l.name == "lineage" {
			args = append(args, "--from", "1000", "--to", "2000")
		}

		checkDocumentLeaf(t, l.name, agents+"/"+escaped+l.route, l.body, "/agents/"+escaped+"/", args)
	}

	for _, l := range leaves {
		args := append(append([]string{}, l.args...), "a/b")
		if l.name == "lineage" {
			args = append(args, "--since", "1h")
		}

		fk := kt.New()

		res := kt.Run(t, fk, kt.Opts{}, args...)
		if res.Code != 2 || len(fk.Calls()) != 0 || !strings.Contains(res.Stderr, "invalid id") {
			t.Fatalf("%s of an id with '/': exit %d, calls %v, stderr %s; want 2 and none", l.name, res.Code, fk.Calls(), res.Stderr)
		}
	}

	// suggest on the 204 (no import, or the agent is bound): {} and a hint.
	fk := kt.New().On("GET", agents+"/a1/identity/suggestion", kt.NoContent())
	if res := kt.Run(t, fk, kt.Opts{}, "agent", "identity", "suggest", "a1"); res.Err != nil || strings.TrimSpace(res.Out) != "{}" || !strings.Contains(res.Stderr, "nothing to suggest") {
		t.Fatalf("suggest 204: err %v out %q stderr %q", res.Err, res.Out, res.Stderr)
	}
}

// checkDocumentLeaf runs one document read leaf (args) against route: json,
// yaml and the server document carry equal data, -o id prints nothing and
// warns (no id), -o table prints key lines, one GET on the escaped id, and
// each error status maps to its exit code with an error envelope.
func checkDocumentLeaf(t *testing.T, name, route, body, idSegment string, args []string) {
	t.Helper()

	setup := func() *kt.Fake { return kt.New().On("GET", route, kt.OK(body)) }

	j := kt.Run(t, setup(), kt.Opts{}, append(args, "-o", "json")...)
	y := kt.Run(t, setup(), kt.Opts{}, append(args, "-o", "yaml")...)

	if j.Err != nil || y.Err != nil {
		t.Fatalf("%s: json %v, yaml %v", name, j.Err, y.Err)
	}

	var fromJSON, fromYAML, want any
	if err := json.Unmarshal([]byte(j.Out), &fromJSON); err != nil {
		t.Fatalf("%s: %v", name, err)
	}

	if err := yaml.Unmarshal([]byte(y.Out), &fromYAML); err != nil {
		t.Fatalf("%s: %v", name, err)
	}

	_ = json.Unmarshal([]byte(body), &want)
	jb, _ := json.Marshal(fromJSON)
	yb, _ := json.Marshal(fromYAML)
	wb, _ := json.Marshal(want)

	if string(jb) != string(yb) || string(jb) != string(wb) {
		t.Fatalf("%s: json, yaml and the server document differ\n%s\n%s\n%s", name, jb, yb, wb)
	}

	if res := kt.Run(t, setup(), kt.Opts{}, append(args, "-o", "id")...); res.Err != nil || res.Out != "" || !strings.Contains(res.Stderr, "no printable id") {
		t.Fatalf("%s -o id: err %v out %q stderr %q", name, res.Err, res.Out, res.Stderr)
	}

	if res := kt.Run(t, setup(), kt.Opts{}, append(args, "-o", "table")...); res.Err != nil || !strings.Contains(res.Out, ": ") {
		t.Fatalf("%s -o table: err %v out %q", name, res.Err, res.Out)
	}

	fk := setup()
	kt.Run(t, fk, kt.Opts{}, args...)

	if calls := fk.Calls(); len(calls) != 1 || !strings.Contains(calls[0], idSegment) {
		t.Fatalf("%s: calls %v, want one GET on the escaped id", name, calls)
	}

	for status, code := range map[int]int{400: 7, 401: 3, 403: 4, 404: 5, 409: 6, 500: 9, 503: 9} {
		fk := kt.New().On("GET", route, kt.Status(status, `{"code":"x.y","message":"m"}`))

		res := kt.Run(t, fk, kt.Opts{}, args...)
		if res.Code != code || !strings.Contains(res.Stderr, `"error"`) {
			t.Fatalf("%s on HTTP %d: exit %d, want %d; stderr %s", name, status, res.Code, code, res.Stderr)
		}
	}
}

// The server's refusal of a write the leaf planned (a concurrent change
// between the read and the call) maps to the 05 §7.3 exit codes, for every
// W/D leaf of the catalog lifecycle, the kill switch and link-am.
func TestWriteRefusalsByTheServerMapToExitCodes(t *testing.T) {
	patch := writeFile(t, "p.yaml", "definition:\n  description: new\n")
	cases := []struct {
		name, method, route string
		setup               func(*kt.Fake)
		args                []string
	}{
		{"publish", "POST", "/a1/_publish", func(f *kt.Fake) { f.On("GET", agents+"/a1", kt.OK(agentJSON("a1", "REGISTERED", "RUNNING", true))) }, []string{"agent", "publish", "a1"}},
		{"unpublish", "POST", "/a1/_unpublish", func(f *kt.Fake) { f.On("GET", agents+"/a1", kt.OK(agentJSON("a1", "PUBLISHED", "RUNNING", true))) }, []string{"agent", "unpublish", "a1"}},
		{"retire", "POST", "/a1/_retire", func(f *kt.Fake) { f.On("GET", agents+"/a1", kt.OK(agentJSON("a1", "PUBLISHED", "RUNNING", true))) }, []string{"agent", "retire", "a1"}},
		{"stop", "POST", "/a1/_stop", func(f *kt.Fake) {
			f.On("GET", agents+"/a1", kt.OK(agentJSON("a1", "REGISTERED", "RUNNING", true))).On("GET", agents+"/a1/switch", kt.OK(switchJSON("RUNNING", "RUNNING")))
		}, []string{"agent", "stop", "a1"}},
		{"start", "POST", "/a1/_start", func(f *kt.Fake) { f.On("GET", agents+"/a1/switch", kt.OK(switchJSON("STOPPED", "STOPPED"))) }, []string{"agent", "start", "a1"}},
		{"update", "PUT", "/a1", func(f *kt.Fake) {
			f.On("GET", agents+"/a1", kt.OK(`{"id":"a1","sourceId":"s-1","catalogState":"REGISTERED","definition":{"name":"demo"}}`))
		}, []string{"agent", "update", "a1", "-f", patch}},
		{"link-am", "POST", "/a1/identity/access-management/_link", func(f *kt.Fake) { f.On("GET", agents+"/a1/identity", kt.NoContent()) }, []string{"agent", "identity", "link-am", "a1", "--identity-id", "am-1"}},
	}

	for _, c := range cases {
		for status, code := range map[int]int{400: 7, 404: 5, 409: 6, 503: 9} {
			setup := func() *kt.Fake {
				fk := kt.New()
				c.setup(fk)

				return fk.On(c.method, agents+c.route, kt.Status(status, `{"code":"agent.catalog_state.transition_not_allowed","message":"m"}`))
			}

			args := c.args
			if c.name == "retire" || c.name == "stop" || c.name == "start" {
				args = append(append([]string{}, c.args...), "--confirm", kt.Token(t, setup(), kt.Opts{}, c.args...))
			}

			fk := setup()

			res := kt.Run(t, fk, kt.Opts{}, args...)
			if res.Code != code || len(fk.Mutating()) != 1 {
				t.Fatalf("%s answered %d: exit %d, mutating %v; want %d after one write", c.name, status, res.Code, fk.Mutating(), code)
			}

			if env := kt.Doc(t, res.Stderr); env["error"] == nil {
				t.Fatalf("%s answered %d: no error envelope: %s", c.name, status, res.Stderr)
			}
		}
	}
}
