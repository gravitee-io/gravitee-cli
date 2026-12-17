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
	"errors"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
)

func TestTagService(t *testing.T) {
	var calls []string

	fc := &client.FakeClient{
		GetFunc: func(path string) ([]byte, error) {
			calls = append(calls, "GET "+path)

			return []byte(`[]`), nil
		},
		PostFunc: func(path string, body any) ([]byte, error) {
			b, _ := json.Marshal(body)
			calls = append(calls, "POST "+path+" "+string(b))

			return []byte(`{"id":"t1"}`), nil
		},
		DeleteFunc: func(path string) error {
			calls = append(calls, "DELETE "+path)

			return nil
		},
	}
	s := newTestService(fc)

	if _, err := s.ListTags(); err != nil {
		t.Fatal(err)
	}

	if _, err := s.GetTag("t 1"); err != nil {
		t.Fatal(err)
	}

	if _, err := s.CreateTag(NewTag{Key: "k", Name: "n"}); err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteTag("t1"); err != nil {
		t.Fatal(err)
	}

	want := []string{
		"GET /management/organizations/ORG/configuration/tags",
		"GET /management/organizations/ORG/configuration/tags/t%201",
		`POST /management/organizations/ORG/configuration/tags {"key":"k","name":"n"}`,
		"DELETE /management/organizations/ORG/configuration/tags/t1",
	}

	if strings.Join(calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s", strings.Join(calls, "\n"))
	}
}

func TestTagServiceErrors(t *testing.T) {
	boom := &client.APIError{Status: 500, Message: "boom"}
	s := newTestService(&client.FakeClient{
		GetFunc:    func(string) ([]byte, error) { return nil, boom },
		PostFunc:   func(string, any) ([]byte, error) { return nil, boom },
		DeleteFunc: func(string) error { return boom },
	})

	if _, err := s.ListTags(); !strings.Contains(err.Error(), "tag list failed") {
		t.Error(err)
	}

	if _, err := s.GetTag("x"); !errors.Is(err, boom) {
		t.Error(err)
	}

	if _, err := s.CreateTag(NewTag{}); !strings.Contains(err.Error(), "tag creation failed") {
		t.Error(err)
	}

	if err := s.DeleteTag("x"); !strings.Contains(err.Error(), "tag deletion failed") {
		t.Error(err)
	}
}

func TestMockServiceTagMethods(t *testing.T) {
	m := &MockService{}

	if _, err := m.ListTags(); err == nil {
		t.Error("ListTags: no error")
	}

	if _, err := m.GetTag("t"); err == nil {
		t.Error("GetTag: no error")
	}

	if _, err := m.CreateTag(NewTag{}); err == nil {
		t.Error("CreateTag: no error")
	}

	if err := m.DeleteTag("t"); err == nil {
		t.Error("DeleteTag: no error")
	}

	ok := &MockService{
		ListTagsFunc:  func() (json.RawMessage, error) { return nil, nil },
		GetTagFunc:    func(string) (json.RawMessage, error) { return nil, nil },
		CreateTagFunc: func(NewTag) (json.RawMessage, error) { return nil, nil },
		DeleteTagFunc: func(string) error { return nil },
	}

	if _, err := ok.ListTags(); err != nil {
		t.Error(err)
	}

	if _, err := ok.GetTag("t"); err != nil {
		t.Error(err)
	}

	if _, err := ok.CreateTag(NewTag{}); err != nil {
		t.Error(err)
	}

	if err := ok.DeleteTag("t"); err != nil {
		t.Error(err)
	}
}
