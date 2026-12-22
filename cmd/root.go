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

	aigroup "gravitee.io/gctl/cmd/ai"
	amcmd "gravitee.io/gctl/cmd/am"
	apimcmd "gravitee.io/gctl/cmd/apim"
	contextcmd "gravitee.io/gctl/cmd/context"
	deploycmd "gravitee.io/gctl/cmd/deploy"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// debugHelp is deliberately explicit so nobody "fixes" --debug to print
// bodies.
const debugHelp = "Show HTTP methods, paths and status codes (never bodies)"

// NewRootCmd creates the root gctl command.
func NewRootCmd(version string) *cobra.Command {
	cmd, _ := newRootCmd(version)

	return cmd
}

func newRootCmd(version string) (*cobra.Command, *factory.Factory) {
	f := &factory.Factory{
		IOStreams: factory.DefaultIOStreams(),
		Version:   version,
	}
	// gctl redacts everything it prints too, unless --show-secrets.
	secureStreams(f, false)

	cmd := &cobra.Command{
		Use:           "gctl",
		Short:         "gctl - Gravitee CLI",
		Long:          "gctl is a command-line interface for the Gravitee platform.",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	cmd.PersistentFlags().StringVar(&f.Overrides.Context, "context", "", "Override context")
	cmd.PersistentFlags().StringVar(&f.Overrides.Org, "org", "", "Override organization ID")
	cmd.PersistentFlags().StringVar(&f.Overrides.EnvID, "env", "", "Override environment ID")
	cmd.PersistentFlags().BoolVar(&f.Debug, "debug", false, debugHelp)
	addShowSecretsFlag(cmd, f)
	// cobra's own error stream is redacted too.
	cmd.SetErr(f.IOStreams.Err)

	cmd.AddCommand(newLoginCmd(f))
	cmd.AddCommand(contextcmd.NewContextCmd(f))
	cmd.AddCommand(newCompletionCmd())
	cmd.AddCommand(newVersionCmd(f, version))

	cmd.AddCommand(apimcmd.NewAPIMCmd(f))
	cmd.AddCommand(amcmd.NewAMCmd(f))
	cmd.AddCommand(aigroup.NewAICmd(f))
	cmd.AddCommand(deploycmd.NewDeployCmd(f))
	cmd.AddCommand(newCommandsCmd(f, func() *cobra.Command { return NewRootCmdRO(version) }))
	addInterceptDryRun(cmd)
	installAgentHelp(cmd)

	return cmd, f
}

// NewRootCmdRO creates the root gctl-ro command with read-only subcommands only.
func NewRootCmdRO(version string) *cobra.Command {
	cmd, _ := newRootCmdRO(version)

	return cmd
}

func newRootCmdRO(version string) (*cobra.Command, *factory.Factory) {
	f := &factory.Factory{
		IOStreams: factory.DefaultIOStreams(),
		Version:   version,
		ReadOnly:  true,
	}
	// gctl-ro redacts everything it prints, for every product, always.
	secureStreams(f, true)

	cmd := &cobra.Command{
		Use:           "gctl-ro",
		Short:         "gctl-ro - Gravitee CLI (read-only)",
		Long:          "gctl-ro is a read-only command-line interface for the Gravitee platform. Only commands that do not modify state are available.",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	// cobra's own error stream is redacted too.
	cmd.SetErr(f.IOStreams.Err)

	cmd.PersistentFlags().StringVar(&f.Overrides.Context, "context", "", "Override context")
	cmd.PersistentFlags().StringVar(&f.Overrides.Org, "org", "", "Override organization ID")
	cmd.PersistentFlags().StringVar(&f.Overrides.EnvID, "env", "", "Override environment ID")
	cmd.PersistentFlags().BoolVar(&f.Debug, "debug", false, debugHelp)

	cmd.AddCommand(newLoginCmd(f))
	cmd.AddCommand(contextcmd.NewContextCmdRO(f))
	cmd.AddCommand(newCompletionCmd())
	cmd.AddCommand(newVersionCmd(f, version))

	cmd.AddCommand(apimcmd.NewAPIMCmdRO(f))
	cmd.AddCommand(amcmd.NewAMCmdRO(f))
	cmd.AddCommand(aigroup.NewAICmdRO(f))
	cmd.AddCommand(deploycmd.NewDeployCmdRO(f))
	cmd.AddCommand(newCommandsCmd(f, nil))
	installAgentHelp(cmd)

	return cmd, f
}

// Execute runs the root command.
func Execute(version string) int {
	cmd, f := newRootCmd(version)

	return run(cmd, f, os.Args[1:])
}

// ExecuteRO runs the read-only root command.
func ExecuteRO(version string) int {
	cmd, f := newRootCmdRO(version)

	return run(cmd, f, os.Args[1:])
}

// helpAsFlag rewrites "help ai <path…>" as "ai <path…> --help", so the help
// command follows the ai contract: an unknown or (in gctl-ro) pruned ai
// command exits 2 instead of printing the nearest group's help with exit 0.
// Other subtrees keep cobra's help command unchanged.
func helpAsFlag(args []string) []string {
	if len(args) < 2 || args[0] != "help" || args[1] != "ai" {
		return args
	}

	return append(append([]string{}, args[1:]...), "--help")
}

// run executes the tree. Errors from the ai subtree and from `commands` are
// routed through the clierr contract (exit code plus envelope), and so are
// those of an apim command run with -o json or -o yaml; every other case
// keeps the house behaviour ("Error: …", exit 1) unchanged.
func run(cmd *cobra.Command, f *factory.Factory, args []string) int {
	if f.ReadOnly && asksShowSecrets(args) {
		return refuseShowSecretsRO(f, cmd, args)
	}

	args = fullHelpArgs(cmd, args)
	aicmd.SetInvocation(cmd.Name(), args)
	cmd.SetArgs(helpAsFlag(args))

	agentOut := findAgentOutput(f.IOStreams.Out)
	if agentOut != nil {
		if target, _, err := cmd.Find(args); err == nil {
			agentOut.id = strings.ReplaceAll(cmdmeta.RelPath(target), " ", "-")
		}
	}

	executed, err := cmd.ExecuteC()
	noteAuthOutcome(f, err)

	if f.DryRun != nil {
		if code, done := finishDryRun(f, executed, err, args); done {
			if agentOut != nil {
				agentOut.finish(f.IOStreams.Err)
			}

			return code
		}
	}

	if agentOut != nil {
		agentOut.finish(f.IOStreams.Err)
	}

	if err == nil {
		return 0
	}

	if inContract(executed, err) || structuredProduct(executed, args) {
		return renderContractError(f, executed, withPrefixHint(f, withAuthHint(f, err)), args)
	}

	// The error line can carry a server body that echoes a value gctl sent
	// (a credential from an export or a -f file): it is scrubbed of the
	// known secrets, and goes through the redacting stream (gctl-ro, and
	// gctl without --show-secrets).
	errOut := aicmd.NewScrubWriter(f.IOStreams.Err)

	fmt.Fprintln(errOut, "Error:", err)

	if authRefused(err) {
		if hint := authHint(f); hint != "" {
			fmt.Fprintln(errOut, "Hint:", hint)
		}
	}

	if hint := prefixHint(f, err); hint != "" {
		fmt.Fprintln(errOut, "Hint:", hint)
	}

	return 1
}
