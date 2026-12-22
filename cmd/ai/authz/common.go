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

package authz

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/redact"
)

// authzBase is how plans show the authz module base ({GAMMA}/modules/authz).
const authzBase = "{AUTHZ}"

// maxInputBytes caps a -f or --text-file input.
const maxInputBytes = 10 << 20

// planPath renders a plan item path: literal segments as given, ids
// (marked with a leading "=") escaped as one segment. Paths carry ids only.
func planPath(segs ...string) string {
	var b strings.Builder

	b.WriteString(authzBase)

	for _, s := range segs {
		b.WriteByte('/')

		if id, ok := strings.CutPrefix(s, "="); ok {
			b.WriteString(url.PathEscape(id))
		} else {
			b.WriteString(s)
		}
	}

	return b.String()
}

// newPlan starts a plan for the running leaf.
func newPlan(f *factory.Factory, cmd *cobra.Command, tier string) *aicmd.Plan {
	return aicmd.NewPlan(cmdmeta.RelPath(cmd), tier, aicmd.TargetOf(f))
}

// write marks a write leaf with its max tier and the confirm flags.
func write(cmd *cobra.Command, opts *aicmd.ConfirmOpts, maxTier string) *cobra.Command {
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, maxTier)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)
	aicmd.AddConfirmFlags(cmd, opts)

	return cmd
}

// dangerous marks a dangerous leaf and its confirm flags.
func dangerous(cmd *cobra.Command, opts *aicmd.ConfirmOpts) *cobra.Command {
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)
	aicmd.AddConfirmFlags(cmd, opts)

	return cmd
}

// unitOnly marks a leaf whose confirmed write is never sent by the live e2e
// suite (an environment-wide singleton): its verified-on stays
// unit-only until a scratch stack proves it.
func unitOnly(cmd *cobra.Command) *cobra.Command {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}

	cmd.Annotations[cmdmeta.KeyVerifiedOn] = "unit-only"

	return cmd
}

