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

package certificate

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

func newUpdateCmd(f *factory.Factory, domainID *string) *cobra.Command {
	var (
		file       string
		fileFields []string
	)

	cmd := &cobra.Command{
		Use:   "update <certID> [-f <file>]",
		Short: "Update a certificate from a JSON file or stdin",
		Example: `  gctl am certificate update my-cert-id --domain my-domain --file cert.json
  gctl am cert update my-cert-id --domain my-domain -f cert.json
  envsubst < cert.json | gctl am cert update my-cert-id --domain my-domain`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			return runUpdate(f, *domainID, args[0], file, fileFields)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "Path to a JSON file (optional - reads from stdin if omitted)")
	cmd.Flags().StringArrayVar(&fileFields, "file-field", nil, "Set a file field of the configuration from a local file, as key=path (repeatable), e.g. content=./cert.p12")

	return cmd
}

func runUpdate(f *factory.Factory, domainID, certID, file string, fileFields []string) error {
	body, err := cmdutil.ReadJSONInput(file, f.IOStreams.In)
	if err != nil {
		return err
	}

	body, err = applyFileFields(body, fileFields)
	if err != nil {
		return err
	}

	data, err := f.AM().UpdateCertificate(domainID, certID, body)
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

	return printCertDetail(p, data)
}
