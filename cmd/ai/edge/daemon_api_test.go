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

package edge

import (
	"encoding/json"
	"strings"
	"testing"

	kit "gravitee.io/gctl/internal/aileaf/aileaftest"
	"gravitee.io/gctl/internal/cmdmeta"
)

const (
	keylessOnAuth  = `{"configured":true,"certificates":[],"methods":{"mtls":false,"keyless":true}}`
	keylessOffAuth = `{"configured":true,"certificates":[],"methods":{"mtls":false,"keyless":false}}`
	certPEM        = "-----BEGIN CERTIFICATE-----\nMIIBfake\n-----END CERTIFICATE-----\n"
)

func TestDaemonAuthGetWarnsOnKeyless(t *testing.T) {
	e, root := newEnv(kit.NewServer().On("GET", authPath, kit.OK(keylessOnAuth)))

	if code := e.Run(t, root(), "daemon-auth", "get"); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	if !strings.Contains(e.Err.String(), "keyless daemon authentication is on") {
		t.Fatalf("stderr = %q", e.Err.String())
	}

	if m, _ := e.JSON(t)["methods"].(map[string]any); m["keyless"] != true {
		t.Fatalf("output = %s", e.Out.String())
	}
}

func TestDaemonGetAndPlatformURLs(t *testing.T) {
	srv := kit.NewServer().
		On("GET", kit.Edge+"/daemon", kit.OK(`{"version":"3.0.1","environmentId":"DEFAULT"}`)).
		On("GET", kit.Edge+"/platform-urls", kit.OK(`{}`))
	e, root := newEnv(srv)

	if code := e.Run(t, root(), "daemon", "get"); code != 0 || e.JSON(t)["version"] != "3.0.1" {
		t.Fatalf("daemon get: %d %s", code, e.Out.String())
	}

	e.Out.Reset()

	if code := e.Run(t, root(), "platform-urls"); code != 0 {
		t.Fatalf("platform-urls exit = %d", code)
	}
}

func TestSetMethodsNeedsAFlagAndValidValues(t *testing.T) {
	for _, args := range [][]string{{"daemon-auth", "set-methods"}, {"daemon-auth", "set-methods", "--keyless", "maybe"}} {
		e, root := newEnv(kit.NewServer())

		if code := e.Run(t, root(), args...); code != 2 {
			t.Fatalf("%v exit = %d, want 2", args, code)
		}

		if len(e.Calls()) != 0 {
			t.Fatalf("calls = %v", e.Calls())
		}
	}
}

func methodsServer(after string) *kit.Server {
	return kit.NewServer().
		On("GET", authPath, kit.OK(keylessOnAuth), kit.OK(after)).
		On("PUT", authPath+"/methods", kit.OK("{}"))
}

func TestSetMethodsConfirmFlow(t *testing.T) {
	e, root := newEnv(methodsServer(keylessOffAuth))

	if code := e.Run(t, root(), "daemon-auth", "set-methods", "--keyless", "off"); code != 2 {
		t.Fatalf("unconfirmed exit = %d, want 2", code)
	}

	if e.Count("PUT", authPath+"/methods") != 0 {
		t.Fatalf("PUT without confirmation: %v", e.Calls())
	}

	e2, root2 := newEnv(methodsServer(keylessOffAuth))
	tok := e2.ConfirmToken(t, root2, "daemon-auth", "set-methods", "--keyless", "off")

	srv := methodsServer(keylessOffAuth)
	e3, root3 := newEnv(srv)

	if code := e3.Run(t, root3(), "daemon-auth", "set-methods", "--keyless", "off", "--confirm", tok); code != 0 {
		t.Fatalf("exit = %d: %s", code, e3.Err.String())
	}

	body, _ := json.Marshal(srv.Bodies("PUT", authPath+"/methods")[0])
	if string(body) != `{"mtls":false,"keyless":false}` {
		t.Fatalf("body = %s", body)
	}

	if out := e3.JSON(t); out["keyless"] != false || out["status"] != "methods-set" {
		t.Fatalf("output = %v", out)
	}
}

func TestSetMethodsReadBackMismatch(t *testing.T) {
	e, root := newEnv(methodsServer(keylessOffAuth))
	tok := e.ConfirmToken(t, root, "daemon-auth", "set-methods", "--keyless", "off")

	e2, root2 := newEnv(methodsServer(keylessOnAuth))
	if code := e2.Run(t, root2(), "daemon-auth", "set-methods", "--keyless", "off", "--confirm", tok); code != 6 {
		t.Fatalf("exit = %d, want 6", code)
	}
}

