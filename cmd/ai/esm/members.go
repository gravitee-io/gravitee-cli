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

package esm

import (
	"encoding/json"
	"net/http"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/observe/leaf"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// Member and group bodies are taken from the 4.14.3 ESM console (spec-less
// routes, spikes.md WP12 SB-ESM-1): member add {userId|externalReference,
// roleName}, member update {roleName}, group add/update {groupId?,
// roleName}, transfer {userId|externalReference, currentPrimaryOwnerNewRole?}.
// Live on 4.14.3 with a second user (spikes.md WP12-C3-1): a connection has
// exactly one PRIMARY_OWNER, given only by transfer-ownership (add or update
// to it is 400 explorermembers.invalid; the primary owner's own role change
// or removal is 409); a transfer to the current primary owner is a no-op.

// primaryOwner is the role only transfer-ownership hands over.
const primaryOwner = "PRIMARY_OWNER"

// refusePrimaryOwner refuses a member role the server only sets through a
// transfer, before any request.
func refusePrimaryOwner(col collection, role string) error {
	if col.kind == "esm-member" && role == primaryOwner {
		return clierr.Usage("a connection has one primary owner; it is not a role to add or update").
			WithHint("use 'gctl ai esm member transfer-ownership <connectionId> -f owner.json'")
	}

	return nil
}

var memberColumns = []aicmd.Column{leaf.Col("id", "id"), leaf.Col("name", "displayName"), leaf.Col("roles", "roles")}

var groupColumns = []aicmd.Column{leaf.Col("id", "id"), leaf.Col("name", "name"), leaf.Col("roles", "roles")}

// entry finds an item by id in a bare-array answer.
func entry(data []byte, id string) (map[string]any, bool) {
	doc, err := leaf.Decode(data)
	if err != nil {
		return nil, false
	}

	list, _ := doc.([]any)

	for _, x := range list {
		if m, ok := x.(map[string]any); ok && m["id"] == id {
			return m, true
		}
	}

	return nil, false
}

// entryRole is the role of a listed entry: a group's roleName, or the name
// of a member's role on the connection (scope EXPLORER).
func entryRole(e map[string]any) string {
	if r, ok := e["roleName"].(string); ok {
		return r
	}

	roles, _ := e["roles"].([]any)
	for _, x := range roles {
		if m, ok := x.(map[string]any); ok {
			if n, _ := m["name"].(string); n != "" {
				return n
			}
		}
	}

	return ""
}

// collection is one member-like collection of a connection.
type collection struct {
	list   func(conn string) ([]byte, error)
	add    func(conn string, body any) ([]byte, error)
	update func(conn, id string, body any) ([]byte, error)
	remove func(conn, id string) error
	kind   string
	path   string
	idKey  string
}

// members and groups bind the service lazily: f.AI() must not be called
// while the tree is built (the client does not exist yet).
func members(f *factory.Factory) collection {
	return collection{
		list:   func(c string) ([]byte, error) { return f.AI().ListESMMembers(c) },
		add:    func(c string, b any) ([]byte, error) { return f.AI().AddESMMember(c, b) },
		update: func(c, id string, b any) ([]byte, error) { return f.AI().UpdateESMMember(c, id, b) },
		remove: func(c, id string) error { return f.AI().RemoveESMMember(c, id) },
		kind:   "esm-member", path: "/members", idKey: "userId",
	}
}

func groups(f *factory.Factory) collection {
	return collection{
		list:   func(c string) ([]byte, error) { return f.AI().ListESMGroups(c) },
		add:    func(c string, b any) ([]byte, error) { return f.AI().AddESMGroup(c, b) },
		update: func(c, id string, b any) ([]byte, error) { return f.AI().UpdateESMGroup(c, id, b) },
		remove: func(c, id string) error { return f.AI().RemoveESMGroup(c, id) },
		kind:   "esm-group", path: "/members/groups", idKey: "groupId",
	}
}

// noun is "member" or "group", for help examples.
func (c collection) noun() string {
	if c.kind == "esm-group" {
		return "group"
	}

	return "member"
}

func listCmd(f *factory.Factory, c func(*factory.Factory) collection, use, short string, cols []aicmd.Column) *cobra.Command {
	cmd := &cobra.Command{
		Use:     use + " <connectionId>",
		Short:   short,
		Long:    short + ", with their roles on the connection.",
		Example: "  gctl ai esm " + c(f).noun() + " list <connectionId> -o json",
		Args:    aicmd.ExactArgs("connectionId"),
		RunE: func(_ *cobra.Command, args []string) error {
			data, err := c(f).list(args[0])
			if err != nil {
				return err
			}

			return leaf.PrintItems(f, data, "", cols)
		},
	}

	return readLeaf(cmd)
}

func newMemberListCmd(f *factory.Factory) *cobra.Command {
	return listCmd(f, members, "list", "List ESM connection members", memberColumns)
}

func newGroupListCmd(f *factory.Factory) *cobra.Command {
	return listCmd(f, groups, "list", "List ESM connection groups", groupColumns)
}

func addCmd(f *factory.Factory, c func(*factory.Factory) collection, short, long string) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		file string
	)

	cmd := &cobra.Command{
		Use:     "add <connectionId>",
		Short:   short,
		Long:    long,
		Example: `  gctl ai esm ` + c(f).noun() + ` add <connectionId> -f body.json --dry-run`,
		Args:    aicmd.ExactArgs("connectionId"),
		RunE: func(cc *cobra.Command, args []string) error {
			col, conn := c(f), args[0]

			body, err := leaf.ReadBody(f, file)
			if err != nil {
				return err
			}

			r, _ := body["roleName"].(string)
			if r == "" {
				return clierr.Usage("the body needs a roleName (USER or OWNER)")
			}

			if err = refusePrimaryOwner(col, r); err != nil {
				return err
			}

			id, _ := body[col.idKey].(string)

			m := leaf.Mutation{
				Cmd: cc, Opts: opts, Tier: cmdmeta.TierWrite, Body: body,
				Items: []aicmd.PlanItem{leaf.Item("add", http.MethodPost, connectionsPath+"/"+conn+col.path, col.kind, id, body, nil)},
				Notes: []string{"grants access to the connection"},
				Do: func() (aicmd.Action, error) {
					if _, aerr := col.add(conn, body); aerr != nil {
						return aicmd.Action{}, aerr
					}

					return readBackEntry(col, conn, id, r, "added")
				},
			}

			if id == "" {
				return leaf.Run(f, m)
			}

			// A second add of an entry is a 400 api.exists on the server
			// (spikes WP12 SB-ESM-2): a re-run with the same role is
			// "exists" with no POST, another role a conflict.
			listed, err := col.list(conn)
			if err != nil {
				return err
			}

			current, ok := entry(listed, id)
			if !ok {
				return leaf.Run(f, m)
			}

			if entryRole(current) != body["roleName"] {
				return clierr.Conflict("%s is already on the connection with another role", clierr.Sanitize(id)).
					WithHint("use 'gctl ai esm " + col.noun() + " update' to change its role")
			}

			return leaf.Exists(f, m, aicmd.Action{ID: id, Fields: map[string]any{"connectionId": conn, "role": entryRole(current)}})
		},
	}

	leaf.FileFlag(cmd, &file, "Body file (JSON or YAML, - for stdin)")
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)
	cmdmeta.SecurityRelevant(cmd)

	return leaf.MarkWrite(cmd, cmdmeta.TierWrite, &opts)
}

