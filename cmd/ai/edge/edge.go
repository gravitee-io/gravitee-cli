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

// Package edge holds `gctl ai edge` (wp1-discovery): the edge module's
// configuration, validation, daemon, daemon authentication, agent templates
// and edge APIs.
package edge

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aileaf"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

// NewEdgeCmd builds `gctl ai edge`.
func NewEdgeCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("edge", "Inspect and change the edge module: configuration, daemon authentication and edge APIs")
	aicmd.ROHelp(cmd, "Inspect the edge module: configuration, validation, daemon and edge APIs", "")

	cmd.AddCommand(newConfigGroup(f), newDaemonGroup(f), newDaemonAuthGroup(f), newAgentTemplateGroup(f),
		newAPIGroup(f), newPlatformURLsCmd(f))

	return cmd
}

// read builds a read leaf printing one redacted object.
func read(f *factory.Factory, use, short, long, example string, args cobra.PositionalArgs, fetch aileaf.ObjectFetch) *cobra.Command {
	return aileaf.ReadLeaf(f, aileaf.Help{Use: use, Short: short, Long: long, Example: example}, args, fetch)
}

func newDaemonGroup(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("daemon", "Inspect the edge daemon")
	cmd.AddCommand(read(f, "get", "Show the edge daemon version and environment",
		"Show the edge daemon: {version, environmentId} (GET {EDGE}/daemon).",
		"  gctl ai edge daemon get -o json", aicmd.NoArgs,
		func(svc gamma.Service, _ []string) ([]byte, error) { return svc.EdgeDaemon() }))

	return cmd
}

func newPlatformURLsCmd(f *factory.Factory) *cobra.Command {
	return read(f, "platform-urls", "Show the edge platform URLs",
		"Show the platform URLs the edge module advertises (GET {EDGE}/platform-urls).",
		"  gctl ai edge platform-urls -o json", aicmd.NoArgs,
		func(svc gamma.Service, _ []string) ([]byte, error) { return svc.EdgePlatformURLs() })
}

func newAgentTemplateGroup(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("agent-template", "Browse edge agent templates")

	list := &cobra.Command{
		Use:   "list",
		Short: "List edge agent templates",
		Long: "List the intercepted-agent templates the edge module knows (GET {EDGE}/agents). A template id is " +
			"the --agent of 'gctl ai edge api create'.",
		Example: "  gctl ai edge agent-template list\n  gctl ai edge agent-template list -o json",
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			svc, err := aileaf.Service(f)
			if err != nil {
				return err
			}

			page, err := svc.EdgeAgentTemplates()
			if err != nil {
				return err
			}

			return aileaf.PrintPage(f, page, []aicmd.Column{
				aileaf.Col("ID", "id"), aileaf.Col("NAME", "name"), aileaf.Col("CONFIGURABLE", "configurable"),
			})
		},
	}

	cmdmeta.MarkRead(list)
	cmdmeta.Surfaces(list, cmdmeta.SurfaceGamma)
	cmd.AddCommand(list)

	return cmd
}
