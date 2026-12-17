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

// Package mcpcli holds the helpers shared by the WP3 command groups
// (mcp-proxy, mcp-studio, mcp-server, workflow-tool, api-tool): reading -f
// documents, registering the secrets they carry (SEC-03), refusing masked
// values, read-back checks and the plan/confirm/print flow of a write leaf.
// It may import factory; it never touches f.Client.
package mcpcli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/redact"
)

// MaxFileBytes caps a -f document.
const MaxFileBytes = 5 << 20

// AIM is the display prefix of AIM routes in plans ({GAMMA}/modules/aim).
const AIM = "{AIM}"

// V2 is the display prefix of management v2 routes in plans.
const V2 = "{V2}"

// extraSecretKeys are request keys whose values are credentials although the
// generic key rule does not name them (catalog MCP server extensions).
var extraSecretKeys = map[string]bool{
	"authheadervalue": true, "oauthclientsecret": true, "token": true, "apikey": true,
	"password": true, "clientsecret": true,
}

// ReadDocument reads a JSON or YAML document from path (at most
// MaxFileBytes) and returns it as JSON. Every secret it carries is
// registered with the known-secrets scrubber before any HTTP call (SEC-03).
func ReadDocument(path string) (json.RawMessage, error) {
	if path == "" {
		return nil, clierr.Usage("a file is required: pass -f <file>")
	}

	f, err := os.Open(path) //nolint:gosec // the user names the file to read
	if err != nil {
		return nil, clierr.Usage("cannot read %q", clierr.Sanitize(path)).WithCause(err)
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		return nil, clierr.Usage("cannot read %q", clierr.Sanitize(path)).WithCause(err)
	}

	if len(data) > MaxFileBytes {
		return nil, clierr.Usage("%q is larger than %d bytes", clierr.Sanitize(path), MaxFileBytes)
	}

	return ParseDocument(data)
}

// ParseDocument converts JSON or YAML to JSON and registers its secrets.
func ParseDocument(data []byte) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, clierr.Usage("the document is empty")
	}

	var doc any

	if trimmed[0] == '{' || trimmed[0] == '[' {
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.UseNumber()

		if err := dec.Decode(&doc); err != nil {
			return nil, clierr.Usage("the document is not valid JSON: %s", clierr.Sanitize(err.Error()))
		}
	} else if err := yaml.Unmarshal(trimmed, &doc); err != nil {
		return nil, clierr.Usage("the document is neither JSON nor YAML")
	}

	out, err := json.Marshal(doc)
	if err != nil {
		return nil, clierr.Usage("the document cannot be converted to JSON (YAML maps need string keys)")
	}

	RegisterSecrets(doc)

	return out, nil
}

// RegisterSecrets registers every string held under a secret key, at any
// depth, so a server that echoes it back is scrubbed from both streams.
func RegisterSecrets(doc any) {
	var walk func(v any, secret bool)

	walk = func(v any, secret bool) {
		switch n := v.(type) {
		case map[string]any:
			for k, c := range n {
				walk(c, secret || redact.IsSecretKey(k) || extraSecretKeys[redact.NormalizeKey(k)])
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

	walk(doc, false)
}

// RejectMasked refuses a document that still holds the redaction mask: an
// exported definition must get its secrets back before it is sent, or the
// server would store "********" as the credential.
func RejectMasked(raw json.RawMessage, what string) error {
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return clierr.Usage("the %s is not valid JSON", what)
	}

	paths := MaskedPaths(doc)
	if len(paths) == 0 {
		return nil
	}

	return clierr.Usage("the %s still holds %d masked value(s) (%s): exports are redacted", what, len(paths),
		clierr.Sanitize(strings.Join(firstPaths(paths), ", "))).
		WithHint("put the real secret back in the file (or a secret:// or EL reference), then run the command again")
}

// MaskedPaths lists, sorted, the JSON paths ("/a/0/b") of every string that
// holds the redaction mask, at any depth, through objects and arrays.
func MaskedPaths(doc any) []string {
	var paths []string

	var walk func(path string, v any)

	walk = func(path string, v any) {
		switch n := v.(type) {
		case map[string]any:
			for k, c := range n {
				walk(path+"/"+k, c)
			}
		case []any:
			for i, c := range n {
				walk(fmt.Sprintf("%s/%d", path, i), c)
			}
		case string:
			if redact.ContainsMask(n) {
				paths = append(paths, path)
			}
		}
	}

	walk("", doc)
	sort.Strings(paths)

	return paths
}

func firstPaths(paths []string) []string {
	if len(paths) > 5 {
		return paths[:5]
	}

	return paths
}

// RefuseMaskedMerge refuses (exit 2, before any request) a request body that
// was built from a redacted read-back and still carries the mask: sending it
// would overwrite the stored value with "********". keys names the file keys
// that would have to be re-supplied in full.
func RefuseMaskedMerge(body any, keys string) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return clierr.Usage("the request body cannot be encoded")
	}

	var doc any
	if err = json.Unmarshal(raw, &doc); err != nil {
		return clierr.Usage("the request body cannot be encoded")
	}

	paths := MaskedPaths(doc)
	if len(paths) == 0 {
		return nil
	}

	return clierr.Usage("the current object reads back masked at %d place(s) (%s): the update would store the mask",
		len(paths), clierr.Sanitize(strings.Join(firstPaths(paths), ", "))).
		WithHint("put the full value of " + keys + " that holds them in the file, so nothing is rebuilt from the redacted read")
}

