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

package catalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/agent/leafkit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/redact"
)

const (
	pathSources = "{AIM}/catalog/sources"
	// llmProviderKind prefixes the sourceKind of every LLM provider source.
	llmProviderKind = "llm.provider."
	llmCustomKind   = "llm.provider.custom"
	// agentProviderKind prefixes the sourceKind of every agent-provider source.
	agentProviderKind = "agent.provider."
)

// --- items ---

func newItemGroup(f *factory.Factory) *cobra.Command {
	return group("item", "Browse and delete catalog items", "Browse catalog items", []string{"items"},
		newItemListCmd(f), newItemGetCmd(f), itemEntity.deleteLeaf(f,
			"Delete any catalog item by id, whatever its kind. A source's items go with the source; an MCP server "+
				"takes its tools, prompts and resources with it. An item an MCP Studio or an LLM proxy uses is refused "+
				"by the server (409 <kind>.in_use, exit 6, nothing deleted; serverMessage names the users). An agent item with an identity is refused before any write (exit 6), as "+
				"'gctl ai agent delete' does: unlink its identity first."),
	)
}

var itemEntity = entity{
	kind: "catalog-item", label: "catalog item", path: "{AIM}/catalog/items", cli: "catalog item",
	get:      func(svc gamma.Service, id string) ([]byte, error) { return svc.GetCatalogItem(id) },
	remove:   func(svc gamma.Service, id string) error { return svc.DeleteCatalogItem(id) },
	fields:   envelopeFields,
	delGuard: refuseBoundAgentItem,
}

// refuseBoundAgentItem refuses to delete an agent item that has an
// identity, before any write: the agent's own delete refuses it (409
// agent.identity.present, its gateway application and subscriptions would be
// left behind) and a source delete that cascades to one leaves the binding
// for good (PG-WP5-1). Other kinds pass.
func refuseBoundAgentItem(svc gamma.Service, id string, m map[string]any) error {
	if leafkit.Str(m, "kind") != "agent" {
		return nil
	}

	identity, err := svc.AgentIdentity(id)
	if err != nil {
		return err
	}

	if len(bytes.TrimSpace(identity)) == 0 {
		return nil
	}

	return clierr.Conflict("the agent item %s has an identity; deleting it would leave its gateway application behind", id).
		WithHint("run 'gctl ai agent identity unlink " + id + "' first (it archives the agent's gateway application)")
}

// displayName is a catalog object's name for tables, plan notes and action
// fields: the definition name, else an apim.api source's API name, else an
// MCP server item's serverInfo name (WP5-R11: neither carries
// definition.name, so their NAME cell used to be empty).
func displayName(m map[string]any) string {
	return firstNonEmpty(leafkit.Str(m, "definition.name"), leafkit.Str(m, "definition.apiName"),
		leafkit.Str(m, "definition.serverInfo.name"))
}

// nameCol is the NAME column of the item and source lists (displayName).
var nameCol = aicmd.Column{Name: "name", Value: displayName}

func newItemListCmd(f *factory.Factory) *cobra.Command {
	var kind, q, source, sourceKind string

	s := spec("list", "List catalog items", nil, cmdmeta.TierRead)
	s.Long = "List the unified catalog projection. --kind is checked on the client: the server answers an unknown " +
		"kind with an empty list instead of an error. --source-kind is an exact source kind (no prefix: " +
		"llm.provider. matches nothing, unlike 'source list --kind'). An MCP server item's NAME is its serverInfo name."
	s.Example = "gctl ai catalog item list --kind mcp-tool --all -o json\n" +
		"gctl ai catalog item list --source <sourceId> --q weather -o json"

	return leafkit.List(f, s, leafkit.ListOpts{
		Columns: []aicmd.Column{
			leafkit.Col("kind", "kind"), nameCol, leafkit.Col("entity-id", "entityId"),
			leafkit.Col("source", "sourceKind"), leafkit.Col("id", "id"),
		},
		Flags: func(cmd *cobra.Command) {
			cmd.Flags().StringVar(&kind, "kind", "", "Item kind: "+strings.Join(gamma.CatalogKinds, ", "))
			cmd.Flags().StringVar(&q, "q", "", "Keep items whose name contains this text")
			cmd.Flags().StringVar(&source, "source", "", "Keep items of this source id")
			cmd.Flags().StringVar(&sourceKind, "source-kind", "", "Keep items of this source kind (exact, e.g. llm.provider.openai)")
			cmdmeta.FlagEnum(cmd, "kind", gamma.CatalogKinds...)
		},
		Check: func() error {
			if kind == "" {
				return nil
			}

			for _, k := range gamma.CatalogKinds {
				if k == kind {
					return nil
				}
			}

			return clierr.Usage("invalid --kind %q", clierr.Sanitize(kind)).
				WithHint("allowed values: " + strings.Join(gamma.CatalogKinds, ", "))
		},
	}, func(svc gamma.Service, _ []string, opts gamma.ListOpts) (gamma.Page, error) {
		filter := url.Values{}

		for k, v := range map[string]string{"kind": kind, "q": q, "sourceId": source, "sourceKind": sourceKind} {
			if v != "" {
				filter.Set(k, v)
			}
		}

		return svc.ListCatalogItems(opts, filter)
	})
}

func newItemGetCmd(f *factory.Factory) *cobra.Command {
	s := spec("get", "Show a catalog item", []string{"id"}, cmdmeta.TierRead)
	s.Untrusted = []string{"definition.description"}
	s.Long = "Show one item of the unified catalog projection by id, whatever its kind (model, MCP server, tool, " +
		"prompt, resource, skill, knowledge, agent). Stored credentials are redacted."
	s.Example = "gctl ai catalog item get <id> -o json"

	return leafkit.Get(f, s, "", func(svc gamma.Service, args []string) ([]byte, error) {
		return svc.GetCatalogItem(args[0])
	})
}

// --- sources ---

var sourceEntity = entity{
	kind: "catalog-source", label: "catalog source", path: pathSources, cli: "catalog source",
	get:    func(svc gamma.Service, id string) ([]byte, error) { return svc.GetCatalogSource(id) },
	create: func(svc gamma.Service, body any) ([]byte, error) { return svc.CreateCatalogSource(body) },
	prepare: func(svc gamma.Service, id string, p []byte) (*gamma.PreparedWrite, error) {
		return svc.PrepareCatalogSourceUpdate(id, p)
	},
	remove:   func(svc gamma.Service, id string) error { return svc.DeleteCatalogSource(id) },
	fields:   sourceFields,
	updFlds:  gamma.SourceRequestFields,
	escalate: sourceUpdateRisks,
	updLong: " The server merges the stored credentials into the update, so a patch that moves an endpoint " +
		"(baseUrl, url, endpoint, host), sets a secret field, points a credential reference elsewhere or changes " +
		"the sourceKind plans as dangerous (07 T4/T7) and needs --confirm.",
	delGuard: refuseSourceWithBoundAgents,
	delNotes: func(_ gamma.Service, m map[string]any) []string {
		notes := []string{"cascades: the source's items, the agents discovery found for it and its jobs are deleted with it"}
		if leafkit.Str(m, "sourceKind") == "manual" {
			notes = append(notes, "this is the environment's manual source: every agent registered by hand or from a card lives in it")
		}

		return notes
	},
}

