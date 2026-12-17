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
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/agent/leafkit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

// --- models ---

var modelEntity = entity{
	kind: "catalog-model", label: "catalog model", path: "{AIM}/catalog/models", cli: "catalog model",
	get:    func(svc gamma.Service, id string) ([]byte, error) { return svc.GetCatalogModel(id) },
	create: func(svc gamma.Service, body any) ([]byte, error) { return svc.CreateCatalogModel(body) },
	prepare: func(svc gamma.Service, id string, p []byte) (*gamma.PreparedWrite, error) {
		return svc.PrepareCatalogModelUpdate(id, p)
	},
	remove: func(svc gamma.Service, id string) error { return svc.DeleteCatalogModel(id) },
	fields: func(m map[string]any) map[string]any {
		out := envelopeFields(m)
		for _, k := range []string{"queryName", "provider", "contextWindow"} {
			if v := leafkit.At(m, "definition."+k); v != nil {
				out[k] = v
			}
		}

		return out
	},
	updFlds: gamma.ModelRequestFields,
	delNotes: func(gamma.Service, map[string]any) []string {
		return []string{"the server refuses a model an LLM proxy uses (409 model.in_use)"}
	},
	key:      modelKey,
	updGuard: modelUpdateGuard,
	escalate: modelUpdateRisks,
	updLong: " The server checks the queryName on an update only as given (the create also refuses it in another " +
		"case, and the PUT leaves the slug as it was): gctl refuses a new queryName another model of the target " +
		"source holds, in any case (exit 6, nothing sent). Moving the model to another source (sourceId) is " +
		"dangerous: the model is then called through that provider's base URL and credential, and 4.14.3 lets an " +
		"LLM proxy that uses the model keep naming the old source; the plan asks for a confirmation token.",
}

// modelKey: the server keeps a model's slug unique (WP5-R13, modelKeyClash).
var modelKey = &createKey{
	field: "queryName", scope: "per slug: in its source, in any case, and among the sources without a slug",
	list: listModelsByQueryName, clash: modelKeyClash,
}

func listModelsByQueryName(svc gamma.Service, q string) (gamma.Page, error) {
	return svc.ListCatalogModels(gamma.ModelsCatalog, gamma.ListOpts{All: true}, url.Values{"q": {q}})
}

// modelKeyClash reports whether a model holding the requested queryName (in
// any case) blocks a model with that queryName on the request's source. The
// server keeps the model slug unique in the environment; the slug is the
// source's slug, a dot, and the queryName in lower case, or the bare
// queryName when the source has no slug (WP5-R13: an LLM provider source
// answers 409 model.query_name_taken / model.slug_taken, a source without a
// slug — mcp.server, manual, older LLM sources — a 500 duplicate key, PG-WP5-4).
// So a holder on the same source blocks, and a holder on another source
// blocks only when neither source has a slug.
func modelKeyClash(svc gamma.Service, req, holder map[string]any) (bool, error) {
	sourceID := leafkit.Str(req, "sourceId")
	if leafkit.Str(holder, "sourceId") == sourceID {
		return true, nil
	}

	if strings.Contains(leafkit.Str(holder, "slug"), ".") {
		return false, nil // the holder's slug starts with its source's slug
	}

	raw, err := svc.GetCatalogSource(sourceID)
	if err != nil {
		return false, err
	}

	return leafkit.Str(leafkit.Decode(raw), "definition.slug") == "", nil
}

// modelUpdateGuard keeps the create's queryName rule on an update that
// renames the queryName or moves the model (WP5-R13: the PUT refuses only an
// exact queryName of the same source, 409 model.query_name_taken, stores one
// in another case and keeps the old slug).
func modelUpdateGuard(svc gamma.Service, id string, before, merged map[string]any) error {
	q := leafkit.Str(merged, "definition.queryName")
	if q == "" || (q == leafkit.Str(before, "definition.queryName") && leafkit.Str(merged, "sourceId") == leafkit.Str(before, "sourceId")) {
		return nil
	}

	pg, err := listModelsByQueryName(svc, q)
	if err != nil {
		return err
	}

	for _, raw := range pg.Items {
		m := leafkit.Decode(raw)

		other := leafkit.Str(m, "id")
		if other == id {
			continue
		}

		hit, err := modelKey.blocks(svc, merged, m, q)
		if err != nil {
			return err
		}

		if hit {
			return clierr.Conflict("catalog model %s already uses the queryName %q where this model would hold it (the create refuses it in any case); nothing was sent",
				other, clierr.Sanitize(q)).
				WithDetails(map[string]any{"id": other, "queryName": leafkit.Str(m, "definition.queryName")}).
				WithHint("pick another queryName, or change that model with 'gctl ai catalog model update " + hintID(other, "<id from error.details>") + " -f <patch>'")
		}
	}

	if pg.Truncated {
		return clierr.Conflict("too many catalog models match the queryName %q to prove it is free; nothing was sent", clierr.Sanitize(q))
	}

	return nil
}

