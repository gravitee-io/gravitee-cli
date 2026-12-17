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
	"fmt"
	"strings"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/mcpcli"
)

// Completion r2s3 (spike WP3-R2S3-1): a catalog server PUT stores a transport
// it does not know, a name another server uses and silently drops an
// extensions key it does not know; a child PUT stores a name (uri) another
// child of the server holds (PG-WP3-13, PG-WP3-14). These checks keep update
// from writing what create and add refuse, and make the read-back say when
// AIM dropped a key.

// serverName is the display name of a catalog server.
func serverName(srv map[string]any) string {
	return mcpcli.Str(srv, "definition", "serverInfo", "name")
}

// checkServerUpdate refuses, before any write, a new transport other than
// http or sse (exit 2) and a new name another catalog server answers to
// (exit 6), as create does.
func checkServerUpdate(f *factory.Factory, id string, cur, merged map[string]any) error {
	if tr := mcpcli.Str(merged, "extensions", "transport"); tr != mcpcli.Str(cur, "extensions", "transport") && !transports[tr] {
		return clierr.Usage("invalid extensions.transport %q", clierr.Sanitize(tr)).
			WithHint("allowed values are http (Streamable HTTP), sse")
	}

	name := serverName(merged)
	if name == serverName(cur) || strings.TrimSpace(name) == "" {
		return nil
	}

	servers, err := allServers(f, "check that the new name is free")
	if err != nil {
		return err
	}

	for _, srv := range servers {
		if other := mcpcli.Str(srv, "id"); other != id && sameServerName(srv, name) {
			return clierr.Conflict("another catalog MCP server answers to the name %q (id %s)", aicmd.Cell(name), aicmd.Cell(other)).
				WithHint("choose another name; AIM would store two servers with one name")
		}
	}

	return nil
}

// renameNotes say what a rename keeps: the entityId (and so the slug an
// import-entry matches) does not follow the new name.
func renameNotes(cur, merged map[string]any) []string {
	if serverName(merged) == serverName(cur) {
		return nil
	}

	return []string{mcpcli.Transition("server name", aicmd.Cell(serverName(cur)), aicmd.Cell(serverName(merged))) +
		fmt.Sprintf(" (entityId %s is kept)", aicmd.Cell(mcpcli.Str(cur, "entityId")))}
}

// sectionsReadBack requires every extensions and metadata key of the patch
// to read back as sent (a credential key present, a masked value skipped).
func sectionsReadBack(patch, after map[string]any) error {
	for _, sec := range []string{"extensions", "metadata"} {
		sent, ok := patch[sec].(map[string]any)
		if !ok {
			continue
		}

		stored, _ := after[sec].(map[string]any)
		if k := mcpcli.PatchDiff(sent, stored); k != "" {
			return mcpcli.ReadbackMismatch("%s.%s does not read back as sent (AIM drops a key it does not know)", sec, aicmd.Cell(k))
		}
	}

	return nil
}

// requireFreeRename refuses (exit 6, before any write) a child update whose
// new name (uri for a resource) another child of the server holds: AIM would
// store it (PG-WP3-13).
func requireFreeRename(f *factory.Factory, id string, kind gamma.MCPChildKind, childID string, cur, merged map[string]any) error {
	key := children[kind].nameKey

	name := mcpcli.Str(merged, "definition", key)
	if name == mcpcli.Str(cur, "definition", key) {
		return nil
	}

	if strings.TrimSpace(name) == "" {
		return clierr.Usage("the %s definition needs %q", children[kind].singular, key)
	}

	return requireFreeChild(f, id, kind, name, childID)
}
