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

package application

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/secretout"
)

func newUpdateCmd(f *factory.Factory) *cobra.Command {
	var file, secretFile string

	cmd := &cobra.Command{
		Use:   "update <appId> [-f <file>]",
		Short: "Update an application from a JSON file or stdin",
		Long: `Update an application from a JSON body (the management v1 application body) read
from a file or stdin.` + mtlsHelp + clientSecretHelp,
		Example: `  gctl apim app update aaaa1111-2222-3333-4444-555566667777 -f app-updated.json
  envsubst < app-updated.json | gctl apim app update aaaa1111-2222-3333-4444-555566667777`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			if err := secretout.CheckPath(secretFile); err != nil {
				return err
			}

			return runUpdate(f, args[0], file, secretFile)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "Path to a JSON file (optional - reads from stdin if omitted)")
	addSecretFileFlag(f, cmd, &secretFile)

	return cmd
}

func runUpdate(f *factory.Factory, appID, file, secretFile string) error {
	body, err := cmdutil.ReadJSONInput(file, f.IOStreams.In)
	if err != nil {
		return err
	}

	warnCertValidity(f, body)

	raw, err := f.APIM().UpdateApplication(appID, body)
	if err != nil {
		return err
	}

	data, err := maskClientSecret(f, raw, secretFile, appID)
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

	return printAppDetail(p, data)
}
