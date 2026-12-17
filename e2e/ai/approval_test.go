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
	"time"
)

// currentUserID is the PAT owner's user id (a GET), the approver of the
// run's disabled rule.
func currentUserID(t *testing.T) string {
	t.Helper()

	org, _ := orgEnv()

	status, body := rawGet(t, "/management/organizations/"+url.PathEscape(org)+"/user")

	var me struct {
		ID string `json:"id"`
	}

	if status != http.StatusOK || json.Unmarshal(body, &me) != nil || me.ID == "" {
		t.Fatalf("GET current user: %d", status)
	}

	return me.ID
}

// TestO12_4_ApprovalRuleAndNotification: a disabled rule that can only hold
// this run's tool name: create → read back → a pattern change plans as
// dangerous and needs its token → the same patch again sends no PUT →
// delete (D). A notification channel: create → no-op update → delete (D).
func TestO12_4_ApprovalRuleAndNotification(t *testing.T) {
	requireWrite(t)

	name := runPrefix() + "rule"
	aim := gammaBase + "/modules/aim"
	rule := map[string]any{
		"name": name, "description": "gctl ai e2e; deleted by its run", "enabled": false,
		"toolPattern": runPrefix() + "tool", "approvers": []any{map[string]any{"type": "USER", "id": currentUserID(t)}},
		"timeToDecideSeconds": 300, "timeToRunSeconds": 300, "priority": 100,
	}

	doc, _ := observeCLI(t, "O12.4", "approval", "rule", "create", "-f", observeFile(t, rule))
	id, _ := doc["id"].(string)

	if doc["status"] != "created" || id == "" || doc["enabled"] != false {
		t.Fatalf("create: status %v, enabled %v", doc["status"], doc["enabled"])
	}

	proxy.Register(id)
	rulePath := aim + "/approval-rules/" + url.PathEscape(id)

	t.Cleanup(func() {
		if status, _ := rawGet(t, rulePath); status == http.StatusOK {
			code, _ := rawDoJSON(t, http.MethodDelete, rulePath, nil)
			t.Logf("cleanup delete rule: %d", code)
		}
	})

	if got, _ := observeCLI(t, "O12.4", "approval", "rule", "get", id); got["name"] != name || got["enabled"] != false {
		t.Fatalf("read back: name matches %v, enabled %v", got["name"] == name, got["enabled"])
	}

	observeListFinds(t, "O12.4", aim+"/approval-rules", name, id, "approval", "rule", "list")

	// A second create of the same file is refused (exit 6), no POST: the
	// server would store a second rule with the name.
	mark := len(requestsOf(t))
	if r := runCLI(t, "O12.4", CLIOpts{}, "gctl", "ai", "approval", "rule", "create", "-f", observeFile(t, rule), "-o", "json"); r.Code != 6 {
		t.Fatalf("second rule create: exit %d, want 6", r.Code)
	}

	if n := methodsSince(t, mark, http.MethodPost); n != 0 {
		t.Fatalf("second rule create sent %d POSTs", n)
	}

	// A typo in a patch is exit 2 before any request.
	mark = len(requestsOf(t))
	if r := runCLI(t, "O12.4", CLIOpts{}, "gctl", "ai", "approval", "rule", "update", id, "-f", observeFile(t, map[string]any{"enable": true}), "-o", "json"); r.Code != 2 {
		t.Fatalf("unknown key: exit %d, want 2", r.Code)
	}

	if n := len(requestsOf(t)) - mark; n != 0 {
		t.Fatalf("unknown key sent %d requests", n)
	}

	patch := observeFile(t, map[string]any{"toolPattern": runPrefix() + "tool2"})

	token, tier := observeToken(t, "O12.4", "approval", "rule", "update", id, "-f", patch)
	if tier != "dangerous" {
		t.Fatalf("a pattern change plans as %q, want dangerous", tier)
	}

	mark = len(requestsOf(t))
	if r := runCLI(t, "O12.4", CLIOpts{}, "gctl", "ai", "approval", "rule", "update", id, "-f", patch, "-o", "json"); r.Code != 2 {
		t.Fatalf("dangerous update without a token: exit %d", r.Code)
	}

	if n := methodsSince(t, mark, http.MethodPut); n != 0 {
		t.Fatalf("refused update sent %d PUTs", n)
	}

	if doc, _ = observeCLI(t, "O12.4", "approval", "rule", "update", id, "-f", patch, "--confirm", token); doc["status"] != "updated" {
		t.Fatalf("update: %v", doc["status"])
	}

	mark = len(requestsOf(t))
	if doc, _ = observeCLI(t, "O12.4", "approval", "rule", "update", id, "-f", patch); doc["status"] != "unchanged" {
		t.Fatalf("second run: %v", doc["status"])
	}

	if n := methodsSince(t, mark, http.MethodPut); n != 0 {
		t.Fatalf("idempotent second run sent %d PUTs", n)
	}

	observeRuleDescriptionUpdate(t, id, rulePath)

	token, _ = observeToken(t, "O12.4", "approval", "rule", "delete", id)
	if doc, _ = observeCLI(t, "O12.4", "approval", "rule", "delete", id, "--confirm", token); doc["status"] != "deleted" {
		t.Fatalf("delete: %v", doc["status"])
	}

	if status, _ := rawGet(t, rulePath); status != http.StatusNotFound {
		t.Fatalf("rule after delete: %d", status)
	}

	observeDeleteAgain(t, "O12.4", "approval", "rule", "delete", id)

	observeNotification(t, aim)
	observeWebhookNotification(t, aim)
	assertNoFenceBlocks(t)
}

