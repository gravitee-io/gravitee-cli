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

package automation

import (
	"regexp"
	"sort"
	"strings"
)

// Tier names, mirrored from cmdmeta so this package stays free of cobra.
const (
	TierWrite     = "write"
	TierDangerous = "dangerous"
)

// Kind describes one declarative kind served by the Automation API. The
// registry is the single source for apply ordering, `gctl ai schema` and the
// exit-8 refusal of imperative-only kinds.
type Kind struct {
	Name string // manifest kind, e.g. McpProxy
	// Route is the collection below {AUTO}, e.g. "aim/mcp-proxies". For a
	// nested kind it is the child collection below the parent object, e.g.
	// "subscriptions" below "apis/{apiHrid}".
	Route string
	// ParentRoute and ParentField name the parent of a nested kind: the
	// parent collection ("apis", "portals") and the manifest field holding
	// the parent's hrid ("apiHrid", "portalHrid"). Empty for top-level kinds.
	ParentRoute string
	ParentField string
	Description string
	// Tier is the tier a create or update of this kind plans at.
	Tier string
	Rank int // apply order; deletes run in reverse
	// DryRunPut: the server honours PUT ?dryRun=true. The 4.14.3 spec omits
	// it for subscriptions, and the server then persists, so gctl never
	// sends a dry-run PUT for a kind without it.
	DryRunPut bool
	// DryRunDelete: the server honours DELETE ?dryRun=true (4.14+). Every
	// other DELETE ignores the parameter and deletes.
	DryRunDelete bool
	// SecurityRelevant marks kinds that grant access.
	SecurityRelevant bool
}

// Nested reports whether the kind lives below a parent object.
func (k *Kind) Nested() bool {
	return k.ParentRoute != ""
}

// Kinds is the kind registry, in rank order.
var Kinds = []*Kind{
	{Name: "Application", Route: "applications", Rank: 5, Tier: TierWrite, DryRunPut: true,
		Description: "An API consumer (core Automation)"},
	{Name: "Group", Route: "groups", Rank: 6, Tier: TierDangerous, DryRunPut: true,
		Description: "A group of users with membership and permissions (always dangerous)"},
	{Name: "Dictionary", Route: "dictionaries", Rank: 7, Tier: TierWrite, DryRunPut: true,
		Description: "A manual or dynamic key/value dictionary"},
	{Name: "AuthzSchema", Route: "authz/schemas", Rank: 10, Tier: TierDangerous, DryRunPut: true,
		Description: "A GAPL authorization schema (always dangerous)"},
	{Name: "AuthzPdp", Route: "authz/pdps", Rank: 20, Tier: TierDangerous, DryRunPut: true, DryRunDelete: true,
		Description: "A policy decision point (always dangerous)"},
	{Name: "AuthzEntity", Route: "authz/entities", Rank: 30, Tier: TierWrite, DryRunPut: true, DryRunDelete: true,
		Description: "An authorization entity (principal, resource or group)"},
	{Name: "AuthzPolicy", Route: "authz/policies", Rank: 40, Tier: TierDangerous, DryRunPut: true, DryRunDelete: true,
		Description: "A GAPL policy; applying deploys it (always dangerous)"},
	{Name: "CatalogMcpServer", Route: "aim/catalog/mcp-servers", Rank: 50, Tier: TierWrite, DryRunPut: true,
		Description: "An AI catalog MCP server; apply and dry run contact the upstream"},
	{Name: "McpProxy", Route: "aim/mcp-proxies", Rank: 60, Tier: TierWrite, DryRunPut: true,
		Description: "An MCP proxy or studio (owns its flows)"},
	{Name: "SharedPolicyGroup", Route: "shared-policy-groups", Rank: 65, Tier: TierWrite, DryRunPut: true, DryRunDelete: true,
		Description: "A shared policy group"},
	{Name: "ApiV4Definition", Route: "apis", Rank: 70, Tier: TierWrite, DryRunPut: true,
		Description: "A v4 API, including type LLM_PROXY and A2A_PROXY"},
	{Name: "Subscription", Route: "subscriptions", ParentRoute: "apis", ParentField: "apiHrid", Rank: 80, Tier: TierWrite,
		SecurityRelevant: true, Description: "An application's subscription to an API plan (no server dry run)"},
	{Name: "ApiDocumentation", Route: "documentations", ParentRoute: "apis", ParentField: "apiHrid", Rank: 85, Tier: TierWrite,
		DryRunPut: true, Description: "A documentation page of an API (next-gen portal)"},
	{Name: "ApiLink", Route: "links", ParentRoute: "apis", ParentField: "apiHrid", Rank: 85, Tier: TierWrite,
		DryRunPut: true, Description: "A navigation link of an API (next-gen portal)"},
	{Name: "PortalTheme", Route: "portal-themes", Rank: 88, Tier: TierWrite, DryRunPut: true,
		Description: "A next-gen portal theme"},
	{Name: "Portal", Route: "portals", Rank: 90, Tier: TierWrite, DryRunPut: true,
		Description: "A next-gen developer portal"},
	{Name: "PortalDocumentation", Route: "documentations", ParentRoute: "portals", ParentField: "portalHrid", Rank: 91,
		Tier: TierWrite, DryRunPut: true, Description: "A documentation page of a portal"},
	{Name: "PortalLink", Route: "links", ParentRoute: "portals", ParentField: "portalHrid", Rank: 91, Tier: TierWrite,
		DryRunPut: true, Description: "An external link in a portal's navigation"},
	{Name: "PortalListing", Route: "listings", ParentRoute: "portals", ParentField: "portalHrid", Rank: 91, Tier: TierWrite,
		DryRunPut: true, SecurityRelevant: true, Description: "APIs published at locations of a portal's navigation"},
}

