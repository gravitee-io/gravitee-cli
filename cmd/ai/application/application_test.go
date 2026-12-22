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
	"gravitee.io/gctl/internal/clierr"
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

// Output and refusal classes: json and
// yaml carry the same data; an argument or an unknown flag is exit 2
// before any call; list is a read leaf.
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

const v1Apps = "/management/organizations/DEFAULT/environments/DEFAULT/applications"

func appsServer(existing string) (*aioptest.Server, *[]string) {
	var bodies []string

	srv := aioptest.New().
		JSON("GET", v1Apps+`/_paged\?.*`, `{"data":[`+existing+`],"page":{"current":1,"per_page":100,"total_pages":1,"total_elements":1}}`).
		Handle("POST", v1Apps, func(_ string, body []byte) (int, string) {
			bodies = append(bodies, string(body))

			var b struct {
				Name string `json:"name"`
			}

			_ = json.Unmarshal(body, &b)

			return 201, `{"id":"a1b2c3d4-0000-4000-8000-000000000001","name":"` + b.Name + `","description":"d"}`
		})

	return srv, &bodies
}

// create plans one POST (a write: the token confirms the planned body),
// defaults the description to the name, and reads the created name back.
func TestCreatePlansConfirmsAndCreates(t *testing.T) {
	srv, bodies := appsServer(`{"id":"other","name":"team-assistant-2","description":"x"}`)

	dry := aioptest.Run(t, srv, "application", "create", "--name", "team-assistant", "--dry-run", "-o", "json")
	if dry.Err != nil || len(*bodies) != 0 || !strings.Contains(dry.Stdout, "{V1}/applications") {
		t.Fatalf("dry run: %v %s %v", dry.Err, dry.Stdout, *bodies)
	}

	var plan struct {
		ConfirmToken string `json:"confirmToken"`
	}

	if err := json.Unmarshal([]byte(dry.Stdout), &plan); err != nil || plan.ConfirmToken == "" {
		t.Fatalf("dry-run plan: %v %s", err, dry.Stdout)
	}

	r := aioptest.Run(t, srv, "application", "create", "--name", "team-assistant", "--confirm", plan.ConfirmToken, "-o", "json")
	if r.Err != nil {
		t.Fatal(r.Err)
	}

	res := aioptest.DecodeJSON(t, r)
	if res["status"] != "created" || res["id"] != "a1b2c3d4-0000-4000-8000-000000000001" {
		t.Fatalf("result %v", res)
	}

	if len(*bodies) != 1 || !strings.Contains((*bodies)[0], `"description":"team-assistant"`) {
		t.Fatalf("body %v", *bodies)
	}
}

// An active application with the exact name: nothing is sent, its id is
// printed; another --description for it is exit 6; two with the name is
// exit 6; an empty --name or --description is exit 2 before any call.
func TestCreateIsIdempotentByName(t *testing.T) {
	srv, bodies := appsServer(`{"id":"existing-id","name":"team-assistant","description":"Team assistant"}`)

	r := aioptest.Run(t, srv, "application", "create", "--name", "team-assistant", "-o", "json")
	if res := aioptest.DecodeJSON(t, r); res["status"] != "unchanged" || res["id"] != "existing-id" || len(*bodies) != 0 {
		t.Fatalf("result %v, posts %v", res, *bodies)
	}

	r = aioptest.Run(t, srv, "application", "create", "--name", "team-assistant", "--description", "Team assistant", "-o", "json")
	if res := aioptest.DecodeJSON(t, r); res["status"] != "unchanged" {
		t.Fatalf("same description: %v", res)
	}

	if r = aioptest.Run(t, srv, "application", "create", "--name", "team-assistant", "--description", "other"); r.Code != 6 {
		t.Fatalf("other description: exit %d", r.Code)
	}

	dup, _ := appsServer(`{"id":"x1","name":"team-assistant"},{"id":"x2","name":"team-assistant"}`)
	if r = aioptest.Run(t, dup, "application", "create", "--name", "team-assistant"); r.Code != 6 {
		t.Fatalf("two with the name: exit %d", r.Code)
	}

	for _, args := range [][]string{{"--name", " "}, {"--name", "a", "--description", ""}, {"--name", "a", "extra"}} {
		empty := aioptest.New()
		if r = aioptest.Run(t, empty, append([]string{"application", "create"}, args...)...); r.Code != 2 || len(empty.Calls()) != 0 {
			t.Fatalf("%v: exit %d, calls %v", args, r.Code, empty.Calls())
		}
	}

	cmd, _, err := application.NewApplicationCmd(&factory.Factory{}).Find([]string{"create"})
	if err != nil || cmdmeta.Tier(cmd) != cmdmeta.TierWrite {
		t.Fatalf("tier %s, %v", cmdmeta.Tier(cmd), err)
	}
}

// MongoDB down: the management API answers the write 400 with the driver's
// timeout. gctl reports a transient, retryable failure (exit 9), not an
// invalid request (exit 7).
func TestCreateDatastoreOutageIsTransient(t *testing.T) {
	srv := aioptest.New().
		JSON("GET", v1Apps+`/_paged\?.*`, `{"data":[],"page":{"current":1,"per_page":100,"total_pages":0,"total_elements":0}}`).
		Status("POST", v1Apps, 400, `{"message":"Timed out after 30000 ms while waiting to connect. Client view of cluster state is `+
			`{type=UNKNOWN, servers=[{address=mongodb:27017, exception={com.mongodb.MongoSocketOpenException: Exception opening socket}}]","http_status":400}`)

	r := aioptest.Run(t, srv, "application", "create", "--name", "team-assistant", "-o", "json")

	if r.Code != 9 || !clierr.Classify(r.Err).Retryable() {
		t.Fatalf("exit %d, err %v", r.Code, r.Err)
	}
}
