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
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/cmdmeta"
)

func stubTree() *cobra.Command {
	root := GroupCmd("ai", "x")
	grp := GroupCmd("thing", "Manage things")
	grp.AddCommand(StubLeaf("get <id>", "Show a thing", cmdmeta.TierRead, cmdmeta.TierRead))
	sub := GroupCmd("part", "Manage parts")
	sub.AddCommand(StubLeaf("list", "List parts", cmdmeta.TierRead, cmdmeta.TierRead))
	grp.AddCommand(sub)
	root.AddCommand(grp)

	AddStubs(grp, map[string]StubGroup{"key": {Short: "Manage keys", ROShort: "Browse keys"}, "key deep": {Short: "Deep"}}, []StubSpec{
		{Path: "set", Args: "<id>", Short: "Replace a thing", Tier: cmdmeta.TierWrite, MaxTier: cmdmeta.TierDangerous, Surfaces: []string{cmdmeta.SurfaceGamma}},
		{Path: "part add", Args: "<id>", Short: "Add a part", Tier: cmdmeta.TierWrite, MaxTier: cmdmeta.TierWrite, SecurityRelevant: true},
		{Path: "key export", Short: "Export keys", Tier: cmdmeta.TierRead, MaxTier: cmdmeta.TierRead, ExcludeFromRO: true},
		{Path: "key list", Short: "List keys", Tier: cmdmeta.TierRead, MaxTier: cmdmeta.TierRead},
		{Path: "key deep get", Short: "Show deep", Tier: cmdmeta.TierRead, MaxTier: cmdmeta.TierRead},
	})

	return root
}

func find(t *testing.T, root *cobra.Command, path string) *cobra.Command {
	t.Helper()

	c, rest, err := root.Find(strings.Fields(path))
	if err != nil || len(rest) != 0 || c.Name() != strings.Fields(path)[len(strings.Fields(path))-1] {
		return nil
	}

	return c
}

// AddStubs reuses existing groups, creates missing ones from their help,
// and carries every annotation; the stub is hidden and exits 8.
func TestAddStubsBuildsAnnotatedHiddenLeaves(t *testing.T) {
	root := stubTree()

	set := find(t, root, "thing set")
	if set == nil || !set.Hidden || !cmdmeta.IsStub(set) || cmdmeta.Tier(set) != cmdmeta.TierWrite ||
		cmdmeta.MaxTierOf(set) != cmdmeta.TierDangerous || set.Annotations[cmdmeta.KeySurfaces] != cmdmeta.SurfaceGamma || set.Use != "set <id>" {
		t.Fatalf("thing set = %+v", set)
	}

	if add := find(t, root, "thing part add"); add == nil || add.Annotations[cmdmeta.KeySecurityRelevant] != "true" {
		t.Fatal("thing part add must be added to the existing part group and be security-relevant")
	}

	if n := len(find(t, root, "thing").Commands()); n != 4 { // get, part, set, key
		t.Fatalf("thing has %d children, want 4 (the part group reused)", n)
	}

	if key := find(t, root, "thing key"); key == nil || key.Short != "Manage keys" || key.Annotations[roShortKey] != "Browse keys" {
		t.Fatal("the new key group lacks its help")
	}

	if err := set.RunE(set, nil); code(err) != 8 {
		t.Fatalf("stub run: %v, want exit 8", err)
	}
}

// 07 P1b-10: ExcludeFromRO keeps a read leaf out of the read-only tree;
// a group left empty by it disappears too.
func TestReadOnlyTreeHonoursExcludeFromRO(t *testing.T) {
	root := ReadOnlyTree(stubTree())

	for path, want := range map[string]bool{
		"thing get": true, "thing part list": true, "thing key list": true, "thing key deep get": true,
		"thing key export": false, "thing set": false, "thing part add": false,
	} {
		if got := find(t, root, path) != nil; got != want {
			t.Errorf("%s in the RO tree: %v, want %v", path, got, want)
		}
	}

	if find(t, root, "thing key").Short != "Browse keys" {
		t.Error("the RO tree must use the group's read-only help")
	}
}

func TestAddStubsPanicsOnMistakes(t *testing.T) {
	for name, fn := range map[string]func(){
		"missing group help": func() {
			AddStubs(GroupCmd("g", "x"), nil, []StubSpec{{Path: "new leaf", Tier: cmdmeta.TierRead, MaxTier: cmdmeta.TierRead}})
		},
		"duplicate leaf": func() {
			g := GroupCmd("g", "x")
			g.AddCommand(StubLeaf("get", "x", cmdmeta.TierRead, cmdmeta.TierRead))
			AddStubs(g, nil, []StubSpec{{Path: "get", Tier: cmdmeta.TierRead, MaxTier: cmdmeta.TierRead}})
		},
		"empty path": func() { AddStubs(GroupCmd("g", "x"), nil, []StubSpec{{}}) },
		"leaf used as a group": func() {
			g := GroupCmd("g", "x")
			g.AddCommand(StubLeaf("get", "x", cmdmeta.TierRead, cmdmeta.TierRead))
			AddStubs(g, nil, []StubSpec{{Path: "get more", Tier: cmdmeta.TierRead, MaxTier: cmdmeta.TierRead}})
		},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()

			fn()
		}()
	}
}
