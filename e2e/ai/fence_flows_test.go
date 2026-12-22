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
	"regexp"
	"testing"
)

// v2PlanWrite is a management v2 plan update under an API.
var v2PlanWrite = regexp.MustCompile(`^/management/v2/environments/[^/]+/apis/([^/]+)/plans/([^/]+)$`)

// fence hook: a plan the server created with this run's API (an MCP proxy's
// default plan, a plan an import made) has a server-chosen id the fence
// cannot see as the run's. A management v2 PUT of such a plan is allowed
// when the API in the path is this run's (the server answers 404 for a plan
// of another API), the body is a JSON object, and its id and apiId, when
// set, are the plan and the API of the path.
func init() {
	registerOwnedWrite(http.MethodPut, v2PlanWrite.String(), planOfThisRunsAPI)
}

func planOfThisRunsAPI(r *http.Request, body []byte, _ string, owned func(string) bool) bool {
	m := v2PlanWrite.FindStringSubmatch(r.URL.EscapedPath())
	if m == nil || !owned(m[1]) || isPathWord(m[2]) {
		return false
	}

	var doc map[string]any
	if json.Unmarshal(body, &doc) != nil {
		return false
	}

	if id, ok := doc["id"]; ok && id != m[2] {
		return false
	}

	if api, ok := doc["apiId"]; ok && api != m[1] {
		return false
	}

	return true
}

// The plan-of-this-run's-API rule lets this run update the plans of its
// own APIs, and nothing else. It runs against a local upstream, never the
// live stack.
func TestFenceOwnsOnlyThePlansOfThisRunsAPIs(t *testing.T) {
	up, hits := fenceUpstream(t)
	p := writeProxy(t, up.URL)
	p.Register("api-mine")

	const v2 = "/management/v2/environments/DEFAULT/apis/"

	if code := send(t, p, http.MethodPut, v2+"api-mine/plans/plan-1", `{"id":"plan-1","apiId":"api-mine","flows":[]}`); code != http.StatusOK {
		t.Fatalf("own API's plan: %d", code)
	}

	refused := []struct{ path, body string }{
		{v2 + "api-demo/plans/plan-1", `{"flows":[]}`},
		{v2 + "api-mine/plans/plan-1", `{"id":"plan-2"}`},
		{v2 + "api-mine/plans/plan-1", `{"apiId":"api-demo"}`},
		{v2 + "api-mine/plans/plan-1", `not json`},
		{"/management/v2/environments/OTHER/apis/api-mine/plans/plan-1", `{}`},
		{v2 + "api-mine/plans/../plans/plan-1", `{}`},
	}

	for _, r := range refused {
		before := hits.Load()
		if code := send(t, p, http.MethodPut, r.path, r.body); code != http.StatusForbidden || hits.Load() != before {
			t.Errorf("PUT %s %s got %d, want 403", r.path, r.body, code)
		}
	}

	if hits.Load() != 1 {
		t.Fatalf("upstream hits = %d, want 1", hits.Load())
	}
}