// modelUpdateRisks makes a model update dangerous when it moves the model to
// another source (07 T7, default taken by wp5 r2 s6): the model is then
// served through that provider's base URL and credential, and the server
// does not refuse the move while an LLM proxy uses the model (WP5-R13: the
// proxy keeps naming the old source).
func modelUpdateRisks(before, patch map[string]any) []string {
	to, ok := patch["sourceId"].(string)
	if !ok || to == leafkit.Str(before, "sourceId") {
		return nil
	}

	return []string{fmt.Sprintf("moves the model from source %s to %s: it is then called through that provider's base URL "+
		"and credential, and LLM proxies that use it keep naming the old source", clierr.Sanitize(leafkit.Str(before, "sourceId")), clierr.Sanitize(to))}
}

func newModelGroup(f *factory.Factory) *cobra.Command {
	return group("model", "Manage catalog models", "Browse catalog models", []string{"models"},
		newModelListCmd(f), newModelGetCmd(f), newModelCreateCmd(f), modelEntity.updateLeaf(f),
		modelEntity.deleteLeaf(f, "Delete a catalog model ('gctl ai catalog item delete' deletes it too). A model an LLM "+
			"proxy uses is refused by the server (409 model.in_use, exit 6, nothing deleted; serverMessage names the "+
			"proxies): take it out of their providers or delete them first. An id that is gone exits 5."),
	)
}

func newModelListCmd(f *factory.Factory) *cobra.Command {
	var all, providers bool

	var q string

	s := spec("list", "List catalog models", nil, cmdmeta.TierRead)
	s.Long = "List the catalog models; --all-providers lists every model of every provider (the registry view) and " +
		"--providers the provider names. --q matches the name and the queryName, ignoring case."
	s.Example = "gctl ai catalog model list --q gpt --all -o json\n" +
		"gctl ai catalog model list --providers -o json"

	return leafkit.List(f, s, leafkit.ListOpts{
		ColumnsFor: func() []aicmd.Column {
			if providers {
				return []aicmd.Column{leafkit.ValueCol("provider")}
			}

			if all {
				// _all items are flat (SB-CAT-1 keys).
				return []aicmd.Column{
					leafkit.Col("name", "name"), leafkit.Col("context-window", "contextWindow"),
					leafkit.Col("entity-id", "entityId"), leafkit.Col("id", "id"),
				}
			}

			return []aicmd.Column{
				leafkit.Col("name", "definition.name"), leafkit.Col("provider", "definition.provider"),
				leafkit.Col("query-name", "definition.queryName"), leafkit.Col("entity-id", "entityId"), leafkit.Col("id", "id"),
			}
		},
		Flags: func(cmd *cobra.Command) {
			cmd.Flags().BoolVar(&all, "all-providers", false, "List every model of every provider (catalog/models/_all)")
			cmd.Flags().BoolVar(&providers, "providers", false, "List the provider names only")
			cmd.Flags().StringVar(&q, "q", "", "Keep models whose name or queryName contains this text")
		},
		Check: func() error {
			if all && providers {
				return clierr.Usage("--all-providers and --providers cannot be combined")
			}

			return nil
		},
	}, func(svc gamma.Service, _ []string, opts gamma.ListOpts) (gamma.Page, error) {
		if providers {
			pg, err := svc.CatalogModelProviders()

			return leafkit.WrapStrings(pg), err
		}

		filter := url.Values{}
		if q != "" {
			filter.Set("q", q)
		}

		variant := gamma.ModelsCatalog
		if all {
			variant = gamma.ModelsAll
		}

		return svc.ListCatalogModels(variant, opts, filter)
	})
}

func newModelGetCmd(f *factory.Factory) *cobra.Command {
	s := spec("get", "Show a catalog model", []string{"id"}, cmdmeta.TierRead)
	s.Example = "gctl ai catalog model get <id> -o json"

	return leafkit.Get(f, s, "", func(svc gamma.Service, args []string) ([]byte, error) {
		return svc.GetCatalogModel(args[0])
	})
}

