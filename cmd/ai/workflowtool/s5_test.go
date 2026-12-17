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

package workflowtool

import (
	"encoding/json"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

// Completion r1s5 (spikes WP3-COMPL-17/18): the unit-test classes (route,
// refusal, read-back, errors, output) of the seven workflow-tool leaves.

const (
	otherID = "3c9e0d1a-0000-4000-8000-0000000000b2"
	itemID  = "5d0e1f2a-0000-4000-8000-0000000000c3"
)

// wfTool is a stored workflow tool; published sets status ACTIVE and the
// catalog tool id.
func wfTool(id, name, entityID string, published bool) string {
	m := map[string]any{"id": id, "name": name, "entityId": entityID, "status": "DRAFT", "description": "d",
		"draftArazzo": "arazzo: 1.1.0", "sourceAuth": []any{}}
	if published {
		m["status"], m["publishedMcpToolId"] = "ACTIVE", itemID
	}

	b, _ := json.Marshal(m)

	return string(b)
}

func listOf(tools ...string) string {
	return `{"data":[` + strings.Join(tools, ",") + `],"pagination":{"page":1,"perPage":100,"totalCount":` + itoa(len(tools)) + `}}`
}

// errText is the message, hint and details of a command error.
func errText(err error) string {
	e := clierr.Classify(err)
	d, _ := json.Marshal(e.Details)

	return e.Message + "\n" + e.Hint + "\n" + string(d)
}

func itoa(n int) string {
	b, _ := json.Marshal(n)

	return string(b)
}

var other = wfTool(otherID, "Onboard Engineer", "workflow-tool.onboard-engineer", false)

func TestLeafTiersAndFlags(t *testing.T) {
	root := NewWorkflowToolCmd(nil)

	for path, want := range map[string][2]string{
		"list": {cmdmeta.TierRead, cmdmeta.TierRead}, "get": {cmdmeta.TierRead, cmdmeta.TierRead},
		"validate": {cmdmeta.TierRead, cmdmeta.TierRead}, "create": {cmdmeta.TierWrite, cmdmeta.TierWrite},
		"update": {cmdmeta.TierWrite, cmdmeta.TierWrite}, "publish": {cmdmeta.TierWrite, cmdmeta.TierWrite},
		"delete": {cmdmeta.TierDangerous, cmdmeta.TierDangerous},
	} {
		c, _, err := root.Find([]string{path})
		if err != nil || cmdmeta.Tier(c) != want[0] || cmdmeta.MaxTierOf(c) != want[1] {
			t.Errorf("%s: tier %s/%s, want %v", path, cmdmeta.Tier(c), cmdmeta.MaxTierOf(c), want)
		}
	}

	publish, _, _ := root.Find([]string{"publish"})
	update, _, _ := root.Find([]string{"update"})

	if !cmdmeta.Describe(publish, false).SecurityRelevant || !cmdmeta.Describe(update, false).Idempotent {
		t.Fatal("publish must be security-relevant (T6) and update idempotent")
	}
}

func TestMalformedIDsAreRefusedWithoutACall(t *testing.T) {
	az := writeFile(t, "wf.yaml", "arazzo: 1.1.0\n")

	for _, args := range [][]string{
		{"get", "not-a-uuid"}, {"update", "w1", "--arazzo-file", az}, {"publish", "../x"}, {"delete", "w1"},
	} {
		s := mcpclitest.New()
		if code := mcpclitest.Code(s.Factory("json").Run(NewWorkflowToolCmd, args...)); code != 2 || len(s.Calls()) != 0 {
			t.Fatalf("%v: exit %d, calls %v", args, code, s.Calls())
		}
	}
}

func TestListRouteOutputsAndErrors(t *testing.T) {
	s := mcpclitest.New().On("GET", aimP+"/workflow-tools", listOf(other))

	for _, format := range []string{"json", "yaml", "table", "id"} {
		e := s.Factory(format)
		if err := e.Run(NewWorkflowToolCmd, "list", "--page", "2", "--per-page", "5"); err != nil || !strings.Contains(e.Out.String(), otherID) {
			t.Fatalf("-o %s: %v %s", format, err, e.Out.String())
		}
	}

	if c := s.Calls()[0]; c != "GET "+aimP+"/workflow-tools?page=2&perPage=5" {
		t.Fatalf("call = %s (AIM pages are 1-based, WP3-COMPL-17)", c)
	}

	for status, code := range map[int]int{401: 3, 403: 4, 500: 9} {
		s := mcpclitest.New().Fail("GET", aimP+"/workflow-tools", status, `{}`)
		if got := mcpclitest.Code(s.Factory("json").Run(NewWorkflowToolCmd, "list")); got != code {
			t.Errorf("%d: exit %d, want %d", status, got, code)
		}
	}
}

func TestGetRouteAndMissing(t *testing.T) {
	s := mcpclitest.New().On("GET", aimP+"/workflow-tools/"+wfID, wfTool(wfID, "onboard", "workflow-tool.onboard", true))
	e := s.Factory("table")

	if err := e.Run(NewWorkflowToolCmd, "get", wfID); err != nil || !strings.Contains(e.Out.String(), itemID) {
		t.Fatalf("get: %v %s", err, e.Out.String())
	}

	mcpclitest.WantCalls(t, s, "GET "+aimP+"/workflow-tools/"+wfID)

	if code := mcpclitest.Code(mcpclitest.New().Factory("json").Run(NewWorkflowToolCmd, "get", wfID)); code != 5 {
		t.Fatalf("missing: exit %d, want 5", code)
	}
}

func createFake() *mcpclitest.Server {
	return mcpclitest.New().
		On("GET", aimP+"/workflow-tools", listOf(other)).
		On("POST", aimP+"/workflow-tools", `{"id":"`+wfID+`"}`).
		On("GET", aimP+"/workflow-tools/"+wfID, wfTool(wfID, "onboard", "workflow-tool.onboard", false))
}

func TestCreateRouteNotesAndReadBack(t *testing.T) {
	az := writeFile(t, "wf.yaml", "arazzo: 1.1.0\n")
	args := []string{"create", "--name", "onboard", "--arazzo-file", az}

	plan := mcpclitest.Plan(t, createFake(), NewWorkflowToolCmd, args...)
	if notes := strings.Join(plan.Notes, "\n"); plan.Tier != "write" || !strings.Contains(notes, "entityId: workflow-tool.onboard") ||
		!strings.Contains(notes, "mcp-tool.onboard") {
		t.Fatalf("plan: %s %s", plan.Tier, notes)
	}

	s := createFake()
	e := s.Factory("json")

	if err := e.Run(NewWorkflowToolCmd, args...); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s,
		"GET "+aimP+"/workflow-tools?page=1&perPage=100",
		"POST "+aimP+"/workflow-tools",
		"GET "+aimP+"/workflow-tools/"+wfID)

	if a := mcpclitest.Action(t, e); a["status"] != "created" || a["entityId"] != "workflow-tool.onboard" {
		t.Fatalf("action = %v", a)
	}

	// The read-back names another tool: exit 6.
	bad := createFake().On("GET", aimP+"/workflow-tools/"+wfID, wfTool(wfID, "other", "workflow-tool.other", false))
	if code := mcpclitest.Code(bad.Factory("json").Run(NewWorkflowToolCmd, args...)); code != 6 {
		t.Fatalf("name read-back: exit %d, want 6", code)
	}

	for _, format := range []string{"yaml", "table", "id"} {
		e := createFake().Factory(format)
		if err := e.Run(NewWorkflowToolCmd, args...); err != nil || !strings.Contains(e.Out.String(), wfID) {
			t.Fatalf("-o %s: %v %s", format, err, e.Out.String())
		}
	}
}

