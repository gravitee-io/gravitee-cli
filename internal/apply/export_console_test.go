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

package apply

import (
	"bytes"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/automation"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/config"
)

const (
	appID = "96213a18-a211-4cdc-9de6-032373a1288f"
	v1App = "/management/organizations/DEFAULT/environments/DEFAULT/applications/"
)

// consoleFake answers a GET whose path (without the query) is a key of
// routes, and 404 otherwise. It records every call.
func consoleFake(routes map[string]string) (*client.RecordingClient, automation.Client) {
	rec := client.NewRecordingClient(&client.FakeClient{GetFunc: func(p string) ([]byte, error) {
		path, _, _ := strings.Cut(p, "?")
		if body, ok := routes[path]; ok {
			return []byte(body), nil
		}

		return nil, client.MapHTTPError(404, []byte(`{"message":"not found"}`))
	}})

	return rec, automation.NewClient(rec, &config.ResolvedContext{Org: "DEFAULT", Env: "DEFAULT"})
}

// loadExport renders x as a GKO manifest and loads it back.
func loadExport(t *testing.T, x *Export) *Doc {
	t.Helper()

	data, err := yaml.Marshal(x.Manifest("gko"))
	if err != nil {
		t.Fatal(err)
	}

	set, err := Load([]string{"-"}, bytes.NewReader(data))
	if err != nil {
		t.Fatalf("the export does not load: %v\n%s", err, data)
	}

	if len(set.Docs) != 1 {
		t.Fatalf("%d documents", len(set.Docs))
	}

	return set.Docs[0]
}

func TestExportConsoleApplication(t *testing.T) {
	rec, auto := consoleFake(map[string]string{v1App + appID: `{"id":"` + appID + `","name":"Mobile App","description":"",
		"type":"SIMPLE","groups":["g-1"],"status":"ACTIVE","api_key_mode":"SHARED","domain":"example.com",
		"owner":{"id":"u-1","displayName":"someone"},"picture_url":"http://x/picture",
		"settings":{"app":{"type":"web","client_id":"mobile"},"tls":{"client_certificate":"-----BEGIN CERTIFICATE-----"}}}`})

	x, err := FromConsole(auto, "application", "", appID, "")
	if err != nil {
		t.Fatal(err)
	}

	if x.Kind != "Application" || x.Key != "mobile-app" {
		t.Fatalf("export %+v", x)
	}

	d := loadExport(t, x)
	if d.Hrid != "mobile-app" || d.Body["description"] != "Mobile App" || d.Body["domain"] != "example.com" {
		t.Fatalf("doc %+v", d.Body)
	}

	settings, _ := d.Body["settings"].(map[string]any)
	app, _ := settings["app"].(map[string]any)
	tls, _ := settings["tls"].(map[string]any)

	if app["clientId"] != "mobile" || app["type"] != "web" || tls["clientCertificate"] == nil {
		t.Fatalf("settings %v", settings)
	}

	for _, k := range []string{"owner", "primaryOwner", "picture_url", "api_key_mode", "id", "status"} {
		if _, ok := d.Body[k]; ok {
			t.Errorf("%s is exported", k)
		}
	}

	warn := strings.Join(x.Warnings, "\n")
	for _, want := range []string{"never adopts", "/description is empty", "/groups", "SHARED", "primary owner"} {
		if !strings.Contains(warn, want) {
			t.Errorf("no warning about %q:\n%s", want, warn)
		}
	}

	if len(rec.Calls()) != 1 || len(rec.MutatingCalls()) != 0 {
		t.Fatalf("calls %v", rec.Calls())
	}
}

