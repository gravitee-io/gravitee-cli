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

// Package portal holds `gctl ai portal` (wp6-declarative): the developer
// portal backend, which the Gamma portals module exposes through management
// v2 portals, portal-categories and subscription-forms (07 §4, §10.2).
package portal

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/factory"
)

// NewPortalCmd builds the group.
func NewPortalCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("portal", "Manage developer portal navigation and subscription forms", "portals")
	aicmd.ROHelp(cmd, "Browse developer portals and subscription forms", "")

	nav := aicmd.GroupCmd("nav", "Manage portal navigation")
	aicmd.ROHelp(nav, "Browse portal navigation", "")
	nav.AddCommand(newNavListCmd(f), newNavAddAPICmd(f), newNavRemoveCmd(f))

	category := aicmd.GroupCmd("category", "Browse portal categories")
	category.AddCommand(newCategoryListCmd(f))

	form := aicmd.GroupCmd("subscription-form", "Manage subscription forms")
	aicmd.ROHelp(form, "Browse subscription forms", "")
	form.AddCommand(newFormListCmd(f), newFormGetCmd(f), newFormTemplateCmd(f), newFormCreateCmd(f),
		newFormUpdateCmd(f), newFormEnableCmd(f, true), newFormEnableCmd(f, false), newFormDeleteCmd(f))

	cmd.AddCommand(newListCmd(f), newGetCmd(f), nav, category, form)

	return cmd
}