func newModelCreateCmd(f *factory.Factory) *cobra.Command {
	var source, defFile string

	s := spec("create", "Create a catalog model", nil, cmdmeta.TierWrite)
	s.Long = "Create a model from a ModelRequest document (-f: {sourceId, definition{name, queryName, provider, …}}) " +
		"or from --source plus --definition-file."
	s.Example = "gctl ai catalog model create --source <sourceId> --definition-file model.yaml --dry-run\n" +
		"gctl ai catalog model create -f model-request.yaml --confirm <token> -o json"

	return modelEntity.createLeaf(f, s, func(cmd *cobra.Command) {
		cmd.Flags().StringVar(&source, "source", "", "Catalog source id")
		cmd.Flags().StringVar(&defFile, "definition-file", "", "The model definition (JSON or YAML)")
	}, func() (json.RawMessage, error) {
		return sourceDefinitionBody(f, source, defFile)
	})
}

// sourceDefinitionBody builds {sourceId, definition} from the shortcut
// flags, or nil when neither is set.
func sourceDefinitionBody(f *factory.Factory, source, defFile string) (json.RawMessage, error) {
	if source == "" && defFile == "" {
		return nil, nil
	}

	if source == "" || defFile == "" {
		return nil, clierr.Usage("--source and --definition-file go together")
	}

	def, err := leafkit.ReadDoc(defFile, f.IOStreams.In, "--definition-file")
	if err != nil {
		return nil, err
	}

	return json.Marshal(map[string]any{"sourceId": source, "definition": def})
}

func newPriceListGroup(f *factory.Factory) *cobra.Command {
	s := spec("list", "List the model price lists", nil, cmdmeta.TierRead)
	s.Long = "List the price lists the environment ships for its models (one per provider family, with the price of " +
		"each model and the date the prices were taken). The list is not paged."
	s.Example = "gctl ai catalog price-list list -o json"

	return group("price-list", "Browse model price lists", "", []string{"price-lists"},
		leafkit.List(f, s, leafkit.ListOpts{
			Unpaged: true,
			Columns: []aicmd.Column{
				leafkit.Col("name", "name"), leafkit.CountCol("models", "models"), leafkit.Col("id", "id"),
			},
		}, func(svc gamma.Service, _ []string, _ gamma.ListOpts) (gamma.Page, error) {
			return svc.ListModelPriceLists()
		}),
	)
}

// --- skills ---

var skillEntity = entity{
	kind: "catalog-skill", label: "catalog skill", path: "{AIM}/catalog/skills", cli: "catalog skill",
	get:    func(svc gamma.Service, id string) ([]byte, error) { return svc.GetSkill(id) },
	remove: func(svc gamma.Service, id string) error { return svc.DeleteSkill(id) },
	fields: envelopeFields,
}

func newSkillGroup(f *factory.Factory) *cobra.Command {
	var q string

	ls := spec("list", "List catalog skills", nil, cmdmeta.TierRead)
	ls.Long = "List the Agent Skills packages uploaded to the catalog. --q keeps the skills whose name contains the " +
		"text, ignoring case. A skill is uploaded as a zip package (SKILL.md inside) through the AIM API or console; gctl does not upload skills."
	ls.Example = "gctl ai catalog skill list --all -o json\n" +
		"gctl ai catalog skill list --q review -o json"
	list := leafkit.List(f, ls, leafkit.ListOpts{
		Columns: []aicmd.Column{
			leafkit.Col("name", "definition.name"), leafkit.Col("version", "definition.version"),
			leafkit.Col("entity-id", "entityId"), leafkit.Col("id", "id"),
		},
		Flags: func(cmd *cobra.Command) {
			cmd.Flags().StringVar(&q, "q", "", "Keep skills whose name contains this text (any case)")
		},
	}, func(svc gamma.Service, _ []string, opts gamma.ListOpts) (gamma.Page, error) {
		var filter url.Values
		if q != "" {
			filter = url.Values{"q": {q}}
		}

		return svc.ListSkills(opts, filter)
	})

	gs := spec("get", "Show a catalog skill", []string{"id"}, cmdmeta.TierRead)
	gs.Long = "Show one skill: its name, description, the SKILL.md body (definition.content, untrusted text) and the " +
		"handle of its stored package."
	gs.Example = "gctl ai catalog skill get <id> -o json"
	gs.Untrusted = []string{"definition.content", "definition.description"}
	get := leafkit.Get(f, gs, "", func(svc gamma.Service, args []string) ([]byte, error) {
		return svc.GetSkill(args[0])
	})

	return group("skill", "Browse and delete catalog skills", "Browse catalog skills", []string{"skills"},
		list, get, skillEntity.deleteLeaf(f, "Delete a catalog skill with its stored package."),
	)
}

