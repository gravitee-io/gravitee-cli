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
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/mcpcli"
)

// import-entry on AIM 4.14.3 (spike WP3-COMPL-13b):
//   - POST catalog/mcp-servers/_import matches an existing server by the
//     entry's entityId, or by mcp-server.<slug of the name> when the entry has
//     none; a new entry gets its own mcp.manual catalog source (201, created
//     true; deleting the server deletes that source);
//   - an entry that matches a server REPLACES it (200, created false, same id):
//     tools, prompts and resources become the entry's (ids of kept names are
//     kept), children added or edited here are lost, and a list the entry
//     leaves out is emptied;
//   - an entry that matches a server of another source kind (mcp.server) is
//     refused with 409 {code, message}, nothing changed.
// So a re-import is dangerous unless the server already holds the entry
// (then nothing is sent), and a foreign server is refused before any write.

// entrySourceKind is the catalog source kind of a server stored from an entry.
const entrySourceKind = "mcp.manual"

// entryKinds are the child lists of an entry, with their identity key.
var entryKinds = []struct {
	key, id string
}{{"tools", "name"}, {"prompts", "name"}, {"resources", "uri"}}

// entryTarget returns the catalog server the entry would replace, or nil.
// An entry with an entityId matches that entityId (any case). An entry
// without one matches as broadly as a server name can (sameServerName),
// because AIM's slug of the name is not always gctl's (an entry named
// "my_srv" is keyed mcp-server.my_srv by AIM). Two or more matching servers
// are refused (exit 6): the CLI cannot tell which one AIM would replace.
func entryTarget(f *factory.Factory, e map[string]any) (map[string]any, error) {
	entityID := mcpcli.Str(e, "entityId")
	name := mcpcli.Str(e, "definition", "serverInfo", "name")

	if entityID == "" && strings.TrimSpace(name) == "" {
		return nil, nil
	}

	servers, err := allServers(f, "find the one this entry would replace")
	if err != nil {
		return nil, err
	}

	var found []map[string]any

	for _, srv := range servers {
		if (entityID != "" && strings.EqualFold(mcpcli.Str(srv, "entityId"), entityID)) ||
			(entityID == "" && sameServerName(srv, name)) {
			found = append(found, srv)
		}
	}

	switch len(found) {
	case 0:
		return nil, nil
	case 1:
		return found[0], nil
	}

	ids := make([]string, 0, len(found))
	for _, srv := range found {
		ids = append(ids, aicmd.Cell(mcpcli.Str(srv, "id")))
	}

	return nil, clierr.Conflict("the entry matches %d catalog MCP servers (%s): the import could replace any of them",
		len(found), strings.Join(ids, ", ")).
		WithHint("give the entry the entityId of the server to replace, or a name no server uses")
}

// foreignTarget refuses (exit 6, before any write) an entry whose server
// belongs to another source kind: AIM answers 409 and changes nothing.
func foreignTarget(srv map[string]any) error {
	kind := mcpcli.Str(srv, "sourceKind")
	if kind == entrySourceKind {
		return nil
	}

	id := mcpcli.Str(srv, "id")

	return clierr.Conflict("the entry names catalog MCP server %s (entityId %s), which belongs to a %s source: an entry "+
		"cannot replace it", aicmd.Cell(id), aicmd.Cell(mcpcli.Str(srv, "entityId")), aicmd.Cell(kind)).
		WithHint("change that server with 'gctl ai mcp-server update " + mcpcli.HintID(id, "<serverId>") +
			"' or 'resync', or give the entry another entityId and name")
}

// entryList returns an entry or export child list (absent: empty).
func entryList(doc map[string]any, key string) []any {
	l, _ := doc[key].([]any)

	return l
}

// emptyValue reports a value the server adds without meaning (null, "",
// an empty list or object).
func emptyValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}

	return false
}

// within reports whether every value of a is in b. With strict, b may
// hold other keys only when their value is empty.
func within(a, b any, strict bool) bool {
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)

		return ok && withinMap(x, y, strict)
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return emptyValue(x) && emptyValue(b)
		}

		for i := range x {
			if !within(x[i], y[i], strict) {
				return false
			}
		}

		return true
	}

	return reflect.DeepEqual(a, b)
}

func withinMap(x, y map[string]any, strict bool) bool {
	for k, v := range x {
		if !within(v, y[k], strict) {
			return false
		}
	}

	if !strict {
		return true
	}

	for k, v := range y {
		if _, ok := x[k]; !ok && !emptyValue(v) {
			return false
		}
	}

	return true
}

// entryHeld reports whether the server's export already holds the entry,
// so importing it would change nothing: the entityId, the definition and
// extensions keys the entry gives (the server adds derived keys such as
// capabilities), and every tool, prompt and resource, matched by name (uri
// for a resource), with nothing more on either side.
func entryHeld(e, export map[string]any) bool {
	if id := mcpcli.Str(e, "entityId"); id != "" && id != mcpcli.Str(export, "entityId") {
		return false
	}

	for _, k := range []string{"definition", "extensions"} {
		if v, ok := e[k]; ok && !within(v, export[k], false) {
			return false
		}
	}

	for _, kind := range entryKinds {
		mine, theirs := entryList(e, kind.key), entryList(export, kind.key)
		if len(mine) != len(theirs) {
			return false
		}

		for _, it := range mine {
			m, _ := it.(map[string]any)
			idx := slices.IndexFunc(theirs, func(o any) bool {
				om, _ := o.(map[string]any)

				return mcpcli.Str(om, kind.id) != "" && mcpcli.Str(om, kind.id) == mcpcli.Str(m, kind.id)
			})

			if idx < 0 || !within(m, theirs[idx], true) {
				return false
			}
		}
	}

	return true
}

// entryNames lists the identities of one child list.
func entryNames(doc map[string]any, key, id string) []string {
	out := []string{}

	for _, it := range entryList(doc, key) {
		m, _ := it.(map[string]any)
		out = append(out, mcpcli.Str(m, id))
	}

	slices.Sort(out)

	return out
}

// entryReplaceNotes say what a re-import replaces.
func entryReplaceNotes(srv, e map[string]any, counts map[string]any) []string {
	return []string{
		fmt.Sprintf("replaces catalog MCP server %s (%s): its %v tool(s), %v prompt(s) and %v resource(s) become the "+
			"entry's %d, %d and %d", aicmd.Cell(mcpcli.Str(srv, "id")), aicmd.Cell(mcpcli.Str(srv, "entityId")),
			counts["tools"], counts["prompts"], counts["resources"],
			len(entryList(e, "tools")), len(entryList(e, "prompts")), len(entryList(e, "resources"))),
		"tools, prompts and resources added or edited here are lost, and a list the entry leaves out is emptied; " +
			"a studio that serves a removed tool loses it",
	}
}

// entryReadBack requires the server's export to list the entry's tools,
// prompts and resources (by name, uri for a resource) after the import.
func entryReadBack(f *factory.Factory, id string, e map[string]any) error {
	raw, err := f.AI().ExportMCPServer(id)
	if err != nil {
		return err
	}

	var export map[string]any
	if json.Unmarshal(raw, &export) != nil {
		return mcpcli.ReadbackMismatch("the server's export is not a JSON object")
	}

	for _, kind := range entryKinds {
		if !slices.Equal(entryNames(e, kind.key, kind.id), entryNames(export, kind.key, kind.id)) {
			return mcpcli.ReadbackMismatch("the server's %s do not match the entry after the import", kind.key)
		}
	}

	return nil
}
