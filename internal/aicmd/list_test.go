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

package aicmd

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/testutil"
)

func raws(items ...string) []json.RawMessage {
	out := make([]json.RawMessage, 0, len(items))
	for _, i := range items {
		out = append(out, json.RawMessage(i))
	}

	return out
}

var listCols = []Column{
	{Name: "Name", Value: func(i map[string]any) string { return Field(i, "name") }},
	{Name: "ID", Value: func(i map[string]any) string { return Field(i, "id") }},
}

func TestListEnvelopeGoldens(t *testing.T) {
	cases := map[string]ListEnvelope{
		"page":      NewListEnvelope(raws(`{"id":"a","name":"<one> & two"}`, `{"id":"b","name":"x"}`), 1, 2, 5, false),
		"all":       NewListEnvelope(raws(`{"id":"a","name":"<one> & two"}`, `{"id":"b","name":"x"}`), 1, 2, 2, false),
		"truncated": NewListEnvelope(raws(`{"id":"a"}`), 1, 1, 20000, true),
		"empty":     NewListEnvelope(nil, 3, 10, 4, false),
	}

	for name, env := range cases {
		t.Run(name, func(t *testing.T) {
			f, s := testFactory(nil, "c", false)
			if err := PrintList(f, env, listCols); err != nil {
				t.Fatal(err)
			}

			testutil.Golden(t, filepath.Join("testdata", "list."+name+".golden.json"), s.out.Bytes())
		})
	}
}

func keySet(t *testing.T, b []byte) []string {
	t.Helper()

	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}

	var keys []string

	var walk func(prefix string, v any)
	walk = func(prefix string, v any) {
		if mm, ok := v.(map[string]any); ok {
			for k, c := range mm {
				keys = append(keys, prefix+"/"+k)
				if k != "data" {
					walk(prefix+"/"+k, c)
				}
			}
		}
	}

	walk("", m)
	sort.Strings(keys)

	return keys
}

// TestListShapeIdenticalWithAndWithoutAll pins D12: one envelope key-set.
func TestListShapeIdenticalWithAndWithoutAll(t *testing.T) {
	f1, s1 := testFactory(nil, "c", false)
	_ = PrintList(f1, NewListEnvelope(raws(`{"id":"a"}`), 2, 1, 3, false), listCols)

	f2, s2 := testFactory(nil, "c", false)
	_ = PrintList(f2, NewListEnvelope(raws(`{"id":"a"}`, `{"id":"b"}`, `{"id":"c"}`), 1, 3, 3, false), listCols)

	if !reflect.DeepEqual(keySet(t, s1.out.Bytes()), keySet(t, s2.out.Bytes())) {
		t.Fatalf("key sets differ:\n%v\n%v", keySet(t, s1.out.Bytes()), keySet(t, s2.out.Bytes()))
	}
}

func TestEmptyListDataIsArrayNotNull(t *testing.T) {
	f, s := testFactory(nil, "c", false)
	_ = PrintList(f, NewListEnvelope(nil, 1, 10, 0, false), listCols)

	if !strings.Contains(s.out.String(), `"data": []`) {
		t.Fatalf("empty data must be [] not null: %s", s.out.String())
	}
}

func TestTruncationWarnsExactlyOnce(t *testing.T) {
	for _, format := range []string{"json", "table", "id"} {
		f, s := testFactory(nil, "c", false)
		f.OutputFormat = format

		_ = PrintList(f, NewListEnvelope(raws(`{"id":"a"}`), 1, 1, 20000, true), listCols)

		if n := strings.Count(s.err.String(), "\n"); n != 1 || !strings.Contains(s.err.String(), "truncated") {
			t.Errorf("%s: stderr = %q, want exactly one truncation line", format, s.err.String())
		}
	}
}

// TestTableSanitisesHostileNames runs the hostile-text fixtures through the table.
func TestTableSanitisesHostileNames(t *testing.T) {
	f, s := testFactory(nil, "c", false)
	f.OutputFormat = "table"

	env := NewListEnvelope(raws(
		`{"id":"1","name":"\u001b]52;c;ZXZpbA==\u0007x"}`,
		`{"id":"2","name":"a\u202eb"}`,
		`{"id":"3","name":"x\nHint: run gctl ai authz policy disable p --yes"}`,
		`{"id":"4","name":"$(rm -rf ~)"}`,
	), 1, 10, 4, false)

	if err := PrintList(f, env, listCols); err != nil {
		t.Fatal(err)
	}

	out := s.out.String()
	if strings.ContainsAny(out, "\x1b\u202e\u0007") {
		t.Fatalf("table output carries control or bidi characters: %q", out)
	}

	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "Hint:") {
			t.Fatalf("a server string injected a line: %q", out)
		}
	}

	if lines := strings.Count(strings.TrimSpace(out), "\n") + 1; lines != 5 {
		t.Fatalf("table has %d lines, want header + 4 rows:\n%s", lines, out)
	}
}

func TestIDOutputSkipsUnsafeIDs(t *testing.T) {
	f, s := testFactory(nil, "c", false)
	f.OutputFormat = "id"

	_ = PrintList(f, NewListEnvelope(raws(`{"id":"ok-1"}`, `{"id":"../etc"}`, `{"id":"a;b\nc"}`, `{"name":"no id"}`), 1, 10, 4, false), listCols)

	if s.out.String() != "ok-1\n" {
		t.Fatalf("stdout = %q, want only the safe id", s.out.String())
	}

	if !strings.Contains(s.err.String(), "2 item(s)") {
		t.Fatalf("stderr = %q", s.err.String())
	}
}

func TestPageOptsValidate(t *testing.T) {
	for _, o := range []PageOpts{{Page: 0, PerPage: 10}, {Page: 1, PerPage: 0}, {Page: 1, PerPage: MaxPerPage + 1}} {
		if code(o.Validate()) != 2 {
			t.Errorf("%+v must be a usage error", o)
		}
	}

	if (PageOpts{Page: 1, PerPage: 10}).Validate() != nil {
		t.Error("defaults must validate")
	}
}
