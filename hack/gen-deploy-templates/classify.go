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

package main

import (
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/deploy"
)

var (
	brokenComposeRE = regexp.MustCompile(`(?m)^services:\s*$`)
	brokenImageRE   = regexp.MustCompile(`(?m)^\s{2,}image:`)
	helmSignalRE    = regexp.MustCompile(`(?i)values\.ya?ml|\bhelm\b|\bchart\b`)
	composeTitleRE  = regexp.MustCompile(`(?i)docker-compose|compose\.ya?ml`)
	valuesTitleRE   = regexp.MustCompile(`(?i)values\.ya?ml`)
	graviteeYMLRE   = regexp.MustCompile(`(?i)^\s*gravitee\.ya?ml\s*$`)
)

// fullValuesSections is the number of top-level sections from which a
// values snippet counts as a complete install file, not a fragment.
const fullValuesSections = 4

// classification of one block.
type classification struct {
	kind     string // deploy.KindCompose, deploy.KindHelm or ""
	fragment bool
	nearMiss string // why a helm-looking block was left out
}

func classify(b block, pageKey string, chartTop map[string]bool) classification {
	if !candidateLangs[b.lang] {
		return classification{}
	}

	var root yaml.Node
	if err := yaml.Unmarshal([]byte(b.body), &root); err != nil {
		if brokenComposeRE.MatchString(b.body) && brokenImageRE.MatchString(b.body) {
			return classification{kind: deploy.KindCompose}
		}

		return classification{}
	}

	doc := topMapping(&root)
	if doc == nil {
		return classification{}
	}

	if ok, fragment := isCompose(doc); ok {
		return classification{kind: deploy.KindCompose, fragment: fragment}
	}

	// A block the page titles as a Compose file is catalogued as one even
	// when its content is not Compose: `deploy check` then reports it.
	if composeTitleRE.MatchString(b.codeTitle) {
		return classification{kind: deploy.KindCompose, fragment: true}
	}

	// A services excerpt (service entries without the services: key) is a
	// compose fragment whatever its info string says.
	if isServicesExcerpt(doc) {
		return classification{kind: deploy.KindCompose, fragment: true}
	}

	if b.lang != "" && b.lang != "yaml" && b.lang != "yml" {
		return classification{}
	}

	return classifyHelm(b, pageKey, doc, chartTop)
}

// candidateLangs are the info strings a deployment snippet is found under:
// YAML, none, and the shell tags some pages put on Compose excerpts.
var candidateLangs = map[string]bool{
	"": true, "yaml": true, "yml": true, "sh": true, "bash": true, "shell": true, "shellscript": true,
	"text": true, "console": true, "docker": true, "dockerfile": true,
}

// isServicesExcerpt reports whether every top-level value is a Compose
// service (only service attributes) and one has a string image.
func isServicesExcerpt(doc *yaml.Node) bool {
	image := false

	for i := 1; i < len(doc.Content); i += 2 {
		svc := doc.Content[i]
		if svc.Kind != yaml.MappingNode || len(svc.Content) == 0 {
			return false
		}

		for j := 0; j < len(svc.Content); j += 2 {
			if !deploy.IsComposeServiceKey(svc.Content[j].Value) {
				return false
			}

			if svc.Content[j].Value == "image" && svc.Content[j+1].Kind == yaml.ScalarNode {
				image = true
			}
		}
	}

	return image
}

func topMapping(root *yaml.Node) *yaml.Node {
	if root.Kind != yaml.DocumentNode || len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return nil
	}

	return root.Content[0]
}

// isCompose reports whether a mapping is a Compose file (or a fragment of
// one: services without image or build, meant to be merged).
func isCompose(doc *yaml.Node) (bool, bool) {
	services := child(doc, "services")
	if services == nil || services.Kind != yaml.MappingNode || len(services.Content) == 0 {
		return false, false
	}

	attrs, complete := 0, false

	for i := 1; i < len(services.Content); i += 2 {
		svc := services.Content[i]
		if svc.Kind != yaml.MappingNode {
			return false, false
		}

		for j := 0; j < len(svc.Content); j += 2 {
			k := svc.Content[j].Value
			if !deploy.IsComposeServiceKey(k) {
				return false, false
			}

			attrs++

			if k == "image" || k == "build" || k == "extends" {
				complete = true
			}
		}
	}

	return attrs > 0, !complete
}

func classifyHelm(b block, pageKey string, doc *yaml.Node, chartTop map[string]bool) classification {
	if child(doc, "apiVersion") != nil || child(doc, "kind") != nil || graviteeYMLRE.MatchString(b.codeTitle) {
		return classification{}
	}

	known, total := 0, 0

	for i := 0; i < len(doc.Content); i += 2 {
		total++

		if chartTop[doc.Content[i].Value] {
			known++
		}
	}

	if known == 0 {
		return classification{}
	}

	signal := helmSignalRE.MatchString(b.context) || helmSignalRE.MatchString(b.codeTitle) ||
		strings.Contains(pageKey, "kubernetes") || strings.Contains(pageKey, "helm")

	switch {
	case valuesTitleRE.MatchString(b.codeTitle), signal && known*2 > total:
		// A values file that configures four sections or more is a full
		// install file; a smaller one is a snippet to merge.
		return classification{kind: deploy.KindHelm, fragment: total < fullValuesSections}
	case signal:
		return classification{nearMiss: "some top-level keys are not chart keys"}
	default:
		return classification{}
	}
}

func child(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}

	return nil
}
