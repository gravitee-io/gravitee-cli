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

//go:build e2e_gamma

package aie2e

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Live e2e of the wp15 round-2 apim leaves. Reads run in every mode with
// GET only; writes run in write mode on dr-e2e-<runid8>- objects of this
// run (an API, a shared policy group, a user and its token) and are torn
// down. Environment-wide or single-environment cases (gateway tags,
// promotion to another environment, login with a password) are unit
// tested only (claims.yaml says why).

func confirmToken(t *testing.T, stdout string) string {
	t.Helper()

	var plan struct {
		Token string `json:"confirmToken"`
	}

	if err := json.Unmarshal([]byte(stdout), &plan); err != nil || plan.Token == "" {
		t.Fatal("the dry run printed no confirm token")
	}

	return plan.Token
}

func nonGETSince(mark int, contains string) []ProxyRecord {
	var out []ProxyRecord

	for _, r := range recordsSince(mark) {
		if r.Method != http.MethodGet && strings.Contains(r.Path, contains) && !strings.HasSuffix(r.Path, "/_search") &&
			!strings.HasSuffix(r.Path, "/_verify/paths") {
			out = append(out, r)
		}
	}

	return out
}

// D15.R3: gateway list, plugin schema, api audit, shared-policy-group list,
// user token list, log list --status, plan list <apiId> and the -o json
// error envelope agree with raw GETs, in gctl and gctl-ro, GET only.
func TestD15R3_Round2Reads(t *testing.T) {
	requireLive(t)

	mark := len(proxy.Records())
	apiID, _ := deployedAPI(t)
	org, _ := orgEnv()

	for _, bin := range []string{"gctl", "gctl-ro"} {
		instancesStatus, instances := rawGet(t, "/management/organizations/"+url.PathEscape(org)+"/environments/"+url.PathEscape(proxy.env)+
			"/instances?includeStopped=false&page=0&size=100")

		var raw struct {
			Content []any `json:"content"`
		}

		_ = json.Unmarshal(instances, &raw)

		gw := apimOK(t, "D15.R3", bin, "gateway", "list", "--api", apiID, "-o", "json")

		var rows []map[string]any
		if instancesStatus != http.StatusOK || json.Unmarshal([]byte(gw.Stdout), &rows) != nil || len(rows) != len(raw.Content) {
			t.Fatalf("%s gateway list: %d rows, raw %d", bin, len(rows), len(raw.Content))
		}

		for _, row := range rows {
			if _, ok := row["deploysApi"].(bool); !ok {
				t.Fatalf("%s gateway list: no deploysApi", bin)
			}
		}

		_, rawSchema := rawGet(t, "/management/v2/organizations/"+url.PathEscape(org)+"/plugins/policies/jwt/schema")
		sc := apimOK(t, "D15.R3", bin, "plugin", "schema", "jwt", "-o", "json")

		// gctl prints the schema as served; gctl-ro may mask values under
		// secret-looking keys, so it must keep the same properties.
		if (bin == "gctl" && !jsonSame(t, sc.Stdout, rawSchema)) || !sameProperties(sc.Stdout, rawSchema) {
			t.Fatalf("%s plugin schema jwt differs from the raw schema", bin)
		}

		if r := apimOK(t, "D15.R3", bin, "plugin", "schema", "key-less"); !strings.Contains(r.Stdout, "no configuration") {
			t.Fatalf("%s key-less schema: %q", bin, r.Stdout)
		}

		_, rawAudit := rawGet(t, v2Base+"/apis/"+url.PathEscape(apiID)+"/audits?page=1&perPage=1")
		au := apimOK(t, "D15.R3", bin, "api", "audit", apiID, "--per-page", "1", "-o", "json")

		if pageTotal(au.Stdout) != pageTotal(string(rawAudit)) || pageTotal(au.Stdout) < 1 {
			t.Fatalf("%s api audit total %d, raw %d", bin, pageTotal(au.Stdout), pageTotal(string(rawAudit)))
		}

		_, rawSPG := rawGet(t, v2Base+"/shared-policy-groups?page=1&perPage=100")
		spg := apimOK(t, "D15.R3", bin, "shared-policy-group", "list", "--per-page", "100", "-o", "json")

		if pageTotal(spg.Stdout) != pageTotal(string(rawSPG)) {
			t.Fatalf("%s spg list total %d, raw %d", bin, pageTotal(spg.Stdout), pageTotal(string(rawSPG)))
		}

		_, me := rawGet(t, "/management/organizations/"+url.PathEscape(org)+"/user")

		var user struct {
			ID string `json:"id"`
		}

		_ = json.Unmarshal(me, &user)

		tok := apimOK(t, "D15.R3", bin, "user", "token", "list", user.ID, "-o", "json")
		if strings.Contains(tok.Stdout, `"token"`) {
			t.Fatalf("%s token list printed a token value", bin)
		}

		_, rawLogs := rawGet(t, v2Base+"/apis/"+url.PathEscape(apiID)+"/logs?page=1&perPage=1&statuses=200")
		lg := apimOK(t, "D15.R3", bin, "log", "list", "--api", apiID, "--status", "200", "--per-page", "1", "-o", "json")

		if pageTotal(lg.Stdout) != pageTotal(string(rawLogs)) {
			t.Fatalf("%s log --status total %d, raw %d", bin, pageTotal(lg.Stdout), pageTotal(string(rawLogs)))
		}

		apimOK(t, "D15.R3", bin, "plan", "list", apiID, "-o", "json")

		miss := apimCLI(t, "D15.R3", bin, "api", "get", runPrefix()+"absent-api", "-o", "json")
		if miss.Code != 5 || !strings.HasPrefix(errorCode(miss.Stderr), "NOT_FOUND") {
			t.Fatalf("%s api get absent -o json: exit %d (%s)", bin, miss.Code, errorCode(miss.Stderr))
		}
	}

	onlyGETsSince(t, mark)
}

