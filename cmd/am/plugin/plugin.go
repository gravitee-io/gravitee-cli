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

package plugin

import (
	"github.com/spf13/cobra"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
)

var pluginTypes = map[string]string{
	"idp":          "identities",
	"factor":       "factors",
	"certificate":  "certificates",
	"policy":       "policies",
	"resource":     "resources",
	"reporter":     "reporters",
	"botdetection": "bot-detections",
}

// NewPluginCmdRO creates the plugin command with read-only subcommands.
func NewPluginCmdRO(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "plugin",
		Short: "Explore and create resources from plugin schemas",
		Args:  cobra.NoArgs,
	}
	cmdutil.AddOutputFlags(cmd, f)
	cmd.AddCommand(newListCmd(f))
	cmd.AddCommand(newSchemaCmd(f))
	return cmd
}

// NewPluginCmd creates the plugin parent command with all subcommands.
func NewPluginCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "plugin",
		Short: "Explore and create resources from plugin schemas",
		Args:  cobra.NoArgs,
	}
	cmdutil.AddOutputFlags(cmd, f)
	cmd.AddCommand(newListCmd(f))
	cmd.AddCommand(newSchemaCmd(f))
	cmd.AddCommand(newCreateCmd(f))
	return cmd
}