// refuseSourceWithBoundAgents refuses to delete a source that holds an
// agent with an identity. Live 4.14.3 (product gap PG-WP5-1, spikes
// WP5-R2): the agent delete refuses a bound agent (409
// agent.identity.present), but the source delete cascades to it anyway and
// leaves its identity behind, so the agent's gateway application stays
// active and its Agent Identity Provider can never be deleted again (409
// in_use). The guard lists the source's agents (one GET) and reads each
// identity; a list that fails refuses the delete.
func refuseSourceWithBoundAgents(svc gamma.Service, id string, _ map[string]any) error {
	page, err := svc.ListAgents(gamma.ListOpts{All: true}, url.Values{"sourceId": {id}})
	if err != nil {
		return err
	}

	var bound []string

	for _, raw := range page.Items {
		agentID := leafkit.Str(leafkit.Decode(raw), "id")
		if agentID == "" {
			continue
		}

		identity, err := svc.AgentIdentity(agentID)
		if err != nil {
			return err
		}

		if len(bytes.TrimSpace(identity)) > 0 {
			bound = append(bound, agentID)
		}
	}

	if page.Truncated {
		return clierr.Conflict("the source holds more agents than gctl can check for identities; nothing was deleted").
			WithHint("unlink the identities of its agents ('gctl ai agent identity unlink <id>') and delete them first")
	}

	if len(bound) == 0 {
		return nil
	}

	return clierr.Conflict("%d agent(s) of the source have an identity; deleting the source would leave their identities and gateway applications behind", len(bound)).
		WithDetails(map[string]any{"agentsWithIdentity": bound}).
		WithHint("run 'gctl ai agent identity unlink " + hintID(bound[0], "<agentId from error.details>") + "' for each agent listed in details first")
}

// sourceUpdateRisks lists why a source patch is dangerous: the server
// re-sends the stored credential with the merged definition, so moving an
// endpoint sends that credential to the new host (SR-WP5-01).
func sourceUpdateRisks(before, patch map[string]any) []string {
	risks := leafkit.RiskyChanges(before, patch)

	if k, ok := patch["sourceKind"].(string); ok && k != leafkit.Str(before, "sourceKind") {
		risks = append(risks, fmt.Sprintf("changes the sourceKind from %s to %s", clierr.Sanitize(leafkit.Str(before, "sourceKind")), clierr.Sanitize(k)))
	}

	return risks
}

func sourceFields(m map[string]any) map[string]any {
	out := leafkit.Pick(m, "sourceKind", "agentCount", "creationDate")
	out["name"] = displayName(m)
	out["type"] = leafkit.Str(m, "definition.type")

	return out
}

func newSourceGroup(f *factory.Factory) *cobra.Command {
	return group("source", "Manage catalog sources", "Browse catalog sources", []string{"sources"},
		newSourceListCmd(f), newSourceGetCmd(f), newSourceCreateCmd(f), sourceEntity.updateLeaf(f),
		sourceEntity.deleteLeaf(f, "Delete a catalog source with its items, discovered agents and jobs. The server "+
			"refuses a source a job runs on, one an MCP Studio serves items of, or one an LLM proxy routes to (409). "+
			"A source with an agent that has an identity exits 6 and nothing is sent: the server would delete the agent "+
			"but keep its identity (unlink it first with 'gctl ai agent identity unlink')."),
		newSourceSyncCmd(f), newSourceTestCmd(f), newSourceDiscoverCmd(f), newSourceTemplatesCmd(f),
		newSourceSettingsCmd(f), newSourceDiscoverAgentsCmd(f), newSourceDiscoveredAgentsCmd(f),
		newSourceImportAgentsCmd(f), newSourceImportCandidatesCmd(f), newSourceImportModelsCmd(f),
		newSourceAddModelsCmd(f), newSourceResyncModelsCmd(f), newSourceAzureDeploymentsCmd(f),
	)
}

func newSourceListCmd(f *factory.Factory) *cobra.Command {
	var kind, q string

	s := spec("list", "List catalog sources", nil, cmdmeta.TierRead)
	s.Long = "List the catalog sources of the environment: MCP servers, LLM and agent providers, APIM APIs, " +
		"workflows and the manual source. --kind keeps one source kind (exact, or a prefix such as llm.provider.); " +
		"--q keeps the sources whose name contains the text, ignoring case; an apim.api source has no definition " +
		"name (its NAME cell is the API name), and the server's --q matches neither its API name nor its API id: " +
		"list them with --kind apim.api."
	s.Example = "gctl ai catalog source list --all -o json\n" +
		"gctl ai catalog source list --kind agent.provider. --q foundry -o json"

	return leafkit.List(f, s, leafkit.ListOpts{
		Columns: []aicmd.Column{
			nameCol, leafkit.Col("kind", "sourceKind"), leafkit.Col("type", "definition.type"),
			leafkit.Col("agents", "agentCount"), leafkit.Col("id", "id"),
		},
		Flags: func(cmd *cobra.Command) {
			cmd.Flags().StringVar(&kind, "kind", "", "Source kind, exact or prefix (e.g. llm.provider.)")
			cmd.Flags().StringVar(&q, "q", "", "Keep sources whose name contains this text")
		},
	}, func(svc gamma.Service, _ []string, opts gamma.ListOpts) (gamma.Page, error) {
		filter := url.Values{}
		if kind != "" {
			filter.Set("sourceKind", kind)
		}

		if q != "" {
			filter.Set("q", q)
		}

		return svc.ListCatalogSources(opts, filter)
	})
}

func newSourceGetCmd(f *factory.Factory) *cobra.Command {
	s := spec("get", "Show a catalog source (secrets redacted)", []string{"id"}, cmdmeta.TierRead)
	s.Long = "Show one catalog source with its definition. Stored secrets are answered masked by the server and " +
		"redacted again by gctl; an agent-provider source carries its plugin configuration as a JSON string."
	s.Example = "gctl ai catalog source get <id> -o json"

	return leafkit.Get(f, s, "", func(svc gamma.Service, args []string) ([]byte, error) {
		return svc.GetCatalogSource(args[0])
	})
}

// sourceCreateLong is the help of catalog source create.
const sourceCreateLong = "Create a source from a CatalogSourceRequest document (-f: {sourceKind, definition}) or from --kind " +
	"plus --definition-file. The server keys sources by name: MCP server (mcp.server), LLM provider and " +
	"agent-provider sources are known by their definition name, and the manual source is an environment " +
	"singleton. A create that names an existing source is answered with THAT source (HTTP 200, nothing " +
	"changed). gctl looks the name up first: when the source exists it sends nothing and reports status " +
	"\"exists\" with its id; it reports \"created\" only for a source the request made. Never delete an " +
	"\"exists\" source as if this run had created it. A secret the server stores masked cannot be compared: " +
	"\"exists\" then lists its field path in unverifiedSecretFields and warns on stderr, because a create never " +
	"changes an existing source; set a new secret with 'gctl ai catalog source update'. The definition needs " +
	"its type (manual and mcp.manual: manual, mcp.server: mcp-gateway, " +
	"llm.provider.*: llm-provider, agent.provider.*: agent-provider); without it gctl refuses the request " +
	"(exit 2, nothing sent: the server would answer only \"sourceKind and definition are required\"). " +
	"--kind manual without --definition-file sends the manual source's definition {type: manual, name: manual}."

