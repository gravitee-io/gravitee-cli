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
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/deploy"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

const composePage = "# Local install\n\n## Run it\n\n```yaml\nservices:\n  gateway:\n    image: graviteeio/apim-gateway:4.14\n    ports: [\"8082:8082\"]\n```\n\n## Again\n\n```yaml\nservices:\n  api:\n    image: graviteeio/apim-management-api:4.14\n    environment:\n      - gravitee_admin_password=" + "admin" + "admin" + "\n```\n"

const helmPage = "# Helm\n\n## Scale the gateway\n\nIn your values.yaml:\n\n```yaml\ngateway:\n  replicaCount: 2\n```\n\n```yaml\ngateway: {}\nfoo: 1\nbar: 2\n```\n"

// syntheticDocs builds a minimal docs checkout and an untarred chart with
// the layout the generator reads (no real docs content).
func syntheticDocs(t *testing.T) (string, string) {
	t.Helper()

	docs := t.TempDir()
	writeFile(t, filepath.Join(docs, "LICENSE"), "                                 Apache License\n                           Version 2.0, January 2004\n")

	for _, v := range []string{"4.14", "4.15"} {
		writeFile(t, filepath.Join(docs, "docs", "apim", v, "getting-started", "local-install", "README.md"), composePage)
		writeFile(t, filepath.Join(docs, "docs", "apim", v, "kubernetes", "helm", "values.md"), helmPage)
		writeFile(t, filepath.Join(docs, "docs", "am", v, "install", "docker.md"), composePage)
	}

	chart := t.TempDir()
	writeFile(t, filepath.Join(chart, "Chart.yaml"), "name: apim\nversion: 4.14.11\nappVersion: 4.14.3\ndependencies:\n  - name: mongodb\n    alias: mongo\n")
	writeFile(t, filepath.Join(chart, "requirements.yaml"), "dependencies:\n  - name: elasticsearch\n    alias: es\n  - name: redis\n")
	writeFile(t, filepath.Join(chart, "values.yaml"), "api:\n  enabled: true\ngateway:\n  replicaCount: 1\nui: {}\nportal: {}\n")
	writeFile(t, filepath.Join(chart, "templates", "gateway", "deployment.yaml"), "replicas: {{ .Values.gateway.replicaCount }}\n")
	writeFile(t, filepath.Join(chart, "templates", "_helpers.tpl"), "{{ .Chart.Name }}\n")
	writeFile(t, filepath.Join(chart, "templates", "NOTES.txt"), "{{ .Values.api.enabled }}\n")
	writeFile(t, filepath.Join(chart, "templates", "ignored.md"), "not a template\n")

	return docs, chart
}

func readIndex(t *testing.T, out string) deploy.Index {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(out, "index.json"))
	if err != nil {
		t.Fatal(err)
	}

	var idx deploy.Index
	if err := json.Unmarshal(data, &idx); err != nil {
		t.Fatal(err)
	}

	return idx
}

func checkSubcharts(t *testing.T, path string) {
	t.Helper()

	var keys deploy.ChartKeys

	data, err := os.ReadFile(path) //nolint:gosec // test temp file
	if err != nil {
		t.Fatal(err)
	}

	if err := json.Unmarshal(data, &keys); err != nil {
		t.Fatal(err)
	}

	for _, sub := range []string{"mongo", "es", "redis"} {
		if !slices.Contains(keys.Subcharts, sub) {
			t.Errorf("subcharts %v lack %q (Chart.yaml alias, requirements.yaml alias and name)", keys.Subcharts, sub)
		}
	}
}

func checkTemplateFiles(t *testing.T, out string, idx deploy.Index) {
	t.Helper()

	for _, tpl := range idx.Templates {
		body, err := os.ReadFile(filepath.Join(out, tpl.File)) //nolint:gosec // test temp file
		if err != nil {
			t.Fatalf("%s: %v", tpl.ID, err)
		}

		if strings.Contains(string(body), "admin"+"admin") {
			t.Errorf("%s embeds the default password", tpl.ID)
		}

		if want := tpl.Version == "4.14"; tpl.Published != want {
			t.Errorf("%s published = %v", tpl.ID, tpl.Published)
		}
	}
}