// readBackEntry lists the collection: the entry must be there with the
// role sent (exit 6 otherwise) and is reported with it, as the "exists"
// and update results are. An entry added by external reference has no id
// to look for.
func readBackEntry(col collection, conn, id, role, status string) (aicmd.Action, error) {
	data, err := col.list(conn)
	if err != nil {
		return aicmd.Action{}, err
	}

	if id == "" {
		return aicmd.Action{Status: status, Fields: map[string]any{"connectionId": conn}}, nil
	}

	e, ok := entry(data, id)
	if !ok {
		return aicmd.Action{}, clierr.Conflict("the read-back does not list %s after the change", clierr.Sanitize(id))
	}

	if got := entryRole(e); got != role {
		return aicmd.Action{}, clierr.Conflict("the read-back lists %s with the role %s, not %s", clierr.Sanitize(id), clierr.Sanitize(got), clierr.Sanitize(role))
	}

	return aicmd.Action{ID: id, Status: status, Fields: map[string]any{"connectionId": conn, "role": role}}, nil
}

func newMemberAddCmd(f *factory.Factory) *cobra.Command {
	return addCmd(f, members, "Add an ESM connection member",
		`Give a user a role on a connection. Body: {"userId": "<id>", "roleName": "USER"} (or "externalReference").`)
}