func newSourceCreateCmd(f *factory.Factory) *cobra.Command {
	var kind, defFile string

	s := spec("create", "Create a catalog source", nil, cmdmeta.TierWrite)
	s.Long = sourceCreateLong
	// A rerun reports "exists" with nothing sent; a retry after exit 9 is
	// answered the stored source by name (claims S5-source-create-same).
	s.Idempotent = leafkit.True
	s.Example = "gctl ai catalog source create --kind manual --dry-run -o json\n" +
		"gctl ai catalog source create --kind manual --confirm <token> -o json\n" +
		"gctl ai catalog source create --kind mcp.server --definition-file def.yaml --dry-run\n" +
		"gctl ai catalog source create -f source.yaml -o json"

	var file string

	return leafkit.Mutate(f, s, func(c *cobra.Command) {
		c.Flags().StringVarP(&file, "file", "f", "", "CatalogSourceRequest document (JSON or YAML; - for stdin)")
		c.Flags().StringVar(&kind, "kind", "", "Source kind (sourceKind), e.g. mcp.server or llm.provider.custom")
		c.Flags().StringVar(&defFile, "definition-file", "", "The source definition (JSON or YAML)")
	}, func(svc gamma.Service, _ []string) (*leafkit.Planned, error) {
		body, err := sourceCreateBody(f, file, kind, defFile)
		if err != nil {
			return nil, err
		}

		var req map[string]any

		_ = json.Unmarshal(body, &req)
		wantName := leafkit.Str(req, "definition.name")
		wantKind := leafkit.Str(req, "sourceKind")

		known, match, err := existingSources(svc, wantKind, wantName)
		if err != nil {
			return nil, err
		}

		if match != nil {
			unverified, err := sameSource(req, match)
			if err != nil {
				return nil, err
			}

			return existsUnverified(f, match, unverified), nil
		}

		started := time.Now()

		return &leafkit.Planned{
			Notes: []string{"sources are keyed by name (mcp.server, LLM and agent-provider kinds) and the manual source is a singleton: " +
				"no source of this kind and name exists now, but if one appears first the server answers it and gctl reports \"exists\""},
			Steps: []leafkit.Step{{
				Item: leafkit.WithBody(leafkit.Item("create", http.MethodPost, pathSources, sourceEntity.kind, "", wantKind), body),
				Run:  func() ([]byte, error) { return svc.CreateCatalogSource(body) },
			}},
			Result: func(resp [][]byte) (aicmd.Action, error) {
				created := leafkit.Decode(resp[0])

				id := leafkit.Str(created, "id")
				if id == "" {
					return aicmd.Action{}, clierr.New(clierr.CodeError, "the server answered no source id")
				}

				raw, err := svc.GetCatalogSource(id)
				if err != nil {
					return aicmd.Action{}, err
				}

				m := leafkit.Decode(raw)
				status := "created"

				if known[id] || existed(m, wantName, started) {
					status = "exists"
				}

				return aicmd.Action{ID: id, Status: status, Fields: sourceFields(m)}, nil
			},
		}, nil
	})
}

// existingSources looks up, before a create, the sources the server would
// answer instead of creating one (it keys sources by name, and the manual
// source is a singleton). It returns the ids of every source of that name
// (any kind) and the one of the same kind, if any.
func existingSources(svc gamma.Service, kind, name string) (map[string]bool, map[string]any, error) {
	filter := url.Values{}

	switch {
	case kind == "manual":
		filter.Set("sourceKind", kind)
	case name != "":
		filter.Set("q", name)
	default:
		return map[string]bool{}, nil, nil
	}

	pg, err := svc.ListCatalogSources(gamma.ListOpts{All: true}, filter)
	if err != nil {
		return nil, nil, err
	}

	known := map[string]bool{}

	var match map[string]any

	for _, raw := range pg.Items {
		m := leafkit.Decode(raw)
		if kind != "manual" && leafkit.Str(m, "definition.name") != name {
			continue // q matches a substring, ignoring case
		}

		known[leafkit.Str(m, "id")] = true

		if match == nil && leafkit.Str(m, "sourceKind") == kind {
			match = m
		}
	}

	return known, match, nil
}

// sameSource proves that the existing source of the asked kind and name is
// what the create asks for (the server would answer it, changing nothing):
// every requested definition field is in the stored definition with the
// same value. A value the server stores masked ("********") cannot be
// compared and counts as equal; an agent-provider configuration (a JSON
// string) is compared decoded. The manual source is a singleton and always
// matches. Any other difference exits 6 with nothing sent: "exists" would
// claim a definition the server never applied.
func sameSource(req, stored map[string]any) ([]string, error) {
	if leafkit.Str(stored, "sourceKind") == "manual" {
		return nil, nil
	}

	want, _ := req["definition"].(map[string]any)
	have, _ := stored["definition"].(map[string]any)

	var differs, masked []string

	for k, v := range want {
		if !coversMasked(v, have[k], "definition."+k, &masked) {
			differs = append(differs, k)
		}
	}

	if len(differs) == 0 {
		sort.Strings(masked)

		return masked, nil
	}

	sort.Strings(differs)

	id := leafkit.Str(stored, "id")

	return nil, clierr.Conflict("a %s source named %q already exists with another definition (%s); nothing was sent: the server would answer it unchanged",
		clierr.Sanitize(leafkit.Str(stored, "sourceKind")), clierr.Sanitize(leafkit.Str(stored, "definition.name")), strings.Join(differs, ", ")).
		WithDetails(map[string]any{"id": id, "differs": differs}).
		WithHint("change it with 'gctl ai catalog source update " + hintID(id, "<id from error.details>") + " -f <patch>', or pick another name")
}

// coversMasked reports whether have holds want: maps hold every wanted key
// (recursively), lists match element by element, a stored mask matches any
// value (its path is added to masked: the value was not compared), two JSON
// object strings compare decoded, other values are equal.
func coversMasked(want, have any, path string, masked *[]string) bool {
	if h, ok := have.(string); ok && h == redact.Mask {
		*masked = append(*masked, path)

		return true
	}

	switch w := want.(type) {
	case map[string]any:
		h, ok := have.(map[string]any)

		return ok && coversMap(w, h, path, masked)
	case []any:
		h, ok := have.([]any)
		if !ok || len(h) != len(w) {
			return false
		}

		for i := range w {
			if !coversMasked(w[i], h[i], fmt.Sprintf("%s.%d", path, i), masked) {
				return false
			}
		}

		return true
	case string:
		h, _ := have.(string)

		var wd, hd map[string]any
		if w != h && strings.HasPrefix(strings.TrimSpace(w), "{") &&
			json.Unmarshal([]byte(w), &wd) == nil && json.Unmarshal([]byte(h), &hd) == nil {
			return coversMasked(wd, hd, path, masked)
		}

		return w == h
	default:
		return reflect.DeepEqual(want, have)
	}
}

// coversMap reports whether have holds every key of want (coversMasked).
func coversMap(want, have map[string]any, path string, masked *[]string) bool {
	for k, v := range want {
		if !coversMasked(v, have[k], path+"."+k, masked) {
			return false
		}
	}

	return true
}

// existsUnverified is the "exists" answer of source create. Fields the
// server stores masked were not compared (SEC-WP5C1-03): their paths (never
// their values) are in unverifiedSecretFields, the dry-run plan and a stderr
// warning say so, because a create never applies a new secret to an
// existing source; 'catalog source update' does.
func existsUnverified(f *factory.Factory, match map[string]any, unverified []string) *leafkit.Planned {
	id := leafkit.Str(match, "id")
	fields := sourceFields(match)

	planned := &leafkit.Planned{Unchanged: &aicmd.Action{ID: id, Status: "exists", Fields: fields}}
	if len(unverified) == 0 {
		return planned
	}

	paths := make([]string, len(unverified))
	for i, p := range unverified {
		paths[i] = clierr.Sanitize(p)
	}

	fields["unverifiedSecretFields"] = paths
	note := fmt.Sprintf("the source exists; %s stored masked, not compared: a create never changes them, "+
		"run 'gctl ai catalog source update %s -f <patch>' to set a new value", strings.Join(paths, ", "), hintID(id, "<id>"))
	planned.Notes = []string{note}
	aicmd.NewPrinter(f).Warn("%s", note)

	return planned
}

// existed is the fallback for a source that appeared between the lookup and
// the create (the client never sees the 200/201 status): another name than
// the one asked, or a creation date before the request (with a minute of
// clock skew).
func existed(m map[string]any, wantName string, started time.Time) bool {
	if wantName != "" && leafkit.Str(m, "definition.name") != wantName {
		return true
	}

	if t, err := time.Parse(time.RFC3339Nano, leafkit.Str(m, "creationDate")); err == nil {
		return t.Before(started.Add(-time.Minute))
	}

	return false
}

