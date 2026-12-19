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
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/redact"
)

// fakeLists serves the module lists of a bulk export; a missing one fails.
type fakeLists map[string]string

func (l fakeLists) page(name string) (gamma.Page, error) {
	body, ok := l[name]
	if !ok {
		return gamma.Page{}, errors.New("list unavailable")
	}

	var items []json.RawMessage
	if err := json.Unmarshal([]byte(body), &items); err != nil {
		return gamma.Page{}, err
	}

	return gamma.Page{Items: items, TotalCount: len(items), Truncated: name == "entities"}, nil
}

func (l fakeLists) ListAuthProfiles(gamma.ListOpts) (gamma.Page, error) {
	return l.page("auth-profiles")
}
func (l fakeLists) ListProviders(gamma.ListOpts) (gamma.Page, error) { return l.page("providers") }
func (l fakeLists) ListAuthzEntities(gamma.ListOpts, gamma.AuthzEntityFilter) (gamma.Page, error) {
	return l.page("entities")
}
func (l fakeLists) ListAuthzPolicies(gamma.ListOpts, string) (gamma.Page, error) {
	return l.page("policies")
}
func (l fakeLists) ListMCPServers(gamma.ListOpts) (gamma.Page, error) { return l.page("servers") }
func (l fakeLists) ListGuardrails(gamma.ListOpts) (gamma.Page, error) { return l.page("guardrails") }
func (l fakeLists) ListWorkflowTools(gamma.ListOpts) (gamma.Page, error) {
	return l.page("workflow-tools")
}

const (
	app2ID  = "11111111-2222-4333-8444-555555555555"
	agentID = "99999999-8888-4777-8666-555555555555"
	v2APIs  = "/management/v2/organizations/DEFAULT/environments/DEFAULT/apis"
	aimBase = "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim/"
)

func bulkRoutes() map[string]string {
	sub := func(id, app, status string) string {
		return `{"id":"` + id + `","api":{"id":"` + apiUUID + `"},"plan":{"id":"p-1"},"application":{"id":"` + app +
			`"},"status":"` + status + `"}`
	}

	return map[string]string{
		"/management/organizations/DEFAULT/environments/DEFAULT/applications/_paged": `{"data":[
			{"id":"` + appID + `","name":"Mobile App"},{"id":"` + app2ID + `","name":"Mobile App"},{"id":"` + agentID + `","name":"Bot"}],
			"page":{"current":1,"total_pages":1}}`,
		v1App + appID:   `{"id":"` + appID + `","name":"Mobile App","description":"d"}`,
		v1App + app2ID:  `{"id":"` + app2ID + `","name":"Mobile App","description":"d"}`,
		v1App + agentID: `{"id":"` + agentID + `","name":"Bot","type":"AGENT"}`,
		v2APIs: `{"data":[{"id":"` + apiUUID + `","name":"Orders API","definitionVersion":"V4"},
			{"id":"v2-api","name":"Legacy","definitionVersion":"V2"}],"pagination":{"pageCount":1}}`,
		autoAPI: `{"id":"` + apiUUID + `","name":"Orders API","type":"PROXY","plans":[{"id":"p-1","name":"Keys"}],
			"endpointGroups":[{"endpoints":[{"configuration":{"authentication":{"apiKey":"` + strings.Repeat("k", 24) + `"}}}]}]}`,
		v2APIs + "/" + apiUUID + "/subscriptions": `{"data":[` + sub("s-1", appID, "ACCEPTED") + `,` +
			sub("s-2", app2ID, "PENDING") + `,` + sub("s-3", agentID, "ACCEPTED") + `,` +
			sub("s-4", appID, "CLOSED") + `],"pagination":{"pageCount":1}}`,
		aimBase + "providers/pr-1": `{"id":"pr-1","name":"OpenAI","slug":"openai","connection":{"type":"openai"},"models":[]}`,
		aimBase + "auth-profiles": `{"data":[{"id":"ap-1","name":"Key","strategy":"API_KEY"},{"id":"ap-2","name":"Key","strategy":"API_KEY"},
			{"id":"ap-3","name":"Vault","strategy":"BEARER"}],"pagination":{"totalCount":3}}`,
	}
}

