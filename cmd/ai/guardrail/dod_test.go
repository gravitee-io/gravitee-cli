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

package guardrail_test

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/aiop/aioptest"
)

// guardrail apis, create and delete against the unit classes (platform
// completion r1 s3): routes, outputs, errors, refusals and read-back.

const policies = `[{"name":"creds","policy":"guardrail-llm-rule","enabled":true,"configuration":{"action":"BLOCK"}}]`

// withoutQuery drops the query of each recorded call.
func withoutQuery(calls []string) []string {
	out := make([]string, 0, len(calls))
	for _, c := range calls {
		out = append(out, strings.SplitN(c, "?", 2)[0])
	}

	return out
}

func createArgs(t *testing.T) []string {
	return []string{"guardrail", "create", "--name", "guard", "--phase", "REQUEST", "--api-type", "llm-proxy",
		"--policy-file", writeFile(t, "p.json", policies)}
}

// Route class.
func TestGuardrailDoDRoutes(t *testing.T) {
	// apis: one GET of the reach (every page).
	st := newStore("DEPLOYED")
	srv := st.server()

	if r := aioptest.Run(t, srv, "guardrail", "apis", "g1", "-o", "json"); r.Err != nil ||
		!reflect.DeepEqual(withoutQuery(srv.Calls()), []string{"GET " + grP + "/g1/apis"}) {
		t.Fatalf("apis: %v %v", r.Err, srv.Calls())
	}

	// create: list by name, POST, read back; the re-run lists only.
	st = newStore("UNDEPLOYED")
	st.gone = true
	srv = st.server()

	if r := aioptest.Run(t, srv, append(createArgs(t), "-o", "json")...); r.Err != nil ||
		!reflect.DeepEqual(withoutQuery(srv.Calls()), []string{"GET " + grP, "POST " + grP, "GET " + grP + "/g1"}) {
		t.Fatalf("create: %v %v", r.Err, srv.Calls())
	}

	srv = st.server()
	if r := aioptest.Run(t, srv, append(createArgs(t), "-o", "json")...); r.Err != nil ||
		!reflect.DeepEqual(withoutQuery(srv.Calls()), []string{"GET " + grP}) {
		t.Fatalf("create re-run: %v %v", r.Err, srv.Calls())
	}

	// delete (D): plan reads, the confirmed run's reads, DELETE, read-back
	// 404; the re-run is exit 5 with one read.
	st = newStore("UNDEPLOYED")
	srv = st.server()
	refusal := aioptest.Run(t, srv, "guardrail", "delete", "g1")

	r := aioptest.Run(t, srv, "guardrail", "delete", "g1", "--confirm", aioptest.Token(t, refusal), "-o", "json")
	plan := []string{"GET " + grP + "/g1", "GET " + grP + "/g1/apis"}
	want := append(append(append(append([]string{}, plan...), plan...), "DELETE "+grP+"/g1"), "GET "+grP+"/g1")

	if r.Err != nil || !reflect.DeepEqual(withoutQuery(srv.Calls()), want) {
		t.Fatalf("delete: %v\n got %v\nwant %v", r.Err, srv.Calls(), want)
	}

	srv = st.server()
	if again := aioptest.Run(t, srv, "guardrail", "delete", "g1"); again.Code != 5 || len(srv.Mutating()) != 0 {
		t.Fatalf("delete re-run: exit %d, writes %v", again.Code, srv.Mutating())
	}
}

// Tier class: create plans as write, delete as dangerous; delete is
// refused without a token and with a malformed or another leaf's token,
// with reads only.
func TestGuardrailDoDTiers(t *testing.T) {
	st := newStore("UNDEPLOYED")
	st.gone = true

	r := aioptest.Run(t, st.server(), append(createArgs(t), "--dry-run", "-o", "json")...)
	if r.Err != nil || aioptest.DecodeJSON(t, r)["tier"] != "write" {
		t.Fatalf("create dry run: %v %s", r.Err, r.Stdout)
	}

	other := aioptest.Token(t, aioptest.Run(t, unreferenced(newStore("DEPLOYED")).server(), "guardrail", "undeploy", "g1"))

	for extra, code := range map[string]int{"": 2, "not-a-token": 6, other: 6} {
		args := []string{"guardrail", "delete", "g1"}
		if extra != "" {
			args = append(args, "--confirm", extra)
		}

		srv := newStore("UNDEPLOYED").server()
		if r := aioptest.Run(t, srv, args...); r.Code != code || len(srv.Mutating()) != 0 {
			t.Errorf("delete token %q: exit %d (want %d), writes %v", extra, r.Code, code, srv.Mutating())
		}
	}

	if r := aioptest.Run(t, newStore("UNDEPLOYED").server(), "guardrail", "delete", "g1", "--dry-run", "-o", "json"); r.Err != nil ||
		aioptest.DecodeJSON(t, r)["tier"] != "dangerous" || !strings.Contains(r.Stdout, "api-1") {
		t.Fatalf("delete dry run (the plan names the reach): %v %s", r.Err, r.Stdout)
	}
}

