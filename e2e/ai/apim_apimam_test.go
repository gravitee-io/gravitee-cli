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
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Live e2e of the apimam gctl apim leaves. The reads run in every mode and
// make GET requests only; the writes run in write mode on a dr-e2e-<runid8>-
// API that is never started, and are torn down. Environment-wide writes (tag
// create/delete) never run here: they are unit and fake tested only.

func apimCLI(t *testing.T, id, bin string, args ...string) Result {
	t.Helper()

	return runCLI(t, id, CLIOpts{}, bin, append([]string{"apim"}, args...)...)
}

func apimOK(t *testing.T, id, bin string, args ...string) Result {
	t.Helper()

	r := apimCLI(t, id, bin, args...)
	if r.Code != 0 {
		t.Fatalf("%s apim %s: exit %d (%s)", bin, strings.Join(args, " "), r.Code, errorCode(r.Stderr))
	}

	if json.Valid([]byte(r.Stdout)) {
		assertNoSecrets(t, r.Stdout, r.Stderr)
	} else if strings.Contains(r.Stdout+r.Stderr, liveToken) {
		t.Errorf("the live token appears in the CLI output (rule: live-token)")
	}

	return r
}

// recordsSince returns the proxy records after the first n. gctl apim (the
// house client) sends no GCTL_AGENT header, so its requests are not tagged
// with the test name; the live tests run one at a time, so the records
// after a mark are this test's.
func recordsSince(n int) []ProxyRecord {
	return proxy.Records()[n:]
}

func onlyGETsSince(t *testing.T, mark int) {
	t.Helper()

	recs := recordsSince(mark)
	if len(recs) == 0 {
		t.Fatal("the live test made no request (it would pass offline)")
	}

	for _, r := range recs {
		if r.Method != http.MethodGet {
			t.Fatalf("a read leaf sent %s %s", r.Method, r.Path)
		}
	}
}

// writesTo lists the non-GET requests to paths under apiID since mark.
func writesTo(apiID string, mark int) []ProxyRecord {
	var out []ProxyRecord

	for _, r := range recordsSince(mark) {
		if r.Method != http.MethodGet && strings.Contains(r.Path, "/apis/"+apiID) {
			out = append(out, r)
		}
	}

	return out
}

// deployedAPI finds an API of the environment with at least one deployment.
func deployedAPI(t *testing.T) (string, int) {
	t.Helper()

	status, body := rawGet(t, v2Base+"/apis?perPage=50")
	if status != http.StatusOK {
		t.Fatalf("list APIs: %d", status)
	}

	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}

	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatal("list APIs: not JSON")
	}

	for _, a := range list.Data {
		n := rawDeploymentCount(t, a.ID)
		if n > 0 {
			return a.ID, n
		}
	}

	t.Skip("no deployed API in this environment")

	return "", 0
}

func rawDeploymentCount(t *testing.T, apiID string) int {
	t.Helper()

	status, body := rawGet(t, v2Base+"/apis/"+url.PathEscape(apiID)+"/events?perPage=1&types=PUBLISH_API")
	if status != http.StatusOK {
		t.Fatalf("raw events: %d", status)
	}

	var page struct {
		Pagination struct {
			TotalCount int `json:"totalCount"`
		} `json:"pagination"`
	}

	_ = json.Unmarshal(body, &page)

	return page.Pagination.TotalCount
}

