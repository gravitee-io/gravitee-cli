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

// Package a2aproxy holds `gctl ai a2a-proxy` (owner: wp5-agent, moved from
// WP4): A2A proxies, which front a catalog agent (or any A2A endpoint)
// through the gateway. The AIM routes have no published spec; the request
// shapes come from spike SB-A2A-1.
package a2aproxy

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/agent/leafkit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/factory"
)

// NewA2AProxyCmd builds the group.
func NewA2AProxyCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("a2a-proxy", "Manage A2A proxies", "a2a-proxies", "a2a")
	aicmd.ROHelp(cmd, "Browse A2A proxies", "")

	cmd.AddCommand(
		newListCmd(f), newGetCmd(f), newAgentOptionsCmd(f), newExportCmd(f),
		newCreateCmd(f), newImportCmd(f), newReimportCmd(f), newDuplicateCmd(f),
		newSetConnectionCmd(f), newDeployCmd(f), newDeleteCmd(f),
	)

	return cmd
}

func spec(use, short string, args []string, tier string) leafkit.Spec {
	return leafkit.Spec{Use: use, Short: short, Args: args, Tier: tier}
}
