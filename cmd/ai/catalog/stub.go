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

// Package catalog holds `gctl ai catalog` (owner: wp5-agent): catalog items,
// sources and their sync runs, models, price lists, skills and knowledge.
package catalog

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/agent/leafkit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/factory"
)

// NewCatalogCmd builds the group.
func NewCatalogCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("catalog", "Manage the AI catalog: sources, items, models, skills and knowledge")
	aicmd.ROHelp(cmd, "Browse the AI catalog: sources, items, models, skills and knowledge", "")

	cmd.AddCommand(
		newItemGroup(f),
		newSourceGroup(f),
		newSyncRunGroup(f),
		newModelGroup(f),
		newPriceListGroup(f),
		newSkillGroup(f),
		newKnowledgeGroup(f),
	)

	return cmd
}

func spec(use, short string, args []string, tier string) leafkit.Spec {
	return leafkit.Spec{Use: use, Short: short, Args: args, Tier: tier}
}

func group(use, short, roShort string, aliases []string, children ...*cobra.Command) *cobra.Command {
	cmd := aicmd.GroupCmd(use, short, aliases...)
	if roShort != "" {
		aicmd.ROHelp(cmd, roShort, "")
	}

	cmd.AddCommand(children...)

	return cmd
}
