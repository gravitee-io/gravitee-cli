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
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/am"
	"gravitee.io/gctl/internal/testutil"
)

func TestCreateApplication(t *testing.T) {
	t.Run("creates an application with name and type", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		mock := &am.MockService{
			CreateApplicationFunc: func(domainID string, body json.RawMessage) (json.RawMessage, error) {
				if domainID != "dom-1" {
					t.Errorf("expected domainID 'dom-1', got %q", domainID)
				}

				return json.Marshal(map[string]any{
					"id": "new-app", "name": "My App", "type": "web", "enabled": false,
				})
			},
		}
		tc.Factory.SetAMService(mock)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "create", "--name", "My App", "--type", "web")

		testutil.AssertNoError(t, err)
		testutil.AssertOutputContains(t, tc.Out, "My App")
		testutil.AssertOutputContains(t, tc.Out, "new-app")
	})

	t.Run("creates with description and redirect URIs", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		mock := &am.MockService{
			CreateApplicationFunc: func(_ string, body json.RawMessage) (json.RawMessage, error) {
				var m map[string]any
				_ = json.Unmarshal(body, &m)

				if m["description"] != "Desc" {
					t.Errorf("expected description 'Desc', got %v", m["description"])
				}

				uris, ok := m["redirectUris"].([]any)
				if !ok || len(uris) != 2 {
					t.Errorf("expected 2 redirect URIs, got %v", m["redirectUris"])
				}

				return json.Marshal(map[string]any{
					"id": "new-app", "name": "My App", "type": "web", "description": "Desc",
				})
			},
		}
		tc.Factory.SetAMService(mock)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "create", "--name", "My App", "--type", "web",
			"--description", "Desc", "--redirect-uris", "http://a.com,http://b.com")

		testutil.AssertNoError(t, err)
		testutil.AssertOutputContains(t, tc.Out, "Desc")
	})

	t.Run("returns JSON with -o json", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		mock := &am.MockService{
			CreateApplicationFunc: func(_ string, _ json.RawMessage) (json.RawMessage, error) {
				return json.Marshal(map[string]any{"id": "new-app", "name": "Test"})
			},
		}
		tc.Factory.SetAMService(mock)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "-o", "json", "create", "--name", "Test", "--type", "web")

		testutil.AssertNoError(t, err)
		testutil.AssertOutputContains(t, tc.Out, `"id"`)
	})

	t.Run("requires name flag", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "create", "--type", "web")

		testutil.AssertErrorContains(t, err, "required")
	})

	t.Run("requires type flag", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "create", "--name", "Test")

		testutil.AssertErrorContains(t, err, "required")
	})

	t.Run("rejects invalid app type", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "create", "--name", "Test", "--type", "invalid")

		testutil.AssertErrorContains(t, err, "invalid value 'invalid' for flag --type")
	})

	t.Run("requires a configured context", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.Resolved = nil

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "create", "--name", "Test", "--type", "web")

		testutil.AssertErrorContains(t, err, "no context configured")
	})

	t.Run("creates an autonomous agent application", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		mock := &am.MockService{
			CreateApplicationFunc: func(_ string, body json.RawMessage) (json.RawMessage, error) {
				var m map[string]any
				_ = json.Unmarshal(body, &m)

				if m["type"] != "AGENT" {
					t.Errorf("expected type 'AGENT', got %v", m["type"])
				}
				if m["kind"] != "AUTONOMOUS" {
					t.Errorf("expected kind 'AUTONOMOUS', got %v", m["kind"])
				}
				if _, ok := m["redirectUris"]; ok {
					t.Errorf("autonomous agent should not send redirectUris, got %v", m["redirectUris"])
				}

				return json.Marshal(map[string]any{"id": "agent-1", "name": "Agent", "type": "AGENT"})
			},
		}
		tc.Factory.SetAMService(mock)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "create", "--name", "Agent",
			"--type", "agent", "--kind", "AUTONOMOUS")

		testutil.AssertNoError(t, err)
		testutil.AssertOutputContains(t, tc.Out, "agent-1")
	})

	t.Run("creates a user-embedded agent with redirect URIs", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		mock := &am.MockService{
			CreateApplicationFunc: func(_ string, body json.RawMessage) (json.RawMessage, error) {
				var m map[string]any
				_ = json.Unmarshal(body, &m)

				if m["kind"] != "USER_EMBEDDED" {
					t.Errorf("expected kind 'USER_EMBEDDED', got %v", m["kind"])
				}
				uris, ok := m["redirectUris"].([]any)
				if !ok || len(uris) != 1 {
					t.Errorf("expected 1 redirect URI, got %v", m["redirectUris"])
				}

				return json.Marshal(map[string]any{"id": "agent-2", "name": "Embedded", "type": "AGENT"})
			},
		}
		tc.Factory.SetAMService(mock)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "create", "--name", "Embedded",
			"--type", "agent", "--kind", "USER_EMBEDDED", "--redirect-uris", "http://127.0.0.1:33418/callback")

		testutil.AssertNoError(t, err)
		testutil.AssertOutputContains(t, tc.Out, "agent-2")
	})

	t.Run("sends a chosen client ID and secret", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		mock := &am.MockService{
			CreateApplicationFunc: func(_ string, body json.RawMessage) (json.RawMessage, error) {
				var m map[string]any
				_ = json.Unmarshal(body, &m)

				if m["clientId"] != "test" || m["clientSecret"] != "s3cr3t" {
					t.Errorf("expected clientId 'test' and clientSecret 's3cr3t', got %v / %v", m["clientId"], m["clientSecret"])
				}

				return json.Marshal(map[string]any{"id": "app-9", "name": "Test", "type": "service"})
			},
		}
		tc.Factory.SetAMService(mock)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "create", "--name", "Test",
			"--type", "service", "--client-id", "test", "--client-secret", "s3cr3t")

		testutil.AssertNoError(t, err)
	})

	t.Run("binds --idp providers and keeps the initial secret", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		var patched map[string]any
		mock := &am.MockService{
			CreateApplicationFunc: func(_ string, _ json.RawMessage) (json.RawMessage, error) {
				return json.Marshal(map[string]any{"id": "app-7", "name": "Portal", "type": "web",
					"settings": map[string]any{"oauth": map[string]any{"clientSecret": "initial-secret"}}})
			},
			PatchApplicationFunc: func(_, appID string, body json.RawMessage) (json.RawMessage, error) {
				_ = json.Unmarshal(body, &patched)
				return json.Marshal(map[string]any{"id": appID, "identityProviders": patched["identityProviders"]})
			},
		}
		tc.Factory.SetAMService(mock)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "-o", "json", "create", "--name", "Portal", "--type", "web",
			"--idp", "idp-a", "--idp", "idp-b")

		testutil.AssertNoError(t, err)
		bindings, _ := patched["identityProviders"].([]any)
		if len(bindings) != 2 {
			t.Fatalf("expected 2 bindings, got %v", patched["identityProviders"])
		}
		second, _ := bindings[1].(map[string]any)
		if second["identity"] != "idp-b" || second["priority"] != float64(1) {
			t.Errorf("expected idp-b at priority 1, got %v", second)
		}
		// FB-28: the initial secret goes to a 0600 file, never to stdout.
		assertSecretSaved(t, tc, "initial-secret")
		testutil.AssertOutputContains(t, tc.Out, "idp-b")
	})

	t.Run("saves the initial secret to a file when binding fails", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.SetAMService(&am.MockService{
			CreateApplicationFunc: func(_ string, _ json.RawMessage) (json.RawMessage, error) {
				return json.Marshal(map[string]any{"id": "app-9", "name": "Portal", "type": "web",
					"settings": map[string]any{"oauth": map[string]any{"clientSecret": "initial-secret"}}})
			},
			PatchApplicationFunc: func(string, string, json.RawMessage) (json.RawMessage, error) {
				return nil, fmt.Errorf("unknown identity provider")
			},
		})

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "create", "--name", "Portal", "--type", "web",
			"--redirect-uris", "https://x/cb", "--idp", "typo")

		testutil.AssertErrorContains(t, err, "binding the identity providers failed")
		assertSecretSaved(t, tc, "initial-secret")
	})

	t.Run("warns when a web app has no identity provider", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.SetAMService(&am.MockService{
			CreateApplicationFunc: func(_ string, _ json.RawMessage) (json.RawMessage, error) {
				return json.Marshal(map[string]any{"id": "app-8", "name": "Portal", "type": "web"})
			},
		})

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "create", "--name", "Portal", "--type", "web")

		testutil.AssertNoError(t, err)
		errBuf, _ := tc.Factory.IOStreams.Err.(*bytes.Buffer)
		errOut := errBuf.String()
		if !strings.Contains(errOut, "gctl am app idp add app-8") {
			t.Errorf("expected an idp hint on stderr, got %q", errOut)
		}
	})

	t.Run("does not warn for a service app", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.SetAMService(&am.MockService{
			CreateApplicationFunc: func(_ string, _ json.RawMessage) (json.RawMessage, error) {
				return json.Marshal(map[string]any{"id": "app-9", "name": "Svc", "type": "service"})
			},
		})

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "create", "--name", "Svc", "--type", "service")

		testutil.AssertNoError(t, err)
		errBuf, _ := tc.Factory.IOStreams.Err.(*bytes.Buffer)
		if errOut := errBuf.String(); errOut != "" {
			t.Errorf("expected no stderr output, got %q", errOut)
		}
	})

	t.Run("requires kind for agent type", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "create", "--name", "Agent", "--type", "agent")

		testutil.AssertErrorContains(t, err, "--kind is required")
	})

	t.Run("rejects kind for non-agent type", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "create", "--name", "App",
			"--type", "web", "--kind", "AUTONOMOUS")

		testutil.AssertErrorContains(t, err, "--kind is only valid")
	})

	t.Run("rejects invalid kind", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "create", "--name", "Agent",
			"--type", "agent", "--kind", "BOGUS")

		testutil.AssertErrorContains(t, err, "invalid value 'BOGUS' for flag --kind")
	})

	t.Run("rejects redirect URIs for autonomous agent", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "create", "--name", "Agent",
			"--type", "agent", "--kind", "AUTONOMOUS", "--redirect-uris", "http://a.com")

		testutil.AssertErrorContains(t, err, "AUTONOMOUS")
	})

	t.Run("requires redirect URIs for user-embedded agent", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "create", "--name", "Agent",
			"--type", "agent", "--kind", "USER_EMBEDDED")

		testutil.AssertErrorContains(t, err, "redirect")
	})

	t.Run("surfaces initial client secret for service apps", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		mock := &am.MockService{
			CreateApplicationFunc: func(_ string, _ json.RawMessage) (json.RawMessage, error) {
				return json.Marshal(map[string]any{
					"id":   "svc-1",
					"name": "Service",
					"type": "service",
					"settings": map[string]any{
						"oauth": map[string]any{
							"clientId":     "svc-client",
							"clientSecret": "supersecret",
						},
					},
				})
			},
		}
		tc.Factory.SetAMService(mock)

		cmd := NewAppCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "create", "--name", "Service", "--type", "service")

		testutil.AssertNoError(t, err)
		assertSecretSaved(t, tc, "supersecret")
		testutil.AssertOutputContains(t, tc.Out, "svc-client")
	})
}