func sourceCreateBody(f *factory.Factory, file, kind, defFile string) (json.RawMessage, error) {
	if file != "" {
		if kind != "" || defFile != "" {
			return nil, clierr.Usage("-f cannot be combined with --kind or --definition-file")
		}

		body, err := leafkit.ReadDoc(file, f.IOStreams.In, "-f")
		if err != nil {
			return nil, err
		}

		return body, checkSourceRequest(body, "-f")
	}

	if kind == "manual" && defFile == "" {
		return json.Marshal(map[string]any{"sourceKind": kind, "definition": manualSourceDefinition})
	}

	if kind == "" || defFile == "" {
		return nil, clierr.Usage("give -f, or --kind with --definition-file (--kind manual needs no definition file)").
			WithHint("list the integration templates with 'gctl ai catalog source templates'")
	}

	def, err := leafkit.ReadDoc(defFile, f.IOStreams.In, "--definition-file")
	if err != nil {
		return nil, err
	}

	body, err := json.Marshal(map[string]any{"sourceKind": kind, "definition": def})
	if err != nil {
		return nil, err
	}

	return body, checkSourceRequest(body, "--definition-file")
}

// manualSourceDefinition is what --kind manual sends without
// --definition-file (the shape the server needs, R2-C18).
var manualSourceDefinition = map[string]any{"type": "manual", "name": "manual"}

// sourceDefinitionTypes maps a source kind (exact, or a prefix ending in a
// dot) to the definition type the server needs (spikes SB-AG-1, SB-MCP-5,
// WP4-C1, WP5-R5, WP5-R8).
var sourceDefinitionTypes = []struct{ kind, typ string }{
	{"manual", "manual"}, {"mcp.manual", "manual"}, {"mcp.server", "mcp-gateway"},
	{"llm.provider.", "llm-provider"}, {"agent.provider.", "agent-provider"},
}

// definitionTypeFor returns the definition type of a source kind, or "".
func definitionTypeFor(kind string) string {
	for _, d := range sourceDefinitionTypes {
		if kind == d.kind || (strings.HasSuffix(d.kind, ".") && strings.HasPrefix(kind, d.kind)) {
			return d.typ
		}
	}

	return ""
}

// checkSourceRequest refuses, before any call, a create request the server
// can only answer with 400 "sourceKind and definition are required"
// (WP5-R8): no sourceKind, no definition object, or a definition without
// its type. The message names the type the kind needs.
func checkSourceRequest(body json.RawMessage, flag string) error {
	var req map[string]any
	if json.Unmarshal(body, &req) != nil {
		return clierr.Usage("%s must hold one object", flag)
	}

	kind := leafkit.Str(req, "sourceKind")
	if kind == "" {
		return clierr.Usage("%s: sourceKind is required", flag).
			WithHint("list the source kinds with 'gctl ai catalog source templates'; the manual source is 'gctl ai catalog source create --kind manual'")
	}

	def, ok := req["definition"].(map[string]any)
	if !ok {
		return clierr.Usage("%s: definition must be an object", flag)
	}

	if t, _ := def["type"].(string); t != "" {
		return nil
	}

	want := definitionTypeFor(kind)
	if kind == "manual" {
		return clierr.Usage("%s: the definition of a manual source needs type: manual", flag).
			WithHint("run 'gctl ai catalog source create --kind manual' (it sends {type: manual, name: manual}), or add type: manual to the definition")
	}

	if want == "" {
		return clierr.Usage("%s: the definition needs its type (no type is known for sourceKind %s)", flag, clierr.Sanitize(kind)).
			WithHint("read the type of an existing source of that kind with 'gctl ai catalog source list --kind <kind> -o json'")
	}

	return clierr.Usage("%s: the definition needs type: %s for sourceKind %s", flag, want, clierr.Sanitize(kind)).
		WithHint("add type: " + want + " to the definition")
}

func newSourceSyncCmd(f *factory.Factory) *cobra.Command {
	var (
		wait    bool
		timeout time.Duration
	)

	s := spec("sync", "Start a sync run of an agent-provider source", []string{"id"}, cmdmeta.TierWrite)
	s.Long = "Start a background sync run: the provider's agents are discovered, then imported into the catalog " +
		"(the control plane calls the provider, 07 T8). gctl reads the source first and refuses any source that is " +
		"not an agent-provider source (exit 2, nothing sent). The status is \"sync-started\" with the runId. With " +
		"--wait, gctl polls the run until it ends (or --timeout, exit 9) and the status is the run's outcome in lower " +
		"case (success, partial, failed, canceled) with runStatus and failureMessage; a run that ended is not an " +
		"error of the command (exit 0): check the status. A source already running a discovery or an import is " +
		"refused by the server (409 source.job-running, exit 6)."
	s.Example = "gctl ai catalog source sync <id> --dry-run -o json\n" +
		"gctl ai catalog source sync <id> --wait --timeout 2m -o json"

	return leafkit.Mutate(f, s, func(cmd *cobra.Command) {
		cmd.Flags().BoolVar(&wait, "wait", false, "Poll the run until it ends")
		cmd.Flags().DurationVar(&timeout, "timeout", 5*time.Minute, "How long --wait polls")
	}, func(svc gamma.Service, args []string) (*leafkit.Planned, error) {
		id := args[0]

		raw, err := svc.GetCatalogSource(id)
		if err != nil {
			return nil, err
		}

		if k := leafkit.Str(leafkit.Decode(raw), "sourceKind"); !strings.HasPrefix(k, agentProviderKind) {
			return nil, clierr.Usage("source %s is a %s source; only agent-provider sources (%s*) sync",
				clierr.Sanitize(id), clierr.Sanitize(k), agentProviderKind).
				WithHint("list them with 'gctl ai catalog source list --kind " + agentProviderKind + "'")
		}

		return &leafkit.Planned{
			Notes: []string{"imports every agent the provider reports into the catalog; the control plane calls the provider"},
			Steps: []leafkit.Step{{
				Item: leafkit.WithBefore(leafkit.Item("sync", http.MethodPost, pathSources+"/{id}/_sync", sourceEntity.kind, id, ""), raw),
				Run:  func() ([]byte, error) { return svc.SyncCatalogSource(id) },
			}},
			Result: func(resp [][]byte) (aicmd.Action, error) {
				runID := leafkit.Str(leafkit.Decode(resp[0]), "runId")
				fields := map[string]any{"runId": runID}

				if !wait || runID == "" {
					return aicmd.Action{ID: id, Status: "sync-started", Fields: fields}, nil
				}

				run, err := pollRun(svc, id, runID, timeout)
				if err != nil {
					return aicmd.Action{}, err
				}

				outcome := runOutcome(run)
				fields["runStatus"] = outcome

				if msg := leafkit.Str(run, "failureMessage"); msg != "" {
					fields["failureMessage"] = clierr.Sanitize(msg)
				}

				return aicmd.Action{ID: id, Status: strings.ToLower(outcome), Fields: fields}, nil
			},
		}, nil
	})
}

// pollInterval is the --wait poll period (tests shorten it).
var pollInterval = 2 * time.Second

// runOutcome is a sync run's outcome (aim 6.0.0 SyncRunSummary.outcome:
// RUNNING, SUCCESS, PARTIAL, FAILED, CANCELED; live WP5-R5). There is no
// "status" key; it is read only as a fallback.
func runOutcome(run map[string]any) string {
	if o := leafkit.Str(run, "outcome"); o != "" {
		return o
	}

	return leafkit.Str(run, "status")
}

