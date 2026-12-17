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
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Live tests of completion r1 session 6 (spikes WP5-R6): catalog source
// templates / settings against the raw reads, source test and
// azure-deployments (nothing stored; no third-party call), discover-agents /
// discovered-agents / import-agents on a run-owned google-agent source whose
// jobs fail before any outbound call, and the T7 escalation of source update.

// K5b.12 (G0-write): the google-agent plugin refuses any service account
// token_uri but Google's before it calls anything (WP5-R5), so the
// connection test, the discovery and the import jobs end deterministically
// and the in-test token endpoint counts zero hits.
func TestK5b12_AgentProviderJobsAndTests(t *testing.T) { //nolint:cyclop,funlen // one live scenario, checked step by step (05 §6)
	requireWrite(t)

	p := runPrefix()
	cat := gammaBase + "/modules/aim/catalog/"

	var hits atomic.Int32

	tok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer tok.Close()

	tokenURI := strings.Replace(tok.URL, "127.0.0.1", wp5StackHost(), 1) + "/token"
	runSources := func() int { return totalCount(t, cat+"sources?perPage=1&q="+url.QueryEscape(p)) }

	k5b12Reads(t, cat)

	// source test: a configuration (JSON string) the plugin cannot use →
	// 200 success false with the reason, exit 0; nothing stored.
	var doc map[string]any
	if err := json.Unmarshal([]byte(k5b11SourceDoc(t, p+"gs12", p+"proj", tokenURI)), &doc); err != nil {
		t.Fatal(err)
	}

	def, _ := doc["definition"].(map[string]any)
	cfg, _ := def["configuration"].(string)
	testDoc, _ := json.Marshal(map[string]any{"providerId": "google-agent", "configuration": cfg})
	testFile := wp5File(t, "test.json", string(testDoc))
	stored := runSources()

	tested := wp5Confirmed(t, "K5b.12", 0, "catalog", "source", "test", "-f", testFile)
	if tested["success"] != false || !strings.Contains(str(tested, "message"), "token_uri") || runSources() != stored {
		t.Fatalf("source test: success %v, reason named %t, run sources %d → %d", tested["success"], strings.Contains(str(tested, "message"), "token_uri"), stored, runSources())
	}

	for code, body := range map[string]string{
		"source.input.invalid":                 `{"configuration":"{}"}`,
		"agent-provider.not-found":             `{"providerId":"` + p + `none","configuration":"{}"}`,
		"agent-provider.configuration.invalid": `{"providerId":"google-agent","configuration":"{}"}`,
	} {
		f := wp5File(t, "t.json", body)
		k5b12Refused(t, code, 7, 1, "catalog", "source", "test", "-f", f, "--confirm", wp5Token(t, "catalog", "source", "test", "-f", f))
	}

	// azure-deployments: every request the server refuses before it signs
	// in (no azureToken, no existing credential: nothing reaches Azure).
	coords := "subscriptionId: 00000000-0000-4000-8000-000000000000\nresourceGroup: " + p + "rg\naccountName: " + p + "acct\n"
	for code, body := range map[string]string{
		"source.input.invalid":              "subscriptionId: x\n",
		"llm-provider.azure-token-required": coords,
		"llm-provider.credential.not-found": coords + "discoveryCredentialId: " + p + "cred\n",
	} {
		f := wp5File(t, "az.yaml", body)
		k5b12Refused(t, code, 7, 1, "catalog", "source", "azure-deployments", "-f", f, "--confirm", wp5Token(t, "catalog", "source", "azure-deployments", "-f", f))
	}

	if runSources() != stored {
		t.Fatal("source test / azure-deployments stored a source")
	}

	// A run-owned google-agent source: discovery and import jobs.
	src := wp5Run(t, "K5b.12", "catalog", "source", "create", "-f", wp5File(t, "gp.json", k5b11SourceDoc(t, p+"gs12", p+"proj", tokenURI)))
	id := str(src, "id")

	if str(src, "status") != "created" || id == "" || str(src, "name") != p+"gs12" {
		t.Fatalf("source create: status %q, own name %t; refusing to own it", str(src, "status"), str(src, "name") == p+"gs12")
	}

	t.Cleanup(func() {
		if wp5Code(t, "K5b.12", "catalog", "source", "get", id) == 0 {
			_ = wp5Code(t, "K5b.12", "catalog", "source", "delete", id, "--confirm", wp5Token(t, "catalog", "source", "delete", id))
		}
	})

	discovery := str(wp5Confirmed(t, "K5b.12", 0, "catalog", "source", "discover-agents", id), "jobId")
	if job := k5b12Job(t, id, discovery); str(job, "type") != "AIM_AGENT_DISCOVERY" || str(job, "status") != "ERROR" ||
		!strings.Contains(str(job, "errorMessage"), "token_uri") {
		t.Fatalf("discovery job: type %q, status %q", str(job, "type"), str(job, "status"))
	}

	found := wp5Run(t, "K5b.12", "catalog", "source", "discovered-agents", id, "--job", discovery, "--q", p)
	raw := rawJSON(t, cat+"sources/"+url.PathEscape(id)+"/discovered-agents?jobId="+url.QueryEscape(discovery))

	if pg, _ := found["pagination"].(map[string]any); pg["totalCount"] != float64(0) || k5b12Total(raw) != 0 {
		t.Fatalf("discovered-agents --job: %v, raw %d", pg["totalCount"], k5b12Total(raw))
	}

	agents := func() int { return totalCount(t, cat+"agents?perPage=1&sourceId="+url.QueryEscape(id)) }

	imported := str(wp5Confirmed(t, "K5b.12", 0, "catalog", "source", "import-agents", id, "--agent", p+"agent"), "jobId")
	if job := k5b12Job(t, id, imported); str(job, "type") != "AIM_AGENT_IMPORT" || str(job, "status") != "ERROR" || agents() != 0 {
		t.Fatalf("import job: type %q, status %q, %d agent(s) of the source", str(job, "type"), str(job, "status"), agents())
	}

	if hits.Load() != 0 {
		t.Fatalf("the control plane called the token endpoint %d time(s)", hits.Load())
	}

	k5b12UpdateEscalates(t, p, cat)

	if del := wp5Confirmed(t, "K5b.12", 0, "catalog", "source", "delete", id); str(del, "status") != "deleted" {
		t.Fatalf("source delete: %v", del["status"])
	}

	wp5Gone(t, cat+"sources/"+url.PathEscape(id))

	before := len(requestsOf(t))
	if code := wp5Code(t, "K5b.12", "catalog", "source", "discovered-agents", id); code != 5 || nonGET(t, before) != 0 {
		t.Fatalf("discovered-agents of the deleted source: exit %d", code)
	}
}

