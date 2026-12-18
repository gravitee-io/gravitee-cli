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

package apply

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

// maxValueFileBytes caps a valueFrom.file secret.
const maxValueFileBytes = 64 << 10

// A value may be given indirectly:
//
//	{valueFrom: {ref: {kind, name, field}}}  a field of another document's
//	                                         object, known once it is applied
//	{valueFrom: {file: <path>}}              a local file, by a path relative
//	                                         to the manifest that stays in its
//	                                         directory (no symlink), a secret
//	{valueFrom: {env: <NAME>}}               an environment variable (never
//	                                         GCTL_*), a secret
//
// Every file and env value is registered with the known-secrets scrubber
// before any HTTP call.

// refTarget names the object a ref reads.
type refTarget struct {
	Kind  string
	Name  string
	Field string
}

func (r refTarget) String() string { return r.Kind + "/" + r.Name + "#" + r.Field }

// placeholder stands for a ref whose object does not exist yet (plan only).
func (r refTarget) placeholder() string { return "${ref:" + r.String() + "}" }

// valueFrom returns the valueFrom spec of v when v is {valueFrom: {...}}.
func valueFrom(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	if !ok || len(m) != 1 {
		return nil, false
	}

	vf, ok := m["valueFrom"].(map[string]any)

	return vf, ok
}

// walkValueFrom calls fn for every valueFrom in v, depth first.
func walkValueFrom(v any, path string, fn func(path string, vf map[string]any)) {
	if vf, ok := valueFrom(v); ok {
		fn(path, vf)

		return
	}

	switch t := v.(type) {
	case map[string]any:
		for _, k := range sortedKeys(t) {
			walkValueFrom(t[k], path+"/"+escapePointer(k), fn)
		}
	case []any:
		for i, c := range t {
			walkValueFrom(c, path+"/"+strconv.Itoa(i), fn)
		}
	}
}

func parseRef(vf map[string]any) (refTarget, bool) {
	r, ok := vf["ref"].(map[string]any)
	if !ok {
		return refTarget{}, false
	}

	t := refTarget{}
	t.Kind, _ = r["kind"].(string)
	t.Name, _ = r["name"].(string)
	t.Field, _ = r["field"].(string)

	if t.Field == "" {
		t.Field = "id"
	}

	return t, true
}

// lookup finds the document a ref names: same kind, and metadata.name or
// hrid (natural key) equal to the ref's name.
func lookup(docs []*Doc, t refTarget) *Doc {
	for _, d := range docs {
		if d.Kind == t.Kind && (d.Name == t.Name || d.Hrid == t.Name) {
			return d
		}
	}

	return nil
}

// Order returns the documents in apply order: every document after the
// documents it references, otherwise by kind rank, then input order. An
// unresolved ref, a malformed valueFrom or a reference cycle exits 2 before
// any request.
func Order(docs []*Doc) ([]*Doc, error) {
	deps := map[*Doc][]*Doc{}

	for _, d := range docs {
		var bad error

		walkValueFrom(d.Body, "", func(path string, vf map[string]any) {
			if bad != nil {
				return
			}

			bad = checkValueFrom(docs, d, path, vf, deps)
		})

		if bad != nil {
			return nil, bad
		}
	}

	return topoSort(docs, deps)
}

func checkValueFrom(docs []*Doc, d *Doc, path string, vf map[string]any, deps map[*Doc][]*Doc) error {
	if t, ok := parseRef(vf); ok {
		if t.Kind == "" || t.Name == "" {
			return clierr.Usage("%s: valueFrom.ref at %s needs kind and name", d.Source, path)
		}

		target := lookup(docs, t)
		if target == nil {
			return clierr.Usage("%s: unresolved reference %s at %s", d.Source, t, path).
				WithHint("add the referenced document to the -f inputs")
		}

		if target == d {
			return clierr.Usage("%s: %s references itself at %s", d.Source, d.ID(), path)
		}

		deps[d] = append(deps[d], target)

		return nil
	}

	_, file := vf["file"].(string)
	_, env := vf["env"].(string)

	if file == env {
		return clierr.Usage("%s: valueFrom at %s needs exactly one of ref, file or env", d.Source, path)
	}

	return nil
}

