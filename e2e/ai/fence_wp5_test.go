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
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"strings"
	"testing"
)

// Fence registrations of wp5-agent (agents, catalog, A2A proxies).
//
// Catalog creates name the new object at /definition/name (SB-AG-1,
// SB-CAT-1); /name is kept for any other area that creates on a collection
// of the same name. An A2A import names it at /api/name (SB-A2A-1).
//
// Non-persisting POSTs (G0-nonpersist): the A2A context-path check, the A2A
// import and reimport previews and the agent card parser store nothing
// (SB-A2A-1, SB-AG-1: before/after counts unchanged; SB-A2A-1b: the
// reimport preview left the proxy and its deployment state unchanged).
// The remote knowledge fetch stores nothing (SB-CAT-1: knowledge count
// unchanged; K5b.3 checks it again).
// The card fetch stores nothing either (spec: "never stored"; K5b.6 checks
// the agent count around it); the server makes one outbound GET of the
// card URL, which the tests point only at example.com or a refused host.
// The agent-provider connection test and the Azure deployment listing
// store nothing (spec; WP5-R6: catalog source count unchanged). Both call a
// third party when the body lets them, so their rules read the body
// (SEC-WP5C1-05): _test passes only a google-agent (or run-named, unknown)
// plugin whose configuration names no URL off the in-test host and, when it
// is not empty, a token_uri on it (the plugin refuses any token_uri but
// Google's before a call), and a sourceId only of this run;
// azure-deployments passes only without an azureToken and with no
// discoveryCredentialId but this run's (the server refuses those before it
// signs in to Azure).
func init() {
	registerCreateCollection("agents", "/definition/name", "/name")
	registerCreateCollection("sources", "/definition/name", "/name")
	registerCreateCollection("models", "/definition/name", "/name")
	registerCreateCollection("knowledge", "/definition/name", "/name")
	registerCreateCollection("definition", "/api/name")
	registerCreateCollection("skills", "/definition/name", "/name")
	registerCreateBodyIdentity("skills", skillPackageNames)

	const aim = `^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim`

	registerNonpersist("POST", aim+`/a2a-proxies/_verify/paths$`)
	registerNonpersist("POST", aim+`/a2a-proxies/_import/preview$`)
	registerNonpersist("POST", aim+`/a2a-proxies/[^/]+/_import/preview$`)
	registerNonpersist("POST", aim+`/catalog/agents/_parseCard$`)
	registerNonpersist("POST", aim+`/catalog/agents/_fetchCard$`)
	registerNonpersist("POST", aim+`/catalog/knowledge/_fetchRemote$`)
	registerNonpersist("POST", aim+`/catalog/sources/_discover$`)
	registerNonpersistBody("POST", aim+`/catalog/sources/_test$`, providerTestBodyAllowed)
	registerNonpersistBody("POST", aim+`/catalog/sources/azure-deployments$`, azureDeploymentsBodyAllowed)
}

// providerTestBodyAllowed admits an agent-provider connection test that
// cannot reach a third party: providerId absent (400), "google-agent" or
// this run's (unknown plugin, 400); sourceId absent or this run's (the
// server would use the stored credential); configuration absent, a JSON
// object or a string holding one, in which every URL (also inside a nested
// JSON string, such as a service account key) is on the in-test host, and
// which, when not empty, names at least one token_uri.
func providerTestBodyAllowed(doc any, owned func(string) bool) bool {
	m, ok := doc.(map[string]any)
	if !ok {
		return false
	}

	if !ownedOrAbsent(m, "sourceId", owned) {
		return false
	}

	switch pid := m["providerId"].(type) {
	case nil:
	case string:
		if pid != "google-agent" && (pid == "" || !owned(pid)) {
			return false
		}
	default:
		return false
	}

	var cfg map[string]any

	switch c := m["configuration"].(type) {
	case nil:
		return true
	case map[string]any:
		cfg = c
	case string:
		if json.Unmarshal([]byte(c), &cfg) != nil || cfg == nil {
			return false
		}
	default:
		return false
	}

	tokenURIs, ok := urlsOnTestHost(cfg, "")

	return ok && (len(cfg) == 0 || tokenURIs > 0)
}