func pageTotal(doc string) int {
	var page struct {
		Pagination struct {
			TotalCount int `json:"totalCount"`
		} `json:"pagination"`
	}

	_ = json.Unmarshal([]byte(doc), &page)

	return page.Pagination.TotalCount
}

func sameProperties(a string, b []byte) bool {
	var x, y struct {
		Properties map[string]any `json:"properties"`
	}

	if json.Unmarshal([]byte(a), &x) != nil || json.Unmarshal(b, &y) != nil || len(x.Properties) != len(y.Properties) {
		return false
	}

	for k := range y.Properties {
		if _, ok := x.Properties[k]; !ok {
			return false
		}
	}

	return true
}

func jsonSame(t *testing.T, a string, b []byte) bool {
	t.Helper()

	var x, y any
	if json.Unmarshal([]byte(a), &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}

	xa, _ := json.Marshal(x)
	ya, _ := json.Marshal(y)

	return string(xa) == string(ya)
}

// D15.W2 (G0-write): api create from flags (dry run, create, read-back,
// idempotent re-run), get --name, plan create from flags, plan list
// <apiId>, import/update dry runs, an unknown plugin as exit 7, audit, the
// deploy tag check (no warning on an untagged gateway) and the same-env
// promote refusal. Teardown deletes the API.
func TestD15W2_APICreateFlagsAndDryRuns(t *testing.T) {
	requireWrite(t)

	name := runPrefix() + "flags"
	path := "/" + name + "/"
	args := []string{"api", "create", "--http-proxy", "--name", name, "--context-path", path, "--target", "https://api.example.com"}

	mark := len(proxy.Records())

	dry := apimOK(t, "D15.W2", "gctl", append(args, "--dry-run", "-o", "json")...)
	if !strings.Contains(dry.Stdout, `"contextPathFree": true`) || len(nonGETSince(mark, "/apis")) != 0 {
		t.Fatalf("dry run: free=%v, writes %d", strings.Contains(dry.Stdout, `"contextPathFree": true`), len(nonGETSince(mark, "/apis")))
	}

	created := apimOK(t, "D15.W2", "gctl", append(args, "-o", "json")...)

	var api struct {
		ID string `json:"id"`
	}

	if err := json.Unmarshal([]byte(created.Stdout), &api); err != nil || api.ID == "" {
		t.Fatal("create: no id")
	}

	apiPath := v2Base + "/apis/" + url.PathEscape(api.ID)

	t.Cleanup(func() {
		code, _ := rawDoJSON(t, http.MethodDelete, apiPath+"?closePlans=true", nil)
		t.Logf("cleanup delete API: %d", code)
	})

	_, back := rawGet(t, apiPath)
	if !strings.Contains(string(back), `"`+path+`"`) || !strings.Contains(string(back), "https://api.example.com") || apiField(t, api.ID, "name") != name {
		t.Fatal("read-back: the API does not hold the flag values")
	}

	mark = len(proxy.Records())
	if r := apimCLI(t, "D15.W2", "gctl", append(args, "-o", "json")...); r.Code != 6 || len(nonGETSince(mark, "/apis")) != 0 {
		t.Fatalf("re-run: exit %d, writes %d", r.Code, len(nonGETSince(mark, "/apis")))
	}

	if r := apimOK(t, "D15.W2", "gctl", "api", "get", "--name", name, "-o", "json"); !strings.Contains(r.Stdout, api.ID) {
		t.Fatal("get --name did not find the API")
	}

	roSearchStoresNothing(t, api.ID, name)

	planName := runPrefix() + "flags-plan"
	planArgs := []string{"plan", "create", "--api", api.ID, "--name", planName, "--type", "KEY_LESS", "-o", "json"}

	mark = len(proxy.Records())
	if r := apimOK(t, "D15.W2", "gctl", append(planArgs, "--dry-run")...); !strings.Contains(r.Stdout, `"nameFree": true`) ||
		len(nonGETSince(mark, "/plans")) != 0 {
		t.Fatal("plan create --dry-run: wrong plan or a write")
	}

	apimOK(t, "D15.W2", "gctl", planArgs...)

	// CV-WP15R2-1: the same flag-form create again is exit 6 with no write.
	mark = len(proxy.Records())
	if r := apimCLI(t, "D15.W2", "gctl", planArgs...); r.Code != 6 || len(nonGETSince(mark, "/plans")) != 0 {
		t.Fatalf("plan create re-run: exit %d, writes %d", r.Code, len(nonGETSince(mark, "/plans")))
	}

	if r := apimOK(t, "D15.W2", "gctl", "plan", "list", api.ID, "-o", "json"); !strings.Contains(r.Stdout, planName) {
		t.Fatal("plan list <apiId> does not show the plan")
	}

	dryRunsOnTheAPI(t, api.ID)

	if r := apimOK(t, "D15.W2", "gctl", "api", "audit", api.ID, "--all", "-o", "json"); !strings.Contains(r.Stdout, "API_CREATED") {
		t.Fatal("audit lacks API_CREATED")
	}

	plans := apimOK(t, "D15.W2", "gctl", "plan", "list", api.ID, "-o", "json")
	planID := firstDataID(plans.Stdout)
	apimOK(t, "D15.W2", "gctl", "plan", "publish", planID, "--api", api.ID)

	dep := apimOK(t, "D15.W2", "gctl", "api", "deploy", api.ID, "--wait", "--timeout", "45s", "-o", "json")
	if strings.Contains(dep.Stderr, "no running gateway deploys this API") {
		t.Fatal("deploy warned on an untagged API and gateway")
	}

	mark = len(proxy.Records())
	if r := apimCLI(t, "D15.W2", "gctl", "api", "promote", api.ID, "--to-env", proxy.env, "-o", "json"); r.Code != 2 || len(recordsSince(mark)) != 0 {
		t.Fatalf("promote to the same environment: exit %d, %d request(s) after resolve", r.Code, len(recordsSince(mark)))
	}
}

