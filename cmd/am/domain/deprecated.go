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

package domain

import (
	"fmt"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
)

func newImportCmd(f *factory.Factory) *cobra.Command {
	var target string

	cmd := &cobra.Command{
		Use:        "import <file>",
		Short:      "Apply a 'domain export' file",
		Deprecated: "use 'gctl am domain apply -f <file>'.",
		Args:       cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			opts := &applyOptions{factory: f, file: args[0]}
			if target != "" {
				domain, err := f.AM().GetDomain(target)
				if err != nil {
					return err
				}
				m, err := toMap(domain)
				if err != nil {
					return err
				}
				opts.name = cmdutil.StringField(m, "name")
			}

			return opts.run()
		},
	}

	cmd.Flags().StringVar(&target, "target", "", "Apply to this domain ID instead of the domain named in the file")

	return cmd
}

func newCopyCmd(f *factory.Factory) *cobra.Command {
	var name string

	cmd := &cobra.Command{
		Use:        "copy <sourceDomainId>",
		Short:      "Copy a domain to a new domain",
		Deprecated: "use 'gctl am domain export <id> | gctl am domain apply -f - --name <name>'.",
		Args:       cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			doc, err := exportDomain(f.AM(), args[0])
			if err != nil {
				return fmt.Errorf("export %s: %w", args[0], err)
			}

			return (&applyOptions{factory: f, name: name}).applyDocument(doc)
		},
	}

	cmd.Flags().StringVar(&name, "name", "", "Name for the new domain (required)")
	_ = cmd.MarkFlagRequired("name")

	return cmd
}
