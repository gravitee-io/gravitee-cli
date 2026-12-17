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

package gamma

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
)

// putCapture serves one raw GET body and keeps the body of the PUT.
func putCapture(t *testing.T, getBody string) (*client.RecordingClient, *any) {
	t.Helper()

	var sent any

	fake := &client.FakeClient{
		GetFunc: func(string) ([]byte, error) { return []byte(getBody), nil },
		PutFunc: func(_ string, body any) ([]byte, error) {
			data, _ := json.Marshal(body)
			_ = json.Unmarshal(data, &sent)

			return data, nil
		},
	}

	return client.NewRecordingClient(fake), &sent
}

// An entity attribute under a secret key is masked in every response, so a
// merge built from a redacted read would write the mask back. The service
// merges on the raw read: the stored secret survives and the response is
// redacted.
func TestUpdateAuthzEntityMergesOnTheRawRead(t *testing.T) {
	rec, sent := putCapture(t, `{"entityId":"e1","attributes":{"apiKey":"raw-secret-value-1234567890","team":"a"},"parents":[{"entityType":"T","entityId":"p"}],"targets":[],"active":true}`)
	active := false

	out, err := testService(rec).UpdateAuthzEntity("e1", AuthzEntityPatch{SetAttributes: map[string]any{"team": "b"}, RemoveAttributes: []string{"gone"}, Active: &active})
	if err != nil {
		t.Fatal(err)
	}

	body, _ := (*sent).(map[string]any)
	attrs, _ := body["attributes"].(map[string]any)

	if attrs["apiKey"] != "raw-secret-value-1234567890" || attrs["team"] != "b" || body["active"] != false {
		t.Fatalf("PUT body = %v", body)
	}

	if parents, _ := body["parents"].([]any); len(parents) != 1 {
		t.Fatalf("parents not kept: %v", body["parents"])
	}

	if strings.Contains(string(out), "raw-secret-value") {
		t.Fatal("the PUT response must be redacted")
	}

	got := []string{}
	for _, c := range rec.Calls() {
		got = append(got, c.String())
	}

	want := "GET /gamma/organizations/DEFAULT/environments/DEFAULT/modules/authz/entities/e1," +
		"PUT /gamma/organizations/DEFAULT/environments/DEFAULT/modules/authz/entities/e1"
	if strings.Join(got, ",") != want {
		t.Fatalf("calls = %v", got)
	}
}

func TestUpdateAuthzEntityReplacesAttributesAndParents(t *testing.T) {
	rec, sent := putCapture(t, `{"entityId":"e1","attributes":{"a":"1"},"parents":[{"entityType":"T","entityId":"p"}]}`)
	parents := []AuthzEntityRef{}

	if _, err := testService(rec).UpdateAuthzEntity("e1", AuthzEntityPatch{Attributes: map[string]any{"b": "2"}, Parents: &parents}); err != nil {
		t.Fatal(err)
	}

	body, _ := (*sent).(map[string]any)
	if a, _ := body["attributes"].(map[string]any); len(a) != 1 || a["b"] != "2" {
		t.Fatalf("attributes = %v", body["attributes"])
	}

	if p, _ := body["parents"].([]any); len(p) != 0 || body["active"] != true {
		t.Fatalf("body = %v", body)
	}
}

func TestUpdateAuthzPolicyPutsTheWholePolicyWithoutKind(t *testing.T) {
	rec, sent := putCapture(t, `{"id":"11111111-1111-4111-8111-111111111111","name":"n","kind":"GLOBAL","policyText":"forbid(principal, action, resource);","policyType":"MCP","targets":null}`)
	text := "permit(principal == User::\"u\", action, resource);"

	if _, err := testService(rec).UpdateAuthzPolicy("11111111-1111-4111-8111-111111111111", AuthzPolicyPatch{PolicyText: &text}); err != nil {
		t.Fatal(err)
	}

	body, _ := (*sent).(map[string]any)
	if body["name"] != "n" || body["policyText"] != text || body["kind"] != nil || body["policyType"] != nil {
		t.Fatalf("PUT body = %v", body)
	}

	if tg, ok := body["targets"].([]any); !ok || len(tg) != 0 {
		t.Fatalf("targets must be an empty array, got %v", body["targets"])
	}
}

func TestCreateAuthzPolicyNeverSendsKind(t *testing.T) {
	var sent string

	rec := client.NewRecordingClient(&client.FakeClient{PostFunc: func(_ string, body any) ([]byte, error) {
		data, _ := json.Marshal(body)
		sent = string(data)

		return []byte(`{"id":"11111111-1111-4111-8111-111111111111"}`), nil
	}})

	if _, err := testService(rec).CreateAuthzPolicy(AuthzPolicyCreate{Name: "n", PolicyText: "t", PolicyType: "MCP"}); err != nil {
		t.Fatal(err)
	}

	if strings.Contains(sent, "kind") || !strings.Contains(sent, `"policyType":"MCP"`) {
		t.Fatalf("body = %s", sent)
	}
}