// D15.R1: events, deployments, instance list|get and tag list, in gctl and
// gctl-ro, agree with raw GETs, never print an event payload and send GETs
// only.
func TestD15R1_APIMReads(t *testing.T) {
	requireLive(t)

	mark := len(proxy.Records())
	apiID, n := deployedAPI(t)

	for _, bin := range []string{"gctl", "gctl-ro"} {
		r := apimOK(t, "D15.R1", bin, "api", "deployments", apiID, "--all", "-o", "json")

		var deps []map[string]any
		if err := json.Unmarshal([]byte(r.Stdout), &deps); err != nil || len(deps) != n {
			t.Fatalf("%s deployments: %d item(s), raw %d", bin, len(deps), n)
		}

		for _, d := range deps {
			if d["type"] != "PUBLISH_API" || d["payload"] != nil {
				t.Fatalf("%s deployments: type %v, payload present %v", bin, d["type"], d["payload"] != nil)
			}
		}

		if strings.Contains(r.Stdout, `"payload"`) {
			t.Fatalf("%s printed an event payload", bin)
		}

		table := apimOK(t, "D15.R1", bin, "api", "deployments", apiID)
		if !strings.Contains(table.Stdout, "NUMBER") || !strings.Contains(table.Stderr, "rollback "+apiID+" --to") {
			t.Fatalf("%s deployments table: missing header or rollback hint", bin)
		}

		ev := apimOK(t, "D15.R1", bin, "api", "events", apiID, "--type", "PUBLISH_API", "--per-page", "1", "-o", "json")

		var evPage struct {
			Data       []map[string]any `json:"data"`
			Pagination struct {
				TotalCount int `json:"totalCount"`
			} `json:"pagination"`
		}

		if err := json.Unmarshal([]byte(ev.Stdout), &evPage); err != nil || len(evPage.Data) != 1 || evPage.Pagination.TotalCount != n {
			t.Fatalf("%s events page: %d item(s), total %d, raw %d", bin, len(evPage.Data), evPage.Pagination.TotalCount, n)
		}

		instancesAgree(t, bin)
		tagsAgree(t, bin)
	}

	onlyGETsSince(t, mark)
}

func instancesAgree(t *testing.T, bin string) {
	t.Helper()

	status, body := rawGet(t, "/management/organizations/"+url.PathEscape(proxy.org)+"/environments/"+
		url.PathEscape(proxy.env)+"/instances?includeStopped=true&page=0&size=100")
	if status != http.StatusOK {
		t.Fatalf("raw instances: %d", status)
	}

	var raw struct {
		Content []struct {
			ID    string `json:"id"`
			Event string `json:"event"`
		} `json:"content"`
	}

	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal("raw instances: not JSON")
	}

	r := apimOK(t, "D15.R1", bin, "instance", "list", "--include-stopped", "--all", "-o", "json")

	var got []map[string]any
	if err := json.Unmarshal([]byte(r.Stdout), &got); err != nil || len(got) != len(raw.Content) {
		t.Fatalf("%s instance list: %d, raw %d", bin, len(got), len(raw.Content))
	}

	if len(raw.Content) == 0 {
		return
	}

	for _, ref := range []string{raw.Content[0].Event, raw.Content[0].ID} {
		g := apimOK(t, "D15.R1", bin, "instance", "get", ref, "-o", "json")

		var inst map[string]any
		if err := json.Unmarshal([]byte(g.Stdout), &inst); err != nil || inst["id"] != raw.Content[0].ID || inst["systemProperties"] != nil {
			t.Fatalf("%s instance get %s: wrong instance, or system properties printed", bin, ref)
		}
	}

	if r := apimCLI(t, "D15.R1", bin, "instance", "get", runPrefix()+"absent"); r.Code != 5 {
		t.Fatalf("%s instance get of an absent id: exit %d, want 5", bin, r.Code)
	}
}

func tagsAgree(t *testing.T, bin string) {
	t.Helper()

	status, body := rawGet(t, "/management/organizations/"+url.PathEscape(proxy.org)+"/configuration/tags")
	if status != http.StatusOK {
		t.Fatalf("raw tags: %d", status)
	}

	var raw []any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal("raw tags: not JSON")
	}

	r := apimOK(t, "D15.R1", bin, "tag", "list", "-o", "json")

	var got []any
	if err := json.Unmarshal([]byte(r.Stdout), &got); err != nil || len(got) != len(raw) {
		t.Fatalf("%s tag list: %d, raw %d", bin, len(got), len(raw))
	}
}