func TestExportConsoleApplicationShapes(t *testing.T) {
	_, auto := consoleFake(map[string]string{
		v1App + "oauth": `{"name":"Web","hrid":"web-app","description":"d","status":"ARCHIVED",
			"settings":{"oauth":{"application_type":"WEB","grant_types":["authorization_code"],"client_secret":"s3cr3t-value"},
			"tls":{"other":"x"}}}`,
		v1App + "agent": `{"name":"Bot","type":"AGENT","settings":{"agent":{"entity_id":"agent.bot"}}}`,
		v1App + "bare":  `{"name":"AB","description":"d"}`,
	})

	x, err := FromConsole(auto, "application", "", "oauth", "")
	if err != nil {
		t.Fatal(err)
	}

	oauth, _ := x.Body["settings"].(map[string]any)["oauth"].(map[string]any)
	if x.Key != "web-app" || x.Body["status"] != "ARCHIVED" || oauth["applicationType"] != "web" || oauth["clientSecret"] != nil {
		t.Fatalf("export %+v", x.Body)
	}

	if redirects, _ := oauth["redirectUris"].([]any); redirects == nil {
		t.Fatalf("redirectUris %v", oauth["redirectUris"])
	}

	warn := strings.Join(x.Warnings, "\n")
	if strings.Contains(warn, "never adopts") || !strings.Contains(warn, "new OAuth client") || !strings.Contains(warn, "/settings/tls") {
		t.Fatalf("warnings %s", warn)
	}

	if _, err := FromConsole(auto, "application", "", "agent", ""); codeOf(err) != 8 {
		t.Fatalf("agent application: %v", err)
	}

	if b, err := FromConsole(auto, "application", "", "bare", "mine"); err != nil || b.Key != "mine" || b.Body["settings"] != nil {
		t.Fatalf("bare: %v %+v", err, b)
	}

	if b, _ := FromConsole(auto, "application", "", "bare", ""); b.Key != "app-ab" {
		t.Fatalf("short name hrid %q", b.Key)
	}

	if _, err := FromConsole(auto, "application", "", "gone", ""); codeOf(err) != 5 {
		t.Fatalf("missing: %v", err)
	}

	if _, err := FromConsole(auto, "application", "api-1", appID, ""); codeOf(err) != 2 {
		t.Fatalf("--parent on an application: %v", err)
	}
}

const (
	apiUUID = "6c530064-0b2c-4004-9300-640b2ca00499"
	autoAPI = "/automation/organizations/DEFAULT/environments/DEFAULT/apis/" + apiUUID
	v2Subs  = "/management/v2/organizations/DEFAULT/environments/DEFAULT/apis/" + apiUUID + "/subscriptions/"
)

// subscription metadata values that may be a per-consumer credential are
// exported as SECRET_ placeholders, by key name or by shape; a short value,
// a reference and an already masked value are kept as they are.
func TestExportSubscriptionMetadataCredentials(t *testing.T) {
	const (
		llm     = "Mk1Nn2Bb3Vv4Cc5"
		partner = "Pk9Oo8Ii7Uu6Yy5"
		backend = "Bb1Vv2"
		openai  = "Ok1Ll2Jj3Hh4Gg5Ff6"
	)

	_, auto := consoleFake(map[string]string{
		autoAPI:       `{"id":"` + apiUUID + `","name":"Orders API","type":"PROXY","plans":[{"id":"p-gold","name":"Gold"}]}`,
		v1App + appID: `{"id":"` + appID + `","name":"Mobile App"}`,
		v2Subs + "s-1": `{"id":"s-1","api":{"id":"` + apiUUID + `"},"plan":{"id":"p-gold"},"application":{"id":"` + appID + `"},
			"metadata":{"llm_key":"` + llm + `","partner_key":"` + partner + `","backend_auth":"` + backend + `","openai":"` + openai + `",
			"tier":"gold","note":"a long sentence with spaces in it","ref":"{#context.attributes['k']}","count":3}}`,
	})

	sub, err := FromConsole(auto, "subscription", apiUUID, "s-1", "")
	if err != nil {
		t.Fatal(err)
	}

	data, err := yaml.Marshal(sub.Manifest("gko"))
	if err != nil {
		t.Fatal(err)
	}

	for _, v := range []string{llm, partner, backend, openai} {
		if strings.Contains(string(data), v) {
			t.Fatalf("a metadata credential is exported:\n%s", data)
		}
	}

	for _, keep := range []string{"tier: gold", "a long sentence", "#context.attributes", "count: 3",
		"SECRET_SUBSCRIPTION_MOBILE_APP_GOLD_METADATA_LLM_KEY", "SECRET_SUBSCRIPTION_MOBILE_APP_GOLD_METADATA_OPENAI"} {
		if !strings.Contains(string(data), keep) {
			t.Errorf("%q missing:\n%s", keep, data)
		}
	}

	if w := strings.Join(sub.Warnings, "\n"); !strings.Contains(w, "/metadata/backend_auth, /metadata/llm_key, /metadata/openai, /metadata/partner_key") {
		t.Fatalf("warnings:\n%s", w)
	}

	if _, err := Load([]string{"-"}, bytes.NewReader(data)); err != nil {
		t.Fatalf("the export does not load: %v", err)
	}
}

