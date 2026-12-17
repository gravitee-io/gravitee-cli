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

// Package deploy is the local engine behind `gctl deploy`: a pinned catalogue
// of the Docker Compose and Helm values templates published in the official
// Gravitee documentation, a linter for real deployment files, and a
// structural diff of a file against a documented template. Nothing in this
// package opens a network connection: the catalogue is embedded at build
// time by hack/gen-deploy-templates and every check runs on local files.
package deploy

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"sync"
)

// Kinds of deployment file.
const (
	KindCompose = "compose"
	KindHelm    = "helm"
)

// Products covered by the catalogue.
const (
	ProductAPIM = "apim"
	ProductAM   = "am"
)

// Source records where the catalogue was extracted from.
type Source struct {
	Repo       string `json:"repo"`
	Commit     string `json:"commit"`
	CommitDate string `json:"commitDate"`
	License    string `json:"license"`
	Notice     string `json:"notice"`
}

// Chart pins the official Helm chart a docs version is checked against.
type Chart struct {
	Product      string `json:"product"`
	Version      string `json:"version"`
	Chart        string `json:"chart"`
	ChartVersion string `json:"chartVersion"`
	AppVersion   string `json:"appVersion"`
	Repo         string `json:"repo"`
	Keys         string `json:"keys"`
}

// Template is one documented snippet and its provenance.
type Template struct {
	ID        string `json:"id"`
	Product   string `json:"product"`
	Version   string `json:"version"`
	Kind      string `json:"kind"`
	Category  string `json:"category"`
	Title     string `json:"title"`
	Heading   string `json:"heading"`
	CodeTitle string `json:"codeTitle,omitempty"`
	DocsPath  string `json:"docsPath"`
	DocsLine  int    `json:"docsLine"`
	DocsURL   string `json:"docsUrl"`
	Published bool   `json:"published"`
	Fragment  bool   `json:"fragment"`
	Lines     int    `json:"lines"`
	SHA256    string `json:"sha256"`
	File      string `json:"file"`
	// DocsSHA256 is the hash of the block as the docs publish it; it equals
	// SHA256 unless Redactions is not empty.
	DocsSHA256 string `json:"docsSha256"`
	// Redactions lists the credential-shaped values of the docs block that
	// the catalogue replaces with a <redacted-by-gctl-…> marker.
	Redactions []string `json:"redactions,omitempty"`
}

// Index is the generated catalogue (catalog/index.json).
type Index struct {
	Source    Source     `json:"source"`
	Versions  []string   `json:"versions"`
	Charts    []Chart    `json:"charts"`
	Templates []Template `json:"templates"`
}

// KnownIssue records why a catalogued template does not pass `deploy check`
// with zero errors. Each one is a documentation inaccuracy (or a rule that
// cannot apply to a partial snippet) that was reviewed by hand.
type KnownIssue struct {
	ID    string   `json:"id"`
	Rules []string `json:"rules"`
	Note  string   `json:"note"`
}

//go:embed catalog
var catalogFS embed.FS

var (
	loadOnce   sync.Once
	loadedIdx  *Index
	loadedErr  error
	knownOnce  sync.Once
	knownList  []KnownIssue
	knownError error
)

// Catalog returns the embedded catalogue.
func Catalog() (*Index, error) {
	loadOnce.Do(func() {
		data, err := catalogFS.ReadFile("catalog/index.json")
		if err != nil {
			loadedErr = fmt.Errorf("deploy catalogue missing: %w", err)

			return
		}

		var idx Index
		if err := json.Unmarshal(data, &idx); err != nil {
			loadedErr = fmt.Errorf("deploy catalogue unreadable: %w", err)

			return
		}

		loadedIdx = &idx
	})

	return loadedIdx, loadedErr
}

// KnownIssues returns the reviewed known issues of catalogued templates.
func KnownIssues() ([]KnownIssue, error) {
	knownOnce.Do(func() {
		data, err := catalogFS.ReadFile("catalog/known_issues.json")
		if err != nil {
			knownError = fmt.Errorf("deploy known issues missing: %w", err)

			return
		}

		knownError = json.Unmarshal(data, &knownList)
	})

	return knownList, knownError
}

// KnownIssueFor returns the known issue recorded for a template id.
func KnownIssueFor(id string) (KnownIssue, bool) {
	list, err := KnownIssues()
	if err != nil {
		return KnownIssue{}, false
	}

	for _, k := range list {
		if k.ID == id {
			return k, true
		}
	}

	return KnownIssue{}, false
}

// Find returns the template with this id.
func (idx *Index) Find(id string) (Template, bool) {
	for _, t := range idx.Templates {
		if t.ID == id {
			return t, true
		}
	}

	return Template{}, false
}

// Filter keeps the templates that match every non-empty criterion.
func (idx *Index) Filter(product, version, kind, category string) []Template {
	out := []Template{}

	for _, t := range idx.Templates {
		if (product == "" || t.Product == product) && (version == "" || t.Version == version) &&
			(kind == "" || t.Kind == kind) && (category == "" || t.Category == category) {
			out = append(out, t)
		}
	}

	return out
}

// ChartFor returns the chart pinned for a product and docs version.
func (idx *Index) ChartFor(product, version string) (Chart, bool) {
	for _, c := range idx.Charts {
		if c.Product == product && c.Version == version {
			return c, true
		}
	}

	return Chart{}, false
}

// DefaultVersion returns the newest version whose docs are published (the
// version a check uses when neither --version nor the images name one).
func (idx *Index) DefaultVersion() string {
	best, bestV := "", version{major: -1}

	for _, t := range idx.Templates {
		v, ok := parseVersion(t.Version)
		if t.Published && ok && !bestV.atLeast(v) {
			best, bestV = t.Version, v
		}
	}

	return best
}

// HasVersion reports whether the catalogue covers a docs version.
func (idx *Index) HasVersion(v string) bool {
	return slices.Contains(idx.Versions, v)
}

// Body returns the verbatim text of a template.
func Body(t Template) ([]byte, error) {
	if strings.Contains(t.File, "..") {
		return nil, fmt.Errorf("invalid template file %q", t.File)
	}

	return fs.ReadFile(catalogFS, path.Join("catalog", t.File))
}

// ChartKeysFor loads the known-keys model of a pinned chart.
func ChartKeysFor(c Chart) (*ChartKeys, error) {
	if strings.Contains(c.Keys, "..") {
		return nil, fmt.Errorf("invalid chart keys file %q", c.Keys)
	}

	data, err := fs.ReadFile(catalogFS, path.Join("catalog", c.Keys))
	if err != nil {
		return nil, fmt.Errorf("chart keys for %s %s missing: %w", c.Chart, c.ChartVersion, err)
	}

	var k ChartKeys
	if err := json.Unmarshal(data, &k); err != nil {
		return nil, fmt.Errorf("chart keys for %s %s unreadable: %w", c.Chart, c.ChartVersion, err)
	}

	return &k, nil
}
