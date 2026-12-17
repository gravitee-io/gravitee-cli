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

// Package aileaf holds the leaf builders and input helpers shared by the
// wp1-discovery groups (edge, platform, plugin, credential, identity): one
// redacted object, one normalised list, a JSON input file, a secret read
// from stdin, and the plan / confirm / read-back steps of a write. It only
// composes internal/aicmd (WP0); every output still goes through the aicmd
// printer and envelopes.
package aileaf

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/printer"
)

// MaxInputBytes caps a -f file or stdin document.
const MaxInputBytes = 1 << 20

// Service returns the Gamma service or an error when none can be built.
func Service(f *factory.Factory) (gamma.Service, error) {
	svc := f.AI()
	if svc == nil {
		return nil, clierr.Auth("no context is configured").WithHint("run 'gctl login' or set GCTL_APIM_URL and GCTL_APIM_TOKEN")
	}

	return svc, nil
}

// Decode parses JSON keeping numbers exact.
func Decode(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, clierr.New(clierr.CodeError, "the server response is not JSON").WithCause(err)
	}

	return v, nil
}

// PrintObject prints one redacted server object. -o id prints its "id"
// field; table falls back to JSON (a server object has no natural table).
func PrintObject(f *factory.Factory, data []byte) error {
	v, err := Decode(data)
	if err != nil {
		return err
	}

	p := aicmd.NewPrinter(f)
	if p.Format() == printer.FormatID {
		return printID(f, v)
	}

	return p.Value(v)
}

// PrintSchema prints a schema document (raw JSON) through the schema rule
// (FB-25): see printer.PrintSchema.
func PrintSchema(f *factory.Factory, data []byte) error {
	v, err := printer.SchemaDocument(data)
	if err != nil {
		return err
	}

	p := aicmd.NewPrinter(f)
	if p.Format() == printer.FormatID {
		return printID(f, v)
	}

	return p.Schema(v)
}

func printID(f *factory.Factory, v any) error {
	if f.Quiet {
		return nil
	}

	m, _ := v.(map[string]any)

	id, _ := m["id"].(string)
	if id == "" {
		return clierr.Usage("-o id is not supported here: the object has no id").WithHint("use -o table, json or yaml")
	}

	if client.ValidatePrintableID(id) != nil {
		aicmd.NewPrinter(f).Warn("the id is unsafe to print")

		return nil
	}

	_, err := f.IOStreams.Out.Write([]byte(id + "\n"))

	return err
}

// Envelope converts a service page into the list envelope.
func Envelope(page gamma.Page) aicmd.ListEnvelope {
	return aicmd.NewListEnvelope(page.Items, page.Page, page.PerPage, page.TotalCount, page.Truncated)
}

// PrintPage prints a service page as the list envelope.
func PrintPage(f *factory.Factory, page gamma.Page, columns []aicmd.Column) error {
	return aicmd.PrintList(f, Envelope(page), columns)
}

// Col is a column reading one top-level field.
func Col(name, key string) aicmd.Column {
	return aicmd.Column{Name: name, Value: func(item map[string]any) string { return aicmd.Field(item, key) }}
}

// Nested is a column reading a dotted path of objects ("methods.mtls").
func Nested(name, path string) aicmd.Column {
	return aicmd.Column{Name: name, Value: func(item map[string]any) string {
		parts := strings.Split(path, ".")
		cur := item

		for _, p := range parts[:len(parts)-1] {
			next, ok := cur[p].(map[string]any)
			if !ok {
				return ""
			}

			cur = next
		}

		return aicmd.Field(cur, parts[len(parts)-1])
	}}
}

// Count is a column holding the length of an array field.
func Count(name, key string) aicmd.Column {
	return aicmd.Column{Name: name, Value: func(item map[string]any) string {
		if a, ok := item[key].([]any); ok {
			return fmt.Sprint(len(a))
		}

		return ""
	}}
}

