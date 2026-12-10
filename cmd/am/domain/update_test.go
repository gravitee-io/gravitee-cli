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

package domain

import (
	"encoding/json"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/testutil"
)

func TestUpdateDomain(t *testing.T) {
	t.Run("updates domain name", func(t *testing.T) {
		fake := &client.FakeClient{
			PatchFunc: func(path string, body any) ([]byte, error) {
				testutil.AssertPathCalled(t, path, "domains/dom-1")

				return json.Marshal(map[string]any{
					"id": "dom-1", "name": "Updated", "enabled": true,
				})
			},
		}
		tc := testutil.NewFactory(fake)

		err := testutil.Execute(newUpdateCmd(tc.Factory), "dom-1", "--name", "Updated")

		testutil.AssertNoError(t, err)
		testutil.AssertOutputContains(t, tc.Out, "Updated")
	})

	t.Run("updates domain description", func(t *testing.T) {
		fake := &client.FakeClient{
			PatchFunc: func(_ string, _ any) ([]byte, error) {
				return json.Marshal(map[string]any{
					"id": "dom-1", "name": "Test", "description": "New desc",
				})
			},
		}
		tc := testutil.NewFactory(fake)

		err := testutil.Execute(newUpdateCmd(tc.Factory), "dom-1", "--description", "New desc")

		testutil.AssertNoError(t, err)
		testutil.AssertOutputContains(t, tc.Out, "New desc")
	})

	t.Run("requires at least one flag", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)

		err := testutil.Execute(newUpdateCmd(tc.Factory), "dom-1")

		testutil.AssertErrorContains(t, err, "at least one flag")
	})

	t.Run("requires domain ID argument", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)

		err := testutil.Execute(newUpdateCmd(tc.Factory))

		testutil.AssertErrorContains(t, err, "accepts 1 arg")
	})

	t.Run("requires a configured context", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.Resolved = nil

		err := testutil.Execute(newUpdateCmd(tc.Factory), "dom-1", "--name", "Test")

		testutil.AssertErrorContains(t, err, "no context configured")
	})

	t.Run("merges redirect flags into clientRegistrationSettings preserving CIMD", func(t *testing.T) {
		var captured map[string]any
		fake := &client.FakeClient{
			GetFunc: func(_ string) ([]byte, error) {
				return json.Marshal(map[string]any{
					"id": "dom-1",
					"oidc": map[string]any{
						"cimdSettings":               map[string]any{"enabled": true},
						"clientRegistrationSettings": map[string]any{"allowWildCardRedirectUri": true},
					},
				})
			},
			PatchFunc: func(_ string, body any) ([]byte, error) {
				raw, _ := json.Marshal(body)
				_ = json.Unmarshal(raw, &captured)
				return raw, nil
			},
		}
		tc := testutil.NewFactory(fake)

		err := testutil.Execute(newUpdateCmd(tc.Factory), "dom-1", "--allow-localhost-redirect", "--allow-http-redirect")

		testutil.AssertNoError(t, err)

		oidc, ok := captured["oidc"].(map[string]any)
		if !ok {
			t.Fatalf("expected oidc block, got %v", captured)
		}
		if _, kept := oidc["cimdSettings"]; !kept {
			t.Error("expected cimdSettings to be preserved on the PATCH body")
		}
		crs, ok := oidc["clientRegistrationSettings"].(map[string]any)
		if !ok {
			t.Fatalf("expected clientRegistrationSettings map, got %v", oidc["clientRegistrationSettings"])
		}
		if crs["allowLocalhostRedirectUri"] != true {
			t.Errorf("expected allowLocalhostRedirectUri=true, got %v", crs["allowLocalhostRedirectUri"])
		}
		if crs["allowHttpSchemeRedirectUri"] != true {
			t.Errorf("expected allowHttpSchemeRedirectUri=true, got %v", crs["allowHttpSchemeRedirectUri"])
		}
		if crs["allowWildCardRedirectUri"] != true {
			t.Errorf("expected allowWildCardRedirectUri to be preserved, got %v", crs["allowWildCardRedirectUri"])
		}
	})

	t.Run("redirect flags can be set false explicitly", func(t *testing.T) {
		var captured map[string]any
		fake := &client.FakeClient{
			GetFunc: func(_ string) ([]byte, error) {
				return json.Marshal(map[string]any{"id": "dom-1"})
			},
			PatchFunc: func(_ string, body any) ([]byte, error) {
				raw, _ := json.Marshal(body)
				_ = json.Unmarshal(raw, &captured)
				return raw, nil
			},
		}
		tc := testutil.NewFactory(fake)

		err := testutil.Execute(newUpdateCmd(tc.Factory), "dom-1", "--allow-localhost-redirect=false")

		testutil.AssertNoError(t, err)
		oidc, _ := captured["oidc"].(map[string]any)
		crs, _ := oidc["clientRegistrationSettings"].(map[string]any)
		if crs["allowLocalhostRedirectUri"] != false {
			t.Errorf("expected allowLocalhostRedirectUri=false, got %v", crs["allowLocalhostRedirectUri"])
		}
		if _, set := crs["allowHttpSchemeRedirectUri"]; set {
			t.Error("expected allowHttpSchemeRedirectUri not to be set when its flag was not provided")
		}
	})

	t.Run("sends the patch file", func(t *testing.T) {
		fake := &client.FakeClient{
			PatchFunc: func(_ string, body any) ([]byte, error) {
				b, _ := json.Marshal(body)
				var m map[string]any
				_ = json.Unmarshal(b, &m)

				login, _ := m["loginSettings"].(map[string]any)
				if login["passwordlessEnabled"] != true {
					t.Errorf("expected loginSettings from the file, got %v", m["loginSettings"])
				}

				return json.Marshal(map[string]any{"id": "dom-1", "name": "Domain"})
			},
		}
		tc := testutil.NewFactory(fake)
		tc.Factory.IOStreams.In = strings.NewReader(`{"loginSettings":{"inherited":false,"passwordlessEnabled":true}}`)

		err := testutil.Execute(newUpdateCmd(tc.Factory), "dom-1", "-f", "-")

		testutil.AssertNoError(t, err)
	})

	t.Run("rejects redirect flags with an oidc block in the file", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.IOStreams.In = strings.NewReader(`{"oidc":{}}`)

		err := testutil.Execute(newUpdateCmd(tc.Factory), "dom-1", "-f", "-", "--allow-http-redirect")

		testutil.AssertErrorContains(t, err, "cannot be combined")
	})
}
