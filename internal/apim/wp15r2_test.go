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

func TestWP15R2ServicePaths(t *testing.T) {
	var calls []string

	record := func(m, p string, b any) {
		s := m + " " + p
		if b != nil {
			raw, _ := json.Marshal(b)
			s += " " + string(raw)
		}

		calls = append(calls, s)
	}

	fc := &client.FakeClient{
		GetFunc: func(p string) ([]byte, error) {
			record("GET", p, nil)

			if strings.HasSuffix(p, "/schema") {
				return nil, nil
			}

			return []byte(`{"data":[{"id":"a","patch":"{\"op\":\"add\",\"value\":{\"password\":\"s3cr3t\"}}"}],"pagination":{"page":1}}`), nil
		},
		PostFunc: func(p string, b any) ([]byte, error) {
			record("POST", p, b)

			return []byte(`{"ok":false,"reason":"Path [/a/] already exists"}`), nil
		},
		PutFunc:    func(p string, b any) ([]byte, error) { record("PUT", p, nil); return []byte(`{}`), nil },
		DeleteFunc: func(p string) error { record("DELETE", p, nil); return nil },
	}
	s := newTestService(fc)

	if _, err := s.ListSharedPolicyGroups("hdr", 2, 5); err != nil {
		t.Fatal(err)
	}

	_, _ = s.DeploySharedPolicyGroup("g 1")
	_, _ = s.UndeploySharedPolicyGroup("g1")
	_ = s.DeleteSharedPolicyGroup("g1")
	_, _ = s.CreateUserToken("u1", "ci")
	_ = s.DeleteUserToken("u1", "t1")
	_, _ = s.UpdateAPIFromImport("a1", json.RawMessage(`{}`))

	schema, err := s.GetPluginSchema("policies", "key-less")
	if err != nil || schema != nil {
		t.Fatalf("a 204 schema must be nil, got %s %v", schema, err)
	}

	ok, reason, err := s.VerifyAPIPaths("a1", []string{"/a/"})
	if err != nil || ok || !strings.Contains(reason, "already exists") {
		t.Fatalf("verify: %v %q %v", ok, reason, err)
	}

	audits, err := s.ListAPIAudits("a1", ListAuditsParams{Events: []string{"API_UPDATED", "PLAN_CREATED"}, From: 1, To: 2, Page: 1, PerPage: 10})
	if err != nil || strings.Contains(string(audits.Data[0]), "s3cr3t") {
		t.Fatalf("audit patch not redacted: %s %v", audits.Data[0], err)
	}

	want := []string{
		"GET /management/v2/environments/ENV/shared-policy-groups?page=2&perPage=5&q=hdr",
		"POST /management/v2/environments/ENV/shared-policy-groups/g%201/_deploy",
		"POST /management/v2/environments/ENV/shared-policy-groups/g1/_undeploy",
		"DELETE /management/v2/environments/ENV/shared-policy-groups/g1",
		`POST /management/organizations/ORG/users/u1/tokens {"name":"ci"}`,
		"DELETE /management/organizations/ORG/users/u1/tokens/t1",
		"PUT /management/v2/environments/ENV/apis/a1/_import/definition",
		"GET /management/v2/organizations/ORG/plugins/policies/key-less/schema",
		`POST /management/v2/environments/ENV/apis/_verify/paths {"apiId":"a1","paths":[{"path":"/a/"}]}`,
		"GET /management/v2/environments/ENV/apis/a1/audits?events=API_UPDATED%2CPLAN_CREATED&from=1&page=1&perPage=10&to=2",
	}

	if strings.Join(calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s\nwant:\n%s", strings.Join(calls, "\n"), strings.Join(want, "\n"))
	}
}

func TestListAPILogsSendsStatuses(t *testing.T) {
	var got string

	s := newTestService(&client.FakeClient{GetFunc: func(p string) ([]byte, error) {
		got = p

		return []byte(`{"data":[],"pagination":{}}`), nil
	}})

	if _, err := s.ListAPILogs("a1", ListAPILogsParams{Statuses: []int{500, 502}, Page: 1, PerPage: 5}); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(got, "statuses=500&statuses=502") {
		t.Fatalf("path %s", got)
	}
}

