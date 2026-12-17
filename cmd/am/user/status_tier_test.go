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

package user

import (
	"testing"

	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/testutil"
)

// The leaves that disable a user through the status route share one tier:
// disabling ends access (dangerous); enabling is write.
func TestStatusRouteLeavesShareATier(t *testing.T) {
	root := NewUserCmd(testutil.NewFactory(&testutil.NoOpClient).Factory)

	for path, want := range map[string][2]string{
		"disable": {cmdmeta.TierDangerous, cmdmeta.TierDangerous},
		"lock":    {cmdmeta.TierDangerous, cmdmeta.TierDangerous},
		"update":  {cmdmeta.TierWrite, cmdmeta.TierDangerous},
		"enable":  {cmdmeta.TierWrite, cmdmeta.TierWrite},
		"unlock":  {cmdmeta.TierWrite, cmdmeta.TierWrite},
	} {
		c, _, err := root.Find([]string{path})
		if err != nil {
			t.Fatal(err)
		}

		info := cmdmeta.Describe(c, false)
		if info.Tier != want[0] || info.MaxTier != want[1] || info.DryRun != cmdmeta.DryRunNone {
			t.Errorf("am user %s: tier %s/%s dryRun %s, want %s/%s", path, info.Tier, info.MaxTier, info.DryRun, want[0], want[1])
		}
	}
}