func TestCreateRefusesATakenNameOrEntityIDBeforeAnyWrite(t *testing.T) {
	az := writeFile(t, "wf.yaml", "arazzo: 1.1.0\n")

	for name, args := range map[string][]string{
		"same name, other case":     {"create", "--name", "onboard engineer", "--arazzo-file", az},
		"same slug":                 {"create", "--name", " Onboard.Engineer ", "--arazzo-file", az},
		"explicit entityId (-f)":    {"create", "-f", writeFile(t, "c.json", `{"name":"x","entityId":"WORKFLOW-TOOL.ONBOARD-ENGINEER","draftArazzo":"arazzo: 1.1.0"}`)},
		"name only, entityId other": {"create", "-f", writeFile(t, "d.json", `{"name":"Onboard Engineer","entityId":"workflow-tool.fresh","draftArazzo":"arazzo: 1.1.0"}`)},
	} {
		t.Run(name, func(t *testing.T) {
			s := createFake()
			e := s.Factory("json")

			if code := mcpclitest.Code(e.Run(NewWorkflowToolCmd, args...)); code != 6 || len(s.Mutating()) != 0 {
				t.Fatalf("exit %d, mutating %v", code, s.Mutating())
			}

			if text := errText(e.Run(NewWorkflowToolCmd, args...)); !strings.Contains(text, otherID) {
				t.Fatalf("the refusal does not name the holder: %s", text)
			}
		})
	}

	// The server's 409 (a slug the CLI did not foresee) is exit 6 too.
	s := createFake().Fail("POST", aimP+"/workflow-tools", 409, `{"message":"exists","parameters":{"id":"x"}}`)
	if code := mcpclitest.Code(s.Factory("json").Run(NewWorkflowToolCmd, "create", "--name", "fresh", "--arazzo-file", az)); code != 6 {
		t.Fatalf("409: exit %d, want 6", code)
	}
}

