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

// Package aiop holds the shared runtime of the wp11-platform leaves (ai plan,
// subscription, application, deployable, guardrail): reading -f bodies with
// secret registration, decoding redacted server JSON, printing objects and
// lists, and running a planned write through the SEC-05 confirmation model.
package aiop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/redact"
)

// Plan path bases: plans show templated bases plus ids, never secrets.
const (
	AIM   = "{AIM}"
	GAMMA = "{GAMMA}"
	V2    = "{V2}"
)

// MaxBodyBytes caps a -f document.
const MaxBodyBytes = 4 << 20

// P joins a plan path: P(AIM, "mcp-proxies", id, "plans").
func P(base string, segs ...string) string {
	return base + "/" + strings.Join(segs, "/")
}

// ReadObject reads a JSON object from path ("-" reads stdin). Every string
// under a secret key is registered with the SEC-03 scrubber before the
// caller makes any HTTP call (07 P1b-5).
func ReadObject(path string, stdin io.Reader) (map[string]any, error) {
	v, err := ReadJSON(path, stdin)
	if err != nil {
		return nil, err
	}

	doc, ok := v.(map[string]any)
	if !ok || doc == nil {
		return nil, clierr.Usage("%q is not a JSON object", clierr.Sanitize(path))
	}

	return doc, nil
}

// ReadArray reads a JSON array from path ("-" reads stdin), registering
// secrets like ReadObject.
func ReadArray(path string, stdin io.Reader) ([]any, error) {
	v, err := ReadJSON(path, stdin)
	if err != nil {
		return nil, err
	}

	list, ok := v.([]any)
	if !ok {
		return nil, clierr.Usage("%q is not a JSON array", clierr.Sanitize(path))
	}

	return list, nil
}

// ReadJSON reads one JSON document from path ("-" reads stdin) and
// registers every string under a secret key with the scrubber.
func ReadJSON(path string, stdin io.Reader) (any, error) {
	if path == "" {
		return nil, clierr.Usage("a JSON file is required").WithHint("pass -f <file>, or -f - to read stdin")
	}

	var (
		data []byte
		err  error
	)

	if path == "-" {
		data, err = io.ReadAll(io.LimitReader(stdin, MaxBodyBytes+1))
	} else {
		data, err = readFile(path)
	}

	if err != nil {
		return nil, clierr.Usage("cannot read %q", clierr.Sanitize(path))
	}

	if len(data) > MaxBodyBytes {
		return nil, clierr.Usage("%q is larger than %d bytes", clierr.Sanitize(path), MaxBodyBytes)
	}

	var doc any

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	if err := dec.Decode(&doc); err != nil {
		return nil, clierr.Usage("%q is not valid JSON", clierr.Sanitize(path))
	}

	RegisterSecrets(doc)

	return doc, nil
}

func readFile(path string) ([]byte, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	defer f.Close()

	return io.ReadAll(io.LimitReader(f, MaxBodyBytes+1))
}

// RegisterSecrets registers every non-empty string found under a secret key
// (at any depth) with the known-secrets scrubber. References (secret://,
// EL) are values too short or harmless to scrub and are skipped by the
// scrubber's own minimum length.
func RegisterSecrets(v any) {
	var walk func(v any, secret bool)

	walk = func(v any, secret bool) {
		switch n := v.(type) {
		case map[string]any:
			for k, c := range n {
				walk(c, secret || redact.IsSecretKey(k))
			}
		case []any:
			for _, c := range n {
				walk(c, secret)
			}
		case string:
			if secret && n != "" && !redact.IsReference(n) {
				aicmd.RegisterSecret(n)
			}
		}
	}

	walk(v, false)
}

// RegisterSecretsJSON is RegisterSecrets for a raw JSON document (a request
// body read from a file or stdin). A document that does not parse registers
// nothing: the caller reports the parse error.
func RegisterSecretsJSON(raw []byte) {
	var doc any
	if json.Unmarshal(raw, &doc) == nil {
		RegisterSecrets(doc)
	}
}

// Decode decodes a redacted JSON object (numbers kept as json.Number).
func Decode(data []byte) (map[string]any, error) {
	var m map[string]any

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	if err := dec.Decode(&m); err != nil {
		return nil, clierr.Invalid("failed to parse the server response")
	}

	if m == nil {
		m = map[string]any{}
	}

	return m, nil
}

// DecodeArray decodes a redacted JSON array of objects.
func DecodeArray(data []byte) ([]map[string]any, error) {
	var out []map[string]any

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	if err := dec.Decode(&out); err != nil {
		return nil, clierr.Invalid("failed to parse the server response")
	}

	return out, nil
}

