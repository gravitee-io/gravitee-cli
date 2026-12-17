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
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

const (
	aimP = mcpclitest.AIM
	wfID = "3c9e0d1a-0000-4000-8000-0000000000a1"
)

func tool(status, published string) string {
	b, _ := json.Marshal(map[string]any{"id": wfID, "name": "onboard", "entityId": "workflow-tool.onboard", "status": status,
		"draftArazzo": "arazzo: 1.1.0", "sourceAuth": []any{}, "publishedMcpToolId": published, "description": "d",
		"credentials": map[string]any{"apiKey": "CANARY-WF-0001"}})

	return string(b)
}

const emptyList = `{"data":[],"pagination":{"page":1,"perPage":100,"totalCount":0}}`

func writeFile(t *testing.T, name, content string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

func TestListAndGet(t *testing.T) {
	s := mcpclitest.New().
		On("GET", aimP+"/workflow-tools", `{"data":[`+tool("DRAFT", "")+`],"pagination":{"page":1,"perPage":10,"totalCount":1}}`).
		On("GET", aimP+"/workflow-tools/"+wfID, tool("DRAFT", ""))

	for _, format := range []string{"json", "yaml", "table", "id"} {
		for _, args := range [][]string{{"list"}, {"get", wfID}} {
			e := s.Factory(format)
			if err := e.Run(NewWorkflowToolCmd, args...); err != nil {
				t.Fatal(err)
			}

			if strings.Contains(e.Out.String(), "CANARY-WF") {
				t.Fatalf("%v %s leaks", args, format)
			}

			if format == "id" && e.Out.String() != wfID+"\n" {
				t.Fatalf("-o id = %q", e.Out.String())
			}
		}
	}

	if c := s.Calls()[0]; c != "GET "+aimP+"/workflow-tools?page=1&perPage=10" {
		t.Fatalf("first call = %s", c)
	}
}

func TestCreateReadsTheArazzoFileAndReadsBack(t *testing.T) {
	// The read-back must show the draft sent (r2s5): the fake's tool holds it.
	az := writeFile(t, "wf.yaml", "arazzo: 1.1.0\n")
	s := mcpclitest.New().On("POST", aimP+"/workflow-tools", `{"id":"`+wfID+`"}`).On("GET", aimP+"/workflow-tools/"+wfID, tool("DRAFT", "")).
		On("GET", aimP+"/workflow-tools", emptyList)
	e := s.Factory("json")

	if err := e.Run(NewWorkflowToolCmd, "create", "--name", "onboard", "--arazzo-file", az, "--description", "d"); err != nil {
		t.Fatal(err)
	}

	if b := s.Body(t, "POST", aimP+"/workflow-tools"); b["name"] != "onboard" || !strings.HasPrefix(fmt.Sprint(b["draftArazzo"]), "arazzo: 1.1.0") {
		t.Fatalf("body = %v", b)
	}

	if a := mcpclitest.Action(t, e); a["workflowStatus"] != "DRAFT" || a["status"] != "created" {
		t.Fatalf("action = %v", a)
	}

	for _, args := range [][]string{{"create", "--name", "x"}, {"create", "--name", "x", "--arazzo-file", "/nonexistent/x.yaml"}} {
		s := mcpclitest.New()
		if code := mcpclitest.Code(s.Factory("json").Run(NewWorkflowToolCmd, args...)); code != 2 || len(s.Calls()) != 0 {
			t.Fatalf("%v exit = %d", args, code)
		}
	}
}

func TestUpdateSendsThePatchAndSkipsNoOps(t *testing.T) {
	s := mcpclitest.New().On("GET", aimP+"/workflow-tools/"+wfID, tool("DRAFT", ""), strings.Replace(tool("DRAFT", ""), `"d"`, `"d2"`, 1)).
		On("PUT", aimP+"/workflow-tools/"+wfID, `{}`)
	patch := writeFile(t, "p.json", `{"description":"d2"}`)

	if err := s.Factory("json").Run(NewWorkflowToolCmd, "update", wfID, "-f", patch); err != nil {
		t.Fatal(err)
	}

	// Only the patched key is sent: the PUT keeps the others (SB-WF-1), and
	// the redacted read-back is never written back (review SEC-WP3-02).
	if b := s.Body(t, "PUT", aimP+"/workflow-tools/"+wfID); len(b) != 1 || b["description"] != "d2" {
		t.Fatalf("PUT body = %v", b)
	}

	same := writeFile(t, "s.json", `{"description":"d"}`)
	s2 := mcpclitest.New().On("GET", aimP+"/workflow-tools/"+wfID, tool("DRAFT", ""))
	e := s2.Factory("json")

	if err := e.Run(NewWorkflowToolCmd, "update", wfID, "-f", same); err != nil || len(s2.Mutating()) != 0 || mcpclitest.Action(t, e)["status"] != "unchanged" {
		t.Fatalf("no-op: %v %v", err, s2.Mutating())
	}

	s3 := mcpclitest.New().On("GET", aimP+"/workflow-tools/"+wfID, tool("DRAFT", "")).On("PUT", aimP+"/workflow-tools/"+wfID, `{}`)
	if code := mcpclitest.Code(s3.Factory("json").Run(NewWorkflowToolCmd, "update", wfID, "-f", patch)); code != 6 {
		t.Fatalf("read-back mismatch exit = %d, want 6", code)
	}
}

func TestValidatePrintsTheResultAndExitsFindingsWhenInvalid(t *testing.T) {
	az := writeFile(t, "wf.yaml", "arazzo: 1.1.0\n")
	s := mcpclitest.New().On("POST", aimP+"/workflow-tools/validate", `{"valid":false,"issues":[{"path":"sourceDescriptions","message":"m"}]}`)
	e := s.Factory("json")

	if code := mcpclitest.Code(e.Run(NewWorkflowToolCmd, "validate", "-f", az)); code != 10 {
		t.Fatalf("exit = %d, want 10", code)
	}

	var v Validation
	if err := json.Unmarshal(e.Out.Bytes(), &v); err != nil || v.Valid {
		t.Fatalf("stdout = %s", e.Out.String())
	}

	s = mcpclitest.New().On("POST", aimP+"/workflow-tools/validate", `{"valid":true,"issues":[]}`)
	if err := s.Factory("json").Run(NewWorkflowToolCmd, "validate", "-f", az); err != nil {
		t.Fatal(err)
	}
}

func TestPublishIsSecurityRelevantAndReadsTheMintedTool(t *testing.T) {
	s := mcpclitest.New().
		On("GET", aimP+"/workflow-tools/"+wfID, tool("DRAFT", ""), tool("ACTIVE", "item-1")).
		On("POST", aimP+"/workflow-tools/"+wfID+"/publish", `{"deployedToGateway":false,"mustBeResavedIn":[{"id":"st"}]}`).
		On("GET", aimP+"/catalog/items/item-1", `{"id":"item-1","kind":"mcp-tool"}`)
	e := s.Factory("json")

	if err := e.Run(NewWorkflowToolCmd, "publish", wfID); err != nil {
		t.Fatal(err)
	}

	a := mcpclitest.Action(t, e)
	if a["publishedMcpToolId"] != "item-1" || a["studiosToResave"] != float64(1) || a["status"] != "published" {
		t.Fatalf("action = %v", a)
	}

	s2 := mcpclitest.New().On("GET", aimP+"/workflow-tools/"+wfID, tool("DRAFT", "")).On("POST", aimP+"/workflow-tools/"+wfID+"/publish", `{}`)
	if code := mcpclitest.Code(s2.Factory("json").Run(NewWorkflowToolCmd, "publish", wfID)); code != 6 {
		t.Fatalf("no minted tool exit = %d, want 6", code)
	}
}

func TestDeleteNamesTheCatalogToolAndNeedsAToken(t *testing.T) {
	s := mcpclitest.New().On("GET", aimP+"/workflow-tools/"+wfID, tool("ACTIVE", "item-1")).On("DELETE", aimP+"/workflow-tools/"+wfID, ``)

	if code := mcpclitest.Code(s.Factory("json").Run(NewWorkflowToolCmd, "delete", wfID)); code != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("exit = %d", code)
	}

	plan := mcpclitest.Plan(t, s, NewWorkflowToolCmd, "delete", wfID)
	if !strings.Contains(strings.Join(plan.Notes, " "), "item-1") || plan.Tier != "dangerous" {
		t.Fatalf("plan = %+v", plan)
	}

	s.On("GET", aimP+"/workflow-tools/"+wfID, tool("ACTIVE", "item-1"), "!404")

	if err := s.Factory("json").Run(NewWorkflowToolCmd, "delete", wfID, "--confirm", plan.ConfirmToken); err != nil {
		t.Fatal(err)
	}
}