func TestSetMethodsUnchangedSendsNoPUT(t *testing.T) {
	e, root := newEnv(methodsServer(keylessOnAuth))

	if code := e.Run(t, root(), "daemon-auth", "set-methods", "--keyless", "on"); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	if e.Count("PUT", authPath+"/methods") != 0 || e.JSON(t)["status"] != "unchanged" {
		t.Fatalf("calls = %v out = %s", e.Calls(), e.Out.String())
	}
}

func TestCertInspectPostsThePEM(t *testing.T) {
	srv := kit.NewServer().On("POST", authPath+"/certificate/_validate",
		kit.OK(`{"thumbprint":"ab12","subject":"CN=x","issuer":"CN=x","notAfter":"2027-01-01T00:00:00Z"}`))
	e, root := newEnv(srv)

	if code := e.Run(t, root(), "daemon-auth", "cert", "inspect", "-f", writeFile(t, certPEM)); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	if e.JSON(t)["thumbprint"] != "ab12" || len(e.Calls()) != 1 {
		t.Fatalf("out = %s calls = %v", e.Out.String(), e.Calls())
	}
}

func TestCertInspectRefusesAPrivateKey(t *testing.T) {
	e, root := newEnv(kit.NewServer())

	if code := e.Run(t, root(), "daemon-auth", "cert", "inspect", "-f",
		writeFile(t, "-----BEGIN PRIVATE KEY-----\nx\n-----END PRIVATE KEY-----\n")); code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}

	if len(e.Calls()) != 0 {
		t.Fatalf("calls = %v", e.Calls())
	}
}

func enrolServer(after string) *kit.Server {
	return kit.NewServer().
		On("POST", authPath+"/certificate/_validate", kit.OK(`{"thumbprint":"ab12"}`)).
		On("GET", authPath, kit.OK(keylessOffAuth), kit.OK(after)).
		On("PUT", authPath+"/certificate", kit.OK("{}"))
}

func TestCertEnrolConfirmAndReadBack(t *testing.T) {
	enrolled := `{"certificates":[{"id":"c1","thumbprint":"ab12"}],"methods":{"mtls":true,"keyless":false}}`
	file := writeFile(t, certPEM)

	e, root := newEnv(enrolServer(enrolled))
	if code := e.Run(t, root(), "daemon-auth", "cert", "enrol", "-f", file); code != 2 || e.Count("PUT", authPath+"/certificate") != 0 {
		t.Fatalf("unconfirmed: exit %d calls %v", code, e.Calls())
	}

	e2, root2 := newEnv(enrolServer(enrolled))
	tok := e2.ConfirmToken(t, root2, "daemon-auth", "cert", "enrol", "-f", file)

	e3, root3 := newEnv(enrolServer(enrolled))
	if code := e3.Run(t, root3(), "daemon-auth", "cert", "enrol", "-f", file, "--confirm", tok); code != 0 {
		t.Fatalf("exit = %d: %s", code, e3.Err.String())
	}

	if out := e3.JSON(t); out["status"] != "enrolled" || out["id"] != "ab12" {
		t.Fatalf("output = %v", out)
	}

	e4, root4 := newEnv(enrolServer(keylessOffAuth))
	if code := e4.Run(t, root4(), "daemon-auth", "cert", "enrol", "-f", file, "--confirm", tok); code != 6 {
		t.Fatalf("not listed after enrol: exit = %d, want 6", code)
	}
}

func removeServer(before, after string) *kit.Server {
	return kit.NewServer().
		On("GET", authPath, kit.OK(before), kit.OK(after)).
		On("DELETE", authPath+"/certificate/c1", kit.OK(""))
}

