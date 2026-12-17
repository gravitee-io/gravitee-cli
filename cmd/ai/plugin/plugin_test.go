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
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	kit "gravitee.io/gctl/internal/aileaf/aileaftest"
)

func newEnv(srv *kit.Server) (*kit.Env, func() *cobra.Command) {
	e := kit.New(srv)

	return e, func() *cobra.Command { return NewPluginCmd(e.F) }
}

func server() *kit.Server {
	srv := kit.NewServer()

	for _, seg := range []string{"policies", "resources", "agent-providers"} {
		srv.On("GET", kit.OrgG+"/plugins/"+seg, kit.OK(`[{"id":"p1","name":"P","deployed":true}]`)).
			On("GET", kit.OrgG+"/plugins/"+seg+"/p1", kit.OK(`{"id":"p1","name":"P"}`)).
			On("GET", kit.OrgG+"/plugins/"+seg+"/p1/schema", kit.OK(`{"type":"object"}`))
	}

	return srv.
		On("GET", kit.OrgG+"/plugins/policies/p1/documentation", kit.OK("# Policy\n\x1b[31mred\x1b[0m line\n")).
		On("GET", kit.AIM+"/resources/plugins", kit.OK(`[{"id":"r1","name":"R"}]`)).
		On("GET", kit.AIM+"/resources/plugins/r1/schema", kit.OK(`{"type":"object"}`))
}

func TestListRoutesPerKind(t *testing.T) {
	for kind, want := range map[string]string{
		"policy": kit.OrgG + "/plugins/policies", "resource": kit.OrgG + "/plugins/resources",
		"agent-provider": kit.OrgG + "/plugins/agent-providers", "proxy-resource": kit.AIM + "/resources/plugins",
	} {
		e, root := newEnv(server())
		if code := e.Run(t, root(), "list", "--kind", kind); code != 0 || strings.Join(e.Calls(), ",") != "GET "+want {
			t.Errorf("%s: exit %d calls %v", kind, code, e.Calls())
		}
	}

	e, root := newEnv(server())
	if code := e.Run(t, root(), "list", "--kind", "bogus"); code != 2 || len(e.Calls()) != 0 {
		t.Fatalf("bad kind: exit %d calls %v", code, e.Calls())
	}
}

func TestGetSchemaAndUnsupportedKinds(t *testing.T) {
	e, root := newEnv(server())
	if code := e.Run(t, root(), "schema", "--kind", "proxy-resource", "r1"); code != 0 {
		t.Fatalf("proxy-resource schema exit = %d", code)
	}

	e2, root2 := newEnv(server())
	if code := e2.Run(t, root2(), "get", "--kind", "proxy-resource", "r1"); code != 8 || len(e2.Calls()) != 0 {
		t.Fatalf("proxy-resource get: exit %d (want 8) calls %v", code, e2.Calls())
	}

	e3, root3 := newEnv(server())
	if code := e3.Run(t, root3(), "docs", "--kind", "agent-provider", "p1"); code != 8 || len(e3.Calls()) != 0 {
		t.Fatalf("agent-provider docs: exit %d (want 8) calls %v", code, e3.Calls())
	}

	e4, root4 := newEnv(server())
	if code := e4.Run(t, root4(), "get", "p/1"); code != 2 || len(e4.Calls()) != 0 {
		t.Fatalf("malformed id: exit %d calls %v", code, e4.Calls())
	}
}

func TestDocsTextIsSanitisedAndJSONIsWrapped(t *testing.T) {
	e, root := newEnv(server())
	e.F.OutputFormat = "table"

	if code := e.Run(t, root(), "docs", "p1"); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	if strings.Contains(e.Out.String(), "\x1b") || !strings.Contains(e.Out.String(), "# Policy\nred line") {
		t.Fatalf("text = %q", e.Out.String())
	}

	e2, root2 := newEnv(server())
	if code := e2.Run(t, root2(), "docs", "p1"); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	var d Docs
	if err := json.Unmarshal(e2.Out.Bytes(), &d); err != nil || d.Kind != "policy" || d.ID != "p1" || !strings.HasPrefix(d.Documentation, "# Policy") {
		t.Fatalf("json = %s", e2.Out.String())
	}
}

// json and yaml carry equal data; -o id prints ids only.
func TestOutputFormats(t *testing.T) {
	outs := map[string]string{}

	for _, format := range []string{"json", "yaml", "id", "table"} {
		e, root := newEnv(server())
		e.F.OutputFormat = format

		if code := e.Run(t, root(), "list"); code != 0 {
			t.Fatalf("%s exit = %d", format, code)
		}

		outs[format] = e.Out.String()
	}

	var j, y any
	if json.Unmarshal([]byte(outs["json"]), &j) != nil || yaml.Unmarshal([]byte(outs["yaml"]), &y) != nil {
		t.Fatal("json or yaml does not decode")
	}

	jb, _ := json.Marshal(j)
	yb, _ := json.Marshal(y)

	if string(jb) != string(yb) {
		t.Fatalf("json and yaml differ:\n%s\n%s", jb, yb)
	}

	if outs["id"] != "p1\n" || !strings.HasPrefix(outs["table"], "ID") {
		t.Fatalf("id = %q table = %q", outs["id"], outs["table"])
	}
}
