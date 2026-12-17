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

const notificationsPath = "{AIM}/approval-notifications"

// notificationRequestFields are the fields of ApprovalNotificationRequest.
var notificationRequestFields = []string{"name", "channel", "target", "useSystemProxy", "events", "enabled"}

// notificationReadOnlyFields are the other fields of ApprovalNotification:
// a patch copied from `notification get` may carry them; they are ignored.
var notificationReadOnlyFields = []string{"id", "version", "createdAt", "updatedAt"}

var notificationColumns = []aicmd.Column{
	leaf.Col("id", "id"),
	leaf.Col("name", "name"),
	leaf.Col("channel", "channel"),
	leaf.Col("enabled", "enabled"),
	leaf.Col("events", "events"),
}

func newNotificationListCmd(f *factory.Factory) *cobra.Command {
	var page aicmd.PageOpts

	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List approval notification channels",
		Long:    "List the saved notification channels (email or webhook; webhook URLs are masked by the server).",
		Example: `  gctl ai approval notification list -o json`,
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := page.Validate(); err != nil {
				return err
			}

			p, err := f.AI().ListApprovalNotifications(leaf.PageFlags(page))
			if err != nil {
				return err
			}

			return leaf.PrintPage(f, p, notificationColumns)
		},
	}

	aicmd.AddPageFlags(cmd, &page)

	return readLeaf(cmd)
}

func newNotificationGetCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "get <id>",
		Short:   "Show an approval notification channel",
		Long:    "Show one saved notification channel.",
		Example: `  gctl ai approval notification get <id> -o json`,
		Args:    aicmd.ExactArgs("id"),
		RunE: func(_ *cobra.Command, args []string) error {
			data, err := f.AI().GetApprovalNotification(args[0])
			if err != nil {
				return err
			}

			return leaf.PrintObject(f, data)
		},
	}

	return readLeaf(cmd)
}

func newNotificationCapabilitiesCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "capabilities",
		Short:   "Show the approval notification capabilities",
		Long:    "Show whether the environment sends email (an email channel is sent nothing while it does not).",
		Example: `  gctl ai approval notification capabilities`,
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			data, err := f.AI().ApprovalNotificationCapabilities()
			if err != nil {
				return err
			}

			return leaf.PrintObject(f, data)
		},
	}

	return readLeaf(cmd)
}

func newNotificationCreateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		file string
	)

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an approval notification channel",
		Long: "Create a notification channel from a file ({name, channel: EMAIL|WEBHOOK, target, events[], " +
			"enabled?}). A webhook URL is a secret: it is never printed back unmasked. A name already used by a " +
			"notification is refused (exit 6), so a second run stores no duplicate.",
		Example: `  gctl ai approval notification create -f channel.json --dry-run`,
		Args:    aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			body, err := leaf.ReadBody(f, file)
			if err != nil {
				return err
			}

			name, _ := body["name"].(string)
			if name == "" {
				return clierr.Usage("the notification file needs a name")
			}

			registerTarget(body)

			listed, err := f.AI().ListApprovalNotifications(gamma.ListOpts{All: true})
			if err != nil {
				return err
			}

			if err := refuseTakenName(listed, "approval notification", name, "gctl ai approval notification update"); err != nil {
				return err
			}

			return leaf.Run(f, leaf.Mutation{
				Cmd: c, Opts: opts, Tier: cmdmeta.TierWrite, Body: body,
				Items: []aicmd.PlanItem{leaf.Item("create", http.MethodPost, notificationsPath, "approval-notification", name, body, nil)},
				Do: func() (aicmd.Action, error) {
					created, err := f.AI().CreateApprovalNotification(body)
					if err != nil {
						return aicmd.Action{}, err
					}

					return notificationReadBack(f, leaf.IDOf(created), body, "created")
				},
			})
		},
	}

	leaf.FileFlag(cmd, &file, "Notification file (JSON or YAML, - for stdin)")
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return leaf.MarkWrite(cmd, cmdmeta.TierWrite, &opts)
}

// registerTarget registers a webhook URL with the scrubber: its path or
// query often carries a token (the server masks it on read).
func registerTarget(body map[string]any) {
	if ch, _ := body["channel"].(string); ch == "WEBHOOK" {
		if t, _ := body["target"].(string); t != "" {
			aicmd.RegisterSecret(t)
		}
	}
}