// k5b12Reads: templates and settings print the raw reads.
func k5b12Reads(t *testing.T, cat string) {
	t.Helper()

	status, body := rawGet(t, cat+"sources/templates")

	var raw []map[string]any
	if status != http.StatusOK || json.Unmarshal(body, &raw) != nil || len(raw) == 0 {
		t.Fatalf("raw templates: %d", status)
	}

	data, _ := wp5Run(t, "K5b.12", "catalog", "source", "templates")["data"].([]any)
	if first, _ := firstOf(data); len(data) != len(raw) || str(first, "id") != str(raw[0], "id") || str(first, "sourceKind") != str(raw[0], "sourceKind") {
		t.Fatalf("templates: %d, raw %d", len(data), len(raw))
	}

	if got, want := wp5Run(t, "K5b.12", "catalog", "source", "settings"), rawJSON(t, cat+"sources/_settings"); got["remoteEnabled"] != want["remoteEnabled"] {
		t.Fatalf("settings remoteEnabled %v, raw %v", got["remoteEnabled"], want["remoteEnabled"])
	}
}

// k5b12UpdateEscalates: on a run-owned custom LLM source, a patch that
// moves the base URL plans dangerous (07 T7): no token exit 2 and nothing
// sent, confirmed → updated and read back, a rerun sends nothing; a rename
// plans as a write.
func k5b12UpdateEscalates(t *testing.T, p, cat string) {
	t.Helper()

	src := wp5Run(t, "K5b.12", "catalog", "source", "create", "-f", wp5File(t, "custom.yaml", "sourceKind: llm.provider.custom\ndefinition:\n"+
		"  type: llm-provider\n  name: "+p+"c12\n  baseUrl: https://example.com/v1\n  format: OPEN_AI_COMPATIBLE\n  authMethod:\n    type: NONE\n"))
	id := str(src, "id")

	if str(src, "status") != "created" || id == "" || str(src, "name") != p+"c12" {
		t.Fatalf("custom source create: status %q; refusing to own it", str(src, "status"))
	}

	t.Cleanup(func() {
		if wp5Code(t, "K5b.12", "catalog", "source", "get", id) == 0 {
			_ = wp5Code(t, "K5b.12", "catalog", "source", "delete", id, "--confirm", wp5Token(t, "catalog", "source", "delete", id))
		}
	})

	move := wp5File(t, "move.yaml", "definition:\n  baseUrl: https://api.example.com/v1\n")
	args := []string{"catalog", "source", "update", id, "-f", move}

	if plan := wp5Run(t, "K5b.12", append(args, "--dry-run")...); plan["tier"] != "dangerous" {
		t.Fatalf("a base URL move plans as %v", plan["tier"])
	}

	before := len(requestsOf(t))
	if code := wp5Code(t, "K5b.12", args...); code != 2 || nonGET(t, before) != 0 {
		t.Fatalf("escalated update without a token: exit %d, %d non-GET", code, nonGET(t, before))
	}

	if up := wp5Confirmed(t, "K5b.12", 0, args...); str(up, "status") != "updated" ||
		nested(rawJSON(t, cat+"sources/"+url.PathEscape(id)), "definition", "baseUrl") != "https://api.example.com/v1" {
		t.Fatalf("escalated update: status %q, base URL not read back", str(up, "status"))
	}

	wp5Unchanged(t, "K5b.12", args...)

	rename := []string{"catalog", "source", "update", id, "-f", wp5File(t, "rename.yaml", "definition:\n  description: "+p+"d\n"), "--dry-run"}
	if plan := wp5Run(t, "K5b.12", rename...); plan["tier"] != "write" {
		t.Fatalf("a description change plans as %v", plan["tier"])
	}
}