func TestCertRemove(t *testing.T) {
	listed := `{"certificates":[{"id":"c1"}],"methods":{"mtls":true,"keyless":false}}`

	e, root := newEnv(removeServer(keylessOffAuth, keylessOffAuth))
	if code := e.Run(t, root(), "daemon-auth", "cert", "remove", "c1", "--dry-run"); code != 5 {
		t.Fatalf("unknown certificate: exit = %d, want 5", code)
	}

	e2, root2 := newEnv(removeServer(listed, keylessOffAuth))
	tok := e2.ConfirmToken(t, root2, "daemon-auth", "cert", "remove", "c1")

	e3, root3 := newEnv(removeServer(listed, keylessOffAuth))
	if code := e3.Run(t, root3(), "daemon-auth", "cert", "remove", "c1", "--confirm", tok); code != 0 {
		t.Fatalf("exit = %d: %s", code, e3.Err.String())
	}

	if e3.Count("DELETE", authPath+"/certificate/c1") != 1 {
		t.Fatalf("calls = %v", e3.Calls())
	}

	e4, root4 := newEnv(removeServer(listed, listed))
	if code := e4.Run(t, root4(), "daemon-auth", "cert", "remove", "c1", "--confirm", tok); code != 6 {
		t.Fatalf("still listed: exit = %d, want 6", code)
	}

	e5, root5 := newEnv(kit.NewServer())
	if code := e5.Run(t, root5(), "daemon-auth", "cert", "remove", "a/b"); code != 2 || len(e5.Calls()) != 0 {
		t.Fatalf("malformed id: exit %d calls %v", code, e5.Calls())
	}
}

const templates = `[{"id":"claude-code","name":"Claude Code","configurable":true,"defaults":{"routes":[{"path":"/v1/messages"}]}},{"id":"bare","name":"Bare"}]`

func TestAgentTemplateListAndIDs(t *testing.T) {
	e, root := newEnv(kit.NewServer().On("GET", kit.Edge+"/agents", kit.OK(templates)))
	e.F.OutputFormat = "id"

	if code := e.Run(t, root(), "agent-template", "list"); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	if e.Out.String() != "claude-code\nbare\n" {
		t.Fatalf("ids = %q", e.Out.String())
	}
}

func TestAPIListQueryAndEnvelope(t *testing.T) {
	e, root := newEnv(kit.NewServer().On("GET", kit.Edge+"/apis",
		kit.OK(`{"items":[{"id":"a1","name":"one"}],"matchingApis":36,"truncated":true}`)))

	if code := e.Run(t, root(), "api", "list", "--query", "one two"); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	if got := e.Calls()[0]; got != "GET "+kit.Edge+"/apis?q=one+two" {
		t.Fatalf("call = %s", got)
	}

	out := e.JSON(t)
	pg, _ := out["pagination"].(map[string]any)

	// one page of a longer list, like every other list: truncated means
	// an --all cap, and stderr says how many there are.
	if out["truncated"] != false || pg["totalCount"] != float64(36) || pg["pageCount"] != float64(36) {
		t.Fatalf("envelope = %v", out)
	}

	if msg := e.Err.String(); !strings.Contains(msg, "showing 1 of 36; the server answers at most 20 APIs per search") ||
		strings.Contains(msg, "truncated") || strings.Contains(msg, "--all") {
		t.Fatalf("stderr = %q", msg)
	}

	// a complete answer prints no note
	e3, root3 := newEnv(kit.NewServer().On("GET", kit.Edge+"/apis",
		kit.OK(`{"items":[{"id":"a1","name":"one"}],"matchingApis":1,"truncated":false}`)))
	if code := e3.Run(t, root3(), "api", "list"); code != 0 || e3.Err.String() != "" {
		t.Fatalf("complete list: exit %d stderr %q", code, e3.Err.String())
	}

	e2, root2 := newEnv(kit.NewServer())
	if code := e2.Run(t, root2(), "api", "list", "--query", " "); code != 2 || len(e2.Calls()) != 0 {
		t.Fatalf("empty query: exit %d calls %v", code, e2.Calls())
	}
}

func TestAPIGetUnwrapsTheArrayAndMaps404(t *testing.T) {
	srv := kit.NewServer().
		On("GET", kit.Edge+"/apis/a1", kit.OK(`[{"id":"a1","name":"one"}]`)).
		On("GET", kit.Edge+"/apis/gone", kit.OK(`[]`))
	e, root := newEnv(srv)

	if code := e.Run(t, root(), "api", "get", "a1"); code != 0 || e.JSON(t)["name"] != "one" {
		t.Fatalf("get: %d %s", code, e.Out.String())
	}

	if code := e.Run(t, root(), "api", "get", "gone"); code != 5 {
		t.Fatalf("empty array: exit = %d, want 5", code)
	}
}

