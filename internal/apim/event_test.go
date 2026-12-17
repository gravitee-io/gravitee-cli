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
	"gravitee.io/gctl/internal/config"
)

func newTestService(c client.GraviteeClient) Service {
	return NewService(c, &config.ResolvedContext{Org: "ORG", Env: "ENV"})
}

func TestListAPIEventsPathAndPayloadRemoved(t *testing.T) {
	var got string

	s := newTestService(&client.FakeClient{GetFunc: func(path string) ([]byte, error) {
		got = path

		return []byte(`{"data":[{"id":"e1","type":"PUBLISH_API","payload":"{\"secret\":\"x\"}","properties":{"DEPLOYMENT_NUMBER":"2"}}],` +
			`"pagination":{"page":1,"perPage":5,"pageCount":1,"totalCount":1,"pageItemsCount":1}}`), nil
	}})

	resp, err := s.ListAPIEvents("api 1", ListEventsParams{Types: []string{"PUBLISH_API", "START_API"}, From: 10, To: 20, Page: 1, PerPage: 5})
	if err != nil {
		t.Fatal(err)
	}

	want := "/management/v2/environments/ENV/apis/api%201/events?from=10&page=1&perPage=5&to=20&types=PUBLISH_API%2CSTART_API"
	if got != want {
		t.Errorf("path = %s, want %s", got, want)
	}

	if len(resp.Data) != 1 || strings.Contains(string(resp.Data[0]), "payload") || !strings.Contains(string(resp.Data[0]), "DEPLOYMENT_NUMBER") {
		t.Errorf("event = %s", resp.Data)
	}

	if resp.Pagination.TotalCount != 1 {
		t.Errorf("pagination = %+v", resp.Pagination)
	}
}

func TestListAPIEventsErrors(t *testing.T) {
	boom := &client.APIError{Status: 500, Message: "boom"}

	s := newTestService(&client.FakeClient{GetFunc: func(string) ([]byte, error) { return nil, boom }})
	if _, err := s.ListAPIEvents("a", ListEventsParams{Page: 1, PerPage: 1}); !errors.Is(err, boom) || !strings.Contains(err.Error(), "event list failed") {
		t.Errorf("err = %v", err)
	}

	for _, body := range []string{`not json`, `{"data":["not an object"]}`} {
		s = newTestService(&client.FakeClient{GetFunc: func(string) ([]byte, error) { return []byte(body), nil }})
		if _, err := s.ListAPIEvents("a", ListEventsParams{Page: 1, PerPage: 1}); err == nil {
			t.Errorf("%s: no error", body)
		}
	}
}

func TestGetAPIEvent(t *testing.T) {
	var got string

	s := newTestService(&client.FakeClient{GetFunc: func(path string) ([]byte, error) {
		got = path

		return []byte(`{"id":"e1","payload":"secret"}`), nil
	}})

	ev, err := s.GetAPIEvent("a1", "e1")
	if err != nil || got != "/management/v2/environments/ENV/apis/a1/events/e1" || strings.Contains(string(ev), "payload") {
		t.Fatalf("path %s, event %s, err %v", got, ev, err)
	}

	s = newTestService(&client.FakeClient{GetFunc: func(string) ([]byte, error) { return nil, &client.APIError{Status: 404} }})
	if _, err := s.GetAPIEvent("a1", "e1"); err == nil {
		t.Fatal("no error")
	}
}

func TestMockServiceEventMethods(t *testing.T) {
	m := &MockService{}

	if _, err := m.ListAPIEvents("a", ListEventsParams{}); err == nil {
		t.Error("ListAPIEvents: no error")
	}

	if _, err := m.GetAPIEvent("a", "e"); err == nil {
		t.Error("GetAPIEvent: no error")
	}

	ok := &MockService{
		ListAPIEventsFunc: func(string, ListEventsParams) (*PaginatedResponse, error) { return &PaginatedResponse{}, nil },
		GetAPIEventFunc:   func(string, string) (json.RawMessage, error) { return nil, nil },
	}

	if _, err := ok.ListAPIEvents("a", ListEventsParams{}); err != nil {
		t.Error(err)
	}

	if _, err := ok.GetAPIEvent("a", "e"); err != nil {
		t.Error(err)
	}
}
