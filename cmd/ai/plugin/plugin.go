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

// Package plugin holds `gctl ai plugin` (wp1-discovery): the policy,
// resource and agent-provider plugin catalogue of the organization, and the
// AIM proxy resource catalogue, with their JSON schemas and documentation.
package plugin

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aileaf"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/printer"
)

// NewPluginCmd builds `gctl ai plugin`.
func NewPluginCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("plugin", "Browse gateway and Gamma plugins and their schemas", "plugins")

	var listKind, getKind, schemaKind, docsKind string

	list := aileaf.ListLeaf(f, aileaf.Help{
		Use: "list", Short: "List plugins",
		Long: "List the plugins of one kind: policy, resource and agent-provider read the organization catalogue " +
			"(GET /gamma/organizations/{org}/plugins/<kind>), proxy-resource reads the AIM resource catalogue " +
			"(GET {AIM}/resources/plugins). The server returns every plugin at once.",
		Example: "  gctl ai plugin list\n  gctl ai plugin list --kind resource -o json",
	}, aicmd.NoArgs, false, []aicmd.Column{
		aileaf.Col("ID", "id"), aileaf.Col("NAME", "name"), aileaf.Col("CATEGORY", "category"),
		aileaf.Col("VERSION", "version"), aileaf.Col("DEPLOYED", "deployed"),
	}, func(svc gamma.Service, _ []string, _ gamma.ListOpts) (gamma.Page, error) {
		if err := checkKind(listKind, gamma.PluginKinds); err != nil {
			return gamma.Page{}, err
		}

		return svc.PluginList(listKind)
	})
	addKindFlag(list, &listKind, gamma.PluginKinds)
	// Plugin manifests are third-party text (04 R8).
	cmdmeta.UntrustedOutputFields(list, "name", "description")

	get := newGetCmd(f, &getKind)
	schema := newSchemaCmd(f, &schemaKind)

	cmd.AddCommand(list, get, schema, newDocsCmd(f, &docsKind))

	return cmd
}

func newGetCmd(f *factory.Factory, kind *string) *cobra.Command {
	var get *cobra.Command

	get = aileaf.ReadLeaf(f, aileaf.Help{
		Use: "get <id>", Short: "Show a plugin",
		Long: "Show one plugin of the organization catalogue (GET /gamma/organizations/{org}/plugins/<kind>/{id}). " +
			"proxy-resource has no single-plugin route: use list. Without --kind, an id that is not a policy is " +
			"looked up as a resource and an agent-provider; when exactly one kind has it, that one is shown with a " +
			"note naming the kind.",
		Example: "  gctl ai plugin get rate-limit -o json\n  gctl ai plugin get --kind resource cache",
	}, aicmd.ExactArgs("id"), func(svc gamma.Service, a []string) ([]byte, error) {
		if err := checkKind(*kind, []string{gamma.PluginKindPolicy, gamma.PluginKindResource, gamma.PluginKindAgentProvider}); err != nil {
			return nil, err
		}

		if err := aileaf.ValidateID("plugin id", a[0]); err != nil {
			return nil, err
		}

		if get.Flags().Changed("kind") {
			return svc.PluginGet(*kind, a[0])
		}

		return findAnyKind(f, a[0], pluginGetKinds, svc.PluginGet, emptyPlugin)
	})
	addKindFlag(get, kind, []string{gamma.PluginKindPolicy, gamma.PluginKindResource, gamma.PluginKindAgentProvider})
	cmdmeta.UntrustedOutputFields(get, "name", "description")

	return get
}