// RawArray splits a JSON array into raw items.
func RawArray(data []byte) ([]json.RawMessage, error) {
	var out []json.RawMessage

	if err := json.Unmarshal(data, &out); err != nil {
		return nil, clierr.Invalid("failed to parse the server response")
	}

	if out == nil {
		out = []json.RawMessage{}
	}

	return out, nil
}

// Str returns the string (or number/bool as text) at a dotted path.
func Str(m map[string]any, path string) string {
	var cur any = m

	for _, k := range strings.Split(path, ".") {
		o, ok := cur.(map[string]any)
		if !ok {
			return ""
		}

		cur = o[k]
	}

	switch v := cur.(type) {
	case string:
		return v
	case json.Number, bool, float64:
		return fmt.Sprint(v)
	}

	return ""
}

// Col is a table column on a dotted path.
func Col(name, path string) aicmd.Column {
	return aicmd.Column{Name: name, Value: func(item map[string]any) string { return Str(item, path) }}
}

// RequireAPI is the usage error for a missing --api flag.
func RequireAPI(apiID string) error {
	if apiID == "" {
		return clierr.Usage("--api <apiId> is required").WithHint("find the id with 'gctl ai mcp-proxy list' or 'gctl ai llm-proxy list'")
	}

	return nil
}

// RequireFlag is the usage error for a missing required flag.
func RequireFlag(name, value string) error {
	if strings.TrimSpace(value) == "" {
		return clierr.Usage("--%s is required", name)
	}

	return nil
}

// RequireID is RequireFlag for an id that is sent in a request body: it
// must also pass the path-segment rules (client.ValidateID), so a body id
// gets the same hygiene as a path id (SEC-09).
func RequireID(name, value string) error {
	if err := RequireFlag(name, value); err != nil {
		return err
	}

	if err := client.ValidateID(value); err != nil {
		return clierr.Usage("--%s: %s", name, err.Error())
	}

	return nil
}

// OneOf validates an enum flag (exit 2, before any call).
func OneOf(flag, value string, allowed ...string) error {
	for _, a := range allowed {
		if a == value {
			return nil
		}
	}

	return clierr.Usage("invalid --%s %q", flag, clierr.Sanitize(value)).
		WithHint("allowed values are " + strings.Join(allowed, ", "))
}

// PrintList prints raw items as the ai list envelope (all items, one page).
func PrintList(f *factory.Factory, items []json.RawMessage, total int, truncated bool, cols []aicmd.Column) error {
	return aicmd.PrintList(f, aicmd.NewListEnvelope(items, 1, len(items), max(total, len(items)), truncated), cols)
}

// PrintObject prints one redacted object: the document for json and yaml,
// the id for -o id, otherwise one "key: value" line per top-level field
// (nested values summarised). Every cell is sanitised (SEC-10).
func PrintObject(f *factory.Factory, data []byte) error {
	p := aicmd.NewPrinter(f)

	switch p.Format() {
	case printer.FormatJSON, printer.FormatYAML:
		return p.Value(json.RawMessage(data))
	}

	m, err := Decode(data)
	if err != nil {
		return err
	}

	return PrintFields(f, m)
}

// PrintFields prints a decoded object in text or id form.
func PrintFields(f *factory.Factory, m map[string]any) error {
	if f.Quiet {
		return nil
	}

	if aicmd.NewPrinter(f).Format() == printer.FormatID {
		return PrintID(f, Str(m, "id"))
	}

	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	var b strings.Builder

	for _, k := range keys {
		fmt.Fprintf(&b, "%s: %s\n", aicmd.Cell(k), aicmd.Cell(summary(m[k])))
	}

	_, err := f.IOStreams.Out.Write([]byte(b.String()))

	return err
}

// PrintID prints one id when it is safe to print raw (SEC-09).
func PrintID(f *factory.Factory, id string) error {
	p := aicmd.NewPrinter(f)
	if id == "" || clientValidPrintable(id) != nil {
		p.Warn("the id is unsafe to print")

		return nil
	}

	_, err := f.IOStreams.Out.Write([]byte(id + "\n"))

	return err
}

func summary(v any) string {
	switch n := v.(type) {
	case nil:
		return ""
	case string:
		return n
	case map[string]any:
		return fmt.Sprintf("{%d fields}", len(n))
	case []any:
		return fmt.Sprintf("[%d items]", len(n))
	default:
		return fmt.Sprint(n)
	}
}

// LeafPath is the plan command path ("ai plan create").
func LeafPath(cmd *cobra.Command) string {
	return cmdmeta.RelPath(cmd)
}

func usageMask(msg string) error {
	return clierr.Usage("%s", msg).WithHint("put the real value (or a secret:// reference) in the file")
}
