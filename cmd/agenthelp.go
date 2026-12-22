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
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/cmdmeta"
)

// EnvHelp chooses the --help form: "short" or "full". Unset, the short
// form is used when an agent runs gctl (GCTL_AGENT set, or CLAUDECODE=1,
// which Claude Code sets for the commands it runs).
const EnvHelp = "GCTL_HELP"

// keyFullHelp marks the root when `help --full` was asked.
const keyFullHelp = "gctl.io/full-help"

// summaryMax caps the description of the short form, in bytes; it is cut at
// a sentence end.
const summaryMax = 320

func shortHelpWanted(c *cobra.Command) bool {
	if c.Root().Annotations[keyFullHelp] == "true" {
		return false
	}

	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnvHelp))) {
	case "short":
		return true
	case "full":
		return false
	}

	return strings.TrimSpace(os.Getenv(aicmd.EnvAgent)) != "" || os.Getenv("CLAUDECODE") == "1"
}

// fullHelpArgs strips --full from "help … --full" and marks the root, so
// the help that follows is the full form.
func fullHelpArgs(root *cobra.Command, args []string) []string {
	if len(args) == 0 || args[0] != "help" {
		return args
	}

	out := make([]string, 0, len(args))

	for _, a := range args {
		if a == "--full" {
			if root.Annotations == nil {
				root.Annotations = map[string]string{}
			}

			root.Annotations[keyFullHelp] = "true"

			continue
		}

		out = append(out, a)
	}

	return out
}

// installAgentHelp wraps the help of root and of its children that set
// their own (apim and am print a context header): an agent gets the short
// form, anyone else the help as before.
func installAgentHelp(root *cobra.Command) {
	wrap := func(c *cobra.Command) {
		inner := c.HelpFunc()
		c.SetHelpFunc(func(cmd *cobra.Command, args []string) {
			if shortHelpWanted(cmd) {
				fmt.Fprint(cmd.OutOrStdout(), shortHelp(cmd))

				return
			}

			inner(cmd, args)
		})
	}

	wrap(root)

	for _, c := range root.Commands() {
		if c.Name() == "apim" || c.Name() == "am" {
			wrap(c)
		}
	}
}

// shortHelp is the agent form of --help: the first sentences of the
// description, usage, subcommands or the write contract, the command's own
// flags, two examples and a pointer to the full text. Global flags are
// named, not described.
func shortHelp(c *cobra.Command) string {
	var b strings.Builder

	desc := c.Long
	if desc == "" {
		desc = c.Short
	}

	b.WriteString(summary(desc))
	b.WriteString("\n\nUsage: " + c.UseLine() + "\n")

	if c.HasAvailableSubCommands() {
		b.WriteString("\nCommands:\n")

		for _, s := range c.Commands() {
			if !s.IsAvailableCommand() {
				continue
			}

			tag := ""
			if !s.HasAvailableSubCommands() {
				tag = " [" + tierOf(s) + "]"
			}

			fmt.Fprintf(&b, "  %s%s  %s\n", s.Name(), tag, s.Short)
		}
	} else if line := writeContract(c); line != "" {
		b.WriteString(line + "\n")
	}

	if flags := ownFlags(c); flags != "" {
		b.WriteString("\nFlags:\n" + flags)
	}

	if ex := examples(c.Example, 2); ex != "" {
		b.WriteString("\nExamples:\n" + ex)
	}

	path := cmdmeta.RelPath(c)
	fmt.Fprintf(&b, "\nGlobal: --context --org --env -o table|json|yaml|id -q --debug\nFull help: %s help --full %s\n",
		c.Root().Name(), path)

	return b.String()
}

func tierOf(c *cobra.Command) string {
	if t := cmdmeta.Tier(c); t != "" {
		return t
	}

	return cmdmeta.GuessTier(c.Name())
}

// writeContract is one line on how a write leaf is confirmed.
func writeContract(c *cobra.Command) string {
	tier := tierOf(c)
	if tier == cmdmeta.TierRead {
		return ""
	}

	switch c.Annotations[cmdmeta.KeyDryRun] {
	case cmdmeta.DryRunClient, cmdmeta.DryRunServer:
		return "Tier " + tier + ": --dry-run -o json prints the plan, its confirm token and the next command; " +
			"run it again with --confirm <token>."
	case cmdmeta.DryRunIntercept:
		return "Tier " + tier + ": --dry-run prints the first request it would send and sends nothing."
	}

	return "Tier " + tier + "."
}

// summary keeps whole sentences of the first paragraph up to summaryMax.
func summary(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "\n\n"); i >= 0 {
		s = s[:i]
	}

	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= summaryMax {
		return s
	}

	cut := strings.LastIndex(s[:summaryMax], ". ")
	if cut < 40 {
		return strings.TrimSpace(s[:summaryMax]) + "…"
	}

	return s[:cut+1] + " (more: --full)"
}

func ownFlags(c *cobra.Command) string {
	fs := pflag.NewFlagSet(c.Name(), pflag.ContinueOnError)

	c.LocalNonPersistentFlags().VisitAll(func(fl *pflag.Flag) {
		if fl.Hidden || fl.Name == "help" || fl.Name == "yes" {
			return
		}

		fs.AddFlag(fl)
	})

	return fs.FlagUsages()
}

func examples(ex string, n int) string {
	var out []string

	for _, l := range strings.Split(ex, "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}

		out = append(out, "  "+strings.TrimSpace(l))
		if len(out) == n {
			break
		}
	}

	if len(out) == 0 {
		return ""
	}

	return strings.Join(out, "\n") + "\n"
}
