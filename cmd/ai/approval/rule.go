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

package approval

import (
	"net/http"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/observe/leaf"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

const rulesPath = "{AIM}/approval-rules"

var ruleColumns = []aicmd.Column{
	leaf.Col("id", "id"),
	leaf.Col("name", "name"),
	leaf.Col("enabled", "enabled"),
	leaf.Col("priority", "priority"),
	leaf.Col("tool pattern", "toolPattern"),
	leaf.Col("tools", "toolIds"),
	leaf.Col("published", "published"),
}

func newRuleListCmd(f *factory.Factory) *cobra.Command {
	var (
		search string
		page   aicmd.PageOpts
	)

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List approval rules",
		Long:  "List the approval rules you manage, in the order the gateway evaluates them (priority, then creation).",
		Example: `  gctl ai approval rule list
  gctl ai approval rule list --search refund_order -o json`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := page.Validate(); err != nil {
				return err
			}

			p, err := f.AI().ListApprovalRules(search, leaf.PageFlags(page))
			if err != nil {
				return err
			}

			return leaf.PrintPage(f, p, ruleColumns)
		},
	}

	cmd.Flags().StringVar(&search, "search", "", "Text in the name, description or tool pattern, or a tool name the rule holds")
	aicmd.AddPageFlags(cmd, &page)

	return readLeaf(cmd)
}

func newRuleGetCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "get <id>",
		Short:   "Show an approval rule",
		Long:    "Show one approval rule: what it holds, who approves, its deadlines and notifications.",
		Example: `  gctl ai approval rule get <id> -o json`,
		Args:    aicmd.ExactArgs("id"),
		RunE: func(_ *cobra.Command, args []string) error {
			data, err := f.AI().GetApprovalRule(args[0])
			if err != nil {
				return err
			}

			return leaf.PrintObject(f, data)
		},
	}

	return readLeaf(cmd)
}

func newRuleInfoCmd(f *factory.Factory) *cobra.Command {
	var (
		capabilities, catalogTools, savedNotifications bool
		page                                           aicmd.PageOpts
	)

	cmd := &cobra.Command{
		Use:   "info",
		Short: "Show approval rule capabilities, catalog tools or saved notifications",
		Long: "Show one of: --capabilities (whether you may manage broad rules), --catalog-tools (the catalog MCP " +
			"tools a rule can anchor on) or --saved-notifications (the channels a rule can select).",
		Example: `  gctl ai approval rule info --capabilities
  gctl ai approval rule info --catalog-tools --all -o json`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if n := countTrue(capabilities, catalogTools, savedNotifications); n != 1 {
				return clierr.Usage("pass exactly one of --capabilities, --catalog-tools or --saved-notifications")
			}

			if capabilities {
				data, err := f.AI().ApprovalRuleCapabilities()
				if err != nil {
					return err
				}

				return leaf.PrintObject(f, data)
			}

			if err := page.Validate(); err != nil {
				return err
			}

			which := gamma.RuleInfoCatalogTools
			if savedNotifications {
				which = gamma.RuleInfoSavedNotifications
			}

			p, err := f.AI().ListApprovalRuleInfo(which, leaf.PageFlags(page))
			if err != nil {
				return err
			}

			return leaf.PrintPage(f, p, []aicmd.Column{
				leaf.Col("id", "id"), leaf.Col("name", "name"), leaf.Col("server", "serverName"), leaf.Col("channel", "channel"),
			})
		},
	}

	cmd.Flags().BoolVar(&capabilities, "capabilities", false, "Whether you may create broad rules")
	cmd.Flags().BoolVar(&catalogTools, "catalog-tools", false, "The catalog MCP tools a rule can anchor on")
	cmd.Flags().BoolVar(&savedNotifications, "saved-notifications", false, "The saved notification channels")
	aicmd.AddPageFlags(cmd, &page)

	return readLeaf(cmd)
}

func countTrue(flags ...bool) int {
	n := 0

	for _, b := range flags {
		if b {
			n++
		}
	}

	return n
}

func newRuleCreateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		file string
	)

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an approval rule",
		Long: "Create an approval rule from a file ({name, enabled, toolPattern|toolIds, approvers[{type,id}], " +
			"timeToDecideSeconds, timeToRunSeconds, priority, …}). An enabled rule is published to the gateways " +
			"and starts holding matching tool calls for approval. A name already used by a rule is refused (exit 6), " +
			"so a second run stores no duplicate.",
		Example: `  gctl ai approval rule create -f rule.json --dry-run
  gctl ai approval rule create -f rule.yaml`,
		Args: aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			body, err := leaf.ReadBody(f, file)
			if err != nil {
				return err
			}

			name, _ := body["name"].(string)
			if name == "" {
				return clierr.Usage("the rule file needs a name")
			}

			listed, err := f.AI().ListApprovalRules(name, gamma.ListOpts{All: true})
			if err != nil {
				return err
			}

			if err := refuseTakenName(listed, "approval rule", name, "gctl ai approval rule update"); err != nil {
				return err
			}

			return leaf.Run(f, leaf.Mutation{
				Cmd: c, Opts: opts, Tier: cmdmeta.TierWrite, Body: body,
				Items: []aicmd.PlanItem{leaf.Item("create", http.MethodPost, rulesPath, "approval-rule", name, body, nil)},
				Do: func() (aicmd.Action, error) {
					created, err := f.AI().CreateApprovalRule(body)
					if err != nil {
						return aicmd.Action{}, err
					}

					return ruleReadBack(f, leaf.IDOf(created), body, "created")
				},
			})
		},
	}

	leaf.FileFlag(cmd, &file, "Rule file (JSON or YAML, - for stdin)")
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)
	cmdmeta.SecurityRelevant(cmd)

	return leaf.MarkWrite(cmd, cmdmeta.TierWrite, &opts)
}

func ruleReadBack(f *factory.Factory, id string, want map[string]any, status string) (aicmd.Action, error) {
	back, err := f.AI().GetApprovalRule(id)
	if err != nil {
		return aicmd.Action{}, err
	}

	observed := leaf.Observed(back, "name", "enabled", "toolPattern", "toolIds", "priority", "version", "published")
	if err := leaf.CheckReadBack(observed, leaf.Pick(want, "name", "enabled", "priority")); err != nil {
		return aicmd.Action{}, err
	}

	return aicmd.Action{ID: id, Status: status, Fields: observed}, nil
}

func newRuleDeleteCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete an approval rule",
		Long: "Delete and unpublish an approval rule: its tool calls are no longer held, and approvals still " +
			"waiting on it expire undecided. Dangerous.",
		Example: `  gctl ai approval rule delete <id> --dry-run`,
		Args:    aicmd.ExactArgs("id"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]

			before, err := f.AI().GetApprovalRule(id)
			if err != nil {
				return err
			}

			return leaf.Run(f, leaf.Mutation{
				Cmd: c, Opts: opts, Tier: cmdmeta.TierDangerous,
				Items: []aicmd.PlanItem{leaf.Item("delete", http.MethodDelete, rulesPath+"/"+id, "approval-rule", id, nil, before)},
				Notes: []string{"the rule's tool calls stop waiting for approval; pending approvals of it expire"},
				Do: func() (aicmd.Action, error) {
					if err := f.AI().DeleteApprovalRule(id); err != nil {
						return aicmd.Action{}, err
					}

					return leaf.ConfirmGone(func() ([]byte, error) { return f.AI().GetApprovalRule(id) }, "approval rule", id)
				},
			})
		},
	}

	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return leaf.MarkDangerous(cmd, &opts)
}