func newSchemaCmd(f *factory.Factory, kind *string) *cobra.Command {
	var schema *cobra.Command

	schema = aileaf.SchemaLeaf(f, aileaf.Help{
		Use: "schema <id>", Short: "Show the configuration schema of a plugin",
		Long: "Show the JSON schema of a plugin's configuration (GET …/plugins/<kind>/{id}/schema, or " +
			"{AIM}/resources/plugins/{id}/schema for proxy-resource). Use it to check a flow step before applying it. " +
			"A plugin without a schema (the server answers 204, e.g. key-less) prints {} and a note on stderr. " +
			"Secret-named properties keep their type, title and format; only their default, examples, const and enum " +
			"values are masked, in gctl and gctl-ro alike (a schema names fields, it holds no secret). Without --kind, " +
			"an id that is not a policy is looked up in the other kinds; when exactly one has it, its schema is shown " +
			"with a note naming the kind.",
		Example: "  gctl ai plugin schema rate-limit -o json\n  gctl ai plugin schema --kind proxy-resource <id>",
	}, aicmd.ExactArgs("id"), func(svc gamma.Service, a []string) ([]byte, error) {
		if err := checkKind(*kind, gamma.PluginKinds); err != nil {
			return nil, err
		}

		if err := aileaf.ValidateID("plugin id", a[0]); err != nil {
			return nil, err
		}

		var (
			data []byte
			err  error
		)

		if schema.Flags().Changed("kind") {
			data, err = svc.PluginSchema(*kind, a[0])
		} else {
			data, err = findAnyKind(f, a[0], pluginGetKinds, svc.PluginSchema, emptySchema, gamma.PluginKindProxyResource)
		}

		if err == nil && len(bytes.TrimSpace(data)) == 0 {
			aicmd.NewPrinter(f).Hint("plugin %s has no configuration schema (the server answered with no content); printing {}", clierr.Sanitize(a[0]))

			return []byte("{}"), nil
		}

		return data, err
	})
	addKindFlag(schema, kind, gamma.PluginKinds)
	cmdmeta.UntrustedOutputFields(schema, "title", "description", "properties", "definitions")

	return schema
}

// kindHelp is the --kind usage of a leaf: it names only the kinds the leaf
// has a route for (an agent reading the usage must not pick a kind the
// leaf refuses).
func kindHelp(kinds []string) string {
	help := "Plugin kind: " + strings.Join(kinds[:len(kinds)-1], ", ") + " or " + kinds[len(kinds)-1]
	if slices.Contains(kinds, gamma.PluginKindProxyResource) {
		help += " (proxy-resource: the AIM resources AI proxies use)"
	}

	return help
}

func addKindFlag(cmd *cobra.Command, v *string, kinds []string) {
	cmd.Flags().StringVar(v, "kind", gamma.PluginKindPolicy, kindHelp(kinds))
	cmdmeta.FlagEnum(cmd, "kind", kinds...)
}

func checkKind(kind string, allowed []string) error {
	for _, k := range allowed {
		if k == kind {
			return nil
		}
	}

	if kind == gamma.PluginKindProxyResource || kind == gamma.PluginKindAgentProvider {
		return clierr.Unsupported("this command has no route for --kind %s", kind).
			WithHint("allowed kinds here: " + strings.Join(allowed, ", "))
	}

	return clierr.Usage("invalid --kind %q", clierr.Sanitize(kind)).WithHint("allowed kinds: " + strings.Join(allowed, ", "))
}

// Docs is the JSON form of a documentation page.
type Docs struct {
	Kind          string `json:"kind"`
	ID            string `json:"id"`
	Documentation string `json:"documentation"`
}

