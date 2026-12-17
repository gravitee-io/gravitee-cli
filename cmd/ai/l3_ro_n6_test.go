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

package ai

import (
	"testing"

	"gravitee.io/gctl/internal/aicmd"
)

// n6Leaves are the POST reads the gctl-ro allow-list admits (N-6).
var n6Leaves = []string{"ai authz policy validate", "ai authz schema validate", "ai authz schema impact", "ai agent card parse"}

// N-6: in gctl-ro the admitted POST reads run through the read-only guard
// (the call is served, not refused) and no canary of the L3 corpus reaches
// stdout or stderr in any format.
func TestL3N6PostReadsInGctlRO(t *testing.T) {
	for _, path := range n6Leaves {
		c, ok := l3Cases[path]
		if !ok {
			t.Fatalf("%s: no L3 case", path)
		}

		for _, format := range l3Formats {
			t.Run(path+"/"+format, func(t *testing.T) {
				t.Cleanup(aicmd.ResetSecrets)

				out, served, unmatched, err := runL3Mode(t, path, c, format, true)
				if len(unmatched) > 0 {
					t.Fatalf("call with no template: %v", unmatched)
				}

				if len(served.Values()) == 0 {
					t.Fatalf("gctl-ro served no canary (refused before the call?): %v", err)
				}

				if leaked := served.FindIn(out); len(leaked) > 0 {
					t.Fatalf("%d canaries reached stdout/stderr in gctl-ro:\n%s", len(leaked), out)
				}
			})
		}
	}
}