func observeNotification(t *testing.T, aim string) {
	t.Helper()

	n := map[string]any{
		"name": runPrefix() + "notif", "channel": "EMAIL", "target": "dr-e2e@example.com",
		"events": []any{"HITL_APPROVAL_REQUIRED"}, "enabled": false,
	}

	doc, _ := observeCLI(t, "O12.4", "approval", "notification", "create", "-f", observeFile(t, n))
	id, _ := doc["id"].(string)

	if doc["status"] != "created" || id == "" {
		t.Fatalf("notification create: %v", doc["status"])
	}

	proxy.Register(id)
	path := aim + "/approval-notifications/" + url.PathEscape(id)

	t.Cleanup(func() {
		if status, _ := rawGet(t, path); status == http.StatusOK {
			code, _ := rawDoJSON(t, http.MethodDelete, path, nil)
			t.Logf("cleanup delete notification: %d", code)
		}
	})

	if got, _ := observeCLI(t, "O12.4", "approval", "notification", "get", id); got["name"] != n["name"] {
		t.Fatalf("notification read back: name matches %v", got["name"] == n["name"])
	}

	observeNotificationGetMatchesRaw(t, id, path)

	dup := len(requestsOf(t))
	if r := runCLI(t, "O12.4", CLIOpts{}, "gctl", "ai", "approval", "notification", "create", "-f", observeFile(t, n), "-o", "json"); r.Code != 6 {
		t.Fatalf("second notification create: exit %d, want 6", r.Code)
	}

	if c := methodsSince(t, dup, http.MethodPost); c != 0 {
		t.Fatalf("second notification create sent %d POSTs", c)
	}

	mark := len(requestsOf(t))
	if doc, _ = observeCLI(t, "O12.4", "approval", "notification", "update", id, "-f", observeFile(t, map[string]any{"enabled": false})); doc["status"] != "unchanged" {
		t.Fatalf("no-op update: %v", doc["status"])
	}

	if c := methodsSince(t, mark, http.MethodPut); c != 0 {
		t.Fatalf("no-op update sent %d PUTs", c)
	}

	observeNotificationChange(t, id, path)
	observeNotificationDelete(t, aim, id, path)
}

