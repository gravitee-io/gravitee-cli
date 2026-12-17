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
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/secretout"
)

type createOptions struct {
	factory      *factory.Factory
	domainID     *string
	name         string
	appType      string
	kind         string
	description  string
	redirectURIs string
	clientID     string
	clientSecret string
	secretStdin  bool
	secretFile   string
	idps         []string
}

func newCreateCmd(f *factory.Factory, domainID *string) *cobra.Command {
	opts := &createOptions{factory: f, domainID: domainID}

	cmd := &cobra.Command{
		Use:   "create --name <name> --type <type>",
		Short: "Create an application",
		Long: `Create an application. AM returns the client secret once: it is never printed (the
output masks it). It is written to --secret-file (a new file, mode 0600), or
without the flag to a new 0600 file under ~/.gctl/secrets whose path is printed
on stderr. To choose the secret yourself, pipe it to --client-secret-stdin
(--client-secret still works but warns: argv is visible in process listings).`,
		Example: `  gctl am app create --domain my-domain --name "My App" --type web --secret-file ./my-app.secret
  gctl am app create --domain my-domain --name "My App" --type browser --redirect-uris "http://localhost:4200/callback"
  printf '%s' "$SECRET" | gctl am app create --domain my-domain --name "Test" --type service --client-id test --client-secret-stdin
  gctl am app create --domain my-domain --name "Portal" --type web --redirect-uris https://portal.example.com/cb --idp default-idp-my-domain
  gctl am app create --domain my-domain --name "Agent" --type agent --kind AUTONOMOUS
  gctl am app create --domain my-domain --name "Agent" --type agent --kind USER_EMBEDDED --redirect-uris "http://127.0.0.1:33418/callback"`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			if err := cmdutil.ValidateEnum(opts.appType, "type", []string{"web", "native", "browser", "service", "resource_server", "agent"}); err != nil {
				return err
			}

			if err := opts.validateKind(); err != nil {
				return err
			}

			if err := secretout.CheckPath(opts.secretFile); err != nil {
				return err
			}

			secret, err := clientSecretArg(opts.clientSecret, opts.secretStdin, f.IOStreams.In, f.IOStreams.Err)
			if err != nil {
				return err
			}

			opts.clientSecret = secret

			return opts.run()
		},
	}

	cmd.Flags().StringVar(&opts.name, "name", "", "Application name (required)")
	cmd.Flags().StringVar(&opts.appType, "type", "", "Application type: web, native, browser, service, resource_server, agent (required)")
	cmd.Flags().StringVar(&opts.kind, "kind", "", "Agent kind (required for --type agent): AUTONOMOUS, USER_EMBEDDED, HOSTED_DELEGATED")
	cmd.Flags().StringVar(&opts.description, "description", "", "Application description")
	cmd.Flags().StringVar(&opts.redirectURIs, "redirect-uris", "", "Comma-separated redirect URIs")
	cmd.Flags().StringVar(&opts.clientID, "client-id", "", "OAuth2 client ID (generated when omitted; cannot be changed later)")
	cmd.Flags().StringVar(&opts.clientSecret, "client-secret", "", "OAuth2 client secret (generated when omitted; DEPRECATED: visible in process listings, prefer --client-secret-stdin)")
	cmd.Flags().BoolVar(&opts.secretStdin, "client-secret-stdin", false, "Read the OAuth2 client secret from stdin (one line)")
	secretout.AddFileFlag(cmd, &opts.secretFile, "the client secret AM returns")
	cmdmeta.SecretOutputFields(cmd, "settings.oauth.clientSecret", "secrets[].secret")
	cmd.Flags().StringArrayVar(&opts.idps, "idp", nil, "Identity provider ID to bind to the application (repeatable)")
	_ = cmd.MarkFlagRequired("name")
	_ = cmd.MarkFlagRequired("type")

	return cmd
}

func (o *createOptions) validateKind() error {
	if o.appType != "agent" {
		if o.kind != "" {
			return fmt.Errorf("--kind is only valid with --type agent")
		}
		return nil
	}

	if o.kind == "" {
		return fmt.Errorf("--kind is required for --type agent (one of AUTONOMOUS, USER_EMBEDDED, HOSTED_DELEGATED)")
	}

	if err := cmdutil.ValidateEnum(o.kind, "kind", []string{"AUTONOMOUS", "USER_EMBEDDED", "HOSTED_DELEGATED"}); err != nil {
		return err
	}

	if o.kind == "AUTONOMOUS" && o.redirectURIs != "" {
		return fmt.Errorf("AUTONOMOUS agents must not have redirect URIs")
	}

	if o.kind != "AUTONOMOUS" && o.redirectURIs == "" {
		return fmt.Errorf("%s agents require at least one redirect URI (--redirect-uris)", o.kind)
	}

	return nil
}

