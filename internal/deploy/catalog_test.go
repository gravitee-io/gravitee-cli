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
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// credentialShapeRE: a JWT or the default password the generator redacts
// (built from parts so this file holds neither).
var credentialShapeRE = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{20,}\.[A-Za-z0-9_-]{20,}\.|\b` + "admin" + "admin" + `\b`)

// base64RunRE is a long base64 run, a candidate licence blob.
var base64RunRE = regexp.MustCompile(`[A-Za-z0-9+/]{200,}`)

// embedsLicence reports whether a body holds a base64 run that decodes to a
// Gravitee licence (its signature or expiry fields).
func embedsLicence(body []byte) bool {
	for _, run := range base64RunRE.FindAll(body, -1) {
		run = run[:len(run)-len(run)%4]

		raw, err := base64.StdEncoding.DecodeString(string(run))
		if err == nil && (bytes.Contains(raw, []byte("licenseSignature")) || bytes.Contains(raw, []byte("expiryDate"))) {
			return true
		}
	}

	return false
}

// checkLicence: no template embeds a licence, and a recorded licence
// redaction always has its marker (WP9-R1-03).
func checkLicence(t *testing.T, tp Template, body []byte) {
	t.Helper()

	if embedsLicence(body) {
		t.Errorf("%s: embeds a signed licence (WP9-R1-03)", tp.ID)
	}

	if slices.Contains(tp.Redactions, "licence") != strings.Contains(string(body), "<redacted-by-gctl-licence>") {
		t.Errorf("%s: the licence redaction and its marker disagree", tp.ID)
	}
}

func TestEmbedsLicenceSeesALicenceBlob(t *testing.T) {
	blob := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", 120) + "expiryDate2099-01-01licenseSignature" + strings.Repeat("y", 120)))
	if !embedsLicence([]byte("#example: " + blob + "\nlicense:\n")) {
		t.Fatal("a licence blob is not seen")
	}

	other := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("plain config ", 30)))
	if embedsLicence([]byte(other)) {
		t.Fatal("an ordinary base64 value is taken for a licence")
	}
}

var idRE = regexp.MustCompile(`^(apim|am)-\d+\.\d+-(compose|helm)-[a-z0-9-]+$`)

func mustCatalog(t *testing.T) *Index {
	t.Helper()

	idx, err := Catalog()
	if err != nil {
		t.Fatal(err)
	}

	return idx
}

func TestCatalogueIntegrity(t *testing.T) {
	idx := mustCatalog(t)

	if len(idx.Source.Commit) != 40 || idx.Source.License != "Apache-2.0" {
		t.Fatalf("source not pinned: %+v", idx.Source)
	}

	if len(idx.Templates) == 0 {
		t.Fatal("empty catalogue")
	}

	seen := map[string]bool{}

	for _, tp := range idx.Templates {
		if seen[tp.ID] || !idRE.MatchString(tp.ID) {
			t.Errorf("bad or duplicate id %q", tp.ID)
		}

		seen[tp.ID] = true

		body, err := Body(tp)
		if err != nil {
			t.Errorf("%s: %v", tp.ID, err)

			continue
		}

		sum := sha256.Sum256(body)
		if hex.EncodeToString(sum[:]) != tp.SHA256 || strings.Count(string(body), "\n") != tp.Lines {
			t.Errorf("%s: body does not match its sha256 or line count", tp.ID)
		}

		if !strings.HasPrefix(tp.DocsPath, "docs/"+tp.Product+"/"+tp.Version+"/") || tp.DocsLine < 1 {
			t.Errorf("%s: docs path %q line %d", tp.ID, tp.DocsPath, tp.DocsLine)
		}

		if !strings.HasPrefix(tp.DocsURL, "https://documentation.gravitee.io/"+tp.Product+"/"+tp.Version) {
			t.Errorf("%s: docs url %q", tp.ID, tp.DocsURL)
		}

		if (tp.DocsSHA256 != tp.SHA256) != (len(tp.Redactions) > 0) || len(tp.DocsSHA256) != 64 {
			t.Errorf("%s: docsSha256 and redactions disagree", tp.ID)
		}

		if credentialShapeRE.Match(body) {
			t.Errorf("%s: embeds a credential-shaped value", tp.ID)
		}

		checkLicence(t, tp, body)

		if !idx.HasVersion(tp.Version) || (tp.Kind != KindCompose && tp.Kind != KindHelm) {
			t.Errorf("%s: version %q kind %q", tp.ID, tp.Version, tp.Kind)
		}
	}
}

// TestNoOrphanTemplateFiles: every file under catalog/templates is indexed.
func TestNoOrphanTemplateFiles(t *testing.T) {
	idx := mustCatalog(t)

	files := map[string]bool{}
	for _, tp := range idx.Templates {
		files[tp.File] = true
	}

	entries, err := fs.ReadDir(catalogFS, "catalog/templates")
	if err != nil {
		t.Fatal(err)
	}

	for _, e := range entries {
		if !files["templates/"+e.Name()] {
			t.Errorf("orphan template file %s", e.Name())
		}
	}
}

func TestEveryChartKeysFileLoads(t *testing.T) {
	idx := mustCatalog(t)

	for _, c := range idx.Charts {
		k, err := ChartKeysFor(c)
		if err != nil {
			t.Fatal(err)
		}

		if k.ChartVersion != c.ChartVersion || len(k.Top) == 0 || len(k.Tree) == 0 {
			t.Errorf("chart %s %s: empty or mismatched keys", c.Chart, c.ChartVersion)
		}
	}

	for _, v := range idx.Versions {
		for _, p := range []string{ProductAPIM, ProductAM} {
			if _, ok := idx.ChartFor(p, v); !ok {
				t.Errorf("no chart pinned for %s %s", p, v)
			}
		}
	}
}

// TestEveryTemplatePassesOrCarriesAKnownIssue: every catalogued template
// passes `deploy check` with zero errors, or its known issue names exactly
// the rules that fail. A known issue that no longer fails is stale.
func TestEveryTemplatePassesOrCarriesAKnownIssue(t *testing.T) {
	idx := mustCatalog(t)

	for _, tp := range idx.Templates {
		body, _ := Body(tp)
		rep := Check(tp.DocsPath, body, CheckOptions{Kind: tp.Kind, Version: tp.Version, Product: tp.Product, Fragment: tp.Fragment})

		var failing []string

		for _, f := range rep.Findings {
			if f.Severity == SeverityError && !slices.Contains(failing, f.Rule) {
				failing = append(failing, f.Rule)
			}
		}

		slices.Sort(failing)

		known, ok := KnownIssueFor(tp.ID)
		want := append([]string{}, known.Rules...)
		slices.Sort(want)

		switch {
		case len(failing) == 0 && ok:
			t.Errorf("%s: stale known issue %v, the template now passes", tp.ID, known.Rules)
		case len(failing) > 0 && !ok:
			t.Errorf("%s: %d error(s) %v and no known issue", tp.ID, rep.Errors, failing)
		case !slices.Equal(failing, want):
			t.Errorf("%s: failing %v, known issue records %v", tp.ID, failing, want)
		}
	}
}

func TestKnownIssuesNameCataloguedTemplates(t *testing.T) {
	idx := mustCatalog(t)

	list, err := KnownIssues()
	if err != nil {
		t.Fatal(err)
	}

	for _, k := range list {
		if _, ok := idx.Find(k.ID); !ok {
			t.Errorf("known issue for unknown template %s", k.ID)
		}

		if k.Note == "" || len(k.Rules) == 0 {
			t.Errorf("known issue %s needs rules and a note", k.ID)
		}

		for _, r := range k.Rules {
			if _, ok := RuleByID(r); !ok {
				t.Errorf("known issue %s names unknown rule %s", k.ID, r)
			}
		}
	}
}

// TestDeployNeverOpensAConnection: neither the engine nor the commands may
// import a network or process package (gctl deploy is local only).
func TestDeployNeverOpensAConnection(t *testing.T) {
	banned := []string{"net", "net/http", "net/url", "os/exec", "gravitee.io/gctl/internal/client"}

	for _, dir := range []string{".", filepath.Join("..", "..", "cmd", "deploy")} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}

			parsed, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}

			for _, imp := range parsed.Imports {
				p, _ := strconv.Unquote(imp.Path.Value)
				if slices.Contains(banned, p) || strings.HasPrefix(p, "net/") {
					t.Errorf("%s imports %s", f, p)
				}
			}
		}
	}
}

// TestCatalogueCoversTheMainInstallTemplates pins the entries the guide and
// the accuracy audit rely on.
func TestCatalogueCoversTheMainInstallTemplates(t *testing.T) {
	idx := mustCatalog(t)

	for _, id := range []string{
		"apim-4.14-compose-self-hosted-installation-guides-docker-docker-compose-1",
		"apim-4.15-compose-self-hosted-installation-guides-docker-docker-compose-1",
		"apim-4.14-helm-getting-started-vanilla-kubernetes",
		"am-4.14-compose-docker-compose-install",
	} {
		if _, ok := idx.Find(id); !ok {
			t.Errorf("missing %s", id)
		}
	}

	if _, err := os.Stat(filepath.Join("catalog", "known_issues.json")); err != nil {
		t.Fatal(err)
	}
}
