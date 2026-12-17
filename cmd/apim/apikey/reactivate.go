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
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/secretout"
)

type reactivateOptions struct {
	factory      *factory.Factory
	apiID        string
	subscription string
	secretFile   string
}

func newReactivateCmd(f *factory.Factory) *cobra.Command {
	opts := &reactivateOptions{factory: f}

	cmd := &cobra.Command{
		Use:     "reactivate <keyId> --api <apiId> --subscription <subId>",
		Short:   "Reactivate a previously revoked API key",
		Long:    "Reactivate a revoked API key. The key itself is masked in the output; --secret-file writes it to a new 0600 file.",
		Example: `  gctl apim api-key reactivate 1a2b3c4d --api 8a7b3c4d --subscription aaaa1111`,
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			return opts.run(args[0])
		},
	}

	cmdutil.AddAPIFlag(cmd, &opts.apiID)
	cmd.Flags().StringVar(&opts.subscription, "subscription", "", "Subscription ID (required)")
	secretout.AddFileFlag(cmd, &opts.secretFile, "the reactivated API key")

	_ = cmd.MarkFlagRequired("subscription")
	cmdmeta.SecretOutputFields(cmd, keyField)

	return cmd
}

func (o *reactivateOptions) run(keyID string) error {
	f := o.factory

	if err := secretout.CheckPath(o.secretFile); err != nil {
		return err
	}

	raw, err := f.APIM().ReactivateAPIKey(o.apiID, o.subscription, keyID)
	if err != nil {
		return err
	}

	data, found := maskKey(raw)

	if _, derr := secretout.Deliver(f.IOStreams.Err, found, secretout.Delivery{
		Path: o.secretFile, What: "the API key", ID: keyID, Hint: "Pass --" + secretout.FlagName + " <path> to write it to a new 0600 file.",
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
