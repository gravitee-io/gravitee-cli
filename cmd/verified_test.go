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

package cmd

import (
	"encoding/json"
	"testing"

	"gravitee.io/gctl/internal/cmdmeta"
)

// WP8R1-F3: the generated verification table names only real leaves, and
// `commands --json` reports verifiedOn for the leaves it lists.
func TestVerifiedTableNamesRealLeavesAndIsReported(t *testing.T) {
	isolate(t)

	var infos []cmdmeta.CommandInfo

	r := runArgs(t, false, "commands", "--json")
	if err := json.Unmarshal([]byte(r.stdout), &infos); err != nil {
		t.Fatal(err)
	}

	byPath := map[string]cmdmeta.CommandInfo{}
	for _, i := range infos {
		byPath[i.Path] = i
	}

	table := cmdmeta.VerifiedTable()
	if len(table) < 400 {
		t.Fatalf("verification table has %d leaves", len(table))
	}

	for path, where := range table {
		info, ok := byPath[path]
		if !ok {
			t.Errorf("verified.go names %q, which is not a visible leaf", path)

			continue
		}

		if info.VerifiedOn == "" || where == "" {
			t.Errorf("%s: verifiedOn %q (table %q)", path, info.VerifiedOn, where)
		}
	}
}