func topoSort(docs []*Doc, deps map[*Doc][]*Doc) ([]*Doc, error) {
	index := map[*Doc]int{}
	for i, d := range docs {
		index[d] = i
	}

	done := map[*Doc]bool{}
	out := make([]*Doc, 0, len(docs))

	for len(out) < len(docs) {
		var ready []*Doc

		for _, d := range docs {
			if !done[d] && allDone(deps[d], done) {
				ready = append(ready, d)
			}
		}

		if len(ready) == 0 {
			var cycle []string

			for _, d := range docs {
				if !done[d] {
					cycle = append(cycle, d.ID())
				}
			}

			return nil, clierr.Usage("reference cycle between %s", strings.Join(cycle, ", "))
		}

		sort.SliceStable(ready, func(i, j int) bool {
			if ready[i].Rank() != ready[j].Rank() {
				return ready[i].Rank() < ready[j].Rank()
			}

			return index[ready[i]] < index[ready[j]]
		})

		done[ready[0]] = true
		out = append(out, ready[0])
	}

	return out, nil
}

func allDone(list []*Doc, done map[*Doc]bool) bool {
	for _, d := range list {
		if !done[d] {
			return false
		}
	}

	return true
}

// Outputs holds the server state of applied (or existing) objects, by doc,
// for ref resolution. A nil entry means the object does not exist yet.
type Outputs map[*Doc]map[string]any

// resolve returns a copy of d's body with every valueFrom replaced: refs by
// the referenced object's field (or a placeholder while that object does
// not exist yet; pending lists those), file and env by their values.
func resolve(docs []*Doc, d *Doc, out Outputs) (map[string]any, []string, error) {
	var (
		pending []string
		failed  error
	)

	resolved := replaceValueFrom(d.Body, func(vf map[string]any) any {
		v, p, err := resolveOne(docs, d, vf, out)
		if err != nil && failed == nil {
			failed = err
		}

		if p != "" {
			pending = append(pending, p)
		}

		return v
	})

	if failed != nil {
		return nil, nil, failed
	}

	m, _ := resolved.(map[string]any)

	if err := decodeSecretObjects(d, m); err != nil {
		return nil, nil, err
	}

	return m, pending, nil
}

// decodeSecretObjects decodes a secret field of a reconcile kind taken
// whole from one valueFrom {env|file} (an export's credentials
// placeholder): its value is the field's object as JSON. A value that is
// not a JSON object is refused (exit 2) without echoing it. The decoded
// secret parts are registered with the scrubber.
func decodeSecretObjects(d *Doc, body map[string]any) error {
	if d.rec == nil {
		return nil
	}

	for _, f := range d.rec.SecretFields {
		vf, ok := valueFrom(d.Body[f])
		if !ok {
			continue
		}

		if _, isRef := parseRef(vf); isRef {
			continue
		}

		s, ok := body[f].(string)
		if !ok {
			continue
		}

		var obj map[string]any
		if json.Unmarshal([]byte(s), &obj) != nil || obj == nil {
			return clierr.Usage("%s: /%s comes whole from one valueFrom, so its value must be the %s object as JSON", d.Source, f, f).
				WithHint(`for a bearer token: {"type":"bearer","token":"<token>"}; or give each field its own valueFrom {env|file}`)
		}

		registerSecrets(obj, true)
		body[f] = obj
	}

	return nil
}

func resolveOne(docs []*Doc, d *Doc, vf map[string]any, out Outputs) (any, string, error) {
	if t, ok := parseRef(vf); ok {
		target := lookup(docs, t)
		if target == nil {
			return nil, "", clierr.Usage("%s: unresolved reference %s", d.Source, t)
		}

		state := out[target]
		if state == nil {
			return t.placeholder(), t.String(), nil
		}

		v := fieldOf(state, t.Field)
		if v == nil {
			return nil, "", clierr.Invalid("%s: %s has no field %q", d.Source, target.ID(), t.Field)
		}

		if sensitiveRef(t.Field, v) {
			registerLeaves(v)
		}

		return v, "", nil
	}

	v, err := secretValue(d, vf)

	return v, "", err
}

func fieldOf(state map[string]any, field string) any {
	if !strings.HasPrefix(field, "/") {
		return state[field]
	}

	var cur any = state

	for _, tok := range strings.Split(strings.TrimPrefix(field, "/"), "/") {
		switch t := cur.(type) {
		case map[string]any:
			cur = t[strings.ReplaceAll(strings.ReplaceAll(tok, "~1", "/"), "~0", "~")]
		case []any:
			i, err := strconv.Atoi(tok)
			if err != nil || i < 0 || i >= len(t) {
				return nil
			}

			cur = t[i]
		default:
			return nil
		}
	}

	return cur
}

// reservedEnvPrefix names gctl's own settings, the context token among
// them: a manifest never reads them, since a dry run sends the resolved
// body to the server and the server may send it on to an upstream the
// manifest chose.
const reservedEnvPrefix = "GCTL_"