// HasSecretKey reports whether a decoded document sets a value under a
// credential key (the redaction key rule or a catalog extension key).
func HasSecretKey(doc any) bool {
	found := false

	var walk func(v any)

	walk = func(v any) {
		switch n := v.(type) {
		case map[string]any:
			for k, c := range n {
				if redact.IsSecretKey(k) || extraSecretKeys[redact.NormalizeKey(k)] {
					found = true
				}

				walk(c)
			}
		case []any:
			for _, c := range n {
				walk(c)
			}
		}
	}

	walk(doc)

	return found
}

// Endpoint renders a URL for a plan: scheme, host and path only. Userinfo,
// query and fragment are dropped (they can carry credentials); a value that
// does not parse as an absolute URL is shown as "(unparsable URL)".
func Endpoint(raw string) string {
	if raw == "" {
		return "(none)"
	}

	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "(unparsable URL)"
	}

	return u.Scheme + "://" + u.Host + u.EscapedPath()
}

// Host is the host[:port] of a URL, or "(unparsable URL)".
func Host(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "(unparsable URL)"
	}

	return u.Host
}

// AuthTypeNone is the upstream auth type of an endpoint that stores none.
const AuthTypeNone = "none"

// AuthType is the upstream auth type an endpoint configuration stores, as a
// read-back compares it: an absent upstreamAuth (or one without a type) is
// "none", because AIM 4.14.3 stores no upstreamAuth object for {type: none}
// on a proxy or a studio server (spike 9013794b).
func AuthType(upstreamAuth map[string]any) string {
	if t := Str(upstreamAuth, "type"); t != "" {
		return t
	}

	return AuthTypeNone
}

// ProxyAuthType is the auth type a PROXY-mode connection stores for the
// requested one: AIM 4.14.3 answers 200 to {type: passthrough} on a proxy
// connection and stores no upstreamAuth, the same as none (spike
// WP3-COMPL-3, product gap PG-WP3-10: the request is accepted and silently
// stored as none).
func ProxyAuthType(requested string) string {
	if requested == "" || requested == "passthrough" {
		return AuthTypeNone
	}

	return requested
}

// Transition renders "old -> new", or "new (unchanged)" when they are equal.
func Transition(label, old, next string) string {
	if old == next {
		return label + ": " + next + " (unchanged)"
	}

	return label + ": " + old + " -> " + next
}

// DeploymentStateNote is the SEC-06 note of a plan that redeploys: the
// current state, and the warning that pending changes go out with it.
func DeploymentStateNote(state string) string {
	note := "current deploymentState: " + state
	if state != "DEPLOYED" {
		note += " (pending changes will be deployed with this one)"
	}

	return note
}

// KeylessNote is the plan note of a write escalated to dangerous because it
// creates keyless access (07 T7).
const KeylessNote = "escalated to dangerous: a KEYLESS plan lets any caller that reaches the gateway use it"

// HasKeylessPlan reports whether a document's top-level "plans" (or the
// "data" of a v2 plan list) holds a plan with keyless security, in the AIM
// (KEYLESS) or the management v2 (KEY_LESS) spelling. Closed plans are
// ignored.
func HasKeylessPlan(doc map[string]any) bool {
	for _, key := range []string{"plans", "data"} {
		plans, _ := doc[key].([]any)
		for _, p := range plans {
			m, ok := p.(map[string]any)
			if !ok || strings.EqualFold(Str(m, "status"), "CLOSED") {
				continue
			}

			t := strings.ToUpper(strings.ReplaceAll(Str(m, "security", "type"), "_", ""))
			if t == "" {
				t = strings.ToUpper(strings.ReplaceAll(Str(m, "security"), "_", ""))
			}

			if t == "KEYLESS" {
				return true
			}
		}
	}

	return false
}

