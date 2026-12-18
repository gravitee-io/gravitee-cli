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

package printer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"gravitee.io/gctl/internal/redact"
)

// Schema documents. A plugin or connection configuration schema names
// fields; it does not carry their values. Its secret-named properties
// (password, token, clientSecret …) must keep their type, title and format,
// or the schema cannot be used to write a configuration. So a schema is
// redacted with the schema rule (redact.SchemaValue: only the default,
// examples, const and enum values of a secret-named property are masked, plus
// the value patterns), in both binaries, and on gctl-ro that rule replaces the
// generic second layer, which would mask the vocabulary itself.

// PrintSchema prints a schema document in the printer's format (table falls
// back to JSON) after the schema rule.
func (p *Printer) PrintSchema(item any) error {
	if p.Quiet {
		return nil
	}

	v, err := SchemaDocument(item)
	if err != nil {
		return err
	}

	done := markRendered(p.Out)
	defer done()

	switch p.Format {
	case FormatYAML:
		return p.printYAML(v)
	case FormatID:
		return p.printID(v)
	default:
		return p.printJSON(v)
	}
}

// SchemaDocument decodes item (raw JSON bytes, a json.RawMessage or any
// value) and applies the schema rule to the decoded copy.
func SchemaDocument(item any) (any, error) {
	raw, ok := item.([]byte)
	if !ok {
		if rm, isRaw := item.(json.RawMessage); isRaw {
			raw = rm
		} else {
			var err error
			if raw, err = json.Marshal(item); err != nil {
				return nil, fmt.Errorf("failed to encode the schema: %w", err)
			}
		}
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()

	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("failed to parse the schema: %w", err)
	}

	return redact.SchemaValue(v), nil
}

// WriteSchema writes an encoded schema document whose data already went
// through the schema rule (SchemaDocument). On a redacting writer it skips the
// generic text layer, which would mask the schema's vocabulary.
func WriteSchema(w io.Writer, data []byte) error {
	done := markRendered(w)
	defer done()

	_, err := w.Write(data)

	return err
}

// markRendered marks an ROWriter as writing data that is already redacted
// until the returned func is called; other writers are left alone.
func markRendered(w io.Writer) func() {
	ro := findRO(w)
	if ro == nil {
		return func() {}
	}

	ro.rendered = true

	return func() { ro.rendered = false }
}

// Unwrapper is a writer that wraps another one (the gctl ai known-secret
// scrubber wraps the redacting writer).
type Unwrapper interface {
	Unwrap() io.Writer
}

// WritesToRO reports whether w is, or wraps, a redacting writer (gctl-ro,
// or gctl without --show-secrets).
func WritesToRO(w io.Writer) bool {
	return findRO(w) != nil
}

// findRO returns the ROWriter w is or wraps, or nil. An ROWriter whose raw
// switch is on (gctl --show-secrets) counts as none.
func findRO(w io.Writer) *ROWriter {
	for w != nil {
		if ro, ok := w.(*ROWriter); ok {
			if !ro.active() {
				return nil
			}

			return ro
		}

		u, ok := w.(Unwrapper)
		if !ok {
			return nil
		}

		w = u.Unwrap()
	}

	return nil
}
