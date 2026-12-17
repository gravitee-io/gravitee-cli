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
)

// NewUserCmdRO creates the user command with read-only subcommands.
func NewUserCmdRO(f *factory.Factory) *cobra.Command {
	var domainID string

	cmd := &cobra.Command{
		Use:     "user",
		Aliases: []string{"users"},
		Short:   "Manage users",
	}

	cmd.PersistentFlags().StringVar(&domainID, "domain", "", "Domain ID (required)")
	_ = cmd.MarkPersistentFlagRequired("domain")

	cmdutil.AddOutputFlags(cmd, f)

	cmd.AddCommand(newListCmd(f, &domainID))
	cmd.AddCommand(newGetCmd(f, &domainID))
	cmd.AddCommand(newUserAuditCmd(f, &domainID))
	cmd.AddCommand(newConsentCmdRO(f, &domainID))

	return cmd
}

// NewUserCmd creates the user parent command with all user subcommands.
func NewUserCmd(f *factory.Factory) *cobra.Command {
	var domainID string

	cmd := &cobra.Command{
		Use:     "user",
		Aliases: []string{"users"},
		Short:   "Manage users",
	}

	cmd.PersistentFlags().StringVar(&domainID, "domain", "", "Domain ID (required)")
	_ = cmd.MarkPersistentFlagRequired("domain")

	cmdutil.AddOutputFlags(cmd, f)

	cmd.AddCommand(newListCmd(f, &domainID))
	cmd.AddCommand(newGetCmd(f, &domainID))
	cmd.AddCommand(newCreateCmd(f, &domainID))
	cmd.AddCommand(newUpdateCmd(f, &domainID))
	cmd.AddCommand(newDeleteCmd(f, &domainID))
	cmd.AddCommand(newLockCmd(f, &domainID))
	cmd.AddCommand(newUnlockCmd(f, &domainID))
	cmd.AddCommand(newDisableCmd(f, &domainID))
	cmd.AddCommand(newEnableCmd(f, &domainID))
	cmd.AddCommand(newResetPasswordCmd(f, &domainID))
	cmd.AddCommand(newConsentCmd(f, &domainID))
	cmd.AddCommand(newUserRoleCmd(f, &domainID))
	cmd.AddCommand(newDeviceCmd(f, &domainID))
	cmd.AddCommand(newCredentialCmd(f, &domainID))
	cmd.AddCommand(newEnrolledFactorCmd(f, &domainID))
	cmd.AddCommand(newUserAuditCmd(f, &domainID))
	cmd.AddCommand(newSendRegistrationCmd(f, &domainID))
	cmd.AddCommand(newUpdateUsernameCmd(f, &domainID))
	cmd.AddCommand(newIdentityCmd(f, &domainID))
	cmd.AddCommand(newCertCredentialCmd(f, &domainID))
	cmd.AddCommand(newBulkCmd(f, &domainID))

	return cmd
}