func newGroupAddCmd(f *factory.Factory) *cobra.Command {
	return addCmd(f, groups, "Add an ESM connection group",
		`Give a group a role on a connection. Body: {"groupId": "<id>", "roleName": "USER"}.`)
}

func updateCmd(f *factory.Factory, c func(*factory.Factory) collection, use, short string) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		file string
	)

	cmd := &cobra.Command{
		Use:     use,
		Short:   short,
		Long:    short + `: change its role. Body: {"roleName": "USER"|"OWNER"}. The plan is bound to the listed entry, so a confirm token no longer matches once its roles change.`,
		Example: `  echo '{"roleName":"USER"}' | gctl ai esm ` + c(f).noun() + ` update <connectionId> <id> -f -`,
		Args:    aicmd.ExactArgs("connectionId", "id"),
		RunE: func(cc *cobra.Command, args []string) error {
			col, conn, id := c(f), args[0], args[1]

			body, err := leaf.ReadBody(f, file)
			if err != nil {
				return err
			}

			role, current, err := updateTarget(col, conn, id, body)
			if err != nil {
				return err
			}

			m := leaf.Mutation{
				Cmd: cc, Opts: opts, Tier: cmdmeta.TierWrite, Body: body,
				Items: []aicmd.PlanItem{leaf.Item("update", http.MethodPut, connectionsPath+"/"+conn+col.path+"/"+id, col.kind, id, body, entryBytes(current))},
				Notes: []string{"changes access to the connection"},
				Do: func() (aicmd.Action, error) {
					if _, err := col.update(conn, id, body); err != nil {
						return aicmd.Action{}, err
					}

					after, err := col.list(conn)
					if err != nil {
						return aicmd.Action{}, err
					}

					e, ok := entry(after, id)
					if !ok || entryRole(e) != role {
						return aicmd.Action{}, clierr.Conflict("the read-back of %s does not show the role %s", clierr.Sanitize(id), clierr.Sanitize(role))
					}

					return aicmd.Action{ID: id, Status: "updated", Fields: map[string]any{"connectionId": conn, "role": role}}, nil
				},
			}

			// A PUT of the current role is a 400 api.exists for a group
			// (spikes WP12 SB-ESM-2) and a 200 for a member (WP12-C3-1):
			// an unchanged role sends nothing either way.
			if entryRole(current) == role {
				return leaf.Unchanged(f, m, aicmd.Action{ID: id, Fields: map[string]any{"connectionId": conn, "role": role}})
			}

			return leaf.Run(f, m)
		},
	}

	leaf.FileFlag(cmd, &file, "Body file (JSON or YAML, - for stdin)")
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)
	cmdmeta.SecurityRelevant(cmd)

	return leaf.MarkWrite(cmd, cmdmeta.TierWrite, &opts)
}

