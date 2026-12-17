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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

// Review SR-WP6-05: valueFrom.env never reads gctl's own settings, and
// valueFrom.file stays in the manifest's directory: no absolute path, no
// ../ escape, no symlink. Each refusal is exit 2 before any request.
func TestValueFromIsConfined(t *testing.T) {
	t.Cleanup(redact.ResetKnown)
	t.Setenv("GCTL_APIM_TOKEN", "synthetic-context-token-0001")

	root := t.TempDir()
	dir := filepath.Join(root, "manifests")
	outside := filepath.Join(root, "outside.txt")

	for p, content := range map[string]string{
		filepath.Join(dir, "inside.txt"):        "inside-secret-value-0001",
		filepath.Join(dir, "sub", "nested.txt"): "nested-secret-value-0001",
		outside:                                 "outside-secret-value-0001",
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.Symlink(outside, filepath.Join(dir, "link.txt")); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(root, filepath.Join(dir, "up")); err != nil {
		t.Fatal(err)
	}

	for name, tc := range map[string]struct {
		from string
		ok   bool
	}{
		"relative file":        {"{file: inside.txt}", true},
		"nested file":          {"{file: sub/nested.txt}", true},
		"absolute file":        {"{file: " + outside + "}", false},
		"dot-dot escape":       {"{file: ../outside.txt}", false},
		"symlinked file":       {"{file: link.txt}", false},
		"symlinked directory":  {"{file: up/outside.txt}", false},
		"context token env":    {"{env: GCTL_APIM_TOKEN}", false},
		"lower-case gctl env":  {"{env: gctl_apim_token}", false},
		"ordinary env (unset)": {"{env: DR_TEST_UNSET_0001}", false},
	} {
		t.Run(name, func(t *testing.T) {
			doc := "kind: McpProxy\nhrid: m-1\nproxy: {upstreamAuth: {type: BEARER, token: {valueFrom: " + tc.from + "}}}\n"
			if err := os.WriteFile(filepath.Join(dir, "m.yaml"), []byte(doc), 0o600); err != nil {
				t.Fatal(err)
			}

			set, err := Load([]string{filepath.Join(dir, "m.yaml")}, nil)
			if err != nil {
				t.Fatal(err)
			}

			e, rec := engineOn(newMemStack())
			res := NewResult("ai diff", res0())
			err = e.Plan(set, res)

			if tc.ok {
				if err != nil {
					t.Fatalf("plan: %v", err)
				}

				return
			}

			if err == nil || codeOf(err) != clierr.CodeUsage {
				t.Fatalf("err = %v, want a usage error", err)
			}

			if len(rec.Calls()) != 0 {
				t.Fatalf("requests before the refusal: %v", callStrings(rec))
			}
		})
	}
}

// Review SR-WP6-06: a multi-line valueFrom.file value written to a field
// that is not secret never reaches the diff in clear, in JSON or in YAML.
func TestMultiLineValueFromNeverReachesTheDiff(t *testing.T) {
	t.Cleanup(redact.ResetKnown)

	dir := t.TempDir()
	content := "first-line-of-a-local-file\napiToken=synthetic-token-line-0001\n"

	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	doc := "kind: Application\nhrid: app-1\nname: app-1\ndescription: {valueFrom: {file: notes.txt}}\n"
	if err := os.WriteFile(filepath.Join(dir, "a.yaml"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}

	stack := newMemStack()
	stack.objects["applications/app-1"] = obj("hrid", "app-1", "name", "app-1", "description", "old")

	set, err := Load([]string{dir}, nil)
	if err != nil {
		t.Fatal(err)
	}

	e, _ := engineOn(stack)
	res := planOf(t, e, set)

	j, _ := json.Marshal(res)
	y, _ := yaml.Marshal(res)

	for _, out := range []string{string(redact.ScrubKnown(j)), string(redact.ScrubKnown(y))} {
		for _, line := range []string{"first-line-of-a-local-file", "synthetic-token-line-0001"} {
			if strings.Contains(out, line) {
				t.Fatalf("a line of the file reached the output:\n%s", out)
			}
		}
	}

	if res.Items[0].Diff[0].To != redact.Mask {
		t.Fatalf("diff to = %v", res.Items[0].Diff[0].To)
	}
}

// Review SR-WP6-07: a ref that reads another object's secret (the
// referenced object is read unredacted) is registered with the scrubber
// and masked in the diff, wherever it is written.
func TestARefThatReadsASecretIsMasked(t *testing.T) {
	t.Cleanup(redact.ResetKnown)

	const secret = "synthetic-client-secret-0001"

	stack := newMemStack()
	stack.modules["modules/aim/workflow-tools"] = []map[string]any{{"id": "wt-1", "name": "tool",
		"sourceAuth": map[string]any{"type": "OAUTH2", "clientSecret": secret}}}
	stack.objects["applications/app-1"] = obj("hrid", "app-1", "name", "app-1", "description", "old")

	set := loadYAML(t, map[string]string{
		"a.yaml": "apiVersion: gctl.gravitee.io/v1alpha1\nkind: WorkflowTool\nname: tool\n",
		"b.yaml": "kind: Application\nhrid: app-1\nname: app-1\ndescription: {valueFrom: {ref: {kind: WorkflowTool, name: tool, field: /sourceAuth/clientSecret}}}\n",
	})

	e, rec := engineOn(stack)
	res := planOf(t, e, set)

	out, _ := json.Marshal(res)
	if strings.Contains(string(out), secret) {
		t.Fatalf("the referenced secret is in the result: %s", out)
	}

	if strings.Contains(string(redact.ScrubKnown([]byte("x "+secret))), secret) {
		t.Fatal("the referenced secret is not registered with the scrubber")
	}

	if m := mutating(rec); len(m) != 0 {
		t.Fatalf("planning wrote: %v", m)
	}
}

// Review SR-WP6-10: a partly masked value from an export (userinfo, a
// "Bearer ********" header) is refused like the bare mask (APPLY-002).
func TestPartlyMaskedValuesAreRefused(t *testing.T) {
	for _, v := range []string{"https://user:********@h.example.com", "Bearer ********", "********"} {
		doc := "kind: McpProxy\nhrid: m-1\nproxy: {serverUrl: '" + v + "'}\n"

		_, err := Load([]string{"-"}, strings.NewReader(doc))
		if err == nil || codeOf(err) != clierr.CodeUsage || !strings.Contains(err.Error(), "APPLY-002") {
			t.Fatalf("%q: err = %v", v, err)
		}
	}
}

// Review SR-WP6-11: a literal secret held under a secret-keyed ancestor
// (Subscription apiKeys[].key) is APPLY-005, an error on a protected
// context; a reference there is not.
func TestLiteralSecretsUnderASecretAncestor(t *testing.T) {
	lit := docOf(t, "kind: Subscription\napiHrid: api-1\nhrid: s-1\napiKeys: [{key: literal-key-value-0001}]\n")

	f := Lint(lit, LintOptions{Protected: true})
	if len(f) != 1 || f[0].Rule != "APPLY-005" || f[0].Severity != SeverityError {
		t.Fatalf("findings = %+v", f)
	}

	ref := docOf(t, "kind: Subscription\napiHrid: api-1\nhrid: s-1\napiKeys: [{key: 'secret://vault/k'}]\n")
	if f := Lint(ref, LintOptions{Protected: true}); len(f) != 0 {
		t.Fatalf("a reference was flagged: %+v", f)
	}
}
