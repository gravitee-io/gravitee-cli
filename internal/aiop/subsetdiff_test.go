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

package aiop

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

func TestSubsetDiff(t *testing.T) {
	want := map[string]any{"a": 1, "b": map[string]any{"c": "x", "d": []any{1, 2}, "s": "secret"}, "gone": true}
	got := map[string]any{"a": 1, "b": map[string]any{"c": "y", "d": []any{1}, "s": redact.Mask}, "extra": 1}

	dropped, changed := SubsetDiff(want, got)
	if !slices.Equal(dropped, []string{"gone"}) || !slices.Equal(changed, []string{"b.c", "b.d"}) {
		t.Fatalf("dropped %v, changed %v", dropped, changed)
	}

	if d, c := SubsetDiff(want, want); len(d)+len(c) != 0 || !Subset(want, want) {
		t.Fatalf("equal: %v %v", d, c)
	}

	if _, c := SubsetDiff(map[string]any{"a": map[string]any{"b": 1}}, map[string]any{"a": "flat"}); !slices.Equal(c, []string{"a"}) {
		t.Fatalf("type change: %v", c)
	}

	if _, c := SubsetDiff("x", "y"); !slices.Equal(c, []string{"(the whole document)"}) {
		t.Fatalf("scalar: %v", c)
	}

	if _, c := SubsetDiff(map[string]any{"a": 1}, []any{}); !slices.Equal(c, []string{"(the whole document)"}) {
		t.Fatalf("not an object: %v", c)
	}
}

func TestReadbackDiffError(t *testing.T) {
	many := []string{}
	for i := range 10 {
		many = append(many, fmt.Sprintf("k%d", i))
	}

	ce := clierr.Classify(ReadbackDiff("plan p9", many, nil, "do this"))
	if ce.ExitCode() != 6 || ce.Hint != "do this" || !strings.Contains(ce.Message, "k7, and 2 more") || strings.Contains(ce.Message, "another value") {
		t.Fatalf("%+v", ce)
	}

	ce = clierr.Classify(ReadbackDiff("plan p9", nil, []string{"x"}, "h"))
	if !strings.Contains(ce.Message, "it stores another value for x") || strings.Contains(ce.Message, "dropped") {
		t.Fatalf("%+v", ce)
	}
}