// the API, application and subscription of one console set export into
// manifests that load together: the subscription names the hrids the
// API's and the application's own exports carry.
func TestExportConsoleSubscription(t *testing.T) {
	rec, auto := consoleFake(map[string]string{
		autoAPI: `{"id":"` + apiUUID + `","name":"Orders API","type":"PROXY","plans":[
			{"id":"p-gold","name":"Gold Keys","security":{"type":"API_KEY"}},{"id":"p-free","name":"Free","hrid":"free-plan"}]}`,
		v1App + appID: `{"id":"` + appID + `","name":"Mobile App","description":"d"}`,
		v2Subs + "s-1": `{"id":"s-1","api":{"id":"` + apiUUID + `"},"plan":{"id":"p-gold"},"application":{"id":"` + appID + `"},
			"status":"PAUSED","metadata":{"tier":"gold"},"endingAt":"2040-01-01T00:00:00Z",
			"consumerConfiguration":{"entrypointId":"webhook","entrypointConfiguration":{"headers":[{"name":"Authorization","value":"Bearer abcdef0123456789abcdef"}]}},
			"subscribedBy":{"id":"u-1"}}`,
		v2Subs + "s-2": `{"id":"s-2","api":{"id":"` + apiUUID + `"},"plan":{"id":"p-gone"},"application":{"id":"` + appID + `"}}`,
	})

	sub, err := FromConsole(auto, "subscription", apiUUID, "s-1", "")
	if err != nil {
		t.Fatal(err)
	}

	if sub.Kind != "Subscription" || sub.Key != "mobile-app-gold-keys" {
		t.Fatalf("export %+v", sub)
	}

	want := map[string]any{"apiHrid": "orders-api", "applicationHrid": "mobile-app", "planHrid": "gold-keys",
		"endingAt": "2040-01-01T00:00:00Z"}
	for k, v := range want {
		if sub.Body[k] != v {
			t.Errorf("%s = %v, want %v", k, sub.Body[k], v)
		}
	}

	if _, ok := sub.Body["subscribedBy"]; ok || sub.Body["apiKeys"] != nil {
		t.Fatalf("body %v", sub.Body)
	}

	meta, _ := sub.Manifest("gko")["metadata"].(map[string]any)
	if ann, _ := meta["annotations"].(map[string]any); ann[NoteAnnotation] != apiKeyNote {
		t.Fatalf("metadata %v", meta)
	}

	warn := strings.Join(sub.Warnings, "\n")
	for _, w := range []string{"API keys are never exported", "PAUSED", "SECRET_SUBSCRIPTION_MOBILE_APP_GOLD_KEYS_CONSUMERCONFIGURATION"} {
		if !strings.Contains(warn, w) {
			t.Errorf("no warning %q:\n%s", w, warn)
		}
	}

	api, err := FromConsole(auto, "api", "", apiUUID, "")
	if err != nil {
		t.Fatal(err)
	}

	app, err := FromConsole(auto, "application", "", appID, "")
	if err != nil {
		t.Fatal(err)
	}

	var all bytes.Buffer

	for _, x := range []*Export{app, api, sub} {
		data, err := yaml.Marshal(x.Manifest("gko"))
		if err != nil {
			t.Fatal(err)
		}

		all.WriteString("---\n")
		all.Write(data)
	}

	if _, err := Load([]string{"-"}, &all); err != nil {
		t.Fatalf("the three exports do not load together: %v", err)
	}

	if _, err := FromConsole(auto, "subscription", apiUUID, "s-2", ""); codeOf(err) != 5 {
		t.Fatalf("unknown plan: %v", err)
	}

	if _, err := FromConsole(auto, "subscription", "", "s-1", ""); codeOf(err) != 2 {
		t.Fatalf("no --parent: %v", err)
	}

	if _, err := FromConsole(auto, "subscription", "../x", "s-1", ""); codeOf(err) != 2 {
		t.Fatalf("bad --parent: %v", err)
	}

	if len(rec.MutatingCalls()) != 0 {
		t.Fatal("an export wrote")
	}
}

