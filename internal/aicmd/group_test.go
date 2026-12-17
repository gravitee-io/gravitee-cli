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
	"testing"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/cmdmeta"
)

// F6: ReadOnlyTree prunes by max tier, not base tier. A leaf whose base tier
// is read but whose max tier is write (a future "diff --server") is pruned;
// pruning by base tier would let it into gctl-ro (SEC-06).
func TestReadOnlyTreePrunesByMaxTier(t *testing.T) {
	root := GroupCmd("ai", "x")
	grp := GroupCmd("thing", "x")
	root.AddCommand(grp)

	leaf := func(use, tier, maxTier string) *cobra.Command {
		c := &cobra.Command{Use: use, RunE: func(*cobra.Command, []string) error { return nil }}
		cmdmeta.MarkRead(c)

		if tier == cmdmeta.TierWrite {
			cmdmeta.MarkWrite(c, cmdmeta.DryRunNone)
		}

		cmdmeta.MaxTier(c, maxTier)

		return c
	}

	grp.AddCommand(
		leaf("get", cmdmeta.TierRead, cmdmeta.TierRead),
		leaf("diff", cmdmeta.TierRead, cmdmeta.TierWrite),
		leaf("update", cmdmeta.TierWrite, cmdmeta.TierWrite),
	)

	ReadOnlyTree(root)

	var kept []string
	for _, c := range grp.Commands() {
		kept = append(kept, c.Name())
	}

	if len(kept) != 1 || kept[0] != "get" {
		t.Fatalf("RO tree kept %v, want only [get]", kept)
	}
}

// F8: ROHelp replaces a group's help in the RO tree only.
func TestROHelpAppliesOnlyToTheROTree(t *testing.T) {
	mk := func() *cobra.Command {
		g := GroupCmd("agent", "Inspect agents and operate their kill switch")
		ROHelp(g, "Inspect agents", "read-only long")
		g.AddCommand(StubLeaf("list", "List", cmdmeta.TierRead, cmdmeta.TierRead))

		return g
	}

	if g := mk(); g.Short != "Inspect agents and operate their kill switch" {
		t.Fatalf("rw Short changed: %q", g.Short)
	}

	if g := ReadOnlyTree(mk()); g.Short != "Inspect agents" || g.Long != "read-only long" {
		t.Fatalf("RO help = %q / %q", g.Short, g.Long)
	}
}
