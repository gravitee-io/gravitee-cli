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

package mcpproxy

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

const (
	tagsR  = "/management/organizations/DEFAULT/configuration/tags"
	apimV2 = "/management/v2/environments/DEFAULT/apis/p9"
	instR  = "/management/organizations/DEFAULT/environments/DEFAULT/instances"
	tags   = `[{"id":"t-aws","key":"aws"},{"id":"t-onprem","key":"onprem"}]`
)

func taggedServer(readBack string) *mcpclitest.Server {
	return createServer(true).
		On("GET", tagsR, tags).
		On("GET", apimV2, `{"id":"p9","tags":[],"listeners":[]}`, readBack).
		On("PUT", apimV2, `{}`).
		On("POST", v2P+"/apis/p9/deployments", ``).
		On("GET", instR, `{"content":[{"id":"g1","hostname":"gw-a","tags":["onprem"]}],"totalElements":1}`)
}

// --tag sets the sharding tags after the create, reads them
// back, redeploys, and warns when no running gateway deploys the proxy.
func TestCreateWithTagSetsReadsBackAndRedeploys(t *testing.T) {
	s := taggedServer(`{"id":"p9","tags":["aws"]}`)
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "create", "--name", "weather", "--context-path", "/weather",
		"--server-url", "https://mcp.example.com/mcp", "--tag", "t-aws"); err != nil {
		t.Fatal(err)
	}

	mcpclitest.WantCalls(t, s, "GET "+tagsR, "POST "+aimP+"/mcp-proxies/_verify/paths", "POST "+aimP+"/mcp-proxies",
		"GET "+apimV2, "PUT "+apimV2, "GET "+apimV2, "POST "+v2P+"/apis/p9/deployments", "GET "+aimP+"/deployable/p9/general",
		"GET "+instR+"?includeStopped=false&page=0&size=100", "GET "+aimP+"/mcp-proxies/p9", "GET "+aimP+"/deployable/p9/general")

	if b, _ := s.Body(t, "PUT", apimV2)["tags"].([]any); len(b) != 1 || b[0] != "aws" {
		t.Fatalf("PUT body %v", b)
	}

	if a := mcpclitest.Action(t, e); mcpclitest.Len(a["tags"]) != 1 {
		t.Fatalf("action %v", a)
	}

	if !strings.Contains(e.Err.String(), "Warning: no running gateway deploys API p9: its sharding tags are [aws]") {
		t.Fatalf("stderr %q", e.Err.String())
	}
}

func TestCreateWithTagNoDeployAndRefusals(t *testing.T) {
	s := taggedServer(`{"id":"p9","tags":["onprem"]}`)
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "create", "--name", "weather", "--context-path", "/weather",
		"--server-url", "https://mcp.example.com/mcp", "--tag", "onprem", "--no-deploy"); err != nil {
		t.Fatal(err)
	}

	for _, c := range s.Mutating() {
		if strings.Contains(c, "/deployments") {
			t.Fatalf("--no-deploy redeployed: %v", s.Mutating())
		}
	}

	if strings.Contains(e.Err.String(), "Warning") {
		t.Fatalf("a gateway deploys it, stderr %q", e.Err.String())
	}

	// An unknown tag: exit 5 before any write.
	s = taggedServer(`{}`)
	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, "create", "--name", "w", "--context-path", "/w",
		"--server-url", "https://mcp.example.com/mcp", "--tag", "eu")); code != 5 || len(s.Mutating()) != 0 {
		t.Fatalf("unknown tag: exit %d, mutating %v", code, s.Mutating())
	}

	// The tags do not read back: exit 6.
	s = taggedServer(`{"id":"p9","tags":[]}`)
	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, "create", "--name", "w", "--context-path", "/w",
		"--server-url", "https://mcp.example.com/mcp", "--tag", "aws")); code != 6 {
		t.Fatalf("read-back: exit %d", code)
	}

	// No id in the create answer: exit 6 before the tag write.
	s = taggedServer(`{}`).On("POST", aimP+"/mcp-proxies", `{}`)
	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPProxyCmd, "create", "--name", "w", "--context-path", "/w",
		"--server-url", "https://mcp.example.com/mcp", "--tag", "aws")); code != 6 {
		t.Fatalf("no id: exit %d", code)
	}
}

func TestCreatePlanNotesTheTags(t *testing.T) {
	plan := mcpclitest.Plan(t, taggedServer(`{}`), NewMCPProxyCmd, "create", "--name", "w", "--context-path", "/w",
		"--server-url", "https://mcp.example.com/mcp", "--tag", "aws")
	if n := notesOf(plan); !strings.Contains(n, "sharding tags: aws") || !strings.Contains(n, "set the sharding tags [aws]") || len(plan.Items) != 3 {
		t.Fatalf("plan %+v", plan)
	}

	plan = mcpclitest.Plan(t, createServer(true), NewMCPProxyCmd, "create", "--name", "w", "--context-path", "/w",
		"--server-url", "https://mcp.example.com/mcp")
	if n := notesOf(plan); !strings.Contains(n, "no sharding tag (--tag)") || len(plan.Items) != 1 {
		t.Fatalf("plan %+v", plan)
	}
}
