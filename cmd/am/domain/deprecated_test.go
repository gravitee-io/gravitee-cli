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

	"gravitee.io/gctl/internal/am"
	"gravitee.io/gctl/internal/client"
)

func emptyDomainService() *am.MockService {
	return &am.MockService{
		ListDomainsFunc: func(am.ListDomainsParams) (*am.PaginatedResponse, error) {
			return &am.PaginatedResponse{}, nil
		},
		ListIdentityProvidersFunc: func(string, bool) ([]json.RawMessage, error) { return nil, nil },
		ListCertificatesFunc:      func(string) ([]json.RawMessage, error) { return nil, nil },
		ListFactorsFunc:           func(string) ([]json.RawMessage, error) { return nil, nil },
		ListScopesFunc: func(string, am.ListScopesParams) (*am.PaginatedResponse, error) {
			return &am.PaginatedResponse{}, nil
		},
		ListRolesFunc: func(string, am.ListRolesParams) (*am.PaginatedResponse, error) {
			return &am.PaginatedResponse{}, nil
		},
		ListApplicationsFunc: func(string, am.ListApplicationsParams) (*am.PaginatedResponse, error) {
			return &am.PaginatedResponse{}, nil
		},
	}
}

func TestCopyAppliesTheSourceUnderTheNewName(t *testing.T) {
	var createdBody string
	svc := emptyDomainService()
	svc.GetDomainFunc = func(id string) (json.RawMessage, error) {
		return json.RawMessage(`{"id":"` + id + `","name":"Source","description":"d"}`), nil
	}
	svc.CreateDomainFunc = func(body json.RawMessage) (json.RawMessage, error) {
		createdBody = string(body)
		return json.RawMessage(`{"id":"dom-new","name":"Copy"}`), nil
	}
	svc.PatchDomainFunc = func(string, json.RawMessage) (json.RawMessage, error) { return json.RawMessage(`{}`), nil }

	f, out := newTestFactory(&client.FakeClient{}, false)
	f.SetAMService(svc)
	cmd := newCopyCmd(f)
	cmd.SetArgs([]string{"src", "--name", "Copy"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(createdBody, `"Copy"`) {
		t.Errorf("created domain body = %s, want the name Copy", createdBody)
	}
	if !strings.Contains(out.String(), "Applied:") {
		t.Errorf("output = %q, want the apply summary", out.String())
	}
}

func TestImportTargetAppliesToThatDomainsName(t *testing.T) {
	file := filepath.Join(t.TempDir(), "export.json")
	_ = os.WriteFile(file, []byte(`{"kind":"`+documentKind+`","version":1,"domain":{"name":"Source"}}`), 0o600)

	svc := emptyDomainService()
	svc.ListDomainsFunc = func(am.ListDomainsParams) (*am.PaginatedResponse, error) {
		return &am.PaginatedResponse{Data: []json.RawMessage{json.RawMessage(`{"id":"dom-t","name":"Target"}`)}, TotalCount: 1}, nil
	}
	svc.GetDomainFunc = func(string) (json.RawMessage, error) {
		return json.RawMessage(`{"id":"dom-t","name":"Target"}`), nil
	}

	f, out := newTestFactory(&client.FakeClient{}, false)
	f.SetAMService(svc)
	cmd := newImportCmd(f)
	cmd.SetArgs([]string{file, "--target", "dom-t"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(out.String(), "0 created") {
		t.Errorf("output = %q, want no domain created", out.String())
	}
}