func TestCreateRefusesBadBodiesWithoutACall(t *testing.T) {
	az := writeFile(t, "wf.yaml", "arazzo: 1.1.0\n")

	for name, args := range map[string][]string{
		"status":         {"create", "-f", writeFile(t, "a.json", `{"name":"x","status":"ACTIVE","draftArazzo":"arazzo: 1.1.0"}`)},
		"no draft":       {"create", "-f", writeFile(t, "b.json", `{"name":"x"}`)},
		"empty draft":    {"create", "-f", writeFile(t, "c.json", `{"name":"x","draftArazzo":" "}`)},
		"object draft":   {"create", "-f", writeFile(t, "d.json", `{"name":"x","draftArazzo":{"arazzo":"1.1.0"}}`)},
		"blank name":     {"create", "-f", writeFile(t, "e.json", `{"name":"  ","draftArazzo":"arazzo: 1.1.0"}`)},
		"-f and --name":  {"create", "-f", writeFile(t, "f.json", `{}`), "--name", "x"},
		"no arazzo file": {"create", "--name", "x"},
		"empty file":     {"create", "--name", "x", "--arazzo-file", writeFile(t, "g.yaml", "")},
		"masked":         {"create", "-f", writeFile(t, "h.json", `{"name":"x","draftArazzo":"arazzo: 1.1.0","credentials":{"apiKey":"********"}}`)},
		"name, no draft": {"create", "--arazzo-file", az},
	} {
		s := createFake()
		if code := mcpclitest.Code(s.Factory("json").Run(NewWorkflowToolCmd, args...)); code != 2 || len(s.Calls()) != 0 {
			t.Errorf("%s: exit %d, calls %v", name, code, s.Calls())
		}
	}

	for status, code := range map[int]int{400: 7, 500: 9} {
		s := createFake().Fail("POST", aimP+"/workflow-tools", status, `{}`)
		if got := mcpclitest.Code(s.Factory("json").Run(NewWorkflowToolCmd, "create", "--name", "fresh", "--arazzo-file", az)); got != code {
			t.Errorf("%d: exit %d, want %d", status, got, code)
		}
	}
}

func TestEntitySlug(t *testing.T) {
	for in, want := range map[string]string{
		"wfa": "workflow-tool.wfa", "WFA": "workflow-tool.wfa", "wf a": "workflow-tool.wf-a", "wf.a": "workflow-tool.wf-a",
		"wf_a": "workflow-tool.wf_a", "wfa ": "workflow-tool.wfa", "a  b": "workflow-tool.a-b", "a-.b": "workflow-tool.a-b",
	} {
		if got := entitySlug(in); got != want {
			t.Errorf("%q: %s, want %s", in, got, want)
		}
	}

	if catalogEntity("workflow-tool.x-y") != "mcp-tool.x-y" {
		t.Fatal("catalogEntity")
	}
}

func updateFake(published bool) *mcpclitest.Server {
	return mcpclitest.New().
		On("GET", aimP+"/workflow-tools", listOf(other, wfTool(wfID, "onboard", "workflow-tool.onboard", published))).
		On("GET", aimP+"/workflow-tools/"+wfID, wfTool(wfID, "onboard", "workflow-tool.onboard", published)).
		On("PUT", aimP+"/workflow-tools/"+wfID, `{}`)
}

func TestUpdateRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		body  string
		code  int
		calls bool
	}{
		"status ACTIVE":    {`{"status":"ACTIVE"}`, 2, false},
		"status DRAFT":     {`{"description":"x","status":"DRAFT"}`, 2, false},
		"empty draft":      {`{"draftArazzo":""}`, 2, false},
		"blank name":       {`{"name":" "}`, 2, false},
		"no updatable key": {`{"id":"x","createdAt":"y"}`, 2, true},
		"taken name":       {`{"name":"ONBOARD ENGINEER"}`, 6, true},
		"taken entityId":   {`{"entityId":"workflow-tool.onboard-engineer"}`, 6, true},
	} {
		t.Run(name, func(t *testing.T) {
			s := updateFake(false)
			code := mcpclitest.Code(s.Factory("json").Run(NewWorkflowToolCmd, "update", wfID, "-f", writeFile(t, "p.json", tc.body)))

			if code != tc.code || len(s.Mutating()) != 0 || (len(s.Calls()) != 0) != tc.calls {
				t.Fatalf("exit %d (want %d), calls %v", code, tc.code, s.Calls())
			}
		})
	}

	// Its own name in another case is not a clash with itself.
	s := updateFake(false).On("GET", aimP+"/workflow-tools/"+wfID, wfTool(wfID, "onboard", "workflow-tool.onboard", false), wfTool(wfID, "Onboard", "workflow-tool.onboard", false))
	if err := s.Factory("json").Run(NewWorkflowToolCmd, "update", wfID, "-f", writeFile(t, "q.json", `{"name":"Onboard"}`)); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateRouteNotesReadBackAndRerun(t *testing.T) {
	patch := writeFile(t, "p.json", `{"name":"onboard-2"}`)

	plan := mcpclitest.Plan(t, updateFake(true), NewWorkflowToolCmd, "update", wfID, "-f", patch)
	notes := strings.Join(plan.Notes, "\n")

	for _, want := range []string{"sends only name", "a rename keeps the entityId workflow-tool.onboard", "catalog tool " + itemID + " keeps the published version"} {
		if !strings.Contains(notes, want) {
			t.Fatalf("plan lacks %q:\n%s", want, notes)
		}
	}

	if plan := mcpclitest.Plan(t, updateFake(true), NewWorkflowToolCmd, "update", wfID, "-f", writeFile(t, "e.json", `{"entityId":"workflow-tool.next"}`)); !strings.Contains(strings.Join(plan.Notes, "\n"), "moves the catalog tool to mcp-tool.next") {
		t.Fatalf("entityId plan: %v", plan.Notes)
	}

	s := updateFake(true).On("GET", aimP+"/workflow-tools/"+wfID,
		wfTool(wfID, "onboard", "workflow-tool.onboard", true), wfTool(wfID, "onboard-2", "workflow-tool.onboard", true))
	e := s.Factory("json")

	if err := e.Run(NewWorkflowToolCmd, "update", wfID, "-f", patch); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s,
		"GET "+aimP+"/workflow-tools/"+wfID,
		"GET "+aimP+"/workflow-tools?page=1&perPage=100",
		"PUT "+aimP+"/workflow-tools/"+wfID,
		"GET "+aimP+"/workflow-tools/"+wfID)

	if a := mcpclitest.Action(t, e); a["status"] != "updated" || a["name"] != "onboard-2" {
		t.Fatalf("action = %v", a)
	}

	// Rerun: nothing changes, no list, no PUT.
	rerun := mcpclitest.New().On("GET", aimP+"/workflow-tools/"+wfID, wfTool(wfID, "onboard-2", "workflow-tool.onboard", true))
	if err := rerun.Factory("json").Run(NewWorkflowToolCmd, "update", wfID, "-f", patch); err != nil || len(rerun.Mutating()) != 0 || len(rerun.Calls()) != 1 {
		t.Fatalf("rerun: %v, calls %v", err, rerun.Calls())
	}

	for status, code := range map[int]int{400: 7, 403: 4, 500: 9} {
		s := updateFake(false).Fail("PUT", aimP+"/workflow-tools/"+wfID, status, `{}`)
		if got := mcpclitest.Code(s.Factory("json").Run(NewWorkflowToolCmd, "update", wfID, "-f", patch)); got != code {
			t.Errorf("%d: exit %d, want %d", status, got, code)
		}
	}

	if code := mcpclitest.Code(mcpclitest.New().Factory("json").Run(NewWorkflowToolCmd, "update", wfID, "-f", patch)); code != 5 {
		t.Fatalf("missing tool: exit %d, want 5", code)
	}
}

