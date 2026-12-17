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

package status

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	kit "gravitee.io/gctl/internal/aileaf/aileaftest"
	"gravitee.io/gctl/internal/cmdmeta"
)

func norm(v any) any {
	b, _ := json.Marshal(v)

	var out any
	_ = json.Unmarshal(b, &out)

	return out
}

// Output class: json and yaml carry equal data, -o id prints the ids in the
// sorted order, the table has its header and -q prints nothing.
func TestStatusOutputFormats(t *testing.T) {
	run := func(format string, quiet bool) string {
		e, root := newEnv(server())
		e.F.OutputFormat = format
		e.F.Quiet = quiet

		if code := e.Run(t, root()); code != 0 {
			t.Fatalf("-o %s: exit %d", format, code)
		}

		return e.Out.String()
	}

	var fromJSON, fromYAML any
	if json.Unmarshal([]byte(run("json", false)), &fromJSON) != nil || yaml.Unmarshal([]byte(run("yaml", false)), &fromYAML) != nil {
		t.Fatal("json or yaml does not decode")
	}

	if !reflect.DeepEqual(norm(fromJSON), norm(fromYAML)) {
		t.Fatalf("json and yaml differ:\n%v\n%v", fromJSON, fromYAML)
	}

	if got := run("id", false); got != "l1\na1\nm1\n" {
		t.Fatalf("-o id = %q", got)
	}

	if got := run("table", false); !strings.HasPrefix(got, "NAME") || !strings.Contains(got, "DEPLOYMENT") {
		t.Fatalf("table = %q", got)
	}

	if got := run("table", true); got != "" {
		t.Fatalf("-q table = %q", got)
	}
}

// Errors class: a v2 list error keeps its exit code with the envelope and no
// deployable read; a deployable 401/403 stops the command with its code.
func TestStatusKeepsServerErrorCodes(t *testing.T) {
	for status, want := range map[int]int{401: 3, 403: 4, 500: 9} {
		e, root := newEnv(kit.NewServer().On("GET", kit.V2+"/apis", kit.Status(status, `{"message":"synthetic"}`)))

		if code := e.Run(t, root()); code != want || e.Out.Len() != 0 || len(e.Calls()) != 1 {
			t.Errorf("list %d: exit %d calls %v, want %d after one call", status, code, e.Calls(), want)
		}

		if env := e.ErrorEnvelope(t); env["code"] == nil {
			t.Errorf("list %d: no error envelope", status)
		}
	}

	for status, want := range map[int]int{401: 3, 403: 4} {
		// A fresh server: kit.Server.On appends replies to a route.
		srv := kit.NewServer().
			On("GET", kit.V2+"/apis", kit.OK(apis)).
			On("GET", kit.AIM+"/deployable/m1/general", kit.OK(`{"deploymentState":"DEPLOYED"}`)).
			On("GET", kit.AIM+"/deployable/l1/general", kit.Status(status, `{"message":"synthetic"}`)).
			On("GET", kit.AIM+"/deployable/a1/general", kit.OK(`{"deploymentState":"DEPLOYED"}`))
		e, root := newEnv(srv)

		if code := e.Run(t, root()); code != want || e.Out.Len() != 0 {
			t.Errorf("deployable %d: exit %d, want %d and no output", status, code, want)
		}
	}
}

// Refusal class: an argument or a bad --type makes no call.
func TestStatusRefusalsMakeNoCall(t *testing.T) {
	for _, args := range [][]string{{"extra"}, {"--type", "proxy"}, {"--type", "llm,bogus"}} {
		e, root := newEnv(server())

		if code := e.Run(t, root(), args...); code != 2 || len(e.Calls()) != 0 {
			t.Errorf("%v: exit %d calls %v, want 2 and no call", args, code, e.Calls())
		}
	}
}

// No AI API: an empty data list, exit 0 even with --exit-code; -q
// --exit-code on an undeployed API exits 10 and prints nothing.
func TestStatusEmptyAndQuietExitCode(t *testing.T) {
	empty := kit.NewServer().On("GET", kit.V2+"/apis", kit.OK(`{"data":[],"pagination":{"page":1,"perPage":100,"totalCount":0}}`))
	e, root := newEnv(empty)

	if code := e.Run(t, root(), "--exit-code"); code != 0 {
		t.Fatalf("empty: exit %d", code)
	}

	if data, ok := e.JSON(t)["data"].([]any); !ok || len(data) != 0 {
		t.Fatalf("empty: data = %v", e.JSON(t)["data"])
	}

	e2, root2 := newEnv(server())
	e2.F.Quiet = true

	if code := e2.Run(t, root2(), "--exit-code"); code != 10 || e2.Out.Len() != 0 {
		t.Fatalf("-q --exit-code: exit %d out %q", code, e2.Out.String())
	}
}

// Case-insensitive --type values (LLM) select the same APIs as lower case.
func TestStatusTypeIsCaseInsensitive(t *testing.T) {
	e, root := newEnv(server())

	if code := e.Run(t, root(), "--type", "LLM"); code != 0 || strings.Join(ids(t, e), ",") != "l1:DEPLOYED" {
		t.Fatalf("exit %d items %v", code, ids(t, e))
	}
}

// R8: status marks the API name as third-party text.
func TestStatusMarksTheAPINameUntrusted(t *testing.T) {
	_, root := newEnv(server())
	if got := root().Annotations[cmdmeta.KeyUntrustedOutputFields]; got != "name" {
		t.Fatalf("untrustedOutputFields = %q", got)
	}
}