// dryRunsOnTheAPI: update --dry-run of the export envelope plans a PUT
// _import/definition with free paths, import --dry-run of the same export
// is exit 6 (its path is taken), neither writes, and a definition naming
// an unknown plugin is exit 7 (INVALID) with nothing created.
func dryRunsOnTheAPI(t *testing.T, apiID string) {
	t.Helper()

	api := struct{ ID string }{ID: apiID}

	exportFile := filepath.Join(t.TempDir(), "export.json")
	if err := os.WriteFile(exportFile, []byte(apimOK(t, "D15.W2", "gctl", "api", "export", api.ID, "-o", "json").Stdout), 0o600); err != nil {
		t.Fatal(err)
	}

	mark := len(proxy.Records())

	// SEC-WP15R2-03: the envelope form is dangerous: no write without a
	// token; the dry run is a dangerous plan with the export diff in notes.
	if r := apimCLI(t, "D15.W2", "gctl", "api", "update", api.ID, "-f", exportFile, "-o", "json"); r.Code != 2 || len(nonGETSince(mark, "/apis")) != 0 {
		t.Fatalf("update of the export without a token: exit %d", r.Code)
	}

	up := apimOK(t, "D15.W2", "gctl", "api", "update", api.ID, "-f", exportFile, "--dry-run", "-o", "json")
	if !strings.Contains(up.Stdout, "input: export-envelope") || !strings.Contains(up.Stdout, "context paths free: true") ||
		!strings.Contains(up.Stdout, `"tier": "dangerous"`) || !strings.Contains(up.Stdout, "changed API fields: none") {
		t.Fatal("update --dry-run of the export: wrong plan")
	}

	if r := apimCLI(t, "D15.W2", "gctl", "api", "import", "-f", exportFile, "--dry-run", "-o", "json"); r.Code != 6 {
		t.Fatalf("import --dry-run of a taken path: exit %d", r.Code)
	}

	if w := nonGETSince(mark, "/apis"); len(w) != 0 {
		t.Fatalf("dry runs sent %d write(s)", len(w))
	}

	badName := runPrefix() + "badplugin"
	bad := filepath.Join(t.TempDir(), "bad.json")
	badBody := strings.ReplaceAll(skeletonFor(badName), `"http-proxy"`, `"`+runPrefix()+`no-such-endpoint"`)

	if err := os.WriteFile(bad, []byte(badBody), 0o600); err != nil {
		t.Fatal(err)
	}

	if r := apimCLI(t, "D15.W2", "gctl", "api", "create", "-f", bad, "-o", "json"); r.Code != 7 || !strings.HasPrefix(errorCode(r.Stderr), "INVALID") {
		t.Fatalf("unknown plugin: exit %d (%s)", r.Code, errorCode(r.Stderr))
	}
}