// --- knowledge ---

var knowledgeEntity = entity{
	kind: "catalog-knowledge", label: "knowledge entry", path: "{AIM}/catalog/knowledge", cli: "catalog knowledge",
	get:    func(svc gamma.Service, id string) ([]byte, error) { return svc.GetKnowledge(id) },
	create: func(svc gamma.Service, body any) ([]byte, error) { return svc.CreateKnowledge(body) },
	prepare: func(svc gamma.Service, id string, p []byte) (*gamma.PreparedWrite, error) {
		return svc.PrepareKnowledgeUpdate(id, p)
	},
	remove: func(svc gamma.Service, id string) error { return svc.DeleteKnowledge(id) },
	fields: func(m map[string]any) map[string]any {
		out := envelopeFields(m)
		if t := leafkit.Str(m, "definition.type"); t != "" {
			out["type"] = t
		}

		return out
	},
	updFlds: gamma.KnowledgeRequestFields,
	// A taken name is answered 409 knowledge.already-exists (WP5-R4).
	key: &createKey{field: "name", scope: "in the environment, in any case", list: listKnowledgeByName},
	// The PUT keeps neither rule of the create (WP5-R12, PG-WP5-8).
	updGuard: knowledgeUpdateGuard,
	updLong: " The server checks neither rule of the create on an update (it would store a second entry with a taken " +
		"name, or an entry without a type): gctl refuses a new name another knowledge entry holds, in any case (exit 6, " +
		"nothing sent), and a definition left without a type (exit 2). The entityId and slug stay when the name " +
		"changes; set entityId to change them.",
}

func listKnowledgeByName(svc gamma.Service, q string) (gamma.Page, error) {
	return svc.ListKnowledge(gamma.ListOpts{All: true}, url.Values{"q": {q}})
}

// knowledgeUpdateGuard keeps the create's rules on an update, which the
// 4.14.3 PUT skips (WP5-R12): the merged definition needs a type (create:
// 400 knowledge.definition.shape) and a new name must be free in the
// environment, in any case (create: 409 knowledge.already-exists; the PUT
// answers 200 and stores a duplicate name).
func knowledgeUpdateGuard(svc gamma.Service, id string, before, merged map[string]any) error {
	if leafkit.Str(merged, "definition.type") == "" {
		return clierr.Usage("the update leaves the knowledge definition without a type; nothing was sent").
			WithHint("keep definition.type (text, url, ...) in the patch; the server refuses a create without one")
	}

	name := leafkit.Str(merged, "definition.name")
	if name == "" || strings.EqualFold(name, leafkit.Str(before, "definition.name")) {
		return nil
	}

	pg, err := listKnowledgeByName(svc, name)
	if err != nil {
		return err
	}

	for _, raw := range pg.Items {
		m := leafkit.Decode(raw)
		if other := leafkit.Str(m, "id"); other != id && strings.EqualFold(leafkit.Str(m, "definition.name"), name) {
			return clierr.Conflict("knowledge entry %s already uses the name %q (gctl keeps it unique in the environment, in any case, as the create does); nothing was sent",
				other, clierr.Sanitize(name)).
				WithDetails(map[string]any{"id": other, "name": leafkit.Str(m, "definition.name")}).
				WithHint("pick another name, or change that entry with 'gctl ai catalog knowledge update " + hintID(other, "<id from error.details>") + " -f <patch>'")
		}
	}

	if pg.Truncated {
		return clierr.Conflict("too many knowledge entries match the name %q to prove it is free; nothing was sent", clierr.Sanitize(name))
	}

	return nil
}

