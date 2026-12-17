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
	"testing"
)

// P11.3 (G0-write): a run-owned guardrail from creation to deletion. A new
// guardrail reaches only the APIs that reference it; live deploy is allowed
// only when that reach is empty or this run's.
func TestP113_GuardrailLifecycle(t *testing.T) {
	requireWrite(t)

	name := runPrefix() + "3"
	policies := writeTemp(t, "policies.json", []any{map[string]any{
		"name": "dr-e2e marker", "policy": "guardrail-llm-rule", "enabled": true,
		"configuration": map[string]any{"action": "BLOCK", "pattern": "dr-e2e-never-matches-[0-9]{12}"},
	}})
	args := []string{"guardrail", "create", "--name", name, "--phase", "REQUEST", "--api-type", "llm-proxy", "--policy-file", policies}

	created := aiOK(t, "P11.3", args...)
	id := platformStr(created, "id")

	if platformStr(created, "status") != "created" || id == "" {
		t.Fatalf("create: %s", platformStr(created, "status"))
	}

	t.Cleanup(func() {
		if st, _ := rawGet(t, gammaBase+"/guardrails/"+url.PathEscape(id)); st == http.StatusOK {
			code, _ := rawDoJSON(t, http.MethodPost, gammaBase+"/guardrails/"+url.PathEscape(id)+"/_undeploy", nil)
			del, _ := rawDoJSON(t, http.MethodDelete, gammaBase+"/guardrails/"+url.PathEscape(id), nil)
			t.Logf("cleanup guardrail: undeploy %d delete %d", code, del)
		}
	})

	if again := noMutation(t, "P11.3", args...); platformStr(again, "status") != "exists" {
		t.Fatalf("re-run: %s", platformStr(again, "status"))
	}

	aiOK(t, "P11.3", "guardrail", "get", id)

	desc := writeTemp(t, "desc.json", map[string]any{"description": "gctl ai e2e v2"})
	if u := aiOK(t, "P11.3", "guardrail", "update", id, "-f", desc); platformStr(u, "status") != "updated" {
		t.Fatalf("update: %s", platformStr(u, "status"))
	}

	noMutation(t, "P11.3", "guardrail", "update", id, "-f", desc)

	// Reach check before any live deploy: every API it reaches must be this
	// run's (a new guardrail reaches none).
	var apis struct {
		Data []struct {
			Name string `json:"name"`
		} `json:"data"`
	}

	platformRawJSON(t, gammaBase+"/guardrails/"+url.PathEscape(id)+"/apis", &apis)

	for _, a := range apis.Data {
		if !sweepMatches(a.Name, runID) {
			t.Skip("SKIP guardrail-reach: the guardrail reaches an API this run did not create")
		}
	}

	if d := aiOK(t, "P11.3", "guardrail", "deploy", id); platformStr(d, "state") != "DEPLOYED" {
		t.Fatalf("deploy: %s", platformStr(d, "state"))
	}

	noMutation(t, "P11.3", "guardrail", "deploy", id)

	firstDeployment := deployments(t, id)[0]

	// A description is not deployed content: a new pattern is.
	v3 := writeTemp(t, "v3.json", map[string]any{"policies": []any{map[string]any{
		"name": "dr-e2e marker", "policy": "guardrail-llm-rule", "enabled": true,
		"configuration": map[string]any{"action": "BLOCK", "pattern": "dr-e2e-never-matches-[0-9]{13}"},
	}}})
	// The guardrail is DEPLOYED: changing an enabled policy's configuration
	// is dangerous for update, and deploy compares the draft with the
	// deployed revision, so it is dangerous too.
	platformConfirmed(t, "P11.3", "guardrail", "update", id, "-f", v3)

	if plan := refused(t, "P11.3", "guardrail", "deploy", id); asString(plan["tier"]) != "dangerous" {
		t.Fatalf("deploy of a changed policy: tier %s", asString(plan["tier"]))
	}

	platformConfirmed(t, "P11.3", "guardrail", "deploy", id)

	if n := len(deployments(t, id)); n < 2 {
		t.Fatalf("deployments after two deploys: %d", n)
	}

	platformConfirmed(t, "P11.3", "guardrail", "rollback", id, firstDeployment)

	if u := platformConfirmed(t, "P11.3", "guardrail", "undeploy", id); platformStr(u, "state") != "UNDEPLOYED" {
		t.Fatalf("undeploy: %s", platformStr(u, "state"))
	}

	platformConfirmed(t, "P11.3", "guardrail", "delete", id)

	if status, _ := rawGet(t, gammaBase+"/guardrails/"+url.PathEscape(id)); status != http.StatusNotFound {
		t.Fatalf("GET after delete: %d, want 404", status)
	}
}

// deployments lists the deployment ids through the CLI, oldest last.
func deployments(t *testing.T, id string) []string {
	t.Helper()

	r := ai(t, "P11.3", "guardrail", "deployments", id, "--all")
	if r.Code != 0 {
		t.Fatalf("deployments: exit %d", r.Code)
	}

	var env struct {
		Data []struct {
			ID         string `json:"id"`
			DeployedAt string `json:"deployedAt"`
		} `json:"data"`
	}

	if err := json.Unmarshal([]byte(r.Stdout), &env); err != nil || len(env.Data) == 0 {
		t.Fatal("deployments: no data")
	}

	ids := make([]string, len(env.Data))
	for i, d := range env.Data {
		ids[i] = d.ID
		// A deployment lives under this run's guardrail: register its id so
		// the fence lets the run roll back to it.
		proxy.Register(d.ID)
	}

	// The oldest deployment has the smallest deployedAt.
	oldest := 0
	for i, d := range env.Data {
		if d.DeployedAt < env.Data[oldest].DeployedAt {
			oldest = i
		}
	}

	ids[0], ids[oldest] = ids[oldest], ids[0]

	return ids
}
