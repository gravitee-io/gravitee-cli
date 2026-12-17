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
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/redact"
)

// Secret-output live canaries on a run-owned plain v4 PROXY API with an API-key
// plan and one accepted subscription (what 'ai bundle init --template proxy'
// creates). The server-generated key is the canary:
//   - gctl and gctl-ro apim api-key list never print it (table, json, yaml,
//     id), json keeps the key id and shows the mask;
//   - ai subscription key reveal works on the PROXY API (was "not an AI
//     proxy"): dry run plans, --confirm writes a 0600 file with the key,
//     stdout carries no key;
//   - apim api-key renew writes the new key to --secret-file, or without it
//     to an automatic 0600 file under HOME/.gctl/secrets, and prints neither;
//   - commands --json marks data[].key secret.
func TestAPIKeySecretsLiveCanaries(t *testing.T) {
	requireWrite(t)

	apiID, subID := secretsSubscription(t)
	keysPath := v2Base + "/apis/" + url.PathEscape(apiID) + "/subscriptions/" + url.PathEscape(subID) + "/api-keys?page=1&perPage=50"
	raw := secretsRawKeys(t, keysPath)

	if len(raw) == 0 {
		t.Fatal("the accepted subscription has no API key")
	}

	secretsAssertListMasked(t, apiID, subID, raw)

	// reveal on a plain PROXY API: plan + token, then the file.
	file := filepath.Join(t.TempDir(), "key.txt")
	before := len(mutating(t))

	dry := ai(t, "secrets", "subscription", "key", "reveal", "--api", apiID, subID, "-f", file, "--dry-run")
	if dry.Code != 0 || len(mutating(t)) != before {
		t.Fatalf("reveal --dry-run on a PROXY API: exit %d %.300s", dry.Code, dry.Stderr)
	}

	r := ai(t, "secrets", "subscription", "key", "reveal", "--api", apiID, subID, "-f", file, "--confirm", confirmToken(t, dry.Stdout))
	if r.Code != 0 {
		t.Fatalf("reveal --confirm: exit %d %.300s", r.Code, r.Stderr)
	}

	assertNoRawValue(t, "ai subscription key reveal", raw, r.Stdout, r.Stderr)

	if v := secretsReadSecret(t, file); raw[v] == "" {
		t.Fatal("the revealed file does not hold a key of the subscription")
	}

	// renew with --secret-file, then without it (automatic file).
	renewed := filepath.Join(t.TempDir(), "renewed.txt")
	r = runCLI(t, "secrets", CLIOpts{}, "gctl", "apim", "api-key", "renew", "--api", apiID, "--subscription", subID, "--secret-file", renewed, "-o", "json")

	if r.Code != 0 {
		t.Fatalf("apim api-key renew: exit %d %.300s", r.Code, r.Stderr)
	}

	newKey := secretsReadSecret(t, renewed)
	after := secretsRawKeys(t, keysPath)

	if after[newKey] == "" || raw[newKey] != "" {
		t.Fatal("the --secret-file does not hold the new key")
	}

	assertNoRawValue(t, "apim api-key renew", after, r.Stdout, r.Stderr)

	home := t.TempDir()
	r = runCLI(t, "secrets", CLIOpts{Env: map[string]string{"HOME": home}}, "gctl", "apim", "api-key", "renew", "--api", apiID, "--subscription", subID)

	m := regexp.MustCompile(`was written to (\S+) \(mode 0600\)`).FindStringSubmatch(r.Stderr)
	if r.Code != 0 || m == nil || !strings.HasPrefix(m[1], home) {
		t.Fatalf("renew without --secret-file: exit %d, no automatic file note", r.Code)
	}

	final := secretsRawKeys(t, keysPath)
	if auto := secretsReadSecret(t, m[1]); final[auto] == "" {
		t.Fatal("the automatic file does not hold the new key")
	}

	assertNoRawValue(t, "apim api-key renew (automatic file)", final, r.Stdout, r.Stderr)

	// commands --json marks the field secret.
	c := runCLI(t, "secrets", CLIOpts{NoCreds: true}, "gctl", "commands", "--json", "--prefix", "apim api-key list")
	if c.Code != 0 || !strings.Contains(c.Stdout, `"path": "data[].key"`) || !strings.Contains(c.Stdout, `"secret": true`) {
		t.Fatalf("commands --json: exit %d, no secret field", c.Code)
	}
}

// secretsAssertListMasked: both binaries mask the key in every format; json
// keeps the key id and shows the mask.
func secretsAssertListMasked(t *testing.T, apiID, subID string, raw map[string]string) {
	t.Helper()

	for _, bin := range []string{"gctl", "gctl-ro"} {
		for _, format := range []string{"table", "json", "yaml", "id"} {
			r := runCLI(t, "secrets", CLIOpts{}, bin, "apim", "api-key", "list", "--api", apiID, "--subscription", subID, "-o", format)
			if r.Code != 0 {
				t.Fatalf("%s apim api-key list -o %s: exit %d %.200s", bin, format, r.Code, r.Stderr)
			}

			assertNoRawValue(t, bin+" apim api-key list -o "+format, raw, r.Stdout, r.Stderr)

			if format == "json" {
				var got struct {
					Data []struct {
						ID  string `json:"id"`
						Key string `json:"key"`
					} `json:"data"`
				}

				if json.Unmarshal([]byte(r.Stdout), &got) != nil || len(got.Data) == 0 || got.Data[0].ID == "" || got.Data[0].Key != redact.Mask {
					t.Fatalf("%s apim api-key list -o json: want the id and the mask", bin)
				}
			}
		}
	}
}

