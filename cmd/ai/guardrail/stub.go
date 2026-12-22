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

// Package guardrail holds `gctl ai guardrail`: the shared, env-scoped
// request/response guardrails. A guardrail reaches the APIs that reference it
// (an LLM proxy's guardrails section); a deploy plan lists every API it
// reaches, and an undeploy is refused while any API references it.
package guardrail

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/factory"
)

// NewGuardrailCmd builds the group.
func NewGuardrailCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("guardrail", "Manage guardrails", "guardrails")
	aicmd.ROHelp(cmd, "Browse guardrails", "Browse the shared request and response guardrails and the APIs they reach.")
	cmd.Long = "Manage the shared request and response guardrails of the environment. A guardrail reaches the APIs " +
		"that reference it (an LLM proxy's guardrails section); its deploy plan lists every API it reaches, and it " +
		"can be undeployed only once no API references it."
	cmd.AddCommand(newListCmd(f), newGetCmd(f), newAPIsCmd(f), newDeploymentsCmd(f), newCreateCmd(f), newUpdateCmd(f),
		newDeployCmd(f), newUndeployCmd(f), newRollbackCmd(f), newDeleteCmd(f))

	return cmd
}