// observeWebhookNotification: a webhook channel (disabled, example.com) is read
// back masked; an update that sends the masked URL back as read is accepted
// and the masked URL reads the same afterwards (the spec says the stored URL
// is kept, which the masked read cannot show directly).
func observeWebhookNotification(t *testing.T, aim string) {
	t.Helper()

	hook := "https://example.com/" + runPrefix() + "hook/" + runID + "-path-token"
	n := map[string]any{
		"name": runPrefix() + "hook", "channel": "WEBHOOK", "target": hook,
		"events": []any{"HITL_APPROVAL_REQUIRED"}, "enabled": false,
	}

	doc, _ := observeCLI(t, "O12.4", "approval", "notification", "create", "-f", observeFile(t, n))
	id, _ := doc["id"].(string)

	if doc["status"] != "created" || id == "" {
		t.Fatalf("webhook create: %v", doc["status"])
	}

	proxy.Register(id)
	path := aim + "/approval-notifications/" + url.PathEscape(id)

	t.Cleanup(func() {
		if status, _ := rawGet(t, path); status == http.StatusOK {
			code, _ := rawDoJSON(t, http.MethodDelete, path, nil)
			t.Logf("cleanup delete webhook notification: %d", code)
		}
	})

	target := func() string {
		_, body := rawGet(t, path)

		var got struct {
			Target string `json:"target"`
		}

		_ = json.Unmarshal(body, &got)

		return got.Target
	}

	before := target()
	t.Logf("Webhook target read masked: %v", before != hook && before != "")

	mark := len(requestsOf(t))
	if doc, _ = observeCLI(t, "O12.4", "approval", "notification", "update", id, "-f", observeFile(t, map[string]any{"name": runPrefix() + "hook2"})); doc["status"] != "updated" {
		t.Fatalf("webhook update: %v", doc["status"])
	}

	if c := methodsSince(t, mark, http.MethodPut); c != 1 {
		t.Fatalf("webhook update sent %d PUTs", c)
	}

	after := target()
	t.Logf("Masked PUT accepted: true; masked target unchanged after the PUT: %v", after == before)

	if after != before {
		t.Fatal("the masked webhook target changed after an update that sent it back as read")
	}

	token, _ := observeToken(t, "O12.4", "approval", "notification", "delete", id)
	if doc, _ = observeCLI(t, "O12.4", "approval", "notification", "delete", id, "--confirm", token); doc["status"] != "deleted" {
		t.Fatalf("webhook delete: %v", doc["status"])
	}
}