// ReadStdinSecret reads one secret line from stdin, refuses an empty one
// and registers it with the scrubber (P1b-5: secrets never travel as flag
// values).
func ReadStdinSecret(f *factory.Factory, flag string) (string, error) {
	r := bufio.NewReader(io.LimitReader(f.IOStreams.In, 64<<10))

	line, err := r.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", clierr.Usage("cannot read --%s from stdin", flag)
	}

	line = strings.TrimRight(line, "\r\n")
	if strings.TrimSpace(line) == "" {
		return "", clierr.Usage("--%s: stdin is empty", flag)
	}

	aicmd.RegisterSecret(line)

	return line, nil
}

// Object decodes a redacted JSON object, keeping numbers exact.
func Object(data []byte) map[string]any {
	m := map[string]any{}

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	_ = dec.Decode(&m)

	return m
}

// Str returns the string at a key path of a decoded object, or "".
func Str(m map[string]any, keys ...string) string {
	var cur any = m

	for _, k := range keys {
		obj, ok := cur.(map[string]any)
		if !ok {
			return ""
		}

		cur = obj[k]
	}

	switch v := cur.(type) {
	case string:
		return v
	case json.Number, bool:
		return fmt.Sprint(v)
	default:
		return ""
	}
}

// Bool returns the boolean at a key of a decoded object.
func Bool(m map[string]any, key string) bool {
	b, _ := m[key].(bool)

	return b
}

// Int returns the integer at a key of a decoded object, or 0.
func Int(m map[string]any, key string) int {
	if n, ok := m[key].(json.Number); ok {
		i, _ := n.Int64()

		return int(i)
	}

	return 0
}

// IsNotFound reports a 404 from the server.
func IsNotFound(err error) bool {
	var apiErr *client.APIError

	return errors.As(err, &apiErr) && apiErr.Status == 404
}

// HintID returns id for a suggested command line when it is safe to paste
// raw (client.ValidatePrintableID: no quotes, spaces or shell characters),
// else the placeholder: hints never carry arbitrary server text (SEC-10).
func HintID(id, placeholder string) string {
	if client.ValidatePrintableID(id) == nil {
		return id
	}

	return placeholder
}

// ReadbackMismatch is the exit-6 error of a write whose read-back does not
// show the intended state (05 §4.2 read-back class).
func ReadbackMismatch(format string, args ...any) *clierr.Error {
	return clierr.Conflict("read-back mismatch: "+format, args...).
		WithHint("the server accepted the request but the object does not show the change; inspect it with the get command")
}

// ExpectGone checks the read-back GET after a delete: 404 is success.
func ExpectGone(err error, what string) error {
	if err == nil {
		return ReadbackMismatch("%s still exists after the delete", what)
	}

	if IsNotFound(err) {
		return nil
	}

	return err
}

// Path joins a display path from a prefix and segments.
func Path(prefix string, segs ...string) string {
	return prefix + "/" + strings.Join(segs, "/")
}

// Write is one planned write leaf: build the plan, confirm it (SEC-05),
// run, print.
type Write struct {
	F         *factory.Factory
	Cmd       *cobra.Command
	Opts      aicmd.ConfirmOpts
	Tier      string
	Items     []aicmd.PlanItem
	Notes     []string
	Unchanged bool // nothing to change: no request, status "unchanged"
	ID        string
}

// Plan builds the plan of w.
func (w *Write) Plan() *aicmd.Plan {
	tier := w.Tier
	if tier == "" {
		tier = cmdmeta.Tier(w.Cmd)
	}

	plan := aicmd.NewPlan(cmdmeta.RelPath(w.Cmd), tier, aicmd.TargetOf(w.F))
	for _, it := range w.Items {
		plan.Add(it)
	}

	for _, n := range w.Notes {
		plan.Note(n)
	}

	return plan
}

// Run confirms the plan and, when it may proceed, calls do and prints the
// action it returns. An unchanged write makes no request: it prints its plan
// on --dry-run and an "unchanged" action otherwise.
func (w *Write) Run(do func() (aicmd.Action, error)) error {
	plan := w.Plan()

	if w.Unchanged {
		if w.Opts.DryRun {
			plan.Note("no change: the object already has the requested state")
			_, err := aicmd.Confirm(w.F, w.Opts, plan)

			return err
		}

		target := aicmd.TargetOf(w.F)

		return aicmd.PrintAction(w.F, aicmd.Action{ID: w.ID, Status: "unchanged", Target: &target,
			Fields: map[string]any{"changed": false}})
	}

	ok, err := aicmd.Confirm(w.F, w.Opts, plan)
	if err != nil || !ok {
		return err
	}

	action, err := do()
	if err != nil {
		return err
	}

	target := aicmd.TargetOf(w.F)
	action.Target = &target

	return aicmd.PrintAction(w.F, action)
}

// AddFileFlag registers -f/--file.
func AddFileFlag(cmd *cobra.Command, path *string, usage string) {
	cmd.Flags().StringVarP(path, "file", "f", "", usage)
}