// roSearchStoresNothing (CV-WP15R2-3, SEC-S2 evidence): gctl-ro 'apim api
// get --name' sends GETs and the POST apis/_search only, and the search
// stores nothing: the environment's API count, the run API's updatedAt and
// its audit count are the same before and after.
func roSearchStoresNothing(t *testing.T, apiID, name string) {
	t.Helper()

	snapshot := func() (int, string, int) {
		_, all := rawGet(t, v2Base+"/apis?page=1&perPage=1")
		_, audits := rawGet(t, v2Base+"/apis/"+url.PathEscape(apiID)+"/audits?page=1&perPage=1")

		return pageTotal(string(all)), apiField(t, apiID, "updatedAt"), pageTotal(string(audits))
	}

	apis0, upd0, aud0 := snapshot()
	mark := len(proxy.Records())

	if r := apimOK(t, "D15.W2", "gctl-ro", "api", "get", "--name", name, "-o", "json"); !strings.Contains(r.Stdout, apiID) {
		t.Fatal("gctl-ro get --name did not find the API")
	}

	searches := 0

	for _, rec := range recordsSince(mark) {
		switch {
		case rec.Method == http.MethodGet:
		case rec.Method == http.MethodPost && strings.HasSuffix(rec.Path, "/apis/_search"):
			searches++
		default:
			t.Fatalf("gctl-ro get --name sent %s %s", rec.Method, rec.Path)
		}
	}

	apis1, upd1, aud1 := snapshot()
	if searches == 0 || apis0 != apis1 || upd0 != upd1 || aud0 != aud1 {
		t.Fatalf("search stored something: searches %d, apis %d->%d, updatedAt changed %v, audits %d->%d",
			searches, apis0, apis1, upd0 != upd1, aud0, aud1)
	}
}

func skeletonFor(name string) string {
	return `{"name":"` + name + `","apiVersion":"1.0","definitionVersion":"V4","type":"PROXY",` +
		`"listeners":[{"type":"HTTP","paths":[{"path":"/` + name + `/"}],"entrypoints":[{"type":"http-proxy"}]}],` +
		`"endpointGroups":[{"name":"default-group","type":"http-proxy","endpoints":[{"name":"default","type":"http-proxy",` +
		`"configuration":{"target":"https://api.example.com"}}]}]}`
}

func firstDataID(page string) string {
	var p struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}

	if json.Unmarshal([]byte(page), &p) != nil || len(p.Data) == 0 {
		return ""
	}

	return p.Data[0].ID
}

