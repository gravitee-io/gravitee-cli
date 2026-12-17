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

// Package deployable holds `gctl ai deployable` (wp11-platform): the settings,
// lifecycle, members, groups, metadata, notifications and alerts of any AI
// proxy (LLM, MCP or A2A) through {AIM}/deployable/{apiId}.
package deployable

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/factory"
)

// NewDeployableCmd builds the group.
func NewDeployableCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("deployable", "Manage the settings, members, metadata and alerts of an AI API")
	aicmd.ROHelp(cmd, "Inspect the settings, members, metadata and alerts of an AI API",
		"Inspect the settings, audit log, lineage, members, groups, metadata and alerts of an LLM, MCP or A2A proxy.")
	cmd.Long = "Manage the settings, lifecycle, members, groups, metadata, notifications and alerts of an LLM, MCP or A2A " +
		"proxy. The argument is the API id (the AIM proxy id)."

	member := aicmd.GroupCmd("member", "Manage the members of an AI API")
	aicmd.ROHelp(member, "Browse the members of an AI API", "")
	member.AddCommand(newMemberListCmd(f), newMemberAddCmd(f), newMemberUpdateCmd(f), newMemberRemoveCmd(f))

	group := aicmd.GroupCmd("group", "Manage the groups of an AI API")
	aicmd.ROHelp(group, "Browse the groups of an AI API", "")
	group.AddCommand(newGroupSetCmd(f), newGroupMembersCmd(f))

	metadata := aicmd.GroupCmd("metadata", "Manage the metadata of an AI API")
	aicmd.ROHelp(metadata, "Browse the metadata of an AI API", "")
	metadata.AddCommand(newMetadataListCmd(f), newMetadataSetCmd(f), newMetadataDeleteCmd(f))

	notification := aicmd.GroupCmd("notification", "Manage the notifications of an AI API")
	notification.AddCommand(newNotificationAddCmd(f), newNotificationUpdateCmd(f), newNotificationRemoveCmd(f))

	alert := aicmd.GroupCmd("alert", "Manage the alerts of an AI API")
	aicmd.ROHelp(alert, "Browse the alerts of an AI API", "")
	alert.AddCommand(newAlertListCmd(f), newAlertGetCmd(f), newAlertCreateCmd(f), newAlertUpdateCmd(f), newAlertDeleteCmd(f),
		newAlertEventsCmd(f), newAlertInfoCmd(f))

	cmd.AddCommand(newGetCmd(f), newSetCmd(f), newStartCmd(f), newStopCmd(f), newDeleteCmd(f), newRollbackCmd(f),
		newTransferCmd(f), newRequestDeploymentCmd(f), newAuditCmd(f), newLineageCmd(f), newScoreCmd(f),
		newRolesCmd(f), newGroupsCmd(f), member, group, metadata, notification, alert)

	return cmd
}
