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

	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/secretout"
)

func newSecretCmd(f *factory.Factory, domainID *string) *cobra.Command {
	var appID string

	cmd := &cobra.Command{
		Use:   "secret",
		Short: "Manage application secrets",
	}

	cmd.PersistentFlags().StringVar(&appID, "app-id", "", "Application ID (required)")
	_ = cmd.MarkPersistentFlagRequired("app-id")

	cmd.AddCommand(newSecretListCmd(f, domainID, &appID))
	cmd.AddCommand(newSecretCreateCmd(f, domainID, &appID))
	cmd.AddCommand(newSecretDeleteCmd(f, domainID, &appID))
	cmd.AddCommand(newSecretRenewCmd(f, domainID, &appID))

	return cmd
}

// oneTimeSecretHelp is the Long text of the leaves that return a new secret.
const oneTimeSecretHelp = `AM returns the new secret value once: it is never printed (the output masks
it). It is written to --secret-file (a new file, mode 0600), or without the flag
to a new 0600 file under ~/.gctl/secrets whose path is printed on stderr.`

func newSecretRenewCmd(f *factory.Factory, domainID, appID *string) *cobra.Command {
	var secretFile string

	cmd := &cobra.Command{
		Use:   "renew <secretID>",
		Short: "Renew an application secret (rotate it; the new value goes to a file)",
		Long:  "Renew (rotate) an application secret. " + oneTimeSecretHelp,
		Example: `  gctl am app secret renew my-secret-id --domain my-domain --app-id my-app --secret-file ./my-app.secret
  gctl am app secret renew my-secret-id --domain my-domain --app-id my-app -o json`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			if err := secretout.CheckPath(secretFile); err != nil {
				return err
			}

			raw, err := f.AM().RenewAppSecret(*domainID, *appID, args[0])
			if err != nil {
				return err
			}

			data, err := deliverNewSecret(f, raw, secretFile, args[0])
			if err != nil {
				return err
			}

			p, err := cmdutil.NewPrinter(f)
			if err != nil {
				return err
			}

			if f.OutputFormat != printer.FormatTable {
				return p.PrintDetail(data)
			}

			p.PrintMessage("Secret renewed (ID: %s).", args[0])

			return nil
		},
	}

	secretout.AddFileFlag(cmd, &secretFile, "the new secret value")
	cmdmeta.SecretOutputFields(cmd, "secret", "clientSecret")

	return cmd
}

// deliverNewSecret masks a response that carries a new secret and writes the
// value to --secret-file or an automatic 0600 file. A response without a
// secret value is an error: the server shows it only once.
func deliverNewSecret(f *factory.Factory, raw []byte, secretFile, id string) (json.RawMessage, error) {
	data, found := maskApp(raw)
	if len(found) == 0 {
		return nil, fmt.Errorf("the response did not include a secret value (id: %s)", id)
	}

	if _, err := secretout.Deliver(f.IOStreams.Err, found, secretout.Delivery{
		Path: secretFile, What: "the new client secret", ID: id, Once: true,
	}); err != nil {
		return nil, err
	}

	return data, nil
}

func newSecretListCmd(f *factory.Factory, domainID, appID *string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List application secrets",
		Example: `  gctl am app secret list --domain my-domain --app-id my-app
  gctl am app secret list --domain my-domain --app-id my-app -o json`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			raw, err := f.AM().ListAppSecrets(*domainID, *appID)
			if err != nil {
				return err
			}

			data, found := maskApp(raw)
			defer noteMaskedSecret(f.IOStreams.Err, found, *appID)

			p, err := cmdutil.NewPrinter(f)
			if err != nil {
				return err
			}

			return p.PrintDetail(data)
		},
	}

	cmdmeta.SecretOutputFields(cmd, "[].secret", "data[].secret")

	return cmd
}

func newSecretCreateCmd(f *factory.Factory, domainID, appID *string) *cobra.Command {
	var name, secretFile string

	cmd := &cobra.Command{
		Use:     "create",
		Short:   "Create an application secret",
		Long:    "Create an application secret. " + oneTimeSecretHelp,
		Example: `  gctl am app secret create --domain my-domain --app-id my-app --name "my secret" --secret-file ./my-app.secret`,
		Args:    cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			if err := secretout.CheckPath(secretFile); err != nil {
				return err
			}

			body, _ := json.Marshal(map[string]any{"name": name})

			raw, err := f.AM().CreateAppSecret(*domainID, *appID, json.RawMessage(body))
			if err != nil {
				return err
			}

			data, found := maskApp(raw)

			if _, derr := secretout.Deliver(f.IOStreams.Err, found, secretout.Delivery{
				Path: secretFile, What: "the new client secret", ID: name, Once: true,
			}); derr != nil {
				return derr
			}

			p, err := cmdutil.NewPrinter(f)
			if err != nil {
				return err
			}

			if f.OutputFormat != printer.FormatTable {
				return p.PrintDetail(data)
			}

			p.PrintMessage("Secret created successfully.")

			return nil
		},
	}

	cmd.Flags().StringVar(&name, "name", "", "Secret name (required)")
	_ = cmd.MarkFlagRequired("name")
	secretout.AddFileFlag(cmd, &secretFile, "the new secret value")
	cmdmeta.SecretOutputFields(cmd, "secret", "clientSecret")

	return cmd
}

func newSecretDeleteCmd(f *factory.Factory, domainID, appID *string) *cobra.Command {
	return &cobra.Command{
		Use:     "delete <secretID>",
		Short:   "Delete an application secret",
		Example: `  gctl am app secret delete my-secret-id --domain my-domain --app-id my-app`,
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			if err := f.AM().DeleteAppSecret(*domainID, *appID, args[0]); err != nil {
				return err
			}

			p, err := cmdutil.NewPrinter(f)
			if err != nil {
				return err
			}

			p.PrintMessage("Secret '%s' deleted.", args[0])

			return nil
		},
	}
}
