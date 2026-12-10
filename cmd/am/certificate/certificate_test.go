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

package certificate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/am"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/testutil"
)

// --- List ---

func TestListCertificates(t *testing.T) {
	t.Run("returns certificates", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		mock := &am.MockService{
			ListCertificatesFunc: func(domainID string) ([]json.RawMessage, error) {
				if domainID != "dom-1" {
					t.Errorf("expected domainID 'dom-1', got %q", domainID)
				}

				return []json.RawMessage{
					json.RawMessage(`{"id":"cert-1","name":"My Cert","type":"pkcs12","expiresAt":"2027-01-01"}`),
					json.RawMessage(`{"id":"cert-2","name":"Other","type":"pem","expiresAt":"2028-06-15"}`),
				}, nil
			},
		}
		tc.Factory.SetAMService(mock)

		cmd := NewCertificateCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "list")

		testutil.AssertNoError(t, err)
		testutil.AssertOutputContains(t, tc.Out, "My Cert")
		testutil.AssertOutputContains(t, tc.Out, "Other")
	})

	t.Run("returns full JSON with -o json", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		mock := &am.MockService{
			ListCertificatesFunc: func(_ string) ([]json.RawMessage, error) {
				return []json.RawMessage{
					json.RawMessage(`{"id":"cert-1","name":"Test"}`),
				}, nil
			},
		}
		tc.Factory.SetAMService(mock)

		cmd := NewCertificateCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "-o", "json", "list")

		testutil.AssertNoError(t, err)
		testutil.AssertOutputContains(t, tc.Out, `"id"`)
	})

	t.Run("requires a configured context", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.Resolved = nil

		cmd := NewCertificateCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "list")

		testutil.AssertErrorContains(t, err, "no context configured")
	})

	t.Run("requires domain flag", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)

		cmd := NewCertificateCmd(tc.Factory)
		err := testutil.Execute(cmd, "list")

		testutil.AssertErrorContains(t, err, "required")
	})
}

// --- Get ---

func TestGetCertificate(t *testing.T) {
	t.Run("returns certificate details", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		mock := &am.MockService{
			GetCertificateFunc: func(domainID, certID string) (json.RawMessage, error) {
				if domainID != "dom-1" {
					t.Errorf("expected domainID 'dom-1', got %q", domainID)
				}

				if certID != "cert-1" {
					t.Errorf("expected certID 'cert-1', got %q", certID)
				}

				return json.Marshal(map[string]any{
					"id": "cert-1", "name": "My Cert", "type": "pkcs12", "expiresAt": "2027-01-01",
				})
			},
		}
		tc.Factory.SetAMService(mock)

		cmd := NewCertificateCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "get", "cert-1")

		testutil.AssertNoError(t, err)
		testutil.AssertOutputContains(t, tc.Out, "My Cert")
		testutil.AssertOutputContains(t, tc.Out, "cert-1")
	})

	t.Run("returns full JSON with -o json", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		mock := &am.MockService{
			GetCertificateFunc: func(_, _ string) (json.RawMessage, error) {
				return json.Marshal(map[string]any{"id": "cert-1", "name": "Test"})
			},
		}
		tc.Factory.SetAMService(mock)

		cmd := NewCertificateCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "-o", "json", "get", "cert-1")

		testutil.AssertNoError(t, err)
		testutil.AssertOutputContains(t, tc.Out, `"id"`)
	})

	t.Run("requires cert ID argument", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)

		cmd := NewCertificateCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "get")

		testutil.AssertErrorContains(t, err, "accepts 1 arg")
	})

	t.Run("requires a configured context", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.Resolved = nil

		cmd := NewCertificateCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "get", "cert-1")

		testutil.AssertErrorContains(t, err, "no context configured")
	})
}

// --- Create ---

func TestCreateCertificate(t *testing.T) {
	t.Run("creates a certificate from file", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		mock := &am.MockService{
			CreateCertificateFunc: func(domainID string, body json.RawMessage) (json.RawMessage, error) {
				if domainID != "dom-1" {
					t.Errorf("expected domainID 'dom-1', got %q", domainID)
				}

				return json.Marshal(map[string]any{
					"id": "new-cert", "name": "My Cert", "type": "pkcs12",
				})
			},
		}
		tc.Factory.SetAMService(mock)

		tmpFile := writeTempJSON(t, `{"name":"My Cert","type":"pkcs12"}`)

		cmd := NewCertificateCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "create", "--file", tmpFile)

		testutil.AssertNoError(t, err)
		testutil.AssertOutputContains(t, tc.Out, "My Cert")
		testutil.AssertOutputContains(t, tc.Out, "new-cert")
	})

	t.Run("builds a file field from --file-field", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		mock := &am.MockService{
			CreateCertificateFunc: func(_ string, body json.RawMessage) (json.RawMessage, error) {
				var m map[string]any
				_ = json.Unmarshal(body, &m)

				var config map[string]any
				configuration, _ := m["configuration"].(string)
				_ = json.Unmarshal([]byte(configuration), &config)
				if config["storepass"] != "changeit" {
					t.Errorf("expected the existing configuration to be kept, got %v", config)
				}

				var file map[string]string
				content, _ := config["content"].(string)
				_ = json.Unmarshal([]byte(content), &file)
				if file["name"] != "cert.p12" || file["content"] != "AAEC" {
					t.Errorf("expected content {name: cert.p12, content: AAEC}, got %v", file)
				}

				return json.Marshal(map[string]any{"id": "cert-1", "name": "extra"})
			},
		}
		tc.Factory.SetAMService(mock)

		dir := t.TempDir()
		p12 := filepath.Join(dir, "cert.p12")
		_ = os.WriteFile(p12, []byte{0, 1, 2}, 0o600)
		body := writeTempJSON(t, `{"name":"extra","type":"pkcs12-am-certificate","configuration":"{\"storepass\":\"changeit\"}"}`)

		cmd := NewCertificateCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "create", "-f", body, "--file-field", "content="+p12)

		testutil.AssertNoError(t, err)
	})

	t.Run("rejects a file field without a path", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		body := writeTempJSON(t, `{"name":"extra"}`)

		cmd := NewCertificateCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "create", "-f", body, "--file-field", "content")

		testutil.AssertErrorContains(t, err, "key=path")
	})

	t.Run("requires json input", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)

		cmd := NewCertificateCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "create")

		testutil.AssertErrorContains(t, err, "input")
	})

	t.Run("requires a configured context", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.Resolved = nil

		tmpFile := writeTempJSON(t, `{"name":"Test"}`)

		cmd := NewCertificateCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "create", "--file", tmpFile)

		testutil.AssertErrorContains(t, err, "no context configured")
	})
}