// D15.W3 (G0-write): shared-policy-group create -> read-back -> re-run
// (exit 6, no write) -> update -> idempotent update -> deploy -> idempotent
// deploy -> undeploy and delete behind a confirm token -> gone.
func TestD15W3_SharedPolicyGroupLifecycle(t *testing.T) {
	requireWrite(t)

	name := runPrefix() + "spg"
	steps := `[{"name":"headers","policy":"transform-headers","enabled":true,"configuration":{"addHeaders":[{"name":"x-dr-e2e","value":"1"}]}}]`
	create := []string{"shared-policy-group", "create", "--name", name, "--api-type", "PROXY", "--phase", "REQUEST", "--steps", steps, "-o", "json"}

	r := apimOK(t, "D15.W3", "gctl", create...)

	var res struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}

	if err := json.Unmarshal([]byte(r.Stdout), &res); err != nil || res.ID == "" || res.Status != "created" {
		t.Fatal("create: no id")
	}

	gp := v2Base + "/shared-policy-groups/" + url.PathEscape(res.ID)

	t.Cleanup(func() {
		if s, _ := rawGet(t, gp); s == http.StatusOK {
			code, _ := rawDoJSON(t, http.MethodDelete, gp, nil)
			t.Logf("cleanup delete shared policy group: %d", code)
		}
	})

	if s, body := rawGet(t, gp); s != http.StatusOK || !strings.Contains(string(body), "x-dr-e2e") {
		t.Fatalf("read-back: %d", s)
	}

	mark := len(proxy.Records())
	if again := apimCLI(t, "D15.W3", "gctl", create...); again.Code != 6 || len(nonGETSince(mark, "shared-policy-groups")) != 0 {
		t.Fatalf("re-run create: exit %d", again.Code)
	}

	apimOK(t, "D15.W3", "gctl", "shared-policy-group", "update", res.ID, "--description", "dr-e2e v2", "-o", "json")

	mark = len(proxy.Records())
	if u := apimOK(t, "D15.W3", "gctl", "shared-policy-group", "update", res.ID, "--description", "dr-e2e v2", "-o", "json"); !strings.Contains(u.Stdout, `"unchanged"`) ||
		len(nonGETSince(mark, "shared-policy-groups")) != 0 {
		t.Fatal("idempotent update sent a write")
	}

	if d := apimOK(t, "D15.W3", "gctl", "shared-policy-group", "deploy", res.ID, "-o", "json"); !strings.Contains(d.Stdout, `"DEPLOYED"`) {
		t.Fatal("deploy: not DEPLOYED")
	}

	mark = len(proxy.Records())
	if d := apimOK(t, "D15.W3", "gctl", "shared-policy-group", "deploy", res.ID, "-o", "json"); !strings.Contains(d.Stdout, `"unchanged"`) ||
		len(nonGETSince(mark, "shared-policy-groups")) != 0 {
		t.Fatal("idempotent deploy sent a write")
	}

	spgDropAndRedeploy(t, res.ID, gp)

	for _, verb := range []string{"undeploy", "delete"} {
		mark = len(proxy.Records())
		if refused := apimCLI(t, "D15.W3", "gctl", "shared-policy-group", verb, res.ID, "-o", "json"); refused.Code != 2 ||
			len(nonGETSince(mark, "shared-policy-groups")) != 0 {
			t.Fatalf("%s without a token: exit %d", verb, refused.Code)
		}

		token := confirmToken(t, apimOK(t, "D15.W3", "gctl", "shared-policy-group", verb, res.ID, "--dry-run", "-o", "json").Stdout)
		apimOK(t, "D15.W3", "gctl", "shared-policy-group", verb, res.ID, "--confirm", token, "-o", "json")

		if n := len(nonGETSince(mark, "shared-policy-groups")); n != 1 {
			t.Fatalf("%s sent %d write(s), want 1", verb, n)
		}
	}

	if s, _ := rawGet(t, gp); s != http.StatusNotFound {
		t.Fatalf("after delete: %d", s)
	}
}

// spgDropAndRedeploy (SEC-WP15R2-02): on the DEPLOYED group, removing its
// step is dangerous (no write without a token, a dangerous plan naming the
// step), the confirmed update leaves it PENDING, and deploying the PENDING
// group is dangerous too (plan lists the steps) and leaves it DEPLOYED.
func spgDropAndRedeploy(t *testing.T, id, gp string) {
	t.Helper()

	state := func() string {
		_, body := rawGet(t, gp)

		var g struct {
			LifecycleState string `json:"lifecycleState"`
		}

		_ = json.Unmarshal(body, &g)

		return g.LifecycleState
	}

	steps := []struct {
		args  []string
		note  string
		after string
	}{
		{[]string{"update", id, "--steps", "[]"}, `step 1 \"headers\" (transform-headers) is removed`, "PENDING"},
		{[]string{"deploy", id}, "the group is PENDING", "DEPLOYED"},
	}

	for _, st := range steps {
		args := append([]string{"shared-policy-group"}, st.args...)

		mark := len(proxy.Records())
		if refused := apimCLI(t, "D15.W3", "gctl", append(args, "-o", "json")...); refused.Code != 2 || len(nonGETSince(mark, "shared-policy-groups")) != 0 {
			t.Fatalf("%s without a token: exit %d", st.args[0], refused.Code)
		}

		dry := apimOK(t, "D15.W3", "gctl", append(args, "--dry-run", "-o", "json")...)
		if !strings.Contains(dry.Stdout, `"tier": "dangerous"`) || !strings.Contains(dry.Stdout, st.note) {
			t.Fatalf("%s dry run: not a dangerous plan naming the change", st.args[0])
		}

		apimOK(t, "D15.W3", "gctl", append(args, "--confirm", confirmToken(t, dry.Stdout), "-o", "json")...)

		if n := len(nonGETSince(mark, "shared-policy-groups")); n != 1 {
			t.Fatalf("%s sent %d write(s), want 1", st.args[0], n)
		}

		if got := state(); got != st.after {
			t.Fatalf("after %s: lifecycleState %s, want %s", st.args[0], got, st.after)
		}
	}
}

