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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/am"
	"gravitee.io/gctl/internal/client"
)

func TestDomainExport(t *testing.T) {
	fake := &client.FakeClient{
		GetFunc: func(path string) ([]byte, error) {
			switch {
			case strings.HasSuffix(path, "/domains/dom-1"):
				return []byte(`{"id":"dom-1","hrid":"d","name":"Test","dataPlaneId":"default","createdAt":1}`), nil
			case strings.Contains(path, "/identities?"):
				return []byte(`[{"id":"idp-1"}]`), nil
			case strings.HasSuffix(path, "/identities/idp-1"):
				return []byte(`{"id":"idp-1","name":"Users","type":"mongo-am-idp","configuration":"{\"password\":\"********\"}"}`), nil
			case strings.HasSuffix(path, "/certificates"):
				return []byte(`[{"id":"c-sys"},{"id":"c-1"}]`), nil
			case strings.HasSuffix(path, "/certificates/c-sys"):
				return []byte(`{"id":"c-sys","name":"Default","system":true}`), nil
			case strings.HasSuffix(path, "/certificates/c-1"):
				return []byte(`{"id":"c-1","name":"Signing"}`), nil
			case strings.HasSuffix(path, "/factors"):
				return []byte(`[]`), nil
			case strings.Contains(path, "/scopes?"):
				return []byte(`{"data":[{"id":"s-1","key":"openid","system":true},{"id":"s-2","key":"read"}],"currentPage":0,"totalCount":2}`), nil
			case strings.Contains(path, "/roles?"):
				return []byte(`{"data":[],"currentPage":0,"totalCount":0}`), nil
			case strings.Contains(path, "/applications?"):
				return []byte(`{"data":[{"id":"app-1"}],"currentPage":0,"totalCount":1}`), nil
			case strings.HasSuffix(path, "/applications/app-1"):
				return []byte(`{"id":"app-1","name":"Web","secrets":[{"id":"x"}],"secretSettings":[],"updatedAt":2}`), nil
			}
			t.Fatalf("unexpected path: %s", path)
			return nil, nil
		},
	}
	f, _ := newTestFactory(fake, false)
	file := filepath.Join(t.TempDir(), "out.yaml")

	cmd := newExportCmd(f)
	cmd.SetArgs([]string{"dom-1", "-f", file})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var doc domainDocument
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("output is not YAML: %v", err)
	}

	assertExportedDomain(t, &doc)
	assertExportedResources(t, &doc)
}

func assertExportedDomain(t *testing.T, doc *domainDocument) {
	t.Helper()
	if doc.Kind != documentKind || doc.Version != documentVersion {
		t.Errorf("kind/version = %q/%d", doc.Kind, doc.Version)
	}
	for _, key := range []string{"id", "createdAt"} {
		if _, ok := doc.Domain[key]; ok {
			t.Errorf("domain %s should be stripped", key)
		}
	}
	if doc.Domain["dataPlaneId"] != "default" {
		t.Errorf("dataPlaneId = %v, want default", doc.Domain["dataPlaneId"])
	}
}

func assertExportedResources(t *testing.T, doc *domainDocument) {
	t.Helper()
	if len(doc.Certificates) != 2 || doc.Certificates[0]["name"] != "Default" || doc.Certificates[1]["name"] != "Signing" {
		t.Errorf("certificates = %v, want Default and Signing", doc.Certificates)
	}
	if len(doc.Scopes) != 1 || doc.Scopes[0]["key"] != "read" {
		t.Errorf("scopes = %v, want only read", doc.Scopes)
	}
	if len(doc.IdentityProviders) != 1 || doc.IdentityProviders[0]["id"] != "idp-1" {
		t.Errorf("identity providers = %v", doc.IdentityProviders)
	}
	app := doc.Applications[0]
	for _, key := range []string{"secrets", "secretSettings", "updatedAt"} {
		if _, ok := app[key]; ok {
			t.Errorf("application %s should be stripped", key)
		}
	}
	if app["id"] != "app-1" {
		t.Errorf("application id = %v, want app-1 kept for apply", app["id"])
	}
}

