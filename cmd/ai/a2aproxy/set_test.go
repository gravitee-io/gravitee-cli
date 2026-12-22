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

package a2aproxy_test

import (
	"strings"
	"testing"
	"time"

	"gravitee.io/gctl/cmd/ai/a2aproxy"
	kt "gravitee.io/gctl/cmd/ai/agent/leafkit/leafkittest"
)

const (
	defA2A  = "/management/v2/environments/DEFAULT/apis/p-1"
	a2aFlow = `{"id":"p-1","name":"demo","type":"A2A_PROXY","flows":[{"id":"f1","name":"pep","enabled":true,"selectors":[],
		"request":[{"name":"s","enabled":true,"policy":"authz-pep","configuration":{"denyStatus":403}}]}],
		"flowExecution":{"mode":"DEFAULT","matchRequired":false},"analytics":{"enabled":true}}`
	a2aFlowAdded = `{"id":"p-1","name":"demo","type":"A2A_PROXY","flows":[{"id":"f1","name":"pep","enabled":true,"selectors":[],
		"request":[{"name":"s","enabled":true,"policy":"authz-pep","configuration":{"denyStatus":403}}]},
		{"id":"f2","name":"h","enabled":true,"request":[{"name":"t","enabled":true,"policy":"transform-headers"}]}],
		"flowExecution":{"mode":"DEFAULT","matchRequired":false},"analytics":{"enabled":true}}`
)

func a2aDefFake(defs ...string) *kt.Fake {
	resps := make([]kt.Resp, 0, len(defs))
	for _, d := range defs {
		resps = append(resps, kt.OK(d))
	}

	return kt.New().
		On("GET", proxies+"/p-1", kt.OK(proxyJSON("p-1", "https://a.example.com", "RUNNING"))).
		On("GET", defA2A, resps...).
		On("PUT", defA2A, kt.OK(`{}`)).
		On("POST", deploys, kt.OK(`{}`)).
		On("GET", general, kt.OK(generalJSON("DEPLOYED")), kt.OK(generalJSON("NEED_REDEPLOY")), kt.OK(generalJSON("DEPLOYED")))
}

func TestSetFlowsOnAnA2AProxy(t *testing.T) {
	defer a2aproxy.SetDeployWait(time.Second)()

	added := writeFile(t, "flows.json", `{"flows":[{"name":"pep","selectors":[],"request":[{"name":"s","policy":"authz-pep",
		"configuration":{"denyStatus":403}}]},{"name":"h","request":[{"name":"t","policy":"transform-headers"}]}]}`)

	// Adding a policy step is dangerous: without a token nothing is sent.
	fk := a2aDefFake(a2aFlow)
	if res := run(t, fk, "a2a-proxy", "set", "p-1", "--section", "flows", "-f", added); res.Code != 2 || len(fk.Mutating()) != 0 {
		t.Fatalf("added step without a token: exit %d, mutating %v", res.Code, fk.Mutating())
	}

	token := kt.Token(t, a2aDefFake(a2aFlow), kt.Opts{}, "a2a-proxy", "set", "p-1", "--section", "flows", "-f", added)
	fk = a2aDefFake(a2aFlow, a2aFlowAdded)

	res := run(t, fk, "a2a-proxy", "set", "p-1", "--section", "flows", "-f", added, "--confirm", token)
	if res.Err != nil {
		t.Fatal(res.Err)
	}

	if got := strings.Join(fk.Mutating(), "\n"); got != "PUT "+defA2A+"\nPOST "+deploys {
		t.Fatalf("mutating %s", got)
	}

	if !strings.Contains(res.Out, `"status": "updated"`) || !strings.Contains(res.Out, `"deploymentState": "DEPLOYED"`) {
		t.Fatalf("out %s", res.Out)
	}

	// Rerun on the stored state: unchanged, no write.
	fk = a2aDefFake(a2aFlowAdded)
	if res = run(t, fk, "a2a-proxy", "set", "p-1", "--section", "flows", "-f", added); res.Err != nil ||
		!strings.Contains(res.Out, `"unchanged"`) || len(fk.Mutating()) != 0 {
		t.Fatalf("rerun: %v %s %v", res.Err, res.Out, fk.Mutating())
	}

	// Removing the PEP needs a token.
	empty := writeFile(t, "empty.json", `[]`)
	if res = run(t, a2aDefFake(a2aFlow), "a2a-proxy", "set", "p-1", "--section", "flows", "-f", empty); res.Code != 2 {
		t.Fatalf("PEP removal: exit %d", res.Code)
	}
}

func TestGetSectionAndRefusalsOnAnA2AProxy(t *testing.T) {
	res := run(t, a2aDefFake(a2aFlow), "a2a-proxy", "get", "p-1", "--section", "analytics")
	if res.Err != nil || !strings.Contains(res.Out, `"enabled": true`) || strings.Contains(res.Out, "flows") {
		t.Fatalf("get analytics: %v %s", res.Err, res.Out)
	}

	if res = run(t, a2aDefFake(a2aFlow), "a2a-proxy", "get", "p-1", "--section", "plans"); res.Code != 2 {
		t.Fatalf("get unknown section: exit %d", res.Code)
	}

	if res = run(t, kt.New().On("GET", proxies+"/p-1", kt.Status(404, `{}`)), "a2a-proxy", "get", "p-1", "--section", "flows"); res.Code != 5 {
		t.Fatalf("get unknown proxy: exit %d", res.Code)
	}

	body := writeFile(t, "a.json", `{"enabled":true}`)
	if res = run(t, a2aDefFake(a2aFlow), "a2a-proxy", "set", "p-1", "--section", "plans", "-f", body); res.Code != 2 {
		t.Fatalf("set unknown section: exit %d", res.Code)
	}

	fk := kt.New().On("GET", proxies+"/p-1", kt.Status(404, `{}`))
	if res = run(t, fk, "a2a-proxy", "set", "p-1", "--section", "analytics", "-f", body); res.Code != 5 || len(fk.Mutating()) != 0 {
		t.Fatalf("set unknown proxy: exit %d", res.Code)
	}

	if res = run(t, a2aDefFake(a2aFlow), "a2a-proxy", "set", "p-1", "--section", "analytics"); res.Code != 2 {
		t.Fatalf("no -f: exit %d", res.Code)
	}
}