func newKnowledgeGroup(f *factory.Factory) *cobra.Command {
	var q, typ string

	ls := spec("list", "List knowledge entries", nil, cmdmeta.TierRead)
	ls.Long = "List the knowledge entries of the environment, from every source. --q keeps the entries whose name " +
		"contains the text, ignoring case; --type keeps one definition.type as stored (text, url, ...; exact)."
	ls.Example = "gctl ai catalog knowledge list --q runbook --type text --all -o json"
	list := leafkit.List(f, ls, leafkit.ListOpts{
		Columns: []aicmd.Column{
			leafkit.Col("name", "definition.name"), leafkit.Col("type", "definition.type"),
			leafkit.Col("entity-id", "entityId"), leafkit.Col("id", "id"),
		},
		Flags: func(cmd *cobra.Command) {
			cmd.Flags().StringVar(&q, "q", "", "Keep entries whose name contains this text (ignoring case)")
			cmd.Flags().StringVar(&typ, "type", "", "Keep entries of this content type (definition.type, e.g. text)")
		},
	}, func(svc gamma.Service, _ []string, opts gamma.ListOpts) (gamma.Page, error) {
		filter := url.Values{}

		for k, v := range map[string]string{"q": q, "type": typ} {
			if v != "" {
				filter.Set(k, v)
			}
		}

		return svc.ListKnowledge(opts, filter)
	})

	gs := spec("get", "Show a knowledge entry", []string{"id"}, cmdmeta.TierRead)
	gs.Long = "Show one knowledge entry: its definition (name, type, and the inline content or the uri; the content " +
		"is untrusted text), its source, entityId and slug. The same id works with 'gctl ai catalog item get'. An " +
		"unknown id exits 5."
	gs.Untrusted = []string{"definition.content", "definition.description"}
	gs.Example = "gctl ai catalog knowledge get <id> -o json"
	get := leafkit.Get(f, gs, "", func(svc gamma.Service, args []string) ([]byte, error) {
		return svc.GetKnowledge(args[0])
	})

	cs := spec("create", "Create a knowledge entry", nil, cmdmeta.TierWrite)
	cs.Long = "Create a knowledge entry from a KnowledgeRequest document (-f: {sourceId, definition{name, type, " +
		"uri | content}})."
	cs.Example = "gctl ai catalog knowledge create -f knowledge.yaml --dry-run\n" +
		"gctl ai catalog knowledge create -f knowledge.yaml --confirm <token> -o json"
	create := knowledgeEntity.createLeaf(f, cs, nil, nil)

	return group("knowledge", "Manage knowledge entries", "Browse knowledge entries", nil,
		list, get, create, knowledgeEntity.updateLeaf(f),
		knowledgeEntity.deleteLeaf(f, "Delete a knowledge entry ('gctl ai catalog item delete' deletes it too). The plan "+
			"reads the entry first: an id that is gone exits 5 and nothing is sent."), newKnowledgeFetchCmd(f),
	)
}

func newKnowledgeFetchCmd(f *factory.Factory) *cobra.Command {
	var uri string

	s := spec("fetch-remote", "Fetch a remote document through the control plane", nil, cmdmeta.TierWrite)
	s.Untrusted = []string{"content", "description", "name"}
	s.Long = "The control plane fetches the URI and answers its name, type, size and content, to prefill a " +
		"knowledge entry. Nothing is stored, but the server makes an outbound call (07 T8). The server fetches public " +
		"hosts only: localhost, loopback, private and link-local addresses are refused (400 remote.uri.disallowed-host, " +
		"exit 7), and a URI that answers 404 is 400 remote.content.not-found (exit 7)."
	s.Example = "gctl ai catalog knowledge fetch-remote --uri https://docs.example.com/runbook.md --dry-run -o json"

	return outbound(f, s, func(cmd *cobra.Command) {
		cmd.Flags().StringVar(&uri, "uri", "", "Document URI (http or https)")
	}, "the control plane makes an outbound call to the URI host; nothing is stored", func(svc gamma.Service, _ []string) (leafkit.Step, error) {
		u, err := url.Parse(uri)
		if uri == "" || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return leafkit.Step{}, clierr.Usage("--uri must be an http or https URL")
		}

		if u.User != nil {
			return leafkit.Step{}, clierr.Usage("--uri must not carry credentials")
		}

		body := map[string]string{"uri": uri}

		return leafkit.Step{
			Item: leafkit.WithBody(leafkit.Item("fetch", http.MethodPost, "{AIM}/catalog/knowledge/_fetchRemote", "knowledge-document", "", u.Host), body),
			Run: func() ([]byte, error) {
				out, err := svc.FetchRemoteKnowledge(body)

				return out, fetchRemoteError(err)
			},
		}, nil
	})
}

// fetchRemoteError adds a hint to the server's refusals of a remote fetch
// (WP5-R12); both are deterministic (retrying sends the same call again).
func fetchRemoteError(err error) error {
	if err == nil {
		return nil
	}

	ce := clierr.Classify(err)

	switch ce.TechnicalCode {
	case "remote.uri.disallowed-host":
		return ce.WithRetryable(false).WithHint("the control plane fetches public http(s) hosts only (not localhost, " +
			"loopback, private or link-local addresses): put the document on a public host, or create the entry " +
			"with its content inline ('gctl ai catalog knowledge create')")
	case "remote.content.not-found":
		return ce.WithRetryable(false).WithHint("the URI answered not found: check its path")
	}

	return err
}
