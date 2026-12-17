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
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// pluginBreak records a plugin release known to fail on a range of cores.
type pluginBreak struct {
	plugin  string
	bad     []string
	minCore version
	fixed   string
	why     string
}

// pluginBreaks is the table behind DEP-V003. Each entry was reproduced on
// the core named in its why.
var pluginBreaks = []pluginBreak{
	{
		plugin: "llm-proxy", bad: []string{"3.3.3", "4.0.0"}, minCore: version{4, 12, 14}, fixed: "3.3.4",
		why: "its reactor factory calls a core method that throws ArrayIndexOutOfBoundsException from core " +
			"4.12.14 (reproduced on 4.12.14): every LLM proxy deploys without a handler and its context path answers 404",
	},
}

var pluginRefRE = regexp.MustCompile(`gravitee-(?:endpoint|entrypoint|reactor)-([a-z0-9-]+?)-(\d+\.\d+\.\d+)`)

// checkVersions runs DEP-V001 (mixed versions), DEP-V002 (target version)
// and DEP-V003 (plugin and core).
func (c *checkCtx) checkVersions() {
	byProduct := map[string]map[string][]component{}

	for _, comp := range c.components {
		v, ok := parseVersion(comp.tag)
		if !comp.gravitee() || !ok || v.minor < 0 {
			continue
		}

		if byProduct[comp.product()] == nil {
			byProduct[comp.product()] = map[string][]component{}
		}

		byProduct[comp.product()][v.line()] = append(byProduct[comp.product()][v.line()], comp)
		c.checkTarget(comp, v)
	}

	for _, lines := range byProduct {
		c.checkMixed(lines)
	}

	c.checkPlugins(c.doc)
}

func (c *checkCtx) checkTarget(comp component, v version) {
	if c.opts.Version == "" || v.line() == c.opts.Version {
		return
	}

	c.add(finding(RuleVersionTarget, comp.path, comp.imageLine, "%s runs %s, the target version is %s",
		comp.name, comp.tag, c.opts.Version))
}

func (c *checkCtx) checkMixed(lines map[string][]component) {
	if len(lines) < 2 {
		return
	}

	keys := make([]string, 0, len(lines))
	for l := range lines {
		keys = append(keys, l)
	}

	sort.Slice(keys, func(i, j int) bool {
		return len(lines[keys[i]]) > len(lines[keys[j]]) || len(lines[keys[i]]) == len(lines[keys[j]]) && keys[i] < keys[j]
	})

	for _, l := range keys[1:] {
		for _, comp := range lines[l] {
			c.add(finding(RuleVersionMixed, comp.path, comp.imageLine, "%s runs %s while most components run %s",
				comp.name, comp.tag, keys[0]))
		}
	}
}

// coreVersion is the gateway's version, else the target version.
func (c *checkCtx) coreVersion() (version, bool) {
	for _, comp := range c.components {
		if comp.role == roleAPIMGateway {
			if v, ok := parseVersion(comp.tag); ok && v.minor >= 0 {
				return v, true
			}
		}
	}

	if c.opts.Version != "" {
		return parseVersion(c.opts.Version)
	}

	return version{}, false
}

func (c *checkCtx) checkPlugins(n *yaml.Node) {
	core, ok := c.coreVersion()
	if !ok {
		return
	}

	walkScalars(n, "", func(path string, s *yaml.Node) {
		for _, m := range pluginRefRE.FindAllStringSubmatch(s.Value, -1) {
			for _, b := range pluginBreaks {
				if m[1] == b.plugin && contains(b.bad, m[2]) && core.atLeast(b.minCore) {
					c.add(finding(RulePluginIncompatible, path, s.Line, "%s %s on core %s: %s; use %s",
						b.plugin, m[2], core.line(), b.why, b.fixed))
				}
			}
		}
	})
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}

	return false
}

// walkScalars calls fn for every scalar under n with its dotted path.
func walkScalars(n *yaml.Node, path string, fn func(path string, s *yaml.Node)) {
	n = resolve(n)
	if n == nil {
		return
	}

	switch n.Kind {
	case yaml.ScalarNode:
		fn(path, n)
	case yaml.MappingNode:
		for _, p := range pairs(n) {
			walkScalars(p.v, joinPath(path, p.key), fn)
		}
	case yaml.SequenceNode:
		for _, it := range n.Content {
			walkScalars(it, path, fn)
		}
	}
}

// hasPrefixFold reports a case-insensitive prefix.
func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}
