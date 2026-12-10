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
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

func NewTrustedDomainCmdRO(f *factory.Factory) *cobra.Command {
	cmd, domainID := newParentCmd(f)

	cmd.AddCommand(newListCmd(f, domainID))
	cmd.AddCommand(newGetCmd(f, domainID))

	return cmd
}

func NewTrustedDomainCmd(f *factory.Factory) *cobra.Command {
	cmd, domainID := newParentCmd(f)

	cmd.AddCommand(newListCmd(f, domainID))
	cmd.AddCommand(newGetCmd(f, domainID))
	cmd.AddCommand(newCreateCmd(f, domainID))
	cmd.AddCommand(newUpdateCmd(f, domainID))
	cmd.AddCommand(newDeleteCmd(f, domainID))

	return cmd
}

func newParentCmd(f *factory.Factory) (*cobra.Command, *string) {
	var domainID string

	cmd := &cobra.Command{
		Use:     "trusted-domain",
		Aliases: []string{"trusted-domains", "td"},
		Short:   "Manage trusted domains for token exchange",
	}

	cmd.PersistentFlags().StringVar(&domainID, "domain", "", "Domain ID (required)")
	_ = cmd.MarkPersistentFlagRequired("domain")

	cmdutil.AddOutputFlags(cmd, f)

	return cmd, &domainID
}

func printTrustedDomainDetail(p *printer.Printer, data []byte) error {
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return fmt.Errorf("failed to parse response: %w", err)
	}

	for _, field := range []struct{ label, key string }{
		{"Name", "name"},
		{"ID", "id"},
		{"Identifier", "domainIdentifier"},
		{"Description", "description"},
	} {
		if v, ok := m[field.key]; ok && v != nil && v != "" {
			p.PrintMessage("%-16s%v", field.label+":", v)
		}
	}

	return nil
}

func printResult(f *factory.Factory, data json.RawMessage) error {
	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if f.OutputFormat != printer.FormatTable {
		return p.PrintDetail(data)
	}

	return printTrustedDomainDetail(p, data)
}
