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

package mcpserver

import (
	"strings"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/mcpcli"
)

// Completion r1s3 (spikes WP3-COMPL-11/12): AIM answers a child id under
// any server path, lists the children of a server that does not exist as an
// empty page, and answers a second prompt or resource with a taken name with
// a 500. These checks keep the CLI answers about the server that was named.

// getChild reads one child and requires it to belong to server id (its
// parentId). A child of another server, or a catalog API tool (no parent),
// is not found here (exit 5), so get, update and delete never act on an
// object the command did not name.
func getChild(f *factory.Factory, id string, kind gamma.MCPChildKind, childID string) ([]byte, map[string]any, error) {
	data, err := f.AI().GetMCPServerChild(id, kind, childID)
	if err != nil {
		return nil, nil, err
	}

	ch := mcpcli.Object(data)
	if mcpcli.Str(ch, "parentId") != id {
		ci := children[kind]

		return nil, nil, clierr.NotFound("MCP server %s has no %s %s", aicmd.Cell(id), ci.singular, aicmd.Cell(childID)).
			WithHint("list them with 'gctl ai mcp-server " + ci.plural + " " + mcpcli.HintID(id, "<serverId>") + "'")
	}

	return data, ch, nil
}

// requireServer reads the server first, so the children of a server that
// does not exist are exit 5, not an empty list.
func requireServer(f *factory.Factory, id string) error {
	_, err := f.AI().GetMCPServer(id)

	return err
}

// sameChild reports whether a child named other collides with name: tools
// and prompts by name (any case, or the same slug), resources by uri.
func sameChild(kind gamma.MCPChildKind, name, other string) bool {
	if kind == gamma.MCPResources {
		return name == other
	}

	return strings.EqualFold(name, other) || (slug(name) != "" && slug(name) == slug(other))
}

// requireFreeChild refuses (exit 6, before any write) a child whose name
// (uri for a resource) the server already holds: AIM answers 409 for a tool
// and 500 for a prompt or resource (PG-WP3-4), and a rerun must not write.
// The child self (the one an update renames; "" for an add) is skipped.
func requireFreeChild(f *factory.Factory, id string, kind gamma.MCPChildKind, name, self string) error {
	ci := children[kind]

	page, err := f.AI().ListMCPServerChildren(id, kind, gamma.ListOpts{All: true})
	if err != nil {
		return err
	}

	if page.Truncated {
		return clierr.Unsupported("MCP server %s has too many %s to check that the %s is free", aicmd.Cell(id), ci.plural, ci.nameKey)
	}

	for _, raw := range page.Items {
		ch := mcpcli.Object(raw)
		if self != "" && mcpcli.Str(ch, "id") == self {
			continue
		}

		if sameChild(kind, name, mcpcli.Str(ch, "definition", ci.nameKey)) {
			return clierr.Conflict("MCP server %s already has a %s with %s %q (id %s)", aicmd.Cell(id), ci.singular, ci.nameKey,
				aicmd.Cell(name), aicmd.Cell(mcpcli.Str(ch, "id"))).
				WithHint("change it with 'gctl ai mcp-server " + ci.singular + " update " + mcpcli.HintID(id, "<serverId>") + " " +
					mcpcli.HintID(mcpcli.Str(ch, "id"), "<"+ci.singular+"Id>") + " -f <file>'")
		}
	}

	return nil
}