// D15.W4 (G0-write): user token create writes the one-time value to a 0600
// file and never prints it; read-back by name; a re-run is exit 6 with no
// write; delete needs a confirm token; the user (archived) and its tokens
// go at cleanup.
func TestD15W4_UserTokenLifecycle(t *testing.T) {
	requireWrite(t)

	uid := userFixture(t, "tok")
	name := runPrefix() + "tok"
	file := filepath.Join(t.TempDir(), "pat")
	args := []string{"user", "token", "create", uid, "--name", name, "--token-file", file, "-o", "json"}

	// SEC-WP15R2-10: a token for another user than the context's own is
	// dangerous (impersonation): no write without a confirm token.
	mark0 := len(proxy.Records())
	if refused := apimCLI(t, "D15.W4", "gctl", args...); refused.Code != 2 || len(nonGETSince(mark0, "/tokens")) != 0 {
		t.Fatalf("create for another user without a token: exit %d", refused.Code)
	}

	dry := apimOK(t, "D15.W4", "gctl", "user", "token", "create", uid, "--name", name, "--dry-run", "-o", "json")
	if !strings.Contains(dry.Stdout, `"tier": "dangerous"`) {
		t.Fatal("create for another user: not a dangerous plan")
	}

	confirmed := append(append([]string{}, args[:len(args)-2]...), "--confirm", confirmToken(t, dry.Stdout), "-o", "json")
	r := apimOK(t, "D15.W4", "gctl", confirmed...)

	var res struct {
		ID string `json:"id"`
	}

	if err := json.Unmarshal([]byte(r.Stdout), &res); err != nil || res.ID == "" {
		t.Fatal("create: no id")
	}

	value, err := os.ReadFile(file)
	fi, _ := os.Stat(file)

	if err != nil || len(strings.TrimSpace(string(value))) < 16 || fi.Mode().Perm() != 0o600 {
		t.Fatal("token file missing, short or not 0600")
	}

	if strings.Contains(r.Stdout+r.Stderr, strings.TrimSpace(string(value))) {
		t.Fatal("the token value was printed")
	}

	if l := apimOK(t, "D15.W4", "gctl", "user", "token", "list", uid, "-o", "json"); !strings.Contains(l.Stdout, name) {
		t.Fatal("token list does not show the token")
	}

	mark := len(proxy.Records())
	if again := apimCLI(t, "D15.W4", "gctl", append(args[:len(args)-2], "--force", "-o", "json")...); again.Code != 6 || len(nonGETSince(mark, "/tokens")) != 0 {
		t.Fatalf("re-run: exit %d", again.Code)
	}

	if refused := apimCLI(t, "D15.W4", "gctl", "user", "token", "delete", uid, res.ID, "-o", "json"); refused.Code != 2 || len(nonGETSince(mark, "/tokens")) != 0 {
		t.Fatalf("delete without a token: exit %d", refused.Code)
	}

	token := confirmToken(t, apimOK(t, "D15.W4", "gctl", "user", "token", "delete", uid, res.ID, "--dry-run", "-o", "json").Stdout)
	apimOK(t, "D15.W4", "gctl", "user", "token", "delete", uid, res.ID, "--confirm", token, "-o", "json")

	if l := apimOK(t, "D15.W4", "gctl", "user", "token", "list", uid, "-o", "json"); strings.Contains(l.Stdout, name) {
		t.Fatal("the token is listed after delete")
	}
}