// ValidateID refuses a malformed id before any call (exit 2).
func ValidateID(name, id string) error {
	if err := client.ValidateID(id); err != nil {
		return clierr.Usage("invalid %s: %s", name, err.Error())
	}

	return nil
}

// ReadInput reads a -f document: a file path, or "-" for stdin. It is
// capped at MaxInputBytes.
func ReadInput(f *factory.Factory, path string) ([]byte, error) {
	if path == "" {
		return nil, clierr.Usage("-f is required")
	}

	var r io.Reader

	if path == "-" {
		r = f.IOStreams.In
	} else {
		file, err := os.Open(path) //nolint:gosec // the user names the input file
		if err != nil {
			return nil, clierr.Usage("cannot read %s", clierr.Sanitize(path)).WithCause(err)
		}
		defer file.Close()

		r = file
	}

	data, err := io.ReadAll(io.LimitReader(r, MaxInputBytes+1))
	if err != nil {
		return nil, clierr.Usage("cannot read the input").WithCause(err)
	}

	if len(data) > MaxInputBytes {
		return nil, clierr.Usage("the input is larger than %d bytes", MaxInputBytes)
	}

	return data, nil
}

// ReadJSONObject reads a -f document that must be one JSON object.
func ReadJSONObject(f *factory.Factory, path string) (map[string]any, error) {
	data, err := ReadInput(f, path)
	if err != nil {
		return nil, err
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	var obj map[string]any
	if err := dec.Decode(&obj); err != nil || obj == nil || dec.More() {
		return nil, clierr.Usage("the input is not one JSON object")
	}

	return obj, nil
}

// ReadSecretStdin reads one secret from stdin (trailing newlines removed),
// registers it with the known-secrets scrubber before any call (SEC-03,
// 07 P1b-5) and returns it. An empty secret is a usage error.
func ReadSecretStdin(f *factory.Factory, flag string) (string, error) {
	data, err := io.ReadAll(io.LimitReader(f.IOStreams.In, MaxInputBytes+1))
	if err != nil {
		return "", clierr.Usage("cannot read %s from stdin", flag).WithCause(err)
	}

	if len(data) > MaxInputBytes {
		return "", clierr.Usage("%s is larger than %d bytes", flag, MaxInputBytes)
	}

	secret := strings.TrimRight(string(data), "\r\n")
	if secret == "" {
		return "", clierr.Usage("%s read an empty value from stdin", flag).WithHint("pipe the secret on stdin, e.g. from a password manager")
	}

	aicmd.RegisterSecret(secret)

	return secret, nil
}

// NewPlan starts a plan for cmd at its tier against the current target.
func NewPlan(f *factory.Factory, cmd *cobra.Command, tier string) *aicmd.Plan {
	return aicmd.NewPlan(cmdmeta.RelPath(cmd), tier, aicmd.TargetOf(f))
}

// ReadBackMismatch is the exit-6 error of a write whose observed state
// differs from the intended one (05 §4.2 read-back).
func ReadBackMismatch(what string) *clierr.Error {
	return clierr.Conflict("the read-back after the write does not match: %s", what).
		WithHint("read the object again; another writer may have changed it")
}

// IsNotFound reports whether err is a 404 from the server.
func IsNotFound(err error) bool {
	var apiErr *client.APIError

	return errors.As(err, &apiErr) && apiErr.Status == 404
}

// Field returns a top-level string field of a decoded object.
func Field(v any, key string) string {
	m, _ := v.(map[string]any)
	s, _ := m[key].(string)

	return s
}

// StringFlagEnum validates a flag value against a fixed set (exit 2).
func StringFlagEnum(flag, value string, allowed []string) error {
	for _, a := range allowed {
		if value == a {
			return nil
		}
	}

	return clierr.Usage("invalid --%s %q", flag, clierr.Sanitize(value)).
		WithHint("allowed values are " + strings.Join(allowed, ", "))
}
