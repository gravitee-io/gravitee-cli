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
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/cmdmeta"
)

// StubSpec describes one hidden stub leaf of the Phase-1b inventory by its
// path below the group that AddStubs receives.
type StubSpec struct {
	Path             string   // words below the group, e.g. "am domain list"
	Args             string   // positional arguments for Use, e.g. "<domainId>"
	Short            string   // one-line help
	Tier             string   // base tier (cmdmeta.Tier*)
	MaxTier          string   // highest tier it can reach (SEC-06)
	Surfaces         []string // API surfaces it calls (cmdmeta.Surface*)
	SecurityRelevant bool     // T6: grants access (R7)
	ExcludeFromRO    bool     // a read leaf that bulk-exports personal data (07 P1b-10)
}

// StubGroup is the help of an intermediate group that AddStubs creates.
type StubGroup struct {
	Short   string
	ROShort string // help in gctl-ro; "" keeps Short
}

// AddStubs adds hidden stub leaves below parent. Intermediate groups are
// reused when they exist and otherwise created from groups, keyed by their
// path below parent ("am domain"). A missing group help or a leaf that
// already exists is a programming error and panics, so the tree tests catch
// it. Area work packages replace a stub by deleting its spec and adding the
// real command in its place.
func AddStubs(parent *cobra.Command, groups map[string]StubGroup, stubs []StubSpec) {
	for _, s := range stubs {
		words := strings.Fields(s.Path)
		if len(words) == 0 {
			panic("aicmd.AddStubs: empty stub path below " + parent.CommandPath())
		}

		at := parent

		for i, w := range words[:len(words)-1] {
			at = childGroup(at, w, strings.Join(words[:i+1], " "), groups)
		}

		name := words[len(words)-1]
		if findChild(at, name) != nil {
			panic(fmt.Sprintf("aicmd.AddStubs: %s %s already exists", at.CommandPath(), name))
		}

		use := name
		if s.Args != "" {
			use += " " + s.Args
		}

		leaf := StubLeaf(use, s.Short, s.Tier, s.MaxTier)
		cmdmeta.Surfaces(leaf, s.Surfaces...)

		if s.SecurityRelevant {
			cmdmeta.SecurityRelevant(leaf)
		}

		if s.ExcludeFromRO {
			cmdmeta.ExcludeFromRO(leaf)
		}

		at.AddCommand(leaf)
	}
}

func childGroup(at *cobra.Command, name, key string, groups map[string]StubGroup) *cobra.Command {
	if c := findChild(at, name); c != nil {
		if !c.HasSubCommands() {
			panic(fmt.Sprintf("aicmd.AddStubs: %s is a leaf, not a group", c.CommandPath()))
		}

		return c
	}

	g, ok := groups[key]
	if !ok || g.Short == "" {
		panic(fmt.Sprintf("aicmd.AddStubs: no help for the new group %q below %s", key, at.CommandPath()))
	}

	c := GroupCmd(name, g.Short)
	if g.ROShort != "" {
		ROHelp(c, g.ROShort, "")
	}

	at.AddCommand(c)

	return c
}

func findChild(at *cobra.Command, name string) *cobra.Command {
	for _, c := range at.Commands() {
		if c.Name() == name {
			return c
		}
	}

	return nil
}
