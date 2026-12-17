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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/redact"
)

func obj(pairs ...any) map[string]any {
	m := map[string]any{}
	for i := 0; i+1 < len(pairs); i += 2 {
		k, _ := pairs[i].(string)
		m[k] = pairs[i+1]
	}

	return m
}

func TestSubset(t *testing.T) {
	cur := obj("name", "a", "extra", "server-filled", "n", float64(2), "flag", false,
		"list", []any{obj("k", "1", "x", "y"), obj("k", "2")}, "secret", redact.Mask, "enc", bulletMask)

	for name, tc := range map[string]struct {
		want    map[string]any
		changes int
	}{
		"equal subset":        {obj("name", "a", "n", float64(2), "list", []any{obj("k", "1"), obj("k", "2")}), 0},
		"server extras":       {obj("name", "a"), 0},
		"masked server value": {obj("secret", "anything", "enc", "x"), 0},
		"nil manifest value":  {obj("name", nil), 0},
		"empty vs absent":     {obj("absent", []any{}, "absentMap", map[string]any{}, "absentBool", false, "absentStr", ""), 0},
		"changed scalar":      {obj("name", "b"), 1},
		"type differs":        {obj("n", "2"), 1},
		"positional list":     {obj("list", []any{obj("k", "2"), obj("k", "1")}), 2},
		"list length":         {obj("list", []any{obj("k", "1")}), 1},
		"absent field set":    {obj("absent", "v"), 1},
	} {
		t.Run(name, func(t *testing.T) {
			if got := Subset(tc.want, cur); len(got) != tc.changes {
				t.Fatalf("changes = %+v, want %d", got, tc.changes)
			}
		})
	}
}

func TestMaskChanges(t *testing.T) {
	changes := MaskChanges([]Change{
		{Path: "/proxy/upstreamAuth/token", From: "old-secret-value", To: "new-secret-value"},
		{Path: "/credentials", From: nil, To: obj("token", "x")},
		{Path: "/name", From: "a", To: "Bearer abcdefghijklmnopqrstuvwxyz0123456789"},
		{Path: "/description", From: "plain", To: "plain2"},
	})

	if changes[0].From != redact.Mask || changes[0].To != redact.Mask || changes[1].From != nil || changes[1].To != redact.Mask {
		t.Fatalf("secret paths not masked: %+v", changes[:2])
	}

	if s, _ := changes[2].To.(string); strings.Contains(s, "abcdefghijklmnop") {
		t.Fatalf("a bearer value leaked: %q", s)
	}

	if changes[3].From != "plain" || changes[3].To != "plain2" {
		t.Fatalf("plain values changed: %+v", changes[3])
	}
}

func docOf(t *testing.T, yaml string) *Doc {
	t.Helper()

	set, err := Load([]string{"-"}, strings.NewReader(yaml))
	if err != nil {
		t.Fatal(err)
	}

	return set.Docs[0]
}

func pepStep() map[string]any {
	return obj("name", "authz", "policy", "authz-pep", "configuration", obj("mode", "a"))
}

