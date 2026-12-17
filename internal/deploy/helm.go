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
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// amOnlyKeys are top-level keys of the AM chart that the APIM chart lacks;
// any of them marks a values file as AM when no product is given.
var amOnlyKeys = []string{"oauth2", "applications", "console", "encryptionKeys", "plugins"}

// checkHelm runs the Helm structural rules and returns the chart checked
// against ("apim 4.14.11").
func (c *checkCtx) checkHelm() string {
	if c.opts.Product == "" {
		c.opts.Product = ProductAPIM

		for _, p := range pairs(c.doc) {
			if slices.Contains(amOnlyKeys, p.key) {
				c.opts.Product = ProductAM
			}
		}
	}

	c.components = helmComponents(c.doc, c.opts.Product)

	keys, label := c.chartKeys()
	if keys == nil {
		return ""
	}

	c.keys = keys

	top := map[string]bool{}
	for _, t := range keys.Top {
		top[t] = true
	}

	names := map[string]bool{}
	for _, n := range keys.Names {
		names[n] = true
	}

	c.open = map[string]bool{}
	for _, n := range keys.Open {
		c.open[n] = true
	}

	for _, p := range pairs(c.doc) {
		if !top[p.key] {
			c.add(finding(RuleHelmTopKey, p.key, p.k.Line, "%q is not a key of chart %s", p.key, label))

			continue
		}

		if slices.Contains(keys.Subcharts, p.key) || p.key == "global" {
			continue
		}

		c.checkHelmNested(p.v, keys.Tree[p.key], p.key, names, label)
	}

	c.checkRequiredTogether()

	return label
}

// chartKeys picks the pinned chart of the product and version: the exact
// version, else the newest catalogued version (reported as DEP-H003).
func (c *checkCtx) chartKeys() (*ChartKeys, string) {
	idx, err := Catalog()
	if err != nil {
		return nil, ""
	}

	want := c.effectiveVersion(idx)

	chart, ok := idx.ChartFor(c.opts.Product, want)
	if !ok {
		chart, ok = idx.ChartFor(c.opts.Product, idx.DefaultVersion())
		if !ok {
			return nil, ""
		}

		c.add(finding(RuleHelmChartFallback, "", 0, "no chart pinned for version %s: checked against chart %s %s",
			want, chart.Chart, chart.ChartVersion))
	}

	keys, err := ChartKeysFor(chart)
	if err != nil {
		return nil, ""
	}

	return keys, chart.Chart + " " + chart.ChartVersion
}

// effectiveVersion is --version, else the one version line every Gravitee
// image tag of the file names, else the newest published docs version.
func (c *checkCtx) effectiveVersion(idx *Index) string {
	if c.opts.Version != "" {
		return c.opts.Version
	}

	lines := map[string]bool{}

	for _, comp := range c.components {
		if v, ok := parseVersion(comp.tag); ok && comp.gravitee() && v.minor >= 0 {
			lines[v.line()] = true
		}
	}

	if len(lines) == 1 {
		for l := range lines {
			if idx.HasVersion(l) {
				return l
			}
		}
	}

	return idx.DefaultVersion()
}

// checkHelmNested walks a section against the chart's values tree. A key
// the tree does not hold is accepted when the chart's templates read a
// field of that name somewhere (it may be read through a helper); it is
// reported only when the chart never mentions it.
func (c *checkCtx) checkHelmNested(v *yaml.Node, node *KeyNode, path string, names map[string]bool, label string) {
	if node == nil || node.Open || node.Children == nil || v == nil || v.Kind != yaml.MappingNode {
		return
	}

	for _, p := range pairs(v) {
		child, known := node.Children[p.key]

		switch {
		case c.open[p.key]:
			continue
		case known && child.Children != nil && p.v.Kind == yaml.ScalarNode && p.v.Tag != "!!null":
			c.add(finding(RuleHelmTypeMismatch, path+"."+p.key, p.v.Line, "%q is a scalar; chart %s expects a mapping (%s)",
				path+"."+p.key, label, childKeys(child)))
		case known:
			c.checkHelmNested(p.v, child, path+"."+p.key, names, label)
		case !names[p.key]:
			c.add(finding(RuleHelmNestedKey, path+"."+p.key, p.k.Line, "%q is not read by chart %s", path+"."+p.key, label))
		}
	}
}

func childKeys(n *KeyNode) string {
	keys := make([]string, 0, len(n.Children))
	for k := range n.Children {
		keys = append(keys, k)
	}

	slices.Sort(keys)

	if len(keys) > 4 {
		keys = append(keys[:4], "…")
	}

	return strings.Join(keys, ", ")
}

// requiredTogether is DEP-H005: settings the APIM chart templates read
// without a guard, so a values file that sets the first without the second
// makes helm template fail (nil pointer). Reproduced with helm template on
// apim 4.14.11 and 4.15.0-alpha.6.
func (c *checkCtx) checkRequiredTogether() {
	if c.opts.Product != ProductAPIM {
		return
	}

	gw := get(c.doc, "gateway")

	if ssl := get(gw, "ssl"); scalar(get(ssl, "enabled")) == "true" && isNull(get(ssl, "keystore")) {
		c.add(finding(RuleHelmRequiredTogether, "gateway.ssl", lineOf(get(ssl, "enabled")),
			"gateway.ssl.enabled is true without gateway.ssl.keystore: the chart renders the keystore unconditionally"))
	}

	for _, srv := range items(get(gw, "servers")) {
		if getPath(srv, "service", "externalPort") == nil {
			c.add(finding(RuleHelmRequiredTogether, "gateway.servers", srv.Line,
				"a gateway.servers entry has no service.externalPort: the chart's gateway Service needs it for every server"))
		}
	}
}

// isNull reports a missing key or an explicit null (a key with only a
// comment under it).
func isNull(n *yaml.Node) bool {
	return n == nil || n.Kind == yaml.ScalarNode && n.Tag == "!!null"
}
