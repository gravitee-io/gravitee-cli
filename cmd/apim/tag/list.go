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
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

func newListCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List sharding tags",
		Example: `  gctl apim tag list
  gctl apim tag list -o json`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			return runList(f)
		},
	}

	return annotate(cmd, cmdmeta.TierRead)
}

func runList(f *factory.Factory) error {
	data, err := f.APIM().ListTags()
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

	var items []any
	if err := json.Unmarshal(data, &items); err != nil {
		return fmt.Errorf("failed to parse response: %w", err)
	}

	return p.PrintList(items, tagColumns())
}

func tagColumns() []printer.Column {
	return []printer.Column{
		{Name: "Key", Value: func(i any) string { return cmdutil.StringField(i, "key") }},
		{Name: "Name", Value: func(i any) string { return cmdutil.StringField(i, "name") }},
		{Name: "ID", Value: func(i any) string { return cmdutil.StringField(i, "id") }},
		{Name: "Description", Value: func(i any) string { return cmdutil.StringField(i, "description") }},
		{Name: "Restricted Groups", Value: func(i any) string { return strings.Join(stringList(i, "restricted_groups"), ",") }},
	}
}

// tagEntry is one sharding tag as the server returns it.
type tagEntry struct {
	ID               string   `json:"id"`
	Key              string   `json:"key"`
	Name             string   `json:"name"`
	Description      string   `json:"description"`
	RestrictedGroups []string `json:"restricted_groups"`
	raw              json.RawMessage
}

// listTags reads every tag of the organization.
func listTags(f *factory.Factory) ([]tagEntry, error) {
	data, err := f.APIM().ListTags()
	if err != nil {
		return nil, err
	}

	var raws []json.RawMessage
	if err := json.Unmarshal(data, &raws); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	tags := make([]tagEntry, 0, len(raws))

	for _, r := range raws {
		var t tagEntry
		if err := json.Unmarshal(r, &t); err != nil {
			return nil, fmt.Errorf("failed to parse response: %w", err)
		}

		t.raw = r
		tags = append(tags, t)
	}

	return tags, nil
}

// findTag matches a tag by id first, then by key.
func findTag(tags []tagEntry, ref string) (tagEntry, bool) {
	for _, t := range tags {
		if t.ID == ref {
			return t, true
		}
	}

	for _, t := range tags {
		if t.Key == ref {
			return t, true
		}
	}

	return tagEntry{}, false
}

func notFound(ref string) error {
	return clierr.NotFound("sharding tag %q not found", ref).WithHint("list the tags with 'gctl apim tag list'")
}

func stringList(item any, key string) []string {
	m, ok := item.(map[string]any)
	if !ok {
		return nil
	}

	arr, _ := m[key].([]any)
	out := make([]string, 0, len(arr))

	for _, v := range arr {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}

	return out
}
