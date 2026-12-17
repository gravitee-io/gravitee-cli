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

package deployable

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// members reads the direct members of an API.
func members(f *factory.Factory, id string) ([]map[string]any, []byte, error) {
	data, err := f.AI().DeployableMembers(id)
	if err != nil {
		return nil, nil, err
	}

	var env struct {
		Members []map[string]any `json:"members"`
	}

	if err := json.Unmarshal(data, &env); err != nil {
		return nil, nil, clierr.Invalid("failed to parse the server response")
	}

	return env.Members, data, nil
}

func findMember(list []map[string]any, id string) map[string]any {
	for _, m := range list {
		if aiop.Str(m, "id") == id {
			return m
		}
	}

	return nil
}

func memberFields(m map[string]any) map[string]any {
	return map[string]any{"role": aiop.Str(m, "roleName"), "primaryOwner": aiop.Str(m, "primaryOwner") == "true"}
}

// primaryOwnerRole is held by exactly one member; it moves only through
// transfer-ownership.
const primaryOwnerRole = "PRIMARY_OWNER"

// memberChange adds (memberID "" → POST) or updates a member's role.
type memberChange struct {
	use, user, role, verb string
	add                   bool
}

func runMember(f *factory.Factory, cmd *cobra.Command, id string, c memberChange, confirm aicmd.ConfirmOpts) error {
	if err := aiop.RequireFlag("role", c.role); err != nil {
		return err
	}

	// The server refuses PRIMARY_OWNER on add (400) and has its own route
	// for it; say so before any call.
	if strings.EqualFold(c.role, primaryOwnerRole) {
		return clierr.Usage("--role %s cannot be given to a member", primaryOwnerRole).
			WithHint("use 'gctl ai deployable transfer-ownership <apiId> --user <userId>'")
	}

	list, raw, err := members(f, id)
	if err != nil {
		return err
	}

	cur := findMember(list, c.user)

	switch {
	case cur == nil && !c.add:
		return clierr.NotFound("member %q not found on API %q", clierr.Sanitize(c.user), clierr.Sanitize(id))
	case cur != nil && aiop.Str(cur, "primaryOwner") == "true":
		return clierr.Conflict("member %q is the primary owner: use 'gctl ai deployable transfer-ownership'", clierr.Sanitize(c.user))
	}

	w := &aiop.Write{F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierWrite}
	if cur != nil {
		w.Unchanged = aicmd.Action{ID: c.user, Status: "unchanged", Fields: memberFields(cur)}

		if aiop.Str(cur, "roleName") == c.role {
			return w.Run(nil)
		}
	}

	item := aicmd.PlanItem{
		Action: c.use, Method: http.MethodPost, Path: dpath(id, "members"), Kind: "Member", ID: c.user,
		Description: "role " + c.role, BeforeDigest: aicmd.BeforeDigest(raw),
	}
	if cur != nil {
		item.Method, item.Path = http.MethodPut, dpath(id, "members", c.user)
	}

	w.Items = []aicmd.PlanItem{item}
	w.Notes = []string{"members can act on the API according to their role"}

	return w.Run(func() (aicmd.Action, error) {
		var werr error
		if cur == nil {
			_, werr = f.AI().AddDeployableMember(id, c.user, c.role)
		} else {
			_, werr = f.AI().UpdateDeployableMember(id, c.user, c.role)
		}

		if werr != nil {
			return aicmd.Action{}, werr
		}

		after, _, err := members(f, id)
		if err != nil {
			return aicmd.Action{}, err
		}

		m := findMember(after, c.user)
		if m == nil || aiop.Str(m, "roleName") != c.role {
			return aicmd.Action{}, aiop.Mismatch("member "+c.user+" role", c.role, aiop.Str(m, "roleName"))
		}

		return aicmd.Action{ID: c.user, Status: c.verb, Fields: memberFields(m)}, nil
	})
}

func newMemberAddCmd(f *factory.Factory) *cobra.Command {
	var (
		user, role string
		confirm    aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "add <apiId>",
		Short: "Add a member to an AI API",
		Long: "Give a user a role on an AI API (grants access). Already a member with that role: nothing is sent; " +
			"with another role, the role is updated. List roles with 'gctl ai deployable roles'. PRIMARY_OWNER is not " +
			"a member role here: it moves only with 'gctl ai deployable transfer-ownership'.",
		Example: "  gctl ai deployable member add " + exampleAPI + " --user " + exampleUser + " --role USER",
		Args:    aicmd.ExactArgs("apiId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := aiop.RequireID("user", user); err != nil {
				return err
			}

			return runMember(f, cmd, args[0], memberChange{use: "add", user: user, role: role, verb: "added", add: true}, confirm)
		},
	}

	cmd.Flags().StringVar(&user, "user", "", "User id (required)")
	cmd.Flags().StringVar(&role, "role", "", "Role name, e.g. USER, REVIEWER, OWNER (required)")
	writeLeaf(cmd, &confirm, cmdmeta.TierWrite, cmdmeta.TierWrite, true)
	cmdmeta.SecurityRelevant(cmd)

	return cmd
}

func newMemberUpdateCmd(f *factory.Factory) *cobra.Command {
	var (
		role    string
		confirm aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "update <apiId> <memberId>",
		Short: "Change the role of a member of an AI API",
		Long: "Change the role of a member of an AI API. Already that role: nothing is sent. The primary owner's role " +
			"does not change here, and no member gets PRIMARY_OWNER: use 'gctl ai deployable transfer-ownership'.",
		Example: "  gctl ai deployable member update " + exampleAPI + " " + exampleMember + " --role REVIEWER",
		Args:    aicmd.ExactArgs("apiId", "memberId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkIDs([]string{"apiId", "memberId"}, args); err != nil {
				return err
			}

			return runMember(f, cmd, args[0], memberChange{use: "update", user: args[1], role: role, verb: "updated"}, confirm)
		},
	}

	cmd.Flags().StringVar(&role, "role", "", "New role name (required)")
	writeLeaf(cmd, &confirm, cmdmeta.TierWrite, cmdmeta.TierWrite, true)
	cmdmeta.SecurityRelevant(cmd)

	return cmd
}

