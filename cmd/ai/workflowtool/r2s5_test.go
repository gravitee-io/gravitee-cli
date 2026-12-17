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

	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

// Completion r2s5 (spike WP3-R2S5-1): sourceAuth is checked against the
// Arazzo document and the auth profiles before any write, a given entityId
// is sent the way AIM stores it, an update sends only what changes, and a
// create reads back every key it sent.

const (
	apID      = "4a2b3c4d-0000-4000-8000-0000000000d1"
	apMissing = "4a2b3c4d-0000-4000-8000-0000000000d9"
	apiOne    = "9f8e7d6c-0000-4000-8000-0000000000e1"
	srcDraft  = `{"arazzo":"1.1.0","sourceDescriptions":[{"name":"src","url":"apim://api/` + apiOne + `","type":"openapi"},` +
		`{"name":"ext","url":"https://example.com/openapi.json","type":"openapi"}]}`
)

// stored is a stored tool with the given keys over a DRAFT tool.
func stored(keys map[string]any) string {
	m := map[string]any{"id": wfID, "name": "onboard", "entityId": "workflow-tool.onboard", "status": "DRAFT",
		"draftArazzo": srcDraft, "sourceAuth": []any{}}
	for k, v := range keys {
		m[k] = v
	}

	b, _ := json.Marshal(m)

	return string(b)
}

func entry(ref, api, profile string) map[string]any {
	e := map[string]any{"sourceRef": ref, "apiEntityId": api}
	if profile != "" {
		e["authProfileId"] = profile
	}

	return e
}

func saFake(after string) *mcpclitest.Server {
	return mcpclitest.New().
		On("GET", aimP+"/workflow-tools", listOf(other)).
		On("GET", aimP+"/auth-profiles/"+apID, `{"id":"`+apID+`","name":"p","strategy":"BEARER"}`).
		On("GET", aimP+"/auth-profiles/"+apMissing, "!404").
		On("POST", aimP+"/workflow-tools", `{"id":"`+wfID+`"}`).
		On("GET", aimP+"/workflow-tools/"+wfID, after)
}

func createFile(t *testing.T, keys map[string]any) string {
	t.Helper()

	m := map[string]any{"name": "onboard", "draftArazzo": srcDraft}
	for k, v := range keys {
		m[k] = v
	}

	b, _ := json.Marshal(m)

	return writeFile(t, "c.json", string(b))
}

func TestCreateRefusesABadSourceAuthBeforeAnyWrite(t *testing.T) {
	for name, sa := range map[string]any{
		"not a list":         map[string]any{"sourceRef": "src"},
		"entry not object":   []any{"src"},
		"unknown key":        []any{map[string]any{"sourceRef": "src", "apiEntityId": apiOne, "token": "x"}},
		"no sourceRef":       []any{map[string]any{"apiEntityId": apiOne, "authProfileId": apID}},
		"blank apiEntityId":  []any{entry("src", " ", apID)},
		"no apiEntityId":     []any{map[string]any{"sourceRef": "src", "authProfileId": apID}},
		"number sourceRef":   []any{map[string]any{"sourceRef": 1, "apiEntityId": apiOne}},
		"profile not a uuid": []any{entry("src", apiOne, "not-a-uuid")},
		"empty profile":      []any{map[string]any{"sourceRef": "src", "apiEntityId": apiOne, "authProfileId": ""}},
		"source twice":       []any{entry("src", apiOne, apID), entry("src", apiOne, "")},
		"unknown source":     []any{entry("nosuch", apiOne, apID)},
		"missing profile":    []any{entry("src", apiOne, apMissing)},
	} {
		t.Run(name, func(t *testing.T) {
			s := saFake(stored(nil))
			err := s.Factory("json").Run(NewWorkflowToolCmd, "create", "-f", createFile(t, map[string]any{"sourceAuth": sa}), "--dry-run")

			if code := mcpclitest.Code(err); code != 2 || len(s.Mutating()) != 0 {
				t.Fatalf("exit %d, mutating %v", code, s.Mutating())
			}

			if name == "unknown source" && !strings.Contains(errText(err), "sourceAuth and draftArazzo together") {
				t.Fatalf("hint: %s", errText(err))
			}
		})
	}

	// --source-auth-file goes through the same checks.
	az := writeFile(t, "wf.json", srcDraft)
	sa := writeFile(t, "sa.json", `[{"sourceRef":"nosuch","apiEntityId":"`+apiOne+`","authProfileId":"`+apID+`"}]`)

	s := saFake(stored(nil))
	if code := mcpclitest.Code(s.Factory("json").Run(NewWorkflowToolCmd, "create", "--name", "onboard", "--arazzo-file", az, "--source-auth-file", sa)); code != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("--source-auth-file: exit %d", code)
	}

	// A failing profile read is not a refusal.
	s = saFake(stored(nil)).Fail("GET", aimP+"/auth-profiles/"+apID, 500, `{}`)
	if code := mcpclitest.Code(s.Factory("json").Run(NewWorkflowToolCmd, "create", "-f", createFile(t, map[string]any{"sourceAuth": []any{entry("src", apiOne, apID)}}))); code != 9 {
		t.Fatalf("500 on the profile: exit %d, want 9", code)
	}

	// An unparsable draft (the server judges it) skips the sourceRef check.
	s = saFake(stored(map[string]any{"draftArazzo": "arazzo: [", "sourceAuth": []any{entry("x", apiOne, apID)}}))
	if code := mcpclitest.Code(s.Factory("json").Run(NewWorkflowToolCmd, "create", "-f", createFile(t, map[string]any{"draftArazzo": "arazzo: [",
		"sourceAuth": []any{entry("x", apiOne, apID)}}))); code != 0 {
		t.Fatalf("unparsable draft: exit %d, want 0", code)
	}
}

