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
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

func newRoleCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "role",
		Short: "Manage console user roles",
		Args:  cobra.NoArgs,
	}

	cmd.AddCommand(newRoleAddCmd(f))

	return cmd
}

func newRoleAddCmd(f *factory.Factory) *cobra.Command {
	var (
		scope string
		role  string
	)

	cmd := &cobra.Command{
		Use:     "add <userId> --scope <scope> --role <role>",
		Short:   "Assign an organization or environment role to a user",
		Example: `  gctl apim user role add bbbb1111-2222-3333-4444-555566667777 --scope ENVIRONMENT --role USER`,
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			if err := cmdutil.ValidateEnum(scope, "scope", []string{"ORGANIZATION", "ENVIRONMENT"}); err != nil {
				return err
			}

			data, err := f.APIM().AddUserRole(args[0], scope, role)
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

			p.PrintMessage("Role '%s' (%s) assigned to user '%s'.", role, scope, args[0])

			return nil
		},
	}

	cmd.Flags().StringVar(&scope, "scope", "", "Role scope: ORGANIZATION or ENVIRONMENT (required)")
	cmd.Flags().StringVar(&role, "role", "", "Role name to assign (required)")
	_ = cmd.MarkFlagRequired("scope")
	_ = cmd.MarkFlagRequired("role")

	return cmd
}