func TestValidateOutputsAndRefusals(t *testing.T) {
	az := writeFile(t, "wf.yaml", "arazzo: 1.1.0\n")

	for _, format := range []string{"yaml", "table"} {
		s := mcpclitest.New().On("POST", aimP+"/workflow-tools/validate", `{"valid":false,"issues":[{"path":"sourceDescriptions","message":"not apim"}]}`)
		e := s.Factory(format)

		if code := mcpclitest.Code(e.Run(NewWorkflowToolCmd, "validate", "-f", az)); code != 10 || !strings.Contains(e.Out.String(), "not apim") {
			t.Fatalf("-o %s: exit %d %s", format, code, e.Out.String())
		}

		mcpclitest.WantCalls(t, s, "POST "+aimP+"/workflow-tools/validate")
	}

	for name, args := range map[string][]string{
		"no file": {"validate"}, "empty file": {"validate", "-f", writeFile(t, "e.yaml", "")}, "missing": {"validate", "-f", "/nonexistent/x.yaml"},
	} {
		s := mcpclitest.New()
		if code := mcpclitest.Code(s.Factory("json").Run(NewWorkflowToolCmd, args...)); code != 2 || len(s.Calls()) != 0 {
			t.Errorf("%s: exit %d, calls %v", name, code, s.Calls())
		}
	}

	s := mcpclitest.New().Fail("POST", aimP+"/workflow-tools/validate", 400, `{"message":"bad"}`)
	if code := mcpclitest.Code(s.Factory("json").Run(NewWorkflowToolCmd, "validate", "-f", az)); code != 7 {
		t.Fatalf("400: exit %d, want 7", code)
	}
}

func publishFake(before, after string) *mcpclitest.Server {
	return mcpclitest.New().
		On("GET", aimP+"/workflow-tools/"+wfID, before, after).
		On("POST", aimP+"/workflow-tools/"+wfID+"/publish", `{"deployedToGateway":false,"mustBeResavedIn":[{"id":"st-1","name":"s","contextPath":"/s"}]}`).
		On("GET", aimP+"/catalog/items/"+itemID, `{"id":"`+itemID+`","kind":"mcp-tool"}`)
}

func TestPublishRouteNotesReadBackAndErrors(t *testing.T) {
	draft, active := wfTool(wfID, "onboard", "workflow-tool.onboard", false), wfTool(wfID, "onboard", "workflow-tool.onboard", true)

	if p := mcpclitest.Plan(t, publishFake(draft, active), NewWorkflowToolCmd, "publish", wfID); !strings.Contains(strings.Join(p.Notes, "\n"), "mints the catalog tool mcp-tool.onboard") {
		t.Fatalf("first publish plan: %v", p.Notes)
	}

	if p := mcpclitest.Plan(t, publishFake(active, active), NewWorkflowToolCmd, "publish", wfID); !strings.Contains(strings.Join(p.Notes, "\n"), "republish: refreshes the catalog tool "+itemID) {
		t.Fatalf("republish plan: %v", p.Notes)
	}

	// W: no token needed; a rerun publishes again (not idempotent by design).
	for range 2 {
		s := publishFake(draft, active)
		e := s.Factory("json")

		if err := e.Run(NewWorkflowToolCmd, "publish", wfID); err != nil {
			t.Fatal(err)
		}

		mcpclitest.WantCalls(t, s,
			"GET "+aimP+"/workflow-tools/"+wfID,
			"POST "+aimP+"/workflow-tools/"+wfID+"/publish",
			"GET "+aimP+"/workflow-tools/"+wfID,
			"GET "+aimP+"/catalog/items/"+itemID)

		a := mcpclitest.Action(t, e)
		if a["status"] != "published" || a["workflowStatus"] != "ACTIVE" || a["studiosToResave"] != float64(1) || !strings.Contains(e.Out.String(), "st-1") {
			t.Fatalf("action = %v", a)
		}
	}

	for name, tc := range map[string]struct {
		s    *mcpclitest.Server
		code int
	}{
		"invalid arazzo":   {publishFake(draft, draft).Fail("POST", aimP+"/workflow-tools/"+wfID+"/publish", 400, `{"message":"Workflow Arazzo is invalid"}`), 7},
		"still DRAFT":      {publishFake(draft, strings.Replace(active, `"ACTIVE"`, `"DRAFT"`, 1)), 6},
		"no catalog tool":  {publishFake(draft, active).Fail("GET", aimP+"/catalog/items/"+itemID, 404, `{}`), 6},
		"no published id":  {publishFake(draft, strings.Replace(draft, `"DRAFT"`, `"ACTIVE"`, 1)), 6},
		"403":              {publishFake(draft, active).Fail("POST", aimP+"/workflow-tools/"+wfID+"/publish", 403, `{}`), 4},
		"missing tool":     {mcpclitest.New(), 5},
		"500 catalog read": {publishFake(draft, active).Fail("GET", aimP+"/catalog/items/"+itemID, 500, `{}`), 9},
	} {
		err := tc.s.Factory("json").Run(NewWorkflowToolCmd, "publish", wfID)
		if code := mcpclitest.Code(err); code != tc.code {
			t.Errorf("%s: exit %d, want %d", name, code, tc.code)
		}

		if name == "invalid arazzo" && !strings.Contains(errText(err), "workflow-tool validate") {
			t.Errorf("the publish refusal has no validate hint: %s", errText(err))
		}
	}
}

