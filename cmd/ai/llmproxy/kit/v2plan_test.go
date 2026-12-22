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

package kit_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
)

func planFactory(m *apim.MockService) *factory.Factory {
	f := &factory.Factory{}
	f.SetAPIMService(m)

	return f
}

func TestV2PlansByNameSkipsClosedPlans(t *testing.T) {
	f := planFactory(&apim.MockService{ListPlansFunc: func(string, apim.ListPlansParams) (*apim.PaginatedResponse, error) {
		return &apim.PaginatedResponse{Data: []json.RawMessage{
			json.RawMessage(`{"id":"p0","name":"gold","status":"CLOSED"}`), json.RawMessage(`{"id":"p1","name":"gold","status":"PUBLISHED"}`),
		}}, nil
	}})

	plans, err := kit.V2Plans(f, "a1")
	if err != nil || kit.Str(kit.V2PlanByName(plans, "gold"), "id") != "p1" || kit.V2PlanByName(plans, "silver") != nil {
		t.Fatalf("plans %v %v", plans, err)
	}

	f = planFactory(&apim.MockService{ListPlansFunc: func(string, apim.ListPlansParams) (*apim.PaginatedResponse, error) {
		return &apim.PaginatedResponse{Data: []json.RawMessage{json.RawMessage(`[]`)}}, nil
	}})
	if _, err = kit.V2Plans(f, "a1"); err == nil {
		t.Fatal("a plan that is not an object must fail")
	}

	f = planFactory(&apim.MockService{ListPlansFunc: func(string, apim.ListPlansParams) (*apim.PaginatedResponse, error) {
		return nil, errors.New("down")
	}})
	if _, err = kit.V2Plans(f, "a1"); err == nil {
		t.Fatal("a failed list must fail")
	}
}

func TestUpdateV2PlanSendsThePlanBackAsRead(t *testing.T) {
	var sent map[string]any

	stored := `{"id":"p1","name":"gold","security":{"type":"JWT","configuration":{"signature":"RSA_RS256","secret":"raw-stored-value"}}}`
	m := &apim.MockService{
		GetPlanFunc: func(string, string) (json.RawMessage, error) { return json.RawMessage(stored), nil },
		UpdatePlanFunc: func(_, _ string, b json.RawMessage) (json.RawMessage, error) {
			_ = json.Unmarshal(b, &sent)
			stored = string(b)

			return b, nil
		},
	}

	got, err := kit.UpdateV2Plan(planFactory(m), "a1", "p1", func(p map[string]any) { p["selectionRule"] = "{#x}" })
	if err != nil || got["selectionRule"] != "{#x}" || !strings.Contains(stored, "raw-stored-value") {
		t.Fatalf("got %v %v, sent %v", got, err, sent)
	}

	m.UpdatePlanFunc = func(string, string, json.RawMessage) (json.RawMessage, error) { return nil, errors.New("refused") }
	if _, err = kit.UpdateV2Plan(planFactory(m), "a1", "p1", func(map[string]any) {}); err == nil {
		t.Fatal("a refused PUT must fail")
	}

	m.GetPlanFunc = func(string, string) (json.RawMessage, error) { return json.RawMessage(`[]`), nil }
	if _, err = kit.UpdateV2Plan(planFactory(m), "a1", "p1", func(map[string]any) {}); err == nil {
		t.Fatal("a plan that is not an object must fail")
	}

	m.GetPlanFunc = func(string, string) (json.RawMessage, error) { return nil, errors.New("gone") }
	if _, err = kit.UpdateV2Plan(planFactory(m), "a1", "p1", func(map[string]any) {}); err == nil {
		t.Fatal("a failed read must fail")
	}
}

func TestApplySectionWritesOnlyADifferenceAndChecksIt(t *testing.T) {
	var put []byte

	want, _ := kit.NormalizeV4Flows(decode(t, `[{"name":"pep","selectors":[],"request":[{"name":"s","policy":"authz-pep","configuration":{"denyStatus":403}}],"response":[]}]`))

	sec, _ := kit.APIDefSection(apiDefFactory(storedDef, nil, &put), "a1", "flows")
	if wrote, err := kit.ApplySection(sec, want); wrote || err != nil {
		t.Fatalf("equal: wrote %t %v", wrote, err)
	}

	empty, _ := kit.NormalizeV4Flows(decode(t, `[]`))

	// The mock keeps serving the stored definition: the read-back differs.
	sec, _ = kit.APIDefSection(apiDefFactory(storedDef, nil, &put), "a1", "flows")
	if wrote, err := kit.ApplySection(sec, empty); !wrote || clierr.Classify(err).ExitCode() != 6 {
		t.Fatalf("mismatch: wrote %t %v", wrote, err)
	}

	sec, _ = kit.APIDefSection(apiDefFactory(storedDef, errors.New("refused"), &put), "a1", "flows")
	if _, err := kit.ApplySection(sec, empty); err == nil || clierr.Classify(err).ExitCode() == 6 {
		t.Fatalf("refused: %v", err)
	}

	sec, _ = kit.APIDefSection(apiDefFactory(`7`, nil, &put), "a1", "flows")
	if _, err := kit.ApplySection(sec, empty); err == nil {
		t.Fatal("a bad definition must fail")
	}
}

