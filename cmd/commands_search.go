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
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

const defaultSearchLimit = 15

// briefCommand is one entry of `commands --brief --json`.
type briefCommand struct {
	Path   string `json:"path"`
	Tier   string `json:"tier"`
	DryRun string `json:"dryRun"`
	Args   string `json:"args"`
	Short  string `json:"short"`
}

func briefOf(infos []cmdmeta.CommandInfo) []briefCommand {
	out := make([]briefCommand, 0, len(infos))
	for _, i := range infos {
		out = append(out, briefCommand{Path: i.Path, Tier: i.Tier, DryRun: i.DryRun, Args: i.Args, Short: i.Short})
	}

	return out
}

// searchText is what a keyword is matched against, by weight: the path and
// the aliases on it, the short description, the flag names, and the long
// description with the examples.
type searchText struct {
	path, short, flags, long string
}

func searchTexts(root *cobra.Command) map[string]searchText {
	out := map[string]searchText{}

	for _, c := range cmdmeta.Leaves(root) {
		var path []string

		for p := c; p != nil && p.HasParent(); p = p.Parent() {
			path = append(path, p.Name()+" "+strings.Join(p.Aliases, " "))
		}

		var flags []string

		c.Flags().VisitAll(func(fl *pflag.Flag) { flags = append(flags, fl.Name) })

		out[cmdmeta.RelPath(c)] = searchText{
			path:  strings.ToLower(strings.Join(path, " ")),
			short: strings.ToLower(c.Short),
			flags: strings.ToLower(strings.Join(flags, " ")),
			long:  strings.ToLower(c.Long + " " + c.Example),
		}
	}

	return out
}

// score is 0 when a keyword matches nowhere (all) or no keyword matches
// (any), else the weighted sum of the matches.
func (t searchText) score(words []string, all bool) int {
	total, hits := 0, 0

	for _, w := range words {
		s := 0

		switch {
		case strings.Contains(t.path, w):
			s = 8
		case strings.Contains(t.short, w):
			s = 4
		case strings.Contains(t.flags, w):
			s = 2
		case strings.Contains(t.long, w):
			s = 1
		}

		if s == 0 && all {
			return 0
		}

		if s > 0 {
			hits++
		}

		total += s
	}

	if hits == 0 {
		return 0
	}

	return total
}

// searchCommands keeps the commands that match the keywords, best first.
// With no keywords the list is unchanged.
func searchCommands(f *factory.Factory, root *cobra.Command, infos []cmdmeta.CommandInfo, opts *commandsOpts) []cmdmeta.CommandInfo {
	words := make([]string, 0, len(opts.keywords))

	for _, k := range opts.keywords {
		for _, w := range strings.Fields(strings.ToLower(k)) {
			words = append(words, strings.TrimSuffix(w, "s"))
		}
	}

	if len(words) == 0 {
		return infos
	}

	texts := searchTexts(root)

	type hit struct {
		info  cmdmeta.CommandInfo
		score int
	}

	var hits []hit

	for _, all := range []bool{true, false} {
		for _, i := range infos {
			if i.Path == "commands" {
				continue
			}

			if s := texts[i.Path].score(words, all); s > 0 {
				hits = append(hits, hit{i, s})
			}
		}

		if len(hits) > 0 {
			break
		}
	}

	sort.SliceStable(hits, func(a, b int) bool { return hits[a].score > hits[b].score })

	out := make([]cmdmeta.CommandInfo, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.info)
	}

	if opts.limit > 0 && len(out) > opts.limit {
		fmt.Fprintf(f.IOStreams.Err, "%d more matches; add a keyword or --limit 0\n", len(out)-opts.limit)
		out = out[:opts.limit]
	}

	return out
}