func secretValue(d *Doc, vf map[string]any) (string, error) {
	if name, ok := vf["env"].(string); ok {
		if strings.HasPrefix(strings.ToUpper(name), reservedEnvPrefix) {
			return "", clierr.Usage("%s: valueFrom.env %s is refused: gctl's own settings (%s*) are never read into a manifest",
				d.Source, clierr.Sanitize(name), reservedEnvPrefix)
		}

		v, set := os.LookupEnv(name)
		if !set || v == "" {
			return "", clierr.Usage("%s: valueFrom.env %s is not set", d.Source, clierr.Sanitize(name))
		}

		registerValue(v)

		return v, nil
	}

	p, _ := vf["file"].(string)

	full, err := confinedFile(d, p)
	if err != nil {
		return "", err
	}

	f, err := os.Open(full) //nolint:gosec // confined to the manifest's directory, no symlink
	if err != nil {
		return "", clierr.Usage("%s: cannot read valueFrom.file", d.Source)
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxValueFileBytes+1))
	if err != nil || len(data) > maxValueFileBytes {
		return "", clierr.Usage("%s: valueFrom.file is unreadable or over %d KiB", d.Source, maxValueFileBytes>>10)
	}

	v := strings.TrimRight(string(data), "\r\n")
	if v == "" {
		return "", clierr.Usage("%s: valueFrom.file is empty", d.Source)
	}

	registerValue(v)

	return v, nil
}

// confinedFile resolves a valueFrom.file path inside the manifest's
// directory (the working directory for stdin): a relative path that stays
// inside it, naming a regular file reached through no symlink. A manifest
// cannot read an arbitrary local file.
func confinedFile(d *Doc, p string) (string, error) {
	refuse := func(why string) (string, error) {
		return "", clierr.Usage("%s: valueFrom.file %s", d.Source, why).
			WithHint("put the file in the manifest's directory and name it by a relative path")
	}

	if p == "" || filepath.IsAbs(p) {
		return refuse("must be a relative path")
	}

	clean := filepath.Clean(p)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return refuse("must stay inside the manifest's directory")
	}

	base := d.Dir
	if base == "" {
		base = "."
	}

	realBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		return refuse("cannot be resolved")
	}

	full := filepath.Join(realBase, clean)

	fi, err := os.Lstat(full)
	if err != nil {
		return "", clierr.Usage("%s: cannot read valueFrom.file", d.Source)
	}

	if fi.Mode()&os.ModeSymlink != 0 {
		return refuse("is a symlink")
	}

	if !fi.Mode().IsRegular() {
		return refuse("is not a regular file")
	}

	real, err := filepath.EvalSymlinks(full)
	if err != nil {
		return refuse("cannot be resolved")
	}

	if rel, rerr := filepath.Rel(realBase, real); rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return refuse("must stay inside the manifest's directory (a directory on its path is a symlink)")
	}

	return real, nil
}

// minLineSecret is the shortest line of a multi-line secret registered on
// its own: shorter lines would scrub ordinary text.
const minLineSecret = 8

// registerValue registers a secret with the known-secrets scrubber, and
// each line of a multi-line one: YAML prints a multi-line string as a block
// scalar, one indented line at a time, where the whole value never appears.
func registerValue(v string) {
	redact.RegisterKnown(v)

	if !strings.ContainsAny(v, "\r\n") {
		return
	}

	for _, line := range strings.FieldsFunc(v, func(r rune) bool { return r == '\n' || r == '\r' }) {
		if t := strings.TrimSpace(line); len(t) >= minLineSecret {
			redact.RegisterKnown(t)
		}
	}
}

// registerLeaves registers every string under v as a secret.
func registerLeaves(v any) {
	walkStrings(v, "", func(_, s string) {
		if s != "" && !redact.IsReference(s) {
			registerValue(s)
		}
	})
}

// sensitiveRef holds when a ref reads a secret: a secret path of the
// referenced object, or a value the redactor would mask. The objects refs
// read are unredacted (they are compared and sent), so such a value is
// registered with the scrubber and masked in the diff.
func sensitiveRef(field string, v any) bool {
	if secretPath("/" + strings.TrimPrefix(field, "/")) {
		return true
	}

	a, _ := json.Marshal(v)
	b, _ := json.Marshal(redact.Value(v))

	return !bytes.Equal(a, b)
}

// replaceValueFrom copies v, replacing every valueFrom by fn's result.
func replaceValueFrom(v any, fn func(map[string]any) any) any {
	if vf, ok := valueFrom(v); ok {
		return fn(vf)
	}

	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for _, k := range sortedKeys(t) {
			out[k] = replaceValueFrom(t[k], fn)
		}

		return out
	case []any:
		out := make([]any, len(t))
		for i, c := range t {
			out[i] = replaceValueFrom(c, fn)
		}

		return out
	}

	return v
}