// Deploy redeploys an API and returns the observed deployment state.
func Deploy(f *factory.Factory, id, label string) (string, error) {
	if _, err := f.AI().DeployAPI(id, label); err != nil {
		return "", err
	}

	return f.AI().DeploymentState(id)
}

// DeployItem is the plan item of a redeploy.
func DeployItem(id string) aicmd.PlanItem {
	return aicmd.PlanItem{Action: "deploy", Method: "POST", Path: Path(V2, "apis", id, "deployments"), ID: id,
		Description: "redeploy the API so the gateway serves the change"}
}

// RequireMode refuses a proxy of the wrong mode with exit 8 before any write.
func RequireMode(proxy map[string]any, mode string) error {
	if got := Str(proxy, "mode"); got != mode {
		return clierr.Unsupported("this command needs an MCP proxy in %s mode, this one is %s", mode, aicmd.Cell(got)).
			WithHint("check the mode with 'gctl ai mcp-proxy get <apiId>'")
	}

	return nil
}

// Changed reports whether two JSON-able values differ.
func Changed(a, b any) bool {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)

	return !bytes.Equal(ja, jb)
}

// Row is one label/value line of a single-object table.
type Row struct {
	Label string
	Path  []string
}

// PrintObject prints one redacted server object: the object itself for json
// and yaml, its id for -o id, otherwise one sanitised "LABEL  value" line per
// row (SEC-10).
func PrintObject(f *factory.Factory, data []byte, rows []Row) error {
	p := aicmd.NewPrinter(f)

	switch p.Format() {
	case printer.FormatJSON, printer.FormatYAML:
		return p.Value(json.RawMessage(data))
	}

	obj := Object(data)

	if p.Format() == printer.FormatID {
		id := Str(obj, "id")
		if client.ValidatePrintableID(id) != nil {
			p.Warn("the id is unsafe to print")

			return nil
		}

		if f.Quiet {
			return nil
		}

		_, err := f.IOStreams.Out.Write([]byte(id + "\n"))

		return err
	}

	if f.Quiet {
		return nil
	}

	width := 0
	for _, r := range rows {
		width = max(width, len(r.Label))
	}

	var b strings.Builder

	for _, r := range rows {
		fmt.Fprintf(&b, "%-*s  %s\n", width, r.Label, aicmd.Cell(Str(obj, r.Path...)))
	}

	_, err := f.IOStreams.Out.Write([]byte(b.String()))

	return err
}

// PrintDocument prints a gctl-built or server document as JSON or YAML (the
// table form of a document is its JSON).
func PrintDocument(f *factory.Factory, v any) error {
	return aicmd.NewPrinter(f).Value(v)
}

// Written is the result of writing a document to a file: no content.
type Written struct {
	Path  string `json:"path"`
	Bytes int    `json:"bytes"`
}

// WriteFile writes a redacted document to a file with mode 0600. An existing
// file is refused unless force is set, and a symlink always is. A new file is
// created with O_EXCL (which never follows a symlink); --force writes a 0600
// temporary file in the same directory and renames it over the target, so
// the result is always 0600 and a symlink swapped in after the check is
// replaced, never followed. stdout carries only {path, bytes}.
func WriteFile(f *factory.Factory, path string, data []byte, force bool) error {
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return clierr.Usage("%q is a symbolic link: refusing to write through it", clierr.Sanitize(path))
		}

		if !force {
			return clierr.Usage("%q exists", clierr.Sanitize(path)).WithHint("pass --force to overwrite it")
		}

		if !fi.Mode().IsRegular() {
			return clierr.Usage("%q is not a regular file", clierr.Sanitize(path))
		}
	}

	pretty, err := aicmd.EncodeJSON(json.RawMessage(data))
	if err != nil {
		return err
	}

	if force {
		err = replaceFile(path, pretty)
	} else {
		err = createFile(path, pretty)
	}

	if err != nil {
		return clierr.New(clierr.CodeError, "cannot write %q", clierr.Sanitize(path)).WithCause(err)
	}

	return PrintDocument(f, Written{Path: path, Bytes: len(pretty)})
}

// createFile writes a new 0600 file; it fails when path exists (a symlink
// included).
func createFile(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // the user names the output file
	if err != nil {
		return err
	}

	_, err = file.Write(data)
	if cerr := file.Close(); err == nil {
		err = cerr
	}

	return err
}

// replaceFile writes data to a 0600 temporary file beside path and renames
// it over path (rename replaces a symlink, it does not follow it).
func replaceFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}

	name := tmp.Name()

	_, err = tmp.Write(data)
	if cerr := tmp.Chmod(0o600); err == nil {
		err = cerr
	}

	if cerr := tmp.Close(); err == nil {
		err = cerr
	}

	if err == nil {
		err = os.Rename(name, path)
	}

	if err != nil {
		_ = os.Remove(name)
	}

	return err
}