// updateTarget checks an update before its plan: a role is named and is
// not PRIMARY_OWNER (exit 2, no request), the entry is listed (exit 5) and,
// for a member, is not the primary owner (exit 6; the server answers 409).
func updateTarget(col collection, conn, id string, body map[string]any) (string, map[string]any, error) {
	role, _ := body["roleName"].(string)
	if role == "" {
		return "", nil, clierr.Usage("the body needs a roleName (USER or OWNER)")
	}

	if err := refusePrimaryOwner(col, role); err != nil {
		return "", nil, err
	}

	listed, err := col.list(conn)
	if err != nil {
		return "", nil, err
	}

	current, ok := entry(listed, id)
	if !ok {
		return "", nil, clierr.NotFound("%s is not on the connection", clierr.Sanitize(id))
	}

	if col.kind == "esm-member" && entryRole(current) == primaryOwner {
		return "", nil, clierr.Conflict("%s is the primary owner: its role changes only by a transfer", clierr.Sanitize(id)).
			WithHint("use 'gctl ai esm member transfer-ownership <connectionId> -f owner.json'")
	}

	return role, current, nil
}

// entryBytes is one listed entry as the plan's before-state.
func entryBytes(e map[string]any) []byte {
	data, _ := json.Marshal(e)

	return data
}

func newMemberUpdateCmd(f *factory.Factory) *cobra.Command {
	return updateCmd(f, members, "update <connectionId> <memberId>", "Update an ESM connection member")
}

func newGroupUpdateCmd(f *factory.Factory) *cobra.Command {
	return updateCmd(f, groups, "update <connectionId> <groupId>", "Update an ESM connection group")
}

func removeCmd(f *factory.Factory, c func(*factory.Factory) collection, use, short string) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:     use,
		Short:   short,
		Long:    short + ": revoke its access to the connection. Dangerous.",
		Example: `  gctl ai esm ` + c(f).noun() + ` remove <connectionId> <id> --dry-run`,
		Args:    aicmd.ExactArgs("connectionId", "id"),
		RunE: func(cc *cobra.Command, args []string) error {
			col, conn, id := c(f), args[0], args[1]

			before, err := col.list(conn)
			if err != nil {
				return err
			}

			current, ok := entry(before, id)
			if !ok {
				return clierr.NotFound("%s is not on the connection", clierr.Sanitize(id))
			}

			// The server refuses it too (409, spikes WP12-C3-1).
			if col.kind == "esm-member" && entryRole(current) == primaryOwner {
				return clierr.Conflict("%s is the primary owner and cannot be removed", clierr.Sanitize(id)).
					WithHint("transfer the ownership first: 'gctl ai esm member transfer-ownership <connectionId> -f owner.json'")
			}

			return leaf.Run(f, leaf.Mutation{
				Cmd: cc, Opts: opts, Tier: cmdmeta.TierDangerous,
				Items: []aicmd.PlanItem{leaf.Item("remove", http.MethodDelete, connectionsPath+"/"+conn+col.path+"/"+id, col.kind, id, nil, before)},
				Do: func() (aicmd.Action, error) {
					if err := col.remove(conn, id); err != nil {
						return aicmd.Action{}, err
					}

					after, err := col.list(conn)
					if err != nil {
						return aicmd.Action{}, err
					}

					if _, still := entry(after, id); still {
						return aicmd.Action{}, clierr.Conflict("%s is still on the connection after the remove", clierr.Sanitize(id))
					}

					return aicmd.Action{ID: id, Status: "removed", Fields: map[string]any{"connectionId": conn}}, nil
				},
			})
		},
	}

	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return leaf.MarkDangerous(cmd, &opts)
}

func newMemberRemoveCmd(f *factory.Factory) *cobra.Command {
	return removeCmd(f, members, "remove <connectionId> <memberId>", "Remove an ESM connection member")
}

func newGroupRemoveCmd(f *factory.Factory) *cobra.Command {
	return removeCmd(f, groups, "remove <connectionId> <groupId>", "Remove an ESM connection group")
}