func TestGatewayServes(t *testing.T) {
	cases := []struct {
		gw, api []string
		want    bool
	}{
		{nil, nil, true},
		{nil, []string{"internal"}, true},
		{[]string{"internal"}, []string{"internal"}, true},
		{[]string{"internal", "edge"}, []string{"edge"}, true},
		{[]string{"internal"}, []string{"external"}, false},
		{[]string{"internal"}, nil, false},
		{[]string{"!external"}, []string{"internal"}, true},
		{[]string{"!external"}, []string{"external"}, false},
		{[]string{"internal", "!external"}, []string{"internal", "external"}, false},
		{[]string{" internal "}, []string{"internal"}, true},
	}

	for _, c := range cases {
		if got := GatewayServes(c.gw, c.api); got != c.want {
			t.Errorf("GatewayServes(%v, %v) = %v, want %v", c.gw, c.api, got, c.want)
		}
	}
}

func TestRunningInstancesDecodes(t *testing.T) {
	s := newTestService(&client.FakeClient{GetFunc: func(p string) ([]byte, error) {
		if !strings.Contains(p, "includeStopped=false") {
			t.Errorf("path %s", p)
		}

		return []byte(`{"content":[{"id":"g1","tags":["a"]},"not-an-object"],"pageNumber":0,"totalElements":2}`), nil
	}})

	got, err := RunningInstances(s)
	if err != nil || len(got) != 1 || got[0]["id"] != "g1" {
		t.Fatalf("%v %v", got, err)
	}
}

func TestRedactPatchKeepsNonJSONAndMasksStrings(t *testing.T) {
	if got := string(redactPatch(json.RawMessage(`not json`))); got != "not json" {
		t.Fatal(got)
	}

	got := string(redactPatch(json.RawMessage(`{"patch":"password=s3cr3t-value"}`)))
	if strings.Contains(got, "s3cr3t-value") {
		t.Fatalf("free-text patch secret kept: %s", got)
	}
}

// SEC-WP15R2-05: an audit patch that is not JSON is masked whole, and a
// patch op on an item of a name/value list (addHeaders/N/value) is masked
// although the header name is not on its path. Secret references are kept;
// non-secret ops keep their value.
func TestRedactPatchCorpus(t *testing.T) {
	const sec = "synthetic-32-char-value-ABCDEFGHIJ"

	patch := func(p string) json.RawMessage {
		b, _ := json.Marshal(map[string]any{"id": "au-1", "patch": p})

		return b
	}

	leaks := map[string]string{
		"nonjson":  "free text " + sec,
		"headerop": `[{"op":"replace","path":"/flows/0/request/0/configuration/addHeaders/0/value","value":"` + sec + `"}]`,
		"propop":   `[{"op":"add","path":"/properties/3/value","value":"` + sec + `"}]`,
		"leafop":   `[{"op":"replace","path":"/endpointGroups/0/endpoints/0/configuration/apiKey","value":"` + sec + `"}]`,
		"objop":    `[{"op":"add","path":"/resources/0/configuration","value":{"clientSecret":"` + sec + `"}}]`,
		"trailing": `[] ` + sec,
	}

	for name, p := range leaks {
		if got := string(redactPatch(patch(p))); strings.Contains(got, sec) {
			t.Errorf("%s: leaked: %s", name, got)
		}
	}

	kept := map[string]string{
		"reference": `[{"op":"replace","path":"/properties/0/value","value":"{#secrets.get('/vault/x')}"}]`,
		"plain":     `[{"op":"replace","path":"/description","value":"weather v2"}]`,
	}

	for name, p := range kept {
		got := string(redactPatch(patch(p)))
		if !strings.Contains(got, `/vault/x`) && !strings.Contains(got, "weather v2") {
			t.Errorf("%s: value lost: %s", name, got)
		}
	}
}
