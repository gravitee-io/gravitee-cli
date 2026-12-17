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
	"encoding/json"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/cmdmeta"
)

const ruleAPI = "kind: ApiV4Definition\nhrid: r-1\nname: r\nversion: \"1\"\n" +
	"plans: [{hrid: p, name: p, security: {type: KEY_LESS}, validation: AUTO}]\n"

// storedRuleAPI: the server's plan still holds the selection rule (and
// a number, and server-managed and empty fields) the manifest omits.
func storedRuleAPI(stack *memStack) {
	stack.objects["apis/r-1"] = obj("id", "id-r-1", "hrid", "r-1", "name", "r", "version", "1", "crossId", "x",
		"flows", []any{}, "properties", []any{}, "responseTemplates", obj(), "labels", []any{}, "description", "managed in the console",
		"analytics", obj("enabled", true, "sampling", obj("type", "COUNT", "value", "10")), "visibility", "PRIVATE",
		"plans", []any{obj("hrid", "p", "name", "p", "security", obj("type", "KEY_LESS"), "validation", "AUTO",
			"flows", []any{}, "status", "PUBLISHED", "id", "pid", "order", float64(1),
			"selectionRule", "{#request.headers['x-never'] != null}", "characteristics", []any{})})
}

// FB-26 (as the planner changed it): deleting a plan's selectionRule from
// the manifest is reported (APPLY-006, unmanaged paths, a note: the
// gateway still enforces it) without a write; --prune-fields resets it
// (TestPruneFieldsResetsTheOmittedFields), the diff shows it, and the plan
// is dangerous and says why.
func TestOmittedFieldsAreReportedAndPrunedOnRequest(t *testing.T) {
	stack := newMemStack()
	storedRuleAPI(stack)

	e, rec := engineOn(stack)
	res := planOf(t, e, loadYAML(t, map[string]string{"a.yaml": ruleAPI}))
	it := res.Items[0]

	if it.Action != ActionNoop {
		t.Fatalf("action %s diff %+v", it.Action, it.Diff)
	}

	// /analytics and /visibility are server defaults: not reported.
	if got := strings.Join(it.Unmanaged, ","); got != "/description,/plans/0/selectionRule" {
		t.Fatalf("unmanaged = %s", got)
	}

	if len(it.Lint) != 1 || it.Lint[0].Rule != "APPLY-006" || !strings.Contains(it.Lint[0].Message, "--prune-fields") {
		t.Fatalf("lint = %+v", it.Lint)
	}

	if notes := strings.Join(res.Notes, "\n"); !strings.Contains(notes, "/plans/0/selectionRule; the gateway still enforces") ||
		strings.Contains(notes, "/description") {
		t.Fatalf("notes = %v", res.Notes)
	}

	if m := mutating(rec); len(m) != 0 {
		t.Fatalf("planning wrote: %v", m)
	}
}

func TestPruneFieldsResetsTheOmittedFields(t *testing.T) {
	stack := newMemStack()
	storedRuleAPI(stack)

	e2, _ := engineOn(stack)
	e2.PruneFields = true
	res2 := planOf(t, e2, loadYAML(t, map[string]string{"a.yaml": ruleAPI}))
	it2 := res2.Items[0]

	paths := map[string]any{}
	for _, c := range it2.Diff {
		paths[c.Path] = c.To
	}

	if it2.Action != ActionUpdate || paths["/plans/0/selectionRule"] != "" || paths["/description"] != "" ||
		strings.Join(it2.Pruned, ",") != "/description,/plans/0/selectionRule" || len(it2.Unmanaged) != 0 {
		t.Fatalf("pruned plan: %s %+v pruned %v unmanaged %v", it2.Action, it2.Diff, it2.Pruned, it2.Unmanaged)
	}

	if it2.Tier != cmdmeta.TierDangerous || !strings.Contains(strings.Join(it2.TierReasons, "\n"), "--prune-fields resets 2 field(s)") {
		t.Fatalf("tier %s %v", it2.Tier, it2.TierReasons)
	}

	// The planned (and confirmed) body carries the reset.
	b, _ := json.Marshal(it2.body)
	if !strings.Contains(string(b), `"selectionRule":""`) || !strings.Contains(string(b), `"description":""`) ||
		strings.Contains(string(b), `"visibility"`) {
		t.Fatalf("pruned body = %s", b)
	}

	// Run it: the stack stores the reset; the next plan is a clean noop.
	e2.Run(res2, false)

	e3, _ := engineOn(stack)
	res3 := planOf(t, e3, loadYAML(t, map[string]string{"a.yaml": ruleAPI}))

	if res3.Items[0].Action != ActionNoop || len(res3.Items[0].Unmanaged) != 0 || len(res3.Notes) != 0 {
		t.Fatalf("after prune: %s %v %v", res3.Items[0].Action, res3.Items[0].Unmanaged, res3.Notes)
	}
}