func TestMatches(t *testing.T) {
	tests := []struct {
		name             string
		desired, current string
		want             bool
	}{
		{"subset", `{"a":1}`, `{"a":1,"b":2}`, true},
		{"differs", `{"a":1}`, `{"a":2}`, false},
		{"masked matches anything", `{"s":"********"}`, `{"s":"********"}`, true},
		{"a real value does not match a masked current value", `{"s":"real"}`, `{"s":"********"}`, false},
		{"masked in config string", `{"c":"{\"p\":\"********\",\"u\":1}"}`, `{"c":"{\"u\":1,\"p\":\"********\"}"}`, true},
		{"config string differs", `{"c":"{\"u\":1}"}`, `{"c":"{\"u\":2}"}`, false},
		{"false matches missing", `{"b":false}`, `{}`, true},
		{"true does not match missing", `{"b":true}`, `{}`, false},
		{"list length differs", `{"l":[1]}`, `{"l":[1,2]}`, false},
		{"empty list matches missing", `{"l":[]}`, `{}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var d, c any
			_ = json.Unmarshal([]byte(tt.desired), &d)
			_ = json.Unmarshal([]byte(tt.current), &c)
			if got := matches(d, c); got != tt.want {
				t.Errorf("matches = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMaskedPath(t *testing.T) {
	body := map[string]any{"name": "x", "configuration": `{"clientSecret":"********"}`}
	if got := maskedPath(body, ""); got != "configuration.clientSecret" {
		t.Errorf("maskedPath = %q", got)
	}
	if got := maskedPath(map[string]any{"name": "x"}, ""); got != "" {
		t.Errorf("maskedPath = %q, want empty", got)
	}
}

func TestRemapUsersCollection(t *testing.T) {
	got := remapUsersCollection(`{"usersCollection":"idp_src","x":1}`, "src", "tgt")
	var config map[string]any
	gotString, _ := got.(string)
	_ = json.Unmarshal([]byte(gotString), &config)
	if config["usersCollection"] != "idp_tgt" {
		t.Errorf("usersCollection = %v, want idp_tgt", config["usersCollection"])
	}

	custom := `{"usersCollection":"shared"}`
	if got := remapUsersCollection(custom, "src", "tgt"); got != custom {
		t.Errorf("a custom collection should be kept, got %v", got)
	}
}

func TestApplicationPatchMapsIDs(t *testing.T) {
	a := &applier{idMap: map[string]string{"idp-src": "idp-tgt", "f-src": "f-tgt", "c-src": "c-tgt"}}
	var item map[string]any
	_ = json.Unmarshal([]byte(`{
		"id": "app-src", "name": "Web", "type": "WEB", "certificate": "c-src", "factors": ["f-src"],
		"identityProviders": [{"identity": "idp-src", "priority": 0}],
		"settings": {"oauth": {"clientId": "web", "clientType": "confidential", "backchannelUserCodeParameter": false, "grantTypes": ["authorization_code"]},
			"mfa": {"factor": {"defaultFactorId": "f-src", "applicationFactors": [{"id": "f-src"}]}}}
	}`), &item)

	body := a.applicationPatch(item)

	want := map[string]any{
		"certificate":       "c-tgt",
		"factors":           []any{"f-tgt"},
		"identityProviders": []any{map[string]any{"identity": "idp-tgt", "priority": float64(0)}},
		"settings": map[string]any{
			"oauth": map[string]any{"grantTypes": []any{"authorization_code"}},
			"mfa": map[string]any{"factor": map[string]any{
				"defaultFactorId": "f-tgt", "applicationFactors": []any{map[string]any{"id": "f-tgt"}},
			}},
		},
	}
	for key, value := range want {
		g, _ := json.Marshal(body[key])
		w, _ := json.Marshal(value)
		if string(g) != string(w) {
			t.Errorf("%s = %s, want %s", key, g, w)
		}
	}
	if _, ok := body["type"]; ok {
		t.Error("type should not be patched")
	}
	if item["certificate"] != "c-src" {
		t.Error("applicationPatch changed the source item")
	}
}

func TestApplyCreatesUpdatesAndSkips(t *testing.T) {
	var created, updated []string
	svc := &am.MockService{
		ListDomainsFunc: func(am.ListDomainsParams) (*am.PaginatedResponse, error) {
			return &am.PaginatedResponse{Data: []json.RawMessage{json.RawMessage(`{"id":"dom-t","name":"Test"}`)}, TotalCount: 1}, nil
		},
		GetDomainFunc: func(string) (json.RawMessage, error) {
			return json.RawMessage(`{"id":"dom-t","name":"Test","description":"same"}`), nil
		},
		ListCertificatesFunc: func(string) ([]json.RawMessage, error) {
			return []json.RawMessage{json.RawMessage(`{"id":"c-t1","name":"Same"}`), json.RawMessage(`{"id":"c-t2","name":"Changed"}`)}, nil
		},
		GetCertificateFunc: func(_, id string) (json.RawMessage, error) {
			switch id {
			case "c-t1":
				return json.RawMessage(`{"id":"c-t1","name":"Same","type":"pkcs12","configuration":"{\"a\":1}"}`), nil
			case "c-t2":
				return json.RawMessage(`{"id":"c-t2","name":"Changed","type":"pkcs12","configuration":"{\"a\":1}"}`), nil
			}
			return json.RawMessage(`{"id":"c-new","name":"New","type":"pkcs12","configuration":"{\"a\":3}"}`), nil
		},
		CreateCertificateFunc: func(_ string, body json.RawMessage) (json.RawMessage, error) {
			created = append(created, string(body))
			return json.RawMessage(`{"id":"c-new"}`), nil
		},
		UpdateCertificateFunc: func(_, id string, _ json.RawMessage) (json.RawMessage, error) {
			updated = append(updated, id)
			return json.RawMessage(`{}`), nil
		},
	}

	doc := &domainDocument{
		Domain: map[string]any{"name": "Test", "description": "same"},
		Certificates: []map[string]any{
			{"id": "c-s1", "name": "Same", "type": "pkcs12", "configuration": `{"a":1}`},
			{"id": "c-s2", "name": "Changed", "type": "pkcs12", "configuration": `{"a":2}`},
			{"id": "c-s3", "name": "New", "type": "pkcs12", "configuration": `{"a":3}`},
		},
	}

	a := &applier{svc: svc, idMap: map[string]string{}}
	if err := a.apply(doc, ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(created) != 1 || !strings.Contains(created[0], `"New"`) {
		t.Errorf("created = %v, want New only", created)
	}
	if len(updated) != 1 || updated[0] != "c-t2" {
		t.Errorf("updated = %v, want c-t2 only", updated)
	}
	if a.created != 1 || a.updated != 1 || a.unchanged != 2 {
		t.Errorf("counts = %d/%d/%d, want 1/1/2", a.created, a.updated, a.unchanged)
	}
	if a.idMap["c-s1"] != "c-t1" || a.idMap["c-s3"] != "c-new" {
		t.Errorf("idMap = %v", a.idMap)
	}
}

func TestApplyMapsDefaultCertificateAndReportsClientSecret(t *testing.T) {
	var patched string
	svc := &am.MockService{
		ListDomainsFunc: func(am.ListDomainsParams) (*am.PaginatedResponse, error) {
			return &am.PaginatedResponse{Data: []json.RawMessage{json.RawMessage(`{"id":"dom-t","name":"Test"}`)}, TotalCount: 1}, nil
		},
		GetDomainFunc: func(string) (json.RawMessage, error) {
			return json.RawMessage(`{"id":"dom-t","name":"Test"}`), nil
		},
		ListCertificatesFunc: func(string) ([]json.RawMessage, error) {
			return []json.RawMessage{json.RawMessage(`{"id":"c-tdef","name":"Default","system":true}`)}, nil
		},
		ListApplicationsFunc: func(string, am.ListApplicationsParams) (*am.PaginatedResponse, error) {
			return &am.PaginatedResponse{}, nil
		},
		CreateApplicationFunc: func(string, json.RawMessage) (json.RawMessage, error) {
			return json.RawMessage(`{"id":"app-t","settings":{"oauth":{"clientSecret":"s3cret"}}}`), nil
		},
		GetApplicationFunc: func(string, string) (json.RawMessage, error) {
			return json.RawMessage(`{"id":"app-t","name":"Web"}`), nil
		},
		PatchApplicationFunc: func(_, _ string, body json.RawMessage) (json.RawMessage, error) {
			patched = string(body)
			return json.RawMessage(`{}`), nil
		},
	}
	doc := &domainDocument{
		Domain:       map[string]any{"name": "Test"},
		Certificates: []map[string]any{{"id": "c-sdef", "name": "Default", "system": true}},
		Applications: []map[string]any{{"id": "app-s", "name": "Web", "type": "service", "certificate": "c-sdef"}},
	}

	a := &applier{svc: svc, idMap: map[string]string{}}
	if err := a.apply(doc, ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(patched, `"certificate":"c-tdef"`) {
		t.Errorf("patch body = %s, want the target default certificate", patched)
	}
	// FB-28: the note names a 0600 file holding the secret, not the secret.
	if len(a.notes) != 1 || strings.Contains(a.notes[0], "s3cret") || !strings.Contains(a.notes[0], "client secret of application Web was written to") {
		t.Fatalf("notes = %v, want the path of the saved client secret", a.notes)
	}

	path := strings.Fields(strings.SplitN(a.notes[0], "written to ", 2)[1])[0]
	if data, err := os.ReadFile(path); err != nil || strings.TrimSpace(string(data)) != "s3cret" { //nolint:gosec // test file
		t.Errorf("the secret file %s holds %q (%v)", path, data, err)
	}
}

func TestApplyRejectsMaskedSecretOnCreate(t *testing.T) {
	svc := &am.MockService{
		ListDomainsFunc: func(am.ListDomainsParams) (*am.PaginatedResponse, error) {
			return &am.PaginatedResponse{Data: []json.RawMessage{json.RawMessage(`{"id":"dom-t","name":"Test"}`)}, TotalCount: 1}, nil
		},
		GetDomainFunc: func(string) (json.RawMessage, error) {
			return json.RawMessage(`{"id":"dom-t","name":"Test"}`), nil
		},
		ListIdentityProvidersFunc: func(string, bool) ([]json.RawMessage, error) { return nil, nil },
	}
	doc := &domainDocument{
		Domain:            map[string]any{"name": "Test"},
		IdentityProviders: []map[string]any{{"id": "i", "name": "Corp", "type": "oauth2", "configuration": `{"clientSecret":"********"}`}},
	}

	err := (&applier{svc: svc, idMap: map[string]string{}}).apply(doc, "")
	if err == nil || !strings.Contains(err.Error(), "configuration.clientSecret") {
		t.Fatalf("err = %v, want a masked secret error naming the field", err)
	}
}

func TestApplyDryRunCreatesNothing(t *testing.T) {
	svc := &am.MockService{
		ListDomainsFunc: func(am.ListDomainsParams) (*am.PaginatedResponse, error) {
			return &am.PaginatedResponse{}, nil
		},
	}
	doc := &domainDocument{
		Domain:       map[string]any{"name": "New"},
		Certificates: []map[string]any{{"id": "c", "name": "Signing", "type": "pkcs12"}},
	}

	a := &applier{svc: svc, dryRun: true, idMap: map[string]string{}}
	if err := a.apply(doc, ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if a.created != 2 {
		t.Errorf("created = %d, want 2 (domain and certificate)", a.created)
	}
}

func TestApplyRejectsOtherFiles(t *testing.T) {
	file := filepath.Join(t.TempDir(), "x.json")
	_ = os.WriteFile(file, []byte(`{"name":"not an export"}`), 0o600)

	f, _ := newTestFactory(&client.FakeClient{}, false)
	cmd := newApplyCmd(f)
	cmd.SetArgs([]string{"-f", file})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "not a 'domain export' file") {
		t.Fatalf("err = %v", err)
	}
}

// FB-28: a client secret that cannot be saved is noted with the way to
// rotate it, never printed; an answer without a secret adds no note.
func TestApplySaveClientSecretFailureAndAbsence(t *testing.T) {
	a := &applier{}
	a.saveClientSecret("Web", map[string]any{"id": "app-1"})

	if len(a.notes) != 0 {
		t.Fatalf("notes = %v", a.notes)
	}

	home, _ := os.UserHomeDir()
	dir := home + "/.gctl/secrets"

	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.Chmod(dir, 0o755); err != nil { //nolint:gosec // the test opens the mode on purpose
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	a.saveClientSecret("Web", map[string]any{"settings": map[string]any{"oauth": map[string]any{"clientSecret": "not-saved-secret-1"}}})

	if len(a.notes) != 1 || strings.Contains(a.notes[0], "not-saved-secret-1") || !strings.Contains(a.notes[0], "am app secret renew") {
		t.Fatalf("notes = %v", a.notes)
	}
}