// --- Update ---

func TestUpdateCertificate(t *testing.T) {
	t.Run("updates a certificate from file", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		mock := &am.MockService{
			UpdateCertificateFunc: func(domainID, certID string, body json.RawMessage) (json.RawMessage, error) {
				if domainID != "dom-1" {
					t.Errorf("expected domainID 'dom-1', got %q", domainID)
				}

				if certID != "cert-1" {
					t.Errorf("expected certID 'cert-1', got %q", certID)
				}

				return json.Marshal(map[string]any{
					"id": "cert-1", "name": "Updated", "type": "pkcs12",
				})
			},
		}
		tc.Factory.SetAMService(mock)

		tmpFile := writeTempJSON(t, `{"name":"Updated"}`)

		cmd := NewCertificateCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "update", "cert-1", "--file", tmpFile)

		testutil.AssertNoError(t, err)
		testutil.AssertOutputContains(t, tc.Out, "Updated")
	})

	t.Run("requires json input", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)

		cmd := NewCertificateCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "update", "cert-1")

		testutil.AssertErrorContains(t, err, "input")
	})

	t.Run("requires cert ID argument", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)

		tmpFile := writeTempJSON(t, `{"name":"Test"}`)

		cmd := NewCertificateCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "update", "--file", tmpFile)

		testutil.AssertErrorContains(t, err, "accepts 1 arg")
	})

	t.Run("requires a configured context", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.Resolved = nil

		tmpFile := writeTempJSON(t, `{"name":"Test"}`)

		cmd := NewCertificateCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "update", "cert-1", "--file", tmpFile)

		testutil.AssertErrorContains(t, err, "no context configured")
	})
}

// --- Delete ---

func TestDeleteCertificate(t *testing.T) {
	t.Run("deletes a certificate", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		mock := &am.MockService{
			DeleteCertificateFunc: func(domainID, certID string) error {
				if domainID != "dom-1" {
					t.Errorf("expected domainID 'dom-1', got %q", domainID)
				}

				if certID != "cert-1" {
					t.Errorf("expected certID 'cert-1', got %q", certID)
				}

				return nil
			},
		}
		tc.Factory.SetAMService(mock)

		cmd := NewCertificateCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "delete", "cert-1")

		testutil.AssertNoError(t, err)
		testutil.AssertOutputContains(t, tc.Out, "Certificate 'cert-1' deleted.")
	})

	t.Run("returns error on API failure", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		mock := &am.MockService{
			DeleteCertificateFunc: func(_, _ string) error {
				return &client.APIError{Status: 404, Message: "resource not found (HTTP 404)"}
			},
		}
		tc.Factory.SetAMService(mock)

		cmd := NewCertificateCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "delete", "cert-1")

		testutil.AssertErrorContains(t, err, "not found")
	})

	t.Run("requires cert ID argument", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)

		cmd := NewCertificateCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "delete")

		testutil.AssertErrorContains(t, err, "accepts 1 arg")
	})

	t.Run("requires a configured context", func(t *testing.T) {
		tc := testutil.NewFactory(&testutil.NoOpClient)
		tc.Factory.Resolved = nil

		cmd := NewCertificateCmd(tc.Factory)
		err := testutil.Execute(cmd, "--domain", "dom-1", "delete", "cert-1")

		testutil.AssertErrorContains(t, err, "no context configured")
	})
}

// --- Helper ---

func writeTempJSON(t *testing.T, content string) string {
	t.Helper()

	dir := t.TempDir()
	path := filepath.Join(dir, "test.json")

	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("failed to write temp file: %v", err)
	}

	return path
}

func TestApplyFileFieldsBodies(t *testing.T) {
	file := filepath.Join(t.TempDir(), "cert.p12")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := applyFileFields(json.RawMessage(`null`), []string{"content=" + file}); err == nil {
		t.Error("expected an error for a null body")
	}

	out, err := applyFileFields(json.RawMessage(`{"configuration":{"alias":"a"}}`), []string{"content=" + file})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(string(out), `\"alias\":\"a\"`) {
		t.Errorf("configuration object fields should be kept, got %s", out)
	}
}