func createServer(existing string) *kit.Server {
	return kit.NewServer().
		On("GET", kit.Edge+"/agents", kit.OK(templates)).
		On("GET", kit.Edge+"/apis", kit.OK(existing)).
		On("POST", kit.Edge+"/apis", kit.OK(`{"id":"new1","name":"edge-1","path":"/edge-1","url":"https://gw.example.com/edge-1"}`)).
		On("GET", kit.Edge+"/apis/new1", kit.OK(`[{"id":"new1","name":"edge-1"}]`))
}

func TestAPICreateDefaultsTheRouteAndReadsBack(t *testing.T) {
	srv := createServer(`{"items":[],"matchingApis":0,"truncated":false}`)
	e, root := newEnv(srv)

	if code := e.Run(t, root(), "api", "create", "--name", "edge-1", "--context-path", "/edge-1", "--agent", "claude-code"); code != 0 {
		t.Fatalf("exit = %d: %s", code, e.Err.String())
	}

	body, _ := srv.Bodies("POST", kit.Edge+"/apis")[0].(map[string]any)
	if body["routePath"] != "/v1/messages" || body["agentId"] != "claude-code" || body["path"] != "/edge-1" {
		t.Fatalf("body = %v", body)
	}

	if out := e.JSON(t); out["id"] != "new1" || out["status"] != "created" {
		t.Fatalf("output = %v", out)
	}
}

func TestAPICreateRefusesADuplicateName(t *testing.T) {
	e, root := newEnv(createServer(`{"items":[{"id":"x","name":"edge-1"}],"matchingApis":1,"truncated":false}`))

	if code := e.Run(t, root(), "api", "create", "--name", "edge-1", "--context-path", "/edge-1", "--agent", "claude-code"); code != 6 {
		t.Fatalf("exit = %d, want 6", code)
	}

	if e.Count("POST", kit.Edge+"/apis") != 0 {
		t.Fatalf("POST sent for a duplicate: %v", e.Calls())
	}
}

func TestAPICreateValidation(t *testing.T) {
	for _, args := range [][]string{
		{"api", "create", "--context-path", "/x", "--agent", "claude-code"},
		{"api", "create", "--name", "x", "--context-path", "x", "--agent", "claude-code"},
		{"api", "create", "--name", "x", "--context-path", "/x"},
	} {
		e, root := newEnv(kit.NewServer())
		if code := e.Run(t, root(), args...); code != 2 || len(e.Calls()) != 0 {
			t.Fatalf("%v: exit %d calls %v", args, code, e.Calls())
		}
	}

	e, root := newEnv(createServer(`{"items":[]}`))
	if code := e.Run(t, root(), "api", "create", "--name", "x", "--context-path", "/x", "--agent", "bare"); code != 2 {
		t.Fatalf("a template without a route needs --route-path: exit %d", code)
	}
}

const (
	subsPath = kit.Edge + "/apis/a1/plans/p1/subscriptions"
	apiA1    = `[{"id":"a1","name":"edge api","plans":[{"id":"p1","name":"jwt","securityType":"jwt","status":"PUBLISHED"}]}]`
)

func TestAPISubscriptionsRedacted(t *testing.T) {
	e, root := newEnv(kit.NewServer().On("GET", kit.Edge+"/apis/a1", kit.OK(apiA1)).On("GET", subsPath,
		kit.OK(`[{"subscriptionId":"s1","applicationId":"app1","applicationName":"App","apiKey":"not-a-real-key-value-123456"}]`)))

	if code := e.Run(t, root(), "api", "subscriptions", "a1", "p1"); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	kit.MustNotContain(t, e.Out.String(), "not-a-real-key-value-123456")

	// The list envelope of the group (edge api list, agent-template list).
	out := e.JSON(t)
	data, _ := out["data"].([]any)
	pg, _ := out["pagination"].(map[string]any)

	if len(data) != 1 || pg["totalCount"] != float64(1) {
		t.Fatalf("output = %s", e.Out.String())
	}

	if item, _ := data[0].(map[string]any); item["subscriptionId"] != "s1" || item["applicationName"] != "App" {
		t.Fatalf("item = %v", data[0])
	}
}

func TestAPISubscriptionsTable(t *testing.T) {
	e, root := newEnv(kit.NewServer().On("GET", kit.Edge+"/apis/a1", kit.OK(apiA1)).On("GET", subsPath,
		kit.OK(`[{"subscriptionId":"s1","applicationId":"app1","applicationName":"Invoicing"}]`)))
	e.F.OutputFormat = "table"

	if code := e.Run(t, root(), "api", "subscriptions", "a1", "p1"); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	lines := strings.Split(strings.TrimSpace(e.Out.String()), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "SUBSCRIPTION ID") ||
		!strings.Contains(lines[0], "APPLICATION ID") || !strings.Contains(lines[1], "Invoicing") {
		t.Fatalf("table = %q", e.Out.String())
	}
}

