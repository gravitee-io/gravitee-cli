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
	"bytes"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// kv is one key/value pair of a YAML mapping.
type kv struct {
	key string
	k   *yaml.Node
	v   *yaml.Node
}

// pairs returns the pairs of a mapping (nil for anything else).
func pairs(m *yaml.Node) []kv {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}

	out := make([]kv, 0, len(m.Content)/2)
	for i := 0; i+1 < len(m.Content); i += 2 {
		out = append(out, kv{key: m.Content[i].Value, k: m.Content[i], v: resolve(m.Content[i+1])})
	}

	return out
}

// resolve follows a YAML alias to its anchor.
func resolve(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}

	return n
}

// get returns the value of a key in a mapping.
func get(m *yaml.Node, key string) *yaml.Node {
	for _, p := range pairs(m) {
		if p.key == key {
			return p.v
		}
	}

	return nil
}

// getPath walks a dotted path of mapping keys.
func getPath(m *yaml.Node, path ...string) *yaml.Node {
	for _, k := range path {
		m = get(m, k)
		if m == nil {
			return nil
		}
	}

	return m
}

// scalar returns a scalar's value, "" for anything else.
func scalar(n *yaml.Node) string {
	n = resolve(n)
	if n == nil || n.Kind != yaml.ScalarNode {
		return ""
	}

	return n.Value
}

// items returns the items of a sequence.
func items(n *yaml.Node) []*yaml.Node {
	n = resolve(n)
	if n == nil || n.Kind != yaml.SequenceNode {
		return nil
	}

	out := make([]*yaml.Node, 0, len(n.Content))
	for _, c := range n.Content {
		out = append(out, resolve(c))
	}

	return out
}

var yamlLineRE = regexp.MustCompile(`line (\d+)`)

// errEmpty is returned for a file with no YAML document.
var errEmpty = errors.New("the file holds no YAML document")

// parseYAML parses the first document. On failure it returns the line the
// parser named (0 when none).
func parseYAML(data []byte) (*yaml.Node, int, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))

	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, 0, errEmpty
		}

		line := 0
		if m := yamlLineRE.FindStringSubmatch(err.Error()); m != nil {
			line, _ = strconv.Atoi(m[1])
		}

		return nil, line, errors.New(strings.TrimPrefix(err.Error(), "yaml: "))
	}

	root := documentRoot(&doc)
	if root == nil {
		return nil, 0, errEmpty
	}

	return resolve(root), 0, nil
}

// envVar is one environment variable of a component.
type envVar struct {
	name  string
	value string
	set   bool // a value is given (K=V or a map value), not only a name
	line  int
}

// composeEnv reads a service's environment (list or map form).
func composeEnv(svc *yaml.Node) []envVar {
	env := get(svc, "environment")

	var out []envVar

	for _, it := range items(env) {
		name, value, set := strings.Cut(it.Value, "=")
		out = append(out, envVar{name: strings.TrimSpace(name), value: value, set: set, line: it.Line})
	}

	for _, p := range pairs(env) {
		out = append(out, envVar{name: p.key, value: p.v.Value, set: p.v.Tag != "!!null", line: p.k.Line})
	}

	return out
}

// helmEnv reads a component's env list ([{name, value}]) of a values file.
func helmEnv(comp *yaml.Node) []envVar {
	var out []envVar

	for _, it := range items(get(comp, "env")) {
		name := get(it, "name")
		if name == nil {
			continue
		}

		v := get(it, "value")
		out = append(out, envVar{name: name.Value, value: scalar(v), set: v != nil, line: name.Line})
	}

	return out
}

// lookupEnv finds a variable by name, case-insensitively.
func lookupEnv(env []envVar, name string) (envVar, bool) {
	for _, e := range env {
		if strings.EqualFold(e.name, name) {
			return e, true
		}
	}

	return envVar{}, false
}
