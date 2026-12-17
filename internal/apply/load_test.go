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
)

func codeOf(err error) clierr.Code {
	return clierr.Classify(err).Code
}

func TestLoadShapes(t *testing.T) {
	gko := `apiVersion: gravitee.io/v1alpha1
kind: McpProxy
metadata:
  name: from-meta
  namespace: team
spec:
  contextRef: {name: ctx}
  entityId: mcp-proxy.x
`
	bare := `{"kind": "AuthzPolicy", "hrid": "deny-writes", "policyText": "forbid(principal, action, resource);"}`

	set := loadYAML(t, map[string]string{"a.yaml": gko + "---\n" + appYAML, "b.json": bare})

	if len(set.Docs) != 3 {
		t.Fatalf("docs = %d", len(set.Docs))
	}

	d := set.Docs[0]
	if d.Shape != "gko" || d.Hrid != "from-meta" || d.Body["hrid"] != "from-meta" || d.Body["contextRef"] != nil {
		t.Fatalf("gko doc = %+v", d)
	}

	if set.Docs[2].Shape != "spec" || set.Docs[2].Hrid != "deny-writes" || set.Docs[2].Body["kind"] != nil {
		t.Fatalf("bare doc = %+v", set.Docs[2])
	}

	rules := map[string]int{}
	for _, w := range set.Warnings {
		rules[w.Message[:10]]++
	}

	if len(set.Warnings) != 2 {
		t.Fatalf("warnings = %+v (want contextRef and namespace)", set.Warnings)
	}
}

func TestLoadStdinAndDirectoryOrder(t *testing.T) {
	set, err := Load([]string{"-"}, strings.NewReader(appYAML+"---\n\n---\n"+subYAML))
	if err != nil || len(set.Docs) != 2 || set.Docs[1].Parent != "llm-1" {
		t.Fatalf("stdin: %v %+v", err, set)
	}

	if _, err2 := Load([]string{"-", "-"}, strings.NewReader(appYAML)); codeOf(err2) != clierr.CodeUsage {
		t.Fatalf("stdin twice: %v", err2)
	}

	dir := t.TempDir()
	for name, c := range map[string]string{"b.yaml": subYAML, "a.yml": appYAML, "c.json": `{"kind":"Group","hrid":"g-1","name":"g"}`, "notes.txt": "kind: x"} {
		if werr := os.WriteFile(filepath.Join(dir, name), []byte(c), 0o600); werr != nil {
			t.Fatal(werr)
		}
	}

	set, err = Load([]string{dir}, nil)
	if err != nil || len(set.Docs) != 3 || set.Docs[0].Kind != "Application" || set.Docs[2].Kind != "Group" {
		t.Fatalf("dir: %v", err)
	}
}

// Manifest secret rejection exits 2 before any call.
func TestLoadRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		doc  string
		code clierr.Code
	}{
		"mask":               {strings.Replace(appYAML, "consumer", "\"********\"", 1), clierr.CodeUsage},
		"gko-secret":         {strings.Replace(appYAML, "consumer", "\"[[ secret `x/y` ]]\"", 1), clierr.CodeUsage},
		"unknown-kind":       {"kind: Teapot\nhrid: t-1\n", clierr.CodeUnsupported},
		"imperative-kind":    {"kind: Agent\nhrid: a-1\n", clierr.CodeUnsupported},
		"reconcile-wrong-av": {"kind: WorkflowTool\nname: w\n", clierr.CodeUnsupported},
		"no-kind":            {"hrid: x-1\n", clierr.CodeUsage},
		"bad-hrid":           {"kind: Group\nhrid: '../x'\nname: g\n", clierr.CodeUsage},
		"dot-authz-entity":   {"kind: AuthzEntity\nhrid: grp.eng\nentityId: grp.eng\n", clierr.CodeUsage},
		"dot-authz-policy":   {"kind: AuthzPolicy\nhrid: policy.a\npolicyText: x\n", clierr.CodeUsage},
		"dot-catalog-server": {"kind: CatalogMcpServer\nhrid: docs.v1\n", clierr.CodeUsage},
		"dot-mcp-proxy":      {"kind: McpProxy\nhrid: orders.proxy\n", clierr.CodeUsage},
		"no-parent":          {"kind: Subscription\nhrid: s-1\nplanHrid: p\napplicationHrid: a\n", clierr.CodeUsage},
		"not-yaml":           {"kind: [\n", clierr.CodeUsage},
		"duplicate":          {appYAML + "---\n" + appYAML, clierr.CodeUsage},
		"missing-key":        {"apiVersion: gctl.gravitee.io/v1alpha1\nkind: Provider\n", clierr.CodeUsage},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Load([]string{"-"}, strings.NewReader(tc.doc))
			if codeOf(err) != tc.code {
				t.Fatalf("err = %v (code %d), want %d", err, codeOf(err), tc.code)
			}
		})
	}

	// D6.9: an imperative-only kind names the command to use instead.
	_, err := Load([]string{"-"}, strings.NewReader("kind: WorkflowTool\nname: w\n"))
	if h := clierr.Classify(err).Hint; !strings.Contains(h, "workflow-tool") || !strings.Contains(h, GctlAPIVersion) {
		t.Fatalf("hint = %q", h)
	}

	if _, err := Load([]string{"https://example.com/x.yaml"}, nil); codeOf(err) != clierr.CodeUsage {
		t.Fatalf("url: %v", err)
	}

	if _, err := Load(nil, nil); codeOf(err) != clierr.CodeUsage {
		t.Fatalf("no -f: %v", err)
	}
}