// the refs of a bulk export are offline: an API or application that is not
// in the export is not read.
func TestConsoleRefsOffline(t *testing.T) {
	rec, auto := consoleFake(nil)
	refs := newConsoleRefs(auto)
	refs.offline = true

	if _, err := refs.api("a"); codeOf(err) != 5 {
		t.Fatalf("api: %v", err)
	}

	if _, err := refs.app("b"); codeOf(err) != 5 {
		t.Fatalf("app: %v", err)
	}

	refs.offline = false
	if _, err := refs.api(apiUUID); codeOf(err) != 5 {
		t.Fatalf("api read: %v", err)
	}

	if _, err := refs.app("b"); codeOf(err) != 5 {
		t.Fatalf("app read: %v", err)
	}

	if len(rec.Calls()) != 2 {
		t.Fatalf("calls %v", rec.Calls())
	}
}

const aimServers = "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim/catalog/mcp-servers/"

func catalogServerFake() automation.Client {
	_, auto := consoleFake(map[string]string{
		aimServers + "gh": `{"id":"gh","slug":"github","entityId":"mcp-server.github","kind":"mcp-server",
			"extensions":{"authType":"bearer","authHeaderName":"Authorization","endpoint":"https://mcp.example.com/mcp/",
			"transport":"http","description":"GitHub tools","discoverySecretStored":true}}`,
		aimServers + "oa": `{"id":"oa","slug":"Docs","entityId":"Docs Server","extensions":{"authType":"oauth2",
			"oauthClientId":"cli","oauthTokenUrl":"https://auth.example.com/token","oauthScope":"mcp.read","endpoint":"http://docs:8080/mcp"}}`,
		aimServers + "odd":  `{"id":"odd","entityId":"mcp-server.odd","extensions":{"authType":"mtls","endpoint":"::bad"}}`,
		aimServers + "none": `{"id":"none","slug":"open","entityId":"mcp-server.open","hrid":"open-server","extensions":{"authType":"none","endpoint":"https://open.example.com/mcp"}}`,
	})

	return auto
}

func TestExportConsoleCatalogServer(t *testing.T) {
	x, err := FromConsole(catalogServerFake(), "mcp-server", "", "gh", "")
	if err != nil {
		t.Fatal(err)
	}

	d := loadExport(t, x)
	conn, _ := d.Body["connection"].(map[string]any)
	auth, _ := conn["auth"].(map[string]any)

	if d.Kind != "CatalogMcpServer" || d.Hrid != "github" || d.Body["entityId"] != "mcp-server.github" ||
		d.Body["description"] != "GitHub tools" || conn["transport"] != "HTTP" || auth["type"] != "HEADER" ||
		auth["name"] != "Authorization" {
		t.Fatalf("doc %v", d.Body)
	}

	if vf, ok := valueFrom(auth["value"]); !ok || vf["env"] != "SECRET_CATALOG_MCP_SERVER_GITHUB_CONNECTION_AUTH_VALUE" {
		t.Fatalf("auth value %v", auth["value"])
	}

	warn := strings.Join(x.Warnings, "\n")
	for _, w := range []string{"never adopts", "Bearer <token>", "mcp.example.com", "discovers them"} {
		if !strings.Contains(warn, w) {
			t.Errorf("no warning %q:\n%s", w, warn)
		}
	}
}

func TestExportConsoleCatalogServerAuth(t *testing.T) {
	auto := catalogServerFake()

	o, err := FromConsole(auto, "mcp-server", "", "oa", "")
	if err != nil {
		t.Fatal(err)
	}

	oauth, _ := o.Body["connection"].(map[string]any)["auth"].(map[string]any)
	if o.Body["entityId"] != "mcp-server.docs" || oauth["type"] != "OAUTH2" || oauth["scope"] != "mcp.read" ||
		oauth["clientId"] != "cli" || !strings.Contains(strings.Join(o.Warnings, "\n"), "grammar") {
		t.Fatalf("oauth export %v\n%v", o.Body, o.Warnings)
	}

	if _, ok := valueFrom(oauth["clientSecret"]); !ok {
		t.Fatalf("clientSecret %v", oauth["clientSecret"])
	}

	odd, _ := FromConsole(auto, "mcp-server", "", "odd", "")
	if a, _ := odd.Body["connection"].(map[string]any)["auth"].(map[string]any); odd.Key != "odd" || a["type"] != "NONE" ||
		!strings.Contains(strings.Join(odd.Warnings, "\n"), "mtls") {
		t.Fatalf("odd export %v %v", odd.Body, odd.Warnings)
	}

	n, _ := FromConsole(auto, "mcp-server", "", "none", "")
	if n.Key != "open-server" || strings.Contains(strings.Join(n.Warnings, "\n"), "never adopts") {
		t.Fatalf("automation-made server %v %v", n.Key, n.Warnings)
	}
}

