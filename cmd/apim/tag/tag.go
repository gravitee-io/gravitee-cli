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

// Package tag holds the gctl apim tag commands: the sharding tags of the
// organization, which decide which gateways deploy an API.
package tag

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
)

const tagLong = `Manage the sharding tags of the organization. A gateway started with tags
(gravitee.yml 'tags', or GRAVITEE_TAGS) deploys only the APIs that carry one of
them; set the tags of an API with 'gctl apim api set-tags'. Tags belong to the
organization: every environment shares them. APIs reference a tag by its key.

'gctl apim instance list' shows the tags of each running gateway; 'gctl am org
tag' manages the sharding tags of Access Management, which are separate.`

// NewTagCmdRO creates the tag command with its read-only subcommands.
func NewTagCmdRO(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "tag",
		Aliases: []string{"tags"},
		Short:   "Manage sharding tags",
		Long:    tagLong,
		Args:    cobra.NoArgs,
		// A runnable group rejects an unknown subcommand (exit non-zero)
		// instead of printing help and exiting 0.
		RunE: func(c *cobra.Command, _ []string) error { return c.Help() },
	}

	cmdutil.AddOutputFlags(cmd, f)

	cmd.AddCommand(newListCmd(f))

	return cmd
}

// NewTagCmd creates the tag command with all subcommands.
func NewTagCmd(f *factory.Factory) *cobra.Command {
	cmd := NewTagCmdRO(f)

	cmd.AddCommand(newCreateCmd(f))
	cmd.AddCommand(newDeleteCmd(f))

	return cmd
}

func annotate(cmd *cobra.Command, tier string) *cobra.Command {
	switch tier {
	case cmdmeta.TierRead:
		cmdmeta.MarkRead(cmd)
	case cmdmeta.TierDangerous:
		cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	default:
		cmdmeta.MarkWrite(cmd, cmdmeta.DryRunNone)
	}

	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	return cmd
}
