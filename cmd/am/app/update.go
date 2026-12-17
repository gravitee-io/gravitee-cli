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

package app

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

type updateOptions struct {
	factory     *factory.Factory
	domainID    *string
	appID       string
	name        string
	description string
	enabled     string
	template    string
	file        string
	secretStdin bool
}

func newUpdateCmd(f *factory.Factory, domainID *string) *cobra.Command {
	opts := &updateOptions{factory: f, domainID: domainID}

	cmd := &cobra.Command{
		Use:   "update <appID>",
		Short: "Update an application",
		Example: `  gctl am app update my-app-id --domain my-domain --name "New Name"
  gctl am app update my-app-id --domain my-domain --enabled false
  gctl am app update my-app-id --domain my-domain -f patch.json
  echo '{"settings":{"oauth":{"grantTypes":["authorization_code","refresh_token"]}}}' | gctl am app update my-app-id --domain my-domain -f -
  printf '%s' "$SECRET" | gctl am app update my-app-id --domain my-domain --client-secret-stdin`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			opts.appID = args[0]

			return opts.run()
		},
	}

	cmd.Flags().StringVar(&opts.name, "name", "", "Application name")
	cmd.Flags().StringVar(&opts.description, "description", "", "Application description")
	cmd.Flags().StringVar(&opts.enabled, "enabled", "", "Enable or disable application (true/false)")
	cmd.Flags().StringVar(&opts.template, "template", "", "Mark application as a template (true/false)")
	cmd.Flags().StringVarP(&opts.file, "file", "f", "", "JSON patch body to send, '-' for stdin; other flags override its top-level fields")
	cmd.Flags().BoolVar(&opts.secretStdin, "client-secret-stdin", false,
		"Read a new OAuth2 client secret from stdin and send it as settings.oauth.clientSecret (cannot be combined with -f -)")
	cmdmeta.SecretOutputFields(cmd, "settings.oauth.clientSecret", "secrets[].secret")

	return cmd
}

func (o *updateOptions) run() error {
	f := o.factory

	if o.secretStdin && o.file == "-" {
		return clierr.Usage("--client-secret-stdin and -f - both read stdin")
	}

	secret, err := clientSecretArg("", o.secretStdin, f.IOStreams.In, f.IOStreams.Err)
	if err != nil {
		return err
	}

	body, err := cmdutil.ReadPatchFile(o.file, f.IOStreams.In)
	if err != nil {
		return err
	}

	if secret != "" {
		setClientSecret(body, secret)
	}

	if o.name != "" {
		body["name"] = o.name
	}

	if o.description != "" {
		body["description"] = o.description
	}

	if o.enabled != "" {
		switch o.enabled {
		case "true":
			body["enabled"] = true
		case "false":
			body["enabled"] = false
		default:
			return fmt.Errorf("--enabled must be 'true' or 'false', got %q", o.enabled)
		}
	}

	if o.template != "" {
		switch o.template {
		case "true":
			body["template"] = true
		case "false":
			body["template"] = false
		default:
			return fmt.Errorf("--template must be 'true' or 'false', got %q", o.template)
		}
	}

	if len(body) == 0 {
		return fmt.Errorf("at least one flag (--name, --description, --enabled, --template, --client-secret-stdin, --file) is required")
	}

	raw, _ := json.Marshal(body)

	patched, err := f.AM().PatchApplication(*o.domainID, o.appID, json.RawMessage(raw))
	if err != nil {
		return err
	}

	data, found := maskApp(patched)
	defer noteMaskedSecret(f.IOStreams.Err, found, o.appID)

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if f.OutputFormat != printer.FormatTable {
		return p.PrintDetail(data)
	}

	return printAppDetail(p, data)
}

// setClientSecret puts secret at settings.oauth.clientSecret of a patch
// body, keeping what -f already set there.
func setClientSecret(body map[string]any, secret string) {
	settings, _ := body["settings"].(map[string]any)
	if settings == nil {
		settings = map[string]any{}
		body["settings"] = settings
	}

	oauth, _ := settings["oauth"].(map[string]any)
	if oauth == nil {
		oauth = map[string]any{}
		settings["oauth"] = oauth
	}

	oauth["clientSecret"] = secret
}