// An update that keeps a security-relevant omitted field is dangerous.
func TestUpdateKeepingAnOmittedSelectionRuleIsDangerous(t *testing.T) {
	stack := newMemStack()
	storedRuleAPI(stack)

	e, _ := engineOn(stack)
	res := planOf(t, e, loadYAML(t, map[string]string{"a.yaml": strings.Replace(ruleAPI, `version: "1"`, `version: "2"`, 1)}))

	it := res.Items[0]
	if it.Action != ActionUpdate || it.Tier != cmdmeta.TierDangerous ||
		!strings.Contains(strings.Join(it.TierReasons, "\n"), "security-relevant field(s) the manifest omits: /plans/0/selectionRule") {
		t.Fatalf("%s %s %v", it.Action, it.Tier, it.TierReasons)
	}
}

func TestUnmanagedHelpers(t *testing.T) {
	// Nested declared maps and same-length lists are walked; other lists
	// are not; owned fields are skipped.
	got := unmanaged("ApiV4Definition",
		obj("endpointGroups", []any{obj("name", "g", "endpoints", []any{obj("name", "e")})}, "flows", []any{obj("name", "f")},
			"listeners", []any{obj("type", "HTTP")}),
		obj("endpointGroups", []any{obj("name", "g", "loadBalancer", obj("type", "RR"), "endpoints", []any{obj("name", "e", "weight", float64(2), "inherit", true)})},
			"flows", []any{obj("name", "f", "condition", "x")}, "listeners", []any{obj("type", "HTTP"), obj("type", "TCP")},
			"tags", []any{"a"}, "properties", []any{obj("k", "v")}))

	var paths []string
	for _, f := range got {
		paths = append(paths, f.Path)
	}

	want := "/endpointGroups/0/endpoints/0/inherit,/tags"
	if strings.Join(paths, ",") != want {
		t.Fatalf("paths = %v", paths)
	}
}

func TestUnmanagedShapesAndClasses(t *testing.T) {
	if unmanagedIn("x", obj("a", "b"), "/p") != nil || unmanagedIn([]any{1}, []any{1, 2}, "/p") != nil {
		t.Fatal("mismatched shapes walked")
	}

	for p, want := range map[string]bool{"/flows/0": true, "/steps": true, "/plans/0/security/configuration": true,
		"/plans/1/flows": true, "/x/condition": true, "/analytics": false, "/plans/0/tags": false,
		"/endpointGroups/0/sharedConfiguration/ssl/hostnameVerifier": true, "/endpointGroups/0/endpoints/0/configuration/trustAll": true,
		"/listeners/0/cors/allowOrigin": true, "/listeners/0/virtualHosts": true, "/listeners": true, "/listeners/0/paths": false,
		"/resources/0": true, "/resources": true, "/analytics/logging/content": true, "/analytics/tracing": false} {
		if securityRelevant(p) != want {
			t.Fatalf("securityRelevant(%s) != %v", p, want)
		}
	}

	for p, want := range map[string]bool{"/plans/3/type": true, "/plans/x/type": false, "/plans/0/type/x": false,
		"/visibility": true, "/plans/0/selectionRule": false} {
		if isServerDefault(p) != want {
			t.Fatalf("isServerDefault(%s) != %v", p, want)
		}
	}
}

func TestPruneAndPointerHelpers(t *testing.T) {
	if _, ok := resetValue(float64(3)); ok {
		t.Fatal("a number was pruned")
	}

	if out, changes, skipped := prune(obj("a", obj()), []field{{Path: "/a/n", Value: float64(1)}, {Path: "/a/s", Value: "v"},
		{Path: "/missing/x", Value: "v"}, {Path: "/b", Value: true}}); strings.Join(skipped, ",") != "/a/n,/missing/x,/b" ||
		len(changes) != 1 || out["b"] != nil {
		t.Fatalf("prune: %v %v %v", out, changes, skipped)
	}

	if pointerAt(obj("l", []any{"a"}), "/l/5") != nil || pointerAt(obj("l", []any{"a"}), "/l/x") != nil ||
		pointerAt(obj("s", "v"), "/s/t") != nil || pointerAt(obj("a/b", "v"), "/a~1b") != "v" {
		t.Fatal("pointerAt")
	}

	if atoiOr("", 7) != 7 || atoiOr("12", 0) != 12 {
		t.Fatal("atoiOr")
	}

	long := make([]string, 12)
	for i := range long {
		long[i] = "/p" + itoa(i)
	}

	if s := listPaths(long); !strings.HasSuffix(s, "and 2 more") {
		t.Fatalf("listPaths = %s", s)
	}

	if m := missing([]Change{{Path: "/a"}}, []Change{{Path: "/a"}, {Path: "/b"}}); len(m) != 1 || m[0].Path != "/b" {
		t.Fatalf("missing = %v", m)
	}

	if meaningful(false) || meaningful(float64(0)) || !meaningful(float64(1)) || meaningful("") {
		t.Fatal("meaningful")
	}
}