// pollRun reads a sync run until its outcome is not RUNNING or PENDING.
func pollRun(svc gamma.Service, sourceID, runID string, timeout time.Duration) (map[string]any, error) {
	deadline := time.Now().Add(timeout)

	for {
		raw, err := svc.GetSyncRun(sourceID, runID, nil)
		if err != nil {
			return nil, err
		}

		m := leafkit.Decode(raw)

		switch strings.ToUpper(runOutcome(m)) {
		case "RUNNING", "PENDING", "":
		default:
			return m, nil
		}

		if time.Now().After(deadline) {
			return nil, clierr.Transient("the sync run is still running after %s", timeout).
				WithHint(fmt.Sprintf("read it later with 'gctl ai catalog sync-run get %s %s'", sourceID, runID))
		}

		time.Sleep(pollInterval)
	}
}

func newSourceTestCmd(f *factory.Factory) *cobra.Command {
	var file string

	s := spec("test", "Test an agent-provider configuration without saving it", nil, cmdmeta.TierWrite)
	s.Long = "Ask the server to reach the agent provider with the configuration in -f ({providerId, configuration, " +
		"sourceId?}; configuration is the plugin configuration as a JSON string, as on an agent-provider source; " +
		"with sourceId a secret sent as ******** is the stored one). Nothing is stored; the control plane makes an " +
		"outbound call (07 T8). The answer is {success, message, elapsedMillis}: a provider that cannot be reached " +
		"is success false with the reason in message (exit 0). A missing providerId, a plugin that is not deployed " +
		"or a configuration its schema refuses is a 400 (exit 7). List the plugins with 'gctl ai plugin list --kind agent-provider'."
	s.Example = "gctl ai catalog source test -f provider-test.yaml --dry-run -o json\n" +
		"gctl ai catalog source test -f provider-test.yaml --confirm <token> -o json"

	return outbound(f, s, func(cmd *cobra.Command) {
		cmd.Flags().StringVarP(&file, "file", "f", "", "TestAgentProviderSourceRequest document (JSON or YAML)")
	}, "the control plane calls the provider; nothing is stored", func(svc gamma.Service, _ []string) (leafkit.Step, error) {
		body, err := fileBody(f, file)
		if err != nil {
			return leafkit.Step{}, err
		}

		return leafkit.Step{
			Item: leafkit.WithBody(leafkit.Item("test", http.MethodPost, pathSources+"/_test", sourceEntity.kind, "", ""), body),
			Run:  func() ([]byte, error) { return svc.TestCatalogSource(body) },
		}, nil
	})
}

func newSourceDiscoverCmd(f *factory.Factory) *cobra.Command {
	var file string

	s := spec("discover", "Discover what an MCP server offers, without saving it", nil, cmdmeta.TierWrite)
	s.Long = "Ask the server to connect to the MCP server in -f ({endpoint, transport, authHeaderName?, " +
		"authHeaderValue?, oauth?}) and list its capabilities (serverInfo, protocolVersion, tools, prompts, resources). " +
		"Credentials are used for this call only; nothing is stored. The control plane makes the call (07 T8): an " +
		"endpoint it cannot reach is answered 400 discover.failed (exit 7)."
	s.Example = "gctl ai catalog source discover -f discover.yaml --dry-run -o json\n" +
		"gctl ai catalog source discover -f discover.yaml --confirm <token> -o json"

	return outbound(f, s, func(cmd *cobra.Command) {
		cmd.Flags().StringVarP(&file, "file", "f", "", "McpDiscoverRequest document (JSON or YAML)")
	}, "the control plane connects to the MCP server; nothing is stored", func(svc gamma.Service, _ []string) (leafkit.Step, error) {
		body, err := fileBody(f, file)
		if err != nil {
			return leafkit.Step{}, err
		}

		return leafkit.Step{
			Item: leafkit.WithBody(leafkit.Item("discover", http.MethodPost, pathSources+"/_discover", sourceEntity.kind, "", ""), body),
			Run:  func() ([]byte, error) { return svc.DiscoverCatalogSource(body) },
		}, nil
	})
}

func newSourceTemplatesCmd(f *factory.Factory) *cobra.Command {
	s := spec("templates", "List the catalog source integration templates", nil, cmdmeta.TierRead)
	s.Long = "List the built-in integration templates (OpenAI, Anthropic, Azure Foundry, ...): the sourceKind an LLM " +
		"provider source made from the template gets, its authentication type and the models it offers for " +
		"import ('catalog source import-candidates'). The list is not paged."
	s.Example = "gctl ai catalog source templates\n" +
		"gctl ai catalog source templates -o json"

	return leafkit.List(f, s, leafkit.ListOpts{
		Unpaged: true,
		Columns: []aicmd.Column{
			leafkit.Col("name", "name"), leafkit.Col("source-kind", "sourceKind"), leafkit.Col("auth", "authType"),
			leafkit.CountCol("models", "models"), leafkit.Col("id", "id"),
		},
	}, func(svc gamma.Service, _ []string, _ gamma.ListOpts) (gamma.Page, error) {
		return svc.CatalogSourceTemplates()
	})
}

func newSourceSettingsCmd(f *factory.Factory) *cobra.Command {
	s := spec("settings", "Show the catalog source settings", nil, cmdmeta.TierRead)
	s.Long = "Show the settings the catalog UI adapts to. remoteEnabled tells whether the provider model registry " +
		"is loaded from a remote URL, which is what makes 'catalog source resync-models' meaningful."
	s.Example = "gctl ai catalog source settings -o json"

	return leafkit.Get(f, s, "", func(svc gamma.Service, _ []string) ([]byte, error) {
		return svc.CatalogSourceSettings()
	})
}

func newSourceDiscoverAgentsCmd(f *factory.Factory) *cobra.Command {
	s := spec("discover-agents", "Start a discovery of the agents an agent-provider source hosts", []string{"id"}, cmdmeta.TierWrite)
	s.Long = "Start a background discovery job on an agent-provider source (sourceKind agent.provider.*) and print " +
		"its jobId (202). The control plane calls the provider (07 T8); the job records each agent it finds on the " +
		"source, and nothing enters the catalog until 'catalog source import-agents'. Follow it with " +
		"'catalog source discovered-agents <id> --job <jobId>'; its status and error are in the environment's APIM " +
		"async jobs. A source already running a discovery or an import answers with that job. Another source kind " +
		"is a 400 source.not-agent-provider (exit 7); 'catalog source sync' runs a discovery and an import in one go."
	s.Example = "gctl ai catalog source discover-agents <id> --dry-run -o json\n" +
		"gctl ai catalog source discover-agents <id> --confirm <token> -o json"

	return outbound(f, s, nil, "the control plane calls the provider; the discovered agents are recorded on the source",
		func(svc gamma.Service, args []string) (leafkit.Step, error) {
			id := args[0]

			return leafkit.Step{
				Item: leafkit.Item("discover-agents", http.MethodPost, pathSources+"/{id}/_discover-agents", sourceEntity.kind, id, ""),
				Run:  func() ([]byte, error) { return svc.DiscoverSourceAgents(id) },
			}, nil
		})
}

func newSourceDiscoveredAgentsCmd(f *factory.Factory) *cobra.Command {
	var q, job string

	s := spec("discovered-agents", "List the agents a discovery found on a source", []string{"id"}, cmdmeta.TierRead)
	s.Long = "List the agents discovery runs found on an agent-provider source, by name, each flagged when it is " +
		"already imported. Nothing is asked from the provider: the list is empty until a discovery found agents. " +
		"--q keeps the agents whose name contains the text (any case); --job keeps the agents one discovery job " +
		"(the jobId of 'catalog source discover-agents') last saw. The agentId values feed 'catalog source import-agents'."
	s.Example = "gctl ai catalog source discovered-agents <id> --all -o json\n" +
		"gctl ai catalog source discovered-agents <id> --job <jobId> --q sales -o json"

	return leafkit.List(f, s, leafkit.ListOpts{
		Columns: []aicmd.Column{
			leafkit.Col("name", "name"), leafkit.Col("agent-id", "agentId"), leafkit.Col("imported", "alreadyImported"),
			leafkit.Col("discovered", "discoveredAt"),
		},
		Flags: func(cmd *cobra.Command) {
			cmd.Flags().StringVar(&q, "q", "", "Keep agents whose name contains this text (any case)")
			cmd.Flags().StringVar(&job, "job", "", "Keep the agents this discovery job last saw (jobId)")
		},
	}, func(svc gamma.Service, args []string, opts gamma.ListOpts) (gamma.Page, error) {
		filter := url.Values{}
		if q != "" {
			filter.Set("q", q)
		}

		if job != "" {
			filter.Set("jobId", job)
		}

		return svc.ListDiscoveredAgents(args[0], opts, filter)
	})
}

