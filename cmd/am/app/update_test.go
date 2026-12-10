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

package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/am"
	"gravitee.io/gctl/internal/testutil"
)

func TestUpdateApplication(t *testing.T) {
	t.Run("updates application name", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		mock := &am.MockService{
			PatchApplicationFunc: func(domainID, appID string, body json.RawMessage) (json.RawMessage, error) {
				if domainID != "dom-1" {
					t.Errorf("expected domainID 'dom-1', got %q", domainID)
				}

				if appID != "app-1" {
					t.Errorf("expected appID 'app-1', got %q", appID)
				}

				return json.Marshal(map[string]any{
					"id": "app-1", "name": "Updated", "type": "web", "enabled": true,
				})
			},
		}
		tc.Factory.SetAMService(mock)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "update", "app-1", "--name", "Updated")

		testutil.AssertNoError(t, err)
		testutil.AssertOutputContains(t, tc.Out, "Updated")
	})

	t.Run("updates application enabled status", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		mock := &am.MockService{
			PatchApplicationFunc: func(_ string, _ string, body json.RawMessage) (json.RawMessage, error) {
				var m map[string]any
				_ = json.Unmarshal(body, &m)

				if m["enabled"] != false {
					t.Errorf("expected enabled=false, got %v", m["enabled"])
				}

				return json.Marshal(map[string]any{
					"id": "app-1", "name": "Test", "enabled": false,
				})
			},
		}
		tc.Factory.SetAMService(mock)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "update", "app-1", "--enabled", "false")

		testutil.AssertNoError(t, err)
	})

	t.Run("marks application as template", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		mock := &am.MockService{
			PatchApplicationFunc: func(_ string, _ string, body json.RawMessage) (json.RawMessage, error) {
				var m map[string]any
				_ = json.Unmarshal(body, &m)

				if m["template"] != true {
					t.Errorf("expected template=true, got %v", m["template"])
				}

				return json.Marshal(map[string]any{
					"id": "app-1", "name": "Test", "template": true,
				})
			},
		}
		tc.Factory.SetAMService(mock)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "update", "app-1", "--template", "true")

		testutil.AssertNoError(t, err)
	})

	t.Run("rejects invalid template value", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "update", "app-1", "--template", "maybe")

		testutil.AssertErrorContains(t, err, "--template must be 'true' or 'false'")
	})

	t.Run("rejects invalid enabled value", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "update", "app-1", "--enabled", "maybe")

		testutil.AssertErrorContains(t, err, "must be 'true' or 'false'")
	})

	t.Run("requires at least one flag", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "update", "app-1")

		testutil.AssertErrorContains(t, err, "at least one flag")
	})

	t.Run("requires app ID argument", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "update")

		testutil.AssertErrorContains(t, err, "accepts 1 arg")
	})

	t.Run("requires a configured context", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.Resolved = nil

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "update", "app-1", "--name", "Test")

		testutil.AssertErrorContains(t, err, "no context configured")
	})

	t.Run("sends the patch file with flags on top", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		mock := &am.MockService{
			PatchApplicationFunc: func(_ string, _ string, body json.RawMessage) (json.RawMessage, error) {
				var m map[string]any
				_ = json.Unmarshal(body, &m)

				oauth, _ := m["settings"].(map[string]any)["oauth"].(map[string]any)
				if grants, _ := oauth["grantTypes"].([]any); len(grants) != 2 {
					t.Errorf("expected grantTypes from the file, got %v", oauth["grantTypes"])
				}
				if m["name"] != "From Flag" {
					t.Errorf("expected --name to override the file, got %v", m["name"])
				}

				return json.Marshal(map[string]any{"id": "app-1", "name": "From Flag"})
			},
		}
		tc.Factory.SetAMService(mock)

		path := filepath.Join(t.TempDir(), "patch.json")
		_ = os.WriteFile(path, []byte(`{"name":"From File","settings":{"oauth":{"grantTypes":["authorization_code","refresh_token"]}}}`), 0o600)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "update", "app-1", "-f", path, "--name", "From Flag")

		testutil.AssertNoError(t, err)
	})

	t.Run("reads the patch from stdin", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.IOStreams.In = strings.NewReader(`{"settings":{"advanced":{"skipConsent":true}}}`)
		mock := &am.MockService{
			PatchApplicationFunc: func(_ string, _ string, body json.RawMessage) (json.RawMessage, error) {
				if !strings.Contains(string(body), "skipConsent") {
					t.Errorf("expected stdin body to be sent, got %s", body)
				}

				return json.Marshal(map[string]any{"id": "app-1"})
			},
		}
		tc.Factory.SetAMService(mock)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "update", "app-1", "-f", "-")

		testutil.AssertNoError(t, err)
	})

	t.Run("rejects a patch file that is not an object", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.IOStreams.In = strings.NewReader(`["x"]`)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "update", "app-1", "-f", "-")

		testutil.AssertErrorContains(t, err, "JSON object")
	})
}
