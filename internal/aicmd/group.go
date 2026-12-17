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

// Package aicmd holds the shared helpers of the gctl ai command tree: group
// commands, argument validators, output flags and printers, list/action/plan
// envelopes, confirmation tokens, target integrity, output scrubbing and
// sanitising, and time windows. It may import factory.
package aicmd

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
)

// GroupCmd builds a non-leaf command. Unknown subcommands exit 2 (usage), not
// 0, because the group is runnable (RunE prints help) and rejects arguments.
// That holds with --help too: see groupHelp.
func GroupCmd(use, short string, aliases ...string) *cobra.Command {
	cmd := &cobra.Command{
		Use:     use,
		Short:   short,
		Aliases: aliases,
		Args:    NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}

	h := &groupHelp{cmd: cmd}
	cmd.Flags().VarPF(h, "help", "h", "help for "+cmd.Name()).NoOptDefVal = "true"

	return cmd
}

// groupHelp is a group's -h/--help flag. Cobra resolves the deepest known
// command first, so "gctl-ro ai agent stop --help" (stop pruned from gctl-ro)
// lands on the agent group with "stop" left over, and cobra's own help flag
// would print the group's help and exit 0: an agent would conclude the verb
// exists (05 RO-7). This flag reports itself set only when no positional
// argument is left over; otherwise cobra goes on to Args (NoArgs), which
// turns the unknown subcommand into a usage error (exit 2).
//
// Cobra reads the flag through Flags().GetBool after parsing, which calls
// String, so the decision is taken there.
type groupHelp struct {
	cmd *cobra.Command
	set bool
}

func (h *groupHelp) String() string {
	return strconv.FormatBool(h.set && len(h.cmd.Flags().Args()) == 0)
}

func (h *groupHelp) Set(v string) error {
	b, err := strconv.ParseBool(v)
	if err != nil {
		return err
	}

	h.set = b

	return nil
}

func (h *groupHelp) Type() string {
	return "bool"
}

// NoArgs rejects any positional argument with a usage error. On a group this
// is what turns an unknown subcommand into exit 2.
func NoArgs(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return nil
	}

	if cmd.HasSubCommands() {
		return clierr.Usage("unknown command %q for %q", clierr.Sanitize(args[0]), cmd.CommandPath()).
			WithHint(fmt.Sprintf("run '%s --help' to list the available commands", cmd.CommandPath()))
	}

	return clierr.Usage("%q accepts no arguments, got %d", cmd.CommandPath(), len(args)).
		WithHint(fmt.Sprintf("run '%s --help' for usage", cmd.CommandPath()))
}

// ExactArgs requires exactly the named positional arguments.
func ExactArgs(names ...string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) == len(names) {
			return nil
		}

		return clierr.Usage("%q requires %d argument(s) (%s), got %d",
			cmd.CommandPath(), len(names), strings.Join(names, ", "), len(args)).
			WithHint(fmt.Sprintf("run '%s --help' for usage", cmd.CommandPath()))
	}
}

// MaximumArgs allows at most n positional arguments.
func MaximumArgs(n int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) <= n {
			return nil
		}

		return clierr.Usage("%q accepts at most %d argument(s), got %d", cmd.CommandPath(), n, len(args)).
			WithHint(fmt.Sprintf("run '%s --help' for usage", cmd.CommandPath()))
	}
}

// StubLeaf builds a hidden placeholder leaf that a later work package
// replaces. It carries its final tier metadata from day one, so tier, RO and
// golden tests cover it before it is implemented.
func StubLeaf(use, short, tier, maxTier string) *cobra.Command {
	cmd := &cobra.Command{
		Use:    use,
		Short:  short,
		Hidden: true,
		Args:   cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return clierr.Unsupported("%q is not implemented yet", cmd.CommandPath())
		},
	}

	switch tier {
	case cmdmeta.TierWrite:
		cmdmeta.MarkWrite(cmd, cmdmeta.DryRunNone)
	case cmdmeta.TierDangerous:
		cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunNone)
	default:
		cmdmeta.MarkRead(cmd)
	}

	cmdmeta.MaxTier(cmd, maxTier)
	cmdmeta.MarkStub(cmd)

	return cmd
}

// roShortKey and roLongKey hold the help a group shows in gctl-ro, where its write
// verbs are pruned (review F8).
const (
	roShortKey = "gctl.io/ro-short"
	roLongKey  = "gctl.io/ro-long"
)

// ROHelp sets the Short (and, when long is not empty, the Long) help a group
// shows in gctl-ro. Use it on every group whose help mentions a write verb.
func ROHelp(cmd *cobra.Command, short, long string) *cobra.Command {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}

	cmd.Annotations[roShortKey] = short
	if long != "" {
		cmd.Annotations[roLongKey] = long
	}

	return cmd
}

// ReadOnlyTree removes every leaf whose max tier is not read, and every
// read leaf marked ExcludeFromRO (07 P1b-10), then every group left without
// children, and switches each group to its read-only help (ROHelp). It is
// how each group builds its gctl-ro variant from the full tree (RO-1, RO-3).
// Pruning goes by max tier, not base tier: a read leaf that can escalate to
// a write is not read-only (SEC-06).
func ReadOnlyTree(cmd *cobra.Command) *cobra.Command {
	if s := cmd.Annotations[roShortKey]; s != "" {
		cmd.Short = s
	}

	if l := cmd.Annotations[roLongKey]; l != "" {
		cmd.Long = l
	}

	for _, child := range cmd.Commands() {
		if child.HasSubCommands() {
			ReadOnlyTree(child)

			if !child.HasSubCommands() {
				cmd.RemoveCommand(child)
			}

			continue
		}

		if cmdmeta.MaxTierOf(child) != cmdmeta.TierRead || cmdmeta.IsExcludedFromRO(child) {
			cmd.RemoveCommand(child)
		}
	}

	return cmd
}