// TestO12_6_DecideAHeldCall (owner decision N3): a run-owned MCP proxy with human
// approval and an API-key plan, a run application subscribed to it, and an
// enabled rule that holds only this run's tool name. A gateway call on the
// run's context path opens a pending approval; 'approval decide --deny'
// rejects it (the gateway then reports rejected), '--approve' needs its
// token, and 'approval end' ends a timed grant. Everything is torn down.
func TestO12_6_DecideAHeldCall(t *testing.T) {
	requireWrite(t)

	fx := newHITLFixture(t)
	tool := runPrefix() + "tool"

	rule := map[string]any{
		"name": runPrefix() + "rule-on", "description": "gctl ai e2e; holds only this run's tool; deleted by its run",
		"enabled": true, "toolPattern": tool, "approvers": []any{map[string]any{"type": "USER", "id": currentUserID(t)}},
		"timeToDecideSeconds": 300, "timeToRunSeconds": 300, "priority": 100,
	}

	doc, _ := observeCLI(t, "O12.6", "approval", "rule", "create", "-f", observeFile(t, rule))
	ruleID, _ := doc["id"].(string)
	proxy.Register(ruleID)

	t.Cleanup(func() {
		path := gammaBase + "/modules/aim/approval-rules/" + url.PathEscape(ruleID)
		if status, _ := rawGet(t, path); status == http.StatusOK {
			code, _ := rawDoJSON(t, http.MethodDelete, path, nil)
			t.Logf("cleanup delete rule: %d", code)
		}
	})

	// Deny: the gateway reports the call rejected.
	pending := fx.holdCall(t, tool, map[string]any{"n": 1})
	pending = fx.stillPending(t, pending, tool, 11)

	doc, _ = observeCLI(t, "O12.6", "approval", "decide", pending, "--deny", "--reason", "gctl ai e2e")
	if doc["status"] != "rejected" {
		t.Fatalf("deny: %v", doc["status"])
	}

	if got := fx.call(t, tool, map[string]any{"n": 1}); got != "rejected" {
		t.Fatalf("gateway after deny: approval_status %q", got)
	}

	// A second deny of the decided approval sends nothing: exit 6.
	mark := len(requestsOf(t))
	if r := runCLI(t, "O12.6", CLIOpts{}, "gctl", "ai", "approval", "decide", pending, "--deny", "--reason", "gctl ai e2e re-run", "-o", "json"); r.Code != 6 {
		t.Fatalf("second deny: exit %d, want 6", r.Code)
	}

	if n := methodsSince(t, mark, http.MethodPost); n != 0 {
		t.Fatalf("second deny sent %d POSTs", n)
	}

	// Approve for 5 minutes: dangerous, refused without a token.
	pending = fx.holdCall(t, tool, map[string]any{"n": 2})
	pending = fx.stillPending(t, pending, tool, 12)

	mark = len(requestsOf(t))
	if r := runCLI(t, "O12.6", CLIOpts{}, "gctl", "ai", "approval", "decide", pending, "--approve", "--validity", "5m", "-o", "json"); r.Code != 2 {
		t.Fatalf("approve without a token: exit %d", r.Code)
	}

	if n := methodsSince(t, mark, http.MethodPost); n != 0 {
		t.Fatalf("refused approve sent %d POSTs", n)
	}

	pending = fx.stillPending(t, pending, tool, 13)

	// the token binds --reason too. A token planned without it is
	// refused for a run with it (exit 6, 0 POST); planned with the same
	// --reason it approves, and the stored decision carries the reason.
	const reason = "gctl ai e2e approve"

	bare, _ := observeToken(t, "O12.6", "approval", "decide", pending, "--approve", "--validity", "5m")

	mark = len(requestsOf(t))
	if r := runCLI(t, "O12.6", CLIOpts{}, "gctl", "ai", "approval", "decide", pending, "--approve", "--validity", "5m",
		"--reason", reason, "--confirm", bare, "-o", "json"); r.Code != 6 {
		t.Fatalf("approve with a token planned without --reason: exit %d, want 6", r.Code)
	}

	if n := methodsSince(t, mark, http.MethodPost); n != 0 {
		t.Fatalf("refused approve sent %d POSTs", n)
	}

	pending = fx.stillPending(t, pending, tool, 14)

	token, tier := observeToken(t, "O12.6", "approval", "decide", pending, "--approve", "--validity", "5m", "--reason", reason)
	if tier != "dangerous" {
		t.Fatalf("approve tier %q", tier)
	}

	if doc, _ = observeCLI(t, "O12.6", "approval", "decide", pending, "--approve", "--validity", "5m", "--reason", reason, "--confirm", token); doc["status"] != "approved" {
		t.Fatalf("approve: %v", doc["status"])
	}

	if _, body := rawGet(t, gammaBase+"/modules/aim/approvals/"+url.PathEscape(pending)); !strings.Contains(string(body), reason) {
		t.Fatal("the approved decision does not carry the --reason")
	}

	token, _ = observeToken(t, "O12.6", "approval", "end", pending)
	if doc, _ = observeCLI(t, "O12.6", "approval", "end", pending, "--confirm", token); doc["status"] != "ended" {
		t.Fatalf("end: %v", doc["status"])
	}

	// Ending it again sends nothing (status unchanged).
	mark = len(requestsOf(t))
	if doc, _ = observeCLI(t, "O12.6", "approval", "end", pending); doc["status"] != "unchanged" {
		t.Fatalf("second end: %v", doc["status"])
	}

	if n := methodsSince(t, mark, http.MethodPost); n != 0 {
		t.Fatalf("second end sent %d POSTs", n)
	}

	token, _ = observeToken(t, "O12.6", "approval", "rule", "delete", ruleID)
	if doc, _ = observeCLI(t, "O12.6", "approval", "rule", "delete", ruleID, "--confirm", token); doc["status"] != "deleted" {
		t.Fatalf("rule delete: %v", doc["status"])
	}

	observeApprovalResidue(t, pending)
	assertNoFenceBlocks(t)
}