// D15.R2: gctl-ro has no apimam write leaf.
func TestD15R2_ROHasNoApimAmWrites(t *testing.T) {
	requireLive(t)

	mark := len(proxy.Records())

	for _, args := range [][]string{
		{"api", "rollback", "x", "--to", "y"}, {"api", "set-tags", "x", "--clear"},
		{"tag", "create", "x"}, {"tag", "delete", "x"}, {"api", "deploy", "x", "--wait"},
	} {
		if r := apimCLI(t, "D15.R2", "gctl-ro", args...); r.Code == 0 {
			t.Fatalf("gctl-ro apim %s exited 0", strings.Join(args[:2], " "))
		}
	}

	if n := len(recordsSince(mark)); n != 0 {
		t.Fatalf("%d request(s) from refused gctl-ro leaves", n)
	}
}

var tokenRE = regexp.MustCompile(`gct1\.[0-9]+\.[0-9a-f]{16}`)

// D15.W1 (G0-write): on a run-owned PROXY API that is never started, deploy
// --wait twice, list the deployments, roll back to the first one with a
// planned and confirmed rollback (4.14 records the internal-flow republish
// as deployment #3 and the API reads NEED_REDEPLOY), and deploy again (#4); set-tags refuses an
// unknown tag and leaves an equal list alone; the v2 PUT honours If-Match.
func TestD15W1_DeploymentsRollbackDeployWait(t *testing.T) {
	requireWrite(t)

	apiID := apimamProxyAPI(t)

	first := deployWait(t, apiID, "dr-e2e first", 1)

	setDescription(t, apiID, "second definition")

	second := deployWait(t, apiID, "dr-e2e second", 2)

	r := apimOK(t, "D15.W1", "gctl", "api", "deployments", apiID, "-o", "json")

	var page struct {
		Data []struct {
			ID         string            `json:"id"`
			Properties map[string]string `json:"properties"`
		} `json:"data"`
	}

	if err := json.Unmarshal([]byte(r.Stdout), &page); err != nil || len(page.Data) != 2 ||
		page.Data[0].ID != second || page.Data[1].ID != first || page.Data[1].Properties["DEPLOYMENT_LABEL"] != "dr-e2e first" {
		t.Fatal("deployments do not list the two deployments newest first with their labels")
	}

	rollbackToFirst(t, apiID, first)

	deployWait(t, apiID, "dr-e2e after rollback", 4)

	setTagsRefusals(t, apiID)

	ifMatchIsHonoured(t, apiID)

	for _, rec := range recordsSince(0) {
		if rec.Blocked {
			t.Fatalf("the fence blocked %s %s", rec.Method, rec.Path)
		}
	}
}

// rollbackToFirst: no token is exit 2 with no write, --dry-run gives a
// token with no write, --confirm sends exactly one POST _rollback, and the
// definition is the first one again.
func rollbackToFirst(t *testing.T, apiID, first string) {
	t.Helper()

	mark := len(proxy.Records())

	refused := apimCLI(t, "D15.W1", "gctl", "api", "rollback", apiID, "--to", first, "-o", "json")
	if refused.Code != 2 || len(writesTo(apiID, mark)) != 0 {
		t.Fatalf("rollback without a token: exit %d, %d write(s)", refused.Code, len(writesTo(apiID, mark)))
	}

	dry := apimOK(t, "D15.W1", "gctl", "api", "rollback", apiID, "--to", first, "--dry-run", "-o", "json")

	token := tokenRE.FindString(dry.Stdout)
	if token == "" || len(writesTo(apiID, mark)) != 0 {
		t.Fatal("dry run: no token, or a write was sent")
	}

	done := apimOK(t, "D15.W1", "gctl", "api", "rollback", apiID, "--to", first, "--confirm", token, "-o", "json")

	var res map[string]any
	if err := json.Unmarshal([]byte(done.Stdout), &res); err != nil || res["status"] != "rolled-back" || res["deploymentNumber"] != "1" {
		t.Fatalf("rollback result: %v", res["status"])
	}

	if m := writesTo(apiID, mark); len(m) != 1 || !strings.HasSuffix(m[0].Path, "/_rollback") {
		t.Fatalf("confirmed rollback sent %d write(s)", len(m))
	}

	if d := apiField(t, apiID, "description"); d != "first definition" {
		t.Fatalf("description after rollback = %q, want the first definition", d)
	}

	// 4.14: the rollback republishes the internal flow at once as a
	// deployment of its own, and the API needs a deploy for the rest.
	if num, label := latestDeploymentRaw(t, apiID); num != "3" || !strings.Contains(label, "rollback") {
		t.Fatalf("after the rollback: latest deployment #%s %q", num, label)
	}

	if s := apiField(t, apiID, "deploymentState"); s != "NEED_REDEPLOY" {
		t.Fatalf("deploymentState after the rollback = %s, want NEED_REDEPLOY", s)
	}
}