const authzBase = "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/authz/"

func TestExportConsoleAuthzPolicy(t *testing.T) {
	_, auto := consoleFake(map[string]string{
		authzBase + "policies/p-1": `{"id":"p-1","entityId":"policy.support-read","name":"Support read","kind":"GLOBAL",
			"policyType":"MCP","status":"DEPLOYED","targets":[],"policyText":"permit(principal, action, resource);"}`,
		authzBase + "policies/p-2": `{"id":"p-2","entityId":"Odd Id","name":"Billing on behalf","kind":"RESOURCE",
			"policyType":"AGENT","status":"DRAFT","policyText":"permit(principal == User::\"6c530064-0b2c-4004-9300-640b2ca00499\", action, resource);"}`,
	})

	x, err := FromConsole(auto, "authz-policy", "", "p-1", "")
	if err != nil {
		t.Fatal(err)
	}

	d := loadExport(t, x)
	if d.Kind != "AuthzPolicy" || d.Hrid != "policy-support-read" || d.Body["entityId"] != "policy.support-read" ||
		d.Body["policyType"] != "MCP" || d.Body["kind"] != nil || d.Body["status"] != nil {
		t.Fatalf("doc %v", d.Body)
	}

	if w := strings.Join(x.Warnings, "\n"); strings.Contains(w, "DEPLOYED") || strings.Contains(w, "UUIDs") {
		t.Fatalf("warnings %s", w)
	}

	odd, err := FromConsole(auto, "authz-policy", "", "p-2", "")
	if err != nil {
		t.Fatal(err)
	}

	warn := strings.Join(odd.Warnings, "\n")
	if odd.Body["entityId"] != "policy.billing-on-behalf" || odd.Body["targets"] != nil {
		t.Fatalf("odd %v", odd.Body)
	}

	for _, w := range []string{"grammar", "DRAFT", "kind RESOURCE", "UUIDs"} {
		if !strings.Contains(warn, w) {
			t.Errorf("no warning %q:\n%s", w, warn)
		}
	}
}

func TestExportConsoleAuthzEntity(t *testing.T) {
	_, auto := consoleFake(map[string]string{
		authzBase + "entities/context7.query-docs": `{"id":"e-1","entityId":"context7.query-docs","kind":"RESOURCE",
			"entityType":"MCPTool","displayName":"query-docs","source":"local","active":true,"targets":[],
			"attributes":{"_displayName":"query-docs","server":"context7"},
			"parents":[{"entityId":"mcp.toolbelt","entityType":"MCPServer","extra":"x"}]}`,
		authzBase + "entities/ab": `{"entityId":"ab","kind":"PRINCIPAL","entityType":"Group","source":"gravitee_am"}`,
	})

	x, err := FromConsole(auto, "authz-entity", "", "context7.query-docs", "")
	if err != nil {
		t.Fatal(err)
	}

	d := loadExport(t, x)
	attrs, _ := d.Body["attributes"].(map[string]any)
	parents, _ := d.Body["parents"].([]any)
	parent, _ := parents[0].(map[string]any)

	if d.Kind != "AuthzEntity" || d.Hrid != "context7-query-docs" || attrs["server"] != "context7" || attrs["_displayName"] != nil ||
		d.Body["displayName"] != nil || d.Body["source"] != nil || parent["extra"] != nil || parent["entityId"] != "mcp.toolbelt" ||
		d.Body["active"] != true {
		t.Fatalf("doc %v", d.Body)
	}

	if w := strings.Join(x.Warnings, "\n"); !strings.Contains(w, "_displayName") || strings.Contains(w, "synced") {
		t.Fatalf("warnings %s", w)
	}

	g, _ := FromConsole(auto, "authz-entity", "", "ab", "")
	if g.Key != "entity-ab" || g.Body["attributes"] != nil || !strings.Contains(strings.Join(g.Warnings, "\n"), "synced from gravitee_am") {
		t.Fatalf("synced entity %v %v", g.Key, g.Warnings)
	}
}