// SEC-06: every security-reducing change plans as dangerous; the negative
// fixtures stay write.
func TestTierEscalations(t *testing.T) {
	flow := func(steps ...any) []any { return []any{obj("name", "f", "request", steps)} }

	for name, tc := range map[string]struct {
		doc     string
		action  string
		current map[string]any
		want    string
	}{
		"authz policy":      {"kind: AuthzPolicy\nhrid: p-1\n", ActionCreate, nil, cmdmeta.TierDangerous},
		"authz pdp":         {"kind: AuthzPdp\nhrid: p-1\n", ActionUpdate, obj(), cmdmeta.TierDangerous},
		"authz schema":      {"kind: AuthzSchema\nhrid: s-1\n", ActionCreate, nil, cmdmeta.TierDangerous},
		"group":             {"kind: Group\nhrid: g-1\n", ActionCreate, nil, cmdmeta.TierDangerous},
		"entity delete":     {"kind: AuthzEntity\nhrid: e-1\n", ActionDelete, obj(), cmdmeta.TierDangerous},
		"entity create":     {"kind: AuthzEntity\nhrid: e-1\n", ActionCreate, nil, cmdmeta.TierWrite},
		"edge config":       {"apiVersion: gctl.gravitee.io/v1alpha1\nkind: EdgeConfiguration\n", ActionUpdate, obj(), cmdmeta.TierDangerous},
		"fga off":           {"kind: McpProxy\nhrid: m-1\nstudio: {enableFGA: false}\n", ActionUpdate, obj("studio", obj("enableFGA", true)), cmdmeta.TierDangerous},
		"fga on":            {"kind: McpProxy\nhrid: m-1\nstudio: {enableFGA: true}\n", ActionUpdate, obj("studio", obj("enableFGA", false)), cmdmeta.TierWrite},
		"fga not declared":  {"kind: McpProxy\nhrid: m-1\nname: x\n", ActionUpdate, obj("studio", obj("enableFGA", true)), cmdmeta.TierDangerous},
		"pep removed":       {"kind: ApiV4Definition\nhrid: a-1\nflows: [{name: f, request: []}]\n", ActionUpdate, obj("flows", flow(pepStep())), cmdmeta.TierDangerous},
		"pep changed":       {"kind: ApiV4Definition\nhrid: a-1\nflows: [{name: f, request: [{name: authz, policy: authz-pep, configuration: {mode: b}}]}]\n", ActionUpdate, obj("flows", flow(pepStep())), cmdmeta.TierDangerous},
		"pep unchanged":     {"kind: ApiV4Definition\nhrid: a-1\nflows: [{name: f, request: [{name: authz, policy: authz-pep, configuration: {mode: a}}]}]\n", ActionUpdate, obj("flows", flow(pepStep())), cmdmeta.TierWrite},
		"spg pep removed":   {"kind: SharedPolicyGroup\nhrid: s-1\nsteps: []\n", ActionUpdate, obj("steps", []any{pepStep()}), cmdmeta.TierDangerous},
		"keyless plan":      {"kind: ApiV4Definition\nhrid: a-1\nplans: [{hrid: p, security: {type: KEY_LESS}}]\n", ActionCreate, nil, cmdmeta.TierDangerous},
		"security changed":  {"kind: ApiV4Definition\nhrid: a-1\nplans: [{hrid: p, security: {type: JWT}}]\n", ActionUpdate, obj("plans", []any{obj("hrid", "p", "security", obj("type", "API_KEY"))}), cmdmeta.TierDangerous},
		"api key plan":      {"kind: ApiV4Definition\nhrid: a-1\nplans: [{hrid: p, security: {type: API_KEY}}]\n", ActionUpdate, obj("plans", []any{obj("hrid", "p", "security", obj("type", "API_KEY"))}), cmdmeta.TierWrite},
		"provider conn":     {"apiVersion: gctl.gravitee.io/v1alpha1\nkind: Provider\nslug: p\nconnection: {targetUri: https://b.example.com}\n", ActionUpdate, obj("connection", obj("targetUri", "https://a.example.com")), cmdmeta.TierDangerous},
		"provider price 0":  {"apiVersion: gctl.gravitee.io/v1alpha1\nkind: Provider\nslug: p\nmodels: [{name: m, pricingOverride: {inputPer1M: 0, outputPer1M: 0}}]\n", ActionCreate, nil, cmdmeta.TierDangerous},
		"provider price":    {"apiVersion: gctl.gravitee.io/v1alpha1\nkind: Provider\nslug: p\nmodels: [{name: m, pricingOverride: {inputPer1M: 1, outputPer1M: 0}}]\n", ActionCreate, nil, cmdmeta.TierWrite},
		"guardrail off":     {"apiVersion: gctl.gravitee.io/v1alpha1\nkind: Guardrail\nname: g\npolicies: [{name: pii, enabled: false}]\n", ActionUpdate, obj("policies", []any{obj("name", "pii", "enabled", true)}), cmdmeta.TierDangerous},
		"guardrail removed": {"apiVersion: gctl.gravitee.io/v1alpha1\nkind: Guardrail\nname: g\npolicies: []\n", ActionUpdate, obj("policies", []any{obj("name", "pii", "enabled", true)}), cmdmeta.TierDangerous},
		"application":       {appYAML, ActionCreate, nil, cmdmeta.TierWrite},
	} {
		t.Run(name, func(t *testing.T) {
			d := docOf(t, tc.doc)

			got, reasons := tierOf(d, tc.action, tc.current, d.Body)
			if got != tc.want {
				t.Fatalf("tier = %s (%v), want %s", got, reasons, tc.want)
			}

			if got == cmdmeta.TierDangerous && len(reasons) == 0 {
				t.Fatal("a dangerous tier names no reason")
			}
		})
	}
}

