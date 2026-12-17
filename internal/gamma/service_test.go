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
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

// routedFake serves recorded fixtures by path suffix.
func routedFake(t *testing.T, routes map[string]string) *client.FakeClient {
	t.Helper()

	get := func(path string) ([]byte, error) {
		p, _, _ := strings.Cut(path, "?")
		for suffix, fixture := range routes {
			if strings.HasSuffix(p, suffix) {
				return respond(t, fixture)
			}
		}

		t.Fatalf("no route for %s", path)

		return nil, nil
	}

	return &client.FakeClient{GetFunc: get, PostFunc: func(string, any) ([]byte, error) { return []byte(`{}`), nil }}
}

func TestCapabilitiesFromRecordedModules(t *testing.T) {
	rec := client.NewRecordingClient(routedFake(t, map[string]string{"/modules": "modules"}))
	s := testService(rec)

	caps, err := s.Capabilities()
	if err != nil {
		t.Fatal(err)
	}

	if caps.APIM != "4.14.3" || caps.Modules["aim"] != "6.0.0" || caps.Modules["authz"] != "3.25.3" || !caps.Verified {
		t.Fatalf("caps = %+v", caps)
	}

	_, _ = s.Capabilities()

	if len(rec.Calls()) != 1 {
		t.Fatalf("Capabilities must be cached per process, got %d calls", len(rec.Calls()))
	}
}

func TestCapabilitiesAuthError(t *testing.T) {
	s := testService(routedFake(t, map[string]string{"/modules": "modules.bogus-bearer"}))

	if _, err := s.Capabilities(); clierr.Classify(err).Code != clierr.CodeAuth {
		t.Fatalf("err = %v, want AUTH", err)
	}
}

func TestIsVerifiedAndCompareVersions(t *testing.T) {
	if IsVerified(map[string]string{"apim": "4.14.4", "aim": "6.0.0", "authz": "3.25.3", "edge": "3.0.1"}) {
		t.Error("4.14.4 is not the verified matrix")
	}

	for _, c := range []struct {
		a, b string
		want int
	}{{"4.14.3", "4.14", 1}, {"4.14", "4.14.0", 0}, {"6.0.0", "6.1.1", -1}, {"4.15.0-alpha.1", "4.14.9", 1}, {"3.25.3", "3.25.3", 0}} {
		if got := CompareVersions(c.a, c.b); got != c.want {
			t.Errorf("CompareVersions(%s,%s) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestCheckRequires(t *testing.T) {
	fake := &client.FakeClient{GetFunc: func(path string) ([]byte, error) {
		if strings.HasSuffix(path, "/_settings") {
			return []byte(`{"features":[],"licensedFeatures":["gamma-aim-hitl"]}`), nil
		}

		_, body := loadFixture(t, "modules")

		return body, nil
	}}

	s := testService(fake)

	for _, ok := range [][]string{nil, {"aim>=6.0.0"}, {"apim>=4.14"}, {"licence:gamma-aim-hitl", "authz>=3.25"}} {
		if err := s.CheckRequires(ok); err != nil {
			t.Errorf("CheckRequires(%v) = %v", ok, err)
		}
	}

	for _, bad := range [][]string{{"aim>=7.0.0"}, {"nosuch>=1"}, {"licence:other"}} {
		if got := clierr.Classify(s.CheckRequires(bad)); got.Code != clierr.CodeUnsupported {
			t.Errorf("CheckRequires(%v) code = %s, want UNSUPPORTED", bad, got.Code.Name())
		}
	}
}

func TestListAIAPIsFiltersTypesOnTheClient(t *testing.T) {
	fake := &client.FakeClient{GetFunc: func(path string) ([]byte, error) {
		return []byte(`{"data":[{"id":"1","type":"MCP_PROXY"},{"id":"2","type":"PROXY"},{"id":"3","type":"LLM_PROXY"},{"id":"4","type":"A2A_PROXY"},{"id":"5","type":"MESSAGE"}],` +
			`"pagination":{"page":1,"perPage":100,"totalCount":5}}`), nil
	}}

	page, err := testService(fake).ListAIAPIs()
	if err != nil || len(page.Items) != 3 {
		t.Fatalf("kept %d APIs (%v), want 3 AI types", len(page.Items), err)
	}
}

func TestDeploymentStateAndLabel(t *testing.T) {
	var posted any

	fake := routedFake(t, map[string]string{"/general": "aim.deployable.general.proxy"})
	fake.PostFunc = func(_ string, body any) ([]byte, error) {
		posted = body

		return []byte(`{}`), nil
	}

	s := testService(fake)

	state, err := s.DeploymentState("91b4d8f1-2d72-59a9-8073-7ea05e0638d4")
	if err != nil || state != "DEPLOYED" {
		t.Fatalf("state = %q, %v", state, err)
	}

	if _, err := s.DeployAPI("id-1", strings.Repeat("x", 40)); err != nil {
		t.Fatal(err)
	}

	label, _ := posted.(map[string]string)
	if n := len(label["deploymentLabel"]); n != MaxDeploymentLabel {
		t.Fatalf("label length = %d, want %d", n, MaxDeploymentLabel)
	}
}

func TestInvalidIDMakesNoCall(t *testing.T) {
	rec := client.NewRecordingClient(nil)
	s := testService(rec)

	_, err := s.DeployableGeneral("../policies")
	if clierr.Classify(err).Code != clierr.CodeUsage || len(rec.Calls()) != 0 {
		t.Fatalf("err=%v calls=%d; want usage error and zero calls", err, len(rec.Calls()))
	}

	if _, err := s.DeployAPI("", "x"); err == nil || len(rec.Calls()) != 0 {
		t.Fatal("an empty id must fail before any call")
	}
}

// TestCanariesNeverLeaveTheService injects canaries at every known secret
// path of a recorded MCP studio detail: the redacted method hides them all,
// and only the …Unredacted escape hatch returns them.
func TestCanariesNeverLeaveTheService(t *testing.T) {
	_, body := loadFixture(t, "aim.mcp-proxy.studio")

	var doc any
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatal(err)
	}

	canaries := redact.NewCanaries()
	if n := canaries.InjectKnownPaths(doc); n == 0 {
		t.Fatal("the studio fixture has no known secret path")
	}

	poisoned, _ := json.Marshal(doc)
	s := testService(&client.FakeClient{GetFunc: func(string) ([]byte, error) { return poisoned, nil }})

	red, err := s.APIDefinition("id-1")
	if err != nil {
		t.Fatal(err)
	}

	if leaked := canaries.FindIn(string(red)); len(leaked) > 0 {
		t.Fatalf("%d canaries leaked through a redacted method", len(leaked))
	}

	raw, _ := s.APIDefinitionUnredacted("id-1")
	if len(canaries.FindIn(string(raw))) == 0 {
		t.Fatal("the Unredacted method must return the raw body")
	}
}

func TestAnalyticsWindowQuery(t *testing.T) {
	rec := client.NewRecordingClient(routedFake(t, map[string]string{
		"/requests-count": "v2.analytics.requests-count.proxy", "/response-status-ranges": "v2.analytics.status-ranges.proxy",
	}))
	s := testService(rec)

	if _, err := s.RequestsCount("id-1", 1000, 2000); err != nil {
		t.Fatal(err)
	}

	if _, err := s.StatusRanges("id-1", 1000, 2000); err != nil {
		t.Fatal(err)
	}

	for _, c := range rec.Calls() {
		if c.Query != "from=1000&to=2000" || strings.Contains(c.Path, "/stats") {
			t.Errorf("call %s", c)
		}
	}
}
