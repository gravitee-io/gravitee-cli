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

package cmdutil

import (
	"encoding/json"
	"io"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/clierr"
)

// MetadataFlags are --metadata k=v (repeatable) and --metadata-file.
type MetadataFlags struct {
	Pairs []string
	File  string
}

// AddMetadataFlags registers --metadata and --metadata-file on cmd. what
// names the object ("subscription").
func AddMetadataFlags(cmd *cobra.Command, m *MetadataFlags, what string) {
	cmd.Flags().StringArrayVar(&m.Pairs, "metadata", nil,
		"Set a "+what+" metadata entry, key=value (repeatable; wins over --metadata-file)")
	cmd.Flags().StringVar(&m.File, "metadata-file", "",
		"JSON object of "+what+" metadata, string values ('-' reads stdin)")
}

// Parse returns the metadata, nil when neither flag is given. A pair
// without '=' or with an empty key, a key given twice with --metadata, and
// a file that is not a JSON object of strings are usage errors.
func (m MetadataFlags) Parse(in io.Reader) (map[string]string, error) {
	if len(m.Pairs) == 0 && m.File == "" {
		return nil, nil
	}

	out := map[string]string{}

	if m.File != "" {
		raw, err := ReadJSONInput(m.File, in)
		if err != nil {
			return nil, err
		}

		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
			return nil, clierr.Usage("--metadata-file must hold a JSON object of string values")
		}

		for k, v := range doc {
			s, ok := v.(string)
			if !ok || strings.TrimSpace(k) == "" {
				return nil, clierr.Usage("--metadata-file: %q must be a non-empty key with a string value", clierr.Sanitize(k))
			}

			out[k] = s
		}
	}

	seen := map[string]bool{}

	for _, p := range m.Pairs {
		k, v, ok := strings.Cut(p, "=")
		k = strings.TrimSpace(k)

		if !ok || k == "" {
			return nil, clierr.Usage("invalid --metadata %q: want key=value", clierr.Sanitize(p))
		}

		if seen[k] {
			return nil, clierr.Usage("--metadata %q is given twice", clierr.Sanitize(k))
		}

		seen[k] = true
		out[k] = v
	}

	return out, nil
}

// MissingMetadata returns the keys of want that got does not hold with the
// same value, sorted.
func MissingMetadata(want map[string]string, got map[string]any) []string {
	var out []string

	for k, v := range want {
		if s, ok := got[k].(string); !ok || s != v {
			out = append(out, k)
		}
	}

	sort.Strings(out)

	return out
}
