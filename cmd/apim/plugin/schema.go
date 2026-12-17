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

package plugin

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/redact"
)

// schemaTypes are the plugin types that have a configuration schema, in the
// order an untyped lookup tries them.
var schemaTypes = []string{"policies", "endpoints", "entrypoints", "resources"}

func newSchemaCmd(f *factory.Factory) *cobra.Command {
	var pluginType string

	cmd := &cobra.Command{
		Use:   "schema <pluginId>",
		Short: "Show the configuration schema of a plugin",
		Long: `Show the JSON schema of a plugin's configuration: a policy (for a flow step or
a plan's security: jwt, oauth2, api-key, mtls), an endpoint, an entrypoint or a
resource. In table output each property is a row (name, type, default,
required); -o json prints the schema itself.

Without --type, gctl looks the id up as a policy, then as an endpoint, an
entrypoint and a resource, and asks for --type when the id exists as several
kinds (http-proxy is both an endpoint and an entrypoint). A plugin without
configuration (key-less) prints an empty schema.`,
		Example: `  gctl apim plugin schema jwt
  gctl apim plugin schema rate-limit -o json
  gctl apim plugin schema http-proxy --type endpoints -o json`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			if pluginType != "" {
				if err := cmdutil.ValidateEnum(pluginType, "type", schemaTypes); err != nil {
					return err
				}
			}

			if err := client.ValidateID(args[0]); err != nil {
				return clierr.Usage("invalid plugin id: %s", err.Error())
			}

			return runSchema(f, args[0], pluginType)
		},
	}

	cmd.Flags().StringVarP(&pluginType, "type", "t", "", "Plugin type: policies, endpoints, entrypoints, resources")
	cmdmeta.FlagEnum(cmd, "type", schemaTypes...)
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	return cmd
}

func runSchema(f *factory.Factory, id, pluginType string) error {
	schema, found, err := lookupSchema(f, id, pluginType)
	if err != nil {
		return err
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if schema == nil {
		schema = json.RawMessage(`{}`)
	}

	if f.OutputFormat != printer.FormatTable {
		// The schema rule, not the generic one (FB-25): gctl-ro keeps the
		// type, title and format of secret-named properties too.
		return p.PrintSchema(schema)
	}

	doc, err := printer.SchemaDocument(schema)
	if err != nil {
		return err
	}

	if schema, err = json.Marshal(doc); err != nil {
		return fmt.Errorf("failed to encode the schema: %w", err)
	}

	rows, err := schemaRows(schema)
	if err != nil {
		return err
	}

	if len(rows) == 0 {
		p.PrintMessage("Plugin %q (%s) has no configuration properties.", id, found)

		return nil
	}

	return p.PrintList(rows, cmdutil.SafeColumns([]printer.Column{
		{Name: "Property", Value: func(i any) string { return cmdutil.StringField(i, "name") }},
		{Name: "Type", Value: func(i any) string { return cmdutil.StringField(i, "type") }},
		{Name: "Default", Value: func(i any) string { return cmdutil.StringField(i, "default") }},
		{Name: "Required", Value: func(i any) string { return cmdutil.StringField(i, "required") }},
		{Name: "Title", Value: func(i any) string { return capText(cmdutil.StringField(i, "title")) }},
	}))
}

// lookupSchema reads the schema with the given type, or tries every type.
func lookupSchema(f *factory.Factory, id, pluginType string) (json.RawMessage, string, error) {
	if pluginType != "" {
		data, err := f.APIM().GetPluginSchema(pluginType, id)
		if err != nil {
			return nil, "", notFoundAs(err, id, pluginType)
		}

		return data, pluginType, nil
	}

	var (
		hits  []string
		first json.RawMessage
	)

	for _, t := range schemaTypes {
		data, err := f.APIM().GetPluginSchema(t, id)
		if err != nil {
			if clierr.Classify(err).Code == clierr.CodeNotFound {
				continue
			}

			return nil, "", err
		}

		if len(hits) == 0 {
			first = data
		}

		hits = append(hits, t)

		// A policy id is unique: the common case needs one request.
		if t == "policies" {
			break
		}
	}

	switch len(hits) {
	case 0:
		return nil, "", clierr.NotFound("no plugin %q", clierr.Sanitize(id)).
			WithHint("list the plugins with 'gctl apim plugin list'")
	case 1:
		return first, hits[0], nil
	default:
		return nil, "", clierr.Usage("plugin %q exists as %s", clierr.Sanitize(id), strings.Join(hits, " and ")).
			WithHint("pass --type " + strings.Join(hits, " or --type "))
	}
}

func notFoundAs(err error, id, pluginType string) error {
	if clierr.Classify(err).Code == clierr.CodeNotFound {
		label := typeLabels[pluginType]
		if label == "" {
			label = "resource"
		}

		return clierr.NotFound("no %s plugin %q", label, clierr.Sanitize(id)).
			WithHint(fmt.Sprintf("list them with 'gctl apim plugin list --type %s'", pluginType))
	}

	return err
}

// schemaRows flattens the top-level properties of a JSON schema.
func schemaRows(schema json.RawMessage) ([]any, error) {
	var s struct {
		Properties map[string]map[string]any `json:"properties"`
		Required   []string                  `json:"required"`
	}

	if err := json.Unmarshal(schema, &s); err != nil {
		return nil, fmt.Errorf("failed to parse the schema: %w", err)
	}

	required := map[string]bool{}
	for _, r := range s.Required {
		required[r] = true
	}

	names := make([]string, 0, len(s.Properties))
	for n := range s.Properties {
		names = append(names, n)
	}

	sort.Strings(names)

	rows := make([]any, 0, len(names))

	for _, n := range names {
		prop := s.Properties[n]
		row := map[string]any{"name": n, "type": fmt.Sprint(orEmpty(prop["type"])), "required": fmt.Sprint(required[n])}

		if d, ok := prop["default"]; ok {
			b, _ := json.Marshal(d)
			row["default"] = string(b)

			// The row puts the value under "default", so no redactor can
			// link it to the property name: a secret-named property's
			// default is masked here, as -o json masks it (wp1
			// gamma.RedactSchema rule for value keywords).
			if redact.IsSecretKey(n) {
				row["default"] = redact.Mask
			}
		}

		if t, ok := prop["title"].(string); ok {
			row["title"] = t
		}

		rows = append(rows, row)
	}

	return rows, nil
}

func orEmpty(v any) any {
	if v == nil {
		return ""
	}

	return v
}

// descriptionWidth caps the free-text columns of the plugin tables.
const descriptionWidth = 60

// capText cuts s to descriptionWidth runes with an ellipsis.
func capText(s string) string {
	s = strings.Join(strings.Fields(s), " ")

	r := []rune(s)
	if len(r) <= descriptionWidth {
		return s
	}

	return string(r[:descriptionWidth-1]) + "…"
}
