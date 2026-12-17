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
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"gravitee.io/gctl/internal/deploy"
)

var products = []string{deploy.ProductAPIM, deploy.ProductAM}

// found is one catalogued block before its id is assigned.
type found struct {
	tpl     deploy.Template
	pageKey string
	body    string
}

func run(opts options) error {
	licence, err := checkLicence(opts.docs)
	if err != nil {
		return err
	}

	charts, keys, err := loadCharts(opts)
	if err != nil {
		return err
	}

	all, review, err := scanDocs(opts, keys)
	if err != nil {
		return err
	}

	assignIDs(all)

	idx := deploy.Index{
		Source: deploy.Source{
			Repo: docsRepo, Commit: opts.commit, CommitDate: opts.commitDate, License: licence,
			Notice: "Templates are reproduced verbatim from the Gravitee documentation repository " +
				"(Apache License 2.0) at the pinned commit; each carries its docs path, heading and URL.",
		},
		Versions: opts.versions,
		Charts:   charts,
	}

	for _, f := range all {
		idx.Templates = append(idx.Templates, f.tpl)
	}

	if err := writeCatalog(opts.out, idx, all, keys); err != nil {
		return err
	}

	if opts.report != "" {
		return os.WriteFile(opts.report, []byte(strings.Join(review, "\n")+"\n"), 0o600)
	}

	return nil
}

// checkLicence refuses to embed anything unless the docs repository is
// licensed under Apache 2.0, the licence this catalogue was reviewed for.
func checkLicence(docs string) (string, error) {
	data, err := os.ReadFile(filepath.Join(docs, "LICENSE"))
	if err != nil {
		return "", fmt.Errorf("docs licence: %w", err)
	}

	head := string(data[:min(len(data), 400)])
	if !strings.Contains(head, "Apache License") || !strings.Contains(head, "Version 2.0") {
		return "", errors.New("docs licence is not Apache 2.0: review it before embedding templates")
	}

	return "Apache-2.0", nil
}

func loadCharts(opts options) ([]deploy.Chart, map[string]*deploy.ChartKeys, error) {
	keys := map[string]*deploy.ChartKeys{}

	var charts []deploy.Chart

	pairs := make([]string, 0, len(opts.charts))
	for k := range opts.charts {
		pairs = append(pairs, k)
	}

	sort.Strings(pairs)

	for _, pv := range pairs {
		k, err := loadChart(opts.charts[pv])
		if err != nil {
			return nil, nil, fmt.Errorf("chart %s: %w", pv, err)
		}

		product, version, _ := strings.Cut(pv, "/")
		keys[pv] = k
		charts = append(charts, deploy.Chart{
			Product: product, Version: version, Chart: k.Chart, ChartVersion: k.ChartVersion,
			AppVersion: k.AppVersion, Repo: chartRepo, Keys: chartKeysFile(k),
		})
	}

	return charts, keys, nil
}

func chartKeysFile(k *deploy.ChartKeys) string {
	return "charts/" + k.Chart + "-" + k.ChartVersion + ".json"
}

func scanDocs(opts options, keys map[string]*deploy.ChartKeys) ([]*found, []string, error) {
	var (
		all    []*found
		review []string
	)

	for _, product := range products {
		for _, version := range opts.versions {
			base := filepath.Join(opts.docs, "docs", product, version)

			pages, err := listPages(base)
			if err != nil {
				return nil, nil, err
			}

			top := map[string]bool{}
			if k := keys[product+"/"+version]; k != nil {
				for _, t := range k.Top {
					top[t] = true
				}
			}

			published := slices.Contains(opts.published, product+"/"+version)

			for _, rel := range pages {
				f, r, err := scanPage(base, rel, product, version, published, top)
				if err != nil {
					return nil, nil, err
				}

				all, review = append(all, f...), append(review, r...)
			}
		}
	}

	return all, review, nil
}

func listPages(base string) ([]string, error) {
	var pages []string

	err := filepath.WalkDir(base, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if !d.IsDir() && strings.HasSuffix(p, ".md") {
			rel, _ := filepath.Rel(base, p)
			pages = append(pages, filepath.ToSlash(rel))
		}

		return nil
	})

	sort.Strings(pages)

	return pages, err
}

func scanPage(base, rel, product, version string, published bool, top map[string]bool) ([]*found, []string, error) {
	data, err := os.ReadFile(filepath.Join(base, rel)) //nolint:gosec // generator input chosen by the maintainer
	if err != nil {
		return nil, nil, err
	}

	page := string(data)
	title := pageTitle(page)
	docsPath := "docs/" + product + "/" + version + "/" + rel

	var (
		out    []*found
		review []string
	)

	for _, b := range extractBlocks(page) {
		c := classify(b, rel, top)
		if c.nearMiss != "" {
			review = append(review, fmt.Sprintf("near-miss %s:%d %s", docsPath, b.line, c.nearMiss))
		}

		if c.kind == "" {
			continue
		}

		docsBody := strings.TrimRight(b.body, "\n") + "\n"
		body, redactions := redactCredentials(docsBody)
		sum := sha256.Sum256([]byte(body))
		docsSum := sha256.Sum256([]byte(docsBody))
		out = append(out, &found{pageKey: rel, body: body, tpl: deploy.Template{
			Product: product, Version: version, Kind: c.kind, Category: category(rel),
			Title: title, Heading: b.heading, CodeTitle: b.codeTitle,
			DocsPath: docsPath, DocsLine: b.line, DocsURL: docsURL(product, version, rel, b.anchor, title, b.heading),
			Published: published, Fragment: c.fragment, Lines: strings.Count(body, "\n"),
			SHA256: hex.EncodeToString(sum[:]), DocsSHA256: hex.EncodeToString(docsSum[:]), Redactions: redactions,
		}})
	}

	return out, review, nil
}

