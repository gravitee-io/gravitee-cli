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
	"errors"
	"sort"
	"testing"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/cmdmeta"
)

// RO-6 (WP8R1-F4): every leaf gctl-ro lists runs its L3 case through the
// read-only guard without being refused by the guard itself. A leaf whose
// request the guard would always refuse (a POST read off ROPostAllowList)
// must be ExcludeFromRO, so `commands --json` never lists a gctl-ro leaf
// that can only exit 4.
func TestRO6EveryGctlROLeafPassesItsOwnGuard(t *testing.T) {
	_, ro := trees()

	var refused []string

	for _, leaf := range cmdmeta.Leaves(ro) {
		path := cmdmeta.RelPath(leaf)

		c, ok := l3Cases[path]
		if !ok {
			continue
		}

		func() {
			t.Cleanup(aicmd.ResetSecrets)

			_, _, _, err := runL3Mode(t, path, c, "json", true)

			var ge *client.GuardError
			if errors.As(err, &ge) {
				refused = append(refused, path+" ("+ge.Method+")")
			}
		}()
	}

	sort.Strings(refused)

	if len(refused) > 0 {
		t.Fatalf("%d gctl-ro leaves are refused by gctl-ro's own guard; mark them ExcludeFromRO or admit the "+
			"route with SEC-S2 evidence:\n%v", len(refused), refused)
	}
}
