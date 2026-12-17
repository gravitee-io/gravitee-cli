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

package leafkit

import "testing"

// normaliseYAML turns interface-keyed maps into string-keyed ones and
// refuses a non-string key, at any depth.
func TestNormaliseAnyMap(t *testing.T) {
	v, err := normaliseYAML(map[any]any{"a": map[any]any{"b": []any{map[any]any{"c": 1}}}})
	if err != nil {
		t.Fatal(err)
	}

	m, _ := v.(map[string]any)
	if inner, _ := m["a"].(map[string]any); inner == nil {
		t.Fatalf("v = %#v", v)
	}

	for _, bad := range []any{
		map[any]any{1: "x"},
		map[any]any{"a": map[any]any{2: "y"}},
	} {
		if _, err := normaliseYAML(bad); err == nil {
			t.Fatalf("%#v: no error", bad)
		}
	}
}
