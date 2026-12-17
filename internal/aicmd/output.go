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

package aicmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/redact"
)

// EnvOutput sets the default -o for every ai command, so an agent can set it
// once. An explicit -o always wins.
const EnvOutput = "GCTL_OUTPUT"

var validFormats = []string{printer.FormatTable, printer.FormatJSON, printer.FormatYAML, printer.FormatID}

// DefaultOutput returns $GCTL_OUTPUT, or table.
func DefaultOutput() string {
	if v := os.Getenv(EnvOutput); v != "" {
		return v
	}

	return printer.FormatTable
}

// AddOutputFlags registers -o/--output (default $GCTL_OUTPUT, else table),
// -q/--quiet and --no-headers as persistent flags. Cobra prints the effective
// default itself, so the usage text names only the variable (review F9).
func AddOutputFlags(cmd *cobra.Command, f *factory.Factory) {
	cmd.PersistentFlags().StringVarP(&f.OutputFormat, "output", "o", DefaultOutput(),
		"Output format: table, json, yaml, id; "+EnvOutput+" sets the default")
	cmd.PersistentFlags().BoolVarP(&f.Quiet, "quiet", "q", false, "Suppress output on success (errors still go to stderr)")
	cmd.PersistentFlags().BoolVar(&f.NoHeaders, "no-headers", false, "Hide table headers (only applies to table output)")
	_ = cmd.PersistentFlags().SetAnnotation("output", cmdmeta.FlagEnumKey, validFormats)
}

// ValidateOutput rejects an unknown output format with a usage error.
func ValidateOutput(format string) error {
	for _, v := range validFormats {
		if format == v {
			return nil
		}
	}

	return clierr.Usage("invalid output format %q", clierr.Sanitize(format)).
		WithHint("allowed values are table, json, yaml, id")
}

// IsStructured reports whether the format is json or yaml.
func IsStructured(format string) bool {
	return printer.IsStructured(format)
}

// Printer writes ai command output. Every document is encoded into a buffer
// and written in one call, so the scrubbing writer always sees it whole.
type Printer struct {
	out       io.Writer
	err       io.Writer
	format    string
	quiet     bool
	noHeaders bool
}

// NewPrinter builds a printer from the factory's streams and flags.
func NewPrinter(f *factory.Factory) *Printer {
	format := f.OutputFormat
	if format == "" {
		format = DefaultOutput()
	}

	return &Printer{out: f.IOStreams.Out, err: f.IOStreams.Err, format: format, quiet: f.Quiet, noHeaders: f.NoHeaders}
}

// Format returns the effective output format.
func (p *Printer) Format() string {
	return p.format
}

// Value prints v as JSON or YAML; table and id fall back to JSON, because a
// gctl-owned document has no natural table form.
func (p *Printer) Value(v any) error {
	if p.quiet {
		return nil
	}

	var (
		data []byte
		err  error
	)

	if p.format == printer.FormatYAML {
		// The gctl-ro writer redacts a whole JSON document structurally
		// (with its shape rules, such as an API key's "key") but YAML
		// only line by line: redact the value before it is encoded
		// (security review SEC-9).
		if printer.WritesToRO(p.out) {
			v, _ = printer.RedactForRO(v)
		}

		data, err = EncodeYAML(v)
	} else {
		data, err = EncodeJSON(v)
	}

	if err != nil {
		return err
	}

	_, err = p.out.Write(data)

	return err
}

// Schema prints a schema document like Value. v must already have gone
// through the schema rule (printer.SchemaDocument): on gctl-ro the generic
// second layer is skipped, because it would mask the schema's vocabulary
// (FB-25).
func (p *Printer) Schema(v any) error {
	if p.quiet {
		return nil
	}

	var (
		data []byte
		err  error
	)

	if p.format == printer.FormatYAML {
		data, err = EncodeYAML(v)
	} else {
		data, err = EncodeJSON(v)
	}

	if err != nil {
		return err
	}

	return printer.WriteSchema(p.out, data)
}

// Hint writes one gctl-authored line to stderr (suppressed by --quiet).
func (p *Printer) Hint(format string, args ...any) {
	if p.quiet {
		return
	}

	_, _ = fmt.Fprintf(p.err, format+"\n", args...)
}

// Warn writes one gctl-authored line to stderr, even under --quiet.
func (p *Printer) Warn(format string, args ...any) {
	_, _ = fmt.Fprintf(p.err, "Warning: "+format+"\n", args...)
}

// EncodeJSON encodes v with two-space indentation and without HTML escaping
// ("<", ">" and "&" are emitted literally; pinned by a golden). Bidi and
// zero-width characters, DEL and C1 controls (redact.IsEscaped) are written
// as \uXXXX escapes (SEC-10).
func EncodeJSON(v any) ([]byte, error) {
	var buf bytes.Buffer

	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")

	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("failed to encode JSON: %w", err)
	}

	return redact.EscapeInvisibleJSON(buf.Bytes()), nil
}

// EncodeYAML encodes v as YAML through JSON, so field names match the JSON
// output and integers stay integers. A string that holds a bidi or
// zero-width character, DEL or a C1 control is written double-quoted with
// \uXXXX escapes (SEC-10). The JSON is escaped before the YAML parser reads
// it, because that parser refuses raw DEL and C1 (review SEC3-R3-03).
func EncodeYAML(v any) ([]byte, error) {
	j, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("failed to encode YAML: %w", err)
	}

	j = redact.EscapeInvisibleJSON(j)

	var generic any
	if err := yaml.Unmarshal(j, &generic); err != nil {
		return nil, fmt.Errorf("failed to encode YAML: %w", err)
	}

	var node yaml.Node
	if err := node.Encode(generic); err != nil {
		return nil, fmt.Errorf("failed to encode YAML: %w", err)
	}

	redact.QuoteInvisibleYAML(&node)

	var buf bytes.Buffer

	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)

	if err := enc.Encode(&node); err != nil {
		return nil, fmt.Errorf("failed to encode YAML: %w", err)
	}

	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("failed to encode YAML: %w", err)
	}

	return redact.EscapeInvisibleYAML(buf.Bytes()), nil
}
