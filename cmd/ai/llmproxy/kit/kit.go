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

// Package kit holds the leaf helpers shared by the wp4-llm groups
// (llm-proxy, provider, model, auth-profile): document and list
// printing, -f bodies, secrets from stdin, plans and read-back checks. It
// lives under cmd/ai/llmproxy so the work package owns it (06 §9).
package kit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/redact"
)

// MaxBodyBytes caps a -f body and a secret read from stdin.
const (
	MaxBodyBytes   = 4 << 20
	MaxSecretBytes = 64 << 10
)

// Decode parses JSON into a generic value, numbers kept as json.Number so a
// round trip never changes them.
func Decode(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()

	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("failed to parse the server response: %w", err)
	}

	return v, nil
}

// Object parses a JSON object.
func Object(raw []byte) (map[string]any, error) {
	v, err := Decode(raw)
	if err != nil {
		return nil, err
	}

	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("failed to parse the server response: not a JSON object")
	}

	return m, nil
}

// Canonical is the sorted-key JSON of a value, for equality checks.
func Canonical(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%#v", v)
	}

	// Re-decode with float64 numbers, so 1.50, 1.5 and json.Number("1.5")
	// compare equal.
	var n any
	if err := json.Unmarshal(b, &n); err != nil {
		return string(b)
	}

	out, _ := json.Marshal(n)

	return string(out)
}

// Equal reports whether two values have the same canonical JSON.
func Equal(a, b any) bool {
	return Canonical(a) == Canonical(b)
}

// Str returns m[key] as a string ("" when absent or not a string).
func Str(m map[string]any, key string) string {
	s, _ := m[key].(string)

	return s
}

// PrintDoc prints one redacted server document: the document for json and
// yaml (and, having no table form, for table too), its top-level "id" for
// -o id.
func PrintDoc(f *factory.Factory, raw []byte) error {
	v, err := Decode(raw)
	if err != nil {
		return err
	}

	return PrintValue(f, v)
}

// PrintValue prints a gctl-built document like PrintDoc.
func PrintValue(f *factory.Factory, v any) error {
	p := aicmd.NewPrinter(f)

	if p.Format() == printer.FormatID {
		if f.Quiet {
			return nil
		}

		m, _ := v.(map[string]any)

		id := Str(m, "id")
		if client.ValidatePrintableID(id) != nil {
			p.Warn("the document has no printable id")

			return nil
		}

		_, err := f.IOStreams.Out.Write([]byte(id + "\n"))

		return err
	}

	return p.Value(v)
}

// List runs one list leaf: validates the paging flags before any call, then
// prints the {data,pagination,truncated} envelope.
func List(f *factory.Factory, opts aicmd.PageOpts, fetch func(gamma.ListOpts) (gamma.Page, error), cols []aicmd.Column) error {
	env, err := ListEnvelope(opts, fetch)
	if err != nil {
		return err
	}

	return aicmd.PrintList(f, env, cols)
}

// ListEnvelope validates the paging flags and fetches one page or all.
func ListEnvelope(opts aicmd.PageOpts, fetch func(gamma.ListOpts) (gamma.Page, error)) (aicmd.ListEnvelope, error) {
	if err := opts.Validate(); err != nil {
		return aicmd.ListEnvelope{}, err
	}

	page, err := fetch(gamma.ListOpts{Page: opts.Page, PerPage: opts.PerPage, All: opts.All})
	if err != nil {
		return aicmd.ListEnvelope{}, err
	}

	return aicmd.NewListEnvelope(page.Items, page.Page, page.PerPage, page.TotalCount, page.Truncated), nil
}

// Col is a table column on a top-level field.
func Col(name, key string) aicmd.Column {
	return aicmd.Column{Name: name, Value: func(m map[string]any) string { return aicmd.Field(m, key) }}
}

// LenCol is a table column with the length of a top-level array.
func LenCol(name, key string) aicmd.Column {
	return aicmd.Column{Name: name, Value: func(m map[string]any) string {
		if a, ok := m[key].([]any); ok {
			return fmt.Sprint(len(a))
		}

		return ""
	}}
}

