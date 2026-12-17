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

package user

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/secretout"
)

// newTokenCmd groups the Personal Access Token leaves of a user. ro keeps
// only the read leaf.
func newTokenCmd(f *factory.Factory, ro bool) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "token",
		Aliases: []string{"tokens"},
		Short:   "Manage the Personal Access Tokens of a console user",
		Long: `Manage the Personal Access Tokens (PATs) of a console user. A PAT acts as that
user with the user's roles; give an automation its own user (gctl apim user
create) and a PAT of that user, not one of an administrator.`,
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error { return c.Help() },
	}

	cmd.AddCommand(newTokenListCmd(f))

	if !ro {
		cmd.AddCommand(newTokenCreateCmd(f), newTokenDeleteCmd(f))
	}

	return cmd
}

func tokensPath(f *factory.Factory, userID string, segs ...string) string {
	return "/management/organizations/" + f.Resolved.Org + "/users/" + strings.Join(append([]string{userID, "tokens"}, segs...), "/")
}

func listTokens(f *factory.Factory, userID string) ([]map[string]any, error) {
	data, err := f.APIM().ListUserTokens(userID)
	if err != nil {
		return nil, err
	}

	return aiop.DecodeArray(data)
}

func newTokenListCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "list <userId>",
		Short:   "List the Personal Access Tokens of a user (names and dates, never values)",
		Example: `  gctl apim user token list bbbb1111-2222-3333-4444-555566667777 -o json`,
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			if err := client.ValidateID(args[0]); err != nil {
				return clierr.Usage("invalid user id: %s", err.Error())
			}

			data, err := f.APIM().ListUserTokens(args[0])
			if err != nil {
				return err
			}

			p, err := cmdutil.NewPrinter(f)
			if err != nil {
				return err
			}

			if f.OutputFormat != printer.FormatTable {
				return p.PrintDetail(data)
			}

			var items []any
			if err := json.Unmarshal(data, &items); err != nil {
				return err
			}

			return p.PrintList(items, cmdutil.SafeColumns([]printer.Column{
				{Name: "ID", Value: func(i any) string { return cmdutil.StringField(i, "id") }},
				{Name: "Name", Value: func(i any) string { return cmdutil.StringField(i, "name") }},
				{Name: "Created", Value: func(i any) string { return cmdutil.TimestampField(i, "created_at") }},
				{Name: "Last Use", Value: func(i any) string { return cmdutil.TimestampField(i, "last_use_at") }},
			}))
		},
	}

	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	return cmd
}

// checkTokenFile refuses, before any request, a path the token could not be
// written to: a symbolic link, an existing file without --force, a missing
// directory.
func checkTokenFile(path string, force bool) error {
	clean := filepath.Clean(path)

	if fi, err := os.Lstat(clean); err == nil {
		switch {
		case fi.Mode()&os.ModeSymlink != 0:
			return clierr.Usage("--token-file %q is a symbolic link", clierr.Sanitize(path))
		case !force:
			return clierr.Usage("--token-file %q exists", clierr.Sanitize(path)).WithHint("choose a new path, or pass --force")
		case !fi.Mode().IsRegular():
			return clierr.Usage("--token-file %q is not a regular file", clierr.Sanitize(path))
		}

		return nil
	}

	if dir, err := os.Stat(filepath.Dir(clean)); err != nil || !dir.IsDir() {
		return clierr.Usage("the directory of --token-file %q does not exist", clierr.Sanitize(path))
	}

	return nil
}

func newTokenCreateCmd(f *factory.Factory) *cobra.Command {
	var (
		name, file string
		force      bool
		opts       aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "create <userId> --name <name> --token-file <path>",
		Short: "Create a Personal Access Token for a user",
		Long: `Create a Personal Access Token for a console user. The server returns the token
value once: gctl writes it to --token-file (mode 0600; an existing file is
refused unless --force, a symbolic link always) and never prints it; stdout
carries the token id, name and file. A name the user already has exits 6 and
sends nothing, so a re-run never mints a second token. Log in with it:
'gctl login apim --url <url> --token-stdin < <path>'.

A token for another user than the one the context's token acts as lets its
holder act as that user (impersonation): that is dangerous. gctl reads the
current user (GET /user), prints the plan and refuses (exit 2, nothing sent)
until confirmed with --confirm <token> from --dry-run, or --yes on a terminal.
A token for yourself stays a write. When the current user cannot be read, the
create counts as dangerous.

To mint a token for yourself from a username and password, use
'gctl apim auth bootstrap --user <name> --password-stdin --save', or create it
in the console and log in with 'gctl login apim --url <url> --token-stdin'.`,
		Example: `  gctl apim user token create bbbb1111-2222-3333-4444-555566667777 --name ci --token-file ./ci.token
  gctl apim user token create bbbb1111-2222-3333-4444-555566667777 --name ci --token-file ./ci.token --dry-run -o json`,
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			return runTokenCreate(f, c, &tokenCreate{userID: args[0], name: name, file: file, force: force, opts: opts})
		},
	}

	cmd.Flags().StringVar(&name, "name", "", "Token name (unique per user)")
	cmd.Flags().StringVar(&file, "token-file", "", "Write the one-time token value to this new file (0600)")
	cmd.Flags().BoolVar(&force, "force", false, "Replace an existing regular --token-file")
	aicmd.AddConfirmFlags(cmd, &opts)

	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)
	cmdmeta.SecurityRelevant(cmd)

	return cmd
}

// tokenError maps 400 token.alreadyExists (a race with another client) to
// a conflict.
func tokenError(err error) error {
	var apiErr *client.APIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusBadRequest && strings.Contains(string(apiErr.Body), "token.alreadyExists") {
		return clierr.Conflict("the user already has a token with this name; nothing was created").WithCause(err)
	}

	return err
}

func newTokenDeleteCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "delete <userId> <tokenId>",
		Short: "Revoke a Personal Access Token of a user",
		Long: `Revoke a Personal Access Token. Dangerous: every client using it gets 401 at once.
gctl reads the user's tokens, prints the plan and refuses (exit 2) until
confirmed with --confirm <token> from --dry-run, or --yes on a terminal. A token
that is already gone is exit 5.`,
		Example: `  gctl apim user token delete bbbb1111-2222-3333-4444-555566667777 cccc1111-2222-3333-4444-555566667777 --dry-run -o json`,
		Args:    cobra.ExactArgs(2),
		RunE: func(c *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			userID, tokenID := args[0], args[1]
			for _, id := range args {
				if err := client.ValidateID(id); err != nil {
					return clierr.Usage("invalid id: %s", err.Error())
				}
			}

			tokens, err := listTokens(f, userID)
			if err != nil {
				return err
			}

			var found map[string]any

			for _, t := range tokens {
				if aiop.Str(t, "id") == tokenID {
					found = t
				}
			}

			if found == nil {
				return clierr.NotFound("user %s has no token %s", userID, tokenID).
					WithHint("list them with 'gctl apim user token list " + userID + "'")
			}

			before, _ := json.Marshal(found)
			w := &aiop.Write{F: f, Cmd: c, Opts: opts, Tier: cmdmeta.TierDangerous}
			w.Items = []aicmd.PlanItem{{Action: "delete", Method: http.MethodDelete, Path: tokensPath(f, userID, tokenID), Kind: "PersonalAccessToken",
				ID: tokenID, Description: "token " + aiop.Str(found, "name"), BeforeDigest: aicmd.BeforeDigest(before)}}
			w.Notes = []string{"clients using this token get 401 at once"}

			return w.Run(func() (aicmd.Action, error) {
				if err := f.APIM().DeleteUserToken(userID, tokenID); err != nil {
					return aicmd.Action{}, err
				}

				return aicmd.Action{ID: tokenID, Status: "deleted", Fields: map[string]any{"userId": userID}}, nil
			})
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)
	cmdmeta.SecurityRelevant(cmd)

	return cmd
}

type tokenCreate struct {
	userID, name, file string
	force              bool
	opts               aicmd.ConfirmOpts
}

func runTokenCreate(f *factory.Factory, c *cobra.Command, tc *tokenCreate) error {
	userID, name := tc.userID, tc.name
	if err := tc.validate(); err != nil {
		return err
	}

	existing, err := listTokens(f, userID)
	if err != nil {
		return err
	}

	for _, t := range existing {
		if aiop.Str(t, "name") == name {
			return clierr.Conflict("user %s already has a token named %q; nothing was created", userID, clierr.Sanitize(name)).
				WithHint("choose another --name, or delete it with 'gctl apim user token delete " + userID + " <tokenId>' (the token id is in error.details.id)").
				WithDetails(map[string]any{"id": aiop.Str(t, "id")})
		}
	}

	w := &aiop.Write{F: f, Cmd: c, Opts: tc.opts, Tier: cmdmeta.TierWrite}
	w.Items = []aicmd.PlanItem{{Action: "create", Method: http.MethodPost, Path: tokensPath(f, userID), Kind: "PersonalAccessToken",
		Description: "token " + name, BodyDigest: aicmd.BodyDigest(map[string]string{"name": name})}}
	w.Notes = []string{"the token value is written to --token-file (0600) and never printed"}

	if self, serr := f.APIM().CurrentUserID(); serr != nil || self != userID {
		w.Tier = cmdmeta.TierDangerous
		w.Notes = append(w.Notes, "the token acts as user "+userID+", not as the user of this context: its holder can do what that user can do")

		if serr != nil {
			w.Notes = append(w.Notes, "the current user could not be read, so the create counts as for another user")
		}
	}

	return w.Run(func() (aicmd.Action, error) { return tc.mint(f) })
}

func (tc *tokenCreate) validate() error {
	if err := client.ValidateID(tc.userID); err != nil {
		return clierr.Usage("invalid user id: %s", err.Error())
	}

	if strings.TrimSpace(tc.name) == "" {
		return clierr.Usage("--name is required")
	}

	if tc.file == "" && !tc.opts.DryRun {
		return clierr.Usage("--token-file is required: the server returns the token only once")
	}

	if tc.file != "" {
		return checkTokenFile(tc.file, tc.force)
	}

	return nil
}

// mint creates the token and writes its value to the file, never to output.
func (tc *tokenCreate) mint(f *factory.Factory) (aicmd.Action, error) {
	out, err := f.APIM().CreateUserToken(tc.userID, tc.name)
	if err != nil {
		return aicmd.Action{}, tokenError(err)
	}

	var created struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Token string `json:"token"`
	}

	if err := json.Unmarshal(out, &created); err != nil || created.Token == "" {
		return aicmd.Action{}, clierr.New(clierr.CodeError, "the server answer carries no token value (token id %q)", created.ID)
	}

	secret := secretout.New(created.Token)

	n, werr := secret.WriteFile(tc.file, tc.force)
	if werr != nil {
		return aicmd.Action{}, clierr.New(clierr.CodeError, "token %s was created but could not be written; delete it with "+
			"'gctl apim user token delete %s %s' and retry", created.ID, tc.userID, created.ID).WithCause(werr)
	}

	return aicmd.Action{ID: created.ID, Status: "created", Fields: map[string]any{
		"name": created.Name, "userId": tc.userID, "tokenFile": map[string]any{"path": tc.file, "bytes": n},
	}}, nil
}