// Live: gctl-ro prints a plugin schema with the schema rule, as gctl
// does: the jwt policy's token property keeps its $ref, the two binaries
// print the same document, and neither prints a secret.
func TestSchemaVocabularyLive(t *testing.T) {
	requireLive(t)

	var docs [2]map[string]any

	for i, bin := range []string{"gctl", "gctl-ro"} {
		r := runCLI(t, "schema", CLIOpts{}, bin, "ai", "plugin", "schema", "jwt", "-o", "json")
		if r.Code != 0 || json.Unmarshal([]byte(r.Stdout), &docs[i]) != nil {
			t.Fatalf("%s ai plugin schema jwt: exit %d", bin, r.Code)
		}

		if strings.Contains(r.Stdout, `"********-1"`) {
			t.Fatalf("%s: a masked property key", bin)
		}

		assertNoSecrets(t, "{}", r.Stderr)
	}

	a, _ := json.Marshal(docs[0])
	b, _ := json.Marshal(docs[1])

	if string(a) != string(b) {
		t.Fatal("gctl and gctl-ro print different jwt schemas")
	}

	if !strings.Contains(string(b), `"$ref":"#/definitions/authConfigurationToken"`) {
		t.Skip("external-drift: the jwt schema on this stack has no authConfigurationToken reference")
	}

	assertOnlyGETs(t)
}

// secretsSubscription creates a run-owned v4 PROXY API with a published
// API-key plan (AUTO validation), a run-owned application and an accepted
// subscription; cleanup closes the subscription and deletes both.
func secretsSubscription(t *testing.T) (string, string) {
	t.Helper()

	name := runPrefix() + "secrets"
	status, out := rawDoJSON(t, http.MethodPost, v2Base+"/apis", map[string]any{
		"name": name, "apiVersion": "1.0", "definitionVersion": "V4", "type": "PROXY",
		"description": "gctl e2e secret-output fixture; deleted by the run that created it",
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
	})
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("create API: %d %s", status, technicalCode(out))
	}

	var api struct {
		ID string `json:"id"`
	}

	if json.Unmarshal(out, &api) != nil || api.ID == "" {
		t.Fatal("create API: no id")
	}

	apiPath := v2Base + "/apis/" + url.PathEscape(api.ID)

	t.Cleanup(func() {
		code, _ := rawDoJSON(t, http.MethodDelete, apiPath+"?closePlans=true", nil)
		t.Logf("cleanup delete API: %d", code)
	})

	status, out = rawDoJSON(t, http.MethodPost, apiPath+"/plans", map[string]any{
		"name": name + "-key", "definitionVersion": "V4", "mode": "STANDARD",
		"security": map[string]any{"type": "API_KEY", "configuration": map[string]any{}}, "validation": "AUTO",
	})
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("create plan: %d %s", status, technicalCode(out))
	}

	var plan struct {
		ID string `json:"id"`
	}

	if json.Unmarshal(out, &plan) != nil || plan.ID == "" {
		t.Fatal("create plan: no id")
	}

	if status, out = rawDoJSON(t, http.MethodPost, apiPath+"/plans/"+url.PathEscape(plan.ID)+"/_publish", nil); status != http.StatusOK {
		t.Fatalf("publish plan: %d %s", status, technicalCode(out))
	}

	appID := appFixture(t, "secrets-app")

	status, out = rawDoJSON(t, http.MethodPost, v1Base()+"/applications/"+url.PathEscape(appID)+"/subscriptions?plan="+url.QueryEscape(plan.ID), map[string]any{})
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("subscribe: %d %s", status, technicalCode(out))
	}

	var sub struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}

	if json.Unmarshal(out, &sub) != nil || sub.ID == "" || sub.Status != "ACCEPTED" {
		t.Fatalf("subscribe: status %q, want ACCEPTED", sub.Status)
	}

	t.Cleanup(func() {
		code, _ := rawDoJSON(t, http.MethodPost, apiPath+"/subscriptions/"+url.PathEscape(sub.ID)+"/_close", nil)
		t.Logf("cleanup close subscription: %d", code)
	})

	return api.ID, sub.ID
}

// secretsRawKeys reads the subscription's keys with the raw client: value ->
// where it was found.
func secretsRawKeys(t *testing.T, path string) map[string]string {
	t.Helper()

	status, body := rawGet(t, path)
	if status != http.StatusOK {
		t.Fatalf("raw key list: %d", status)
	}

	var keys struct {
		Data []struct {
			Key string `json:"key"`
		} `json:"data"`
	}

	if err := json.Unmarshal(body, &keys); err != nil {
		t.Fatal("raw key list: not JSON")
	}

	out := map[string]string{}

	for _, k := range keys.Data {
		if k.Key != "" {
			out[k.Key] = "/data/[]/key"
		}
	}

	return out
}

func secretsReadSecret(t *testing.T, path string) string {
	t.Helper()

	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("secret file: %v", err)
	}

	data, err := os.ReadFile(path) //nolint:gosec // the test's own temp file
	if err != nil {
		t.Fatal(err)
	}

	return strings.TrimSpace(string(data))
}
