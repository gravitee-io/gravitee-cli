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

package plugin

import (
	"strings"
	"testing"

	kit "gravitee.io/gctl/internal/aileaf/aileaftest"
)

// anyKindServer: "res" exists as a resource only (the policy route
// answers 404 for get and an empty schema), "both" as policy and resource,
// "dup" as resource and agent-provider.
func anyKindServer() *kit.Server {
	srv := kit.NewServer()
	nf := kit.Status(404, `{"message":"HTTP 404 Not Found"}`)

	return srv.
		On("GET", kit.OrgG+"/plugins/policies/res", kit.OK(`{"id":null,"name":null}`)).
		On("GET", kit.OrgG+"/plugins/policies/res/schema", kit.OK(`{"properties":null}`)).
		On("GET", kit.OrgG+"/plugins/resources/res", kit.OK(`{"id":"res","name":"R"}`)).
		On("GET", kit.OrgG+"/plugins/resources/res/schema", kit.OK(`{"type":"object","properties":{"a":{"type":"string"}}}`)).
		On("GET", kit.OrgG+"/plugins/agent-providers/res", nf).
		On("GET", kit.OrgG+"/plugins/agent-providers/res/schema", nf).
		On("GET", kit.AIM+"/resources/plugins/res/schema", nf).
		On("GET", kit.OrgG+"/plugins/policies/dup", nf).
		On("GET", kit.OrgG+"/plugins/resources/dup", kit.OK(`{"id":"dup"}`)).
		On("GET", kit.OrgG+"/plugins/agent-providers/dup", kit.OK(`{"id":"dup"}`)).
		On("GET", kit.OrgG+"/plugins/policies/none", nf).
		On("GET", kit.OrgG+"/plugins/resources/none", nf).
		On("GET", kit.OrgG+"/plugins/agent-providers/none", nf).
		On("GET", kit.OrgG+"/plugins/policies/none/schema", kit.OK(`{}`)).
		On("GET", kit.OrgG+"/plugins/resources/none/schema", nf).
		On("GET", kit.OrgG+"/plugins/agent-providers/none/schema", nf).
		On("GET", kit.AIM+"/resources/plugins/none/schema", nf)
}

// FB-31: without --kind a resource id is found as a resource, with a note.
func TestGetAndSchemaFindTheUniqueKind(t *testing.T) {
	for _, verb := range []string{"get", "schema"} {
		e, root := newEnv(anyKindServer())
		if code := e.Run(t, root(), verb, "res"); code != 0 {
			t.Fatalf("%s: exit %d: %s", verb, code, e.Err.String())
		}

		if !strings.Contains(e.Err.String(), "found as kind resource") || !strings.Contains(e.Out.String(), `"res`) && verb == "get" {
			t.Fatalf("%s: out %s err %s", verb, e.Out.String(), e.Err.String())
		}

		if verb == "schema" && !strings.Contains(e.Out.String(), `"a"`) {
			t.Fatalf("schema: %s", e.Out.String())
		}
	}
}

// An explicit --kind never falls back; several kinds -> exit 2; none ->
// exit 5 naming the kinds tried.
func TestAnyKindEdges(t *testing.T) {
	e, root := newEnv(anyKindServer())
	if code := e.Run(t, root(), "get", "res", "--kind", "policy"); code != 0 || strings.Contains(e.Err.String(), "found as kind") {
		t.Fatalf("explicit kind: %d %s", code, e.Err.String())
	}

	e, root = newEnv(anyKindServer())
	if code := e.Run(t, root(), "get", "dup"); code != 2 || !strings.Contains(e.Err.String(), "several kinds") {
		t.Fatalf("dup: %d %s", code, e.Err.String())
	}

	for _, verb := range []string{"get", "schema"} {
		e, root = newEnv(anyKindServer())
		if code := e.Run(t, root(), verb, "none"); code != 5 || !strings.Contains(e.Err.String(), "plugin list --kind") {
			t.Fatalf("%s none: %d %s", verb, code, e.Err.String())
		}
	}
}