func TestLintRules(t *testing.T) {
	clash := "kind: ApiV4Definition\nhrid: a-1\nendpointGroups: [{name: default, endpoints: [{name: default}]}]\n"
	if f := Lint(docOf(t, clash), LintOptions{}); len(f) != 1 || f[0].Rule != "APPLY-001" || f[0].Severity != SeverityError {
		t.Fatalf("APPLY-001: %+v", f)
	}

	literal := "kind: McpProxy\nhrid: m-1\nproxy: {upstreamAuth: {type: BEARER, token: literal-value-1234}}\n"
	if f := Lint(docOf(t, literal), LintOptions{}); len(f) != 1 || f[0].Severity != SeverityWarning {
		t.Fatalf("APPLY-005 warning: %+v", f)
	}

	if f := Lint(docOf(t, literal), LintOptions{Protected: true}); len(f) != 1 || f[0].Severity != SeverityError {
		t.Fatalf("APPLY-005 protected: %+v", f)
	}

	ref := "kind: McpProxy\nhrid: m-1\nproxy: {upstreamAuth: {type: BEARER, token: 'secret://kubernetes/x:token'}}\n"
	if f := Lint(docOf(t, ref), LintOptions{Protected: true}); len(f) != 0 {
		t.Fatalf("a secret:// reference is flagged: %+v", f)
	}

	inline := "apiVersion: gctl.gravitee.io/v1alpha1\nkind: AuthProfile\nname: c\ncredentials: {type: bearer, token: inline}\n"
	if f := Lint(docOf(t, inline), LintOptions{}); len(f) == 0 || f[0].Severity != SeverityError {
		t.Fatalf("inline reconcile secret accepted: %+v", f)
	}

	viaEnv := "apiVersion: gctl.gravitee.io/v1alpha1\nkind: AuthProfile\nname: c\ncredentials: {type: bearer, token: {valueFrom: {env: X}}}\n"
	if f := Lint(docOf(t, viaEnv), LintOptions{}); len(f) != 0 {
		t.Fatalf("valueFrom flagged: %+v", f)
	}
}

// A lint error stops the plan before any request (exit 7).
func TestPlanStopsOnLintErrorBeforeAnyCall(t *testing.T) {
	e, rec := engineOn(newMemStack())
	set, err := Load([]string{"-"}, strings.NewReader("kind: ApiV4Definition\nhrid: a-1\nendpointGroups: [{name: x, endpoints: [{name: x}]}]\n"))

	if err != nil {
		t.Fatal(err)
	}

	res := NewResult("ai apply", res0())
	if err := e.Plan(set, res); codeOf(err) != clierr.CodeInvalid {
		t.Fatalf("err = %v", err)
	}

	if len(rec.Calls()) != 0 {
		t.Fatalf("calls = %v", callStrings(rec))
	}
}

