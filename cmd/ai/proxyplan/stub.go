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

// Package proxyplan holds `gctl ai plan` (wp11-platform): the plans of an
// LLM, MCP or A2A proxy through the AIM per-type routes (07 P1b-1).
package proxyplan

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/factory"
)

// NewPlanCmd builds the group.
func NewPlanCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("plan", "Manage the plans of an AI proxy", "plans")
	aicmd.ROHelp(cmd, "Browse the plans of an AI proxy",
		"Browse the plans of an LLM, MCP or A2A proxy. Every command takes --api <apiId>; the proxy type is read from the API.")
	cmd.Long = "Manage the plans of an LLM, MCP or A2A proxy. Every command takes --api <apiId>; the proxy type is " +
		"read from the API and the matching AIM route is used. Other API types are refused (exit 8): use 'gctl apim plan'."
	cmd.AddCommand(newListCmd(f), newCreateCmd(f), newUpdateCmd(f), newReorderCmd(f))
	cmd.AddCommand(newLifecycleCmds(f)...)

	return cmd
}