var h1RE = regexp.MustCompile(`(?m)^#\s+(.+)$`)

// credentialShapes are values the catalogue never embeds, even verbatim from
// the public docs: they look like a live credential or are a default
// password. Each is replaced by a marker and recorded on the template.
var credentialShapes = []struct {
	re   *regexp.Regexp
	kind string
}{
	{regexp.MustCompile(`eyJ[A-Za-z0-9_-]{20,}\.[A-Za-z0-9_-]{20,}\.[A-Za-z0-9_-]*`), "jwt-shaped-token"},
	// Built from parts so the source itself holds no default password.
	{regexp.MustCompile(`\b` + "admin" + "admin" + `\b`), "default-password"},
}

// licenceBlobRE finds a long base64 run: a signed Gravitee licence pasted in
// the docs as an example (WP9-R1-03). It is redacted only when it decodes to
// licence fields (isLicenceBlob), so an ordinary base64 value stays.
var licenceBlobRE = regexp.MustCompile(`[A-Za-z0-9+/]{200,}={0,2}`)

// licenceFields are field names that only a Gravitee licence file carries.
var licenceFields = [][]byte{[]byte("licenseSignature"), []byte("expiryDate")}

// isLicenceBlob reports whether a base64 string decodes to a licence.
func isLicenceBlob(s string) bool {
	// Decode whole 4-character groups only: a blob copied into the docs may
	// carry a stray character, and the fields sit well inside it.
	t := strings.TrimRight(s, "=")
	t = t[:len(t)-len(t)%4]

	raw, err := base64.RawStdEncoding.DecodeString(t)
	if err != nil {
		return false
	}

	for _, f := range licenceFields {
		if bytes.Contains(raw, f) {
			return true
		}
	}

	return false
}

func redactCredentials(body string) (string, []string) {
	var kinds []string

	body = licenceBlobRE.ReplaceAllStringFunc(body, func(m string) string {
		if !isLicenceBlob(m) {
			return m
		}

		kinds = append(kinds, "licence")

		return "<redacted-by-gctl-licence>"
	})

	for _, c := range credentialShapes {
		body = c.re.ReplaceAllStringFunc(body, func(string) string {
			kinds = append(kinds, c.kind)

			// One YAML-safe word: the redacted file still parses.
			return "<redacted-by-gctl-" + c.kind + ">"
		})
	}

	return body, kinds
}

func pageTitle(page string) string {
	if m := h1RE.FindStringSubmatch(page); m != nil {
		t, _ := cleanHeading(m[1])

		return t
	}

	return ""
}

func category(rel string) string {
	switch {
	case strings.HasPrefix(rel, "hybrid-installation-and-configuration-guides/"):
		return "hybrid"
	case strings.HasPrefix(rel, "self-hosted-installation-guides/"),
		strings.HasPrefix(rel, "getting-started/install-and-upgrade-guides/"),
		strings.HasPrefix(rel, "getting-started/local-install"),
		strings.HasPrefix(rel, "getting-started/vanilla-kubernetes"),
		strings.HasPrefix(rel, "getting-started/hybrid-install"):
		return "install"
	default:
		return "configuration"
	}
}

func docsURL(product, version, rel, anchor, title, heading string) string {
	p := strings.TrimSuffix(rel, ".md")
	if p == "README" {
		p = ""
	}

	p = strings.TrimSuffix(p, "/README")
	u := docsSite + "/" + product + "/" + version
	if p != "" {
		u += "/" + p
	}

	if anchor != "" && heading != title {
		u += "#" + anchor
	}

	return u
}

func writeCatalog(out string, idx deploy.Index, all []*found, keys map[string]*deploy.ChartKeys) error {
	for _, dir := range []string{"templates", "charts"} {
		if err := os.RemoveAll(filepath.Join(out, dir)); err != nil {
			return err
		}

		if err := os.MkdirAll(filepath.Join(out, dir), 0o750); err != nil {
			return err
		}
	}

	for _, f := range all {
		if err := os.WriteFile(filepath.Join(out, f.tpl.File), []byte(f.body), 0o600); err != nil {
			return err
		}
	}

	for _, k := range keys {
		if err := writeJSON(filepath.Join(out, chartKeysFile(k)), k); err != nil {
			return err
		}
	}

	return writeJSON(filepath.Join(out, "index.json"), idx)
}

func writeJSON(path string, v any) error {
	var buf bytes.Buffer

	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")

	if err := enc.Encode(v); err != nil {
		return err
	}

	return os.WriteFile(path, buf.Bytes(), 0o600)
}