func TestCreateWithSourceAuthPlansSendsAndReadsBack(t *testing.T) {
	sa := []any{entry("src", apiOne, apID), entry("ext", "other-api", "")}
	keys := map[string]any{"sourceAuth": sa, "description": "d1", "graphState": `{"v":1}`}
	file := createFile(t, keys)
	after := stored(keys)

	plan := mcpclitest.Plan(t, saFake(after), NewWorkflowToolCmd, "create", "-f", file)
	notes := strings.Join(plan.Notes, "\n")

	for _, want := range []string{"sourceAuth src: auth profile " + apID, "save each studio that serves the tool again",
		"sourceAuth ext: no authProfileId", "entityId: workflow-tool.onboard"} {
		if !strings.Contains(notes, want) {
			t.Fatalf("plan lacks %q:\n%s", want, notes)
		}
	}

	if strings.Contains(notes, "is not the API of the source") {
		t.Fatalf("an https source has no API to compare: %s", notes)
	}

	other := mcpclitest.Plan(t, saFake(after), NewWorkflowToolCmd, "create", "-f", createFile(t, map[string]any{"sourceAuth": []any{entry("src", "wrong", apID)}}))
	if !strings.Contains(strings.Join(other.Notes, "\n"), "apiEntityId wrong is not the API of the source ("+apiOne+")") {
		t.Fatalf("apiEntityId note: %v", other.Notes)
	}

	s := saFake(after)
	e := s.Factory("json")

	if err := e.Run(NewWorkflowToolCmd, "create", "-f", file); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s,
		"GET "+aimP+"/auth-profiles/"+apID,
		"GET "+aimP+"/workflow-tools?page=1&perPage=100",
		"POST "+aimP+"/workflow-tools",
		"GET "+aimP+"/workflow-tools/"+wfID)

	if b := s.Body(t, "POST", aimP+"/workflow-tools"); mcpclitest.Len(b["sourceAuth"]) != 2 || b["graphState"] != `{"v":1}` {
		t.Fatalf("body = %v", b)
	}

	for name, bad := range map[string]string{
		"sourceAuth dropped":  stored(map[string]any{"description": "d1", "graphState": `{"v":1}`}),
		"description other":   stored(map[string]any{"sourceAuth": sa, "description": "x", "graphState": `{"v":1}`}),
		"graphState missing":  stored(map[string]any{"sourceAuth": sa, "description": "d1"}),
		"not DRAFT":           stored(map[string]any{"sourceAuth": sa, "description": "d1", "graphState": `{"v":1}`, "status": "ACTIVE"}),
		"other entityId":      stored(map[string]any{"sourceAuth": sa, "description": "d1", "graphState": `{"v":1}`, "entityId": "workflow-tool.x"}),
		"draft not the sent":  stored(map[string]any{"sourceAuth": sa, "description": "d1", "graphState": `{"v":1}`, "draftArazzo": "arazzo: 1.1.0"}),
		"profile id replaced": stored(map[string]any{"sourceAuth": []any{entry("src", apiOne, apMissing), sa[1]}, "description": "d1", "graphState": `{"v":1}`}),
	} {
		t.Run(name, func(t *testing.T) {
			if code := mcpclitest.Code(saFake(bad).Factory("json").Run(NewWorkflowToolCmd, "create", "-f", file)); code != 6 {
				t.Fatalf("exit %d, want 6", code)
			}
		})
	}

	// A draft masked on the read cannot be compared: not a mismatch.
	masked := stored(map[string]any{"sourceAuth": sa, "description": "d1", "graphState": `{"v":1}`, "draftArazzo": "url: https://********@example.com"})
	if err := saFake(masked).Factory("json").Run(NewWorkflowToolCmd, "create", "-f", file); err != nil {
		t.Fatalf("masked draft: %v", err)
	}
}

