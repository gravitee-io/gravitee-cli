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

package esm_test

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/observe/leaf/leaftest"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

const emptyList = `{"data":[],"pagination":{"totalCount":0}}`

// plainConn is a stored connection without credentials; connFile is the
// create file whose writable fields equal it.
const (
	plainConn = `{"id":"c1","name":"dr-conn","crossId":"dr-conn","target":{"type":"DIRECT_BROKER","bootstrapServers":"broker.example.com:9092"},
"security":{"protocol":"PLAINTEXT"},"groups":[]}`
	connFile = `{"name":"dr-conn","target":{"type":"DIRECT_BROKER","bootstrapServers":"broker.example.com:9092"},
"security":{"protocol":"PLAINTEXT"},"groups":[]}`
	saslFile = `{"name":"dr-conn","target":{"type":"DIRECT_BROKER","bootstrapServers":"broker.example.com:9092"},
"security":{"protocol":"SASL_PLAINTEXT","sasl":{"mechanism":{"type":"PLAIN","username":"svc"}}},"groups":[]}`
)

func listOf(items ...string) string {
	return `{"data":[` + strings.Join(items, ",") + `],"pagination":{"totalCount":` + strconv.Itoa(len(items)) + `}}`
}

// The server refuses a second connection with a name (409, spike
// WP12-C2-1): create reads first, so a re-run of the same file sends
// nothing and other values are a conflict before any POST.
func TestConnectionCreateIsIdempotent(t *testing.T) {
	routesOf := func(stored string) *leaftest.Server {
		return leaftest.New(leaftest.R("GET", `connections\?`, listOf(stored)), leaftest.R("GET", "connections/c1$", stored), leaftest.R("POST", ".", stored))
	}
	routes := func() *leaftest.Server { return routesOf(plainConn) }

	// The list search is sent with the name and every page is read.
	s := routes()

	r := leaftest.Run(t, s, "", false, "esm", "connection", "create", "-f", file(t, connFile), "-o", "json")
	if r.Err != nil {
		t.Fatalf("same file: %v %s", r.Err, r.Stderr)
	}

	if out := leaftest.JSON(t, r); out["status"] != "exists" || out["id"] != "c1" || len(s.Mutating()) != 0 {
		t.Fatalf("same file: %v, mutating %v", out, s.Mutating())
	}

	if got := s.Strings(); len(got) != 2 || !strings.Contains(got[0], "/connections?") || !strings.Contains(got[0], "q=dr-conn") || got[1] != "GET "+esm+"/connections/c1" {
		t.Fatalf("calls %v", got)
	}

	// --dry-run of the same file: the plan says nothing would be sent.
	s = routes()
	if r = leaftest.Run(t, s, "", false, "esm", "connection", "create", "-f", file(t, connFile), "--dry-run", "-o", "json"); r.Err != nil || len(s.Mutating()) != 0 ||
		!strings.Contains(r.Stdout, "nothing would be sent") {
		t.Fatalf("dry-run: %v, mutating %v, %s", r.Err, s.Mutating(), r.Stdout)
	}
}