// R2-F3: the whole generator, flags to files, over a synthetic checkout.
func TestRunMainBuildsTheCatalogue(t *testing.T) {
	docs, chart := syntheticDocs(t)
	out := t.TempDir()
	report := filepath.Join(t.TempDir(), "review.txt")

	// A stale template from an earlier run is removed.
	writeFile(t, filepath.Join(out, "templates", "stale.txt"), "old\n")

	var stderr bytes.Buffer

	code := runMain([]string{
		"-docs", docs, "-commit", "abc123", "-commit-date", "2026-01-01", "-out", out, "-report", report,
		"-chart", "apim/4.14=" + chart,
	}, &stderr)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}

	idx := readIndex(t, out)
	if idx.Source.Commit != "abc123" || idx.Source.License != "Apache-2.0" || idx.Source.Repo != docsRepo {
		t.Fatalf("source = %+v", idx.Source)
	}

	if len(idx.Charts) != 1 || idx.Charts[0].Chart != "apim" || idx.Charts[0].Keys != "charts/apim-4.14.11.json" {
		t.Fatalf("charts = %+v", idx.Charts)
	}

	checkSubcharts(t, filepath.Join(out, "charts", "apim-4.14.11.json"))

	ids := make([]string, 0, len(idx.Templates))
	for _, tpl := range idx.Templates {
		ids = append(ids, tpl.ID)
	}

	for _, want := range []string{
		"apim-4.14-compose-local-install-1", "apim-4.14-compose-local-install-2", "apim-4.15-compose-local-install-1",
		"am-4.14-compose-docker-1", "apim-4.14-helm-values",
	} {
		if !slices.Contains(ids, want) {
			t.Errorf("ids %v lack %q", ids, want)
		}
	}

	if !slices.IsSorted(ids) {
		t.Errorf("templates not sorted by id: %v", ids)
	}

	checkTemplateFiles(t, out, idx)

	if _, statErr := os.Stat(filepath.Join(out, "templates", "stale.txt")); !os.IsNotExist(statErr) {
		t.Errorf("stale template kept: %v", statErr)
	}

	rev, err := os.ReadFile(report) //nolint:gosec // test temp file
	if err != nil || !strings.Contains(string(rev), "near-miss docs/apim/4.14/kubernetes/helm/values.md") {
		t.Errorf("review report = %q, %v", rev, err)
	}
}

func TestRunMainRefusals(t *testing.T) {
	docs, chart := syntheticDocs(t)

	notApache := t.TempDir()
	writeFile(t, filepath.Join(notApache, "LICENSE"), "MIT License\n")

	badChart := t.TempDir()
	writeFile(t, filepath.Join(badChart, "Chart.yaml"), "name: [\n")

	badReq := t.TempDir()
	writeFile(t, filepath.Join(badReq, "Chart.yaml"), "name: apim\n")
	writeFile(t, filepath.Join(badReq, "requirements.yaml"), "dependencies: {\n")

	noValues := t.TempDir()
	writeFile(t, filepath.Join(noValues, "Chart.yaml"), "name: apim\n")

	badValues := t.TempDir()
	writeFile(t, filepath.Join(badValues, "Chart.yaml"), "name: apim\n")
	writeFile(t, filepath.Join(badValues, "values.yaml"), "a: [\n")
	writeFile(t, filepath.Join(badValues, "templates", "x.yaml"), "{{ .Values.a }}\n")

	cases := []struct {
		name string
		want string
		args []string
		code int
	}{
		{"missing docs", "-docs and -commit are required", []string{"-commit", "c"}, 2},
		{"unknown flag", "flag provided but not defined", []string{"-nope"}, 2},
		{"bad chart flag", "want product/version=dir", []string{"-chart", "apim"}, 2},
		{"no licence", "docs licence", []string{"-docs", t.TempDir(), "-commit", "c"}, 1},
		{"not apache", "not Apache 2.0", []string{"-docs", notApache, "-commit", "c"}, 1},
		{"chart yaml", "Chart.yaml", []string{"-docs", docs, "-commit", "c", "-chart", "apim/4.14=" + badChart}, 1},
		{"requirements yaml", "requirements.yaml", []string{"-docs", docs, "-commit", "c", "-chart", "apim/4.14=" + badReq}, 1},
		{"no values", "values.yaml", []string{"-docs", docs, "-commit", "c", "-chart", "apim/4.14=" + noValues}, 1},
		{"no chart dir", "chart apim/4.14", []string{"-docs", docs, "-commit", "c", "-chart", "apim/4.14=" + filepath.Join(chart, "missing")}, 1},
		{"bad values", "values.yaml", []string{"-docs", docs, "-commit", "c", "-chart", "apim/4.14=" + badValues}, 1},
		{"no docs version", "no such file", []string{"-docs", docs, "-commit", "c", "-versions", "9.9", "-out", t.TempDir()}, 1},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var stderr bytes.Buffer

			if code := runMain(c.args, &stderr); code != c.code || !strings.Contains(stderr.String(), c.want) {
				t.Fatalf("exit %d, stderr %q; want exit %d containing %q", code, stderr.String(), c.code, c.want)
			}
		})
	}
}