// observeApprovalResidue records why O12.6 leaves approval history (product
// gap, claims product_gaps): the run's own decided approval reads 200
// (control), and a DELETE of it is not a route of the approvals API. A 2xx
// here would mean the server can now purge history: the test then says so.
func observeApprovalResidue(t *testing.T, id string) {
	t.Helper()

	path := gammaBase + "/modules/aim/approvals/" + url.PathEscape(id)
	if status, _ := rawGet(t, path); status != http.StatusOK {
		t.Fatalf("control: GET of the run's approval: %d", status)
	}

	status, body := rawDoJSON(t, http.MethodDelete, path, nil)
	t.Logf("approval history residue: GET 200, DELETE %d %s", status, technicalCode(body))

	if status >= 200 && status < 300 {
		t.Logf("the approvals API deleted a decided approval: approval history is now sweepable; update claims product_gaps")
	}
}

// hitlFixture is the run-owned MCP proxy, plan, application and key of
// O12.6, created with the bodies recorded live.
type hitlFixture struct {
	proxyID string
	ctxPath string
	key     string
}

func newHITLFixture(t *testing.T) *hitlFixture {
	t.Helper()

	aim := gammaBase + "/modules/aim"
	fx := &hitlFixture{ctxPath: "/" + runPrefix() + "hitl"}

	id := mustCreate(t, aim+"/mcp-proxies", map[string]any{
		"name": runPrefix() + "hitl", "description": "gctl ai e2e; deleted by its run", "contextPath": fx.ctxPath,
		"mode": "PROXY", "serverUrl": "https://example.com/mcp",
		"plans": []any{map[string]any{"name": runPrefix() + "keyless", "security": map[string]any{"type": "KEYLESS"}}},
	})
	fx.proxyID = id
	px := aim + "/mcp-proxies/" + url.PathEscape(id)

	t.Cleanup(func() { fx.teardown(t) })

	mustStatus(t, http.MethodPut, px+"/human-approval", map[string]any{"enabled": true}, http.StatusOK)

	plan := mustCreate(t, px+"/plans", map[string]any{
		"name": runPrefix() + "apikey", "validation": "AUTO",
		"security": map[string]any{"type": "API_KEY", "configuration": map[string]any{"source": "HEADER"}},
	})
	mustStatus(t, http.MethodPost, px+"/plans/"+url.PathEscape(plan)+"/_publish", nil, http.StatusOK)

	org, env := orgEnv()
	appBase := "/management/organizations/" + url.PathEscape(org) + "/environments/" + url.PathEscape(env) + "/applications"
	app := mustCreate(t, appBase, map[string]any{"name": runPrefix() + "app", "description": "gctl ai e2e; deleted by its run"})

	t.Cleanup(func() {
		code, _ := rawDoJSON(t, http.MethodDelete, appBase+"/"+url.PathEscape(app), nil)
		_, body := rawGet(t, appBase+"/"+url.PathEscape(app))

		var after struct {
			Status string `json:"status"`
		}

		_ = json.Unmarshal(body, &after)
		// Residue proof (product gap): DELETE archives; the v1 API has
		// _restore but no purge route for an archived application.
		t.Logf("cleanup delete application: %d, read after: status %s (archived, no purge route)", code, after.Status)
	})

	sub := mustCreate(t, px+"/subscriptions", map[string]any{"applicationId": app, "planId": plan})

	_, body := rawGet(t, px+"/subscriptions/"+url.PathEscape(sub))

	var detail struct {
		APIKeys []struct {
			Key string `json:"key"`
		} `json:"apiKeys"`
	}

	if json.Unmarshal(body, &detail) != nil || len(detail.APIKeys) == 0 || detail.APIKeys[0].Key == "" {
		t.Fatal("the subscription has no API key")
	}

	fx.key = detail.APIKeys[0].Key

	mustStatus(t, http.MethodPost, v2Base+"/apis/"+url.PathEscape(id)+"/deployments", map[string]any{"deploymentLabel": "gctl ai e2e"}, http.StatusAccepted)

	return fx
}