// read marks a read leaf.
func read(cmd *cobra.Command) *cobra.Command {
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// decodeAny decodes JSON keeping numbers exact.
func decodeAny(raw []byte) (any, error) {
	var v any

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()

	if err := dec.Decode(&v); err != nil {
		return nil, clierr.New(clierr.CodeError, "failed to parse the server response").WithCause(err)
	}

	return v, nil
}

// object decodes a JSON object; a non-object becomes an empty map.
func object(raw []byte) map[string]any {
	v, err := decodeAny(raw)
	if err != nil {
		return map[string]any{}
	}

	m, _ := v.(map[string]any)
	if m == nil {
		return map[string]any{}
	}

	return m
}

// str returns a top-level string field of a decoded object.
func str(m map[string]any, key string) string {
	s, _ := m[key].(string)

	return s
}

// printDoc prints one (redacted) server document: JSON or YAML, the value
// of idKey for -o id (only when it is safe to print raw), and JSON for table.
func printDoc(f *factory.Factory, raw []byte, idKey string) error {
	p := aicmd.NewPrinter(f)

	if p.Format() == printer.FormatID {
		if idKey == "" {
			return clierr.Usage("-o id is not supported here: the output has no id").WithHint("use -o table, json or yaml")
		}

		return printID(f, str(object(raw), idKey))
	}

	v, err := decodeAny(raw)
	if err != nil {
		return err
	}

	return p.Value(v)
}

// printValue prints a gctl-built document.
func printValue(f *factory.Factory, v any) error {
	if aicmd.NewPrinter(f).Format() == printer.FormatID {
		return clierr.Usage("-o id is not supported here: the output has no id").WithHint("use -o table, json or yaml")
	}

	return aicmd.NewPrinter(f).Value(v)
}

func printID(f *factory.Factory, id string) error {
	if f.Quiet {
		return nil
	}

	if client.ValidatePrintableID(id) != nil {
		aicmd.NewPrinter(f).Warn("the id is unsafe to print")

		return nil
	}

	_, err := f.IOStreams.Out.Write([]byte(id + "\n"))

	return err
}

// printPage prints a list envelope. idKey names the field -o id prints
// (entities print their entityId, which is what every entity command takes).
func printPage(f *factory.Factory, page gamma.Page, idKey string, cols []aicmd.Column) error {
	items := page.Items

	if idKey != "id" && aicmd.NewPrinter(f).Format() == printer.FormatID {
		items = make([]json.RawMessage, 0, len(page.Items))

		for _, raw := range page.Items {
			id, _ := json.Marshal(map[string]string{"id": str(object(raw), idKey)})
			items = append(items, id)
		}
	}

	env := aicmd.NewListEnvelope(items, page.Page, page.PerPage, page.TotalCount, page.Truncated)

	return aicmd.PrintList(f, env, cols)
}

// col is a table column over a top-level field.
func col(name, key string) aicmd.Column {
	return aicmd.Column{Name: name, Value: func(item map[string]any) string { return aicmd.Field(item, key) }}
}

// countCol prints the length of an array field.
func countCol(name, key string) aicmd.Column {
	return aicmd.Column{Name: name, Value: func(item map[string]any) string {
		if l, ok := item[key].([]any); ok {
			return fmt.Sprint(len(l))
		}

		return ""
	}}
}

// joinCol joins a string array field.
func joinCol(name, key string) aicmd.Column {
	return aicmd.Column{Name: name, Value: func(item map[string]any) string {
		l, _ := item[key].([]any)

		parts := make([]string, 0, len(l))
		for _, v := range l {
			parts = append(parts, fmt.Sprint(v))
		}

		return strings.Join(parts, ",")
	}}
}

// pageOpts converts validated paging flags.
func pageOpts(o aicmd.PageOpts) (gamma.ListOpts, error) {
	if err := o.Validate(); err != nil {
		return gamma.ListOpts{}, err
	}

	return gamma.ListOpts{Page: o.Page, PerPage: o.PerPage, All: o.All}, nil
}

// readInput reads a -f or --text-file argument ("-" is stdin). Errors are
// usage errors and never quote the content.
func readInput(f *factory.Factory, path, flag string) ([]byte, error) {
	var (
		data []byte
		err  error
	)

	if path == "-" {
		data, err = io.ReadAll(io.LimitReader(f.IOStreams.In, maxInputBytes+1))
	} else {
		data, err = readRegularFile(filepath.Clean(path))
	}

	if err != nil {
		return nil, clierr.Usage("cannot read %s %q", flag, clierr.Sanitize(path)).WithCause(err)
	}

	if len(data) > maxInputBytes {
		return nil, clierr.Usage("%s %q is larger than 10 MiB", flag, clierr.Sanitize(path))
	}

	return data, nil
}

// errNotRegular refuses a FIFO, device or directory as an input file.
var errNotRegular = errors.New("not a regular file")

// readRegularFile reads at most maxInputBytes+1 bytes of a regular file. A
// FIFO or device (/dev/zero) is refused before it is opened, so it can
// neither block nor exhaust memory.
func readRegularFile(path string) ([]byte, error) {
	if st, err := os.Stat(path); err != nil {
		return nil, err
	} else if !st.Mode().IsRegular() {
		return nil, errNotRegular
	}

	fh, err := os.Open(path)
	if err != nil {
		return nil, err
	}

	defer func() { _ = fh.Close() }()

	if st, err := fh.Stat(); err != nil || !st.Mode().IsRegular() {
		return nil, errNotRegular
	}

	return io.ReadAll(io.LimitReader(fh, maxInputBytes+1))
}

// readJSON reads a -f file as JSON and registers every value under a secret
// key as a known secret, so an echo of it is scrubbed.
func readJSON(f *factory.Factory, path string) (json.RawMessage, error) {
	data, err := readInput(f, path, "-f")
	if err != nil {
		return nil, err
	}

	v, err := decodeAny(data)
	if err != nil {
		return nil, clierr.Usage("-f %q is not valid JSON", clierr.Sanitize(path))
	}

	if err := rejectMasked(v, "-f "+fmt.Sprintf("%q", clierr.Sanitize(path))); err != nil {
		return nil, err
	}

	registerSecrets(v, false)

	return data, nil
}

// rejectMasked refuses input that still holds the redaction mask anywhere:
// gctl output is redacted, so a body built from `get -o json` would write
// "********" over the stored secret. Only the JSON paths are named, never
// the values.
func rejectMasked(v any, what string) error {
	var paths []string

	var walk func(path string, n any)

	walk = func(path string, n any) {
		switch x := n.(type) {
		case map[string]any:
			for k, c := range x {
				walk(path+"/"+k, c)
			}
		case []any:
			for i, c := range x {
				walk(fmt.Sprintf("%s/%d", path, i), c)
			}
		case string:
			if redact.ContainsMask(x) {
				if path == "" {
					path = "/"
				}

				paths = append(paths, path)
			}
		}
	}

	walk("", v)

	if len(paths) == 0 {
		return nil
	}

	sort.Strings(paths)

	if len(paths) > 5 {
		paths = append(paths[:5], "…")
	}

	return clierr.Usage("%s still holds the redaction mask at %s: gctl output is redacted, so the stored secret would be overwritten",
		what, clierr.Sanitize(strings.Join(paths, ", "))).
		WithHint("put the real value back (or drop the field to keep the stored one), then run the command again")
}

// readJSONObject reads a -f file that must hold one JSON object.
func readJSONObject(f *factory.Factory, path string) (map[string]any, error) {
	raw, err := readJSON(f, path)
	if err != nil {
		return nil, err
	}

	m, ok := mustDecode(raw).(map[string]any)
	if !ok {
		return nil, clierr.Usage("-f %q must hold a JSON object", clierr.Sanitize(path))
	}

	return m, nil
}

func mustDecode(raw []byte) any {
	v, _ := decodeAny(raw)

	return v
}

// registerSecrets walks a decoded document and registers every string under
// a secret key (at any depth) with the known-secrets scrubber.
func registerSecrets(v any, underSecret bool) {
	switch n := v.(type) {
	case map[string]any:
		for k, child := range n {
			registerSecrets(child, underSecret || redact.IsSecretKey(k))
		}
	case []any:
		for _, child := range n {
			registerSecrets(child, underSecret)
		}
	case string:
		if underSecret && len(n) >= aicmd.MinScrubLength {
			aicmd.RegisterSecret(n)
		}
	}
}

// serverText cleans untrusted server text for stdout the way clierr cleans
// error.serverMessage: value-pattern redaction and the known-secrets
// scrub around sanitising, then the MaxServerMessage cap with a cut secret
// prefix masked.
func serverText(s string) string {
	clean := redact.ScrubKnownString(redact.String(redact.Sanitize(redact.ScrubKnownString(redact.String(s)))))
	clean = redact.MaskKnownPrefixes(clean)

	return redact.MaskTrailingKnownPrefix(redact.Truncate(clean, clierr.MaxServerMessage), clierr.MaxServerMessage)
}

// hintID returns id for a suggested command line when it is safe to paste
// raw (client.ValidatePrintableID: no quotes, spaces or shell characters),
// else the placeholder (hints never carry arbitrary text).
func hintID(id, placeholder string) string {
	if client.ValidatePrintableID(id) == nil {
		return id
	}

	return placeholder
}

// isNotFound reports a 404 from the server (or a gctl-side not-found).
func isNotFound(err error) bool {
	var apiErr *client.APIError
	if errors.As(err, &apiErr) {
		return apiErr.Status == http.StatusNotFound
	}

	if e, ok := clierr.As(err); ok {
		return e.Code == clierr.CodeNotFound
	}

	return false
}

// readBackMismatch is the exit-6 error of a read-back that differs from the
// intended state.
func readBackMismatch(what, want, got string) error {
	return clierr.Conflict("read-back mismatch: %s is %q after the call, want %q", what, clierr.Sanitize(got), want).
		WithHint("another change may have raced this one; re-read the object and retry")
}

// refRE is a GAPL entity reference: Type::"id" (Type may be namespaced).
var refRE = regexp.MustCompile(`^[_a-zA-Z][_a-zA-Z0-9]*(?:::[_a-zA-Z][_a-zA-Z0-9]*)*::"(?:[^"\\]|\\.)+"$`)

// emptyRefRE is a reference with an empty id: Type::"".
var emptyRefRE = regexp.MustCompile(`^[_a-zA-Z][_a-zA-Z0-9]*(?:::[_a-zA-Z][_a-zA-Z0-9]*)*::""$`)

// parsePrincipalRef is parseRef that also takes an empty id (User::""): an
// API-key or keyless caller has no subject, and the PEP sends the principal
// with an empty id, so a check for that caller needs it.
func parsePrincipalRef(ref string) (gamma.AuthzEntityRef, error) {
	if emptyRefRE.MatchString(ref) {
		return gamma.AuthzEntityRef{EntityType: strings.TrimSuffix(ref, `::""`)}, nil
	}

	return parseRef("principal", ref)
}

// parseRef splits Type::"id".
func parseRef(flag, ref string) (gamma.AuthzEntityRef, error) {
	if !refRE.MatchString(ref) {
		return gamma.AuthzEntityRef{}, clierr.Usage("invalid %s %q: want Type::\"id\"", flag, clierr.Sanitize(ref)).
			WithHint(`for example --` + flag + ` 'MCPServer::"mcp.github"'`)
	}

	// A type name never holds a quote, so the first ::" ends it.
	i := strings.Index(ref, `::"`)

	id := strings.ReplaceAll(strings.ReplaceAll(ref[i+3:len(ref)-1], `\"`, `"`), `\\`, `\`)

	return gamma.AuthzEntityRef{EntityType: ref[:i], EntityID: id}, nil
}

// sortedKeys returns the keys of m in order.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	return keys
}

// enumFlag validates a flag value against its allowed values (upper case).
func enumFlag(flag, value string, allowed ...string) (string, error) {
	if value == "" {
		return "", nil
	}

	up := strings.ToUpper(value)
	for _, a := range allowed {
		if up == a {
			return a, nil
		}
	}

	return "", clierr.Usage("invalid --%s %q", flag, clierr.Sanitize(value)).
		WithHint("allowed values are " + strings.Join(allowed, ", "))
}

// sameJSON compares two values by their canonical JSON.
func sameJSON(a, b any) bool {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)

	return bytes.Equal(ja, jb)
}
