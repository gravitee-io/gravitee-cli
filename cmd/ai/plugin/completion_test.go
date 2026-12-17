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
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	kit "gravitee.io/gctl/internal/aileaf/aileaftest"
	"gravitee.io/gctl/internal/cmdmeta"
)

// notFound is the catalogue's 404 for an id it does not hold (live 4.14.3,
// spikes.md WP1-C9).
const notFound = `{"http_status":404,"message":"Plugin 'nope' not found"}`

func norm(v any) any {
	b, _ := json.Marshal(v)

	var out any
	_ = json.Unmarshal(b, &out)

	return out
}

// Route class: get, schema and docs call exactly the route of their kind.
func TestReadRoutesPerKind(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"get", "p1"}, kit.OrgG + "/plugins/policies/p1"},
		{[]string{"get", "--kind", "resource", "p1"}, kit.OrgG + "/plugins/resources/p1"},
		{[]string{"get", "--kind", "agent-provider", "p1"}, kit.OrgG + "/plugins/agent-providers/p1"},
		{[]string{"schema", "p1"}, kit.OrgG + "/plugins/policies/p1/schema"},
		{[]string{"schema", "--kind", "resource", "p1"}, kit.OrgG + "/plugins/resources/p1/schema"},
		{[]string{"schema", "--kind", "agent-provider", "p1"}, kit.OrgG + "/plugins/agent-providers/p1/schema"},
		{[]string{"schema", "--kind", "proxy-resource", "r1"}, kit.AIM + "/resources/plugins/r1/schema"},
		{[]string{"docs", "p1"}, kit.OrgG + "/plugins/policies/p1/documentation"},
		{[]string{"docs", "--kind", "resource", "p1"}, kit.OrgG + "/plugins/resources/p1/documentation"},
	}

	for _, c := range cases {
		srv := server().On("GET", kit.OrgG+"/plugins/resources/p1/documentation", kit.OK("# Resource\n"))
		e, root := newEnv(srv)

		if code := e.Run(t, root(), c.args...); code != 0 || strings.Join(e.Calls(), ",") != "GET "+c.want {
			t.Errorf("%v: exit %d calls %v, want GET %s", c.args, code, e.Calls(), c.want)
		}
	}
}

// Output class: json and yaml carry equal data for every read; get -o id
// prints the id; schema and docs refuse -o id (exit 2: no id).
func TestReadOutputFormats(t *testing.T) {
	for _, args := range [][]string{{"get", "p1"}, {"schema", "p1"}, {"docs", "p1"}, {"list", "--kind", "proxy-resource"}} {
		run := func(format string) string {
			e, root := newEnv(server())
			e.F.OutputFormat = format

			if code := e.Run(t, root(), args...); code != 0 {
				t.Fatalf("%v -o %s: exit %d", args, format, code)
			}

			return e.Out.String()
		}

		j, y := run("json"), run("yaml")

		var fromJSON, fromYAML any
		if json.Unmarshal([]byte(j), &fromJSON) != nil || yaml.Unmarshal([]byte(y), &fromYAML) != nil {
			t.Fatalf("%v: json or yaml does not decode", args)
		}

		if !reflect.DeepEqual(norm(fromJSON), norm(fromYAML)) {
			t.Errorf("%v: json and yaml differ:\n%v\n%v", args, fromJSON, fromYAML)
		}
	}

	e, root := newEnv(server())
	e.F.OutputFormat = "id"

	if code := e.Run(t, root(), "get", "p1"); code != 0 || e.Out.String() != "p1\n" {
		t.Fatalf("get -o id: exit %d out %q", code, e.Out.String())
	}

	for _, args := range [][]string{{"schema", "p1"}, {"docs", "p1"}} {
		e, root := newEnv(server())
		e.F.OutputFormat = "id"

		if code := e.Run(t, root(), args...); code != 2 || e.Out.Len() != 0 {
			t.Errorf("%v -o id: exit %d out %q, want 2 and no output", args, code, e.Out.String())
		}
	}
}

