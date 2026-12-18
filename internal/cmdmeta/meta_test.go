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

package cmdmeta

import (
	"testing"

	"github.com/spf13/cobra"
)

func TestMarkHelpers(t *testing.T) {
	read := MarkRead(&cobra.Command{Use: "list"})
	if Tier(read) != TierRead || MaxTierOf(read) != TierRead || read.Annotations[KeyIdempotent] != "true" {
		t.Fatalf("MarkRead annotations = %v", read.Annotations)
	}

	write := MaxTier(MarkWrite(&cobra.Command{Use: "apply"}, DryRunServer), TierDangerous)
	if Tier(write) != TierWrite || MaxTierOf(write) != TierDangerous || write.Annotations[KeyDryRun] != DryRunServer {
		t.Fatalf("MarkWrite+MaxTier annotations = %v", write.Annotations)
	}

	// MaxTier never lowers below the base tier.
	d := MaxTier(MarkDangerous(&cobra.Command{Use: "delete"}, DryRunClient), TierRead)
	if MaxTierOf(d) != TierDangerous {
		t.Fatalf("MaxTier lowered a dangerous command to %q", MaxTierOf(d))
	}
}

func TestTierRank(t *testing.T) {
	if TierRank(TierRead) >= TierRank(TierWrite) || TierRank(TierWrite) >= TierRank(TierDangerous) {
		t.Fatal("tier ranks are not ordered")
	}

	if TierRank("bogus") <= TierRank(TierDangerous) {
		t.Fatal("unknown tiers must rank above dangerous")
	}
}

func TestWalkDescribesLeaves(t *testing.T) {
	root := &cobra.Command{Use: "gctl"}
	root.PersistentFlags().String("context", "", "ctx")

	group := &cobra.Command{Use: "ai"}
	leaf := MarkRead(&cobra.Command{Use: "get <id>", Short: "Get", Example: "  gctl ai get x\n  # comment\n", RunE: func(*cobra.Command, []string) error { return nil }})
	Requires(leaf, "aim>=6.0.0")
	Surfaces(leaf, SurfaceGamma)
	leaf.Flags().String("kind", "", "kind")
	FlagEnum(leaf, "kind", "a", "b")

	house := &cobra.Command{Use: "delete", RunE: func(*cobra.Command, []string) error { return nil }}

	group.AddCommand(leaf, house)
	root.AddCommand(group)

	infos := Walk(root, map[string]bool{"ai get": true})
	if len(infos) != 2 {
		t.Fatalf("Walk() returned %d leaves, want 2", len(infos))
	}

	del, get := infos[0], infos[1]

	if del.Annotated || del.Tier != TierDangerous {
		t.Errorf("house delete: annotated=%v tier=%q, want guessed dangerous", del.Annotated, del.Tier)
	}

	if get.Path != "ai get" || get.Args != "<id>" || !get.AvailableInReadOnly || !get.Annotated {
		t.Errorf("get info = %+v", get)
	}

	if len(get.Examples) != 1 || get.Examples[0] != "gctl ai get x" {
		t.Errorf("examples = %v", get.Examples)
	}

	if len(get.Requires) != 1 || get.Surfaces[0] != SurfaceGamma {
		t.Errorf("requires/surfaces = %v / %v", get.Requires, get.Surfaces)
	}

	if len(get.Flags) != 2 || get.Flags[0].Name != "kind" || len(get.Flags[0].Enum) != 2 || !get.Flags[1].Inherited {
		t.Errorf("flags = %+v", get.Flags)
	}
}

// TestFlagEscalates: a flag marked with FlagEscalates is described with its
// escalatesTo tier, also when a leaf inherits it; other flags have none.
func TestFlagEscalates(t *testing.T) {
	root := &cobra.Command{Use: "gctl"}
	root.PersistentFlags().Bool("show-secrets", false, "reveal")
	FlagEscalates(root.PersistentFlags(), "show-secrets", TierDangerous)

	leaf := &cobra.Command{Use: "get", Run: func(*cobra.Command, []string) {}}
	leaf.Flags().Bool("plain", false, "plain")
	root.AddCommand(leaf)

	got := map[string]FlagInfo{}
	for _, f := range Describe(leaf, false).Flags {
		got[f.Name] = f
	}

	if f := got["show-secrets"]; f.EscalatesTo != TierDangerous || !f.Inherited {
		t.Errorf("show-secrets = %+v", f)
	}

	if f := got["plain"]; f.EscalatesTo != "" {
		t.Errorf("plain = %+v", f)
	}
}