func TestExportAll(t *testing.T) {
	rec, auto := consoleFake(bulkRoutes())
	lists := fakeLists{
		"auth-profiles": `[{"id":"ap-1","name":"Key"},{"id":"ap-2","name":"Key"},{"id":"ap-3","name":"Vault"}]`,
		"providers":     `[{"id":"pr-1","name":"OpenAI"},{"id":"pr-gone","name":"Gone"}]`,
		"entities": `[{"entityId":"grp.eng","kind":"PRINCIPAL","entityType":"Group","source":"local"},
			{"entityId":"gh.list","kind":"RESOURCE","entityType":"MCPTool","source":"gravitee-catalog"}]`,
		"policies": `[{"id":"p-1","entityId":"policy.a","name":"A","policyType":"MCP","policyText":"permit(principal, action, resource);"},
			{"id":"p-2","entityId":"policy.a","name":"A again","policyType":"MCP","policyText":"permit(principal, action, resource);"}]`,
		"servers":        `[{"id":"srv-1","slug":"docs","entityId":"mcp-server.docs","extensions":{"authType":"none","endpoint":"https://docs.example.com/mcp"}}]`,
		"workflow-tools": `[]`,
	}

	b := ExportAll(auto, lists)

	files := map[string]*BundleItem{}
	for _, it := range b.Items {
		files[it.File] = it
	}

	for _, want := range []string{
		"03-auth-profile/vault.yaml", "04-provider/openai.yaml", "05-application/mobile-app.yaml", "05-application/mobile-app-11111111.yaml",
		"30-authz-entity/grp-eng.yaml", "40-authz-policy/policy-a.yaml", "40-authz-policy/policy-a-p-2.yaml",
		"50-catalog-mcp-server/docs.yaml", "70-api-v4-definition/orders-api.yaml",
		"80-subscription/orders-api--mobile-app-keys.yaml", "80-subscription/orders-api--mobile-app-11111111-keys.yaml",
	} {
		if files[want] == nil {
			t.Errorf("no %s in %v", want, keysOf(files))
		}
	}

	if len(b.Items) != 11 {
		t.Errorf("%d items: %v", len(b.Items), keysOf(files))
	}

	// the second application's subscription names its deduplicated hrid
	if s := files["80-subscription/orders-api--mobile-app-11111111-keys.yaml"]; s != nil && s.X.Body["applicationHrid"] != "mobile-app-11111111" {
		t.Errorf("subscription %v", s.X.Body)
	}

	skipped := map[string]bool{}
	for _, s := range b.Skipped {
		skipped[s.Kind+" "+s.ID+" "+s.Reason] = true
	}

	for _, want := range []string{
		"AuthProfile ap-1", "AuthProfile ap-2", "Provider pr-gone", "Application " + agentID + " application \"Bot\" is an agent application",
		"AuthzEntity gh.list synced from gravitee-catalog", "AuthzEntity  the list stopped",
		"Guardrail  the list could not be read", "ApiV4Definition v2-api a V2 API", "Subscription s-3 its application",
		"Subscription s-4 the subscription is CLOSED", "EdgeConfiguration ", "McpProxy  MCP proxies are exported",
		"Group  not walked", "Credential  no declarative kind",
	} {
		if !hasPrefixIn(skipped, want) {
			t.Errorf("not skipped: %q in\n%s", want, strings.Join(keysOf(skipped), "\n"))
		}
	}

	ph := b.Placeholders()
	if len(ph) != 2 || ph[0].Env != "SECRET_API_V4_DEFINITION_ORDERS_API_ENDPOINTGROUPS_0_ENDPOINTS_0_CONFIGURATION_AUTHENTICATION_APIKEY" ||
		ph[0].File != "70-api-v4-definition/orders-api.yaml" {
		t.Fatalf("placeholders %+v", ph)
	}

	checkCredentialsPlaceholder(t, ph[1])

	if ph[0].JSON {
		t.Fatalf("a plain-string placeholder is marked JSON: %+v", ph[0])
	}

	readme := string(b.README())
	for _, want := range []string{"11 objects, 2 SECRET_ placeholders", "| " + ph[0].Env + " | string | ApiV4Definition |",
		"| " + ph[1].Env + " | JSON object | AuthProfile |", "| Application | Mobile App | " + appID,
		"## Skipped", "the subscription is CLOSED", "### 80-subscription/orders-api--mobile-app-keys.yaml",
		"API keys are never exported"} {
		if !strings.Contains(readme, want) {
			t.Errorf("README has no %q", want)
		}
	}

	if len(rec.MutatingCalls()) != 0 {
		t.Fatal("a bulk export wrote")
	}

	var all bytes.Buffer

	for _, it := range b.Items {
		data, err := yaml.Marshal(it.X.Manifest("gko"))
		if err != nil {
			t.Fatal(err)
		}

		all.WriteString("---\n")
		all.Write(data)
	}

	if _, err := Load([]string{"-"}, &all); err != nil {
		t.Fatalf("the bundle does not load: %v", err)
	}
}

// checkCredentialsPlaceholder: an auth profile's credentials are never
// returned, so the export reads them from one placeholder, listed with the
// others.
func checkCredentialsPlaceholder(t *testing.T, p Placeholder) {
	t.Helper()

	if p.Env != "SECRET_AUTH_PROFILE_VAULT_CREDENTIALS" || p.Path != "/credentials" || p.File != "03-auth-profile/vault.yaml" || !p.JSON {
		t.Fatalf("credentials placeholder %+v", p)
	}
}

func keysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}

	return out
}

func hasPrefixIn(set map[string]bool, prefix string) bool {
	for k := range set {
		if strings.HasPrefix(k, prefix) {
			return true
		}
	}

	return false
}