func TestChartFlagsString(t *testing.T) {
	c := chartFlags{}
	if err := c.Set("apim/4.14=/x"); err != nil {
		t.Fatal(err)
	}

	if c.String() != "map[apim/4.14:/x]" {
		t.Fatalf("String = %q", c.String())
	}
}

func TestAssignIDsSlugsAndSuffixes(t *testing.T) {
	mk := func(product, version, kind, page string) *found {
		return &found{pageKey: page, tpl: deploy.Template{Product: product, Version: version, Kind: kind}}
	}

	all := []*found{
		mk("apim", "4.14", "compose", "a/install/README.md"),
		mk("apim", "4.14", "compose", "b/install/README.md"),
		mk("apim", "4.14", "helm", "kubernetes/Values_File.md"),
		mk("apim", "4.14", "helm", "kubernetes/Values_File.md"),
		mk("apim", "4.15", "compose", "a/install/README.md"),
		mk("am", "4.14", "compose", "README.md"),
	}

	assignIDs(all)

	got := make([]string, 0, len(all))
	for _, f := range all {
		got = append(got, f.tpl.ID)

		if f.tpl.File != "templates/"+f.tpl.ID+".txt" {
			t.Errorf("%s file = %q", f.tpl.ID, f.tpl.File)
		}
	}

	want := []string{
		"am-4.14-compose-readme",
		"apim-4.14-compose-a-install", "apim-4.14-compose-b-install",
		"apim-4.14-helm-values-file-1", "apim-4.14-helm-values-file-2",
		"apim-4.15-compose-a-install",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
}

func TestDocsURLAndCategory(t *testing.T) {
	cases := []struct{ rel, anchor, title, heading, want string }{
		{"README.md", "", "Home", "Home", docsSite + "/apim/4.14"},
		{"x/README.md", "a", "T", "T", docsSite + "/apim/4.14/x"},
		{"x/y.md", "sec", "T", "Sec", docsSite + "/apim/4.14/x/y#sec"},
	}

	for _, c := range cases {
		if got := docsURL("apim", "4.14", c.rel, c.anchor, c.title, c.heading); got != c.want {
			t.Errorf("docsURL(%q) = %q, want %q", c.rel, got, c.want)
		}
	}

	for rel, want := range map[string]string{
		"hybrid-installation-and-configuration-guides/x.md": "hybrid",
		"self-hosted-installation-guides/x.md":              "install",
		"getting-started/hybrid-install/x.md":               "install",
		"configure/x.md":                                    "configuration",
	} {
		if got := category(rel); got != want {
			t.Errorf("category(%q) = %q, want %q", rel, got, want)
		}
	}

	if pageTitle("no heading") != "" {
		t.Error("pageTitle without a heading")
	}
}
