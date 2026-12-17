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

package leaf

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
)

func TestParseObject(t *testing.T) {
	m, err := ParseObject([]byte("title: t\nwidgets:\n  - a: 1\n"))
	if err != nil || m["title"] != "t" {
		t.Fatalf("yaml: %v %v", m, err)
	}

	widgets, _ := m["widgets"].([]any)
	if _, ok := widgets[0].(map[string]any); !ok {
		t.Fatalf("nested yaml maps are not map[string]any: %T", m["widgets"])
	}

	m, err = ParseObject([]byte(`{"n": 12345678901234567890}`))
	if n, _ := m["n"].(json.Number); err != nil || n.String() != "12345678901234567890" {
		t.Fatalf("json numbers are not exact: %v", m)
	}

	for _, bad := range []string{"[1,2]", "- a\n- b\n", "plain", "{oops", ""} {
		if _, err := ParseObject([]byte(bad)); clierr.Classify(err).Code != clierr.CodeUsage {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestRegisterSecretsWalksSecretKeys(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	RegisterSecrets(map[string]any{
		"name":        "visible-name",
		"sasl":        map[string]any{"mechanism": map[string]any{"password": "pw-0123456789", "username": "user-visible"}},
		"credentials": map[string]any{"nested": []any{"cred-0123456789"}},
	})

	out := aicmd.ScrubString("pw-0123456789 cred-0123456789 visible-name user-visible")
	if out == "pw-0123456789 cred-0123456789 visible-name user-visible" || len(out) == 0 {
		t.Fatalf("secrets not registered: %q", out)
	}

	if want := "visible-name user-visible"; out[len(out)-len(want):] != want {
		t.Fatalf("non-secrets were scrubbed: %q", out)
	}
}

func TestIDForIsStable(t *testing.T) {
	a := IDFor(map[string]any{"title": "t", "x": []any{1}})
	b := IDFor(map[string]any{"x": []any{1}, "title": "t"})

	if a != b || len(a) != 36 || a[14] != '5' {
		t.Fatalf("ids %s %s", a, b)
	}

	if IDFor(map[string]any{"title": "u"}) == a {
		t.Fatal("different bodies share an id")
	}
}

func TestWriteFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "out.json")

	if n, err := WriteFile(p, []byte("{}"), false); err != nil || n != 2 {
		t.Fatalf("write: %d %v", n, err)
	}

	if info, _ := os.Stat(p); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode())
	}

	if _, err := WriteFile(p, []byte("{}"), false); clierr.Classify(err).Code != clierr.CodeUsage {
		t.Fatalf("existing file without force: %v", err)
	}

	if err := os.Symlink(p, filepath.Join(dir, "l")); err == nil {
		if _, err := WriteFile(filepath.Join(dir, "l"), []byte("{}"), true); clierr.Classify(err).Code != clierr.CodeUsage {
			t.Fatalf("symlink with force: %v", err)
		}
	}

	if _, err := WriteFile(dir, []byte("{}"), true); err == nil {
		t.Fatal("a directory was accepted")
	}
}

func TestCheckReadBackAndSummary(t *testing.T) {
	if err := CheckReadBack(map[string]any{"n": json.Number("1")}, map[string]any{"n": 1}); err != nil {
		t.Fatalf("equal numbers differ: %v", err)
	}

	if err := CheckReadBack(map[string]any{"title": "a"}, map[string]any{"title": "b"}); clierr.Classify(err).Code != clierr.CodeConflict {
		t.Fatalf("mismatch: %v", err)
	}

	for v, want := range map[any]string{"s": "s", true: "true", nil: ""} {
		if Summary(v) != want {
			t.Errorf("Summary(%v) = %q", v, Summary(v))
		}
	}

	if Summary([]any{"a", "b"}) != "a,b" || Summary([]any{map[string]any{}}) != "[1 items]" || Summary(map[string]any{"a": 1}) != "{1 keys}" {
		t.Fatal("collections are not summarised")
	}

	if Dig(map[string]any{"a": map[string]any{"b": "c"}}, "a.b") != "c" || Dig("x", "a") != nil {
		t.Fatal("Dig")
	}
}

func TestPrintItemsKeepsTheServerTotal(t *testing.T) {
	out := &bytes.Buffer{}
	f := &factory.Factory{IOStreams: factory.IOStreams{Out: out, Err: &bytes.Buffer{}}, OutputFormat: "json"}

	if err := PrintItems(f, []byte(`{"data":[{"id":"a"}],"pagination":{"page":1,"perPage":1,"totalCount":7}}`), "data", nil); err != nil {
		t.Fatal(err)
	}

	var env aicmd.ListEnvelope
	if err := json.Unmarshal(out.Bytes(), &env); err != nil || env.Pagination.TotalCount != 7 || len(env.Data) != 1 {
		t.Fatalf("envelope = %s", out)
	}

	out.Reset()

	if err := PrintItems(f, []byte(`[{"id":"a"},{"id":"b"}]`), "", nil); err != nil {
		t.Fatal(err)
	}

	if err := json.Unmarshal(out.Bytes(), &env); err != nil || env.Pagination.TotalCount != 2 {
		t.Fatalf("bare array envelope = %s", out)
	}
}
