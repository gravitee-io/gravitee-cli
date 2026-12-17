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
	"sort"

	"gopkg.in/yaml.v3"
)

// CheckOptions tune a check. Empty fields are inferred from the file.
type CheckOptions struct {
	Kind     string
	Version  string
	Product  string
	Fragment bool
	// BaseDir is the directory relative paths of the file resolve against
	// (the licence bind mount). Empty disables every local file read.
	BaseDir string
}

// Report is the result of a check (the `deploy check -o json` document).
type Report struct {
	Source   string    `json:"source"`
	Kind     string    `json:"kind"`
	Product  string    `json:"product"`
	Version  string    `json:"version,omitempty"`
	Chart    string    `json:"chart,omitempty"`
	Fragment bool      `json:"fragment"`
	Findings []Finding `json:"findings"`
	Errors   int       `json:"errors"`
	Warnings int       `json:"warnings"`
	Infos    int       `json:"infos"`
}

// checkCtx carries one check.
type checkCtx struct {
	opts       CheckOptions
	doc        *yaml.Node
	components []component
	findings   []Finding
	keys       *ChartKeys
	open       map[string]bool
}

func (c *checkCtx) add(f Finding) {
	c.findings = append(c.findings, f)
}

// Check lints a Compose file or Helm values file.
func Check(source string, data []byte, opts CheckOptions) Report {
	r := Report{Source: source, Kind: opts.Kind, Product: opts.Product, Version: opts.Version, Fragment: opts.Fragment}

	doc, line, err := parseYAML(data)
	if err == nil && doc.Kind != yaml.MappingNode {
		err, line = errNotMapping, doc.Line
	}

	if err != nil {
		if r.Kind == "" {
			r.Kind = KindCompose
		}

		if r.Product == "" {
			r.Product = ProductAPIM
		}

		r.Findings = []Finding{finding(RuleYAMLInvalid, "", line, "%s", err.Error())}

		return tally(r)
	}

	c := &checkCtx{opts: opts, doc: doc}
	if c.opts.Kind == "" {
		c.opts.Kind = detectKind(doc)
	}

	if c.opts.Kind == KindCompose {
		r.Chart = ""
		c.checkCompose()
	} else {
		r.Chart = c.checkHelm()
	}

	c.checkVersions()
	c.checkPitfalls()

	r.Kind, r.Product, r.Version = c.opts.Kind, c.opts.Product, c.opts.Version
	r.Findings = c.findings

	return tally(r)
}

var errNotMapping = errorString("the top level must be a mapping (key: value pairs)")

type errorString string

func (e errorString) Error() string { return string(e) }

// detectKind tells Compose from Helm values: Compose has services, or is a
// services excerpt.
func detectKind(doc *yaml.Node) string {
	if get(doc, "services") != nil || isExcerpt(doc) {
		return KindCompose
	}

	return KindHelm
}

// isExcerpt reports whether every top-level value is a Compose service and
// one has a string image (service entries without the services: key).
func isExcerpt(doc *yaml.Node) bool {
	image := false

	for _, p := range pairs(doc) {
		if p.v.Kind != yaml.MappingNode {
			return false
		}

		for _, a := range pairs(p.v) {
			if !IsComposeServiceKey(a.key) {
				return false
			}

			if a.key == "image" && a.v.Kind == yaml.ScalarNode {
				image = true
			}
		}
	}

	return image
}

// isServiceMap reports whether every top-level value is a mapping of
// Compose service attributes only (a fragment's service entries).
func isServiceMap(doc *yaml.Node) bool {
	ps := pairs(doc)
	if len(ps) == 0 {
		return false
	}

	for _, p := range ps {
		if p.v.Kind != yaml.MappingNode || len(p.v.Content) == 0 || IsComposeTopKey(p.key) {
			return false
		}

		for _, a := range pairs(p.v) {
			if !IsComposeServiceKey(a.key) {
				return false
			}
		}
	}

	return true
}

func tally(r Report) Report {
	if r.Findings == nil {
		r.Findings = []Finding{}
	}

	sort.SliceStable(r.Findings, func(i, j int) bool {
		a, b := r.Findings[i], r.Findings[j]
		if a.Line != b.Line {
			return a.Line < b.Line
		}

		return a.Rule < b.Rule
	})

	for _, f := range r.Findings {
		switch f.Severity {
		case SeverityError:
			r.Errors++
		case SeverityWarning:
			r.Warnings++
		default:
			r.Infos++
		}
	}

	return r
}
