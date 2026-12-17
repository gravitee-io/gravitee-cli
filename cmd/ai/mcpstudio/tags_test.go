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

package mcpstudio

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

const (
	tagsR  = "/management/organizations/DEFAULT/configuration/tags"
	apimV2 = "/management/v2/environments/DEFAULT/apis/st1"
	instR  = "/management/organizations/DEFAULT/environments/DEFAULT/instances"
)

func taggedStudio(readBack string) *mcpclitest.Server {
	return newFake().
		On("GET", tagsR, `[{"id":"t-aws","key":"aws"}]`).
		On("POST", aimP+"/mcp-proxies/_verify/paths", `{"ok":true}`).
		On("POST", aimP+"/mcp-studios", `{"id":"st1"}`).
		On("GET", aimP+"/mcp-proxies/st1", created(true, "toolbelt", "/tb", "t1")).
		On("GET", aimP+"/deployable/st1/general", deployed).
		On("GET", apimV2, `{"id":"st1","tags":[]}`, readBack).
		On("PUT", apimV2, `{}`).
		On("POST", v2P+"/apis/st1/deployments", ``).
		On("GET", instR, `{"content":[{"id":"g1","hostname":"gw-a","tags":["aws"]}],"totalElements":1}`)
}

// --tag on a studio sets the tags after the create, reads them
// back and redeploys (AIM deployed it untagged).
func TestCreateStudioWithTag(t *testing.T) {
	s := taggedStudio(`{"id":"st1","tags":["aws"]}`)
	e := s.Factory("json")

	if err := e.Run(NewMCPStudioCmd, "create", "--name", "toolbelt", "--context-path", "tb", "--tool", "t1", "--fga", "--tag", "aws"); err != nil {
		t.Fatal(err)
	}

	calls := strings.Join(s.Calls(), "\n")
	for _, want := range []string{"PUT " + apimV2, "POST " + v2P + "/apis/st1/deployments", "GET " + instR} {
		if !strings.Contains(calls, want) {
			t.Fatalf("no %s in\n%s", want, calls)
		}
	}

	if a := mcpclitest.Action(t, e); mcpclitest.Len(a["tags"]) != 1 || a["deploymentState"] != "DEPLOYED" {
		t.Fatalf("action %v", a)
	}

	if strings.Contains(e.Err.String(), "Warning: no running gateway") {
		t.Fatalf("stderr %q", e.Err.String())
	}

	plan := mcpclitest.Plan(t, taggedStudio(`{}`), NewMCPStudioCmd, "create", "--name", "toolbelt", "--context-path", "tb", "--tool", "t1", "--fga", "--tag", "aws")
	if len(plan.Items) != 3 || !strings.Contains(strings.Join(plan.Notes, "\n"), "sharding tags: aws") {
		t.Fatalf("plan %+v", plan)
	}

	s = taggedStudio(`{"id":"st1","tags":[]}`)
	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPStudioCmd, "create", "--name", "toolbelt", "--context-path", "tb", "--tool", "t1", "--tag", "aws")); code != 6 {
		t.Fatalf("read-back: exit %d", code)
	}

	s = taggedStudio(`{}`)
	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPStudioCmd, "create", "--name", "toolbelt", "--context-path", "tb", "--tool", "t1", "--tag", "nope")); code != 5 || len(s.Mutating()) != 0 {
		t.Fatalf("unknown tag: exit %d, %v", code, s.Mutating())
	}
}