func newDocsCmd(f *factory.Factory, kind *string) *cobra.Command {
	allowed := []string{gamma.PluginKindPolicy, gamma.PluginKindResource}

	cmd := &cobra.Command{
		Use:   "docs <id>",
		Short: "Show the documentation of a plugin",
		Long: "Show the documentation page of a policy or resource plugin (GET …/plugins/<kind>/{id}/documentation, " +
			"Markdown). Text output prints the page with control characters removed; -o json wraps it as " +
			"{kind, id, documentation}. A plugin without a page (the server answers 204) prints nothing in text, " +
			"an empty documentation in json, and a note on stderr.",
		Example: "  gctl ai plugin docs rate-limit\n  gctl ai plugin docs --kind resource cache -o json",
		Args:    aicmd.ExactArgs("id"),
		RunE: func(_ *cobra.Command, a []string) error {
			if err := checkKind(*kind, allowed); err != nil {
				return err
			}

			if err := aileaf.ValidateID("plugin id", a[0]); err != nil {
				return err
			}

			svc, err := aileaf.Service(f)
			if err != nil {
				return err
			}

			data, err := svc.PluginDocs(*kind, a[0])
			if err != nil {
				return err
			}

			p := aicmd.NewPrinter(f)
			empty := len(bytes.TrimSpace(data)) == 0

			if empty {
				p.Hint("plugin %s has no documentation page (the server answered with no content)", clierr.Sanitize(a[0]))
			}

			switch p.Format() {
			case printer.FormatJSON, printer.FormatYAML:
				return p.Value(Docs{Kind: *kind, ID: a[0], Documentation: string(data)})
			case printer.FormatID:
				return clierr.Usage("-o id is not supported by plugin docs").WithHint("use -o table, json or yaml")
			}

			if f.Quiet || empty {
				return nil
			}

			lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
			for i, l := range lines {
				lines[i] = aicmd.Cell(l)
			}

			_, err = f.IOStreams.Out.Write([]byte(strings.Join(lines, "\n") + "\n"))

			return err
		},
	}

	addKindFlag(cmd, kind, allowed)
	cmdmeta.UntrustedOutputFields(cmd, "documentation")
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// pluginGetKinds are the kinds with a single-plugin route, policy first.
var pluginGetKinds = []string{gamma.PluginKindPolicy, gamma.PluginKindResource, gamma.PluginKindAgentProvider}

// findAnyKind reads id as a policy and, when that is not found (404 or an
// empty answer), in the other kinds (FB-31). Exactly one other kind having
// it: its answer, with a note naming the kind. None or several: the policy
// answer (or a not-found error naming every kind tried). last kinds are
// tried only when no other kind has the id (the AIM proxy-resource
// catalogue repeats many organization resources).
func findAnyKind(f *factory.Factory, id string, kinds []string, read func(kind, id string) ([]byte, error),
	empty func([]byte) bool, last ...string,
) ([]byte, error) {
	data, err := read(kinds[0], id)
	if !missing(data, err, empty) {
		return data, err
	}

	found, hit := probeKinds(id, kinds[1:], read, empty)
	if len(found) == 0 && len(last) > 0 {
		found, hit = probeKinds(id, last, read, empty)
	}

	kinds = append(append([]string{}, kinds...), last...)

	switch len(found) {
	case 1:
		aicmd.NewPrinter(f).Hint("%s is not a policy: found as kind %s (add --kind %s)", clierr.Sanitize(id), found[0], found[0])

		return hit, nil
	case 0:
		if err == nil {
			return nil, clierr.NotFound("no plugin %q of kind %s", clierr.Sanitize(id), strings.Join(kinds, ", ")).
				WithHint("list the plugins of a kind with 'gctl ai plugin list --kind <kind>'")
		}

		return nil, clierr.Classify(err).WithHint("not found as any kind (" + strings.Join(kinds, ", ") + "): list them with 'gctl ai plugin list --kind <kind>'")
	default:
		return nil, clierr.Usage("%q exists as several kinds (%s)", clierr.Sanitize(id), strings.Join(found, ", ")).
			WithHint("pass --kind")
	}
}

// probeKinds returns the kinds that have id, and the last answer found.
func probeKinds(id string, kinds []string, read func(kind, id string) ([]byte, error), empty func([]byte) bool) ([]string, []byte) {
	var (
		found []string
		hit   []byte
	)

	for _, k := range kinds {
		d, e := read(k, id)
		if e == nil && !empty(d) {
			found = append(found, k)
			hit = d
		}
	}

	return found, hit
}

// missing reports a not-found read: a 404, or a 2xx whose body is empty by
// the kind's rule. Other errors are not "missing": they are returned.
func missing(data []byte, err error, empty func([]byte) bool) bool {
	if err != nil {
		return clierr.Classify(err).Code == clierr.CodeNotFound
	}

	return empty(data)
}

// emptyPlugin is a plugin answer without an id (the all-null answer seen
// for a plugin read under the wrong kind).
func emptyPlugin(data []byte) bool {
	var m map[string]any
	if json.Unmarshal(data, &m) != nil {
		return false
	}

	id, _ := m["id"].(string)

	return id == ""
}

// emptySchema is a schema answer with no properties and no type. An empty
// body (204: a plugin without configuration) is not empty here: the leaf
// prints {} for it.
func emptySchema(data []byte) bool {
	if len(bytes.TrimSpace(data)) == 0 {
		return false
	}

	var m map[string]any
	if json.Unmarshal(data, &m) != nil {
		return false
	}

	return m["properties"] == nil && m["type"] == nil && m["$ref"] == nil && m["oneOf"] == nil
}
