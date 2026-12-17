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

package deploy

import (
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/redact"
)

// Change operations of a diff.
const (
	OpAdded   = "added"
	OpRemoved = "removed"
	OpChanged = "changed"
)

// masked replaces a secret value in a diff.
const masked = "[masked]"

// Change is one difference between a file and a documented template.
type Change struct {
	Op   string `json:"op"`
	Path string `json:"path"`
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`
	Line int    `json:"line,omitempty"`
}

// norm is a YAML value normalised for comparison: mappings by key, Compose
// environment lists as name → value, lists of {name: …} objects by name,
// lists of scalars as sets.
type norm struct {
	children map[string]*norm
	value    string
	line     int
	scalar   bool
	secret   bool
}

// Diff compares a file with a documented template. Paths are dotted;
// list members appear as path[value] (sets) or path[name] (named items).
func Diff(template, file []byte) ([]Change, error) {
	base, _, err := parseYAML(template)
	if err != nil {
		return nil, fmt.Errorf("template: %w", err)
	}

	cur, line, err := parseYAML(file)
	if err != nil {
		if line > 0 {
			return nil, fmt.Errorf("line %d: %w", line, err)
		}

		return nil, err
	}

	var out []Change

	compare(normalise(base, "", false), normalise(cur, "", false), "", &out)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Path < out[j].Path })

	if out == nil {
		out = []Change{}
	}

	return out, nil
}

func normalise(n *yaml.Node, key string, secret bool) *norm {
	n = resolve(n)
	secret = secret || (key != "" && redact.IsSecretKey(key))

	switch {
	case n == nil:
		return &norm{scalar: true, secret: secret}
	case n.Kind == yaml.MappingNode:
		out := &norm{children: map[string]*norm{}, line: n.Line, secret: secret}
		for _, p := range pairs(n) {
			out.children[p.key] = normalise(p.v, p.key, secret)
		}

		return out
	case n.Kind == yaml.SequenceNode:
		return normaliseList(n, key, secret)
	default:
		return &norm{scalar: true, value: n.Value, line: n.Line, secret: secret}
	}
}

func normaliseList(n *yaml.Node, key string, secret bool) *norm {
	out := &norm{children: map[string]*norm{}, line: n.Line, secret: secret}

	for i, it := range items(n) {
		switch {
		case key == "environment" && it.Kind == yaml.ScalarNode:
			name, value, _ := strings.Cut(it.Value, "=")
			out.children[name] = &norm{scalar: true, value: value, line: it.Line, secret: secret || redact.IsSecretKey(name)}
		case it.Kind == yaml.MappingNode && scalar(get(it, "name")) != "":
			name := scalar(get(it, "name"))
			out.children["["+name+"]"] = normalise(it, "", secret || redact.IsSecretKey(name))
		case it.Kind == yaml.ScalarNode:
			label := userinfoRE.ReplaceAllString(it.Value, "://"+masked+"@")
			if secret {
				label = fmt.Sprintf("%s#%d", masked, i)
			}

			out.children["["+label+"]"] = &norm{scalar: true, value: "", line: it.Line, secret: secret}
		default:
			out.children[fmt.Sprintf("[%d]", i)] = normalise(it, "", secret)
		}
	}

	return out
}

func compare(a, b *norm, path string, out *[]Change) {
	switch {
	case a.scalar && b.scalar:
		if a.value != b.value {
			*out = append(*out, Change{Op: OpChanged, Path: path, From: show(a), To: show(b), Line: b.line})
		}
	case a.scalar != b.scalar:
		*out = append(*out, Change{Op: OpChanged, Path: path, From: show(a), To: show(b), Line: b.line})
	default:
		for _, k := range sortedKeys(a.children, b.children) {
			ca, inA := a.children[k]
			cb, inB := b.children[k]
			p := childPath(path, k)

			switch {
			case !inB:
				*out = append(*out, Change{Op: OpRemoved, Path: p, From: show(ca)})
			case !inA:
				*out = append(*out, Change{Op: OpAdded, Path: p, To: show(cb), Line: cb.line})
			default:
				compare(ca, cb, p, out)
			}
		}
	}
}

func childPath(path, k string) string {
	if strings.HasPrefix(k, "[") || path == "" {
		return path + k
	}

	return path + "." + k
}

func sortedKeys(a, b map[string]*norm) []string {
	seen := map[string]bool{}

	var keys []string

	for _, m := range []map[string]*norm{a, b} {
		for k := range m {
			if !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
	}

	sort.Strings(keys)

	return keys
}

// show renders a value for a change: scalars as is (masked under a secret
// key, user info of a URI masked), structures as {…} / […].
func show(n *norm) string {
	if !n.scalar {
		return "{…}"
	}

	if n.value != "" && n.secret {
		return masked
	}

	v := userinfoRE.ReplaceAllString(n.value, "://"+masked+"@")
	if len(v) > 160 {
		v = v[:157] + "..."
	}

	return v
}