// KindByName returns the registered kind, case-sensitively.
func KindByName(name string) *Kind {
	for _, k := range Kinds {
		if k.Name == name {
			return k
		}
	}

	return nil
}

// Names returns the registered kind names, sorted.
func Names() []string {
	out := make([]string, 0, len(Kinds))
	for _, k := range Kinds {
		out = append(out, k.Name)
	}

	sort.Strings(out)

	return out
}

// imperative names kinds the Automation API does not serve, with the command
// to use instead (exit 8).
var imperative = map[string]string{
	"Agent":          "gctl ai agent",
	"ApprovalRule":   "gctl ai approval rule create",
	"Plan":           "declare plans inside ApiV4Definition.plans or McpProxy.plans",
	"McpStudio":      "kind McpProxy with mode STUDIO",
	"LlmProxy":       "kind ApiV4Definition with type LLM_PROXY",
	"A2aProxy":       "kind ApiV4Definition with type A2A_PROXY",
	"Model":          "kind Provider (apiVersion gctl.gravitee.io/v1alpha1) with models[]",
	"EdgeApi":        "gctl ai edge api create",
	"CatalogSource":  "gctl ai catalog source create",
	"ApprovalPolicy": "gctl ai approval rule create",
}

// ImperativeHint returns the command to use for a kind that apply cannot
// declare, or "".
func ImperativeHint(kind string) string {
	return imperative[kind]
}

// hridRE is the Automation Hrid pattern (automation-core open-api.yaml).
var hridRE = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]+[a-zA-Z0-9]$`)

// ValidHrid reports whether s is a valid Automation hrid (max 256).
func ValidHrid(s string) bool {
	return len(s) <= 256 && hridRE.MatchString(s) && !strings.Contains(s, "..")
}

// NoDotHrid reports whether the kind is served by a module (aim, authz)
// whose hrid pattern has no '.' (AimHrid and the authz Hrid:
// ^[a-zA-Z0-9][a-zA-Z0-9_-]+[a-zA-Z0-9]$); the core kinds accept one.
func (k *Kind) NoDotHrid() bool {
	return strings.HasPrefix(k.Route, "aim/") || strings.HasPrefix(k.Route, "authz/")
}

// ValidHridFor reports whether s is a valid hrid for kind k: ValidHrid,
// without a '.' for a module kind (NoDotHrid).
func ValidHridFor(k *Kind, s string) bool {
	return ValidHrid(s) && (k == nil || !k.NoDotHrid() || !strings.Contains(s, "."))
}