func newSourceImportAgentsCmd(f *factory.Factory) *cobra.Command {
	var agents []string

	s := spec("import-agents", "Import discovered agents into the catalog", []string{"id"}, cmdmeta.TierWrite)
	s.Long = "Start a background import job of the named discovered agents (their agentId values from " +
		"'catalog source discovered-agents') and print its jobId (202). The job fetches each agent from the provider " +
		"(07 T8) and writes it as an agent catalog item of the source; an agent imported before is refreshed in place " +
		"(same id). Per-agent errors are in the job (the environment's APIM async jobs), not in this answer. A source " +
		"running a discovery or another import is a 409 source.job-running (exit 6); another source kind is a 400 " +
		"source.not-agent-provider (exit 7)."
	s.Example = "gctl ai catalog source import-agents <id> --agent <agentId> --dry-run -o json\n" +
		"gctl ai catalog source import-agents <id> --agent <agentId> --confirm <token> -o json"

	return outbound(f, s, func(cmd *cobra.Command) {
		cmd.Flags().StringSliceVar(&agents, "agent", nil, "Provider agent id to import (repeatable)")
	}, "creates or refreshes catalog agents", func(svc gamma.Service, args []string) (leafkit.Step, error) {
		ids, err := splitIDs("agent", agents)
		if err != nil {
			return leafkit.Step{}, err
		}

		body := map[string]any{"agentIds": ids}
		id := args[0]

		return leafkit.Step{
			Item: leafkit.WithBody(leafkit.Item("import-agents", http.MethodPost, pathSources+"/{id}/_import-agents", sourceEntity.kind, id,
				fmt.Sprintf("%d agent(s)", len(ids))), body),
			Run: func() ([]byte, error) { return svc.ImportSourceAgents(id, body) },
		}, nil
	})
}

func newSourceImportCandidatesCmd(f *factory.Factory) *cobra.Command {
	var file string

	s := spec("import-candidates", "List the models a provider source can import", []string{"id"}, cmdmeta.TierWrite)
	s.Long = "Ask the provider which models it offers (a POST, so a provider token can travel in -f as " +
		"{azureToken}). Nothing is stored; the control plane may call the provider (07 T8). Only LLM provider " +
		"sources made from a template (sourceKind llm.provider.*, not llm.provider.custom) offer models: gctl " +
		"reads the source first and refuses any other kind (exit 2), because the server answers them with a 500 " +
		"that is not worth retrying. Each candidate carries a candidateId for 'catalog source import-models' and " +
		"alreadyImported."
	s.Example = "gctl ai catalog source import-candidates <id> --dry-run -o json\n" +
		"gctl ai catalog source import-candidates <id> --confirm <token> -o json"

	return outbound(f, s, func(cmd *cobra.Command) {
		cmd.Flags().StringVarP(&file, "file", "f", "", "Optional ImportCandidatesRequest document (JSON or YAML)")
	}, "the control plane calls the provider; nothing is stored", func(svc gamma.Service, args []string) (leafkit.Step, error) {
		var body any = map[string]any{}

		if file != "" {
			doc, err := fileBody(f, file)
			if err != nil {
				return leafkit.Step{}, err
			}

			body = doc
		}

		id := args[0]

		if err := requireTemplateProvider(svc, id, "offer import candidates"); err != nil {
			return leafkit.Step{}, err
		}

		return leafkit.Step{
			Item: leafkit.WithBody(leafkit.Item("list-candidates", http.MethodPost, pathSources+"/{id}/import-candidates", sourceEntity.kind, id, ""), body),
			Run:  func() ([]byte, error) { return svc.SourceImportCandidates(id, body) },
		}, nil
	})
}

// requireTemplateProvider reads the source and refuses (exit 2, before the
// POST) any source but an LLM provider made from a template: the server
// answers every other kind with a deterministic 500 (aim 6.0.0, spikes
// SB-CAT-1 and WP5-R1: "No template for sourceKind: llm.provider.custom" for
// a custom provider, the source kind for any non-LLM source).
func requireTemplateProvider(svc gamma.Service, id, what string) error {
	raw, err := svc.GetCatalogSource(id)
	if err != nil {
		return err
	}

	k := leafkit.Str(leafkit.Decode(raw), "sourceKind")

	switch {
	case !strings.HasPrefix(k, llmProviderKind):
		return clierr.Usage("source %s is a %s source; only LLM provider sources (%s*) %s",
			clierr.Sanitize(id), clierr.Sanitize(k), llmProviderKind, what).
			WithHint("list them with 'gctl ai catalog source list --kind " + llmProviderKind + "'")
	case k == llmCustomKind:
		return clierr.Usage("source %s is a custom LLM provider; only providers made from a template %s",
			clierr.Sanitize(id), what).
			WithHint("add models to a custom provider with 'gctl ai catalog source add-models " + id + " -f models.yaml'")
	}

	return nil
}

func newSourceImportModelsCmd(f *factory.Factory) *cobra.Command {
	var candidates []string

	s := spec("import-models", "Import models from a provider source", []string{"id"}, cmdmeta.TierWrite)
	s.Long = "Import the named candidates (candidateId values from 'import-candidates') of an LLM provider source " +
		"made from a template into the catalog. gctl reads the source first and refuses any other kind, a custom " +
		"provider included (exit 2): the server answers them with a 500 that is not worth retrying. A candidate " +
		"already imported is reported as skipped. The answer is {imported, skipped, items}: a rerun imports 0. The " +
		"server also counts a candidate id it does not know as skipped (200): gctl reads the source's models back and " +
		"exits 5 after the import when one of the requested candidates has no model with that queryName " +
		"(details: unknown, imported, skipped; the known ones are imported)."
	s.Example = "gctl ai catalog source import-models <id> --candidate <candidateId> --dry-run -o json\n" +
		"gctl ai catalog source import-models <id> --candidate <candidateId> --confirm <token> -o json"

	return leafkit.Mutate(f, s, func(cmd *cobra.Command) {
		cmd.Flags().StringSliceVar(&candidates, "candidate", nil, "Candidate id from import-candidates (repeatable)")
	}, func(svc gamma.Service, args []string) (*leafkit.Planned, error) {
		ids, err := splitIDs("candidate", candidates)
		if err != nil {
			return nil, err
		}

		body := map[string]any{"candidateIds": ids}
		id := args[0]

		if err := requireTemplateProvider(svc, id, "import models"); err != nil {
			return nil, err
		}

		return &leafkit.Planned{
			Notes: []string{"creates catalog models"},
			Steps: []leafkit.Step{{
				Item: leafkit.WithBody(leafkit.Item("import-models", http.MethodPost, pathSources+"/{id}/imports/models", sourceEntity.kind, id,
					fmt.Sprintf("%d model(s)", len(ids))), body),
				Run: func() ([]byte, error) { return svc.ImportSourceModels(id, body) },
			}},
			Output: func(resp [][]byte) error {
				if err := importedCandidates(svc, id, ids, resp[0]); err != nil {
					return err
				}

				return leafkit.PrintDoc(f, resp[0], "")
			},
		}, nil
	})
}

