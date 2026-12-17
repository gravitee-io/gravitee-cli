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

package tag

import (
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

type createOptions struct {
	name        string
	description string
	groups      []string
}

func newCreateCmd(f *factory.Factory) *cobra.Command {
	opts := &createOptions{}

	cmd := &cobra.Command{
		Use:   "create <key> [--name <name>]",
		Short: "Create a sharding tag",
		Long: `Create a sharding tag of the organization. <key> is what gateways and APIs
reference (gateway 'tags' setting, 'gctl apim api set-tags'); --name defaults to
the key.

The key is unique: when a tag with this key already exists with the same name,
description and restricted groups, nothing is sent and the status is 'exists';
when it differs, the command fails (exit 6) and sends nothing.`,
		Example: `  gctl apim tag create internal --name "Internal gateways"
  gctl apim tag create partner --restricted-group 3f1c0c2e-1d2b-4c5a-9e8f-7a6b5c4d3e2f -o json`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			return opts.run(f, args[0])
		},
	}

	cmd.Flags().StringVar(&opts.name, "name", "", "Display name (default: the key)")
	cmd.Flags().StringVar(&opts.description, "description", "", "Description")
	cmd.Flags().StringSliceVar(&opts.groups, "restricted-group", nil, "Only members of this group may use the tag (repeatable, group id)")

	return annotate(cmd, cmdmeta.TierWrite)
}

func (o *createOptions) run(f *factory.Factory, key string) error {
	if err := cmdutil.RequireNonEmpty("key", key); err != nil {
		return err
	}

	if len(key) > 64 || len(o.name) > 64 {
		return clierr.Usage("the key and the name are limited to 64 characters")
	}

	tag := apim.NewTag{Key: key, Name: o.name, Description: o.description, RestrictedGroups: o.groups}
	if tag.Name == "" {
		tag.Name = key
	}

	tags, err := listTags(f)
	if err != nil {
		return err
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	for _, t := range tags {
		if t.Key != key {
			continue
		}

		if t.Name == tag.Name && t.Description == tag.Description && sameSet(t.RestrictedGroups, tag.RestrictedGroups) {
			return cmdutil.PrintActionResult(p, t.ID, "exists", fmt.Sprintf("Sharding tag '%s' already exists (id %s).", key, t.ID))
		}

		return clierr.Conflict("a sharding tag with key %q already exists (id %s) with other values", key, t.ID).
			WithHint("delete it first ('gctl apim tag delete " + key + "'), or use another key")
	}

	data, err := f.APIM().CreateTag(tag)
	if err != nil {
		return err
	}

	if f.OutputFormat != printer.FormatTable {
		return p.PrintDetail(data)
	}

	id := cmdutil.StringField(decode(data), "id")
	p.PrintMessage("Sharding tag '%s' created (id %s).", key, id)

	return nil
}

func sameSet(a, b []string) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)

	return slices.Equal(x, y)
}