func TestCreateSendsAGivenEntityIDTheWayAIMStoresIt(t *testing.T) {
	for given, tc := range map[string]struct{ send, stored string }{
		"workflow-tool.custom":     {"custom", "workflow-tool.custom"},
		"WORKFLOW-TOOL.Mixed Case": {"Mixed Case", "workflow-tool.mixed-case"},
		"plain.name":               {"plain.name", "workflow-tool.plain-name"},
		" workflow-tool.x ":        {"x", "workflow-tool.x"},
	} {
		t.Run(given, func(t *testing.T) {
			file := createFile(t, map[string]any{"entityId": given})
			after := stored(map[string]any{"entityId": tc.stored})

			plan := mcpclitest.Plan(t, saFake(after), NewWorkflowToolCmd, "create", "-f", file)
			if !strings.Contains(strings.Join(plan.Notes, "\n"), "entityId: "+tc.stored+" (the catalog tool becomes "+catalogEntity(tc.stored)) {
				t.Fatalf("plan: %v", plan.Notes)
			}

			s := saFake(after)
			if err := s.Factory("json").Run(NewWorkflowToolCmd, "create", "-f", file); err != nil {
				t.Fatal(err)
			}

			if b := s.Body(t, "POST", aimP+"/workflow-tools"); b["entityId"] != tc.send {
				t.Fatalf("sent entityId %v, want %s", b["entityId"], tc.send)
			}
		})
	}

	// What AIM did before the fix (the prefix kept and slugged again) is a
	// read-back mismatch.
	file := createFile(t, map[string]any{"entityId": "workflow-tool.custom"})
	if code := mcpclitest.Code(saFake(stored(map[string]any{"entityId": "workflow-tool.workflow-tool-custom"})).Factory("json").
		Run(NewWorkflowToolCmd, "create", "-f", file)); code != 6 {
		t.Fatalf("double prefix: exit %d, want 6", code)
	}

	// The clash check uses the stored form.
	s := saFake(stored(nil))
	if code := mcpclitest.Code(s.Factory("json").Run(NewWorkflowToolCmd, "create", "-f", createFile(t, map[string]any{"entityId": "Onboard Engineer"}))); code != 6 {
		t.Fatalf("clash on the stored form: exit %d, want 6", code)
	}

	for name, v := range map[string]any{"no slug left": "workflow-tool.--", "not a string": 12, "blank": " "} {
		s := saFake(stored(nil))
		if code := mcpclitest.Code(s.Factory("json").Run(NewWorkflowToolCmd, "create", "-f", createFile(t, map[string]any{"entityId": v}))); code != 2 || len(s.Calls()) != 0 {
			t.Errorf("%s: exit %d, calls %v", name, code, s.Calls())
		}
	}
}

func updFake(before string, after ...string) *mcpclitest.Server {
	return saFake(before).
		On("GET", aimP+"/workflow-tools/"+wfID, append([]string{before}, after...)...).
		On("PUT", aimP+"/workflow-tools/"+wfID, `{}`)
}

