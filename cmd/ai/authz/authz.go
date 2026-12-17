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

// Package authz holds `gctl ai authz` (WP2): GAPL policies, entities, PDPs
// and their AuthZEN endpoints, schemas, SCIM sync, evaluate (check),
// principal sync and the local GAPL lint. The policy language is GAPL.
package authz

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/factory"
)

// NewAuthzCmd builds the group.
func NewAuthzCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("authz", "Manage GAPL authorization: policies, entities, PDPs, schemas, SCIM sync")
	aicmd.ROHelp(cmd, "Browse GAPL authorization: policies, entities, PDPs, schemas, SCIM sync", "")

	cmd.AddCommand(
		newPolicyGroup(f), newEntityGroup(f), newPdpGroup(f), newSchemaGroup(f), newScimGroup(f),
		newCheckCmd(f), newPrincipalsGroup(f), newLintCmd(f),
	)

	return cmd
}
