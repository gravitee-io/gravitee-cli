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

package factor

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/am"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

func newCreateCmd(f *factory.Factory, domainID *string) *cobra.Command {
	var file string

	cmd := &cobra.Command{
		Use:   "create [-f <file>]",
		Short: "Create a factor from a JSON file or stdin",
		Example: `  gctl am factor create --domain my-domain --file factor.json
  gctl am factor create --domain my-domain -f factor.json
  envsubst < factor.json | gctl am factor create --domain my-domain`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			return runCreate(f, *domainID, file)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "Path to a JSON file (optional - reads from stdin if omitted)")

	return cmd
}

func runCreate(f *factory.Factory, domainID, file string) error {
	body, err := cmdutil.ReadJSONInput(file, f.IOStreams.In)
	if err != nil {
		return err
	}

	if err = validateFactorType(body); err != nil {
		return err
	}

	data, err := f.AM().CreateFactor(domainID, body)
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

	return printFactorDetail(p, data)
}

func validateFactorType(body json.RawMessage) error {
	var factor struct {
		FactorType string `json:"factorType"`
	}
	if err := json.Unmarshal(body, &factor); err != nil || factor.FactorType == "" {
		return nil
	}

	for _, valid := range am.FactorTypes {
		if strings.EqualFold(factor.FactorType, valid) {
			return nil
		}
	}

	hint := ""
	if strings.EqualFold(factor.FactorType, "OTP") {
		hint = "\nHint: an OTP factor uses factorType \"TOTP\""
	}

	return fmt.Errorf("invalid factorType %q: must be one of %s%s", factor.FactorType, strings.Join(am.FactorTypes, ", "), hint)
}
