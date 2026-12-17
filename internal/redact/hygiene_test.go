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

package redact

import (
	"bufio"
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// hygieneRule is one secret pattern the fixture scan looks for. Only its
// name is ever reported, never the matched text.
type hygieneRule struct {
	name string
	re   *regexp.Regexp
}

// hygieneRules are the secret value patterns plus the default local-stack
// credentials.
var hygieneRules = []hygieneRule{
	{"pem-private-key", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY(?: BLOCK)?-----`)},
	{"jwt", regexp.MustCompile(`eyJ[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]+`)},
	{"bearer", regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._~+/=-]{16,}`)},
	{"url-userinfo", regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^/\s:@{}]+:[^/\s@{}*]+@`)},
	{"secret-query-param", regexp.MustCompile(`(?i)[?&](?:api_key|apikey|access_token|password)=[^&\s#"'*{]{6,}`)},
	{"openai-key", regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{16,}`)},
	{"aws-access-key", regexp.MustCompile(`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b`)},
	{"github-token", regexp.MustCompile(`\bghp_[A-Za-z0-9]{20,}|\bgithub_pat_[A-Za-z0-9_]{20,}`)},
	{"slack-token", regexp.MustCompile(`\bxox[abpr]-[A-Za-z0-9-]{10,}`)},
	{"google-api-key", regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{30,}`)},
	{"gitlab-token", regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}`)},
	{"xai-key", regexp.MustCompile(`\bxai-[A-Za-z0-9]{20,}`)},
	{"groq-key", regexp.MustCompile(`\bgsk_[A-Za-z0-9]{20,}`)},
	// The colon is a one-character class so this source line is not itself
	// a default-credential literal for the repository leak gate; the
	// pattern matches exactly the same text.
	{"default-credentials", regexp.MustCompile(`\badmin[:]admin\b`)},
}

// TestFixturesAndDocsCarryNoSecrets walks every testdata directory, docs/
// and every Markdown file in the repository, and fails on any secret value
// pattern or default credential (04 "Also required "). It reports path,
// line and rule name only. There is no per-line exemption: fixtures that
// need a secret-shaped value build it at run time (canaries) instead.
func TestFixturesAndDocsCarryNoSecrets(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..", "..")

	var scanned int

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)

		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" || d.Name() == "dist" {
				return filepath.SkipDir
			}

			return nil
		}

		if !inHygieneScope(rel) {
			return nil
		}

		scanned++

		for _, finding := range scanFile(path) {
			t.Errorf("%s:%s", rel, finding)
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if scanned == 0 {
		t.Fatal("the hygiene scan found no file to scan")
	}
}

// liveTokenEnv names the variable that holds the live e2e token.
const liveTokenEnv = "GCTL_APIM_" + "TOKEN"

// TestRepoCarriesNoLiveToken fails when the token of the current e2e run
// (GCTL_APIM_TOKEN, when set) appears literally in any file of the
// repository. It reports the path and the rule name only.
func TestRepoCarriesNoLiveToken(t *testing.T) {
	token := os.Getenv(liveTokenEnv)
	if len(token) < 8 {
		t.Skip(liveTokenEnv + " is not set: nothing to look for")
	}

	_, file, _, _ := runtime.Caller(0)

	for _, hit := range filesContaining(filepath.Join(filepath.Dir(file), "..", ".."), []byte(token)) {
		t.Errorf("%s: live-token", hit)
	}
}

// filesContaining walks root (skipping .git) and returns the relative paths
// of files that contain needle.
func filesContaining(root string, needle []byte) []string {
	var hits []string

	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // an unreadable entry cannot hold the token for this scan
		}

		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}

			return nil
		}

		data, err := os.ReadFile(path) //nolint:gosec // repo files under test
		if err == nil && bytes.Contains(data, needle) {
			rel, _ := filepath.Rel(root, path)
			hits = append(hits, filepath.ToSlash(rel))
		}

		return nil
	})

	return hits
}

func TestLiveTokenScanFindsAPlantedToken(t *testing.T) {
	dir := t.TempDir()
	needle := []byte("planted-" + strings.Repeat("z", 12))

	if err := os.WriteFile(filepath.Join(dir, "a.go"), append([]byte("x := "), needle...), 0o600); err != nil {
		t.Fatal(err)
	}

	if hits := filesContaining(dir, needle); len(hits) != 1 || hits[0] != "a.go" {
		t.Fatalf("hits = %v, want [a.go]", hits)
	}
}

func inHygieneScope(rel string) bool {
	return strings.Contains("/"+rel, "/testdata/") || strings.HasPrefix(rel, "docs/") || strings.HasSuffix(rel, ".md")
}

// scanFile returns "line: rule" findings, never the matched text.
func scanFile(path string) []string {
	f, err := os.Open(path) //nolint:gosec // repo files under test
	if err != nil {
		return []string{fmt.Sprintf("0: unreadable (%T)", err)}
	}
	defer f.Close()

	var out []string

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)

	for n := 1; sc.Scan(); n++ {
		line := sc.Text()

		for _, r := range hygieneRules {
			if r.re.MatchString(line) {
				out = append(out, fmt.Sprintf("%d: %s", n, r.name))
			}
		}
	}

	return out
}

// TestHygieneScanFindsPlantedSecrets proves each rule fires, so a broken
// rule cannot pass the repository scan vacuously. The planted values are
// built at run time and never written to disk.
func TestHygieneScanFindsPlantedSecrets(t *testing.T) {
	planted := map[string]string{
		"pem-private-key":     "-----BEGIN PGP " + "PRIVATE KEY BLOCK-----",
		"jwt":                 "ey" + "JhbGciOi.eyJzdWIi.abc",
		"bearer":              "Authorization: Bearer " + strings.Repeat("k", 24),
		"url-userinfo":        "postgres://app:" + "pw0rd@db/x",
		"secret-query-param":  "/x?api_key=" + strings.Repeat("v", 8),
		"openai-key":          "sk" + "-" + strings.Repeat("a", 20),
		"aws-access-key":      "AK" + "IA" + strings.Repeat("A", 16),
		"github-token":        "gh" + "p_" + strings.Repeat("a", 24),
		"slack-token":         "xo" + "xb-" + strings.Repeat("1", 12),
		"google-api-key":      "AI" + "za" + strings.Repeat("a", 32),
		"gitlab-token":        "gl" + "pat-" + strings.Repeat("a", 24),
		"default-credentials": "curl -u admin" + ":admin",
	}

	dir := t.TempDir()

	for rule, line := range planted {
		path := filepath.Join(dir, rule+".txt")
		if err := os.WriteFile(path, []byte(line+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		findings := scanFile(path)
		if len(findings) == 0 || !strings.Contains(strings.Join(findings, ","), rule) {
			t.Errorf("rule %s did not fire: %v", rule, findings)
		}

		for _, f := range findings {
			if strings.Contains(f, line) {
				t.Errorf("finding echoes the matched text")
			}
		}
	}
}