// Output class for apis: json and yaml equal, -o id one id per line, the
// table has its header.
func TestGuardrailDoDAPIsOutputs(t *testing.T) {
	st := newStore("DEPLOYED")

	js := aioptest.Run(t, st.server(), "guardrail", "apis", "g1", "-o", "json")
	ym := aioptest.Run(t, st.server(), "guardrail", "apis", "g1", "-o", "yaml")

	var fromJSON, fromYAML any
	if json.Unmarshal([]byte(js.Stdout), &fromJSON) != nil || yaml.Unmarshal([]byte(ym.Stdout), &fromYAML) != nil {
		t.Fatalf("decode: %s / %s", js.Stdout, ym.Stdout)
	}

	a, _ := json.Marshal(fromJSON)
	b, _ := json.Marshal(fromYAML)

	if string(a) != string(b) {
		t.Fatalf("json and yaml differ:\n%s\n%s", a, b)
	}

	if id := aioptest.Run(t, st.server(), "guardrail", "apis", "g1", "-o", "id"); id.Stdout != "api-1\n" {
		t.Fatalf("-o id: %q", id.Stdout)
	}

	if tbl := aioptest.Run(t, st.server(), "guardrail", "apis", "g1"); !strings.Contains(tbl.Stdout, "NAME") || !strings.Contains(tbl.Stdout, "assistant") {
		t.Fatalf("table: %s", tbl.Stdout)
	}
}

// Errors class: the first read answering 401/403/404/500 gives exit
// 3/4/5/9 and no write.
func TestGuardrailDoDErrors(t *testing.T) {
	for name, l := range map[string]struct {
		args  []string
		route string
	}{
		"apis":   {[]string{"guardrail", "apis", "g1"}, grP + `/g1/apis\?.*`},
		"create": {createArgs(t), grP + `\?.*`},
		"delete": {[]string{"guardrail", "delete", "g1"}, grP + "/g1"},
	} {
		for status, code := range map[int]int{401: 3, 403: 4, 404: 5, 500: 9} {
			srv := aioptest.New().Status("GET", l.route, status, `{"message":"x","http_status":`+strconv.Itoa(status)+`}`)

			if r := aioptest.Run(t, srv, l.args...); r.Code != code || len(srv.Mutating()) != 0 {
				t.Errorf("%s on %d: exit %d (want %d), writes %v", name, status, r.Code, code, srv.Mutating())
			}
		}
	}
}

// Refusal class: malformed ids and missing arguments exit 2 with no call.
func TestGuardrailDoDUsageErrorsMakeNoCalls(t *testing.T) {
	for name, args := range map[string][]string{
		"apis no id":       {"guardrail", "apis"},
		"apis bad id":      {"guardrail", "apis", "g/1"},
		"delete bad id":    {"guardrail", "delete", "g?1"},
		"delete two ids":   {"guardrail", "delete", "g1", "g2"},
		"create no policy": {"guardrail", "create", "--name", "x", "--phase", "REQUEST", "--api-type", "llm-proxy"},
		"create bad file":  {"guardrail", "create", "-f", writeFile(t, "b.json", `{"name":"x","unknown":1}`)},
		"create no name":   {"guardrail", "create", "-f", writeFile(t, "n.json", `{"phase":"REQUEST"}`)},
	} {
		srv := newStore("UNDEPLOYED").server()
		if r := aioptest.Run(t, srv, args...); r.Code != 2 || len(srv.Calls()) != 0 {
			t.Errorf("%s: exit %d, calls %v", name, r.Code, srv.Calls())
		}
	}
}

// Read-back class: a create the server stored differently, and a delete
// the server accepted but did not apply, are exit 6.
func TestGuardrailDoDReadBackMismatch(t *testing.T) {
	// The server drops the policies of the created guardrail.
	st := newStore("UNDEPLOYED")
	srv := aioptest.New().
		JSON("GET", grP+`\?.*`, `{"data":[],"pagination":{"totalCount":0}}`).
		Status("POST", grP, 201, `{"id":"g1","name":"guard"}`).
		JSON("GET", grP+"/g1", `{"id":"g1","name":"guard","phase":"REQUEST","apiTypes":["llm-proxy"],"policies":[],"resources":[],"lifecycleState":"UNDEPLOYED","version":1}`)

	if r := aioptest.Run(t, srv, createArgs(t)...); r.Code != 6 || len(srv.Mutating()) != 1 || !strings.Contains(r.Stderr, "read-back mismatch") {
		t.Errorf("create: exit %d, writes %v, stderr %s", r.Code, srv.Mutating(), r.Stderr)
	}

	// The guardrail is still there after the DELETE.
	srv = aioptest.New().Status("DELETE", grP+"/g1", 204, ``)
	srv.Handle("GET", grP+"/g1", func(string, []byte) (int, string) {
		b, _ := json.Marshal(st.g)

		return 200, string(b)
	})
	srv.JSON("GET", grP+`/g1/apis\?.*`, `{"data":[],"pagination":{"totalCount":0}}`)

	refusal := aioptest.Run(t, srv, "guardrail", "delete", "g1")
	if r := aioptest.Run(t, srv, "guardrail", "delete", "g1", "--confirm", aioptest.Token(t, refusal)); r.Code != 6 || len(srv.Mutating()) != 1 {
		t.Errorf("delete: exit %d, writes %v", r.Code, srv.Mutating())
	}
}