func TestUpdateSendsOnlyWhatChanges(t *testing.T) {
	cur := stored(map[string]any{"description": "d", "sourceAuth": []any{entry("src", apiOne, apID)}})

	// A get, edited and sent back: only the edit is sent; the entityId (which
	// would be prefixed again) and the sourceAuth (no profile read) are not.
	var doc map[string]any
	_ = json.Unmarshal([]byte(cur), &doc)
	doc["description"] = "d2"
	doc["createdAt"] = "2026-01-01T00:00:00Z"
	delete(doc, "status") // status is refused before any read (r1s5, PG-WP3-9)
	edited, _ := json.Marshal(doc)
	file := writeFile(t, "get.json", string(edited))

	s := updFake(cur, stored(map[string]any{"description": "d2", "sourceAuth": []any{entry("src", apiOne, apID)}}))
	e := s.Factory("json")

	if err := e.Run(NewWorkflowToolCmd, "update", wfID, "-f", file); err != nil {
		t.Fatal(err)
	}

	if b := s.Body(t, "PUT", aimP+"/workflow-tools/"+wfID); len(b) != 1 || b["description"] != "d2" {
		t.Fatalf("PUT body = %v", b)
	}

	mcpclitest.WantCalls(t, s,
		"GET "+aimP+"/workflow-tools/"+wfID,
		"PUT "+aimP+"/workflow-tools/"+wfID,
		"GET "+aimP+"/workflow-tools/"+wfID)

	// Sent back unchanged: no request at all.
	delete(doc, "description")
	same, _ := json.Marshal(doc)

	s = updFake(cur)
	if err := s.Factory("json").Run(NewWorkflowToolCmd, "update", wfID, "-f", writeFile(t, "same.json", string(same))); err != nil || len(s.Mutating()) != 0 {
		t.Fatalf("unchanged: %v, mutating %v", err, s.Mutating())
	}

	// A masked draft that did not change is not sent, so it is not refused.
	maskedCur := stored(map[string]any{"draftArazzo": "url: https://********@example.com"})
	s = updFake(maskedCur, stored(map[string]any{"draftArazzo": "url: https://********@example.com", "description": "n"}))

	if err := s.Factory("json").Run(NewWorkflowToolCmd, "update", wfID, "-f",
		writeFile(t, "m.json", `{"draftArazzo":"url: https://********@example.com","description":"n"}`)); err != nil {
		t.Fatalf("unchanged masked draft: %v", err)
	}

	// A changed masked value is still refused.
	s = updFake(maskedCur)
	if code := mcpclitest.Code(s.Factory("json").Run(NewWorkflowToolCmd, "update", wfID, "-f",
		writeFile(t, "m2.json", `{"draftArazzo":"url: https://********@other.example.com"}`))); code != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("changed masked draft: exit %d", code)
	}
}

func TestUpdateEntityIDIsSentWithoutItsPrefix(t *testing.T) {
	cur := stored(nil)
	file := writeFile(t, "e.json", `{"entityId":"workflow-tool.next"}`)

	plan := mcpclitest.Plan(t, updFake(stored(map[string]any{"publishedMcpToolId": itemID, "status": "ACTIVE"})), NewWorkflowToolCmd, "update", wfID, "-f", file)
	if !strings.Contains(strings.Join(plan.Notes, "\n"), "moves the catalog tool to mcp-tool.next") {
		t.Fatalf("plan: %v", plan.Notes)
	}

	s := updFake(cur, stored(map[string]any{"entityId": "workflow-tool.next"}))
	e := s.Factory("json")

	if err := e.Run(NewWorkflowToolCmd, "update", wfID, "-f", file); err != nil {
		t.Fatal(err)
	}

	if b := s.Body(t, "PUT", aimP+"/workflow-tools/"+wfID); b["entityId"] != "next" {
		t.Fatalf("PUT body = %v", b)
	}

	if a := mcpclitest.Action(t, e); a["entityId"] != "workflow-tool.next" {
		t.Fatalf("action = %v", a)
	}

	bad := updFake(cur, stored(map[string]any{"entityId": "workflow-tool.workflow-tool-next"}))
	if code := mcpclitest.Code(bad.Factory("json").Run(NewWorkflowToolCmd, "update", wfID, "-f", file)); code != 6 {
		t.Fatalf("double prefix: exit %d, want 6", code)
	}

	// The current entityId in another spelling is no change.
	for _, same := range []string{"onboard", "WORKFLOW-TOOL.Onboard", "workflow-tool.onboard"} {
		u := updFake(cur)
		if err := u.Factory("json").Run(NewWorkflowToolCmd, "update", wfID, "-f", writeFile(t, "s.json", `{"entityId":"`+same+`"}`)); err != nil || len(u.Mutating()) != 0 {
			t.Fatalf("%s: %v, mutating %v", same, err, u.Mutating())
		}
	}

	s = updFake(cur)
	if code := mcpclitest.Code(s.Factory("json").Run(NewWorkflowToolCmd, "update", wfID, "-f", writeFile(t, "n.json", `{"entityId":12}`))); code != 2 || len(s.Mutating()) != 0 {
		t.Fatalf("non-string entityId: exit %d", code)
	}
}