// urlsOnTestHost walks a decoded configuration (strings holding a JSON
// object are walked decoded): ok is false when any string that looks like
// a URL, or any token_uri, is not an http(s) URL on the in-test host; it
// counts the token_uri values.
func urlsOnTestHost(v any, key string) (tokenURIs int, ok bool) {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			n, sub := urlsOnTestHost(x, k)
			if !sub {
				return 0, false
			}

			tokenURIs += n
		}
	case []any:
		for _, x := range t {
			n, sub := urlsOnTestHost(x, key)
			if !sub {
				return 0, false
			}

			tokenURIs += n
		}
	case string:
		var obj map[string]any
		if strings.HasPrefix(strings.TrimSpace(t), "{") && json.Unmarshal([]byte(t), &obj) == nil {
			return urlsOnTestHost(obj, key)
		}

		if key != "token_uri" && !strings.Contains(t, "://") {
			return 0, true
		}

		u, err := url.Parse(t)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() != wp5StackHost() || u.User != nil {
			return 0, false
		}

		if key == "token_uri" {
			return 1, true
		}
	default:
		if key == "token_uri" {
			return 0, false
		}
	}

	return tokenURIs, true
}

// azureDeploymentsBodyAllowed admits an Azure deployment listing the
// server refuses before it signs in: no azureToken (absent, null or empty)
// and no discoveryCredentialId but a run-named or run-registered one.
func azureDeploymentsBodyAllowed(doc any, owned func(string) bool) bool {
	m, ok := doc.(map[string]any)
	if !ok {
		return false
	}

	if v, present := m["azureToken"]; present && v != nil && v != "" {
		return false
	}

	return ownedOrAbsent(m, "discoveryCredentialId", owned)
}

// ownedOrAbsent reports whether m[key] is absent, null or a non-empty
// string this run owns (a run-registered id or a run-prefixed name).
func ownedOrAbsent(m map[string]any, key string, owned func(string) bool) bool {
	v, present := m[key]
	if !present || v == nil {
		return true
	}

	id, isStr := v.(string)

	return isStr && id != "" && owned(id)
}

// skillPackageNames reads the names a skill upload gives the new skill: the
// body must be multipart/form-data with exactly one part, "file", a zip
// holding exactly one SKILL.md whose front matter has a name. Anything else
// reads no name, which refuses the upload.
func skillPackageNames(r *http.Request, body []byte) []string {
	media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "multipart/form-data" || params["boundary"] == "" {
		return nil
	}

	mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])

	var pkg []byte

	for parts := 0; ; parts++ {
		part, perr := mr.NextPart()
		if errors.Is(perr, io.EOF) {
			break
		}

		if perr != nil || parts > 0 || part.FormName() != "file" {
			return nil
		}

		if pkg, perr = io.ReadAll(io.LimitReader(part, 10<<20)); perr != nil {
			return nil
		}
	}

	zr, err := zip.NewReader(bytes.NewReader(pkg), int64(len(pkg)))
	if err != nil {
		return nil
	}

	var names []string

	manifests := 0

	for _, f := range zr.File {
		if !strings.EqualFold(path.Base(strings.ReplaceAll(f.Name, "\\", "/")), "SKILL.md") {
			continue
		}

		manifests++

		rc, err := f.Open()
		if err != nil {
			return nil
		}

		text, err := io.ReadAll(io.LimitReader(rc, 1<<20))
		_ = rc.Close()

		if err != nil {
			return nil
		}

		names = append(names, frontMatterNames(string(text))...)
	}

	if manifests != 1 {
		return nil
	}

	return names
}

// frontMatterNames returns every "name:" value of the YAML front matter
// (between the first two "---" lines), unquoted; none without front matter.
func frontMatterNames(text string) []string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return nil
	}

	var names []string

	for _, l := range lines[1:] {
		if strings.TrimSpace(l) == "---" {
			return names
		}

		if k, v, ok := strings.Cut(l, ":"); ok && strings.TrimSpace(k) == "name" {
			names = append(names, strings.Trim(strings.TrimSpace(v), `"'`))
		}
	}

	return nil
}