// Errors class: every read keeps the server's status as its exit code
// (401 -> 3, 403 -> 4, 404 -> 5, 500 -> 9) with the JSON error envelope and
// empty stdout, for every kind that has the route.
func TestReadsKeepServerErrorCodes(t *testing.T) {
	leaves := []struct {
		args  []string
		route string
	}{
		{[]string{"list"}, kit.OrgG + "/plugins/policies"},
		{[]string{"list", "--kind", "agent-provider"}, kit.OrgG + "/plugins/agent-providers"},
		{[]string{"list", "--kind", "proxy-resource"}, kit.AIM + "/resources/plugins"},
		{[]string{"get", "p1"}, kit.OrgG + "/plugins/policies/p1"},
		{[]string{"get", "--kind", "resource", "p1"}, kit.OrgG + "/plugins/resources/p1"},
		{[]string{"schema", "p1"}, kit.OrgG + "/plugins/policies/p1/schema"},
		{[]string{"schema", "--kind", "proxy-resource", "p1"}, kit.AIM + "/resources/plugins/p1/schema"},
		{[]string{"docs", "p1"}, kit.OrgG + "/plugins/policies/p1/documentation"},
		{[]string{"docs", "--kind", "resource", "p1"}, kit.OrgG + "/plugins/resources/p1/documentation"},
	}

	for _, l := range leaves {
		for status, want := range map[int]int{401: 3, 403: 4, 404: 5, 500: 9} {
			body := `{"message":"synthetic"}`
			if status == 404 {
				body = notFound
			}

			e, root := newEnv(kit.NewServer().On("GET", l.route, kit.Status(status, body)))

			if code := e.Run(t, root(), l.args...); code != want || e.Out.Len() != 0 {
				t.Errorf("%v / %d: exit %d out %q, want %d and no output", l.args, status, code, e.Out.String(), want)

				continue
			}

			if env := e.ErrorEnvelope(t); env["code"] == nil {
				t.Errorf("%v / %d: no error envelope", l.args, status)
			}
		}
	}
}

// Refusal class: a bad --kind (2), a kind without the route (8), a malformed
// id (2) and a wrong argument count (2) make no call.
func TestRefusalsMakeNoCall(t *testing.T) {
	for _, c := range []struct {
		args []string
		want int
	}{
		{[]string{"get", "--kind", "bogus", "p1"}, 2},
		{[]string{"schema", "--kind", "bogus", "p1"}, 2},
		{[]string{"docs", "--kind", "bogus", "p1"}, 2},
		{[]string{"get", "--kind", "proxy-resource", "p1"}, 8},
		{[]string{"docs", "--kind", "proxy-resource", "p1"}, 8},
		{[]string{"docs", "--kind", "agent-provider", "p1"}, 8},
		{[]string{"schema", "p/1"}, 2},
		{[]string{"docs", "../p1"}, 2},
		{[]string{"schema", "--kind", "proxy-resource", "r#1"}, 2},
		{[]string{"get"}, 2},
		{[]string{"schema", "a", "b"}, 2},
		{[]string{"list", "extra"}, 2},
	} {
		e, root := newEnv(server())

		if code := e.Run(t, root(), c.args...); code != c.want || len(e.Calls()) != 0 || e.Out.Len() != 0 {
			t.Errorf("%v: exit %d calls %v, want %d and no call", c.args, code, e.Calls(), c.want)
		}
	}
}

// A plugin without a schema (204, e.g. key-less on 4.14.3) prints {} and a
// note; -q keeps both streams quiet.
func TestSchemaWithoutContentPrintsAnEmptyObject(t *testing.T) {
	srv := kit.NewServer().On("GET", kit.OrgG+"/plugins/policies/key-less/schema", kit.Status(204, ""))
	e, root := newEnv(srv)

	if code := e.Run(t, root(), "schema", "key-less"); code != 0 || strings.TrimSpace(e.Out.String()) != "{}" ||
		!strings.Contains(e.Err.String(), "plugin key-less has no configuration schema") {
		t.Fatalf("exit %d out %q err %q", code, e.Out.String(), e.Err.String())
	}

	e2, root2 := newEnv(srv)
	e2.F.Quiet = true

	if code := e2.Run(t, root2(), "schema", "key-less"); code != 0 || e2.Out.Len() != 0 || e2.Err.Len() != 0 {
		t.Fatalf("-q: exit %d out %q err %q", code, e2.Out.String(), e2.Err.String())
	}
}