func TestUpdateChecksSourceAuthAgainstTheDraft(t *testing.T) {
	cur := stored(map[string]any{"sourceAuth": []any{entry("src", apiOne, apID)}})
	noSrc := `{"arazzo":"1.1.0","sourceDescriptions":[{"name":"other","url":"apim://api/x","type":"openapi"}]}`

	for name, tc := range map[string]struct {
		patch string
		code  int
		reads []string
	}{
		"unknown source":                {`{"sourceAuth":[{"sourceRef":"nosuch","apiEntityId":"a"}]}`, 2, nil},
		"missing profile":               {`{"sourceAuth":[{"sourceRef":"src","apiEntityId":"a","authProfileId":"` + apMissing + `"}]}`, 2, []string{apMissing}},
		"draft drops a referenced src":  {`{"draftArazzo":` + mustQuote(noSrc) + `}`, 2, nil},
		"draft and sourceAuth together": {`{"draftArazzo":` + mustQuote(noSrc) + `,"sourceAuth":[{"sourceRef":"other","apiEntityId":"x","authProfileId":"` + apID + `"}]}`, 0, []string{apID}},
		"sourceAuth emptied":            {`{"sourceAuth":[]}`, 0, nil},
	} {
		t.Run(name, func(t *testing.T) {
			s := updFake(cur)
			code := mcpclitest.Code(s.Factory("json").Run(NewWorkflowToolCmd, "update", wfID, "-f", writeFile(t, "p.json", tc.patch), "--dry-run"))

			if code != tc.code || len(s.Mutating()) != 0 {
				t.Fatalf("exit %d (want %d), mutating %v", code, tc.code, s.Mutating())
			}

			for _, id := range tc.reads {
				if !strings.Contains(strings.Join(s.Calls(), "\n"), "/auth-profiles/"+id) {
					t.Fatalf("profile %s not read: %v", id, s.Calls())
				}
			}
		})
	}

	// A draft change alone does not read the stored profiles again.
	draftOnly := updFake(cur)
	if err := draftOnly.Factory("json").Run(NewWorkflowToolCmd, "update", wfID, "-f", writeFile(t, "d.json", `{"draftArazzo":`+mustQuote(srcDraft+" ")+`}`), "--dry-run"); err != nil ||
		strings.Contains(strings.Join(draftOnly.Calls(), "\n"), "auth-profiles") {
		t.Fatalf("draft only: %v %v", err, draftOnly.Calls())
	}
}

func TestPublishNotesTheStudioCredentialCopy(t *testing.T) {
	with := stored(map[string]any{"sourceAuth": []any{entry("src", apiOne, apID)}})

	if p := mcpclitest.Plan(t, publishFake(with, with), NewWorkflowToolCmd, "publish", wfID); !strings.Contains(strings.Join(p.Notes, "\n"), "until it is saved again") {
		t.Fatalf("plan: %v", p.Notes)
	}

	without := stored(map[string]any{"sourceAuth": []any{entry("src", apiOne, "")}})
	if p := mcpclitest.Plan(t, publishFake(without, without), NewWorkflowToolCmd, "publish", wfID); strings.Contains(strings.Join(p.Notes, "\n"), "saved again") &&
		!strings.Contains(strings.Join(p.Notes, "\n"), "republish") {
		t.Fatalf("no profile, no copy note: %v", p.Notes)
	}
}

func TestArazzoSources(t *testing.T) {
	got, ok := arazzoSources(srcDraft)
	if !ok || got["src"] != apiOne || got["ext"] != "" || len(got) != 2 {
		t.Fatalf("%v %v", got, ok)
	}

	if _, ok := arazzoSources("arazzo: 1.1.0\nsourceDescriptions:\n  - name: y\n    url: apim://api/z\n"); !ok {
		t.Fatal("YAML draft")
	}

	for _, bad := range []string{"", "arazzo: [", "arazzo: 1.1.0", `{"sourceDescriptions":"x"}`} {
		if _, ok := arazzoSources(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
}

func mustQuote(s string) string {
	b, _ := json.Marshal(s)

	return string(b)
}