// NestedCol is a table column on a nested scalar field (dotted path).
func NestedCol(name, path string) aicmd.Column {
	return aicmd.Column{Name: name, Value: func(m map[string]any) string {
		parts := strings.Split(path, ".")
		cur := m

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

var uuidRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// UUIDArgs requires exactly the named positional arguments, each a UUID
// (exit 2 before any call otherwise).
func UUIDArgs(names ...string) cobra.PositionalArgs {
	exact := aicmd.ExactArgs(names...)

	return func(cmd *cobra.Command, args []string) error {
		if err := exact(cmd, args); err != nil {
			return err
		}

		for i, a := range args {
			if !uuidRE.MatchString(a) {
				return clierr.Usage("invalid %s %q: expected a UUID", names[i], clierr.Sanitize(a))
			}
		}

		return nil
	}
}

// IDArgs requires exactly the named positional arguments, each a valid path
// segment (exit 2 before any call otherwise).
func IDArgs(names ...string) cobra.PositionalArgs {
	exact := aicmd.ExactArgs(names...)

	return func(cmd *cobra.Command, args []string) error {
		if err := exact(cmd, args); err != nil {
			return err
		}

		for i, a := range args {
			if err := client.ValidateID(a); err != nil {
				return clierr.Usage("invalid %s: %s", names[i], err.Error())
			}
		}

		return nil
	}
}

// ReadBody reads a -f file ("-" is stdin) as one JSON or YAML document. It
// refuses a body that carries a redacted value ("********"), which would be
// written back over the real secret, and registers every value under a
// secret key with the known-secrets scrubber before any call (07 P1b-5).
func ReadBody(f *factory.Factory, path string) (any, error) {
	if path == "" {
		return nil, clierr.Usage("a body file is required (-f <file>, or -f - for stdin)")
	}

	var (
		raw []byte
		err error
	)

	if path == "-" {
		raw, err = io.ReadAll(io.LimitReader(f.IOStreams.In, MaxBodyBytes+1))
	} else {
		raw, err = readFile(path)
	}

	if err != nil {
		return nil, clierr.Usage("cannot read %s: %s", clierr.Sanitize(path), clierr.Sanitize(err.Error()))
	}

	if len(raw) > MaxBodyBytes {
		return nil, clierr.Usage("the body is larger than %d bytes", MaxBodyBytes)
	}

	v, err := parseBody(raw)
	if err != nil {
		return nil, clierr.Usage("the body is not one JSON or YAML document: %s", clierr.Sanitize(err.Error()))
	}

	if p := MaskedPath(v); p != "" {
		return nil, clierr.Usage("the body carries a redacted value at %s", clierr.Sanitize(p)).
			WithHint("an export or get prints secrets as ********; put the real value (or a secret:// reference) in the file")
	}

	RegisterSecrets(v)

	return v, nil
}

func readFile(path string) ([]byte, error) {
	fh, err := os.Open(path) //nolint:gosec // the user names their own body file
	if err != nil {
		return nil, err
	}
	defer fh.Close()

	return io.ReadAll(io.LimitReader(fh, MaxBodyBytes+1))
}

func parseBody(raw []byte) (any, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("empty")
	}

	if trimmed[0] == '{' || trimmed[0] == '[' {
		return Decode(trimmed)
	}

	var y any
	if err := yaml.Unmarshal(trimmed, &y); err != nil {
		return nil, err
	}

	// Through JSON, so the value has the shapes Decode produces.
	j, err := json.Marshal(y)
	if err != nil {
		return nil, err
	}

	return Decode(j)
}

// MaskedPath returns the JSON pointer of the first string that carries the
// redaction mask, or "".
func MaskedPath(v any) string {
	return maskedPath(v, "")
}

func maskedPath(v any, at string) string {
	switch n := v.(type) {
	case map[string]any:
		for k, c := range n {
			if p := maskedPath(c, at+"/"+k); p != "" {
				return p
			}
		}
	case []any:
		for i, c := range n {
			if p := maskedPath(c, fmt.Sprintf("%s/%d", at, i)); p != "" {
				return p
			}
		}
	case string:
		if redact.ContainsMask(n) {
			if at == "" {
				return "/"
			}

			return at
		}
	}

	return ""
}

// RegisterSecrets registers every string held under a secret key (and every
// string inside such a value) with the known-secrets scrubber.
func RegisterSecrets(v any) {
	var walk func(v any, secret bool)

	walk = func(v any, secret bool) {
		switch n := v.(type) {
		case map[string]any:
			for k, c := range n {
				// Provider connection headers are write-only values
				// (custom auth headers): every value counts as a secret.
				walk(c, secret || redact.IsSecretKey(k) || k == "headers")
			}
		case []any:
			for _, c := range n {
				walk(c, secret)
			}
		case string:
			if secret && len(n) >= aicmd.MinScrubLength && !redact.IsReference(n) {
				aicmd.RegisterSecret(n)
			}
		}
	}

	walk(v, false)
}

// ReadSecret reads one secret from stdin (--*-stdin flags, 07 P1b-5): the
// trailing newline is dropped, an empty value is refused, and the value is
// registered with the scrubber before it is returned.
func ReadSecret(f *factory.Factory, flag string) (string, error) {
	raw, err := io.ReadAll(io.LimitReader(f.IOStreams.In, MaxSecretBytes+1))
	if err != nil {
		return "", clierr.Usage("cannot read %s from stdin", flag)
	}

	if len(raw) > MaxSecretBytes {
		return "", clierr.Usage("%s: the secret on stdin is larger than %d bytes", flag, MaxSecretBytes)
	}

	s := strings.TrimRight(string(raw), "\r\n")
	if strings.TrimSpace(s) == "" {
		return "", clierr.Usage("%s: no secret on stdin", flag).
			WithHint("pipe the secret in, for example: printf '%%s' \"$KEY\" | gctl ai … " + flag)
	}

	aicmd.RegisterSecret(s)

	return s, nil
}

// NewPlan starts a plan for the running leaf on the resolved target.
func NewPlan(f *factory.Factory, cmd *cobra.Command, tier string) *aicmd.Plan {
	return aicmd.NewPlan(cmdmeta.RelPath(cmd), tier, aicmd.TargetOf(f))
}

// Mutation is one planned request: its plan item and the body sent.
func Mutation(action, method, path, kind, id, desc string, body any) aicmd.PlanItem {
	it := aicmd.PlanItem{Action: action, Method: method, Path: path, Kind: kind, ID: id, Description: desc}
	if body != nil {
		it.BodyDigest = aicmd.BodyDigest(body)
	}

	return it
}

// Before records the before-state digest on a plan item.
func Before(it aicmd.PlanItem, before []byte) aicmd.PlanItem {
	if before != nil {
		it.BeforeDigest = aicmd.BeforeDigest(before)
	}

	return it
}

// Done prints an action result on the resolved target.
func Done(f *factory.Factory, id, status string, fields map[string]any) error {
	t := aicmd.TargetOf(f)

	return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: status, Fields: fields, Target: &t})
}