// validate is a POST read (07 P1b-7): in gctl-ro the read-only guard refuses
// it with exit 4 until its non-persistence evidence enters the allow-list.
func TestValidateUnderTheReadOnlyGuardIsExit4(t *testing.T) {
	az := writeFile(t, "wf.yaml", "arazzo: 1.1.0\n")
	s := mcpclitest.New().On("POST", aimP+"/workflow-tools/validate", `{"valid":true,"issues":[]}`)
	e := s.Factory("json")
	e.F.Client = client.NewReadOnlyGuard(s.Rec, client.ROPostAllowList)

	if code := mcpclitest.Code(e.Run(NewWorkflowToolCmd, "validate", "-f", az)); code != 4 || len(s.Calls()) != 0 {
		t.Fatalf("exit = %d, calls %v", code, s.Calls())
	}
}

// Review SEC-WP3-02 (a): a credential in free text of the stored Arazzo
// reads back masked; an update of another key never sends it back.
func TestUpdateNeverWritesTheMaskedArazzoBack(t *testing.T) {
	stored := map[string]any{"id": wfID, "name": "onboard", "description": "d", "status": "DRAFT",
		"draftArazzo": "arazzo: 1.1.0\n# call with Authorization: Bearer 0123456789abcdef0123456789abcdef0123\n"}
	b, _ := json.Marshal(stored)
	after := strings.Replace(string(b), `"d"`, `"new"`, 1)

	s := mcpclitest.New().On("GET", aimP+"/workflow-tools/"+wfID, string(b), after).On("PUT", aimP+"/workflow-tools/"+wfID, `{}`)

	if err := s.Factory("json").Run(NewWorkflowToolCmd, "update", wfID, "-f", writeFile(t, "p.json", `{"description":"new"}`)); err != nil {
		t.Fatal(err)
	}

	put := s.Body(t, "PUT", aimP+"/workflow-tools/"+wfID)
	if _, ok := put["draftArazzo"]; ok || strings.Contains(fmt.Sprint(put), "********") {
		t.Fatalf("PUT body = %v", put)
	}

	masked := mcpclitest.New().On("GET", aimP+"/workflow-tools/"+wfID, string(b))
	if code := mcpclitest.Code(masked.Factory("json").Run(NewWorkflowToolCmd, "update", wfID, "-f",
		writeFile(t, "m.json", `{"sourceAuth":{"token":"********"}}`))); code != 2 || len(masked.Mutating()) != 0 {
		t.Fatalf("a masked file value: exit = %d", code)
	}
}
