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

package proxyplan

import (
	"testing"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
)

// A masked value the AIM route dropped is not written through management
// v2: the refusal (exit 2) is returned as is, not turned into a read-back
// mismatch (exit 6).
func TestReadBackOrRepairPassesTheMaskedRefusalThrough(t *testing.T) {
	want := map[string]any{"security": map[string]any{"configuration": map[string]any{"resolverParameter": "********"}}}
	plan := map[string]any{"security": map[string]any{"configuration": map[string]any{}}}

	_, err := readBackOrRepair(&factory.Factory{}, "a1", "p1", want, plan, func(_, _ []string, _ error) error {
		return clierr.Conflict("read-back mismatch")
	})
	if code := clierr.Classify(err).ExitCode(); code != 2 {
		t.Fatalf("exit %d: %v", code, err)
	}
}
