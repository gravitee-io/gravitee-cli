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
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// KeyNode is one key of a chart's values tree. Open marks a key whose
// default is an empty map, a list or null: the chart passes it through
// whole (env, annotations, resources …), so its children are free-form.
type KeyNode struct {
	Children map[string]*KeyNode `json:"c,omitempty"`
	Open     bool                `json:"o,omitempty"`
}

// ChartKeys is the known-keys model of one official chart version: the
// keys of its values.yaml, the field names its templates read, and the
// subcharts whose values are passed through. The charts publish no
// values.schema.json, so this model is what `deploy check` validates a
// values file against.
type ChartKeys struct {
	Chart        string              `json:"chart"`
	ChartVersion string              `json:"chartVersion"`
	AppVersion   string              `json:"appVersion"`
	Subcharts    []string            `json:"subcharts"`
	Top          []string            `json:"top"`
	Names        []string            `json:"names"`
	Open         []string            `json:"open"`
	Tree         map[string]*KeyNode `json:"tree"`
	// Defaults holds a fingerprint (DefaultFingerprint) of each chart
	// default in defaultKeys, never the value: the catalogue embeds no
	// default credential (WP9-R2-04).
	Defaults map[string]string `json:"defaults"`
}

// templateFieldRE finds every field access in a chart template
// (.Values.api.env, $component.image.tag, .Chart.Name …).
var templateFieldRE = regexp.MustCompile(`\.([A-Za-z_][A-Za-z0-9_]*)`)

// valuesRefRE finds the first key under .Values in a template.
var valuesRefRE = regexp.MustCompile(`\.Values\.([A-Za-z_][A-Za-z0-9_]*)`)

// openRefRE finds a value the templates pass through whole (toYaml or a
// range over it): its children are free-form.
var openRefRE = regexp.MustCompile(`(?:toYaml\s*\(?\s*|range\s+(?:\$\w+\s*,\s*)?\$\w+\s*:=\s*\(?\s*)[.$][\w.$]*\.([A-Za-z_]\w*)`)

// passThrough are the Kubernetes maps every Gravitee chart renders whole.
var passThrough = []string{
	"annotations", "labels", "podAnnotations", "podLabels", "deploymentAnnotations", "deploymentLabels",
	"nodeSelector", "tolerations", "affinity", "resources", "env", "envFrom", "securityContext",
	"podSecurityContext", "extraVolumes", "extraVolumeMounts", "extraInitContainers", "extraContainers",
}

// defaultKeys are the top-level scalar defaults the pitfall rules compare a
// values file against (the chart's built-in admin hash and JWT secret).
var defaultKeys = []string{"adminPasswordBcrypt", "jwtSecret"}

// fingerprintPrefix marks a fingerprinted default.
const fingerprintPrefix = "sha256:"

// DefaultFingerprint is how the catalogue stores a chart default: the
// SHA-256 of the value, so a rule can recognise the default without the
// catalogue holding it.
func DefaultFingerprint(value string) string {
	sum := sha256.Sum256([]byte(value))

	return fingerprintPrefix + hex.EncodeToString(sum[:])
}

// isDefault reports whether value is the default a fingerprint was made
// from. An empty fingerprint (no catalogued default) matches nothing.
func isDefault(value, fingerprint string) bool {
	return strings.HasPrefix(fingerprint, fingerprintPrefix) && DefaultFingerprint(value) == fingerprint
}

// BuildChartKeys builds the known-keys model from a chart's values.yaml, its
// templates and its subchart names. The generator calls it; tests too.
func BuildChartKeys(chart, version, appVersion string, values []byte, templates [][]byte, subcharts []string) (*ChartKeys, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(values, &root); err != nil {
		return nil, fmt.Errorf("values.yaml of %s %s: %w", chart, version, err)
	}

	k := &ChartKeys{
		Chart: chart, ChartVersion: version, AppVersion: appVersion,
		Subcharts: append([]string{}, subcharts...),
		Tree:      map[string]*KeyNode{}, Defaults: map[string]string{},
	}
	names := map[string]bool{}
	top := map[string]bool{"global": true}
	open := map[string]bool{}

	for _, p := range passThrough {
		open[p] = true
	}

	if doc := documentRoot(&root); doc != nil && doc.Kind == yaml.MappingNode {
		k.Tree = buildTree(doc, names)
		for key := range k.Tree {
			top[key] = true
		}

		k.Defaults = scalarDefaults(doc)
	}

	for _, t := range templates {
		for _, m := range templateFieldRE.FindAllSubmatch(t, -1) {
			names[string(m[1])] = true
		}

		for _, m := range valuesRefRE.FindAllSubmatch(t, -1) {
			top[string(m[1])] = true
		}

		for _, m := range openRefRE.FindAllSubmatch(t, -1) {
			open[string(m[1])] = true
		}
	}

	for _, s := range subcharts {
		top[s] = true
	}

	k.Names, k.Top, k.Open = sortedSet(names), sortedSet(top), sortedSet(open)
	sort.Strings(k.Subcharts)

	return k, nil
}

func buildTree(n *yaml.Node, names map[string]bool) map[string]*KeyNode {
	out := map[string]*KeyNode{}

	for i := 0; i+1 < len(n.Content); i += 2 {
		key, val := n.Content[i].Value, n.Content[i+1]
		names[key] = true
		node := &KeyNode{}

		switch {
		case val.Kind == yaml.MappingNode && len(val.Content) > 0:
			node.Children = buildTree(val, names)
		case val.Kind == yaml.MappingNode, val.Kind == yaml.SequenceNode,
			val.Kind == yaml.ScalarNode && val.Tag == "!!null":
			node.Open = true
		}

		out[key] = node
	}

	return out
}

func scalarDefaults(doc *yaml.Node) map[string]string {
	out := map[string]string{}

	for i := 0; i+1 < len(doc.Content); i += 2 {
		for _, want := range defaultKeys {
			if doc.Content[i].Value == want && doc.Content[i+1].Kind == yaml.ScalarNode {
				out[want] = DefaultFingerprint(doc.Content[i+1].Value)
			}
		}
	}

	return out
}

func sortedSet(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}

	sort.Strings(out)

	return out
}

// documentRoot returns the first content node of a parsed YAML document.
func documentRoot(n *yaml.Node) *yaml.Node {
	if n == nil {
		return nil
	}

	if n.Kind == yaml.DocumentNode {
		if len(n.Content) == 0 {
			return nil
		}

		return n.Content[0]
	}

	return n
}