func notificationReadBack(f *factory.Factory, id string, want map[string]any, status string) (aicmd.Action, error) {
	back, err := f.AI().GetApprovalNotification(id)
	if err != nil {
		return aicmd.Action{}, err
	}

	observed := leaf.Observed(back, "name", "channel", "enabled", "events", "version")
	if err := leaf.CheckReadBack(observed, leaf.Pick(want, "name", "channel", "events")); err != nil {
		return aicmd.Action{}, err
	}

	return aicmd.Action{ID: id, Status: status, Fields: observed}, nil
}

func newNotificationUpdateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		file string
	)

	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update an approval notification channel",
		Long: "Update a notification channel: the file's fields replace the current ones (GET, merge, PUT with " +
			"the current version). The webhook URL is read masked; per the AIM approval API (updateApprovalNotification), " +
			"a masked URL sent back as it was read keeps the stored URL. Any other masked value is refused before " +
			"any change (exit 2), and so is an unknown field.",
		Example: `  gctl ai approval notification update <id> -f patch.json --dry-run`,
		Args:    aicmd.ExactArgs("id"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]

			patch, err := leaf.ReadBody(f, file)
			if err != nil {
				return err
			}

			if err = leaf.RefuseUnknown(patch, notificationRequestFields, notificationReadOnlyFields); err != nil {
				return err
			}

			before, err := f.AI().GetApprovalNotification(id)
			if err != nil {
				return err
			}

			current := leaf.Observed(before, notificationRequestFields...)
			desired := leaf.Merge(current, leaf.Pick(patch, notificationRequestFields...))
			registerTarget(desired)

			body := leaf.Merge(desired, leaf.Observed(before, "version"))

			m := leaf.Mutation{
				Cmd: c, Opts: opts, Tier: cmdmeta.TierWrite, Body: body, MaskOK: []string{"target"},
				Items: []aicmd.PlanItem{leaf.Item("update", http.MethodPut, notificationsPath+"/"+id, "approval-notification", id, body, before)},
				Do: func() (aicmd.Action, error) {
					if _, err := f.AI().UpdateApprovalNotification(id, body); err != nil {
						return aicmd.Action{}, err
					}

					return notificationReadBack(f, id, desired, "updated")
				},
			}

			if leaf.Same(current, desired) {
				return leaf.Unchanged(f, m, aicmd.Action{ID: id, Fields: leaf.Observed(before, "name", "version")})
			}

			return leaf.Run(f, m)
		},
	}

	leaf.FileFlag(cmd, &file, "Fields to change (JSON or YAML, - for stdin)")
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)
	cmdmeta.Idempotent(cmd, true)

	return leaf.MarkWrite(cmd, cmdmeta.TierWrite, &opts)
}

func newNotificationDeleteCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete an approval notification channel",
		Long: "Delete a saved notification channel. Dangerous. The rules that selected it are left as they are and " +
			"send nothing more to it; the plan names them (it reads the approval rules first), so a rule left with no " +
			"other destination can be fixed with `gctl ai approval rule update`.",
		Example: `  gctl ai approval notification delete <id> --dry-run
  gctl ai approval notification delete <id> --confirm <token>`,
		Args: aicmd.ExactArgs("id"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]

			before, err := f.AI().GetApprovalNotification(id)
			if err != nil {
				return err
			}

			return leaf.Run(f, leaf.Mutation{
				Cmd: c, Opts: opts, Tier: cmdmeta.TierDangerous, Notes: selectingRuleNotes(f, id),
				Items: []aicmd.PlanItem{leaf.Item("delete", http.MethodDelete, notificationsPath+"/"+id, "approval-notification", id, nil, before)},
				Do: func() (aicmd.Action, error) {
					if err := f.AI().DeleteApprovalNotification(id); err != nil {
						return aicmd.Action{}, err
					}

					return leaf.ConfirmGone(func() ([]byte, error) { return f.AI().GetApprovalNotification(id) }, "notification", id)
				},
			})
		},
	}

	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return leaf.MarkDangerous(cmd, &opts)
}
