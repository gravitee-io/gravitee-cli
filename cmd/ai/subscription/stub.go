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

// Package subscription holds `gctl ai subscription` (wp11-platform): the
// subscriptions of an LLM, MCP or A2A proxy and their API keys, through the
// AIM per-type routes (07 P1b-1). API key values never reach stdout or
// stderr: they are masked in every response and `key reveal` writes one to a
// new 0600 file (07 P1b-6).
package subscription

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/factory"
)

// NewSubscriptionCmd builds the group.
func NewSubscriptionCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("subscription", "Manage the subscriptions of an AI proxy", "subscriptions")
	aicmd.ROHelp(cmd, "Browse the subscriptions of an AI proxy",
		"Browse the subscriptions of an LLM, MCP or A2A proxy. Every command takes --api <apiId>; API keys are masked.")
	cmd.Long = "Manage the subscriptions of an LLM, MCP or A2A proxy and their API keys. Every command takes --api <apiId>; " +
		"other API types are refused (exit 8): use 'gctl apim subscription'. API keys are always masked; " +
		"'key reveal' writes one to a new file."

	key := aicmd.GroupCmd("key", "Manage subscription API keys")
	key.AddCommand(newRenewCmd(f), newRevokeCmd(f), newSetExpiryCmd(f), newRevealCmd(f))

	cmd.AddCommand(newListCmd(f), newGetCmd(f), newCreateCmd(f), newTransferCmd(f), newChangeEndDateCmd(f),
		newExportCmd(f), key)
	cmd.AddCommand(newTransitionCmds(f)...)

	return cmd
}
