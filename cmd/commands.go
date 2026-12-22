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
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/redact"
)

type commandsOpts struct {
	prefix        string
	tier          string
	keywords      []string
	limit         int
	asJSON        bool
	brief         bool
	includeHidden bool
}

// newCommandsCmd builds `gctl commands`, the machine-readable command tree.
// roTree builds the gctl-ro tree for availableInReadOnly; nil means this IS
// the read-only binary, so every listed leaf is available in it.
func newCommandsCmd(f *factory.Factory, roTree func() *cobra.Command) *cobra.Command {
	opts := &commandsOpts{}

	cmd := &cobra.Command{
		Short: "List every command with its metadata (tier, flags, examples)",
		Use:   "commands [keyword...]",
		Long: "List every leaf command. With --json, each entry carries path, flags, tier, max tier, idempotent, " +
			"dry-run mode, requires, surfaces and availableInReadOnly, so agents never need to scrape --help. " +
			"Keywords search the path, aliases, description, flags and examples, best match first (every keyword " +
			"must match; when no command matches them all, any keyword does), and keep the best --limit matches. " +
			"--brief keeps path, tier, dryRun, args and short in the JSON.",
		Example: `  gctl commands mcp proxy flows
  gctl commands --brief --json api key revoke
  gctl commands --json --prefix ai
  gctl commands --tier dangerous`,
		Args: cobra.ArbitraryArgs,
		RunE: func(c *cobra.Command, args []string) error {
			opts.keywords = args

			return runCommands(f, c.Root(), roTree, opts)
		},
	}

	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd)

	cmd.Flags().BoolVar(&opts.asJSON, "json", false, "Print JSON (also enabled by GCTL_OUTPUT=json)")
	cmd.Flags().StringVar(&opts.prefix, "prefix", "", "Only commands whose path starts with these words (e.g. \"ai mcp-proxy\")")
	cmd.Flags().StringVar(&opts.tier, "tier", "", "Only commands of this tier: read, write or dangerous")
	cmd.Flags().BoolVar(&opts.brief, "brief", false, "With --json, keep only path, tier, dryRun, args and short")
	cmd.Flags().IntVar(&opts.limit, "limit", defaultSearchLimit, "With keywords, the most matches to list (0: all)")
	cmd.Flags().BoolVar(&opts.includeHidden, "include-hidden", false, "Also list hidden commands, such as unimplemented stubs")
	cmdmeta.FlagEnum(cmd, "tier", cmdmeta.TierRead, cmdmeta.TierWrite, cmdmeta.TierDangerous)

	return cmd
}

func runCommands(f *factory.Factory, root *cobra.Command, roTree func() *cobra.Command, opts *commandsOpts) error {
	if opts.tier != "" && cmdmeta.TierRank(opts.tier) > cmdmeta.TierRank(cmdmeta.TierDangerous) {
		return clierr.Usage("invalid --tier %q", clierr.Sanitize(opts.tier)).
			WithHint("allowed values are read, write, dangerous")
	}

	var roPaths map[string]bool
	if roTree != nil {
		roPaths = cmdmeta.PathSet(roTree())
	} else {
		roPaths = cmdmeta.PathSet(root)
	}

	infos := filterCommands(cmdmeta.Walk(root, roPaths), opts)
	infos = searchCommands(f, root, infos, opts)

	if opts.asJSON || os.Getenv("GCTL_OUTPUT") == clierr.FormatJSON {
		var data []byte

		var err error

		if opts.brief {
			data, err = redact.Marshal(briefOf(infos))
		} else {
			data, err = redact.Marshal(infos)
		}
		if err != nil {
			return fmt.Errorf("failed to encode commands: %w", err)
		}

		var pretty any
		_ = json.Unmarshal(data, &pretty)

		p := printer.New(printer.FormatJSON, f.IOStreams.Out, f.IOStreams.Err, false, false)

		return p.PrintDetail(pretty)
	}

	p := printer.New(printer.FormatTable, f.IOStreams.Out, f.IOStreams.Err, false, false)

	return p.PrintList(infos, []printer.Column{
		{Name: "Path", Value: func(i any) string { return field(i, "path") }},
		{Name: "Tier", Value: func(i any) string { return field(i, "tier") }},
		{Name: "RO", Value: func(i any) string { return field(i, "availableInReadOnly") }},
		{Name: "Short", Value: func(i any) string { return field(i, "short") }},
	})
}

func filterCommands(infos []cmdmeta.CommandInfo, opts *commandsOpts) []cmdmeta.CommandInfo {
	prefix := strings.Fields(opts.prefix)
	out := make([]cmdmeta.CommandInfo, 0, len(infos))

	for _, info := range infos {
		if info.Hidden && !opts.includeHidden {
			continue
		}

		if opts.tier != "" && info.Tier != opts.tier {
			continue
		}

		if !hasWordPrefix(strings.Fields(info.Path), prefix) {
			continue
		}

		out = append(out, info)
	}

	return out
}

func hasWordPrefix(words, prefix []string) bool {
	if len(prefix) > len(words) {
		return false
	}

	for i, p := range prefix {
		if words[i] != p {
			return false
		}
	}

	return true
}

func field(item any, key string) string {
	m, ok := item.(map[string]any)
	if !ok {
		return ""
	}

	switch v := m[key].(type) {
	case string:
		return v
	case bool:
		if v {
			return "yes"
		}

		return "no"
	default:
		return ""
	}
}
