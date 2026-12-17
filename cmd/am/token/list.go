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

package token

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/secretout"
)

func newListCmd(f *factory.Factory) *cobra.Command {
	var userID string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the access tokens of an organization user",
		Example: `  gctl am token list --user user-uuid
  gctl am token list --user user-uuid -o json`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}
			return runList(f, userID)
		},
	}
	cmd.Flags().StringVar(&userID, "user", "", "Organization user ID (required)")
	_ = cmd.MarkFlagRequired("user")
	cmdmeta.SecretOutputFields(cmd, "[].token", "data[].token")
	return cmd
}

func runList(f *factory.Factory, userID string) error {
	data, err := listTokens(f, userID)
	if err != nil {
		return err
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}
	if f.OutputFormat != printer.FormatTable {
		// One rule for secrets in output (FB-E6): a token value never
		// reaches structured output either.
		masked, _ := secretout.MaskPaths(data, "[].token", "token", "data[].token")

		return p.PrintDetail(masked)
	}
	return p.PrintList(data, tokenColumns())
}

// listTokens reads the organization route. Earlier builds called a route
// under the security domain, which AM does not serve (a bare 404); it is
// tried only when the organization route answers 404 and a domain is set,
// so a server that has it keeps working. Both 404s end in one not-found
// error that says what the command manages.
func listTokens(f *factory.Factory, userID string) (json.RawMessage, error) {
	data, err := f.AM().ListOrgUserTokens(userID)
	if err == nil || clierr.Classify(err).Code != clierr.CodeNotFound {
		return data, err
	}

	if f.Resolved.Domain != "" {
		raw, derr := f.Client.Get(cmdutil.AMDomainPath(f, fmt.Sprintf("users/%s/tokens", userID)))
		if derr == nil {
			return json.RawMessage(raw), nil
		}

		if clierr.Classify(derr).Code != clierr.CodeNotFound {
			return nil, derr
		}
	}

	return nil, notAnOrgUser(f, userID)
}

func notAnOrgUser(f *factory.Factory, userID string) error {
	return clierr.NotFound("organization %s has no user %q", clierr.Sanitize(f.Resolved.Org), clierr.Sanitize(userID)).
		WithHint("'gctl am token' manages the management API tokens of organization users; to end a domain " +
			"user's tokens, run 'gctl am user disable <id> --domain <domain>' or 'gctl am user delete'")
}

func tokenColumns() []printer.Column {
	return []printer.Column{
		{Name: "ID", Value: func(i interface{}) string { return cmdutil.StringField(i, "id") }},
		{Name: "Token", Value: func(i interface{}) string { return maskToken(cmdutil.StringField(i, "token")) }},
		{Name: "Expires At", Value: func(i interface{}) string { return cmdutil.StringField(i, "expiresAt") }},
		{Name: "Created At", Value: func(i interface{}) string { return cmdutil.StringField(i, "createdAt") }},
	}
}

// maskToken returns a redacted form of a bearer token: last 4 chars only.
// Tokens are bearer credentials — printing them in full to stdout puts them
// into terminal scrollback, shell history, and CI logs.
func maskToken(token string) string {
	if token == "" {
		return ""
	}
	if len(token) <= 4 {
		return "***"
	}
	return "***" + token[len(token)-4:]
}
