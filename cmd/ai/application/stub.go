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

// Package application holds `gctl ai application`: the AIM application
// picker and a simple application create. Applications with a client
// configuration (OAuth, mTLS) are created with `gctl apim application
// create` or the Application apply kind.
package application

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// NewApplicationCmd builds the group.
func NewApplicationCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("application", "Applications that subscribe to AI proxies", "applications")
	cmd.Long = "Applications that subscribe to AI proxies. For an application with an OAuth, mTLS or other " +
		"client configuration, see 'gctl apim application' and the Application apply kind."
	cmd.AddCommand(newListCmd(f), newCreateCmd(f))

	return cmd
}

func newListCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the applications that can subscribe to AI proxies",
		Long: "List the applications the AIM subscription picker offers (id, name, owner). Create one with " +
			"'gctl ai application create --name <name>', or 'gctl apim application create' or the Application " +
			"apply kind for a client configuration.",
		Example: `  gctl ai application list
  gctl ai application list -o id`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			p, err := f.AI().ListAIMApplications()
			if err != nil {
				return err
			}

			return aiop.PrintList(f, p.Items, p.TotalCount, p.Truncated, []aicmd.Column{
				aiop.Col("ID", "id"), aiop.Col("NAME", "name"), aiop.Col("OWNER", "ownerName"),
			})
		},
	}

	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)
	cmdmeta.UntrustedOutputFields(cmd, "name", "ownerName")

	return cmd
}
