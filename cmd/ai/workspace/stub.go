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

// Package workspace holds `gctl ai workspace` (wp4-llm).
//
// PARKED (amendments 2026-12-15, "Unreleased features are parked"): AI
// workspaces are not a released 4.14 feature (no console UI, not in
// production), so every leaf stays a hidden stub that exits 8, keeps its
// tier annotations and is left out of gctl-ro. The full implementation is
// kept on the local branch dr/parked-workspaces for when the feature ships.
package workspace

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// NewWorkspaceCmd builds the parked group: hidden stubs only.
func NewWorkspaceCmd(_ *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("workspace", "Manage AI workspaces, budgets and members", "workspaces")
	aicmd.ROHelp(cmd, "Browse AI workspaces, budgets and members", "")
	aicmd.AddStubs(cmd, groups, stubs)

	// The group itself is hidden too: `gctl ai --help` must not list an
	// unreleased feature (only its leaves were hidden before).
	cmd.Hidden = true

	return cmd
}

var groups = map[string]aicmd.StubGroup{
	"budget": {Short: "Manage workspace budgets", ROShort: "Browse workspace budgets"},
	"member": {Short: "Manage workspace members", ROShort: "Browse workspace members"},
	"model":  {Short: "Manage the models of an AI workspace"},
}

// Tiers are those of the parked implementation (wp4-llm, after its review
// fixes), so un-parking changes no annotation.
var stubs = []aicmd.StubSpec{
	{Path: "audit", Args: "<ws>", Short: "Show the audit log of an AI workspace (--events: the event types)", Tier: cmdmeta.TierRead, MaxTier: cmdmeta.TierRead, Surfaces: []string{cmdmeta.SurfaceGamma}, ExcludeFromRO: true},
	{Path: "budget create", Args: "<ws>", Short: "Create a workspace budget", Tier: cmdmeta.TierWrite, MaxTier: cmdmeta.TierWrite, Surfaces: []string{cmdmeta.SurfaceGamma}, ExcludeFromRO: true},
	{Path: "budget delete", Args: "<ws> <budgetId>", Short: "Delete a workspace budget (its members must be moved first; the last budget stays)", Tier: cmdmeta.TierDangerous, MaxTier: cmdmeta.TierDangerous, Surfaces: []string{cmdmeta.SurfaceGamma}, ExcludeFromRO: true},
	{Path: "budget list", Args: "<ws>", Short: "List the budgets of an AI workspace (costBudget in micro-dollars)", Tier: cmdmeta.TierRead, MaxTier: cmdmeta.TierRead, Surfaces: []string{cmdmeta.SurfaceGamma}, ExcludeFromRO: true},
	{Path: "budget update", Args: "<ws> <budgetId>", Short: "Update a workspace budget (raising or removing a limit is dangerous)", Tier: cmdmeta.TierWrite, MaxTier: cmdmeta.TierDangerous, Surfaces: []string{cmdmeta.SurfaceGamma}, SecurityRelevant: true, ExcludeFromRO: true},
	{Path: "create", Short: "Create an AI workspace with its default budget", Tier: cmdmeta.TierWrite, MaxTier: cmdmeta.TierWrite, Surfaces: []string{cmdmeta.SurfaceGamma}, ExcludeFromRO: true},
	{Path: "delete", Args: "<ws>", Short: "Delete an AI workspace with its budgets, members and LLM proxy", Tier: cmdmeta.TierDangerous, MaxTier: cmdmeta.TierDangerous, Surfaces: []string{cmdmeta.SurfaceGamma}, ExcludeFromRO: true},
	{Path: "deploy", Args: "<ws>", Short: "Deploy an AI workspace and its LLM proxies", Tier: cmdmeta.TierWrite, MaxTier: cmdmeta.TierWrite, Surfaces: []string{cmdmeta.SurfaceGamma}, ExcludeFromRO: true},
	{Path: "get", Args: "<ws>", Short: "Show an AI workspace, or one section of it (secrets redacted)", Tier: cmdmeta.TierRead, MaxTier: cmdmeta.TierRead, Surfaces: []string{cmdmeta.SurfaceGamma}, ExcludeFromRO: true},
	{Path: "list", Short: "List AI workspaces", Tier: cmdmeta.TierRead, MaxTier: cmdmeta.TierRead, Surfaces: []string{cmdmeta.SurfaceGamma}, ExcludeFromRO: true},
	{Path: "member add", Args: "<ws>", Short: "Add a member to an AI workspace (grants access: a subscription on the budget's plan)", Tier: cmdmeta.TierWrite, MaxTier: cmdmeta.TierWrite, Surfaces: []string{cmdmeta.SurfaceGamma}, SecurityRelevant: true, ExcludeFromRO: true},
	{Path: "member list", Args: "<ws>", Short: "List the members of an AI workspace", Tier: cmdmeta.TierRead, MaxTier: cmdmeta.TierRead, Surfaces: []string{cmdmeta.SurfaceGamma}, ExcludeFromRO: true},
	{Path: "member move", Args: "<ws> <subscriptionId>", Short: "Move a workspace member to another budget", Tier: cmdmeta.TierWrite, MaxTier: cmdmeta.TierWrite, Surfaces: []string{cmdmeta.SurfaceGamma}, ExcludeFromRO: true},
	{Path: "member remove", Args: "<ws> <subscriptionId>", Short: "Remove a member from an AI workspace (closes the subscription)", Tier: cmdmeta.TierDangerous, MaxTier: cmdmeta.TierDangerous, Surfaces: []string{cmdmeta.SurfaceGamma}, ExcludeFromRO: true},
	{Path: "member reveal-key", Args: "<ws> <subscriptionId>", Short: "Write a workspace member's API key to a new file (never to stdout)", Tier: cmdmeta.TierDangerous, MaxTier: cmdmeta.TierDangerous, Surfaces: []string{cmdmeta.SurfaceGamma}, ExcludeFromRO: true},
	{Path: "member usage", Args: "<ws>", Short: "Show the requests, tokens and cost of every workspace member", Tier: cmdmeta.TierRead, MaxTier: cmdmeta.TierRead, Surfaces: []string{cmdmeta.SurfaceGamma}, ExcludeFromRO: true},
	{Path: "model add", Args: "<ws>", Short: "Add an LLM provider and its models to an AI workspace", Tier: cmdmeta.TierWrite, MaxTier: cmdmeta.TierWrite, Surfaces: []string{cmdmeta.SurfaceGamma}, ExcludeFromRO: true},
	{Path: "model add-bulk", Args: "<ws>", Short: "Add several LLM providers to an AI workspace", Tier: cmdmeta.TierWrite, MaxTier: cmdmeta.TierWrite, Surfaces: []string{cmdmeta.SurfaceGamma}, ExcludeFromRO: true},
	{Path: "model remove", Args: "<ws> <providerKey> <modelKey>", Short: "Remove a model from an AI workspace", Tier: cmdmeta.TierDangerous, MaxTier: cmdmeta.TierDangerous, Surfaces: []string{cmdmeta.SurfaceGamma}, ExcludeFromRO: true},
	{Path: "model set-provider", Args: "<ws> <providerKey>", Short: "Replace one LLM provider of an AI workspace (its target, authentication, governance)", Tier: cmdmeta.TierWrite, MaxTier: cmdmeta.TierDangerous, Surfaces: []string{cmdmeta.SurfaceGamma}, SecurityRelevant: true, ExcludeFromRO: true},
	{Path: "permissions", Args: "<ws>", Short: "Show your own rights on an AI workspace (CRUD letters per permission)", Tier: cmdmeta.TierRead, MaxTier: cmdmeta.TierRead, Surfaces: []string{cmdmeta.SurfaceGamma}, ExcludeFromRO: true},
	{Path: "set", Args: "<ws>", Short: "Replace one section of an AI workspace (router, entrypoints, connection, analytics)", Tier: cmdmeta.TierWrite, MaxTier: cmdmeta.TierDangerous, Surfaces: []string{cmdmeta.SurfaceGamma}, ExcludeFromRO: true},
	{Path: "spend", Args: "<ws>", Short: "Rank the members of an AI workspace by spend", Tier: cmdmeta.TierRead, MaxTier: cmdmeta.TierRead, Surfaces: []string{cmdmeta.SurfaceGamma}, ExcludeFromRO: true},
	{Path: "spend-export", Args: "<ws>", Short: "Export the member spend of an AI workspace (CSV) to a file", Tier: cmdmeta.TierRead, MaxTier: cmdmeta.TierRead, Surfaces: []string{cmdmeta.SurfaceGamma}, ExcludeFromRO: true},
	{Path: "update", Args: "<ws>", Short: "Rename or re-describe an AI workspace (no change: no PUT)", Tier: cmdmeta.TierWrite, MaxTier: cmdmeta.TierWrite, Surfaces: []string{cmdmeta.SurfaceGamma}, ExcludeFromRO: true},
}