// k5b12Refused runs a leaf the server refuses: exit code, the server's
// code on stderr, and exactly nonGET non-GET requests.
func k5b12Refused(t *testing.T, code string, exit, writes int, args ...string) {
	t.Helper()

	before := len(requestsOf(t))

	r := runCLI(t, "K5b.12", CLIOpts{}, "gctl", append(append([]string{"ai"}, args...), "-o", "json")...)
	assertNoSecretsOnStderr(t, r.Stderr)

	if r.Code != exit || !strings.Contains(r.Stderr, code) || nonGET(t, before) != writes {
		first, _, _ := strings.Cut(r.Stderr, "\n")
		t.Fatalf("%s %s: exit %d (want %d), %d non-GET (%s)", args[2], code, r.Code, exit, nonGET(t, before), first)
	}
}

// k5b12Job polls the environment's APIM async jobs of the source until the
// job has ended (at most a minute) and returns it.
func k5b12Job(t *testing.T, sourceID, jobID string) map[string]any {
	t.Helper()

	_, env := orgEnv()
	path := "/management/v2/environments/" + url.PathEscape(env) + "/async-jobs?perPage=50&sourceId=" + url.QueryEscape(sourceID)

	for deadline := time.Now().Add(time.Minute); ; time.Sleep(2 * time.Second) {
		data, _ := rawJSON(t, path)["data"].([]any)

		for _, d := range data {
			if job, _ := d.(map[string]any); str(job, "id") == jobID {
				if s := str(job, "status"); s != "PENDING" && s != "RUNNING" {
					return job
				}
			}
		}

		if time.Now().After(deadline) {
			t.Fatalf("job %s has not ended after a minute", jobID)
		}
	}
}

// k5b12Total reads pagination.totalCount of a decoded page.
func k5b12Total(m map[string]any) int {
	pg, _ := m["pagination"].(map[string]any)
	n, _ := pg["totalCount"].(float64)

	return int(n)
}