func latestDeploymentRaw(t *testing.T, apiID string) (number, label string) {
	t.Helper()

	status, body := rawGet(t, v2Base+"/apis/"+url.PathEscape(apiID)+"/events?perPage=1&types=PUBLISH_API")
	if status != http.StatusOK {
		t.Fatalf("raw events: %d", status)
	}

	var page struct {
		Data []struct {
			Properties map[string]string `json:"properties"`
		} `json:"data"`
	}

	if err := json.Unmarshal(body, &page); err != nil || len(page.Data) == 0 {
		t.Fatal("raw events: no deployment")
	}

	return page.Data[0].Properties["DEPLOYMENT_NUMBER"], page.Data[0].Properties["DEPLOYMENT_LABEL"]
}

func setTagsRefusals(t *testing.T, apiID string) {
	t.Helper()

	mark := len(proxy.Records())

	if r := apimCLI(t, "D15.W1", "gctl", "api", "set-tags", apiID, "--tag", runPrefix()+"no-such-tag"); r.Code != 5 {
		t.Fatalf("set-tags with an unknown tag: exit %d, want 5", r.Code)
	}

	r := apimOK(t, "D15.W1", "gctl", "api", "set-tags", apiID, "--clear", "-o", "json")
	if !strings.Contains(r.Stdout, `"unchanged"`) || len(writesTo(apiID, mark)) != 0 {
		t.Fatal("set-tags --clear on an API without tags must be unchanged and send nothing")
	}
}

// ifMatchIsHonoured proves what set-tags relies on: the v2
// GET of an API sends an ETag, a PUT with a stale If-Match is refused with
// 412 and changes nothing, and a PUT with the current one is accepted.
func ifMatchIsHonoured(t *testing.T, apiID string) {
	t.Helper()

	apiPath := v2Base + "/apis/" + url.PathEscape(apiID)

	status, body, etag := rawIfMatch(t, http.MethodGet, apiPath, nil, "")
	if status != http.StatusOK || etag == "" {
		t.Fatalf("read API: %d, ETag present %v", status, etag != "")
	}

	var api map[string]any
	if err := json.Unmarshal(body, &api); err != nil {
		t.Fatal("read API: not JSON")
	}

	api["description"] = "stale write"

	payload, _ := json.Marshal(api)

	if status, _, _ = rawIfMatch(t, http.MethodPut, apiPath, payload, `"1"`); status != http.StatusPreconditionFailed {
		t.Fatalf("PUT with a stale If-Match: %d, want 412", status)
	}

	if d := apiField(t, apiID, "description"); d == "stale write" {
		t.Fatal("the PUT refused with 412 changed the API")
	}

	api["description"] = "current write"
	payload, _ = json.Marshal(api)

	if status, _, _ = rawIfMatch(t, http.MethodPut, apiPath, payload, etag); status != http.StatusOK {
		t.Fatalf("PUT with the current If-Match: %d, want 200", status)
	}
}

