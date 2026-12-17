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
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/redact"
)

func newSchemaCmd(f *factory.Factory) *cobra.Command {
	var raw bool
	cmd := &cobra.Command{
		Use:   "schema <type> <pluginId>",
		Short: "Show configuration schema for a plugin",
		Long: "Show the configuration schema of a plugin. Types: " + sortedKeys(pluginTypes) + ". The table lists " +
			"the properties; -o json or yaml (or --raw) prints the schema document.",
		Example: "  gctl am plugin schema idp mongo-am-idp\n  gctl am plugin schema idp mongo-am-idp -o json",
		Args:    cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := cmdutil.RequireAMContext(f); err != nil {
				return err
			}
			ptype, pluginID := args[0], args[1]
			apiType, ok := pluginTypes[ptype]
			if !ok {
				return fmt.Errorf("unknown plugin type %q. Available: %s", ptype, sortedKeys(pluginTypes))
			}
			path := fmt.Sprintf("/management/platform/plugins/%s/%s/schema", apiType, pluginID)
			data, err := f.Client.Get(path)
			if err != nil {
				return err
			}
			if raw || f.OutputFormat == printer.FormatJSON || f.OutputFormat == printer.FormatYAML {
				return printSchemaDocument(f, data, raw)
			}
			var schema map[string]interface{}
			if err := json.Unmarshal(data, &schema); err != nil {
				fmt.Fprintln(f.IOStreams.Out, string(data))
				return nil
			}
			printSchema(f, schema, pluginID)
			return nil
		},
	}
	cmd.Flags().BoolVar(&raw, "raw", false, "Show raw JSON schema")
	return cmd
}

// printSchemaDocument prints the schema document under the schema rule
// (FB-25): secret-named properties keep their vocabulary, in gctl and
// gctl-ro alike. --raw writes the JSON as is; -o json|yaml (FB-29) goes
// through the printer.
func printSchemaDocument(f *factory.Factory, data []byte, raw bool) error {
	redacted, err := redact.Schema(data)
	if err != nil {
		return err
	}

	if raw {
		return printer.WriteSchema(f.IOStreams.Out, append(bytes.TrimRight(redacted, "\n"), '\n'))
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	return p.PrintSchema(redacted)
}

func printSchema(f *factory.Factory, schema map[string]interface{}, pluginID string) {
	fmt.Fprintf(f.IOStreams.Out, "Schema: %s\n\n", pluginID)
	props, _ := schema["properties"].(map[string]interface{})

	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, key := range keys {
		val := props[key]
		prop, _ := val.(map[string]interface{})
		title, _ := prop["title"].(string)
		propType, _ := prop["type"].(string)
		desc, _ := prop["description"].(string)
		if title == "" {
			title = key
		}
		line := fmt.Sprintf("  %-30s %-10s", key, propType)
		if desc != "" {
			line += "  " + desc
		} else if title != key {
			line += "  " + title
		}
		fmt.Fprintln(f.IOStreams.Out, line)
	}

	for _, key := range keys {
		val := props[key]
		prop, _ := val.(map[string]interface{})
		if enums, ok := prop["enum"].([]interface{}); ok {
			strs := make([]string, 0, len(enums))
			for _, e := range enums {
				strs = append(strs, fmt.Sprintf("%v", e))
			}
			fmt.Fprintf(f.IOStreams.Out, "  %s: {%s}\n", key, strings.Join(strs, ", "))
		}
	}
}