// The subscriptions route answers [] for an unknown API or a plan of another
// API (live, 4.14.3): the command reads the API first and exits 5 instead of
// reporting "no subscriptions".
func TestAPISubscriptionsOfAnUnknownPlanOrAPIExit5(t *testing.T) {
	for name, api := range map[string]string{"plan of another API": apiA1, "unknown API": `[]`} {
		srv := kit.NewServer().On("GET", kit.Edge+"/apis/a1", kit.OK(api)).
			On("GET", kit.Edge+"/apis/a1/plans/p9/subscriptions", kit.OK(`[]`))
		e, root := newEnv(srv)

		if code := e.Run(t, root(), "api", "subscriptions", "a1", "p9"); code != 5 {
			t.Fatalf("%s: exit = %d, want 5", name, code)
		}

		if e.Count("GET", kit.Edge+"/apis/a1/plans/p9/subscriptions") != 0 {
			t.Fatalf("%s: the subscriptions were read: %v", name, e.Calls())
		}
	}
}

func TestAPISubscriptionsRefusesBadIDsWithoutACall(t *testing.T) {
	for _, args := range [][]string{{"a/1", "p1"}, {"a1", "p%1"}, {"a1", ".."}, {"a1"}} {
		e, root := newEnv(kit.NewServer())

		if code := e.Run(t, root(), append([]string{"api", "subscriptions"}, args...)...); code != 2 || len(e.Calls()) != 0 {
			t.Fatalf("%v: exit %d calls %v", args, code, e.Calls())
		}
	}
}

func TestAPISubscriptionsServerErrorsKeepTheirCode(t *testing.T) {
	for status, want := range map[int]int{403: 4, 500: 9} {
		e, root := newEnv(kit.NewServer().On("GET", kit.Edge+"/apis/a1", kit.OK(apiA1)).
			On("GET", subsPath, kit.Status(status, `{"message":"no"}`)))

		if code := e.Run(t, root(), "api", "subscriptions", "a1", "p1"); code != want {
			t.Fatalf("%d: exit = %d, want %d", status, code, want)
		}
	}

	e, root := newEnv(kit.NewServer().On("GET", kit.Edge+"/apis/a1", kit.OK(`not json`)))
	if code := e.Run(t, root(), "api", "subscriptions", "a1", "p1"); code == 0 || e.Count("GET", subsPath) != 0 {
		t.Fatalf("a non-JSON API answer: exit %d calls %v", code, e.Calls())
	}
}

func TestEdgeAPIReadsMarkTheirUntrustedFields(t *testing.T) {
	_, root := newEnv(kit.NewServer())

	for path, field := range map[string]string{"list": "name", "get": "name", "subscriptions": "applicationName"} {
		c, _, err := root().Find([]string{"api", path})
		if err != nil || c.Annotations[cmdmeta.KeyUntrustedOutputFields] != field {
			t.Fatalf("api %s: untrusted fields %q", path, c.Annotations[cmdmeta.KeyUntrustedOutputFields])
		}
	}
}

// Edge api create is securityRelevant (it creates a published KEY_LESS
// plan) and its plan says so in a note, not only in a description.
func TestAPICreateFlagsTheKeylessPlan(t *testing.T) {
	_, root := newEnv(kit.NewServer())

	c, _, err := root().Find([]string{"api", "create"})
	if err != nil || c.Annotations[cmdmeta.KeySecurityRelevant] != "true" {
		t.Fatal("edge api create is not securityRelevant")
	}

	e, root2 := newEnv(createServer(`{"items":[],"matchingApis":0,"truncated":false}`))
	if code := e.Run(t, root2(), "api", "create", "--name", "edge-1", "--context-path", "/edge-1", "--agent", "claude-code", "--dry-run"); code != 0 {
		t.Fatalf("exit = %d: %s", code, e.Err.String())
	}

	notes, _ := e.JSON(t)["notes"].([]any)
	found := false

	for _, n := range notes {
		s, _ := n.(string)
		found = found || strings.Contains(s, "KEY_LESS")
	}

	if !found {
		t.Fatalf("the plan has no KEY_LESS note: %v", notes)
	}
}