// SEC-3: a number, a true boolean and a required top-level field are never
// pruned; lists and maps become empty; deepCopy keeps a body it cannot copy.
func TestPruneResetValues(t *testing.T) {
	out, changes, skipped := prune(obj(), []field{{Path: "/b", Value: true}, {Path: "/listeners", Value: []any{obj("type", "HTTP")}},
		{Path: "/l", Value: []any{"x"}}, {Path: "/m", Value: obj("k", "v")}})

	l, _ := out["l"].([]any)
	m, _ := out["m"].(map[string]any)

	if strings.Join(skipped, ",") != "/b,/listeners" || len(changes) != 2 || out["listeners"] != nil || l == nil || len(l) != 0 ||
		m == nil || len(m) != 0 {
		t.Fatalf("prune: %v %v %v", out, changes, skipped)
	}

	if got := deepCopy(obj("f", func() {})); got["f"] == nil {
		t.Fatal("deepCopy dropped an uncopyable body")
	}
}

// SEC-3: a manifest that declares part of an endpoint group's SSL settings
// and omits hostnameVerifier (true on the server): the field is
// security-relevant, --prune-fields does not turn it off, and an omitted
// listeners list is reported but never pruned to [].
func TestPruneKeepsTrueBooleansAndRequiredFields(t *testing.T) {
	desired := obj("name", "a", "endpointGroups", []any{obj("name", "g", "sharedConfiguration", obj("ssl", obj("trustAll", false)))})
	current := obj("name", "a", "listeners", []any{obj("type", "HTTP", "paths", []any{obj("path", "/a")})},
		"endpointGroups", []any{obj("name", "g", "sharedConfiguration", obj("ssl", obj("trustAll", false, "hostnameVerifier", true)))})

	fields := unmanaged("ApiV4Definition", desired, current)

	var paths []string
	for _, f := range fields {
		paths = append(paths, f.Path)
	}

	if got := strings.Join(paths, ","); got != "/endpointGroups/0/sharedConfiguration/ssl/hostnameVerifier,/listeners" {
		t.Fatalf("unmanaged = %s", got)
	}

	if sec := securityPaths(paths); len(sec) != 2 {
		t.Fatalf("security-relevant = %v", sec)
	}

	out, changes, skipped := prune(desired, fields)
	if len(changes) != 0 || strings.Join(skipped, ",") != strings.Join(paths, ",") || out["listeners"] != nil {
		t.Fatalf("prune: %v %v %v", out, changes, skipped)
	}

	it := &Item{Action: ActionUpdate, Unmanaged: skipped}
	if r := unmanagedEscalations(it); len(r) != 1 || !strings.Contains(r[0], "hostnameVerifier") || strings.Contains(r[0], "FB-") {
		t.Fatalf("escalations = %v", r)
	}
}

// SEC-6: an update that changes resources, a listener's CORS settings or
// payload logging is dangerous like a plan, flow or endpoint change; other
// listener settings stay write. No reason cites an internal id.
func TestAreaEscalationsCoverResourcesCORSAndLogging(t *testing.T) {
	cases := map[string]string{
		"/resources/0/configuration/clientSecret": "resources",
		"/listeners/0/cors/allowOrigin/0":         "CORS settings",
		"/analytics/logging/content/payload":      "payload logging",
		"/endpointGroups/0/endpoints/0/target":    "endpoints",
		"/listeners/0/paths/0/path":               "",
		"/analytics/enabled":                      "",
		"/listeners/x/cors":                       "",
	}

	for path, want := range cases {
		r := areaEscalations("ApiV4Definition", ActionUpdate, []Change{{Path: path}, {Path: path + "/again"}})

		switch {
		case want == "" && len(r) != 0:
			t.Fatalf("%s escalated: %v", path, r)
		case want != "" && (len(r) != 1 || !strings.Contains(r[0], "changes the "+want+" (first at "+path+")") ||
			strings.Contains(r[0], "FB-")):
			t.Fatalf("%s: %v", path, r)
		}
	}

	if r := areaEscalations("McpProxy", ActionUpdate, []Change{{Path: "/proxy/url"}}); len(r) != 1 || !strings.Contains(r[0], "upstream") {
		t.Fatalf("mcp proxy: %v", r)
	}

	if r := areaEscalations("ApiV4Definition", ActionCreate, []Change{{Path: "/plans/0"}}); r != nil {
		t.Fatalf("a create escalated: %v", r)
	}
}
