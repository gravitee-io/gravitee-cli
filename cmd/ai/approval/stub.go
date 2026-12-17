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

// Package approval holds `gctl ai approval` (wp12-observe): human-in-the-loop
// approvals of MCP tool calls, the rules that hold calls for a person, and
// the notification channels that tell approvers. Every route needs the
// gamma-aim-hitl licence feature; without it the leaves exit 8.
package approval

import (
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// NewApprovalCmd builds the group.
func NewApprovalCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("approval", "Manage human-in-the-loop approvals, rules and notifications", "approvals")
	aicmd.ROHelp(cmd, "Browse human-in-the-loop approvals, rules and notifications", "")

	rule := aicmd.GroupCmd("rule", "Manage approval rules")
	aicmd.ROHelp(rule, "Browse approval rules", "")
	rule.AddCommand(newRuleListCmd(f), newRuleGetCmd(f), newRuleInfoCmd(f), newRuleCreateCmd(f), newRuleUpdateCmd(f),
		newRuleDeleteCmd(f))

	notif := aicmd.GroupCmd("notification", "Manage approval notification channels")
	aicmd.ROHelp(notif, "Browse approval notification channels", "")
	notif.AddCommand(newNotificationListCmd(f), newNotificationGetCmd(f), newNotificationCapabilitiesCmd(f),
		newNotificationCreateCmd(f), newNotificationUpdateCmd(f), newNotificationDeleteCmd(f))

	cmd.AddCommand(newListCmd(f), newGetCmd(f), newExportCmd(f), newDecideCmd(f), newEndCmd(f), rule, notif)

	for _, leaf := range cmdmeta.Leaves(cmd) {
		licensed(leaf)
	}

	return cmd
}

// licensed maps the server's 403 feature.missing (no gamma-aim-hitl licence
// feature) to exit 8 on every leaf of the group.
func licensed(cmd *cobra.Command) {
	cmdmeta.Requires(cmd, "licence:gamma-aim-hitl")

	run := cmd.RunE
	cmd.RunE = func(c *cobra.Command, args []string) error {
		return licenceError(run(c, args))
	}
}

func licenceError(err error) error {
	if err == nil {
		return nil
	}

	ce := clierr.Classify(err)
	if ce.HTTPStatus == 403 && (ce.TechnicalCode == "feature.missing" || strings.Contains(ce.ServerMessage, "feature.missing")) {
		return clierr.Unsupported("the server has no gamma-aim-hitl licence feature: human approval is unavailable").
			WithHint("ask the platform administrator for a licence with gamma-aim-hitl").WithCause(err)
	}

	return err
}
