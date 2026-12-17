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
	"strings"

	"gopkg.in/yaml.v3"
)

// checkCompose runs the structural Compose rules and builds the components.
func (c *checkCtx) checkCompose() {
	services := get(c.doc, "services")
	excerpt := services == nil && (isExcerpt(c.doc) || c.opts.Fragment && isServiceMap(c.doc))

	switch {
	case excerpt && c.opts.Fragment:
		// A fragment may show service entries alone ("add to your gateway
		// service"): checked as services.
		services = c.doc
	case excerpt:
		// Service entries without the services: key: reported once, then
		// checked as services so the other rules still run.
		services = c.doc
		c.add(finding(RuleComposeTopKey, "", c.doc.Line,
			"the file lists services without the top-level services: key (%s)", keyList(c.doc)))
	default:
		c.checkComposeTop()
	}

	if services == nil || services.Kind != yaml.MappingNode {
		if !c.opts.Fragment || services != nil {
			c.add(finding(RuleComposeNoServices, "services", c.doc.Line, "no services mapping"))
		}

		return
	}

	wrapped := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{{Kind: yaml.ScalarNode, Value: "services"}, services}}
	c.components = composeComponents(wrapped)
	c.inferComposeProduct()

	for _, p := range pairs(services) {
		c.checkService(p, services)
	}

	c.checkInterpolation(c.doc, "")
}

func (c *checkCtx) checkComposeTop() {
	for _, p := range pairs(c.doc) {
		switch {
		case p.key == "version":
			c.add(finding(RuleComposeVersionKey, "version", p.k.Line, "version: %q is ignored by Compose v2", p.v.Value))
		case !IsComposeTopKey(p.key):
			c.add(finding(RuleComposeTopKey, p.key, p.k.Line, "unknown top-level key %q", p.key))
		}
	}
}

func keyList(m *yaml.Node) string {
	var keys []string
	for _, p := range pairs(m) {
		keys = append(keys, p.key)
	}

	return strings.Join(keys, ", ")
}

func (c *checkCtx) inferComposeProduct() {
	if c.opts.Product != "" {
		return
	}

	c.opts.Product = ProductAPIM

	for _, comp := range c.components {
		if comp.gravitee() && comp.product() == ProductAM {
			c.opts.Product = ProductAM

			return
		}
	}
}

func (c *checkCtx) checkService(p kv, services *yaml.Node) {
	path := "services." + p.key
	if p.v.Kind != yaml.MappingNode {
		c.add(finding(RuleComposeServiceKey, path, p.k.Line, "service %q is not a mapping", p.key))

		return
	}

	for _, a := range pairs(p.v) {
		if !IsComposeServiceKey(a.key) {
			c.add(finding(RuleComposeServiceKey, path+"."+a.key, a.k.Line, "service %q: unknown attribute %q", p.key, a.key))
		}
	}

	c.checkPorts(path, p.v)

	if c.opts.Fragment {
		return
	}

	if get(p.v, "image") == nil && get(p.v, "build") == nil && get(p.v, "extends") == nil {
		c.add(finding(RuleComposeNoImage, path, p.k.Line, "service %q has neither image nor build", p.key))
	}

	c.checkDependsOn(path, p.v, services)
	c.checkNetworks(path, p.v)
	c.checkNamedVolumes(path, p.v)
}

// dependsNames reads depends_on in list or map form.
func dependsNames(svc *yaml.Node) []*yaml.Node {
	dep := get(svc, "depends_on")

	out := items(dep)
	for _, p := range pairs(dep) {
		out = append(out, p.k)
	}

	return out
}

func (c *checkCtx) checkDependsOn(path string, svc, services *yaml.Node) {
	for _, n := range dependsNames(svc) {
		if get(services, n.Value) == nil {
			c.add(finding(RuleComposeDependsOn, path+".depends_on", n.Line, "depends on %q, which is not defined", n.Value))
		}
	}
}

func (c *checkCtx) checkNetworks(path string, svc *yaml.Node) {
	declared := get(c.doc, "networks")
	nets := get(svc, "networks")

	names := items(nets)
	for _, p := range pairs(nets) {
		names = append(names, p.k)
	}

	for _, n := range names {
		if n.Value != "default" && get(declared, n.Value) == nil {
			c.add(finding(RuleComposeNetwork, path+".networks", n.Line, "network %q is not declared", n.Value))
		}
	}
}

// mountSource returns a volume's source, its target and whether it is a
// named volume (not a bind path).
func mountSource(v *yaml.Node) (string, string, bool) {
	if v.Kind == yaml.MappingNode {
		src, dst := scalar(get(v, "source")), scalar(get(v, "target"))

		return src, dst, scalar(get(v, "type")) == "volume" && src != ""
	}

	parts := strings.Split(v.Value, ":")
	if len(parts) < 2 {
		return "", parts[0], false
	}

	src := parts[0]
	named := src != "" && !strings.ContainsAny(src[:1], "./~$") && !strings.Contains(src, "/")

	return src, parts[1], named
}

func (c *checkCtx) checkNamedVolumes(path string, svc *yaml.Node) {
	declared := get(c.doc, "volumes")

	for _, v := range items(get(svc, "volumes")) {
		if src, _, named := mountSource(v); named && get(declared, src) == nil {
			c.add(finding(RuleComposeVolume, path+".volumes", v.Line, "named volume %q is not declared", src))
		}
	}
}

var portRE = regexp.MustCompile(`^(?:(?:\[[0-9a-fA-F:]+\]|[0-9.]+):)?(?:\d+(?:-\d+)?:)?\d+(?:-\d+)?(?:/(?:tcp|udp|sctp))?$`)

func (c *checkCtx) checkPorts(path string, svc *yaml.Node) {
	for _, p := range items(get(svc, "ports")) {
		if p.Kind != yaml.ScalarNode || strings.Contains(p.Value, "${") {
			continue
		}

		if !portRE.MatchString(p.Value) {
			c.add(finding(RuleComposePort, path+".ports", p.Line, "port mapping %q is malformed", p.Value))
		}
	}
}

// checkInterpolation reports a ${ that is never closed in any scalar.
func (c *checkCtx) checkInterpolation(n *yaml.Node, path string) {
	n = resolve(n)
	if n == nil {
		return
	}

	switch n.Kind {
	case yaml.ScalarNode:
		if badInterpolation(n.Value) {
			c.add(finding(RuleComposeInterpolation, path, n.Line, "unclosed ${ in the value of %s", orTop(path)))
		}
	case yaml.MappingNode:
		for _, p := range pairs(n) {
			c.checkInterpolation(p.v, joinPath(path, p.key))
		}
	case yaml.SequenceNode:
		for _, it := range n.Content {
			c.checkInterpolation(it, path)
		}
	}
}

func badInterpolation(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '$' {
			continue
		}

		if i+1 < len(s) && s[i+1] == '$' {
			i++

			continue
		}

		if i+1 < len(s) && s[i+1] == '{' && !strings.Contains(s[i:], "}") {
			return true
		}
	}

	return false
}

func joinPath(a, b string) string {
	if a == "" {
		return b
	}

	return a + "." + b
}

func orTop(path string) string {
	if path == "" {
		return "the top level"
	}

	return path
}
