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

package mcpstudio

import (
	"slices"
	"sort"
	"strings"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/mcpcli"
)

// Catalog item kinds a studio serves.
const (
	kindTool     = "mcp-tool"
	kindPrompt   = "mcp-prompt"
	kindResource = "mcp-resource"
)

// createCheck is what the pre-write checks of a create learned.
type createCheck struct {
	apiTools int
	auth     []authEntry
}

// authEntry is one upstream credential of a create, with the studio tools
// of its catalog server (the read-back looks at their endpoint).
type authEntry struct {
	server string
	auth   map[string]any
	served []string
}

// checkCreate runs every check of a create body before any write (exit 2):
// AIM 4.14.3 answers 400 to a tools/list filter without FGA, to two tools
// with one effective name and to an upstream auth for a server the studio
// does not serve, but stores a studio with a prompt or resource id the
// catalog does not hold and drops it without a word (spike WP3-R2S4-1,
// product gap PG-WP3-15).
func checkCreate(f *factory.Factory, doc map[string]any) (createCheck, error) {
	if mcpcli.Bool(doc, "filterToolsList") && !mcpcli.Bool(doc, "fgaEnabled") {
		return createCheck{}, clierr.Usage("--filter-tools-list needs --fga").
			WithHint("the tools/list filter hides the tools a caller may not call; without FGA there is nothing to filter by")
	}

	if err := checkPlans(doc); err != nil {
		return createCheck{}, err
	}

	tools := specToolIDs(doc)

	apiTools, names, err := requireCatalogTools(f, tools)
	if err != nil {
		return createCheck{}, err
	}

	_, aliases := specEntries(doc)
	if err = uniqueToolNames(tools, aliases, names, nil); err != nil {
		return createCheck{}, err
	}

	for _, k := range []struct{ key, kind string }{{"promptIds", kindPrompt}, {"resourceIds", kindResource}} {
		if _, err = requireCatalogItems(f, specStrings(doc, k.key), k.kind); err != nil {
			return createCheck{}, err
		}
	}

	auth, err := createAuthEntries(f, doc, tools)

	return createCheck{apiTools: apiTools, auth: auth}, err
}

// checkPlans refuses (exit 2) an API_KEY plan without a security
// configuration: AIM 4.14.3 answers it with a 500 (a null pointer, nothing
// created; spike WP3-R2S4-1, PG-WP3-16). The flags always send one.
func checkPlans(doc map[string]any) error {
	plans, _ := doc["plans"].([]any)

	for _, p := range plans {
		m, _ := p.(map[string]any)
		sec, _ := m["security"].(map[string]any)

		if _, ok := sec["configuration"].(map[string]any); mcpcli.Str(sec, "type") == "API_KEY" && !ok {
			return clierr.Usage("plan %q: an API_KEY plan needs security.configuration", clierr.Sanitize(mcpcli.Str(m, "name"))).
				WithHint(`add "configuration": {"source": "HEADER"} to the plan's security (the flags send it)`)
		}
	}

	return nil
}

// createAuthEntries checks every upstream credential of a create (shape,
// and a catalog server whose tools the studio serves).
func createAuthEntries(f *factory.Factory, doc map[string]any, tools []string) ([]authEntry, error) {
	raw, _ := doc["upstreamAuth"].([]any)
	out := make([]authEntry, 0, len(raw))

	for _, e := range raw {
		m, _ := e.(map[string]any)
		server := mcpcli.Str(m, "catalogSourceId")
		auth, _ := m["upstreamAuth"].(map[string]any)

		if server == "" || auth == nil {
			return nil, clierr.Usage("every upstreamAuth entry needs a catalogSourceId and an upstreamAuth object")
		}

		if err := mcpcli.CheckUpstreamAuth(auth); err != nil {
			return nil, err
		}

		_, served, err := studioServer(f, "--upstream-auth-server", server, tools)
		if err != nil {
			return nil, err
		}

		out = append(out, authEntry{server: server, auth: auth, served: served})
	}

	return out, nil
}

// requireCatalogItems refuses (exit 2) an id that is not a catalog item of
// kind; it returns the items read.
func requireCatalogItems(f *factory.Factory, ids []string, kind string) ([]map[string]any, error) {
	items := make([]map[string]any, 0, len(ids))

	for _, id := range ids {
		data, err := f.AI().GetCatalogItem(id)
		if mcpcli.IsNotFound(err) {
			return nil, clierr.Usage("%s %s is not in the catalog", strings.TrimPrefix(kind, "mcp-"), aicmd.Cell(id)).
				WithHint("list the " + strings.TrimPrefix(kind, "mcp-") + "s of a catalog MCP server with 'gctl ai mcp-server " +
					strings.TrimPrefix(kind, "mcp-") + "s <serverId>'" + catalogHint(kind))
		}

		if err != nil {
			return nil, err
		}

		item := mcpcli.Object(data)
		if got := mcpcli.Str(item, "kind"); got != kind {
			return nil, clierr.Usage("catalog item %s is a %s, not an %s", aicmd.Cell(id), aicmd.Cell(got), kind)
		}

		items = append(items, item)
	}

	return items, nil
}

func catalogHint(kind string) string {
	if kind != kindTool {
		return ""
	}

	return ", and the tools made from APIs with 'gctl ai catalog item list --kind mcp-tool --source-kind apim.api'"
}