// The skill upload fence (completion r1 s5): a multipart create on skills
// passes only when the package's one SKILL.md names this run's skill.
func TestSafetyProxySkillUploadFence(t *testing.T) {
	up, hits := fenceUpstream(t)
	p := writeProxy(t, up.URL)

	upload := func(fields map[string][]byte) (string, string) {
		var body bytes.Buffer

		mw := multipart.NewWriter(&body)
		for name, data := range fields {
			w, _ := mw.CreateFormFile(name, name+".zip")
			_, _ = w.Write(data)
		}

		_ = mw.Close()

		return body.String(), mw.FormDataContentType()
	}

	zipOf := func(files map[string]string) []byte {
		var buf bytes.Buffer

		zw := zip.NewWriter(&buf)
		for name, text := range files {
			w, _ := zw.Create(name)
			_, _ = w.Write([]byte(text))
		}

		_ = zw.Close()

		return buf.Bytes()
	}

	own := "---\nname: dr-e2e-abcd1234-skill\ndescription: d\n---\nbody\n"
	foreign := "---\nname: team-skill\n---\nbody\n"

	for _, c := range []struct {
		name   string
		fields map[string][]byte
		want   int
	}{
		{"this run's skill", map[string][]byte{"file": zipOf(map[string]string{"s/SKILL.md": own})}, http.StatusOK},
		{"another name", map[string][]byte{"file": zipOf(map[string]string{"s/SKILL.md": foreign})}, http.StatusForbidden},
		{"two manifests", map[string][]byte{"file": zipOf(map[string]string{"a/SKILL.md": own, "b/skill.md": foreign})}, http.StatusForbidden},
		{"two manifests of this run", map[string][]byte{"file": zipOf(map[string]string{"a/SKILL.md": own, "b/SKILL.md": own})}, http.StatusForbidden},
		{"no manifest", map[string][]byte{"file": zipOf(map[string]string{"README.md": own})}, http.StatusForbidden},
		{"a second part", map[string][]byte{"file": zipOf(map[string]string{"s/SKILL.md": own}), "extra": []byte("x")}, http.StatusForbidden},
		{"not a zip", map[string][]byte{"file": []byte(own)}, http.StatusForbidden},
		{"no front matter", map[string][]byte{"file": zipOf(map[string]string{"s/SKILL.md": "name: dr-e2e-abcd1234-skill\n"})}, http.StatusForbidden},
		{"a second name", map[string][]byte{"file": zipOf(map[string]string{"s/SKILL.md": "---\nname: dr-e2e-abcd1234-s\nmetadata:\n  name: team\n---\n"})}, http.StatusForbidden},
	} {
		body, ct := upload(c.fields)
		if code := send(t, p, http.MethodPost, tAIM+"/catalog/skills", body, "Content-Type", ct); code != c.want {
			t.Errorf("%s: got %d, want %d", c.name, code, c.want)
		}
	}

	var twice bytes.Buffer

	mw := multipart.NewWriter(&twice)
	for _, text := range []string{foreign, own} { // the last part would win
		w, _ := mw.CreateFormFile("file", "s.zip")
		_, _ = w.Write(zipOf(map[string]string{"s/SKILL.md": text}))
	}

	_ = mw.Close()

	if code := send(t, p, http.MethodPost, tAIM+"/catalog/skills", twice.String(), "Content-Type", mw.FormDataContentType()); code != http.StatusForbidden {
		t.Errorf("two file parts: got %d, want 403", code)
	}

	if code := send(t, p, http.MethodPost, tAIM+"/catalog/skills", "plain text", "Content-Type", "text/plain"); code != http.StatusForbidden {
		t.Errorf("a non-multipart upload: got %d, want 403", code)
	}

	if hits.Load() != 1 {
		t.Fatalf("upstream hits %d, want 1", hits.Load())
	}
}