func TestExportAllHelpers(t *testing.T) {
	if kindFolder("ApiV4Definition") != "70-api-v4-definition" || kindFolder("AuthProfile") != "03-auth-profile" ||
		kindFolder("Nope") != "00-nope" {
		t.Fatal(kindFolder("ApiV4Definition"), kindFolder("AuthProfile"))
	}

	if shortID("") != "x" || shortID("ABCDEFGHIJ") != "abcdefgh" {
		t.Fatal(shortID(""), shortID("ABCDEFGHIJ"))
	}

	if mdCell("a|b\nc`d") != "a\\|b\u23cec'd" || mdCell("") != "-" {
		t.Fatal(mdCell("a|b\nc`d"))
	}

	// a management list that fails or never ends
	_, auto := consoleFake(map[string]string{v2APIs: `{"data":[{"id":"x"}],"pagination":{"pageCount":1000}}`})
	w := &walker{auto: auto}

	if _, err := w.mgmtList(auto.REST().V2().Lit("apis"), "perPage", v2PageCount); err == nil {
		t.Fatal("an endless list ended")
	}

	if _, err := w.mgmtList(auto.REST().V2().Lit("nothing"), "perPage", v2PageCount); err == nil {
		t.Fatal("a missing list read")
	}

	_, bad := consoleFake(map[string]string{v2APIs: `not json`})
	if _, err := (&walker{auto: bad}).mgmtList(bad.REST().V2().Lit("apis"), "perPage", v2PageCount); err == nil {
		t.Fatal("a broken list read")
	}
}

// with nothing to read, every kind is skipped with the reason and nothing is
// exported.
func TestExportAllReadsNothing(t *testing.T) {
	_, auto := consoleFake(nil)

	b := ExportAll(auto, fakeLists{})
	if len(b.Items) != 0 || len(b.Placeholders()) != 0 {
		t.Fatalf("items %v", b.Items)
	}

	reasons := map[string]string{}
	for _, s := range b.Skipped {
		reasons[s.Kind] += s.Reason + ";"
	}

	for _, k := range []string{"AuthProfile", "Provider", "Application", "AuthzEntity", "AuthzPolicy", "CatalogMcpServer",
		"Guardrail", "ApiV4Definition", "WorkflowTool", "EdgeConfiguration"} {
		if !strings.Contains(reasons[k], "could not be read") && !strings.Contains(reasons[k], "not found") {
			t.Errorf("%s: %q", k, reasons[k])
		}
	}

	if !strings.Contains(string(b.README()), "0 objects") {
		t.Fatal("README")
	}
}

// Three objects whose hrids differ only in '.', '_' or case read one
// placeholder name once sanitised; the bulk export renames the later ones
// so the bundle loads (apply refuses a variable that feeds two objects).
func TestExportAllRenamesClashingPlaceholders(t *testing.T) {
	w := &walker{out: &Bundle{}, keys: map[string]bool{}, files: map[string]bool{}, envs: map[string]bool{}}

	var docs bytes.Buffer

	for i, hrid := range []string{"grok-proxy", "grok_proxy", "grok.proxy"} {
		body := map[string]any{"hrid": hrid, "name": hrid, "endpointGroups": []any{map[string]any{
			"auth": map[string]any{"bearer": redact.Mask}, "token": redact.Mask}}}
		x := &Export{Kind: "ApiV4Definition", APIVersion: automationAPIVersion, Key: hrid, Body: body}
		x.Warnings = maskedWarnings(x.Kind, x.Key, body)

		if w.add("id-"+itoa(i), hrid, x, nil) == nil {
			t.Fatalf("%s not added", hrid)
		}

		data, err := yaml.Marshal(x.Manifest("gko"))
		if err != nil {
			t.Fatal(err)
		}

		docs.WriteString("---\n")
		docs.Write(data)
	}

	if _, err := Load([]string{"-"}, &docs); err != nil {
		t.Fatalf("the bundle does not load: %v", err)
	}

	envs := map[string]bool{}
	for _, p := range w.out.Placeholders() {
		envs[p.Env] = true
	}

	if len(envs) != 6 || !envs["SECRET_API_V4_DEFINITION_GROK_PROXY_ENDPOINTGROUPS_0_AUTH_BEARER"] {
		t.Fatalf("placeholders = %v", envs)
	}

	last := w.out.Items[2].X
	if w := strings.Join(last.Warnings, "\n"); !strings.Contains(w, "same name once sanitised") ||
		strings.Contains(w, "valueFrom.env SECRET_API_V4_DEFINITION_GROK_PROXY_ENDPOINTGROUPS_0_AUTH_BEARER;") {
		t.Fatalf("warnings:\n%s", w)
	}

	if long := placeholderSuffix(strings.Repeat("A", 130), "k"); len(long) != maxEnvName {
		t.Fatalf("long name %d characters", len(long))
	}
}