// ReadBackMismatch is the exit-6 error when the state read after a write is
// not the state asked for (05 §4.2 Read-back).
func ReadBackMismatch(what string) *clierr.Error {
	return clierr.Conflict("the read-back after the write does not match the request: %s", what).
		WithHint("re-run the matching get to see the stored state; another writer may have changed it")
}

var decimalRE = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)

// Decimal parses a non-negative decimal flag value (exit 2 otherwise).
func Decimal(flag, s string) (json.Number, error) {
	s = strings.TrimSpace(s)
	if !decimalRE.MatchString(s) {
		return "", clierr.Usage("--%s must be a non-negative decimal number, got %q", flag, clierr.Sanitize(s))
	}

	return json.Number(s), nil
}

// IsZero reports whether a decimal is zero.
func IsZero(n json.Number) bool {
	f, err := n.Float64()

	return err == nil && f == 0
}

// Exec confirms the plan (SEC-05: dry run, token, --yes on a TTY), then runs
// do and prints its action result. Nothing mutating happens before the
// confirmation.
func Exec(f *factory.Factory, opts aicmd.ConfirmOpts, plan *aicmd.Plan, do func() (Outcome, error)) error {
	proceed, err := aicmd.Confirm(f, opts, plan)
	if err != nil || !proceed {
		return err
	}

	out, err := do()
	if err != nil {
		return err
	}

	return Done(f, out.ID, out.Status, out.Fields)
}

// Outcome is what a confirmed write reports: the observed state.
type Outcome struct {
	Fields map[string]any
	ID     string
	Status string
}

// Unchanged prints the no-op result of a write whose request equals the
// stored state (no mutating call), or, under --dry-run, the empty plan.
func Unchanged(f *factory.Factory, opts aicmd.ConfirmOpts, plan *aicmd.Plan, id string, fields map[string]any) error {
	if opts.DryRun {
		plan.Note("the stored state already matches the request: nothing to change")

		_, err := aicmd.Confirm(f, opts, plan)

		return err
	}

	return Done(f, id, "unchanged", fields)
}

// AddWriteFlags registers --dry-run, --confirm and --yes.
func AddWriteFlags(cmd *cobra.Command, opts *aicmd.ConfirmOpts) {
	aicmd.AddConfirmFlags(cmd, opts)
}

// IsNotFound reports a 404 from the server.
func IsNotFound(err error) bool {
	var apiErr *client.APIError

	return errors.As(err, &apiErr) && apiErr.Status == 404
}

// RegisterAll registers every string of v with the known-secrets scrubber
// (a map whose values are all secrets, such as custom header values).
func RegisterAll(v any) {
	switch n := v.(type) {
	case map[string]any:
		for _, c := range n {
			RegisterAll(c)
		}
	case []any:
		for _, c := range n {
			RegisterAll(c)
		}
	case string:
		if len(n) >= aicmd.MinScrubLength && !redact.IsReference(n) {
			aicmd.RegisterSecret(n)
		}
	}
}