// A plugin without a page (204, e.g. mtls) prints nothing in text, an empty
// documentation in json, and a note on stderr in both.
func TestDocsWithoutContent(t *testing.T) {
	srv := kit.NewServer().On("GET", kit.OrgG+"/plugins/policies/mtls/documentation", kit.Status(204, ""))

	e, root := newEnv(srv)
	e.F.OutputFormat = "table"

	if code := e.Run(t, root(), "docs", "mtls"); code != 0 || e.Out.Len() != 0 || !strings.Contains(e.Err.String(), "no documentation page") {
		t.Fatalf("text: exit %d out %q err %q", code, e.Out.String(), e.Err.String())
	}

	e2, root2 := newEnv(srv)

	var d Docs
	if code := e2.Run(t, root2(), "docs", "mtls"); code != 0 || json.Unmarshal(e2.Out.Bytes(), &d) != nil ||
		d.Documentation != "" || d.ID != "mtls" || !strings.Contains(e2.Err.String(), "no documentation page") {
		t.Fatalf("json: exit %d out %q err %q", code, e2.Out.String(), e2.Err.String())
	}
}

// Text docs normalise CRLF and -q prints nothing.
func TestDocsTextCRLFAndQuiet(t *testing.T) {
	srv := kit.NewServer().On("GET", kit.OrgG+"/plugins/policies/p1/documentation", kit.OK("# T\r\nline\r\n"))

	e, root := newEnv(srv)
	e.F.OutputFormat = "table"

	if code := e.Run(t, root(), "docs", "p1"); code != 0 || e.Out.String() != "# T\nline\n\n" {
		t.Fatalf("exit %d out %q", code, e.Out.String())
	}

	e2, root2 := newEnv(srv)
	e2.F.OutputFormat = "table"
	e2.F.Quiet = true

	if code := e2.Run(t, root2(), "docs", "p1"); code != 0 || e2.Out.Len() != 0 {
		t.Fatalf("-q: exit %d out %q", code, e2.Out.String())
	}
}

// R8: the leaves mark the third-party text they print.
func TestReadsMarkTheirUntrustedFields(t *testing.T) {
	_, root := newEnv(server())
	want := map[string]string{
		"list": "name,description", "get": "name,description", "docs": "documentation",
		"schema": "title,description,properties,definitions",
	}

	for _, c := range root().Commands() {
		if got := c.Annotations[cmdmeta.KeyUntrustedOutputFields]; got != want[c.Name()] {
			t.Errorf("%s: untrustedOutputFields %q, want %q", c.Name(), got, want[c.Name()])
		}
	}
}

// Help class: each leaf's --kind usage names exactly the kinds of its enum,
// so an agent reading the usage does not pick a kind the leaf refuses.
func TestKindUsageNamesOnlyTheLeafKinds(t *testing.T) {
	_, root := newEnv(server())
	all := []string{"policy", "resource", "agent-provider", "proxy-resource"}

	for _, c := range root().Commands() {
		fl := c.Flags().Lookup("kind")
		if fl == nil {
			t.Fatalf("%s: no --kind flag", c.Name())
		}

		enum := fl.Annotations[cmdmeta.FlagEnumKey]
		if len(enum) == 0 {
			t.Fatalf("%s: --kind has no enum", c.Name())
		}

		for _, k := range all {
			named := strings.Contains(fl.Usage, k)
			allowed := false

			for _, e := range enum {
				allowed = allowed || e == k
			}

			if named != allowed {
				t.Errorf("%s: --kind usage %q names %s: %v, enum holds it: %v", c.Name(), fl.Usage, k, named, allowed)
			}
		}
	}
}