func (fx *hitlFixture) teardown(t *testing.T) {
	path := gammaBase + "/modules/aim/deployable/" + url.PathEscape(fx.proxyID)

	if status, _ := rawGet(t, v2Base+"/apis/"+url.PathEscape(fx.proxyID)); status == http.StatusNotFound {
		return
	}

	stop, _ := rawDoJSON(t, http.MethodPatch, path, map[string]any{"started": false})
	del, _ := rawDoJSON(t, http.MethodDelete, path+"?kind=MCP", nil)
	after, _ := rawGet(t, v2Base+"/apis/"+url.PathEscape(fx.proxyID))
	t.Logf("cleanup MCP proxy: stop %d, delete %d, read after %d", stop, del, after)

	if after != http.StatusNotFound {
		t.Errorf("the run's MCP proxy survived its teardown (%d)", after)
	}
}

// mustCreate POSTs a body and returns the new id.
func mustCreate(t *testing.T, path string, body map[string]any) string {
	t.Helper()

	status, out := rawDoJSON(t, http.MethodPost, path, body)
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("create %s: %d %s", path, status, technicalCode(out))
	}

	var created struct {
		ID string `json:"id"`
	}

	if json.Unmarshal(out, &created) != nil || created.ID == "" {
		t.Fatalf("create %s: no id", path)
	}

	proxy.Register(created.ID)

	return created.ID
}

func mustStatus(t *testing.T, method, path string, body any, want int) {
	t.Helper()

	if status, out := rawDoJSON(t, method, path, body); status != want {
		t.Fatalf("%s %s: %d %s, want %d", method, path, status, technicalCode(out), want)
	}
}

// holdCall calls the tool through the gateway until the server holds it,
// and returns the pending approval's id.
func (fx *hitlFixture) holdCall(t *testing.T, tool string, args map[string]any) string {
	t.Helper()

	var id string

	eventually(t, 60*time.Second, 2*time.Second, func() (bool, string) {
		status := fx.call(t, tool, args)
		if status != "pending" {
			return false, "gateway approval_status " + status
		}

		_, body := rawGet(t, gammaBase+"/modules/aim/approvals?status=PENDING&apiId="+url.QueryEscape(fx.proxyID))

		var page struct {
			Data []struct {
				ID       string `json:"id"`
				APIID    string `json:"apiId"`
				ToolName string `json:"toolName"`
			} `json:"data"`
		}

		if json.Unmarshal(body, &page) != nil || len(page.Data) == 0 {
			return false, "no pending approval listed yet"
		}

		// The approval is the run's only when it holds the run's tool on the
		// run's proxy; only then may the fence let a decision through.
		a := page.Data[0]
		if a.APIID != fx.proxyID || a.ToolName != tool {
			t.Fatalf("the pending approval is not this run's")
		}

		id = a.ID
		proxy.Register(id)

		return true, ""
	})

	return id
}

// stillPending returns id while the approval is PENDING; once it is not
// (a slow host can let its 5-minute window pass, run e8ff1010), it holds a
// new call with other arguments and returns that approval's id, so the
// decide steps test the CLI rather than the host's speed.
func (fx *hitlFixture) stillPending(t *testing.T, id, tool string, n int) string {
	t.Helper()

	_, body := rawGet(t, gammaBase+"/modules/aim/approvals/"+url.PathEscape(id))

	var a struct {
		Status string `json:"status"`
	}

	if json.Unmarshal(body, &a) == nil && a.Status == "PENDING" {
		return id
	}

	t.Logf("the held approval is %s, not PENDING: holding a new call", a.Status)

	return fx.holdCall(t, tool, map[string]any{"n": n})
}

// call sends one tools/call to the run's context path through the gateway
// fence and returns the reported approval status.
func (fx *hitlFixture) call(t *testing.T, tool string, args map[string]any) string {
	t.Helper()

	body := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}}

	status, out := gatewayPost(t, fx.ctxPath, map[string]string{"X-Gravitee-Api-Key": fx.key}, body)
	if status != http.StatusOK {
		return "http " + http.StatusText(status)
	}

	var rpc struct {
		Result struct {
			Meta struct {
				Status string `json:"approval_status"`
			} `json:"_meta"`
		} `json:"result"`
	}

	_ = json.Unmarshal(out, &rpc)

	return rpc.Result.Meta.Status
}