// importedCandidates is the import's read-back (05 §4.2): every requested
// candidate must now be a model of the source. The 4.14.3 server counts an
// unknown candidate id as skipped (200, WP5-R13); an imported model's
// queryName is its candidateId (WP5-R13: 36 candidates of 3 templates).
func importedCandidates(svc gamma.Service, sourceID string, ids []string, answer []byte) error {
	pg, err := svc.ListCatalogModels(gamma.ModelsCatalog, gamma.ListOpts{All: true}, url.Values{"sourceId": {sourceID}})
	if err != nil {
		return err
	}

	held := map[string]bool{}
	for _, raw := range pg.Items {
		held[leafkit.Str(leafkit.Decode(raw), "definition.queryName")] = true
	}

	var unknown []string

	for _, c := range ids {
		if !held[c] {
			unknown = append(unknown, clierr.Sanitize(c))
		}
	}

	if len(unknown) == 0 {
		return nil
	}

	doc := leafkit.Decode(answer)

	return clierr.NotFound("the source offers no candidate %s (the server counted it as skipped); nothing was imported for it",
		strings.Join(unknown, ", ")).
		WithDetails(map[string]any{"unknown": unknown, "imported": doc["imported"], "skipped": doc["skipped"]}).
		WithHint("list the source's candidateId values with 'gctl ai catalog source import-candidates " + hintID(sourceID, "<id>") + "'")
}

func newSourceAddModelsCmd(f *factory.Factory) *cobra.Command {
	var file string

	s := spec("add-models", "Add models by hand to an LLM provider source", []string{"id"}, cmdmeta.TierWrite)
	s.Long = "Add the models of -f ({models:[ModelDefinition]}, 1 to 100 objects; gctl refuses anything else with " +
		"exit 2 before any call) to an LLM provider source, custom or made from a template; any other source kind " +
		"is a 400 source.not_custom (exit 7). The answer lists the models created and one error per refused model " +
		"({code, index, message}: model.query_name.required, or model.query_name_taken for a queryName the source " +
		"already holds, also earlier in the same document): a refused model does not fail the command (exit 0), so " +
		"a re-run creates nothing and lists one model.query_name_taken per model."
	s.Example = "gctl ai catalog source add-models <id> -f models.yaml --dry-run -o json\n" +
		"gctl ai catalog source add-models <id> -f models.yaml --confirm <token> -o json"

	return outbound(f, s, func(cmd *cobra.Command) {
		cmd.Flags().StringVarP(&file, "file", "f", "", "ProviderModelsRequest document (JSON or YAML)")
	}, "creates catalog models", func(svc gamma.Service, args []string) (leafkit.Step, error) {
		body, err := fileBody(f, file)
		if err != nil {
			return leafkit.Step{}, err
		}

		n, err := checkModelsRequest(body)
		if err != nil {
			return leafkit.Step{}, err
		}

		id := args[0]

		return leafkit.Step{
			Item: leafkit.WithBody(leafkit.Item("add-models", http.MethodPost, pathSources+"/{id}/models", sourceEntity.kind, id,
				fmt.Sprintf("%d model(s)", n)), body),
			Run: func() ([]byte, error) { return svc.AddSourceModels(id, body) },
		}, nil
	})
}

// maxAddModels is the server's limit of one add-models call (WP5-R13:
// 101 models → 400 model.input.too_many).
const maxAddModels = 100

// checkModelsRequest refuses (exit 2, before any call) an add-models
// document the server refuses whole (WP5-R13: no or an empty models list
// 400 model.input.invalid, more than 100 400 model.input.too_many, an
// element that is not an object a 400 naming a Java class) and returns the
// number of models.
func checkModelsRequest(body json.RawMessage) (int, error) {
	var doc struct {
		Models []json.RawMessage `json:"models"`
	}

	if err := json.Unmarshal(body, &doc); err != nil {
		return 0, clierr.Usage("-f must be a ProviderModelsRequest object {models: [...]}; nothing was sent")
	}

	switch n := len(doc.Models); {
	case n == 0:
		return 0, clierr.Usage("-f has no models: give 1 to %d in models; nothing was sent", maxAddModels)
	case n > maxAddModels:
		return 0, clierr.Usage("-f has %d models; the server takes at most %d in one call: split the document; nothing was sent", n, maxAddModels)
	}

	for i, raw := range doc.Models {
		if !strings.HasPrefix(strings.TrimSpace(string(raw)), "{") {
			return 0, clierr.Usage("models[%d] is not an object (a ModelDefinition: name, queryName, provider, ...); nothing was sent", i)
		}
	}

	return len(doc.Models), nil
}

func newSourceResyncModelsCmd(f *factory.Factory) *cobra.Command {
	s := spec("resync-models", "Re-synchronise the imported models of every provider source", nil, cmdmeta.TierDangerous)
	s.Long = "Refresh the registry-owned fields of every imported model of every provider source in the " +
		"environment from the provider registry. Environment-wide (07 T5): it is never run by the live e2e suite. " +
		"The answer counts the models updated, unchanged, no longer in the registry and failed. Whether the registry " +
		"is remote: 'catalog source settings'."
	s.Example = "gctl ai catalog source resync-models --dry-run -o json\n" +
		"gctl ai catalog source resync-models --confirm <token> -o json"
	s.VerifiedOn = cmdmeta.VerifiedScratch

	return outbound(f, s, nil, "environment-wide: refreshes every imported model of every provider source",
		func(svc gamma.Service, _ []string) (leafkit.Step, error) {
			return leafkit.Step{
				Item: leafkit.Item("resync-models", http.MethodPost, pathSources+"/_resync-models", "catalog-model", "", "environment-wide"),
				Run:  func() ([]byte, error) { return svc.ResyncCatalogModels() },
			}, nil
		})
}

func newSourceAzureDeploymentsCmd(f *factory.Factory) *cobra.Command {
	var file string

	s := spec("azure-deployments", "List the deployments of an Azure account no provider holds yet", nil, cmdmeta.TierWrite)
	s.Long = "Ask the server to list an Azure account's deployments ({subscriptionId, resourceGroup, accountName, " +
		"azureToken? | discoveryCredentialId?, apiVersion?} in -f). Nothing is stored; the control plane calls the " +
		"Azure management API (07 T8): a pasted azureToken wins, else Gravitee signs in with the OAUTH2 platform " +
		"credential discoveryCredentialId names. The answer lists the deployments as model import candidates. " +
		"Missing coordinates (400 source.input.invalid), no token and no credential (llm-provider.azure-token-required), " +
		"an unknown credential (llm-provider.credential.not-found) or a refused sign-in exit 7. The token is never printed."
	s.Example = "gctl ai catalog source azure-deployments -f azure.yaml --dry-run -o json\n" +
		"gctl ai catalog source azure-deployments -f azure.yaml --confirm <token> -o json"

	return outbound(f, s, func(cmd *cobra.Command) {
		cmd.Flags().StringVarP(&file, "file", "f", "", "AzureDeploymentsRequest document (JSON or YAML)")
	}, "the control plane calls the Azure management API; nothing is stored", func(svc gamma.Service, _ []string) (leafkit.Step, error) {
		body, err := fileBody(f, file)
		if err != nil {
			return leafkit.Step{}, err
		}

		return leafkit.Step{
			Item: leafkit.WithBody(leafkit.Item("list-deployments", http.MethodPost, pathSources+"/azure-deployments", "azure-deployment", "", ""), body),
			Run:  func() ([]byte, error) { return svc.AzureDeployments(body) },
		}, nil
	})
}

// --- sync runs ---

func newSyncRunGroup(f *factory.Factory) *cobra.Command {
	return group("sync-run", "Browse catalog sync runs", "", []string{"sync-runs"}, newSyncRunListCmd(f), newSyncRunGetCmd(f))
}

