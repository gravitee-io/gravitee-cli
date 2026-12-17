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
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
)

func TestListInstancesConvertsPagination(t *testing.T) {
	var got string

	s := newTestService(&client.FakeClient{GetFunc: func(path string) ([]byte, error) {
		got = path

		return []byte(`{"content":[{"id":"g1","event":"e1"}],"pageNumber":1,"pageElements":1,"totalElements":3}`), nil
	}})

	resp, err := s.ListInstances(ListInstancesParams{IncludeStopped: true, Page: 2, PerPage: 2})
	if err != nil {
		t.Fatal(err)
	}

	if got != "/management/organizations/ORG/environments/ENV/instances?includeStopped=true&page=1&size=2" {
		t.Errorf("path = %s", got)
	}

	want := Pagination{Page: 2, PerPage: 2, PageCount: 2, TotalCount: 3, PageItemsCount: 1}
	if resp.Pagination != want || len(resp.Data) != 1 {
		t.Errorf("resp = %+v", resp)
	}
}

func TestListInstancesEdgeCases(t *testing.T) {
	var got string

	s := newTestService(&client.FakeClient{GetFunc: func(path string) ([]byte, error) {
		got = path

		return []byte(`{"pageNumber":0,"totalElements":0}`), nil
	}})

	resp, err := s.ListInstances(ListInstancesParams{Page: 0, PerPage: 0})
	if err != nil || resp.Data == nil || resp.Pagination.Page != 1 || resp.Pagination.PageCount != 0 {
		t.Fatalf("resp = %+v, err %v", resp, err)
	}

	if !strings.Contains(got, "includeStopped=false") || !strings.Contains(got, "page=0") {
		t.Errorf("path = %s", got)
	}

	for _, fc := range []*client.FakeClient{
		{GetFunc: func(string) ([]byte, error) { return nil, &client.APIError{Status: 500} }},
		{GetFunc: func(string) ([]byte, error) { return []byte(`[`), nil }},
	} {
		if _, err := newTestService(fc).ListInstances(ListInstancesParams{Page: 1, PerPage: 1}); err == nil {
			t.Error("no error")
		}
	}
}

func TestGetInstance(t *testing.T) {
	var got string

	s := newTestService(&client.FakeClient{GetFunc: func(path string) ([]byte, error) {
		got = path

		return []byte(`{"id":"g1"}`), nil
	}})

	if _, err := s.GetInstance("e/1"); err != nil || got != "/management/organizations/ORG/environments/ENV/instances/e%2F1" {
		t.Fatalf("path %s err %v", got, err)
	}

	s = newTestService(&client.FakeClient{GetFunc: func(string) ([]byte, error) { return nil, &client.APIError{Status: 404} }})
	if _, err := s.GetInstance("x"); err == nil {
		t.Fatal("no error")
	}
}

func TestMockServiceInstanceMethods(t *testing.T) {
	m := &MockService{}

	if _, err := m.ListInstances(ListInstancesParams{}); err == nil {
		t.Error("ListInstances: no error")
	}

	if _, err := m.GetInstance("e"); err == nil {
		t.Error("GetInstance: no error")
	}

	ok := &MockService{
		ListInstancesFunc: func(ListInstancesParams) (*PaginatedResponse, error) { return &PaginatedResponse{}, nil },
		GetInstanceFunc:   func(string) (json.RawMessage, error) { return nil, nil },
	}

	if _, err := ok.ListInstances(ListInstancesParams{}); err != nil {
		t.Error(err)
	}

	if _, err := ok.GetInstance("e"); err != nil {
		t.Error(err)
	}
}