// The provider probe fence (SEC-WP5C1-05): source _test and
// azure-deployments pass only bodies that cannot reach a third party or
// use a stored credential of another owner.
func TestWP5FenceProviderProbes(t *testing.T) {
	const mine = "11111111-2222-4333-8444-555555555555"

	up, hits := fenceUpstream(t)
	p := writeProxy(t, up.URL)
	p.Register(mine)

	host := wp5StackHost()
	sa := func(tokenURI string) string {
		b, _ := json.Marshal(map[string]any{"type": "service_account", "client_email": "sa@example.com", "token_uri": tokenURI})

		return string(b)
	}
	cfg := func(tokenURI string, extra ...string) string {
		c := map[string]any{"authentication": map[string]any{"type": "SERVICE_ACCOUNT_KEY", "serviceAccountKey": sa(tokenURI)}, "projectId": "dr-e2e-abcd1234-p"}
		for i := 0; i+1 < len(extra); i += 2 {
			c[extra[i]] = extra[i+1]
		}

		b, _ := json.Marshal(c)

		return string(b)
	}
	body := func(fields ...any) string {
		m := map[string]any{}
		for i := 0; i+1 < len(fields); i += 2 {
			k, _ := fields[i].(string)
			m[k] = fields[i+1]
		}

		b, _ := json.Marshal(m)

		return string(b)
	}
	local := "http://" + host + ":4567/token"

	allowed, refused := http.StatusOK, http.StatusForbidden

	for _, c := range []struct {
		name, path, body string
		want             int
	}{
		{"test: in-test token_uri", "_test", body("providerId", "google-agent", "configuration", cfg(local)), allowed},
		{"test: config as an object", "_test", body("providerId", "google-agent", "configuration", map[string]any{"k": map[string]any{"token_uri": local}}), allowed},
		{"test: empty config", "_test", body("providerId", "google-agent", "configuration", "{}"), allowed},
		{"test: no providerId", "_test", body("configuration", "{}"), allowed},
		{"test: run-named plugin", "_test", body("providerId", "dr-e2e-abcd1234-none", "configuration", "{}"), allowed},
		{"test: own source", "_test", body("providerId", "google-agent", "sourceId", mine, "configuration", cfg(local)), allowed},
		{"test: another token_uri host", "_test", body("providerId", "google-agent", "configuration", cfg("https://oauth2.example.com/token")), refused},
		{"test: no token_uri", "_test", body("providerId", "google-agent", "configuration", `{"projectId":"p","authentication":{"type":"APPLICATION_DEFAULT"}}`), refused},
		{"test: another URL", "_test", body("providerId", "google-agent", "configuration", cfg(local, "endpoint", "https://example.com/x")), refused},
		{"test: userinfo", "_test", body("providerId", "google-agent", "configuration", cfg("http://u:p@"+host+"/token")), refused},
		{"test: non-http scheme", "_test", body("providerId", "google-agent", "configuration", cfg("file://"+host+"/token")), refused},
		{"test: token_uri not a URL", "_test", body("providerId", "google-agent", "configuration", cfg(host+"/token")), refused},
		{"test: token_uri a number", "_test", body("providerId", "google-agent", "configuration", map[string]any{"token_uri": 1}), refused},
		{"test: azure plugin", "_test", body("providerId", "azure-foundry", "configuration", "{}"), refused},
		{"test: bedrock plugin", "_test", body("providerId", "aws-bedrock-agentcore", "configuration", "{}"), refused},
		{"test: empty providerId", "_test", body("providerId", "", "configuration", "{}"), refused},
		{"test: providerId not a string", "_test", body("providerId", 1), refused},
		{"test: foreign source", "_test", body("providerId", "google-agent", "sourceId", "99999999-2222-4333-8444-555555555555", "configuration", cfg(local)), refused},
		{"test: sourceId empty", "_test", body("sourceId", ""), refused},
		{"test: config not JSON", "_test", body("providerId", "google-agent", "configuration", "nope"), refused},
		{"test: config a list", "_test", body("providerId", "google-agent", "configuration", []any{}), refused},
		{"test: not an object", "_test", `[]`, refused},
		{"azure: no token, no credential", "azure-deployments", body("subscriptionId", "s", "resourceGroup", "r", "accountName", "a"), allowed},
		{"azure: empty token", "azure-deployments", body("subscriptionId", "s", "azureToken", ""), allowed},
		{"azure: run-named credential", "azure-deployments", body("subscriptionId", "s", "discoveryCredentialId", "dr-e2e-abcd1234-cred"), allowed},
		{"azure: a token", "azure-deployments", body("subscriptionId", "s", "azureToken", "eyJ0eXAi"), refused},
		{"azure: another credential", "azure-deployments", body("subscriptionId", "s", "discoveryCredentialId", "team-azure"), refused},
		{"azure: credential not a string", "azure-deployments", body("discoveryCredentialId", []any{"dr-e2e-abcd1234-cred"}), refused},
		{"azure: not JSON", "azure-deployments", `subscriptionId: s`, refused},
	} {
		if code := send(t, p, http.MethodPost, tAIM+"/catalog/sources/"+c.path, c.body); code != c.want {
			t.Errorf("%s: got %d, want %d", c.name, code, c.want)
		}
	}

	if hits.Load() != 9 {
		t.Fatalf("upstream hits %d, want 9", hits.Load())
	}
}
