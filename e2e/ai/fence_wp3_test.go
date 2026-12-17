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

//go:build e2e_gamma

package aie2e

import "net/http"

// WP3 write-fence registrations (07 §7.2): the create collections of MCP
// proxies, studios, catalog sources and servers (with their children) and
// workflow tools, with the identity pointers the WP3 spikes recorded, and
// the documented non-persisting POSTs (spikes SB-MCP-7, SB-WF-1, SB-WF-3,
// and the 9013794b discovery spike).
func init() {
	registerPathWord("_verify", "paths", "_import", "preview", "definition", "_export", "_duplicate", "connection",
		"entrypoints", "protocol-versions", "human-approval", "mcp-studios", "specification", "fga", "catalog",
		"mcp-servers", "tools", "prompts", "resources", "_importFromApis", "sources", "imports", "mcp-server", "resync",
		"_test-connection", "_parse", "workflow-tools", "validate", "publish", "api-tools", "_generateCapabilities",
		"deployments", "pages", "_publish", "_close", "plans")

	registerCreateCollection("mcp-proxies", "/name")
	registerCreateCollection("mcp-studios", "/name")
	// POST {AIM}/mcp-proxies/_import/definition: the body is an export envelope.
	registerCreateCollection("definition", "/api/name")
	// POST {AIM}/mcp-proxies/{id}/_duplicate: allowed only under an owned id;
	// registering it records the copy's id.
	registerCreateCollection("_duplicate", "/contextPath")
	registerCreateCollection("sources", "/definition/name")
	registerCreateCollection("mcp-servers", "/definition/serverInfo/name")
	registerCreateCollection("_import", "/definition/serverInfo/name")
	registerCreateCollection("tools", "/definition/name")
	registerCreateCollection("prompts", "/definition/name")
	registerCreateCollection("resources", "/definition/name")
	registerCreateCollection("workflow-tools", "/name")
	registerCreateCollection("pages", "/name")

	const aim = `^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim`

	registerNonpersist(http.MethodPost, aim+`/mcp-proxies/_verify/paths$`)
	registerNonpersist(http.MethodPost, aim+`/mcp-proxies/_import/preview$`)
	registerNonpersist(http.MethodPost, aim+`/mcp-proxies/[^/]+/_import/preview$`)
	registerNonpersist(http.MethodPost, aim+`/catalog/mcp-servers/_parse$`)
	registerNonpersist(http.MethodPost, aim+`/workflow-tools/validate$`)
	registerNonpersist(http.MethodPost, aim+`/catalog/api-tools/_generateCapabilities$`)
	// N-5 (default taken by the wp3 completion session, amendments
	// 2026-12-15): server-side MCP discovery persists nothing (spike
	// 9013794b: catalog sources, servers, items and proxies counted before
	// and after; McpDiscoverRequest says so). The live tests point it only
	// at their own in-test upstream (M3b.7).
	registerNonpersist(http.MethodPost, aim+`/catalog/sources/_discover$`)
}