// rawIfMatch is rawRequest (harness_test.go) with an If-Match header, and it
// returns the response ETag. Through the safety proxy like every live call;
// the body is never logged.
func rawIfMatch(t *testing.T, method, path string, body []byte, ifMatch string) (int, []byte, string) {
	t.Helper()

	if proxy == nil {
		t.Fatal(errNoProxy)
	}

	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}

	req, err := http.NewRequestWithContext(t.Context(), method, proxy.URL()+path, reader)
	if err != nil {
		t.Fatal("invalid request")
	}

	req.Header.Set("Authorization", "Bearer "+liveToken)
	req.Header.Set("User-Agent", "gctl-e2e-raw (agent="+rawTag(t)+")")

	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	if ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	}

	resp, err := rawClient.Do(req)
	if err != nil {
		t.Fatalf("raw %s %s: transport error %T", method, path, err)
	}
	defer resp.Body.Close()

	out, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))

	return resp.StatusCode, out, resp.Header.Get("ETag")
}

func deployWait(t *testing.T, apiID, label string, wantNumber int) string {
	t.Helper()

	r := apimOK(t, "D15.W1", "gctl", "api", "deploy", apiID, "--label", label, "--wait", "--timeout", "45s", "-o", "json")

	var d struct {
		Status          string `json:"status"`
		EventID         string `json:"eventId"`
		DeploymentNum   int    `json:"deploymentNumber"`
		DeploymentLabel string `json:"deploymentLabel"`
		DeploymentState string `json:"deploymentState"`
	}

	if err := json.Unmarshal([]byte(r.Stdout), &d); err != nil || d.Status != "deployed" || d.DeploymentNum != wantNumber ||
		d.DeploymentLabel != label || d.DeploymentState != "DEPLOYED" || d.EventID == "" {
		t.Fatalf("deploy --wait: %+v, want deployment #%d", d, wantNumber)
	}

	return d.EventID
}

// apimamProxyAPI creates a PROXY API of this run with a published keyless plan
// (deploy needs one); it is never started and is deleted at cleanup.
func apimamProxyAPI(t *testing.T) string {
	t.Helper()

	name := runPrefix() + "apimam"
	status, out := rawDoJSON(t, http.MethodPost, v2Base+"/apis", map[string]any{
		"name": name, "apiVersion": "1.0", "definitionVersion": "V4", "type": "PROXY",
		"description": "first definition",
		"listeners": []any{map[string]any{
			"type": "HTTP", "paths": []any{map[string]any{"path": "/" + name + "/"}},
			"entrypoints": []any{map[string]any{"type": "http-proxy"}},
		}},
		"endpointGroups": []any{map[string]any{
			"name": "default-group", "type": "http-proxy",
			"endpoints": []any{map[string]any{
				"name": "default", "type": "http-proxy", "configuration": map[string]any{"target": "https://api.example.com"},
			}},
		}},
	})
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("create API: %d %s", status, technicalCode(out))
	}

	var created struct {
		ID string `json:"id"`
	}

	if err := json.Unmarshal(out, &created); err != nil || created.ID == "" {
		t.Fatal("create API: no id")
	}

	apiPath := v2Base + "/apis/" + url.PathEscape(created.ID)

	t.Cleanup(func() {
		code, _ := rawDoJSON(t, http.MethodDelete, apiPath+"?closePlans=true", nil)
		t.Logf("cleanup delete API: %d", code)
	})

	status, out = rawDoJSON(t, http.MethodPost, apiPath+"/plans", map[string]any{
		"name": runPrefix() + "apimam-plan", "definitionVersion": "V4", "mode": "STANDARD",
		"security": map[string]any{"type": "KEY_LESS"}, "validation": "AUTO",
	})
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("create plan: %d %s", status, technicalCode(out))
	}

	var plan struct {
		ID string `json:"id"`
	}

	if err := json.Unmarshal(out, &plan); err != nil || plan.ID == "" {
		t.Fatal("create plan: no id")
	}

	if status, out = rawDoJSON(t, http.MethodPost, apiPath+"/plans/"+url.PathEscape(plan.ID)+"/_publish", nil); status != http.StatusOK {
		t.Fatalf("publish plan: %d %s", status, technicalCode(out))
	}

	return created.ID
}

