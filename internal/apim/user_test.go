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

package apim

import (
	"encoding/json"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/config"
)

func newUserService(fake *client.FakeClient) *service {
	return &service{
		client:   fake,
		resolved: &config.ResolvedContext{Org: "DEFAULT", Env: "DEFAULT"},
	}
}

func TestPreRegisterUser(t *testing.T) {
	var gotPath string
	var gotBody map[string]any

	fake := &client.FakeClient{
		PostFunc: func(path string, body any) ([]byte, error) {
			gotPath = path
			b, _ := json.Marshal(body)
			_ = json.Unmarshal(b, &gotBody)
			return json.Marshal(map[string]any{"id": "user-1", "email": "t@e.com"})
		},
	}

	s := newUserService(fake)
	data, err := s.PreRegisterUser(PreRegisterUser{Email: "t@e.com", FirstName: "T", LastName: "E"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if gotPath != "/management/organizations/DEFAULT/users" {
		t.Errorf("unexpected path: %s", gotPath)
	}
	if gotBody["email"] != "t@e.com" || gotBody["firstname"] != "T" || gotBody["lastname"] != "E" {
		t.Errorf("unexpected body: %v", gotBody)
	}
	if !json.Valid(data) {
		t.Errorf("expected valid JSON response")
	}
}

func TestFinalizeRegistration(t *testing.T) {
	var gotPath string
	var gotBody map[string]any

	fake := &client.FakeClient{
		PostFunc: func(path string, body any) ([]byte, error) {
			gotPath = path
			b, _ := json.Marshal(body)
			_ = json.Unmarshal(b, &gotBody)
			return json.Marshal(map[string]any{"id": "user-1"})
		},
	}

	s := newUserService(fake)
	_, err := s.FinalizeRegistration(FinalizeRegistration{
		Token:     "jwt.token.sig",
		Password:  "Password1234",
		FirstName: "T",
		LastName:  "E",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if gotPath != "/management/organizations/DEFAULT/users/registration/finalize" {
		t.Errorf("unexpected path: %s", gotPath)
	}
	if gotBody["token"] != "jwt.token.sig" || gotBody["password"] != "Password1234" {
		t.Errorf("unexpected body: %v", gotBody)
	}
}

func TestAddUserRole(t *testing.T) {
	var gotPath string
	var gotBody map[string]any

	fake := &client.FakeClient{
		PostFunc: func(path string, body any) ([]byte, error) {
			gotPath = path
			b, _ := json.Marshal(body)
			_ = json.Unmarshal(b, &gotBody)
			return json.Marshal(map[string]any{"id": "role-1"})
		},
	}

	s := newUserService(fake)
	_, err := s.AddUserRole("user-1", "ENVIRONMENT", "USER")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if gotPath != "/management/organizations/DEFAULT/users/user-1/roles" {
		t.Errorf("unexpected path: %s", gotPath)
	}
	if gotBody["scope"] != "ENVIRONMENT" || gotBody["name"] != "USER" {
		t.Errorf("unexpected body: %v", gotBody)
	}
}

func TestGetAndDeleteUser(t *testing.T) {
	fake := &client.FakeClient{
		GetFunc: func(path string) ([]byte, error) {
			if path != "/management/organizations/DEFAULT/users/user-1" {
				t.Errorf("unexpected get path: %s", path)
			}
			return json.Marshal(map[string]any{"id": "user-1"})
		},
		DeleteFunc: func(path string) error {
			if path != "/management/organizations/DEFAULT/users/user-1" {
				t.Errorf("unexpected delete path: %s", path)
			}
			return nil
		},
	}

	s := newUserService(fake)
	if _, err := s.GetUser("user-1"); err != nil {
		t.Fatalf("get: %v", err)
	}
	if err := s.DeleteUser("user-1"); err != nil {
		t.Fatalf("delete: %v", err)
	}
}

func TestListUsersEscapesQuery(t *testing.T) {
	fake := &client.FakeClient{
		GetFunc: func(path string) ([]byte, error) {
			if path != "/management/organizations/DEFAULT/users?q=a+b%26c" {
				t.Errorf("unexpected path: %s", path)
			}
			return []byte(`{"data":[]}`), nil
		},
	}

	if _, err := newUserService(fake).ListUsers("a b&c"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}
