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

package trusteddomain

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
)

func newCreateCmd(f *factory.Factory, domainID *string) *cobra.Command {
	var file string

	cmd := &cobra.Command{
		Use:   "create [-f <file>]",
		Short: "Create a trusted domain from a JSON file or stdin",
		Example: `  gctl am trusted-domain create --domain my-domain -f trusted.json
  echo '{"name":"partner","domainIdentifier":"https://partner.example.com","tokenExchange":{"enabled":true},"keyMaterial":{"source":"JWKS_URL","jwksUrl":"https://partner.example.com/.well-known/jwks.json"}}' \
    | gctl am trusted-domain create --domain my-domain`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			body, err := cmdutil.ReadJSONInput(file, f.IOStreams.In)
			if err != nil {
				return err
			}

			data, err := f.AM().CreateTrustedDomain(*domainID, body)
			if err != nil {
				return err
			}

			return printResult(f, data)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "Path to a JSON file (optional - reads from stdin if omitted)")

	return cmd
}
