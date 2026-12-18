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

package redact

import (
	"strings"
	"testing"
)

// TestMaskedPaths lists every string holding the mask, sorted, through
// objects and arrays.
func TestMaskedPaths(t *testing.T) {
	doc := map[string]any{
		"b": []any{"x", Mask, map[string]any{"t": "Bearer " + Mask}},
		"a": Mask,
		"n": 1,
	}

	if got := strings.Join(MaskedPaths(doc), ","); got != "/a,/b/1,/b/2/t" {
		t.Errorf("MaskedPaths = %s", got)
	}

	if MaskedPaths(map[string]any{"a": "x"}) != nil {
		t.Error("no mask, no paths")
	}
}