func TestUpdateScimConnectionKeepsTheStoredTokenAndDropsReadOnlyKeys(t *testing.T) {
	rec, sent := putCapture(t, `{"id":"cccccccc-cccc-4ccc-8ccc-cccccccccccc","name":"n","baseUrl":"https://example.com/scim","authType":"BEARER","createdAt":1,"source":"scim.n","discovery":{},"enabled":false}`)

	if _, err := testService(rec).UpdateScimConnection("cccccccc-cccc-4ccc-8ccc-cccccccccccc", map[string]any{"syncLimit": 5}, ""); err != nil {
		t.Fatal(err)
	}

	body, _ := (*sent).(map[string]any)
	for _, k := range []string{"id", "createdAt", "source", "discovery", "token"} {
		if _, ok := body[k]; ok {
			t.Fatalf("PUT body carries %q: %v", k, body)
		}
	}

	if body["syncLimit"] != float64(5) || body["name"] != "n" {
		t.Fatalf("PUT body = %v", body)
	}

	rec, sent = putCapture(t, `{"id":"cccccccc-cccc-4ccc-8ccc-cccccccccccc","name":"n"}`)
	if _, err := testService(rec).UpdateScimConnection("cccccccc-cccc-4ccc-8ccc-cccccccccccc", nil, "new-token-value-123456"); err != nil {
		t.Fatal(err)
	}

	if b, _ := (*sent).(map[string]any); b["token"] != "new-token-value-123456" {
		t.Fatalf("a new token must be sent: %v", b)
	}
}

func TestUpdateAuthzSchemaMergesFromTheList(t *testing.T) {
	rec, sent := putCapture(t, `[{"id":"s0","name":"other","schema":"x","targets":["a"]},{"id":"55555555-5555-4555-8555-555555555555","name":"n","schema":"entity A;","targets":["t1"]}]`)
	schema := "entity B;"

	if _, err := testService(rec).UpdateAuthzSchema("55555555-5555-4555-8555-555555555555", AuthzSchemaPatch{Schema: &schema}); err != nil {
		t.Fatal(err)
	}

	body, _ := (*sent).(map[string]any)
	targets, _ := body["targets"].([]any)

	if body["name"] != "n" || body["schema"] != schema || len(targets) != 1 {
		t.Fatalf("PUT body = %v", body)
	}

	rec, _ = putCapture(t, `[]`)
	if _, err := testService(rec).UpdateAuthzSchema("99999999-9999-4999-8999-999999999999", AuthzSchemaPatch{Schema: &schema}); clierr.Classify(err).Code != clierr.CodeNotFound {
		t.Fatalf("err = %v, want NOT_FOUND", err)
	}

	if len(rec.MutatingCalls()) != 0 {
		t.Fatal("no PUT for a missing schema")
	}
}

// Ids with dots and colons are escaped as one segment; an id with a slash is
// refused before any call (SEC-09).
func TestAuthzEntityIDsAreOneSegment(t *testing.T) {
	rec := client.NewRecordingClient(&client.FakeClient{GetFunc: func(string) ([]byte, error) { return []byte(`{}`), nil }})
	s := testService(rec)

	if _, err := s.GetAuthzEntity("mcp.github:tool x"); err != nil {
		t.Fatal(err)
	}

	if got := rec.Calls()[0].Path; got != "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/authz/entities/mcp.github:tool%20x" {
		t.Fatalf("path = %s", got)
	}

	rec.Reset()

	if _, err := s.GetAuthzEntity("a/../b"); err == nil || len(rec.Calls()) != 0 {
		t.Fatalf("a slash must be refused before any call: %v %v", err, rec.Calls())
	}
}

// Authz pages are 1-based and page 0 is never sent (it is a 400 live).
func TestAuthzListsAreOneBased(t *testing.T) {
	rec := client.NewRecordingClient(&client.FakeClient{GetFunc: func(string) ([]byte, error) { return respond(t, "authz.policies.page1") }})

	page, err := testService(rec).ListAuthzPolicies(ListOpts{Page: 0, PerPage: 10}, "")
	if err != nil {
		t.Fatal(err)
	}

	if q := rec.Calls()[0].Query; q != "page=1&perPage=10" || page.TotalCount != 16 {
		t.Fatalf("query %q total %d", q, page.TotalCount)
	}
}

func TestAuthzDeleteErrorsAreClassified(t *testing.T) {
	s := testService(&client.FakeClient{DeleteFunc: func(string) error {
		return client.MapHTTPError(http.StatusConflict, []byte(`{"error":"PdpSoleTarget","message":"m"}`))
	}})

	if err := s.DeleteAuthzPDP("dddddddd-dddd-4ddd-8ddd-dddddddddddd"); clierr.Classify(err).Code != clierr.CodeConflict {
		t.Fatalf("err = %v, want CONFLICT", err)
	}
}
