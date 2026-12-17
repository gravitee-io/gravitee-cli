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

// Package agent holds `gctl ai agent` (owner: wp5-agent): catalog agents,
// their catalog lifecycle, A2A cards, the kill switch, lineage, gateway
// subscriptions and the identity binding.
package agent

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/factory"
)

// NewAgentCmd builds the group.
func NewAgentCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("agent", "Manage catalog agents and operate their kill switch", "agents")
	aicmd.ROHelp(cmd, "Inspect catalog agents and their kill-switch state", "")

	cmd.AddCommand(
		newListCmd(f),
		newGetCmd(f),
		newSwitchCmd(f),
		newStopCmd(f),
		newStartCmd(f),
		newCreateCmd(f),
		newUpdateCmd(f),
		newDeleteCmd(f),
		newPublishCmd(f),
		newUnpublishCmd(f),
		newRetireCmd(f),
		newFilterValuesCmd(f),
		newLineageCmd(f),
		newSubscriptionsCmd(f),
		newCardCmd(f),
		newIdentityCmd(f),
	)

	return cmd
}