// A conflicting create (other values, a secret) is exit 6 before any POST;
// a near match of the search is no conflict; a list failure stops early.
func TestConnectionCreateConflicts(t *testing.T) {
	routesOf := func(stored string) *leaftest.Server {
		return leaftest.New(leaftest.R("GET", `connections\?`, listOf(stored)), leaftest.R("GET", "connections/c1$", stored), leaftest.R("POST", ".", stored))
	}

	// Other values, or a secret that can never be compared (sent now, or
	// stored by a SASL mechanism): exit 6, no POST.
	other := strings.Replace(connFile, "broker.example.com", "other.example.com", 1)
	for name, c := range map[string]struct{ stored, body, stdin string }{
		"other target":  {plainConn, other, ""},
		"secret sent":   {conn, saslFile, "pw-0123456789\n"},
		"secret stored": {conn, saslFile, ""},
	} {
		s := routesOf(c.stored)

		args := []string{"esm", "connection", "create", "-f", file(t, c.body)}
		if c.stdin != "" {
			args = append(args, "--secret-stdin")
		}

		r := leaftest.Run(t, s, c.stdin, false, args...)
		if r.Code() != 6 || len(s.Mutating()) != 0 || !strings.Contains(r.Stderr, "connection update c1") {
			t.Errorf("%s: exit %d, mutating %v, %s", name, r.Code(), s.Mutating(), r.Stderr)
		}
	}

	// A near match of the search (another name) is no conflict: one POST.
	near := strings.Replace(conn, `"name":"dr-conn"`, `"name":"dr-conn-2"`, 1)
	s := leaftest.New(leaftest.R("GET", `connections\?`, listOf(near)), leaftest.R("POST", "connections$", plainConn), leaftest.R("GET", "connections/c1$", plainConn))

	if r := leaftest.Run(t, s, "", false, "esm", "connection", "create", "-f", file(t, connFile), "-o", "json"); r.Err != nil || len(s.Mutating()) != 1 ||
		leaftest.JSON(t, r)["status"] != "created" {
		t.Fatalf("near match: %v, mutating %v", r.Err, s.Mutating())
	}

	// A list failure stops before any POST.
	s = leaftest.New(leaftest.E("GET", `connections\?`, 403, `{"message":"forbidden"}`), leaftest.R("POST", ".", conn))
	if r := leaftest.Run(t, s, "", false, "esm", "connection", "create", "-f", file(t, connFile)); r.Code() != 4 || len(s.Mutating()) != 0 {
		t.Fatalf("list failure: exit %d, mutating %v", r.Code(), s.Mutating())
	}
}

// Against the routing fake (which, like the server, answers a duplicate
// name with 409): create → same file again "exists" with no POST →
// delete → delete again exit 5 with no DELETE.
func TestConnectionCreateAndDeleteAgainstTheFake(t *testing.T) {
	fake := gammafake.New(t)
	c := client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken})
	body := file(t, `{"name":"dr-conn","target":{"type":"DIRECT_BROKER","bootstrapServers":"broker.example.com:9092"},"security":{"protocol":"PLAINTEXT"}}`)

	r := leaftest.Run(t, c, "", false, "esm", "connection", "create", "-f", body, "-o", "json")
	out := leaftest.JSON(t, r)

	id, _ := out["id"].(string)
	if r.Err != nil || out["status"] != "created" || id == "" {
		t.Fatalf("create: %v %v", r.Err, out)
	}

	r = leaftest.Run(t, c, "", false, "esm", "connection", "create", "-f", body, "-o", "json")
	if r.Err != nil || leaftest.JSON(t, r)["status"] != "exists" || countMethod(fake, http.MethodPost) != 1 {
		t.Fatalf("second create: %v %s, POSTs %d", r.Err, r.Stdout, countMethod(fake, http.MethodPost))
	}

	r = leaftest.Run(t, c, "", false, "esm", "connection", "delete", id, "--dry-run", "-o", "json")
	token, _ := leaftest.JSON(t, r)["confirmToken"].(string)

	if r = leaftest.Run(t, c, "", false, "esm", "connection", "delete", id, "--confirm", token, "-o", "json"); r.Err != nil || leaftest.JSON(t, r)["status"] != "deleted" {
		t.Fatalf("delete: %v %s", r.Err, r.Stderr)
	}

	if r = leaftest.Run(t, c, "", false, "esm", "connection", "delete", id, "--confirm", token); r.Code() != 5 || countMethod(fake, http.MethodDelete) != 1 {
		t.Fatalf("second delete: exit %d, DELETEs %d", r.Code(), countMethod(fake, http.MethodDelete))
	}
}

func countMethod(fake *gammafake.Server, method string) int {
	n := 0

	for _, req := range fake.MutatingRequests() {
		if req.Method == method {
			n++
		}
	}

	return n
}
