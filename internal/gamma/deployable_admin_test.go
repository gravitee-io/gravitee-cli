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
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
)

func TestAuditPatchIsRedacted(t *testing.T) {
	body := `{"data":[{"id":"e1","event":"API_UPDATED","patch":"[{\"op\":\"replace\",\"path\":\"/x\",\"value\":{\"clientSecret\":\"cs-canary-0001\"}}]"},
		{"id":"e2","event":"X","patch":"not json cs-canary-0002"},{"id":"e3","event":"Y"}],"page":1,"perPage":10,"totalCount":3,"pageCount":1}`
	rec := client.NewRecordingClient(&client.FakeClient{GetFunc: func(string) ([]byte, error) { return []byte(body), nil }})

	page, err := testService(rec).DeployableAudit("a1", ListOpts{Page: 1, PerPage: 10}, 5, 6)
	if err != nil || len(page.Items) != 3 || page.TotalCount != 3 {
		t.Fatalf("%+v %v", page, err)
	}

	all := string(page.Items[0]) + string(page.Items[1]) + string(page.Items[2])
	if strings.Contains(all, "cs-canary-0001") || strings.Contains(all, "cs-canary-0002") {
		t.Fatalf("patch not redacted: %s", all)
	}

	if q := rec.Calls()[0].Query; q != "from=5&page=1&perPage=10&to=6" {
		t.Fatalf("query %s", q)
	}
}

func TestDeployableRefusesBadInput(t *testing.T) {
	rec := client.NewRecordingClient(&client.FakeClient{})
	s := testService(rec)

	if err := s.DeleteDeployable("a1", "PROXY"); err == nil {
		t.Fatal("unknown kind accepted")
	}

	if _, err := s.DeployableSection("a1", "secrets", ""); err == nil {
		t.Fatal("unknown get section accepted")
	}

	if _, err := s.SetDeployableSection("a1", "scoring", nil); err == nil {
		t.Fatal("a read-only section was writable")
	}

	if _, err := s.DeployableAlertInfo("a1", "values", "users"); err == nil {
		t.Fatal("unknown alert values accepted")
	}

	if _, err := s.DeployableAlertInfo("a1", "secrets", ""); err == nil {
		t.Fatal("unknown alert info accepted")
	}

	if len(rec.Calls()) != 0 {
		t.Fatalf("calls made: %v", rec.Calls())
	}
}

func TestDeployableSectionPaths(t *testing.T) {
	rec := client.NewRecordingClient(&client.FakeClient{
		GetFunc: func(string) ([]byte, error) { return []byte(`{}`), nil },
		PutFunc: func(string, any) ([]byte, error) { return []byte(`{}`), nil },
	})
	s := testService(rec)

	_, _ = s.DeployableSection("a1", "dynamic-properties", "")
	_, _ = s.DeployableSection("a1", "promotion-context", "LLM")
	_, _ = s.SetDeployableSection("a1", "dynamic-properties", map[string]any{})

	base := "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim/deployable/a1"
	want := []string{
		"GET " + base + "/properties/dynamic-provider",
		"GET " + base + "/promotion-context?kind=LLM",
		"PUT " + base + "/properties/dynamic-provider",
	}

	for i, c := range rec.Calls() {
		if c.String() != want[i] {
			t.Fatalf("call %d: %s, want %s", i, c.String(), want[i])
		}
	}
}

func TestAlertNotifierConfigurationIsRedacted(t *testing.T) {
	body := `[{"id":"al1","notifications":[{"type":"webhook","configuration":"{\"url\":\"https://h.example.com\",\"headers\":[{\"name\":\"Authorization\",\"value\":\"Bearer cs-canary-0003-abcdefghijklmnop\"}],\"secret\":\"cs-canary-0004\"}"}]}]`
	rec := client.NewRecordingClient(&client.FakeClient{GetFunc: func(string) ([]byte, error) { return []byte(body), nil }})

	out, err := testService(rec).DeployableAlerts("a1")
	if err != nil || strings.Contains(string(out), "cs-canary-0003") || strings.Contains(string(out), "cs-canary-0004") {
		t.Fatalf("notifier configuration not redacted: %s %v", out, err)
	}

	if !strings.Contains(string(out), "h.example.com") {
		t.Fatalf("non-secret content lost: %s", out)
	}
}

// WP11-SEC-05: a JSON Patch op whose path names a secret field has its
// value masked, at any depth and also when the op is not stringified; an op
// on a public field keeps its value.
func TestAuditPatchOpOnASecretPathIsMasked(t *testing.T) {
	patch := `[{"op":"replace","path":"/apiKey","value":"pk-canary-0001"},` +
		`{"op":"add","path":"/resources/0/configuration/clientSecret","value":"pk-canary-0002"},` +
		`{"op":"replace","path":"/endpointGroups/0/endpoints/0/headers/X-Api-Key","value":"pk-canary-0003"},` +
		`{"op":"replace","path":"/resources/0/configuration/client~1Secret","value":"x"},` +
		`{"op":"replace","path":"/name","value":"public-name"}]`
	quoted := strings.ReplaceAll(patch, `"`, `\"`)
	body := `{"data":[{"id":"e1","event":"API_UPDATED","patch":"` + quoted + `"},` +
		`{"id":"e2","event":"API_UPDATED","patch":[{"op":"replace","path":"/token","value":"pk-canary-0004"}]}],` +
		`"page":1,"perPage":10,"totalCount":2,"pageCount":1}`
	rec := client.NewRecordingClient(&client.FakeClient{GetFunc: func(string) ([]byte, error) { return []byte(body), nil }})

	page, err := testService(rec).DeployableAudit("a1", ListOpts{Page: 1, PerPage: 10}, 0, 0)
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("%+v %v", page, err)
	}

	all := string(page.Items[0]) + string(page.Items[1])
	if strings.Contains(all, "pk-canary-") {
		t.Fatalf("a patch value on a secret path survived: %s", all)
	}

	if !strings.Contains(all, "public-name") {
		t.Fatalf("a public value was masked: %s", all)
	}
}

// The events of an API carry the whole definition as a string (payload),
// which the document redaction does not look into: DeployableEvent and
// DeployablePublishEvents drop it and keep the rest (wp11 r1s3).
func TestEventPayloadsAreDropped(t *testing.T) {
	event := `{"id":"ev1","type":"PUBLISH_API","properties":{"DEPLOYMENT_NUMBER":"1"},"payload":"{\"resources\":[{\"x\":\"cs-canary-0005\"}]}"}`

	for name, call := range map[string]func(Service) ([]byte, error){
		"event": func(s Service) ([]byte, error) { return s.DeployableEvent("a1", "ev1") },
		"page":  func(s Service) ([]byte, error) { return s.DeployablePublishEvents("a1", 1) },
	} {
		body := event
		if name == "page" {
			body = `{"data":[` + event + `],"pagination":{"totalCount":1}}`
		}

		rec := client.NewRecordingClient(&client.FakeClient{GetFunc: func(string) ([]byte, error) { return []byte(body), nil }})

		out, err := call(testService(rec))
		if err != nil || strings.Contains(string(out), "cs-canary-0005") || strings.Contains(string(out), "payload") ||
			!strings.Contains(string(out), "DEPLOYMENT_NUMBER") {
			t.Fatalf("%s: %s %v", name, out, err)
		}
	}

	rec := client.NewRecordingClient(&client.FakeClient{GetFunc: func(string) ([]byte, error) { return []byte(`not json`), nil }})
	if _, err := testService(rec).DeployableEvent("a1", "ev1"); err == nil {
		t.Fatal("an unparsable event must be an error")
	}
}