func (o *createOptions) run() error {
	f := o.factory

	body := map[string]any{
		"name": o.name,
		"type": o.appType,
	}

	if o.appType == "agent" {
		body["type"] = "AGENT"
		body["kind"] = o.kind
	}

	if o.description != "" {
		body["description"] = o.description
	}

	if o.clientID != "" {
		body["clientId"] = o.clientID
	}

	if o.clientSecret != "" {
		body["clientSecret"] = o.clientSecret
	}

	if o.redirectURIs != "" {
		uris := strings.Split(o.redirectURIs, ",")
		for i := range uris {
			uris[i] = strings.TrimSpace(uris[i])
		}

		body["redirectUris"] = uris
	}

	raw, _ := json.Marshal(body)

	created, err := f.AM().CreateApplication(*o.domainID, json.RawMessage(raw))
	if err != nil {
		return err
	}

	// The secret is saved before anything else can fail: AM shows it once.
	// A secret the caller chose is not written to an automatic file.
	data, found := maskApp(created)

	if _, derr := secretout.Deliver(f.IOStreams.Err, found, secretout.Delivery{
		Path: o.secretFile, What: "the client secret", ID: o.name, Once: o.clientSecret == "",
	}); derr != nil {
		return derr
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	bound, err := o.bindIdps(data)
	if err != nil {
		return err
	}
	data = bound

	if f.OutputFormat != printer.FormatTable {
		return p.PrintDetail(data)
	}

	if err := printAppDetail(p, data); err != nil {
		return err
	}

	return printClientID(p, data)
}

func (o *createOptions) bindIdps(created json.RawMessage) (json.RawMessage, error) {
	var app map[string]any
	if err := json.Unmarshal(created, &app); err != nil {
		return nil, fmt.Errorf("failed to parse application: %w", err)
	}

	appID, _ := app["id"].(string)

	if len(o.idps) == 0 {
		if o.logsUsersIn() {
			fmt.Fprintf(o.factory.IOStreams.Err, "Note: no identity provider is bound, so users cannot log in to this application.\nBind one with: gctl am app idp add %s <idpID> --domain %s\n", appID, *o.domainID)
		}

		return created, nil
	}

	bindings := make([]map[string]any, 0, len(o.idps))
	for i, idp := range o.idps {
		bindings = append(bindings, map[string]any{"identity": idp, "priority": i, "selectionRule": nil})
	}

	body, _ := json.Marshal(map[string]any{"identityProviders": bindings})

	patched, err := o.factory.AM().PatchApplication(*o.domainID, appID, json.RawMessage(body))
	if err != nil {
		return nil, fmt.Errorf("application %s was created, but binding the identity providers failed: %w", appID, err)
	}

	var updated map[string]any
	if err := json.Unmarshal(patched, &updated); err != nil {
		return nil, fmt.Errorf("failed to parse application: %w", err)
	}

	app["identityProviders"] = updated["identityProviders"]

	return json.Marshal(app)
}

func (o *createOptions) logsUsersIn() bool {
	switch o.appType {
	case "web", "browser", "native":
		return true
	case "agent":
		return o.kind != "AUTONOMOUS"
	default:
		return false
	}
}

// printInitialClientSecret surfaces the OAuth2 client secret that AM
// auto-generates for service apps on create. The secret is only present in
// the create response — subsequent reads omit it, so we make sure the user
// sees it the one time they can.
// printClientID prints the client id of a new application; the secret is
// never printed (see Deliver's note on stderr).
func printClientID(p *printer.Printer, data []byte) error {
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}

	settings, _ := m["settings"].(map[string]any)
	if settings == nil {
		return nil
	}
	oauth, _ := settings["oauth"].(map[string]any)
	if oauth == nil {
		return nil
	}

	if clientID, _ := oauth["clientId"].(string); clientID != "" {
		p.PrintMessage("")
		p.PrintMessage("Client ID:      %s", clientID)
	}

	return nil
}
