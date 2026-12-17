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

package api

import (
	"encoding/json"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

func newImportCmd(f *factory.Factory) *cobra.Command {
	var (
		file   string
		dryRun bool
	)

	cmd := &cobra.Command{
		Use:   "import [-f <file>]",
		Short: "Import an API definition from a JSON file or stdin",
		Long: "Import an API from an exported definition (the management v2 export envelope of\n" +
			"'gctl apim api export') read from a file or stdin.\n\n" +
			"--dry-run reads the file, asks the server whether its context paths are free\n" +
			"(nothing is stored) and prints what would be imported; it exits 6 when a path is\n" +
			"taken, like the import would. An unknown plugin in the definition is exit 7.\n\n" + declarativeHelp,
		Example: `  gctl apim api import -f weather-api.json
  gctl apim api import -f weather-api.json --dry-run -o json
  envsubst < weather-api.json | gctl apim api import`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			if dryRun {
				return runImportDryRun(f, file)
			}

			return runImport(f, file)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "Path to a JSON file (optional - reads from stdin if omitted)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Check the context paths and print what would be imported; send no write")
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	return cmd
}

func runImport(f *factory.Factory, file string) error {
	body, err := readJSONInput(f, file)
	if err != nil {
		return err
	}

	data, err := f.APIM().ImportAPI(body)
	if err != nil {
		return definitionError(err)
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if f.OutputFormat != printer.FormatTable {
		return p.PrintDetail(data)
	}

	return printAPICreateDetail(p, data)
}

// runImportDryRun checks an export envelope without importing it.
func runImportDryRun(f *factory.Factory, file string) error {
	body, err := readJSONInput(f, file)
	if err != nil {
		return err
	}

	var doc map[string]any
	if jerr := json.Unmarshal(body, &doc); jerr != nil || !isExportEnvelope(doc) {
		return usageErr("import takes the export envelope of 'gctl apim api export' ({\"api\": {...}, \"plans\": [...]})").
			WithHint("for an API object use 'gctl apim api create -f <file>'")
	}

	api, _ := doc["api"].(map[string]any)
	paths := listenerPaths(api)

	free, reason := true, ""
	if len(paths) > 0 {
		if free, reason, err = f.APIM().VerifyAPIPaths("", paths); err != nil {
			return err
		}
	}

	if !free {
		return pathTakenErr(strings.Join(paths, ", "), reason)
	}

	plans, _ := doc["plans"].([]any)

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	plan := map[string]any{
		"dryRun": true, "action": "import", "method": "POST", "path": apiCollectionPath(f) + "/_import/definition",
		"name": api["name"], "type": api["type"], "definitionVersion": api["definitionVersion"],
		"contextPaths": paths, "contextPathsFree": free, "plans": len(plans),
	}

	if f.OutputFormat == printer.FormatTable {
		p.PrintMessage("Would import %v API %q (%d plan(s)) at %s; context paths free: %v.",
			api["type"], api["name"], len(plans), strings.Join(paths, ", "), free)

		return nil
	}

	return p.PrintDetail(plan)
}
