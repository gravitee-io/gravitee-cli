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
//go:build e2e_gamma

package aie2e

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gravitee.io/gctl/internal/redact"
)

// Helpers of the live tests (K5.x, K5b.x).

// agentRun runs gctl ai <args> -o json and fails on a non-zero exit. Every
// stdout is scanned for secrets.
func agentRun(t *testing.T, id string, args ...string) map[string]any {
	t.Helper()

	r := runCLI(t, id, CLIOpts{}, "gctl", append(append([]string{"ai"}, args...), "-o", "json")...)
	if r.Code != 0 {
		first, _, _ := strings.Cut(r.Stderr, "\n")
		t.Fatalf("gctl ai %s: exit %d (%s)", strings.Join(args, " "), r.Code, first)
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	var doc map[string]any
	if err := json.Unmarshal([]byte(r.Stdout), &doc); err != nil {
		t.Fatalf("gctl ai %s: stdout is not one JSON object", strings.Join(args, " "))
	}

	return doc
}

// agentCode runs gctl ai <args> -o json and returns the exit code only.
func agentCode(t *testing.T, id string, args ...string) int {
	t.Helper()

	r := runCLI(t, id, CLIOpts{}, "gctl", append(append([]string{"ai"}, args...), "-o", "json")...)
	assertNoSecretsOnStderr(t, r.Stderr)

	return r.Code
}

// assertNoSecretsOnStderr checks the error envelope (one JSON document).
func assertNoSecretsOnStderr(t *testing.T, stderr string) {
	t.Helper()

	if strings.TrimSpace(stderr) == "" {
		return
	}

	assertNoSecrets(t, stderr, "")
}

// agentNoSecretText checks a text output (-o table, -o id): neither stream
// carries the live token or matches a secret value pattern. It reports
// lengths only, never values.
func agentNoSecretText(t *testing.T, stdout, stderr string) {
	t.Helper()

	if liveToken != "" && strings.Contains(stdout+stderr, liveToken) {
		t.Errorf("the live token appears in the CLI output (rule: live-token)")
	}

	for name, s := range map[string]string{"stdout": stdout, "stderr": stderr} {
		if redact.String(s) != s {
			t.Errorf("%s matches a secret value pattern (length %d)", name, len(s))
		}
	}
}

// nonGET counts this test's non-GET proxy records from index from.
func nonGET(t *testing.T, from int) int {
	t.Helper()

	n := 0

	for i, r := range requestsOf(t) {
		if i >= from && r.Method != http.MethodGet {
			n++
		}
	}

	return n
}

// agentConfirmed runs a write or dangerous leaf the way an agent does: a dry
// run (which must change nothing but the declared preflight POSTs), then
// the same command with the plan's token. It returns the action.
func agentConfirmed(t *testing.T, id string, preflight int, args ...string) map[string]any {
	t.Helper()

	before := len(requestsOf(t))
	plan := agentRun(t, id, append(args, "--dry-run")...)

	if n := nonGET(t, before); n != preflight {
		t.Fatalf("dry run of %s made %d non-GET request(s), want %d", strings.Join(args, " "), n, preflight)
	}

	token, _ := plan["confirmToken"].(string)
	if token == "" || plan["dryRun"] != true {
		t.Fatalf("dry run of %s printed no plan token", strings.Join(args, " "))
	}

	return agentRun(t, id, append(args, "--confirm", token)...)
}

// agentUnchanged re-runs an idempotent write and requires that it sends
// nothing (zero non-GET requests).
func agentUnchanged(t *testing.T, id string, args ...string) map[string]any {
	t.Helper()

	before := len(requestsOf(t))
	out := agentRun(t, id, args...)

	if n := nonGET(t, before); n != 0 {
		t.Fatalf("idempotent re-run of %s sent %d non-GET request(s), want 0", strings.Join(args, " "), n)
	}

	return out
}

// agentGone requires a raw GET of path to answer 404.
func agentGone(t *testing.T, path string) {
	t.Helper()

	if status, _ := rawGet(t, path); status != http.StatusNotFound {
		t.Fatalf("raw GET after delete: %d, want 404", status)
	}
}

// agentFile writes a test input file.
func agentFile(t *testing.T, name, content string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

// str reads a string field of an action or document.
func str(m map[string]any, k string) string {
	s, _ := m[k].(string)

	return s
}

// rawJSON GETs path and decodes the object (fails unless 200).
func rawJSON(t *testing.T, path string) map[string]any {
	t.Helper()

	status, body := rawGet(t, path)
	if status != http.StatusOK {
		t.Fatalf("raw GET: %d", status)
	}

	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal("raw GET is not one JSON object")
	}

	return m
}

// totalCount reads pagination.totalCount of a raw list.
func totalCount(t *testing.T, path string) int {
	t.Helper()

	m := rawJSON(t, path)
	pg, _ := m["pagination"].(map[string]any)
	n, _ := pg["totalCount"].(float64)

	return int(n)
}

// agentSkillPackage builds an Agent Skills package: a zip with one SKILL.md
// whose front matter names the skill.
func agentSkillPackage(t *testing.T, name, description, body string) []byte {
	t.Helper()

	var buf bytes.Buffer

	zw := zip.NewWriter(&buf)

	w, err := zw.Create(name + "/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}

	_, _ = fmt.Fprintf(w, "---\nname: %s\ndescription: %s\n---\n%s\n", name, description, body)

	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

// rawUploadSkill POSTs a skill package through the safety proxy as
// multipart/form-data (part "file"), the one create route gctl does not
// ship (client.GraviteeClient has no multipart method).
func rawUploadSkill(t *testing.T, pkg []byte) (int, []byte) {
	t.Helper()

	if proxy == nil {
		t.Fatal(errNoProxy)
	}

	var body bytes.Buffer

	mw := multipart.NewWriter(&body)

	part, err := mw.CreateFormFile("file", "skill.zip")
	if err != nil {
		t.Fatal(err)
	}

	_, _ = part.Write(pkg)
	_ = mw.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, proxy.URL()+gammaBase+"/modules/aim/catalog/skills", &body)
	if err != nil {
		t.Fatal("invalid request")
	}

	req.Header.Set("Authorization", "Bearer "+liveToken)
	req.Header.Set("User-Agent", "gctl-e2e-raw (agent="+rawTag(t)+")")
	req.Header.Set("Content-Type", mw.FormDataContentType())

	resp, err := rawClient.Do(req)
	if err != nil {
		t.Fatalf("skill upload: transport error %T", err)
	}
	defer resp.Body.Close()

	out, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	return resp.StatusCode, out
}
