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
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/redact"
)

const updateLong = `Update an API from a JSON document read from a file or stdin. It is a full
replace, not a patch. Two input shapes are accepted:

  - the API object: the output of 'gctl apim api get <apiId> -o json', edited
    (the management v2 UpdateApi body, sent with PUT {V2}/apis/{apiId});
  - the export envelope of 'gctl apim api export <apiId>' ({"api": {...},
    "plans": [...], ...}), sent with PUT {V2}/apis/{apiId}/_import/definition,
    which also replaces the plans, pages and metadata it carries.

The API object form runs at once. --dry-run reads the API, lists the top-level
fields that would change, asks the server whether the context paths are free
for this API (nothing is stored) and sends no write. A masked value (********,
as 'gctl apim api get' prints a credential) keeps the value stored at the same
place of this API: gctl reads the API and puts it back, matching list entries
by name (else by position when the lengths are equal). When the input holds a
masked value and changes anything that decides where the API sends requests
(an endpoint target or configuration, a resource configuration, any key
named like a URL, URI, endpoint, host or server, an upstream proxy, TLS
settings), nothing is restored and the update is refused (exit 2,
nothing sent): put the real values back, or make that change on its own. A
masked value with no stored counterpart, or a partly masked string whose clear
part was edited, is refused too. The export envelope form refuses masked
values.

The export envelope form is dangerous (it can remove plans or change their
security): gctl reads the API's export, prints a plan that lists the
changed API fields and the plans removed, added, changed or with another
security type, and the pages and metadata that change, then refuses (exit 2,
nothing sent) until confirmed with --confirm <token> from --dry-run, or --yes
on a terminal. 'gctl apim api promote' sends the same call to another
environment.

An unknown plugin in the document is exit 7 (invalid).

`

func newUpdateCmd(f *factory.Factory) *cobra.Command {
	var (
		file string
		opts aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "update <apiId> [-f <file>]",
		Short: "Update an API from a JSON file or stdin",
		Long:  updateLong + declarativeHelp + flowConditionHelp,
		Example: `  gctl apim api get /my/api -o json > api.json   # edit api.json
  gctl apim api update /my/api -f api.json --dry-run -o json
  gctl apim api update /my/api -f api.json
  gctl apim api export /my/api -f export.json && gctl apim api update /my/api -f export.json --dry-run -o json
  gctl apim api update /my/api -f export.json --confirm <token>
  envsubst < api-updated.json | gctl apim api update /my/api`,
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			apiID, err := resolveValidID(f, args[0])
			if err != nil {
				return err
			}

			body, doc, envelope, err := readUpdateDoc(f, file, apiID)
			if err != nil {
				return err
			}

			if err := apim.CheckSharedPolicyGroupRefs(f.APIM(), doc); err != nil {
				return err
			}

			if envelope {
				return runEnvelopeUpdate(f, c, apiID, body, doc, opts)
			}

			if opts.DryRun {
				return runUpdateDryRun(f, apiID, doc)
			}

			return runUpdate(f, apiID, body)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "Path to a JSON file (optional - reads from stdin if omitted)")
	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	return cmd
}

// readUpdateDoc reads the input and tells an export envelope from an API
// object. In the API object form, a masked value (the input is a get saved
// from gctl's redacted output) keeps the value stored at the same place of
// the API, read now; the envelope form still refuses masked values.
func readUpdateDoc(f *factory.Factory, file, apiID string) (json.RawMessage, map[string]any, bool, error) {
	body, err := cmdutil.ReadJSONInputKeepMask(file, f.IOStreams.In)
	if err != nil {
		return nil, nil, false, err
	}

	var doc map[string]any
	if json.Unmarshal(body, &doc) != nil {
		return nil, nil, false, usageErr("the input is not a JSON object")
	}

	envelope := isExportEnvelope(doc)

	if envelope || !redact.ContainsMask(string(body)) {
		if merr := cmdutil.RejectMasked(body); merr != nil {
			return nil, nil, false, merr
		}

		aiop.RegisterSecretsJSON(body)

		return body, doc, envelope, nil
	}

	if body, doc, err = restoreMasked(f, apiID, doc); err != nil {
		return nil, nil, false, err
	}

	return body, doc, false, nil
}

// restoreMasked fills the masked values of doc from the stored API.
func restoreMasked(f *factory.Factory, apiID string, doc map[string]any) (json.RawMessage, map[string]any, error) {
	curRaw, err := f.APIM().GetAPI(apiID)
	if err != nil {
		return nil, nil, err
	}

	var current map[string]any
	if jerr := json.Unmarshal(curRaw, &current); jerr != nil {
		return nil, nil, fmt.Errorf("failed to parse the API: %w", jerr)
	}

	restored, err := keepMasked(doc, current)
	if err != nil {
		return nil, nil, err
	}

	body, err := json.Marshal(doc)
	if err != nil {
		return nil, nil, err
	}

	aiop.RegisterSecretsJSON(body)

	_, _ = fmt.Fprintf(f.IOStreams.Err, "Note: kept the stored value of %d masked field(s): %s\n", len(restored),
		clierr.Sanitize(strings.Join(first(restored, 8), ", ")))

	return body, doc, nil
}

func runUpdate(f *factory.Factory, apiID string, body json.RawMessage) error {
	data, err := f.APIM().UpdateAPI(apiID, body)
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

	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return fmt.Errorf("failed to parse response: %w", err)
	}

	for _, field := range []struct{ label, key string }{
		{"Name", "name"},
		{"ID", "id"},
		{"Status", "state"},
		{"Definition", "definitionVersion"},
		{"Type", "type"},
		{"Updated", "updatedAt"},
	} {
		if v, ok := m[field.key]; ok && v != nil {
			p.PrintMessage("%-16s%v", field.label+":", v)
		}
	}

	return nil
}

func runUpdateDryRun(f *factory.Factory, apiID string, doc map[string]any) error {
	next, method, path := doc, "PUT", apiCollectionPath(f)+"/"+apiID

	curRaw, err := f.APIM().GetAPI(apiID)
	if err != nil {
		return err
	}

	var current map[string]any
	if jerr := json.Unmarshal(curRaw, &current); jerr != nil {
		return fmt.Errorf("failed to parse the API: %w", jerr)
	}

	paths := listenerPaths(next)

	free, reason := true, ""
	if len(paths) > 0 {
		if free, reason, err = f.APIM().VerifyAPIPaths(apiID, paths); err != nil {
			return err
		}
	}

	if !free {
		return pathTakenErr(strings.Join(paths, ", "), reason)
	}

	changed := changedFields(current, next)

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	shape := "api"

	if f.OutputFormat == printer.FormatTable {
		p.PrintMessage("Would %s %s (input: %s).", method, path, shape)
		p.PrintMessage("Changed fields: %s", orNone(changed))
		p.PrintMessage("Context paths free: %v", free)

		return nil
	}

	return p.PrintDetail(map[string]any{
		"dryRun": true, "action": "update", "method": method, "path": path, "input": shape,
		"changedFields": changed, "contextPaths": paths, "contextPathsFree": free,
	})
}

func orNone(items []string) string {
	if len(items) == 0 {
		return "none"
	}

	return strings.Join(items, ", ")
}