func deleteFake() *mcpclitest.Server {
	return mcpclitest.New().
		On("GET", aimP+"/workflow-tools/"+wfID, wfTool(wfID, "onboard", "workflow-tool.onboard", true), "!404").
		On("DELETE", aimP+"/workflow-tools/"+wfID, ``).
		On("GET", aimP+"/catalog/items/"+itemID, "!404")
}

func TestDeleteRouteConflictReadBackAndRerun(t *testing.T) {
	plan := mcpclitest.Plan(t, deleteFake(), NewWorkflowToolCmd, "delete", wfID)
	if !strings.Contains(strings.Join(plan.Notes, "\n"), "mcp-tool.onboard") || plan.Tier != "dangerous" {
		t.Fatalf("plan: %v", plan.Notes)
	}

	s := deleteFake()
	e := s.Factory("json")

	if err := e.Run(NewWorkflowToolCmd, "delete", wfID, "--confirm", plan.ConfirmToken); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s,
		"GET "+aimP+"/workflow-tools/"+wfID,
		"DELETE "+aimP+"/workflow-tools/"+wfID,
		"GET "+aimP+"/workflow-tools/"+wfID,
		"GET "+aimP+"/catalog/items/"+itemID)

	if a := mcpclitest.Action(t, e); a["status"] != "deleted" || a["publishedMcpToolId"] != itemID {
		t.Fatalf("action = %v", a)
	}

	// Rerun: the tool is gone, exit 5 and no DELETE.
	rerun := mcpclitest.New()
	if code := mcpclitest.Code(rerun.Factory("json").Run(NewWorkflowToolCmd, "delete", wfID, "--confirm", plan.ConfirmToken)); code != 5 || len(rerun.Mutating()) != 0 {
		t.Fatalf("rerun: exit %d, mutating %v", code, rerun.Mutating())
	}

	// A studio serves the catalog tool: the server's 409 is exit 6 with a hint.
	served := deleteFake().Fail("DELETE", aimP+"/workflow-tools/"+wfID, 409, `{"message":"This tool is referenced by one or more MCP proxies and cannot be deleted.","parameters":{"id":"x"}}`)
	err := served.Factory("json").Run(NewWorkflowToolCmd, "delete", wfID, "--confirm", plan.ConfirmToken)

	if code := mcpclitest.Code(err); code != 6 || !strings.Contains(errText(err), "mcp-studio compose") {
		t.Fatalf("409: exit %d %s", code, errText(err))
	}

	// The catalog tool is still there after the delete: exit 6.
	left := deleteFake().On("GET", aimP+"/catalog/items/"+itemID, `{"id":"`+itemID+`"}`)
	if code := mcpclitest.Code(left.Factory("json").Run(NewWorkflowToolCmd, "delete", wfID, "--confirm", plan.ConfirmToken)); code != 6 {
		t.Fatalf("catalog tool left: exit %d, want 6", code)
	}

	for _, format := range []string{"yaml", "table", "id"} {
		e := deleteFake().Factory(format)
		if err := e.Run(NewWorkflowToolCmd, "delete", wfID, "--confirm", plan.ConfirmToken); err != nil || !strings.Contains(e.Out.String(), wfID) {
			t.Fatalf("-o %s: %v %s", format, err, e.Out.String())
		}
	}

	// A stale token (the tool changed since the plan) is exit 6, no write.
	changed := mcpclitest.New().On("GET", aimP+"/workflow-tools/"+wfID, wfTool(wfID, "onboard", "workflow-tool.onboard", false))
	if code := mcpclitest.Code(changed.Factory("json").Run(NewWorkflowToolCmd, "delete", wfID, "--confirm", plan.ConfirmToken)); code != 6 || len(changed.Mutating()) != 0 {
		t.Fatalf("stale token: exit %d, mutating %v", code, changed.Mutating())
	}
}