// syncRunOutcomes are the run outcomes the spec's status filter takes;
// syncRecordResults the results of a run's agent records (aim 6.0.0).
var (
	syncRunOutcomes   = []string{"RUNNING", "SUCCESS", "PARTIAL", "FAILED", "CANCELED"}
	syncRecordResults = []string{"CREATED", "UPDATED", "UNCHANGED", "SKIPPED", "FAILED"}
)

// enumFilter checks a filter flag against the values the server takes (in
// any letter case, as the server does) before any call: an unknown value
// would be a server 400. It returns the value upper-cased, "" when unset.
func enumFilter(flag, value string, allowed []string) (string, error) {
	if value == "" {
		return "", nil
	}

	up := strings.ToUpper(value)
	if slices.Contains(allowed, up) {
		return up, nil
	}

	return "", clierr.Usage("invalid --%s %q", flag, clierr.Sanitize(value)).
		WithHint("allowed values (any case): " + strings.Join(allowed, ", "))
}

func newSyncRunListCmd(f *factory.Factory) *cobra.Command {
	var source, q, status, trigger string

	s := spec("list", "List agent-provider sync runs", nil, cmdmeta.TierRead)
	s.Long = "List the sync runs of every agent-provider source of the environment (the manual source and removed " +
		"sources have none), or of one source with --source, newest first. A run stored RUNNING stays RUNNING until " +
		"the server's sweep closes it as FAILED past its deadline. --status keeps one outcome (RUNNING, SUCCESS, " +
		"PARTIAL, FAILED, CANCELED, any case; checked on the client). --q keeps the runs whose outcome as the console " +
		"shows it (In progress, Success, Partial, Failed, Canceled), trigger (Manual, Scheduled) or, without --source, " +
		"source name contains the text, any case. --trigger keeps one trigger and needs --source: the " +
		"environment-wide list ignores it. An unknown --source is exit 5 (exit 7 when it is not a UUID). Read one run " +
		"with 'catalog sync-run get'."
	s.Example = "gctl ai catalog sync-run list --status failed --all -o json\n" +
		"gctl ai catalog sync-run list --source <sourceId> --trigger manual -o json"

	return leafkit.List(f, s, leafkit.ListOpts{
		Columns: []aicmd.Column{
			leafkit.Col("outcome", "outcome"), leafkit.Col("trigger", "trigger"), leafkit.Col("started", "startedAt"),
			leafkit.Col("source", "sourceId"), leafkit.Col("id", "id"),
		},
		Flags: func(cmd *cobra.Command) {
			cmd.Flags().StringVar(&source, "source", "", "Only the runs of this source id")
			cmd.Flags().StringVar(&q, "q", "", "Keep runs whose outcome, trigger or source name contains this text (any case)")
			cmd.Flags().StringVar(&status, "status", "", "Keep runs with this outcome: "+strings.Join(syncRunOutcomes, ", "))
			cmd.Flags().StringVar(&trigger, "trigger", "", "Keep runs with this trigger (Manual, Scheduled; any case); needs --source")
			cmdmeta.FlagEnum(cmd, "status", syncRunOutcomes...)
		},
		Check: func() error {
			if _, err := enumFilter("status", status, syncRunOutcomes); err != nil {
				return err
			}

			if trigger != "" && source == "" {
				return clierr.Usage("--trigger needs --source").
					WithHint("the environment-wide run list ignores trigger; use --q manual or --q scheduled instead")
			}

			return nil
		},
	}, func(svc gamma.Service, _ []string, opts gamma.ListOpts) (gamma.Page, error) {
		up, _ := enumFilter("status", status, syncRunOutcomes)
		filter := url.Values{}

		for k, v := range map[string]string{"q": q, "status": up, "trigger": trigger} {
			if v != "" {
				filter.Set(k, v)
			}
		}

		return svc.ListSyncRuns(source, opts, filter)
	})
}

func newSyncRunGetCmd(f *factory.Factory) *cobra.Command {
	var q, status string

	var page, perPage int

	s := spec("get", "Show a sync run with its agent records", []string{"sourceId", "runId"}, cmdmeta.TierRead)
	s.Long = "Show one sync run of a source: outcome, trigger, start and finish times, duration, progress, " +
		"counters, failureMessage, its position among the source's runs (newest = 1) with total, previousRunId / " +
		"nextRunId, and one page of its agent records {id, agentName, providerAgentId, result, reason?, " +
		"catalogAgentId?}, ordered by agent name. --q, --status, --page and --per-page narrow and page only the " +
		"records (the counters stay the stored ones); --status is one of CREATED, UPDATED, UNCHANGED, SKIPPED, " +
		"FAILED (any case; checked on the client). An unknown source or run is exit 5; a source or run id that is " +
		"not a UUID is exit 7. The run ids come from 'catalog sync-run list' or 'catalog source sync'. json and yaml " +
		"print the server document; the table prints the run's fields (counters.* and progress.* one per line), then " +
		"the page of records (AGENT, RESULT, REASON, PROVIDER-AGENT-ID, CATALOG-AGENT-ID, ID) with the record range on " +
		"stderr; a --page past the last one shows no records and says so."
	s.Example = "gctl ai catalog sync-run get <sourceId> <runId> -o json\n" +
		"gctl ai catalog sync-run get <sourceId> <runId> --status failed --per-page 50 -o json"

	var cmd *cobra.Command

	fetch := func(svc gamma.Service, args []string) ([]byte, error) {
		query, err := syncRunQuery(cmd, q, status, page, perPage)
		if err != nil {
			return nil, err
		}

		return svc.GetSyncRun(args[0], args[1], query)
	}

	cmd = leafkit.GetWith(f, s, "", func(c *cobra.Command) {
		c.Flags().StringVar(&q, "q", "", "Keep records whose agent name, provider agent id or reason contains this text (any case)")
		c.Flags().StringVar(&status, "status", "", "Keep records with this result: "+strings.Join(syncRecordResults, ", "))
		c.Flags().IntVar(&page, "page", 1, "Page of the agent records (1-based)")
		c.Flags().IntVar(&perPage, "per-page", 20, "Agent records per page (1-200)")
		cmdmeta.FlagEnum(c, "status", syncRecordResults...)
	}, fetch)

	doc := cmd.RunE
	cmd.RunE = func(c *cobra.Command, args []string) error {
		if aicmd.NewPrinter(f).Format() != printer.FormatTable {
			return doc(c, args)
		}

		data, err := fetch(leafkit.Service(f), args)
		if err != nil {
			return err
		}

		return printSyncRunText(f, data)
	}

	return cmd
}

// maxRecordsPerPage is the spec's perPage maximum for a run's records (the
// server answers a larger one with 200 records, live WP5-R7).
const maxRecordsPerPage = 200

// syncRunQuery builds the record filters of 'sync-run get'; only the flags
// the user set are sent, so the server's defaults hold otherwise.
func syncRunQuery(cmd *cobra.Command, q, status string, page, perPage int) (url.Values, error) {
	up, err := enumFilter("status", status, syncRecordResults)
	if err != nil {
		return nil, err
	}

	if page < 1 {
		return nil, clierr.Usage("--page must be 1 or more (pages are 1-based), got %d", page)
	}

	if perPage < 1 || perPage > maxRecordsPerPage {
		return nil, clierr.Usage("--per-page must be between 1 and %d, got %d", maxRecordsPerPage, perPage)
	}

	query := url.Values{}
	if q != "" {
		query.Set("q", q)
	}

	if up != "" {
		query.Set("status", up)
	}

	if cmd.Flags().Changed("page") {
		query.Set("page", strconv.Itoa(page))
	}

	if cmd.Flags().Changed("per-page") {
		query.Set("perPage", strconv.Itoa(perPage))
	}

	return query, nil
}
