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

package workflowtool

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
)

// SEC-WP3C1-02: server-supplied ids that are unsafe to paste into a shell
// never reach a suggested command line; plain ids still do.
func TestHintsNeverCarryAnUnsafeServerID(t *testing.T) {
	const bad = `x'; rm -rf ~ #`

	for id, want := range map[string]string{bad: "<toolId>", wfID: wfID} {
		if h := clierr.Classify((&clash{id: id, key: "name"}).err()).Hint; strings.Contains(h, bad) || !strings.Contains(h, "update "+want) {
			t.Fatalf("clash hint for %q = %q", id, h)
		}
	}

	for pub, want := range map[string]string{bad: "<catalogToolId>", itemID: itemID} {
		s := deleteFake().Fail("DELETE", aimP+"/workflow-tools/"+wfID, 409, `{"message":"referenced"}`)

		_, err := applyDelete(s.Factory("json").F, wfID, pub)
		if h := clierr.Classify(err).Hint; strings.Contains(h, bad) || !strings.Contains(h, "--remove "+want) {
			t.Fatalf("delete hint for %q = %q", pub, h)
		}
	}
}