func newMemberRemoveCmd(f *factory.Factory) *cobra.Command {
	var confirm aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:     "remove <apiId> <memberId>",
		Short:   "Remove a member from an AI API",
		Long:    "Remove a member from an AI API. The primary owner cannot be removed.",
		Example: "  gctl ai deployable member remove " + exampleAPI + " " + exampleMember + " --dry-run -o json",
		Args:    aicmd.ExactArgs("apiId", "memberId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkIDs([]string{"apiId", "memberId"}, args); err != nil {
				return err
			}

			id, member := args[0], args[1]

			list, raw, err := members(f, id)
			if err != nil {
				return err
			}

			cur := findMember(list, member)
			if cur == nil {
				return clierr.NotFound("member %q not found on API %q", clierr.Sanitize(member), clierr.Sanitize(id))
			}

			if aiop.Str(cur, "primaryOwner") == "true" {
				return clierr.Conflict("member %q is the primary owner and cannot be removed", clierr.Sanitize(member))
			}

			w := &aiop.Write{F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierDangerous}
			w.Items = []aicmd.PlanItem{{
				Action: "remove", Method: http.MethodDelete, Path: dpath(id, "members", member), Kind: "Member", ID: member,
				Description: "role " + aiop.Str(cur, "roleName"), BeforeDigest: aicmd.BeforeDigest(raw),
			}}

			return w.Run(func() (aicmd.Action, error) {
				if err := f.AI().RemoveDeployableMember(id, member); err != nil {
					return aicmd.Action{}, err
				}

				after, _, err := members(f, id)
				if err != nil {
					return aicmd.Action{}, err
				}

				if findMember(after, member) != nil {
					return aicmd.Action{}, aiop.Mismatch("member "+member, "removed", "still present")
				}

				return aicmd.Action{ID: member, Status: "removed", Fields: map[string]any{"apiId": id}}, nil
			})
		},
	}

	return writeLeaf(cmd, &confirm, cmdmeta.TierDangerous, cmdmeta.TierDangerous, false)
}

func newGroupSetCmd(f *factory.Factory) *cobra.Command {
	var (
		groups  []string
		none    bool
		confirm aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "set <apiId>",
		Short: "Replace the groups of an AI API",
		Long: "Replace the groups an AI API belongs to (their members inherit access). --group is repeatable; " +
			"--none clears them. The same set: nothing is sent.",
		Example: "  gctl ai deployable group set " + exampleAPI + " --group 0c1d2e3f-4a5b-5c6d-8e7f-9a0b1c2d3e4f",
		Args:    aicmd.ExactArgs("apiId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if (len(groups) == 0) == !none {
				return clierr.Usage("pass --group (repeatable) or --none")
			}

			for _, g := range groups {
				if err := aiop.RequireID("group", g); err != nil {
					return err
				}
			}

			return runGroupSet(f, cmd, args[0], groups, confirm)
		},
	}

	cmd.Flags().StringSliceVar(&groups, "group", nil, "Group id, repeatable")
	cmd.Flags().BoolVar(&none, "none", false, "Remove every group")
	writeLeaf(cmd, &confirm, cmdmeta.TierWrite, cmdmeta.TierWrite, true)
	cmdmeta.SecurityRelevant(cmd)

	return cmd
}

func sortedGroups(v any) []string {
	var out []string

	list, _ := v.([]any)
	for _, g := range list {
		if s, ok := g.(string); ok {
			out = append(out, s)
		}
	}

	sort.Strings(out)

	return out
}

func runGroupSet(f *factory.Factory, cmd *cobra.Command, id string, groups []string, confirm aicmd.ConfirmOpts) error {
	g, err := general(f, id)
	if err != nil {
		return err
	}

	want := append([]string{}, groups...)
	sort.Strings(want)

	w := &aiop.Write{
		F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierWrite,
		Unchanged: aicmd.Action{ID: id, Status: "unchanged", Fields: map[string]any{"groups": want}},
	}

	if strings.Join(sortedGroups(g.m["groups"]), ",") == strings.Join(want, ",") {
		return w.Run(nil)
	}

	w.Notes = []string{"the members of these groups inherit access to the API"}
	w.Items = []aicmd.PlanItem{{
		Action: "set-groups", Method: http.MethodPut, Path: dpath(id, "groups"), Kind: "Deployable", ID: id,
		Description: strings.Join(want, ","), BeforeDigest: aicmd.BeforeDigest(g.raw),
		BodyDigest: aicmd.BodyDigest(map[string][]string{"groupIds": want}),
	}}

	return w.Run(func() (aicmd.Action, error) {
		if _, err := f.AI().SetDeployableGroups(id, want); err != nil {
			return aicmd.Action{}, err
		}

		after, err := general(f, id)
		if err != nil {
			return aicmd.Action{}, err
		}

		if got := sortedGroups(after.m["groups"]); strings.Join(got, ",") != strings.Join(want, ",") {
			return aicmd.Action{}, aiop.Mismatch("groups", want, got)
		}

		return aicmd.Action{ID: id, Status: "updated", Fields: map[string]any{"groups": want}}, nil
	})
}