func newTransferCmd(f *factory.Factory) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		file string
	)

	cmd := &cobra.Command{
		Use:   "transfer-ownership <connectionId>",
		Short: "Transfer the ownership of an ESM connection",
		Long: `Hand the primary-owner role to another user. Body: {"userId": "<id>", ` +
			`"currentPrimaryOwnerNewRole": "USER"|"OWNER"} (or "externalReference"; the server's default new role is ` +
			`USER). The user need not be a member yet. Dangerous: you may lose control of it. A transfer to the ` +
			`current primary owner sends nothing (status unchanged).`,
		Example: `  gctl ai esm member transfer-ownership <connectionId> -f owner.json --dry-run`,
		Args:    aicmd.ExactArgs("connectionId"),
		RunE: func(cc *cobra.Command, args []string) error {
			conn := args[0]

			body, err := leaf.ReadBody(f, file)
			if err != nil {
				return err
			}

			id, _ := body["userId"].(string)
			if ref, _ := body["externalReference"].(string); id == "" && ref == "" {
				return clierr.Usage("the body needs a userId (or an externalReference)")
			}

			// The server refuses it (400 role.transferNotAllowed, WP12-C3-1).
			if r, _ := body["currentPrimaryOwnerNewRole"].(string); r == primaryOwner {
				return clierr.Usage("currentPrimaryOwnerNewRole cannot be PRIMARY_OWNER (USER or OWNER)")
			}

			before, err := f.AI().ListESMMembers(conn)
			if err != nil {
				return err
			}

			previous := ownerOf(before)

			m := leaf.Mutation{
				Cmd: cc, Opts: opts, Tier: cmdmeta.TierDangerous, Body: body,
				Items: []aicmd.PlanItem{leaf.Item("transfer-ownership", http.MethodPost,
					connectionsPath+"/"+conn+"/members/_transfer-ownership", "esm-member", id, body, before)},
				Do: func() (aicmd.Action, error) {
					if _, err := f.AI().TransferESMOwnership(conn, body); err != nil {
						return aicmd.Action{}, err
					}

					return transferReadBack(f, conn, id, previous)
				},
			}

			// A transfer to the primary owner is a server no-op (204).
			if id != "" && id == previous {
				return leaf.Unchanged(f, m, aicmd.Action{ID: id, Fields: map[string]any{"connectionId": conn, "role": primaryOwner}})
			}

			return leaf.Run(f, m)
		},
	}

	leaf.FileFlag(cmd, &file, "Body file (JSON or YAML, - for stdin)")
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)
	cmdmeta.SecurityRelevant(cmd)

	return leaf.MarkDangerous(cmd, &opts)
}

// ownerOf is the id of the listed primary owner, or "".
func ownerOf(members []byte) string {
	doc, err := leaf.Decode(members)
	if err != nil {
		return ""
	}

	list, _ := doc.([]any)

	for _, x := range list {
		if m, ok := x.(map[string]any); ok && entryRole(m) == primaryOwner {
			id, _ := m["id"].(string)

			return id
		}
	}

	return ""
}

// transferReadBack lists the members again: the new primary owner must be
// the user named (when the body names one by id), and the previous one's
// new role is reported.
func transferReadBack(f *factory.Factory, conn, id, previous string) (aicmd.Action, error) {
	after, err := f.AI().ListESMMembers(conn)
	if err != nil {
		return aicmd.Action{}, err
	}

	owner := ownerOf(after)
	if id != "" && owner != id {
		return aicmd.Action{}, clierr.Conflict("the read-back does not show %s as the primary owner", clierr.Sanitize(id))
	}

	fields := map[string]any{"connectionId": conn, "role": primaryOwner}

	if prev, ok := entry(after, previous); ok && previous != "" {
		fields["previousOwner"] = previous
		fields["previousOwnerRole"] = entryRole(prev)
	}

	return aicmd.Action{ID: owner, Status: "transferred", Fields: fields}, nil
}
