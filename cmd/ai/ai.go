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

// Package ai is the root of the `gctl ai` subtree: the Gamma / AI surfaces
// (the aim, authz, edge, esm, platform and portals modules) plus the
// declarative Automation API. Every
// command below it follows the agent contract in internal/clierr (exit codes,
// JSON error envelope) and internal/aicmd (output, confirmation, target).
package ai

import (
	"github.com/spf13/cobra"

	a2aproxycmd "gravitee.io/gctl/cmd/ai/a2aproxy"
	agentcmd "gravitee.io/gctl/cmd/ai/agent"
	apitoolcmd "gravitee.io/gctl/cmd/ai/apitool"
	applicationcmd "gravitee.io/gctl/cmd/ai/application"
	approvalcmd "gravitee.io/gctl/cmd/ai/approval"
	authprofilecmd "gravitee.io/gctl/cmd/ai/authprofile"
	authzcmd "gravitee.io/gctl/cmd/ai/authz"
	catalogcmd "gravitee.io/gctl/cmd/ai/catalog"
	credentialcmd "gravitee.io/gctl/cmd/ai/credential"
	declarativecmd "gravitee.io/gctl/cmd/ai/declarative"
	deployablecmd "gravitee.io/gctl/cmd/ai/deployable"
	doctorcmd "gravitee.io/gctl/cmd/ai/doctor"
	edgecmd "gravitee.io/gctl/cmd/ai/edge"
	esmcmd "gravitee.io/gctl/cmd/ai/esm"
	explaincmd "gravitee.io/gctl/cmd/ai/explain"
	guardrailcmd "gravitee.io/gctl/cmd/ai/guardrail"
	identitycmd "gravitee.io/gctl/cmd/ai/identity"
	llmproxycmd "gravitee.io/gctl/cmd/ai/llmproxy"
	mcpproxycmd "gravitee.io/gctl/cmd/ai/mcpproxy"
	mcpservercmd "gravitee.io/gctl/cmd/ai/mcpserver"
	mcpstudiocmd "gravitee.io/gctl/cmd/ai/mcpstudio"
	modelcmd "gravitee.io/gctl/cmd/ai/model"
	observecmd "gravitee.io/gctl/cmd/ai/observe"
	platformcmd "gravitee.io/gctl/cmd/ai/platform"
	plugincmd "gravitee.io/gctl/cmd/ai/plugin"
	portalcmd "gravitee.io/gctl/cmd/ai/portal"
	providercmd "gravitee.io/gctl/cmd/ai/provider"
	proxyplancmd "gravitee.io/gctl/cmd/ai/proxyplan"
	statuscmd "gravitee.io/gctl/cmd/ai/status"
	subscriptioncmd "gravitee.io/gctl/cmd/ai/subscription"
	versioncmd "gravitee.io/gctl/cmd/ai/version"
	workflowtoolcmd "gravitee.io/gctl/cmd/ai/workflowtool"
	workspacecmd "gravitee.io/gctl/cmd/ai/workspace"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
)

// NewAICmd builds the full ai subtree for gctl.
func NewAICmd(f *factory.Factory) *cobra.Command {
	return newAIBaseCmd(f)
}

// NewAICmdRO builds the ai subtree for gctl-ro: only leaves whose max tier is
// read remain (RO-1, RO-3).
func NewAICmdRO(f *factory.Factory) *cobra.Command {
	return aicmd.ReadOnlyTree(newAIBaseCmd(f))
}

func newAIBaseCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("ai", "Gravitee Gamma and AI: MCP, LLM and A2A proxies, agents, catalog, GAPL authorization, edge")
	cmd.Long = "Operate the Gravitee Gamma and AI surfaces. Every command under 'gctl ai' follows the agent " +
		"contract: stable exit codes, a JSON error envelope on stderr with -o json, and redacted output."
	aicmd.ROHelp(cmd, "Gravitee Gamma and AI, read-only: MCP, LLM and A2A proxies, agents, catalog, GAPL authorization, edge",
		"Inspect the Gravitee Gamma and AI surfaces without changing them. Every command under 'gctl-ro ai' follows the "+
			"agent contract: stable exit codes, a JSON error envelope on stderr with -o json, and redacted output.")

	cmd.PersistentPreRunE = func(c *cobra.Command, _ []string) error {
		return setup(f, c)
	}

	aicmd.AddOutputFlags(cmd, f)

	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return clierr.Usage("%s", clierr.Sanitize(err.Error())).WithHint("run the command with --help for usage")
	})

	for _, c := range versioncmd.NewCommands(f) {
		cmd.AddCommand(c)
	}

	for _, c := range doctorcmd.NewCommands(f) {
		cmd.AddCommand(c)
	}

	for _, c := range statuscmd.NewCommands(f) {
		cmd.AddCommand(c)
	}

	for _, c := range explaincmd.NewCommands(f) {
		cmd.AddCommand(c)
	}

	for _, c := range declarativecmd.NewCommands(f) {
		cmd.AddCommand(c)
	}

	cmd.AddCommand(
		mcpproxycmd.NewMCPProxyCmd(f),
		mcpservercmd.NewMCPServerCmd(f),
		llmproxycmd.NewLLMProxyCmd(f),
		a2aproxycmd.NewA2AProxyCmd(f),
		providercmd.NewProviderCmd(f),
		modelcmd.NewModelCmd(f),
		agentcmd.NewAgentCmd(f),
		catalogcmd.NewCatalogCmd(f),
		authzcmd.NewAuthzCmd(f),
		edgecmd.NewEdgeCmd(f),
		// Phase-1b groups (07 §3.2). Every leaf is a hidden stub until its
		// owner implements it; owners never need to edit this file.
		platformcmd.NewPlatformCmd(f),
		plugincmd.NewPluginCmd(f),
		credentialcmd.NewCredentialCmd(f),
		identitycmd.NewIdentityCmd(f),
		mcpstudiocmd.NewMCPStudioCmd(f),
		workflowtoolcmd.NewWorkflowToolCmd(f),
		apitoolcmd.NewAPIToolCmd(f),
		authprofilecmd.NewAuthProfileCmd(f),
		workspacecmd.NewWorkspaceCmd(f),
		portalcmd.NewPortalCmd(f),
		proxyplancmd.NewPlanCmd(f),
		subscriptioncmd.NewSubscriptionCmd(f),
		applicationcmd.NewApplicationCmd(f),
		deployablecmd.NewDeployableCmd(f),
		guardrailcmd.NewGuardrailCmd(f),
		observecmd.NewObserveCmd(f),
		approvalcmd.NewApprovalCmd(f),
		esmcmd.NewESMCmd(f),
	)

	acceptAll(cmd)

	return cmd
}

// acceptAll gives every list leaf that is not paged a --all flag that
// changes nothing (FB-09): SKILL.md tells agents to add --all to a list,
// and an unknown flag would exit 2 on the lists that return every item in
// one page anyway.
func acceptAll(root *cobra.Command) {
	for _, c := range root.Commands() {
		if c.HasSubCommands() {
			acceptAll(c)

			continue
		}

		if c.Name() != "list" || c.Flags().Lookup("all") != nil || c.InheritedFlags().Lookup("all") != nil {
			continue
		}

		c.Flags().Bool("all", false, "Accepted for uniformity: this list is not paged and always returns every item")
	}
}
