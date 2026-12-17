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
	"strings"
	"testing"
)

// P11.12: `plan publish` and the
// proxy's deployment. 4.14.3 leaves a DEPLOYED proxy NEED_REDEPLOY after a
// plan publish. Without --deploy the result carries NEED_REDEPLOY and
// stderr names the deploy leaf; --deploy on a DEPLOYED proxy deploys it
// (raw state DEPLOYED, raw newest deployment labelled by gctl); --deploy
// on a proxy with an earlier pending change sends only the publish.
// Re-runs send nothing.
func TestP1112_PlanPublishRedeploy(t *testing.T) {
	requireWrite(t)

	id := mcpFixture(t, "p1112")
	plans := gammaBase + "/modules/aim/mcp-proxies/" + url.PathEscape(id) + "/plans"
	hint := "gctl ai mcp-proxy deploy " + id

	p1112Deploy(t, id)
	p1112NoDeploy(t, id, plans, hint)
	p1112PendingKept(t, id)
	p1112Deploy(t, id)
	p1112Deploys(t, id, plans)
	p1112CrossLink(t, id)
}

// p1112NoDeploy: without --deploy.
func p1112NoDeploy(t *testing.T, id, plans, hint string) {
	t.Helper()

	// 1. No --deploy on a DEPLOYED proxy: published, NEED_REDEPLOY, warned.
	a := p1112Plan(t, id, "a")
	r := ai(t, p1112, "plan", "publish", "--api", id, a)
	doc := okDoc(t, r, []string{"plan", "publish"})

	if platformStr(doc, "state") != "PUBLISHED" || platformStr(doc, "deploymentState") != "NEED_REDEPLOY" ||
		!strings.Contains(r.Stderr, hint) {
		t.Fatalf("publish: state %s deploymentState %s", platformStr(doc, "state"), platformStr(doc, "deploymentState"))
	}

	if s := platformStr(p119RawPlan(t, plans, a), "status"); s != "PUBLISHED" || p1112State(t, id) != "NEED_REDEPLOY" {
		t.Fatalf("raw after publish: plan %s proxy %s", s, p1112State(t, id))
	}

	// Re-runs (also with --deploy: the pending change is not proven to be
	// this publish alone) send nothing and still warn.
	for _, extra := range [][]string{nil, {"--deploy"}} {
		before := len(mutating(t))
		r = ai(t, p1112, append([]string{"plan", "publish", "--api", id, a}, extra...)...)
		doc = okDoc(t, r, []string{"plan", "publish"})

		if n := len(mutating(t)) - before; n != 0 || platformStr(doc, "status") != "unchanged" ||
			platformStr(doc, "deploymentState") != "NEED_REDEPLOY" || !strings.Contains(r.Stderr, hint) {
			t.Fatalf("re-run %v: %d writes, status %s", extra, n, platformStr(doc, "status"))
		}
	}
}

// p1112PendingKept: --deploy with an earlier pending change.
func p1112PendingKept(t *testing.T, id string) {
	t.Helper()

	// 2. --deploy on a proxy with an earlier pending change: only the
	// publish is sent; the proxy stays NEED_REDEPLOY.
	b := p1112Plan(t, id, "b")
	before := len(mutating(t))
	r := ai(t, p1112, "plan", "publish", "--api", id, b, "--deploy")
	doc := okDoc(t, r, []string{"plan", "publish"})

	if w := mutating(t)[before:]; len(w) != 1 || !strings.HasSuffix(w[0].Path, "/"+b+"/_publish") ||
		platformStr(doc, "deploymentState") != "NEED_REDEPLOY" || p1112State(t, id) != "NEED_REDEPLOY" {
		t.Fatalf("--deploy with a pending change: %d writes, deploymentState %s", len(w), platformStr(doc, "deploymentState"))
	}
}

