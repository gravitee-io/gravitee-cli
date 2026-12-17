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
	"net/url"
	"strings"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/mcpcli"
)

// Catalog names on AIM 4.14.3 (spikes WP3-COMPL-7/8):
//   - a catalog MCP server is keyed by its entityId, mcp-server.<slug of the
//     name> (lower case, spaces as dashes), across every source; a second
//     create with a name of the same slug answers 500 "entityId [...] is
//     already used by another MCP server" (product gap PG-WP3-3);
//   - POST catalog/sources with the exact name of an existing source answers
//     200 with THAT source (nothing new is created), and an import into a
//     source that already holds a server REPLACES that server (same id), even
//     under another name.
// So gctl checks names before it writes and never treats a source it did not
// create as its own.

// duplicateEntityMarker is the text of the AIM 500 for a taken server name.
const duplicateEntityMarker = "is already used by another MCP server"

// slug approximates the AIM slug of a server name: lower case, every run of
// characters other than a-z and 0-9 becomes one dash, no dash at the ends.
func slug(name string) string {
	var b strings.Builder

	dash := false

	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)

			dash = false

			continue
		}

		if !dash && b.Len() > 0 {
			b.WriteByte('-')

			dash = true
		}
	}

	return strings.TrimSuffix(b.String(), "-")
}

// sameServerName reports whether a stored catalog server answers to name the
// way AIM may key it: the same name in any case, or the same slug through any
// of the stored name, the stored slug or the entityId. gctl's slug is only an
// approximation (AIM keeps '_' in some slugs, spike WP3-COMPL-17), so both the
// raw name and its slug are compared.
func sameServerName(srv map[string]any, name string) bool {
	if strings.TrimSpace(name) == "" {
		return false
	}

	other := mcpcli.Str(srv, "definition", "serverInfo", "name")
	stored := mcpcli.Str(srv, "slug")
	entity := mcpcli.Str(srv, "entityId")

	if strings.EqualFold(other, name) || strings.EqualFold(stored, name) || strings.EqualFold(entity, "mcp-server."+name) {
		return true
	}

	want := slug(name)

	return want != "" && (slug(other) == want || slug(stored) == want || slug(strings.TrimPrefix(entity, "mcp-server.")) == want)
}

// allServers lists every catalog MCP server. A list cut at the fetch cap
// cannot prove that a name is free or that a source holds no server, so it
// is refused (exit 8) rather than planned as a plain write.
func allServers(f *factory.Factory, why string) ([]map[string]any, error) {
	page, err := f.AI().ListMCPServers(gamma.ListOpts{All: true})
	if err != nil {
		return nil, err
	}

	if page.Truncated {
		return nil, clierr.Unsupported("there are too many catalog MCP servers to %s", why)
	}

	out := make([]map[string]any, 0, len(page.Items))
	for _, raw := range page.Items {
		out = append(out, mcpcli.Object(raw))
	}

	return out, nil
}

// takenServer returns the id of a catalog server whose name the new name
// would collide with (sameServerName), or "".
func takenServer(f *factory.Factory, name string) (string, error) {
	servers, err := allServers(f, "check that the name is free")
	if err != nil {
		return "", err
	}

	for _, srv := range servers {
		if sameServerName(srv, name) {
			return mcpcli.Str(srv, "id"), nil
		}
	}

	return "", nil
}

// requireFreeServerName refuses (exit 6, before any write) a server name
// another catalog server already uses.
func requireFreeServerName(f *factory.Factory, name string) error {
	if strings.TrimSpace(name) == "" {
		return nil
	}

	id, err := takenServer(f, name)
	if err != nil || id == "" {
		return err
	}

	return clierr.Conflict("a catalog MCP server named %q already exists (id %s)", aicmd.Cell(name), aicmd.Cell(id)).
		WithHint("choose another name; to change that server use 'gctl ai mcp-server update' or 'resync'")
}

// duplicateNameError maps the AIM 500 for a taken server name (a race with
// the check above) to a conflict, so it is not retried as a transient error.
func duplicateNameError(err error) error {
	if err == nil {
		return nil
	}

	if ce := clierr.Classify(err); ce.HTTPStatus != 500 || !strings.Contains(ce.ServerMessage, duplicateEntityMarker) {
		return err
	}

	return clierr.Conflict("the catalog MCP server name is already used by another server").
		WithHint("choose another name").WithCause(err)
}

// sourceIDs lists every catalog source: id -> definition.name. A list cut
// at the fetch cap cannot prove a name is free, so it is refused.
func sourceIDs(f *factory.Factory) (map[string]string, error) {
	page, err := f.AI().ListCatalogSources(gamma.ListOpts{All: true}, url.Values{})
	if err != nil {
		return nil, err
	}

	if page.Truncated {
		return nil, clierr.Unsupported("there are too many catalog sources to check that the name is free").
			WithHint("import into a source you created with --source <id>")
	}

	ids := map[string]string{}

	for _, raw := range page.Items {
		src := mcpcli.Object(raw)
		ids[mcpcli.Str(src, "id")] = mcpcli.Str(src, "definition", "name")
	}

	return ids, nil
}

// requireFreeSourceName refuses (exit 6) an import name an existing catalog
// source already has: AIM would hand back that source and the import would
// replace its server.
func requireFreeSourceName(ids map[string]string, name string) error {
	for id, n := range ids {
		if n == name {
			return clierr.Conflict("a catalog source named %q already exists (id %s): importing would replace its server",
				aicmd.Cell(name), aicmd.Cell(id)).
				WithHint("choose another --name, or re-import into it on purpose with --source " + mcpcli.HintID(id, "<sourceId>"))
		}
	}

	return nil
}

// serversOfSource lists the catalog servers held by a source (the server
// list has no source filter): id -> name. A truncated list is refused, so a
// replacement is never planned as a plain write.
func serversOfSource(f *factory.Factory, source string) (map[string]string, error) {
	servers, err := allServers(f, "check which servers the source holds")
	if err != nil {
		return nil, err
	}

	out := map[string]string{}

	for _, srv := range servers {
		if mcpcli.Str(srv, "sourceId") == source {
			out[mcpcli.Str(srv, "id")] = mcpcli.Str(srv, "definition", "serverInfo", "name")
		}
	}

	return out, nil
}
