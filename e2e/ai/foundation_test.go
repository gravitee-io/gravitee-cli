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
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/gamma"
)

// WP0 live tests (E0.x). E0.1–E0.6 are read-only (every request is a GET);
// E0.7 is the write-mode smoke and runs only with E2E_MODE=write.

// gammaBase and autoBase use GCTL_ORG and GCTL_ENV (default DEFAULT); they
// are set by TestMain (review F9).
var (
	gammaBase string
	autoBase  string
	v2Base    string
)

func setBases() {
	org, env := orgEnv()
	gammaBase = "/gamma/organizations/" + url.PathEscape(org) + "/environments/" + url.PathEscape(env)
	autoBase = "/automation/organizations/" + url.PathEscape(org) + "/environments/" + url.PathEscape(env)
	v2Base = "/management/v2/organizations/" + url.PathEscape(org) + "/environments/" + url.PathEscape(env)
}

// orgEnv returns GCTL_ORG and GCTL_ENV, each DEFAULT when unset.
func orgEnv() (org, env string) {
	org, env = os.Getenv("GCTL_ORG"), os.Getenv("GCTL_ENV")
	if org == "" {
		org = "DEFAULT"
	}

	if env == "" {
		env = "DEFAULT"
	}

	return org, env
}

func envelope(t *testing.T, stderr string) map[string]any {
	t.Helper()

	var env map[string]map[string]any
	if err := json.Unmarshal([]byte(stderr), &env); err != nil {
		t.Fatalf("stderr is not one JSON error envelope")
	}

	return env["error"]
}

// E0.1: a bogus token gives exit 3 with an AUTH envelope.
func TestE01_BogusTokenIsAuth(t *testing.T) {
	requireLive(t)

	r := runCLI(t, "E0.1", CLIOpts{Token: "bogus-" + runID}, "gctl", "ai", "version", "-o", "json")
	if r.Code != 3 || envelope(t, r.Stderr)["code"] != "AUTH" || r.Stdout != "" {
		t.Fatalf("exit %d, want 3 with an AUTH envelope and empty stdout", r.Code)
	}
}

// E0.2: gctl-ro ai --help exits 0; a write verb is absent from gctl-ro.
func TestE02_ReadOnlyTree(t *testing.T) {
	if r := runCLI(t, "E0.2", CLIOpts{NoCreds: true}, "gctl-ro", "ai", "--help"); r.Code != 0 {
		t.Fatalf("gctl-ro ai --help exit %d", r.Code)
	}

	if r := runCLI(t, "E0.2", CLIOpts{NoCreds: true}, "gctl-ro", "ai", "authz", "policy", "create"); r.Code != 2 {
		t.Fatalf("gctl-ro ai authz policy create exit %d, want 2", r.Code)
	}
}

// E0.3 (G1): the PAT is accepted as a Bearer on /gamma and /automation.
// The PAT was minted by the stack owner, so only the read half of spike S1 runs here.
func TestE03_BearerAcceptedOnGammaAndAutomation(t *testing.T) {
	requireLive(t)

	if status, _ := rawGet(t, gammaBase+"/modules/aim/_settings"); status != http.StatusOK {
		t.Fatalf("GET {AIM}/_settings with the PAT: %d, want 200", status)
	}

	status, body := rawGet(t, autoBase+"/aim/mcp-proxies/dr-e2e-"+runID+"-absent")

	var b struct {
		TechnicalCode string `json:"technicalCode"`
	}

	_ = json.Unmarshal(body, &b)

	if status != http.StatusNotFound || b.TechnicalCode != "hrid.notFound" {
		t.Fatalf("GET {AUTO}/aim/mcp-proxies/<absent>: %d %q, want 404 hrid.notFound (not 401)", status, b.TechnicalCode)
	}
}

// E0.4: no context exits 3 before any HTTP request (05 F14).
func TestE04_NoContextExitsBeforeHTTP(t *testing.T) {
	requireLive(t)

	r := runCLI(t, "E0.4", CLIOpts{NoCreds: true}, "gctl", "ai", "version", "-o", "json")
	if r.Code != 3 {
		t.Fatalf("exit %d, want 3", r.Code)
	}

	if n := len(requestsOf(t)); n != 0 {
		t.Fatalf("the proxy saw %d requests from a no-context run", n)
	}
}

var semverRE = regexp.MustCompile(`^\d+\.\d+\.\d+`)

func rawModules(t *testing.T) map[string]string {
	t.Helper()

	status, body := rawGet(t, gammaBase+"/modules")
	if status != http.StatusOK {
		t.Fatalf("raw GET modules: %d", status)
	}

	var mods []struct {
		ID      string `json:"id"`
		Version string `json:"version"`
	}

	if err := json.Unmarshal(body, &mods); err != nil {
		t.Fatal("raw modules are not JSON")
	}

	out := map[string]string{}
	for _, m := range mods {
		out[m.ID] = m.Version
	}

	return out
}

func canonical(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+m[k])
	}

	return strings.Join(parts, ",")
}