func TestNotStoredNamesTheParts(t *testing.T) {
	err := kit.NotStored("MCP proxy p1 was imported", "p1", []string{"api.flows", "plans[gold].flows"}, errors.New("boom"), "fix it")
	if err.ExitCode() != 6 || !strings.Contains(err.Message, "did not store api.flows, plans[gold].flows: boom") || err.Hint != "fix it" {
		t.Fatalf("%+v", err)
	}

	if d, _ := err.Details.(map[string]any); d["id"] != "p1" {
		t.Fatalf("details %v", err.Details)
	}

	if e := kit.NotStored("x", "p1", []string{"a"}, nil, ""); strings.Contains(e.Message, ": ") {
		t.Fatalf("no cause: %q", e.Message)
	}
}

func TestRepairV2PlanSetsThePathsAndChecksThem(t *testing.T) {
	stored := `{"id":"p1","security":{"type":"JWT","configuration":{"signature":"RSA_RS256"}}}`
	keep := true
	m := &apim.MockService{
		GetPlanFunc: func(string, string) (json.RawMessage, error) { return json.RawMessage(stored), nil },
		UpdatePlanFunc: func(_, _ string, b json.RawMessage) (json.RawMessage, error) {
			if keep {
				stored = string(b)
			}

			return b, nil
		},
	}

	want := map[string]any{"security": map[string]any{"configuration": map[string]any{"userClaim": "sub"}}, "selectionRule": "{#x}"}

	fixed, missing, err := kit.RepairV2Plan(planFactory(m), "a1", "p1", want, []string{"security.configuration.userClaim", "selectionRule", "tags.x"})
	if err != nil || len(fixed) != 2 || len(missing) != 1 || missing[0] != "tags.x" {
		t.Fatalf("fixed %v missing %v %v", fixed, missing, err)
	}

	if v, ok := kit.Lookup(map[string]any{"a": "x"}, "a.b"); ok || v != nil {
		t.Fatalf("lookup through a scalar: %v", v)
	}

	keep = false
	stored = `{"id":"p1"}`

	if _, missing, _ = kit.RepairV2Plan(planFactory(m), "a1", "p1", want, []string{"selectionRule"}); len(missing) != 1 {
		t.Fatalf("not kept: %v", missing)
	}

	m.UpdatePlanFunc = func(string, string, json.RawMessage) (json.RawMessage, error) { return nil, errors.New("refused") }
	if _, missing, err = kit.RepairV2Plan(planFactory(m), "a1", "p1", want, []string{"selectionRule"}); err == nil || len(missing) != 1 {
		t.Fatalf("refused: %v %v", missing, err)
	}
}

// The repair refuses a value that holds the redaction mask before any
// call: exit 2, nothing read or sent, every path reported missing.
func TestRepairV2PlanRefusesMaskedValues(t *testing.T) {
	calls := 0
	m := &apim.MockService{
		GetPlanFunc: func(string, string) (json.RawMessage, error) { calls++; return json.RawMessage(`{"id":"p1"}`), nil },
		UpdatePlanFunc: func(_, _ string, b json.RawMessage) (json.RawMessage, error) {
			calls++

			return b, nil
		},
	}

	want := map[string]any{"security": map[string]any{"configuration": map[string]any{
		"userClaim": "sub", "resolverParameter": "********", "nested": map[string]any{"k": "a********"},
	}}}
	paths := []string{"security.configuration.userClaim", "security.configuration.resolverParameter", "security.configuration.nested"}

	fixed, missing, err := kit.RepairV2Plan(planFactory(m), "a1", "p1", want, paths)
	if clierr.Classify(err).ExitCode() != 2 || !kit.RepairRefused(err) || calls != 0 || len(fixed) != 0 || len(missing) != 3 {
		t.Fatalf("fixed %v missing %v err %v calls %d", fixed, missing, err, calls)
	}

	msg := clierr.Classify(err).Message
	if !strings.Contains(msg, "resolverParameter") || !strings.Contains(msg, "nested") || strings.Contains(msg, "userClaim") {
		t.Fatalf("message %q", msg)
	}

	if kit.RepairRefused(errors.New("down")) || kit.RepairRefused(clierr.Usage("other")) {
		t.Fatal("only the masked-value refusal is a refusal")
	}
}
