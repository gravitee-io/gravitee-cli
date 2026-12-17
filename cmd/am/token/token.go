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
	"github.com/spf13/cobra"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
)

const longHelp = `Manage the account access tokens of an AM organization user: the tokens that
call the AM management API in that user's name (the same route as 'gctl am org
user-token', /organizations/<org>/users/<user>/tokens). --user takes the
organization user's id.

These are not the OAuth tokens a security domain issues to its end users. gctl
has no command that lists one domain user's tokens: to end them, disable the
user ('gctl am user disable <id> --domain <domain>', on which AM is expected
to delete the user's tokens) or delete it ('gctl am user delete'); see 'gctl am user disable
--help' for what each one leaves behind.`

// NewTokenCmdRO creates the token command with read-only subcommands.
func NewTokenCmdRO(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "token",
		Short: "Manage the management API access tokens of an organization user",
		Long:  longHelp,
		Args:  cobra.NoArgs,
	}
	cmdutil.AddOutputFlags(cmd, f)
	cmd.AddCommand(newListCmd(f))
	return cmd
}

// NewTokenCmd creates the parent "gctl am token" command.
func NewTokenCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "token",
		Short: "Manage the management API access tokens of an organization user",
		Long:  longHelp,
		Args:  cobra.NoArgs,
	}
	cmdutil.AddOutputFlags(cmd, f)
	cmd.AddCommand(newListCmd(f))
	cmd.AddCommand(newCreateCmd(f))
	cmd.AddCommand(newRevokeCmd(f))
	return cmd
}
