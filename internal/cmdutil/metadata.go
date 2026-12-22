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
	"gravitee.io/gctl/internal/redact"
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
		"Set a "+what+" metadata entry, key=value (repeatable; wins over --metadata-file; put credential values in "+
			"--metadata-file, not on the command line)")
	cmd.Flags().StringVar(&m.File, "metadata-file", "",
		"JSON object of "+what+" metadata, string values ('-' reads stdin)")
}

// Parse returns the metadata, nil when neither flag is given. A pair
// without '=' or with an empty key, a key given twice with --metadata, a
// value that holds the redaction mask (a printed value pasted back), and a
// file that is not a JSON object of strings are usage errors. Every value
// is registered as a known secret, so no later output shows it.
func (m MetadataFlags) Parse(in io.Reader) (map[string]string, error) {
	if len(m.Pairs) == 0 && m.File == "" {
		return nil, nil
	}

	out := map[string]string{}

	if m.File != "" {
		if err := readMetadataFile(m.File, in, out); err != nil {
			return nil, err
		}
	}

	if err := parsePairs(m.Pairs, out); err != nil {
		return nil, err
	}

	for _, v := range out {
		redact.RegisterKnown(v)
	}

	return out, nil
}

// readMetadataFile adds the entries of a JSON object of strings to out.
func readMetadataFile(file string, in io.Reader, out map[string]string) error {
	raw, err := ReadJSONInput(file, in)
	if err != nil {
		return err
	}

	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		return clierr.Usage("--metadata-file must hold a JSON object of string values")
	}

	for k, v := range doc {
		s, ok := v.(string)
		if !ok || strings.TrimSpace(k) == "" {
			return clierr.Usage("--metadata-file: %q must be a non-empty key with a string value", clierr.Sanitize(k))
		}

		out[k] = s
	}

	return nil
}

// parsePairs adds the key=value pairs to out (over the file's entries).
func parsePairs(pairs []string, out map[string]string) error {
	seen := map[string]bool{}

	for _, p := range pairs {
		k, v, ok := strings.Cut(p, "=")
		k = strings.TrimSpace(k)

		if !ok || k == "" {
			return clierr.Usage("invalid --metadata %q: want key=value", clierr.Sanitize(p))
		}

		if seen[k] {
			return clierr.Usage("--metadata %q is given twice", clierr.Sanitize(k))
		}

		if redact.ContainsMask(v) {
			return clierr.Usage("--metadata %q holds a masked value (%s): gctl prints metadata values masked",
				clierr.Sanitize(k), redact.Mask).
				WithHint("pass the real value, in --metadata-file (or '-' for stdin) when it is a credential")
		}

		seen[k] = true
		out[k] = v
	}

	return nil
}

// MaskMetadata returns metadata with every value masked and the keys kept:
// subscription metadata often carries per-application credentials, and no
// key-name rule tells them apart. show (--show-secrets) keeps the values.
func MaskMetadata(md map[string]any, show bool) map[string]any {
	if show || md == nil {
		return md
	}

	out := make(map[string]any, len(md))
	for k := range md {
		out[k] = redact.Mask
	}

	return out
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

// MaskMetadataJSON is MaskMetadata on the "metadata" object of a JSON
// object (a subscription); data is returned unchanged when it has none.
func MaskMetadataJSON(data json.RawMessage, show bool) json.RawMessage {
	var doc map[string]any
	if show || json.Unmarshal(data, &doc) != nil {
		return data
	}

	md, ok := doc["metadata"].(map[string]any)
	if !ok || len(md) == 0 {
		return data
	}

	doc["metadata"] = MaskMetadata(md, false)

	out, err := json.Marshal(doc)
	if err != nil {
		return data
	}

	return out
}