func TestLoadLimits(t *testing.T) {
	big := strings.Repeat("#", MaxManifestBytes+1)
	if _, err := Load([]string{"-"}, strings.NewReader(big)); codeOf(err) != clierr.CodeUsage {
		t.Fatalf("size: %v", err)
	}

	var b strings.Builder
	for i := 0; i <= MaxDocuments; i++ {
		b.WriteString("kind: Group\nhrid: g-" + itoa(i) + "x\nname: g\n---\n")
	}

	if _, err := Load([]string{"-"}, strings.NewReader(b.String())); codeOf(err) != clierr.CodeUsage {
		t.Fatalf("docs: %v", err)
	}
}

func TestLoadReconcileNaturalKey(t *testing.T) {
	set, err := Load([]string{"-"}, strings.NewReader(`apiVersion: gctl.gravitee.io/v1alpha1
kind: Provider
metadata: {name: p1}
spec: {connection: {type: openai-compatible}}
---
apiVersion: gctl.gravitee.io/v1alpha1
kind: EdgeConfiguration
spec: {proxy: {enabled: true}}
`))
	if err != nil {
		t.Fatal(err)
	}

	if set.Docs[0].Hrid != "p1" || set.Docs[0].Body["slug"] != "p1" || set.Docs[0].ReconcileKind() == nil {
		t.Fatalf("provider = %+v", set.Docs[0])
	}

	if set.Docs[1].Hrid != singletonKey || set.Docs[1].Rank() != 99 {
		t.Fatalf("edge = %+v", set.Docs[1])
	}
}

// A module kind (aim, authz) refuses a '.' in its hrid, so Load does too,
// naming the rule; a core kind keeps accepting one.
func TestLoadModuleHridHasNoDot(t *testing.T) {
	_, err := Load([]string{"-"}, strings.NewReader("kind: AuthzPolicy\nhrid: policy.a\npolicyText: x\n"))
	if m := clierr.Classify(err).Message; !strings.Contains(m, "no '.'") {
		t.Fatalf("message = %q", m)
	}

	set, err := Load([]string{"-"}, strings.NewReader("kind: Application\nhrid: app.v1\nname: a\n---\n"+
		"kind: AuthzEntity\nhrid: grp-eng\nentityId: grp.eng\n"))
	if err != nil || len(set.Docs) != 2 {
		t.Fatalf("core kind with a dot, module kind without: %v", err)
	}
}

func TestKindHrid(t *testing.T) {
	for _, tc := range []struct{ kind, in, want string }{
		{"AuthzEntity", "a2a.invoicing", "a2a-invoicing"},
		{"AuthzPolicy", "policy.foo.bar", "policy-foo-bar"},
		{"CatalogMcpServer", "docs.", "docs"},
		{"McpProxy", "orders.v1", "orders-v1"},
		{"ApiV4Definition", "orders.v1", "orders.v1"},
		{"Provider", "openai.eu", "openai.eu"},
		{"AuthzEntity", "plain", "plain"},
	} {
		if got := kindHrid(tc.kind, tc.in); got != tc.want {
			t.Errorf("kindHrid(%s, %s) = %s, want %s", tc.kind, tc.in, got, tc.want)
		}
	}
}
