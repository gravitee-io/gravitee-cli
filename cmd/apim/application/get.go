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

func newGetCmd(f *factory.Factory) *cobra.Command {
	var secretFile string

	cmd := &cobra.Command{
		Use:     "get <appId>",
		Short:   "Get application details",
		Long:    `Get an application by id.` + mtlsHelp + clientSecretHelp,
		Example: `  gctl apim app get aaaa1111-2222-3333-4444-555566667777`,
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			if err := cmdutil.RequireNonEmpty("appId", args[0]); err != nil {
				return err
			}

			if err := secretout.CheckPath(secretFile); err != nil {
				return err
			}

			return runGet(f, args[0], secretFile)
		},
	}

	addSecretFileFlag(f, cmd, &secretFile)

	return cmd
}

func runGet(f *factory.Factory, appID, secretFile string) error {
	raw, err := f.APIM().GetApplication(appID)
	if err != nil {
		return err
	}

	data, err := maskClientSecret(f, raw, secretFile, appID)
	if err != nil {
		return err
	}

	warnCertValidity(f, data)

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if f.OutputFormat != printer.FormatTable {
		return p.PrintDetail(data)
	}

	return printAppDetail(p, data)
}