// E0.5: the WP0 plumbing end to end on the live stack: `gctl ai version`
// through the hardened client, hook, service, redaction and printer. The
// module map and the verdict are recomputed from raw GETs (sandwich rule).
func TestE05_VersionLive(t *testing.T) {
	requireLive(t)

	var out struct {
		Server struct {
			APIM    string            `json:"apim"`
			Modules map[string]string `json:"modules"`
		} `json:"server"`
		Verified bool `json:"verified"`
	}

	cli := func() string {
		r := runCLI(t, "E0.5", CLIOpts{}, "gctl", "ai", "version", "-o", "json")
		if r.Code != 0 {
			t.Fatalf("exit %d", r.Code)
		}

		assertNoSecrets(t, r.Stdout, r.Stderr)

		if err := json.Unmarshal([]byte(r.Stdout), &out); err != nil {
			t.Fatal("stdout is not one JSON document")
		}

		return canonical(out.Server.Modules)
	}

	sandwich(t, func() string { return canonical(rawModules(t)) }, cli)

	if !semverRE.MatchString(out.Server.Modules["aim"]) || out.Server.APIM != out.Server.Modules["apim"] {
		t.Fatalf("aim=%q apim=%q", out.Server.Modules["aim"], out.Server.APIM)
	}

	if out.Verified != gamma.IsVerified(out.Server.Modules) {
		t.Fatal("verified verdict does not match the verified matrix")
	}

	for _, rec := range requestsOf(t) {
		if rec.Method != http.MethodGet {
			t.Fatalf("version sent %s %s", rec.Method, rec.Path)
		}
	}
}

// E0.6: gctl-ro runs the same read through the guard, GET only.
func TestE06_ReadOnlyVersionLive(t *testing.T) {
	requireLive(t)

	r := runCLI(t, "E0.6", CLIOpts{}, "gctl-ro", "ai", "version", "-o", "json")
	if r.Code != 0 {
		t.Fatalf("exit %d", r.Code)
	}

	reqs := requestsOf(t)
	if len(reqs) == 0 {
		t.Fatal("the live test made no request (it would pass offline)")
	}

	for _, rec := range reqs {
		if rec.Method != http.MethodGet {
			t.Fatalf("gctl-ro sent %s %s", rec.Method, rec.Path)
		}
	}
}

// E0.7 (G0-write smoke): create a dr-e2e-<runid8>- object through a plain,
// safe route, read it back, delete it, and check that the sweeper finds
// nothing of this run. The object is a v4 HTTP proxy API that is never
// started or deployed (no plan, no gateway effect); every call goes through
// the write fence, which registers the created id.
func TestE07_DisposableWriteRoundTrip(t *testing.T) {
	requireWrite(t)

	name := runPrefix() + "smoke"
	body := map[string]any{
		"name": name, "apiVersion": "1.0", "definitionVersion": "V4", "type": "PROXY",
		"description": "gctl ai e2e write smoke; deleted by the run that created it",
		"listeners": []any{map[string]any{
			"type": "HTTP", "paths": []any{map[string]any{"path": "/" + name + "/"}},
			"entrypoints": []any{map[string]any{"type": "http-proxy"}},
		}},
		"endpointGroups": []any{map[string]any{
			"name": "default-group", "type": "http-proxy",
			"endpoints": []any{map[string]any{
				"name": "default", "type": "http-proxy", "configuration": map[string]any{"target": "https://api.example.com"},
			}},
		}},
	}

	status, out := rawDoJSON(t, http.MethodPost, v2Base+"/apis", body)
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("create: %d %s, want 201", status, technicalCode(out))
	}

	var created struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		State string `json:"state"`
	}

	if err := json.Unmarshal(out, &created); err != nil || created.ID == "" {
		t.Fatal("create: no id in the response")
	}

	apiPath := v2Base + "/apis/" + url.PathEscape(created.ID)
	deleted := false

	t.Cleanup(func() {
		if !deleted {
			code, _ := rawDoJSON(t, http.MethodDelete, apiPath, nil)
			t.Logf("cleanup delete: %d", code)
		}
	})

	status, out = rawGet(t, apiPath)
	if err := json.Unmarshal(out, &created); status != http.StatusOK || err != nil || created.Name != name {
		t.Fatalf("read back: %d, name matches %v", status, created.Name == name)
	}

	if created.State == "STARTED" {
		t.Fatal("the smoke API must never be started")
	}

	if status, out = rawDoJSON(t, http.MethodDelete, apiPath, nil); status != http.StatusNoContent && status != http.StatusOK {
		t.Fatalf("delete: %d %s, want 204", status, technicalCode(out))
	}

	deleted = true

	if status, _ = rawGet(t, apiPath); status != http.StatusNotFound {
		t.Fatalf("read after delete: %d, want 404", status)
	}

	if hits, err := findRun(t.Logf); err != nil || len(hits) != 0 {
		t.Fatalf("the sweeper still finds %d object(s) of this run (list error: %v)", len(hits), err)
	}

	for _, rec := range requestsOf(t) {
		if rec.Blocked {
			t.Fatalf("the fence blocked %s %s", rec.Method, rec.Path)
		}
	}
}

// technicalCode returns the error body's technicalCode, never its message.
func technicalCode(body []byte) string {
	var b struct {
		TechnicalCode string `json:"technicalCode"`
	}

	_ = json.Unmarshal(body, &b)

	return "technicalCode=" + b.TechnicalCode
}
