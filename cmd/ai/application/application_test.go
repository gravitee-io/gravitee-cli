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

package application_test

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/cmd/ai/application"
	"gravitee.io/gctl/internal/aiop/aioptest"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

func TestListIsOneGetOfABareArray(t *testing.T) {
	srv := aioptest.New().JSON("GET", aioptest.AIMBase+"/applications",
		`[{"id":"app1","name":"one","ownerName":"o"},{"id":"bad id","name":"two","ownerName":"o"}]`)

	r := aioptest.Run(t, srv, "application", "list", "-o", "json")
	if r.Err != nil {
		t.Fatal(r.Err)
	}

	if c := srv.Calls(); len(c) != 1 || c[0] != "GET "+aioptest.AIMBase+"/applications" {
		t.Fatalf("calls %v", c)
	}

	env := aioptest.DecodeJSON(t, r)
	if data, _ := env["data"].([]any); len(data) != 2 || env["truncated"] != false {
		t.Fatalf("envelope %v", env)
	}

	ids := aioptest.Run(t, srv, "application", "list", "-o", "id")
	if ids.Stdout != "app1\n" || !strings.Contains(ids.Stderr, "unsafe id") {
		t.Fatalf("-o id: %q %q", ids.Stdout, ids.Stderr)
	}

	tbl := aioptest.Run(t, srv, "application", "list")
	if !strings.Contains(tbl.Stdout, "OWNER") || !strings.Contains(tbl.Stdout, "one") {
		t.Fatalf("table %q", tbl.Stdout)
	}
}

func TestListErrorsMapToExitCodes(t *testing.T) {
	for status, code := range map[int]int{401: 3, 403: 4, 404: 5, 503: 9} {
		srv := aioptest.New().Status("GET", aioptest.AIMBase+"/applications", status, `{"message":"x","http_status":`+strconv.Itoa(status)+`}`)
		if r := aioptest.Run(t, srv, "application", "list", "-o", "json"); r.Code != code || r.Stdout != "" {
			t.Errorf("%d: exit %d, stdout %q", status, r.Code, r.Stdout)
		}
	}
}

// Output and refusal classes (wp11 completion r1 fixer, F1): json and yaml
// carry the same data; an argument or an unknown flag is exit 2 before any
// call; list is a read leaf.
func TestListOutputsAndUsage(t *testing.T) {
	srv := aioptest.New().JSON("GET", aioptest.AIMBase+"/applications", `[{"id":"app1","name":"one","ownerName":"o"}]`)

	js := aioptest.Run(t, srv, "application", "list", "-o", "json")
	ym := aioptest.Run(t, srv, "application", "list", "-o", "yaml")

	var fromJSON, fromYAML any
	if json.Unmarshal([]byte(js.Stdout), &fromJSON) != nil || yaml.Unmarshal([]byte(ym.Stdout), &fromYAML) != nil {
		t.Fatalf("decode: %s / %s", js.Stdout, ym.Stdout)
	}

	b1, _ := json.Marshal(fromJSON)
	b2, _ := json.Marshal(fromYAML)

	if string(b1) != string(b2) {
		t.Fatalf("json and yaml differ:\n%s\n%s", b1, b2)
	}

	for _, args := range [][]string{{"application", "list", "app1"}, {"application", "list", "--nope"}} {
		srv := aioptest.New()
		if r := aioptest.Run(t, srv, args...); r.Code != 2 || len(srv.Calls()) != 0 {
			t.Errorf("%v: exit %d, calls %v", args, r.Code, srv.Calls())
		}
	}

	cmd, _, err := application.NewApplicationCmd(&factory.Factory{}).Find([]string{"list"})
	if err != nil || cmdmeta.Tier(cmd) != cmdmeta.TierRead {
		t.Fatalf("tier %s, %v", cmdmeta.Tier(cmd), err)
	}
}
