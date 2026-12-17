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

package gamma

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
)

const recordedDir = "testdata/recorded/4.14.3"

// loadFixture returns the recorded status and body. {"emptyBody":true}
// stands for an empty body (the 401s).
func loadFixture(t *testing.T, name string) (int, []byte) {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join(recordedDir, name+".json")) //nolint:gosec // test fixture
	if err != nil {
		t.Fatalf("fixture %s: %v", name, err)
	}

	var fx struct {
		Body   json.RawMessage `json:"body"`
		Status int             `json:"status"`
	}

	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatalf("fixture %s: %v", name, err)
	}

	var empty struct {
		EmptyBody bool `json:"emptyBody"`
	}

	if json.Unmarshal(fx.Body, &empty) == nil && empty.EmptyBody {
		return fx.Status, nil
	}

	return fx.Status, fx.Body
}

// respond turns a fixture into a client result (an APIError for >= 400).
func respond(t *testing.T, name string) ([]byte, error) {
	t.Helper()

	status, body := loadFixture(t, name)
	if status >= 400 {
		return nil, client.MapHTTPError(status, body)
	}

	return body, nil
}

func TestManifestMatchesFilesAndVerifiedMatrix(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(recordedDir, "MANIFEST.json"))
	if err != nil {
		t.Fatal(err)
	}

	var m struct {
		ServerVersions map[string]string `json:"serverVersions"`
		Fixtures       []struct {
			Name string `json:"name"`
		} `json:"fixtures"`
	}

	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}

	// WP0 recorded 75; area WPs append their own recordings (amendment
	// 2026-12-14, wp11-platform), so the pin is a floor.
	if len(m.Fixtures) < 75 {
		t.Fatalf("manifest lists %d fixtures, want at least 75", len(m.Fixtures))
	}

	for _, fx := range m.Fixtures {
		if _, err := os.Stat(filepath.Join(recordedDir, fx.Name+".json")); err != nil {
			t.Errorf("manifest names %s but the file is missing", fx.Name)
		}
	}

	files, _ := filepath.Glob(filepath.Join(recordedDir, "*.json"))
	if len(files) != len(m.Fixtures)+1 {
		t.Errorf("%d files on disk for %d manifest entries (+MANIFEST)", len(files), len(m.Fixtures))
	}

	for id, v := range VerifiedMatrix {
		if m.ServerVersions[id] != v {
			t.Errorf("fixtures recorded on %s %s, verified matrix says %s", id, m.ServerVersions[id], v)
		}
	}
}

// TestRecordedErrorsClassify maps every recorded error body to its exit
// code (05 §7.3, F6), including the three empty-body 401s.
func TestRecordedErrorsClassify(t *testing.T) {
	want := map[string]clierr.Code{
		"modules.bogus-bearer":               clierr.CodeAuth,
		"auto.bogus-bearer-401":              clierr.CodeAuth,
		"mgmt.user.bogus-bearer":             clierr.CodeAuth,
		"auto.mcp-proxy.hrid-notfound":       clierr.CodeNotFound,
		"auto.authz-policy.hrid-notfound":    clierr.CodeNotFound,
		"auto.apis.hrid-notfound":            clierr.CodeNotFound,
		"mgmt.wrong-base-404":                clierr.CodeNotFound,
		"auto.llm-proxy.kind-notfound":       clierr.CodeUnsupported,
		"auto.workflow-tool.kind-notfound":   clierr.CodeUnsupported,
		"authz.policies.page0-400":           clierr.CodeInvalid,
		"aim.catalog.items.malformed-id-400": clierr.CodeInvalid,
		"auto.collection-get-400":            clierr.CodeInvalid,
		"aim.llm-proxies.past-end-400":       clierr.CodeInvalid,
	}

	for name, code := range want {
		_, err := respond(t, name)
		if got := clierr.Classify(err); got.Code != code {
			t.Errorf("%s: code %s, want %s", name, got.Code.Name(), code.Name())
		}
	}
}
