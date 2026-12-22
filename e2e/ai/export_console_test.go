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
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/redact"
)

// liveFirst returns the first item of a live list whose field match accepts,
// or nil (the stack may hold none: the caller skips).
func liveFirst(t *testing.T, path string, match func(map[string]any) bool) map[string]any {
	t.Helper()

	status, body := rawGet(t, path)
	if status != http.StatusOK {
		t.Fatalf("GET %s: %d", path, status)
	}

	var page struct {
		Data []map[string]any `json:"data"`
	}

	_ = json.Unmarshal(body, &page)

	for _, it := range page.Data {
		if match(it) {
			return it
		}
	}

	return nil
}

func liveStr(m map[string]any, k string) string {
	s, _ := m[k].(string)

	return s
}

// exportConsole runs gctl-ro ai export --from-console and returns the
// manifest's kind and spec.
func exportConsole(t *testing.T, args ...string) (string, map[string]any, string) {
	t.Helper()

	r := runCLI(t, "EXP-1", CLIOpts{}, "gctl-ro", append([]string{"ai", "export", "--from-console"}, append(args, "-o", "json")...)...)
	if r.Code != 0 {
		t.Fatalf("export %v: exit %d", args[0], r.Code)
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	var m struct {
		Kind string         `json:"kind"`
		Spec map[string]any `json:"spec"`
	}

	if err := json.Unmarshal([]byte(r.Stdout), &m); err != nil {
		t.Fatalf("export %v: not JSON", args[0])
	}

	return m.Kind, m.Spec, r.Stderr
}

// EXP-1: gctl-ro exports a console application, a subscription, a catalog
// MCP server, an authz policy and a local authz entity, each into its
// Automation kind, with reads only.
func TestEXP1_ExportConsoleKinds(t *testing.T) {
	requireLive(t)

	org, env := orgEnv()
	v1 := "/management/organizations/" + org + "/environments/" + env

	t.Run("application", func(t *testing.T) { exp1Application(t, v1) })
	t.Run("subscription", exp1Subscription)
	t.Run("mcp-server", exp1McpServer)
	t.Run("authz-policy", exp1AuthzPolicy)
	t.Run("authz-entity", exp1AuthzEntity)

	if n := len(declarativeWrites(t)); n != 0 {
		t.Fatalf("%d write(s) during an export", n)
	}
}

func exp1Application(t *testing.T, v1 string) {
	t.Helper()

	app := liveFirst(t, v1+"/applications/_paged?size=50", func(a map[string]any) bool { return liveStr(a, "type") != "AGENT" })
	if app == nil {
		t.Skip("external-drift: no non-agent application")
	}

	kind, spec, _ := exportConsole(t, "application", liveStr(app, "id"))
	if kind != "Application" || spec["name"] != app["name"] || spec["hrid"] == "" {
		t.Fatalf("kind %s spec name %v", kind, spec["name"])
	}
}

func exp1Subscription(t *testing.T) {
	t.Helper()

	var sub, api map[string]any

	_, body := rawGet(t, v2Base+"/apis?perPage=200")

	var page struct {
		Data []map[string]any `json:"data"`
	}

	_ = json.Unmarshal(body, &page)

	for _, a := range page.Data {
		if sub = liveFirst(t, v2Base+"/apis/"+liveStr(a, "id")+"/subscriptions", func(map[string]any) bool { return true }); sub != nil {
			api = a

			break
		}
	}

	if sub == nil {
		t.Skip("external-drift: no subscription")
	}

	kind, spec, stderr := exportConsole(t, "subscription", liveStr(sub, "id"), "--parent", liveStr(api, "id"))
	if kind != "Subscription" || spec["planHrid"] == "" || spec["applicationHrid"] == "" || spec["apiHrid"] == "" ||
		spec["apiKeys"] != nil || !strings.Contains(stderr, "API keys are never exported") {
		t.Fatalf("kind %s spec %v", kind, spec)
	}
}

func exp1McpServer(t *testing.T) {
	t.Helper()

	srv := liveFirst(t, gammaBase+"/modules/aim/catalog/mcp-servers?perPage=50", func(map[string]any) bool { return true })
	if srv == nil {
		t.Skip("external-drift: no catalog MCP server")
	}

	kind, spec, _ := exportConsole(t, "mcp-server", liveStr(srv, "id"))
	conn, _ := spec["connection"].(map[string]any)

	if kind != "CatalogMcpServer" || conn["endpoint"] == "" || conn["auth"] == nil {
		t.Fatalf("kind %s spec %v", kind, spec)
	}
}

func exp1AuthzPolicy(t *testing.T) {
	t.Helper()

	pol := liveFirst(t, gammaBase+"/modules/authz/policies?page=1&perPage=50", func(map[string]any) bool { return true })
	if pol == nil {
		t.Skip("external-drift: no authz policy")
	}

	kind, spec, _ := exportConsole(t, "authz-policy", liveStr(pol, "id"))
	if kind != "AuthzPolicy" || spec["policyText"] != pol["policyText"] || spec["kind"] != nil {
		t.Fatalf("kind %s spec %v", kind, spec)
	}
}

func exp1AuthzEntity(t *testing.T) {
	t.Helper()

	ent := liveFirst(t, gammaBase+"/modules/authz/entities?page=1&perPage=100&source=local", func(e map[string]any) bool {
		return liveStr(e, "source") == "local"
	})
	if ent == nil {
		t.Skip("external-drift: no local authz entity")
	}

	kind, spec, _ := exportConsole(t, "authz-entity", liveStr(ent, "entityId"))
	if kind != "AuthzEntity" || spec["entityId"] != ent["entityId"] {
		t.Fatalf("kind %s spec %v", kind, spec)
	}

	if attrs, _ := spec["attributes"].(map[string]any); attrs != nil {
		for k := range attrs {
			if strings.HasPrefix(k, "_") {
				t.Fatalf("module attribute %s exported", k)
			}
		}
	}
}

// EXP-2: gctl-ro exports the whole environment into per-kind folders with a
// README, lists what it skipped and why, exits 0, writes no secret value
// and sends reads only; the bundle loads (diff reads it).
func TestEXP2_ExportAll(t *testing.T) {
	requireLive(t)

	dir := filepath.Join(t.TempDir(), "bundle")

	r := runCLI(t, "EXP-2", CLIOpts{}, "gctl-ro", "ai", "export", "--all", "-d", dir, "-o", "json")
	if r.Code != 0 {
		t.Fatalf("export --all: exit %d", r.Code)
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	var res struct {
		Placeholders     []string `json:"placeholders"`
		JSONPlaceholders []string `json:"jsonPlaceholders"`
		Skipped          []struct {
			Kind      string `json:"kind"`
			Reason    string `json:"reason"`
			WholeKind bool   `json:"wholeKind"`
		} `json:"skipped"`
		Objects int `json:"objects"`
	}

	if err := json.Unmarshal([]byte(r.Stdout), &res); err != nil || res.Objects == 0 || len(res.Skipped) == 0 {
		t.Fatalf("output: %v (%d objects, %d skipped)", err, res.Objects, len(res.Skipped))
	}

	files, kinds := scanExportBundle(t, dir)

	if files != res.Objects+1 {
		t.Fatalf("%d files for %d objects + README", files, res.Objects)
	}

	t.Logf("EXP-2: %d objects in %v, %d placeholders, %d skipped", res.Objects, kinds, len(res.Placeholders), len(res.Skipped))

	readme, _ := os.ReadFile(filepath.Join(dir, "README.md")) //nolint:gosec // the test's own temp dir
	for _, p := range res.Placeholders {
		if !strings.Contains(string(readme), p) {
			t.Errorf("README misses placeholder %s", p)
		}
	}

	if n := len(declarativeWrites(t)); n != 0 {
		t.Fatalf("%d write(s) during an export", n)
	}

	diffExportBundle(t, dir, res.Placeholders, res.JSONPlaceholders)
}

// scanExportBundle checks every file of an export bundle (no secret, no
// token) and counts the files, in all and per kind folder.
func scanExportBundle(t *testing.T, dir string) (int, map[string]int) {
	t.Helper()

	files := 0
	kinds := map[string]int{}

	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}

		data, err := os.ReadFile(p) //nolint:gosec // the test's own temp dir
		if err != nil {
			return err
		}

		if !strings.HasSuffix(p, "README.md") {
			assertManifestHasNoSecret(t, filepath.Base(p), data)
		}

		if liveToken != "" && strings.Contains(string(data), liveToken) {
			t.Errorf("%s holds the token", filepath.Base(p))
		}

		files++
		kinds[filepath.Base(filepath.Dir(p))]++

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	return files, kinds
}

// diffExportBundle checks that the bundle loads and plans: diff only
// reads. Every placeholder gets a synthetic value; a JSON placeholder (an
// AuthProfile's credentials) holds the whole object as JSON.
func diffExportBundle(t *testing.T, dir string, placeholders, jsonPlaceholders []string) {
	t.Helper()

	isJSON := map[string]bool{}
	for _, p := range jsonPlaceholders {
		isJSON[p] = true
	}

	envs := map[string]string{}
	for i, p := range placeholders {
		envs[p] = "dr-e2e-synthetic-" + declarativeItoa(i)
		if isJSON[p] {
			envs[p] = `{"type":"bearer","token":"` + envs[p] + `"}`
		}
	}

	d := runCLI(t, "EXP-2", CLIOpts{Env: envs}, "gctl-ro", "ai", "diff", "-f", dir, "--lint=warn", "-o", "json")
	if d.Code != 0 {
		t.Fatalf("diff of the bundle: exit %d\n%s", d.Code, firstLines(d.Stderr, 5))
	}

	if n := len(declarativeWrites(t)); n != 0 {
		t.Fatalf("%d write(s) during the diff", n)
	}
}

// EXP-3: an exported authz policy, authz entity and an API with pages pass
// the server dry run's hrid and page checks: an authz hrid has no '.' and
// an API's pages carry no source page id. Other findings (the source
// object holds the same entity id or path) are not this test's concern.
// Only PUT ?dryRun=true writes are sent.
func TestEXP3_ExportedObjectsPassServerDryRun(t *testing.T) {
	requireLive(t)

	if proxy.mode == modeReadonly {
		t.Skip("pending G0-nonpersist: run with E2E_MODE=nonpersist or write")
	}

	var manifests []string

	if pol := liveFirst(t, gammaBase+"/modules/authz/policies?page=1&perPage=50", func(map[string]any) bool { return true }); pol != nil {
		manifests = append(manifests, exp3Export(t, "authz-policy", liveStr(pol, "id")))
	}

	if ent := liveFirst(t, gammaBase+"/modules/authz/entities?page=1&perPage=100&source=local", func(e map[string]any) bool {
		return liveStr(e, "source") == "local" && strings.Contains(liveStr(e, "entityId"), ".")
	}); ent != nil {
		manifests = append(manifests, exp3Export(t, "authz-entity", liveStr(ent, "entityId")))
	}

	if api := exp3APIWithPages(t); api != "" {
		manifests = append(manifests, api)
	}

	if len(manifests) == 0 {
		t.Skip("external-drift: no authz policy, dotted local entity or API with pages")
	}

	for _, m := range manifests {
		exp3DryRun(t, m)
	}

	for _, w := range declarativeWrites(t) {
		if w.Method != http.MethodPut || !strings.Contains(w.Query, "dryRun=true") {
			t.Fatalf("a non-dry-run write was sent: %s %s", w.Method, w.Path)
		}
	}
}

var exp3EnvRE = regexp.MustCompile(`"env":\s*"(SECRET_[A-Z0-9_]+)"`)

// exp3Export exports one console object to a JSON manifest file and
// returns its path.
func exp3Export(t *testing.T, args ...string) string {
	t.Helper()

	r := runCLI(t, "EXP-3", CLIOpts{}, "gctl-ro", append([]string{"ai", "export", "--from-console"}, append(args, "-o", "json")...)...)
	if r.Code != 0 {
		t.Fatalf("export %s: exit %d", args[0], r.Code)
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	if strings.HasPrefix(args[0], "authz-") && strings.Contains(exp3Hrid(t, r.Stdout), ".") {
		t.Fatalf("export %s: the hrid has a '.', which the authz module refuses", args[0])
	}

	p := filepath.Join(t.TempDir(), args[0]+".json")
	if err := os.WriteFile(p, []byte(r.Stdout), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

func exp3Hrid(t *testing.T, manifest string) string {
	t.Helper()

	var m struct {
		Spec struct {
			Hrid string `json:"hrid"`
		} `json:"spec"`
	}

	_ = json.Unmarshal([]byte(manifest), &m)

	return m.Spec.Hrid
}

// exp3APIWithPages exports the first v4 API (of at most 20) whose export
// declares pages, or returns "".
func exp3APIWithPages(t *testing.T) string {
	t.Helper()

	_, body := rawGet(t, v2Base+"/apis?perPage=20")

	var page struct {
		Data []map[string]any `json:"data"`
	}

	_ = json.Unmarshal(body, &page)

	for _, a := range page.Data {
		if liveStr(a, "definitionVersion") != "V4" {
			continue
		}

		status, pages := rawGet(t, v2Base+"/apis/"+liveStr(a, "id")+"/pages")
		if status != http.StatusOK || !strings.Contains(string(pages), `"id"`) {
			continue
		}

		return exp3Export(t, "api", liveStr(a, "id"))
	}

	return ""
}

// exp3DryRun runs apply --dry-run on one exported manifest and fails on a
// hrid or page-id finding.
func exp3DryRun(t *testing.T, manifest string) {
	t.Helper()

	data, err := os.ReadFile(manifest) //nolint:gosec // the test's own temp file
	if err != nil {
		t.Fatal(err)
	}

	envs := map[string]string{}
	for i, m := range exp3EnvRE.FindAllStringSubmatch(string(data), -1) {
		envs[m[1]] = "dr-e2e-synthetic-" + declarativeItoa(i)
	}

	r := runCLI(t, "EXP-3", CLIOpts{Env: envs}, "gctl", "ai", "apply", "-f", manifest, "--dry-run", "--lint=warn", "-o", "json")
	if r.Code != 0 && r.Code != 7 {
		t.Fatalf("dry run of %s: exit %d\n%s", filepath.Base(manifest), r.Code, firstLines(r.Stderr, 5))
	}

	for _, it := range declarativeResult(t, r).Items {
		for _, f := range it.Findings.Severe {
			if strings.Contains(f, "[hrid]") || strings.Contains(f, "does not belong to this API") {
				t.Errorf("%s %s: the server refuses the export: %s", it.Kind, it.Hrid, f)
			}
		}
	}
}

func firstLines(s string, n int) string {
	lines := strings.SplitN(s, "\n", n+1)
	if len(lines) > n {
		lines = lines[:n]
	}

	return strings.Join(lines, "\n")
}

// assertManifestHasNoSecret parses an exported manifest and checks every
// string: none matches a secret value pattern, and a secret-named field
// holds no literal (a valueFrom placeholder, a mask or a reference only).
func assertManifestHasNoSecret(t *testing.T, name string, data []byte) {
	t.Helper()

	var doc any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Errorf("%s is not YAML", name)

		return
	}

	var walk func(key string, v any)

	walk = func(key string, v any) {
		switch n := v.(type) {
		case map[string]any:
			for k, c := range n {
				walk(k, c)
			}
		case []any:
			for _, c := range n {
				walk(key, c)
			}
		case string:
			if redact.String(n) != n {
				t.Errorf("%s: a value under %s matches a secret value pattern (length %d)", name, key, len(n))
			}

			if redact.IsSecretKey(key) && n != "" && n != redact.Mask && !redact.IsReference(n) {
				t.Errorf("%s: %s holds a literal (length %d)", name, key, len(n))
			}
		}
	}

	walk("", doc)
}
