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

// Package instance holds the gctl apim instance commands: the gateway
// instances that report to the management API.
package instance

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
)

// NewInstanceCmd creates the instance command. Both leaves read, so gctl and
// gctl-ro register the same tree.
func NewInstanceCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "instance",
		Aliases: []string{"instances"},
		Short:   "List gateway instances (state, version, tags, last heartbeat)",
		Long: `List the gateway instances that report to the management API: their state,
version, sharding tags, start time and last heartbeat.

An instance is keyed by the id of its start event (the EVENT column); 'get'
also accepts the gateway id (the ID column).
` + apim.OutageHelp,
		Args: cobra.NoArgs,
		// A runnable group rejects an unknown subcommand (exit non-zero)
		// instead of printing help and exiting 0.
		RunE: func(c *cobra.Command, _ []string) error { return c.Help() },
	}

	cmdutil.AddOutputFlags(cmd, f)

	cmd.AddCommand(newListCmd(f))
	cmd.AddCommand(newGetCmd(f))

	return cmd
}

func readLeaf(cmd *cobra.Command) *cobra.Command {
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	return cmd
}
