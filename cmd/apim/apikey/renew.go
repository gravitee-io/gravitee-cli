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

package apikey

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

type renewOptions struct {
	factory      *factory.Factory
	apiID        string
	subscription string
	secretFile   string
}

func newRenewCmd(f *factory.Factory) *cobra.Command {
	opts := &renewOptions{factory: f}

	cmd := &cobra.Command{
		Use:   "renew --api <apiId> --subscription <subId>",
		Short: "Generate a new API key for a subscription",
		Long: `Generate a new API key for a subscription. The new key is never printed: it is
written to --secret-file (a new file, mode 0600), or without the flag to a new
0600 file under ~/.gctl/secrets whose path is printed on stderr. The output
shows the key masked.`,
		Example: `  gctl apim api-key renew --api 8a7b3c4d --subscription aaaa1111 --secret-file ./key.txt
  gctl apim api-key renew --api 8a7b3c4d --subscription aaaa1111 -o json`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			return opts.run()
		},
	}

	cmdutil.AddAPIFlag(cmd, &opts.apiID)
	cmd.Flags().StringVar(&opts.subscription, "subscription", "", "Subscription ID (required)")
	secretout.AddFileFlag(cmd, &opts.secretFile, "the new API key")

	_ = cmd.MarkFlagRequired("subscription")
	cmdmeta.SecretOutputFields(cmd, keyField)

	return cmd
}

func (o *renewOptions) run() error {
	f := o.factory

	if err := secretout.CheckPath(o.secretFile); err != nil {
		return err
	}

	raw, err := f.APIM().RenewAPIKey(o.apiID, o.subscription)
	if err != nil {
		return err
	}

	data, found := maskKey(raw)

	if _, derr := secretout.Deliver(f.IOStreams.Err, found, secretout.Delivery{
		Path: o.secretFile, What: "the new API key", ID: o.subscription, Once: true,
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

	return printKeyDetail(p, data)
}

func printKeyDetail(p *printer.Printer, data []byte) error {
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return fmt.Errorf("failed to parse response: %w", err)
	}

	for _, field := range []struct{ label, key string }{
		{"ID", "id"},
		{"Key", "key"},
		{"Subscription", "subscription"},
		{"API", "api"},
		{"Revoked", "revoked"},
		{"Expired", "expired"},
		{"Created", "createdAt"},
	} {
		if v, ok := m[field.key]; ok && v != nil {
			p.PrintMessage("%-16s%v", field.label+":", v)
		}
	}

	return nil
}