func TestOrderRefsAndCycles(t *testing.T) {
	ref := func(kind, name string) string {
		return "{valueFrom: {ref: {kind: " + kind + ", name: " + name + "}}}"
	}

	set, err := Load([]string{"-"}, strings.NewReader(
		"kind: Group\nhrid: g-1\nname: "+ref("Application", "a-1")+"\n---\n"+
			"kind: Application\nhrid: a-1\nname: a\n"))
	if err != nil {
		t.Fatal(err)
	}

	ordered, err := Order(set.Docs)
	if err != nil || ordered[0].Kind != "Application" {
		t.Fatalf("ref order: %v", err)
	}

	for name, doc := range map[string]string{
		"unresolved": "kind: Group\nhrid: g-1\nname: " + ref("Application", "nope") + "\n",
		"cycle": "kind: Group\nhrid: g-1\nname: " + ref("Application", "a-1") + "\n---\n" +
			"kind: Application\nhrid: a-1\nname: " + ref("Group", "g-1") + "\n",
		"self":      "kind: Group\nhrid: g-1\nname: " + ref("Group", "g-1") + "\n",
		"two-forms": "kind: Group\nhrid: g-1\nname: {valueFrom: {env: A, file: b}}\n",
	} {
		t.Run(name, func(t *testing.T) {
			s, err := Load([]string{"-"}, strings.NewReader(doc))
			if err != nil {
				t.Fatal(err)
			}

			if _, err := Order(s.Docs); codeOf(err) != clierr.CodeUsage {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestValueFromFileIsRegisteredAndRelative(t *testing.T) {
	t.Cleanup(redact.ResetKnown)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "token.txt"), []byte("file-secret-value-0001\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	doc := "apiVersion: gctl.gravitee.io/v1alpha1\nkind: AuthProfile\nname: c\nstrategy: BEARER\n" +
		"credentials: {type: bearer, token: {valueFrom: {file: token.txt}}}\n"
	if err := os.WriteFile(filepath.Join(dir, "a.yaml"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}

	set, err := Load([]string{dir}, nil)
	if err != nil {
		t.Fatal(err)
	}

	body, pending, err := resolve(set.Docs, set.Docs[0], Outputs{})
	if err != nil || len(pending) != 0 {
		t.Fatal(err)
	}

	creds, _ := body["credentials"].(map[string]any)
	if creds["token"] != "file-secret-value-0001" {
		t.Fatal("the file value was not read (trailing newline trimmed)")
	}

	if strings.Contains(redact.ScrubKnownString("file-secret-value-0001"), "file-secret") {
		t.Fatal("the file secret is not registered with the scrubber")
	}

	missing := strings.Replace(doc, "token.txt", "absent.txt", 1)
	s2, _ := Load([]string{"-"}, strings.NewReader(missing))

	if _, _, err := resolve(s2.Docs, s2.Docs[0], Outputs{}); codeOf(err) != clierr.CodeUsage {
		t.Fatalf("missing file: %v", err)
	}
}

// Review V-01, SR-WP6-01..04, 08, 09, 12: the security-reducing changes an
// Automation PUT makes through what a manifest leaves out, and the ones the
// first escalation table missed. Each is planned through Plan, as apply
// plans it, against a server that holds the current state.
func TestTierEscalationsOfOmittedAndMissedChanges(t *testing.T) {
	pepFlow := []any{obj("name", "f", "enabled", true, "request", []any{pepStep()})}
	apiCur := func(extra ...any) map[string]any {
		return obj(append([]any{"hrid", "a-1", "name", "a", "version", "1", "flows", pepFlow,
			"plans", []any{obj("hrid", "p", "name", "p", "security", obj("type", "API_KEY"), "status", "PUBLISHED")}}, extra...)...)
	}
	studioCur := func(fga, filter bool, state string) map[string]any {
		return obj("hrid", "m-1", "name", "m", "mode", "STUDIO", "state", state,
			"studio", obj("enableFGA", fga, "filterToolsList", filter, "tools", []any{obj("server", "s", "tool", "t")}),
			"plans", []any{obj("name", "p", "security", obj("type", "API_KEY"))})
	}

	for name, tc := range map[string]struct {
		manifest string
		key      string
		current  map[string]any
		want     string
	}{
		// V-01 / SR-04: flows and plans left out are replaced with nothing.
		"pep flows and plans omitted": {"kind: ApiV4Definition\nhrid: a-1\nname: a\nversion: \"2\"\n", "apis/a-1", apiCur(), cmdmeta.TierDangerous},
		"pep flow disabled": {"kind: ApiV4Definition\nhrid: a-1\nname: a\nversion: \"1\"\nflows: [{name: f, enabled: false, request: [{name: authz, policy: authz-pep, configuration: {mode: a}}]}]\nplans: [{hrid: p, name: p, security: {type: API_KEY}}]\n",
			"apis/a-1", apiCur(), cmdmeta.TierDangerous},
		"pep flow kept, version bumped": {"kind: ApiV4Definition\nhrid: a-1\nname: a\nversion: \"2\"\nflows: [{name: f, request: [{name: authz, policy: authz-pep, configuration: {mode: a}}]}]\nplans: [{hrid: p, name: p, security: {type: API_KEY}}]\n",
			"apis/a-1", apiCur(), cmdmeta.TierWrite},
		// SR-03: a dropped plan is closed and its subscriptions terminated.
		"plan dropped": {"kind: ApiV4Definition\nhrid: a-1\nname: a\nversion: \"1\"\nflows: [{name: f, request: [{name: authz, policy: authz-pep, configuration: {mode: a}}]}]\nplans: [{hrid: q, name: q, security: {type: API_KEY}}]\n",
			"apis/a-1", apiCur(), cmdmeta.TierDangerous},
		// SR-01: a studio without enableFGA / filterToolsList turns them off.
		"studio fga omitted": {"kind: McpProxy\nhrid: m-1\nname: m\nmode: STUDIO\nstate: STARTED\nstudio: {filterToolsList: false, tools: [{server: s, tool: t}]}\nplans: [{name: p, security: {type: API_KEY}}]\n",
			"aim/mcp-proxies/m-1", studioCur(true, false, "STARTED"), cmdmeta.TierDangerous},
		"studio filter omitted": {"kind: McpProxy\nhrid: m-1\nname: m\nmode: STUDIO\nstate: STARTED\nstudio: {enableFGA: true, tools: [{server: s, tool: t}]}\nplans: [{name: p, security: {type: API_KEY}}]\n",
			"aim/mcp-proxies/m-1", studioCur(true, true, "STARTED"), cmdmeta.TierDangerous},
		"studio renamed, flags kept": {"kind: McpProxy\nhrid: m-1\nname: m2\nmode: STUDIO\nstate: STARTED\nstudio: {enableFGA: true, filterToolsList: true, tools: [{server: s, tool: t}]}\nplans: [{name: p, security: {type: API_KEY}}]\n",
			"aim/mcp-proxies/m-1", studioCur(true, true, "STARTED"), cmdmeta.TierWrite},
		// SR-02: reversing a kill switch.
		"mcp STOPPED->STARTED": {"kind: McpProxy\nhrid: m-1\nname: m\nmode: STUDIO\nstate: STARTED\nstudio: {enableFGA: true, tools: [{server: s, tool: t}]}\nplans: [{name: p, security: {type: API_KEY}}]\n",
			"aim/mcp-proxies/m-1", studioCur(true, false, "STOPPED"), cmdmeta.TierDangerous},
		"mcp STOPPED, state omitted": {"kind: McpProxy\nhrid: m-1\nname: m2\nmode: STUDIO\nstudio: {enableFGA: true, tools: [{server: s, tool: t}]}\nplans: [{name: p, security: {type: API_KEY}}]\n",
			"aim/mcp-proxies/m-1", studioCur(true, false, "STOPPED"), cmdmeta.TierDangerous},
		"mcp STOPPED stays": {"kind: McpProxy\nhrid: m-1\nname: m2\nmode: STUDIO\nstate: STOPPED\nstudio: {enableFGA: true, tools: [{server: s, tool: t}]}\nplans: [{name: p, security: {type: API_KEY}}]\n",
			"aim/mcp-proxies/m-1", studioCur(true, false, "STOPPED"), cmdmeta.TierWrite},
		"api STOPPED->STARTED": {"kind: ApiV4Definition\nhrid: a-1\nname: a\nversion: \"1\"\nstate: STARTED\nflows: [{name: f, request: [{name: authz, policy: authz-pep, configuration: {mode: a}}]}]\nplans: [{hrid: p, name: p, security: {type: API_KEY}}]\n",
			"apis/a-1", apiCur("state", "STOPPED"), cmdmeta.TierDangerous},
		// SR-08: authorization entity membership and publication.
		"entity parents widened": {"kind: AuthzEntity\nhrid: e-1\nentityId: e\nparents: [{entityType: Group, entityId: admins}]\n",
			"authz/entities/e-1", obj("hrid", "e-1", "entityId", "e", "parents", []any{}), cmdmeta.TierDangerous},
		"entity activated": {"kind: AuthzEntity\nhrid: e-1\nentityId: e\nactive: true\n",
			"authz/entities/e-1", obj("hrid", "e-1", "entityId", "e", "active", false), cmdmeta.TierDangerous},
		"entity attribute only": {"kind: AuthzEntity\nhrid: e-1\nentityId: e\nattributes: {team: a}\nparents: [{entityType: Group, entityId: g}]\n",
			"authz/entities/e-1", obj("hrid", "e-1", "entityId", "e", "active", true, "attributes", obj("team", "b"), "parents", []any{obj("entityType", "Group", "entityId", "g")}), cmdmeta.TierWrite},
		// SR-09: replacing a credential or changing an auth type.
		"mcp upstream credential": {"kind: McpProxy\nhrid: m-1\nname: m\nmode: PROXY\nstate: STARTED\nproxy: {serverUrl: https://mcp.example.com, upstreamAuth: {type: BEARER, token: secret://vault/a}}\nplans: [{name: p, security: {type: API_KEY}}]\n",
			"aim/mcp-proxies/m-1", obj("hrid", "m-1", "name", "m", "mode", "PROXY", "state", "STARTED", "proxy", obj("serverUrl", "https://mcp.example.com", "upstreamAuth", obj("type", "BEARER")), "plans", []any{obj("name", "p", "security", obj("type", "API_KEY"))}), cmdmeta.TierDangerous},
		"catalog auth type": {"kind: CatalogMcpServer\nhrid: c-1\nname: c\nconnection: {url: https://mcp.example.com, auth: {type: NONE}}\n",
			"aim/catalog/mcp-servers/c-1", obj("hrid", "c-1", "name", "c2", "connection", obj("url", "https://mcp.example.com", "auth", obj("type", "HEADER"))), cmdmeta.TierDangerous},
		"catalog renamed, auth same": {"kind: CatalogMcpServer\nhrid: c-1\nname: c\nconnection: {url: https://mcp.example.com, auth: {type: NONE}}\n",
			"aim/catalog/mcp-servers/c-1", obj("hrid", "c-1", "name", "c2", "connection", obj("url", "https://mcp.example.com", "auth", obj("type", "NONE"))), cmdmeta.TierWrite},
	} {
		t.Run(name, func(t *testing.T) {
			stack := newMemStack()
			stack.objects[tc.key] = tc.current

			e, _ := engineOn(stack)
			res := planOf(t, e, loadYAML(t, map[string]string{"m.yaml": tc.manifest}))

			it := res.Items[0]
			if it.Action != ActionUpdate {
				t.Fatalf("action = %s, diff %+v", it.Action, it.Diff)
			}

			if it.Tier != tc.want {
				t.Fatalf("tier = %s (%v), want %s", it.Tier, it.TierReasons, tc.want)
			}

			if tc.want == cmdmeta.TierDangerous && len(it.TierReasons) == 0 {
				t.Fatal("a dangerous tier names no reason")
			}
		})
	}
}
