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

package apply

import (
	"fmt"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/cmdmeta"
)

// FB-11: every plan and result item carries the manifest's name next to
// its hrid, so an approver can tell five ApiV4Definition items apart.
func TestPlanItemsCarryNameAndHrid(t *testing.T) {
	stack := newMemStack()
	e, _ := engineOn(stack)

	res := planOf(t, e, loadYAML(t, map[string]string{
		"a.yaml": "kind: ApiV4Definition\nhrid: a-1\nname: Orders API\n---\nkind: ApiV4Definition\nhrid: a-2\nname: \"Bad\\u0007Name\"\n" +
			"---\nkind: ApiV4Definition\nhrid: a-3\n",
	}))

	p, err := e.ConfirmPlan(res, "ai apply")
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]string{"a-1": "Orders API", "a-2": "BadName", "a-3": ""}

	for _, it := range p.Items {
		if it.Name != want[it.ID] {
			t.Fatalf("plan item %s name %q, want %q", it.ID, it.Name, want[it.ID])
		}
	}

	for _, it := range res.Items {
		if it.Name != want[it.Hrid] {
			t.Fatalf("result item %s name %q, want %q", it.Hrid, it.Name, want[it.Hrid])
		}
	}
}

const tierAPI = "kind: ApiV4Definition\nhrid: a-1\nname: Orders\nversion: \"%s\"\n" +
	"plans: [{hrid: p, name: p, security: {type: %s}, validation: AUTO}]\n"

func storedTierAPI(stack *memStack, version, security string) {
	stack.objects["apis/a-1"] = obj("id", "id-a-1", "hrid", "a-1", "name", "Orders", "version", version,
		"flows", []any{}, "properties", []any{}, "responseTemplates", obj(), "labels", []any{},
		"plans", []any{obj("hrid", "p", "name", "p", "security", obj("type", security), "validation", "AUTO", "flows", []any{})})
}

// FB-22 / FB-20 / FB-12: the tier follows what changes, and every
// escalation is a plan note naming the item and its trigger.
func TestTierIsDiffAwareAndEveryEscalationIsANote(t *testing.T) {
	cases := []struct {
		name, storedVersion, storedSec, version, sec string
		want                                         string
		note                                         string
	}{
		{"version only, API_KEY", "1.1.0", "API_KEY", "1.2.0", "API_KEY", cmdmeta.TierWrite, ""},
		{"version only, unchanged KEY_LESS", "1.1.0", "KEY_LESS", "1.2.0", "KEY_LESS", cmdmeta.TierWrite, ""},
		{"plan becomes KEY_LESS", "1.1.0", "API_KEY", "1.1.0", "KEY_LESS", cmdmeta.TierDangerous, "plan p is KEY_LESS"},
		{"plan security changes", "1.1.0", "API_KEY", "1.1.0", "JWT", cmdmeta.TierDangerous, "the update changes the plans"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stack := newMemStack()
			storedTierAPI(stack, tc.storedVersion, tc.storedSec)

			e, _ := engineOn(stack)
			res := planOf(t, e, loadYAML(t, map[string]string{"a.yaml": fmt.Sprintf(tierAPI, tc.version, tc.sec)}))

			it := res.Items[0]
			if it.Action != ActionUpdate || it.Tier != tc.want {
				t.Fatalf("%s tier %s reasons %v diff %+v", it.Action, it.Tier, it.TierReasons, it.Diff)
			}

			p, err := e.ConfirmPlan(res, "ai apply")
			if err != nil {
				t.Fatal(err)
			}

			notes := strings.Join(p.Notes, "\n")
			if tc.want == cmdmeta.TierWrite && strings.Contains(notes, "is dangerous") {
				t.Fatalf("write plan with an escalation note: %v", p.Notes)
			}

			if tc.note != "" && !strings.Contains(notes, "ApiV4Definition/a-1 (Orders) is dangerous: ") ||
				!strings.Contains(notes, tc.note) {
				t.Fatalf("notes %v, want %q", p.Notes, tc.note)
			}
		})
	}
}

// FB-12 (narrowed): creating a STARTED API stays write; a STOPPED one that
// the manifest starts is dangerous, with the note.
func TestStartedStateTiers(t *testing.T) {
	stack := newMemStack()
	e, _ := engineOn(stack)

	doc := "kind: ApiV4Definition\nhrid: s-1\nname: s\nstate: STARTED\n"
	if res := planOf(t, e, loadYAML(t, map[string]string{"a.yaml": doc})); res.Items[0].Tier != cmdmeta.TierWrite {
		t.Fatalf("create STARTED: %s %v", res.Items[0].Tier, res.Items[0].TierReasons)
	}

	stack.objects["apis/s-1"] = obj("id", "id-s-1", "hrid", "s-1", "name", "s", "state", "STOPPED")

	e2, _ := engineOn(stack)
	res := planOf(t, e2, loadYAML(t, map[string]string{"a.yaml": doc}))

	p, err := e2.ConfirmPlan(res, "ai apply")
	if err != nil {
		t.Fatal(err)
	}

	if res.Items[0].Tier != cmdmeta.TierDangerous || !strings.Contains(strings.Join(p.Notes, "\n"), "s-1 (s) is dangerous: state goes from STOPPED to STARTED") {
		t.Fatalf("restart: %s %v", res.Items[0].Tier, p.Notes)
	}
}

func TestAreaEscalationsAndNoteLabels(t *testing.T) {
	if r := areaEscalations("ApiV4Definition", ActionCreate, []Change{{Path: "/flows"}}); r != nil {
		t.Fatalf("a create escalated by area: %v", r)
	}

	r := areaEscalations("McpProxy", ActionUpdate, []Change{{Path: "/proxy/url"}, {Path: "/proxy/x"}, {Path: "/name"}})
	if len(r) != 1 || !strings.Contains(r[0], "upstream (first at /proxy/url)") {
		t.Fatalf("mcp proxy: %v", r)
	}

	if n := escalationNotes(&Item{Kind: "AuthzPolicy", Hrid: "p", Tier: cmdmeta.TierDangerous, Action: ActionCreate}); len(n) != 1 ||
		!strings.Contains(n[0], "AuthzPolicy/p is dangerous") {
		t.Fatalf("no-reason note: %v", n)
	}

	if n := escalationNotes(&Item{Kind: "X", Hrid: "p", Tier: cmdmeta.TierDangerous, Action: ActionNoop}); n != nil {
		t.Fatalf("noop note: %v", n)
	}
}