// setDescription changes the definition between two deployments with the
// read-modify-PUT that set-tags uses (the v2 GET body is accepted by PUT).
func setDescription(t *testing.T, apiID, description string) {
	t.Helper()

	apiPath := v2Base + "/apis/" + url.PathEscape(apiID)

	status, body := rawGet(t, apiPath)
	if status != http.StatusOK {
		t.Fatalf("read API: %d", status)
	}

	var api map[string]any
	if err := json.Unmarshal(body, &api); err != nil {
		t.Fatal("read API: not JSON")
	}

	api["description"] = description

	if status, out := rawDoJSON(t, http.MethodPut, apiPath, api); status != http.StatusOK {
		t.Fatalf("update API: %d %s", status, technicalCode(out))
	}
}

func apiField(t *testing.T, apiID, field string) string {
	t.Helper()

	status, body := rawGet(t, v2Base+"/apis/"+url.PathEscape(apiID))
	if status != http.StatusOK {
		t.Fatalf("read API: %d", status)
	}

	var api map[string]any
	_ = json.Unmarshal(body, &api)

	s, _ := api[field].(string)

	return s
}

// D15.H1 (G0-nonpersist): the PROXY manifest in 'gctl apim api create
// --help' passes the server dry run of 'gctl ai apply' (nothing persists).
func TestD15H1_HelpManifestPassesTheDryRun(t *testing.T) {
	requireLive(t)

	if proxy.mode == modeReadonly {
		t.Skip("pending G0-nonpersist: run with E2E_MODE=nonpersist or write")
	}

	help := runCLI(t, "D15.H1", CLIOpts{NoCreds: true}, "gctl", "apim", "api", "create", "--help")
	if help.Code != 0 {
		t.Fatalf("help exit %d", help.Code)
	}

	_, rest, found := strings.Cut(help.Stdout, "(weather.yaml):\n\n")
	if !found {
		t.Fatal("no manifest in the help")
	}

	manifestText, _, _ := strings.Cut(rest, "\n\n")

	var b strings.Builder
	for _, line := range strings.Split(manifestText, "\n") {
		b.WriteString(strings.TrimPrefix(line, "  ") + "\n")
	}

	name := runPrefix() + "help"
	manifest := strings.NewReplacer("weather-plan", name+"-plan", "weather", name).Replace(b.String())

	path := filepath.Join(t.TempDir(), "proxy.yaml")
	if err := os.WriteFile(path, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}

	r := runCLI(t, "D15.H1", CLIOpts{}, "gctl", "ai", "apply", "-f", path, "--dry-run", "-o", "json")
	if r.Code != 0 {
		t.Fatalf("ai apply --dry-run of the help manifest: exit %d (%s)", r.Code, errorCode(r.Stderr))
	}

	var res struct {
		Summary struct {
			Create int `json:"create"`
			Severe int `json:"severe"`
		} `json:"summary"`
	}

	if err := json.Unmarshal([]byte(r.Stdout), &res); err != nil || res.Summary.Create != 1 || res.Summary.Severe != 0 {
		t.Fatalf("summary %+v", res.Summary)
	}

	for _, w := range mutating(t) {
		if w.Method != http.MethodPut || !strings.Contains(w.Query, "dryRun=true") {
			t.Fatalf("a non-dry-run write was sent: %s %s", w.Method, w.Path)
		}
	}

	if s, _ := rawGet(t, autoBase+"/apis/"+name); s != http.StatusNotFound {
		t.Fatalf("the help API exists after a dry run: %d", s)
	}
}
