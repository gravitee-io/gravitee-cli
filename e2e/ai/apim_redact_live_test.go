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
	"strings"
	"testing"

	"gravitee.io/gctl/internal/redact"
)

// redactAPI creates a dr-e2e- PROXY API (never started) whose endpoint sends
// a dummy bearer header and which holds an OAuth2 resource with a dummy
// client secret, and deletes it after the test. It returns the id.
func redactAPI(t *testing.T, c *redact.Canaries) string {
	t.Helper()

	name := runPrefix() + "redact"
	body := map[string]any{
		"name": name, "apiVersion": "1.0", "definitionVersion": "V4", "type": "PROXY",
		"listeners": []any{map[string]any{
			"type": "HTTP", "paths": []any{map[string]any{"path": "/" + name + "/"}},
			"entrypoints": []any{map[string]any{"type": "http-proxy"}},
		}},
		"endpointGroups": []any{map[string]any{
			"name": "default-group", "type": "http-proxy",
			"endpoints": []any{map[string]any{
				"name": "default", "type": "http-proxy", "configuration": map[string]any{"target": "https://api.example.com"},
				"sharedConfigurationOverride": map[string]any{"http": map[string]any{}, "headers": []any{
					map[string]any{"name": "Authorization", "value": "Bearer " + c.Next()},
				}},
			}},
		}},
		"resources": []any{map[string]any{
			"name": "oauth", "type": "oauth2", "enabled": true,
			"configuration": map[string]any{
				"authorizationServerUrl": "https://auth.example.com", "introspectionEndpoint": "/introspect",
				"clientId": "dr-e2e-client", "clientSecret": c.Next(),
			},
		}},
	}

	status, out := rawDoJSON(t, http.MethodPost, v2Base+"/apis", body)
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("create API: %d %s", status, technicalCode(out))
	}

	var created struct {
		ID string `json:"id"`
	}

	if err := json.Unmarshal(out, &created); err != nil || created.ID == "" {
		t.Fatal("create API: no id")
	}

	t.Cleanup(func() {
		code, _ := rawDoJSON(t, http.MethodDelete, v2Base+"/apis/"+url.PathEscape(created.ID)+"?closePlans=true", nil)
		t.Logf("cleanup delete API: %d", code)
	})

	// The stack must have kept at least one dummy value, or the test proves
	// nothing.
	if _, raw := rawDoJSON(t, http.MethodGet, v2Base+"/apis/"+url.PathEscape(created.ID), nil); len(c.FindIn(string(raw))) == 0 {
		t.Fatal("the stored API holds no dummy credential")
	}

	return created.ID
}

// TestApimAPIReadsRedactEndpointCredentials: gctl and gctl-ro print none of
// an API's dummy credentials (get, list, export to stdout); export -f keeps
// them in a 0600 file; --show-secrets under GCTL_AGENT (set by the harness)
// writes the raw answer to a 0600 file and prints only its path.
func TestApimAPIReadsRedactEndpointCredentials(t *testing.T) {
	requireWrite(t)

	c := redact.NewCanaries()
	apiID := redactAPI(t, c)

	for _, run := range []struct {
		bin  string
		args []string
	}{
		{"gctl", []string{"apim", "api", "get", apiID, "-o", "json"}},
		{"gctl", []string{"apim", "api", "get", apiID, "-o", "yaml"}},
		{"gctl", []string{"apim", "api", "list", "--all", "-o", "json"}},
		{"gctl", []string{"apim", "api", "export", apiID}},
		{"gctl-ro", []string{"apim", "api", "get", apiID, "-o", "json"}},
		{"gctl-ro", []string{"apim", "api", "export", apiID}},
	} {
		r := runCLI(t, "REDACT.1", CLIOpts{}, run.bin, run.args...)

		leaked := c.FindIn(r.Stdout + r.Stderr)
		t.Logf("%s %s: exit %d, %d dummy value(s) printed", run.bin, strings.Join(run.args[:3], " "), r.Code, len(leaked))

		if r.Code != 0 || len(leaked) > 0 || !strings.Contains(r.Stdout, apiID) || !strings.Contains(r.Stdout, redact.Mask) {
			t.Errorf("%s %v: exit %d, %d dummy values printed; want 0 and the mask", run.bin, run.args, r.Code, len(leaked))
		}
	}

	file := filepath.Join(t.TempDir(), "api.json")
	r := runCLI(t, "REDACT.2", CLIOpts{}, "gctl", "apim", "api", "export", apiID, "-f", file)

	data, err := os.ReadFile(file) //nolint:gosec // the test's own file
	if r.Code != 0 || err != nil || len(c.FindIn(r.Stdout+r.Stderr)) > 0 || len(c.FindIn(string(data))) == 0 {
		t.Errorf("export -f: exit %d (%v); the file keeps the values, the output prints none", r.Code, err)
	}

	r = runCLI(t, "REDACT.3", CLIOpts{}, "gctl", "apim", "api", "get", apiID, "-o", "json", "--show-secrets")

	var got struct {
		Path string `json:"path"`
	}

	if r.Code != 0 || len(c.FindIn(r.Stdout+r.Stderr)) > 0 || json.Unmarshal([]byte(r.Stdout), &got) != nil || got.Path == "" {
		t.Fatalf("--show-secrets under GCTL_AGENT: exit %d; want {path, bytes} and no dummy value printed", r.Code)
	}

	info, err := os.Stat(got.Path)
	raw, _ := os.ReadFile(got.Path)

	if err != nil || info.Mode().Perm() != 0o600 || len(c.FindIn(string(raw))) == 0 {
		t.Errorf("the --show-secrets file must be 0600 and hold the raw answer (%v)", err)
	}

	r = runCLI(t, "REDACT.4", CLIOpts{}, "gctl-ro", "apim", "api", "get", apiID, "--show-secrets")
	if r.Code != 2 || len(c.FindIn(r.Stdout+r.Stderr)) > 0 {
		t.Errorf("gctl-ro --show-secrets: exit %d, want 2", r.Code)
	}
}