// uniqueToolNames refuses (exit 2) two tools that would be served under one
// name (alias, else the tool's name): AIM answers 400 "Duplicate effective
// tool names" (spike WP3-COMPL-16, WP3-R2S4-1). A tool whose name is not
// known is not compared. With checked non-nil, only a pair that holds one
// of checked is refused (compose: the tools a studio already serves are
// not judged again).
func uniqueToolNames(ids []string, aliases, names map[string]string, checked []string) error {
	seen := map[string]string{}

	for _, id := range ids {
		name := aliases[id]
		if name == "" {
			name = names[id]
		}

		if name == "" {
			continue
		}

		other, ok := seen[name]
		if ok && other != id && (checked == nil || slices.Contains(checked, id) || slices.Contains(checked, other)) {
			return clierr.Usage("tools %s and %s would both be served as %q", aicmd.Cell(other), aicmd.Cell(id), clierr.Sanitize(name)).
				WithHint("leave one out, or give one an alias (specification.tools[].alias in -f)")
		}

		seen[name] = id
	}

	return nil
}

// servedNames maps each tool a studio serves to its effective name (alias,
// else name) as the endpoints show it.
func servedNames(proxy map[string]any) map[string]string {
	out := map[string]string{}

	for _, cfg := range endpointConfigs(proxy) {
		s, _ := cfg["specification"].(map[string]any)
		items, _ := s["tools"].([]any)

		for _, it := range items {
			m, _ := it.(map[string]any)

			name := mcpcli.Str(m, "alias")
			if name == "" {
				name = mcpcli.Str(m, "name")
			}

			if id := mcpcli.Str(m, "id"); id != "" && name != "" {
				out[id] = name
			}
		}
	}

	return out
}

// specEntries reads the tool ids and aliases of a create body.
func specEntries(doc map[string]any) ([]string, map[string]string) {
	s, _ := doc["specification"].(map[string]any)
	items, _ := s["tools"].([]any)
	ids := []string{}
	aliases := map[string]string{}

	for _, it := range items {
		if m, ok := it.(map[string]any); ok {
			id := mcpcli.Str(m, "id")
			ids = append(ids, id)

			if a := mcpcli.Str(m, "alias"); a != "" {
				aliases[id] = a
			}
		}
	}

	return ids, aliases
}

// specStrings reads a list of ids (promptIds, resourceIds) of a create body.
func specStrings(doc map[string]any, key string) []string {
	s, _ := doc["specification"].(map[string]any)
	items, _ := s[key].([]any)
	out := []string{}

	for _, it := range items {
		if v, ok := it.(string); ok {
			out = append(out, v)
		}
	}

	return out
}

// createReadBack requires the new studio to show what was sent: tools,
// prompts, resources, name, context path, FGA, the tools/list filter, a
// description and every upstream credential (type, non-secret keys, a
// stored secret). Exit 6 after the write otherwise; nothing is undone.
func createReadBack(obs, doc map[string]any, auth []authEntry) error {
	for _, k := range []struct{ key, served, label string }{{"promptIds", "prompts", "prompt"}, {"resourceIds", "resources", "resource"}} {
		got, _ := specItems(obs, k.served)
		if want := specStrings(doc, k.key); !sameIDs(got, want) {
			return mcpcli.ReadbackMismatch("the studio serves %d %s(s), %d were requested", len(got), k.label, len(want))
		}
	}

	if key := studioDiff(obs, doc); key != "" {
		return mcpcli.ReadbackMismatch("the studio does not show the %s that was sent", key)
	}

	for _, a := range auth {
		if err := upstreamAuthReadBack(obs, upstreamAuthWrite{server: a.server, auth: a.auth, served: a.served}); err != nil {
			return err
		}
	}

	return nil
}

// studioDiff returns the first key (sorted) of name, contextPath,
// description, fgaEnabled and filterToolsList that does not read back; a
// context path is compared without a trailing slash, a description only
// when one was sent.
func studioDiff(obs, doc map[string]any) string {
	want := map[string]any{"name": mcpcli.Str(doc, "name"), "contextPath": strings.TrimSuffix(mcpcli.Str(doc, "contextPath"), "/"),
		"fgaEnabled": mcpcli.Bool(doc, "fgaEnabled"), "filterToolsList": mcpcli.Bool(doc, "filterToolsList")}
	got := map[string]any{"name": mcpcli.Str(obs, "name"), "contextPath": strings.TrimSuffix(mcpcli.Str(obs, "contextPath"), "/"),
		"fgaEnabled": mcpcli.Bool(obs, "fgaEnabled"), "filterToolsList": mcpcli.Bool(obs, "filterToolsList")}

	if d := mcpcli.Str(doc, "description"); d != "" {
		want["description"], got["description"] = d, mcpcli.Str(obs, "description")
	}

	keys := make([]string, 0, len(want))
	for k := range want {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	for _, k := range keys {
		if want[k] != got[k] {
			return k
		}
	}

	return ""
}

// keptItems requires a compose to keep the prompts and resources the
// studio served before (AIM drops the ones a specification PUT leaves out,
// spike WP3-R2S4-1).
func keptItems(before, after map[string]any) error {
	for _, k := range []string{"prompts", "resources"} {
		was, _ := specItems(before, k)
		now, _ := specItems(after, k)

		if !sameIDs(was, now) {
			return mcpcli.ReadbackMismatch("the studio served %d %s before the change and %d after", len(was), k, len(now))
		}
	}

	return nil
}

// composeNames refuses an added tool whose name another tool of the next
// set has: served tools keep their alias or name, added tools take the
// catalog name.
func composeNames(proxy map[string]any, next, added []string, addedNames map[string]string) error {
	names := servedNames(proxy)

	for id, n := range addedNames {
		if _, ok := names[id]; !ok {
			names[id] = n
		}
	}

	return uniqueToolNames(next, nil, names, added)
}