// p1112Deploys: --deploy on a DEPLOYED proxy.
func p1112Deploys(t *testing.T, id, plans string) {
	t.Helper()

	// 3. --deploy on a DEPLOYED proxy: publish then deploy; raw DEPLOYED and
	// the newest deployment carries gctl's label; the re-run sends nothing.
	c := p1112Plan(t, id, "c")
	before := len(mutating(t))
	r := ai(t, p1112, "plan", "publish", "--api", id, c, "--deploy")
	doc := okDoc(t, r, []string{"plan", "publish"})

	w := mutating(t)[before:]
	if len(w) != 2 || !strings.HasSuffix(w[0].Path, "/"+c+"/_publish") || !strings.HasSuffix(w[1].Path, "/apis/"+id+"/deployments") {
		t.Fatalf("--deploy: %d writes", len(w))
	}

	if platformStr(doc, "deploymentState") != "DEPLOYED" || strings.Contains(r.Stderr, "Warning") {
		t.Fatalf("--deploy result: %s", platformStr(doc, "deploymentState"))
	}

	if s := platformStr(p119RawPlan(t, plans, c), "status"); s != "PUBLISHED" || p1112State(t, id) != "DEPLOYED" ||
		p1112Label(t, id) != "gctl ai plan publish" {
		t.Fatalf("raw after --deploy: plan %s proxy %s label %q", s, p1112State(t, id), p1112Label(t, id))
	}

	if again := noMutation(t, p1112, "plan", "publish", "--api", id, c, "--deploy"); platformStr(again, "status") != "unchanged" ||
		platformStr(again, "deploymentState") != "DEPLOYED" {
		t.Fatalf("--deploy re-run: %s %s", platformStr(again, "status"), platformStr(again, "deploymentState"))
	}
}

// p1112CrossLink: apim api deployments feeds deployable rollback --to.
func p1112CrossLink(t *testing.T, id string) {
	t.Helper()

	// 4. R2-C4/RR-C3 cross-link: the ID column of 'gctl apim api deployments'
	// is the event id 'ai deployable rollback --to' takes (dry run only).
	var listed struct {
		Data []map[string]any `json:"data"`
	}

	out := apimOK(t, p1112, "gctl", "api", "deployments", id, "-o", "json")
	if err := json.Unmarshal([]byte(out.Stdout), &listed); err != nil || len(listed.Data) == 0 ||
		platformStr(listed.Data[0], "id") != p1112Newest(t, id) {
		t.Fatalf("apim api deployments: %v, %d items", err, len(listed.Data))
	}

	before := len(mutating(t))
	if plan := aiOK(t, p1112, "deployable", "rollback", id, "--to", platformStr(listed.Data[0], "id"), "--dry-run"); len(mutating(t)) != before ||
		platformStr(plan, "tier") != "dangerous" {
		t.Fatalf("rollback --to <apim deployments id> --dry-run: tier %s", platformStr(plan, "tier"))
	}
}

const p1112 = "P11.12"

// p1112Plan creates a STAGING api-key plan with the CLI and returns its id.
func p1112Plan(t *testing.T, apiID, suffix string) string {
	t.Helper()

	created := aiOK(t, p1112, "plan", "create", "--api", apiID, "--name", runPrefix()+"p1112-"+suffix,
		"--security", "api-key", "--validation", "auto")

	return platformStr(created, "id")
}

// p1112Deploy deploys the run's proxy raw (fixture setup, not under test).
func p1112Deploy(t *testing.T, apiID string) {
	t.Helper()

	status, _ := rawDoJSON(t, http.MethodPost, v2Base+"/apis/"+url.PathEscape(apiID)+"/deployments",
		map[string]any{"deploymentLabel": "dr-e2e fixture"})
	if status != http.StatusAccepted && status != http.StatusOK {
		t.Fatalf("fixture deploy: %d", status)
	}

	if s := p1112State(t, apiID); s != "DEPLOYED" {
		t.Fatalf("fixture deploy: state %s", s)
	}
}

// p1112State is the raw deploymentState of the proxy.
func p1112State(t *testing.T, apiID string) string {
	t.Helper()

	var g map[string]any

	platformRawJSON(t, gammaBase+"/modules/aim/deployable/"+url.PathEscape(apiID)+"/general", &g)

	return platformStr(g, "deploymentState")
}

// p1112Event is the proxy's newest deployment (raw v2 PUBLISH_API event).
func p1112Event(t *testing.T, apiID string) map[string]any {
	t.Helper()

	var events struct {
		Data []map[string]any `json:"data"`
	}

	platformRawJSON(t, v2Base+"/apis/"+url.PathEscape(apiID)+"/events?types=PUBLISH_API&page=1&perPage=1", &events)

	if len(events.Data) == 0 {
		return nil
	}

	return events.Data[0]
}

// p1112Label is the label of the proxy's newest deployment.
func p1112Label(t *testing.T, apiID string) string {
	t.Helper()

	props, _ := p1112Event(t, apiID)["properties"].(map[string]any)

	return asString(props["DEPLOYMENT_LABEL"])
}

// p1112Newest is the event id of the proxy's newest deployment.
func p1112Newest(t *testing.T, apiID string) string {
	t.Helper()

	return platformStr(p1112Event(t, apiID), "id")
}
