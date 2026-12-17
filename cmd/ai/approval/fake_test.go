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

package approval_test

import (
	"net/http"
	"testing"

	"gravitee.io/gctl/cmd/ai/observe/leaf/leaftest"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// A rule's whole life against the routing fake: create → second create
// exit 6 with no POST → list and get → info → description update (write,
// one PUT) → same again unchanged → disable plans dangerous → delete (D)
// → second delete exit 5 with no DELETE.
func TestRuleLifeCycleAgainstTheFake(t *testing.T) {
	fake := gammafake.New(t)
	c := client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken})
	count := func(method string) int {
		n := 0

		for _, req := range fake.MutatingRequests() {
			if req.Method == method {
				n++
			}
		}

		return n
	}

	ruleFile := file(t, `{"name":"dr-rule","enabled":true,"toolPattern":"dr_tool","priority":100}`)

	r := leaftest.Run(t, c, "", false, "approval", "rule", "create", "-f", ruleFile, "-o", "json")
	out := leaftest.JSON(t, r)

	id, _ := out["id"].(string)
	if r.Err != nil || out["status"] != "created" || id == "" {
		t.Fatalf("create: %v %v", r.Err, out)
	}

	if r = leaftest.Run(t, c, "", false, "approval", "rule", "create", "-f", ruleFile); r.Code() != 6 || count(http.MethodPost) != 1 {
		t.Fatalf("second create: exit %d, POSTs %d", r.Code(), count(http.MethodPost))
	}

	r = leaftest.Run(t, c, "", false, "approval", "rule", "list", "--search", "dr-rule", "-o", "json")
	if r.Err != nil {
		t.Fatalf("list: %v", r.Err)
	}

	if got := leaftest.JSON(t, r); got["pagination"] == nil {
		t.Fatalf("list: %v", got)
	}

	if r = leaftest.Run(t, c, "", false, "approval", "rule", "get", id, "-o", "json"); r.Err != nil || leaftest.JSON(t, r)["name"] != "dr-rule" {
		t.Fatalf("get: %v %s", r.Err, r.Stdout)
	}

	for _, flag := range []string{"--capabilities", "--catalog-tools", "--saved-notifications"} {
		if r = leaftest.Run(t, c, "", false, "approval", "rule", "info", flag, "-o", "json"); r.Err != nil {
			t.Fatalf("info %s: %v", flag, r.Err)
		}
	}

	ruleUpdatesAndDeleteAgainstTheFake(t, c, id, count)
}

func ruleUpdatesAndDeleteAgainstTheFake(t *testing.T, c client.GraviteeClient, id string, count func(string) int) {
	t.Helper()

	patch := file(t, `{"description":"after"}`)

	r := leaftest.Run(t, c, "", false, "approval", "rule", "update", id, "-f", patch, "-o", "json")
	if r.Err != nil || leaftest.JSON(t, r)["status"] != "updated" {
		t.Fatalf("update: %v %s", r.Err, r.Stderr)
	}

	if r = leaftest.Run(t, c, "", false, "approval", "rule", "update", id, "-f", patch, "-o", "json"); r.Err != nil ||
		leaftest.JSON(t, r)["status"] != "unchanged" || count(http.MethodPut) != 1 {
		t.Fatalf("second update: %v, PUTs %d", r.Err, count(http.MethodPut))
	}

	// Disabling the rule removes protection: refused without its token.
	if r = leaftest.Run(t, c, "", false, "approval", "rule", "update", id, "-f", file(t, `{"enabled":false}`)); r.Code() != 2 || count(http.MethodPut) != 1 {
		t.Fatalf("disable without a token: exit %d, PUTs %d", r.Code(), count(http.MethodPut))
	}

	r = leaftest.Run(t, c, "", false, "approval", "rule", "delete", id, "--dry-run", "-o", "json")
	token, _ := leaftest.JSON(t, r)["confirmToken"].(string)

	if r = leaftest.Run(t, c, "", false, "approval", "rule", "delete", id, "--confirm", token, "-o", "json"); r.Err != nil || leaftest.JSON(t, r)["status"] != "deleted" {
		t.Fatalf("delete: %v %s", r.Err, r.Stderr)
	}

	if r = leaftest.Run(t, c, "", false, "approval", "rule", "delete", id, "--confirm", token); r.Code() != 5 || count(http.MethodDelete) != 1 {
		t.Fatalf("second delete: exit %d, DELETEs %d", r.Code(), count(http.MethodDelete))
	}

	if r = leaftest.Run(t, c, "", false, "approval", "rule", "get", id); r.Code() != 5 {
		t.Fatalf("get after delete: exit %d", r.Code())
	}
}

// R2-C19: the confirm token of --approve binds --reason and --validity
// too. A token planned without --reason, or with another reason, is
// refused (exit 6) with no POST; the token planned with the same --reason
// approves, and the decision the server stores carries that reason.
func TestApproveTokenBindsTheReason(t *testing.T) {
	fake := gammafake.New(t)
	c := client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken})
	posts := func() int { return len(fake.MutatingRequests()) }
	approve := []string{"approval", "decide", "ap-pending", "--approve", "--validity", "30m"}
	token := func(extra ...string) string {
		r := leaftest.Run(t, c, "", false, append(append(append([]string{}, approve...), extra...), "--dry-run", "-o", "json")...)
		tok, _ := leaftest.JSON(t, r)["confirmToken"].(string)

		if r.Err != nil || tok == "" {
			t.Fatalf("dry run %v: %v", extra, r.Err)
		}

		return tok
	}

	bare, reasoned := token(), token("--reason", "change approved")

	for name, args := range map[string][]string{
		"token without --reason":    {"--reason", "change approved", "--confirm", bare},
		"token of another reason":   {"--reason", "something else", "--confirm", reasoned},
		"token of another validity": {"--validity", "5m", "--reason", "change approved", "--confirm", reasoned},
	} {
		if r := leaftest.Run(t, c, "", false, append(append([]string{}, approve...), args...)...); r.Code() != 6 || posts() != 0 {
			t.Fatalf("%s: exit %d, POSTs %d, want exit 6 and none", name, r.Code(), posts())
		}
	}

	r := leaftest.Run(t, c, "", false, append(append([]string{}, approve...), "--reason", "change approved", "--confirm", reasoned, "-o", "json")...)
	if r.Err != nil || leaftest.JSON(t, r)["status"] != "approved" || posts() != 1 {
		t.Fatalf("same flags: %v, POSTs %d", r.Err, posts())
	}

	back := leaftest.Run(t, c, "", false, "approval", "get", "ap-pending", "-o", "json")
	if got, _ := leaftest.JSON(t, back)["decision"].(map[string]any); got["reason"] != "change approved" {
		t.Fatalf("stored decision: %v", got)
	}
}
