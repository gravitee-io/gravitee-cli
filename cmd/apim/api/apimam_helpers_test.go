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

package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/testutil"
)

const v2 = "/management/v2/environments/DEFAULT"

// reply is one canned answer of the route fake.
type reply struct {
	body   string
	status int
}

func ok(body string) []reply { return []reply{{body: body}} }

// routeFake answers "METHOD path[?query]" from a script; a route with several
// replies answers them in turn and repeats the last. Unknown routes fail the
// call. Bodies of writes are kept for assertions.
type routeFake struct {
	t      *testing.T
	mu     sync.Mutex
	routes map[string][]reply
	calls  []string
	bodies map[string][]byte
}

func newRouteFake(t *testing.T, routes map[string][]reply) (*routeFake, *client.FakeClient) {
	t.Helper()

	r := &routeFake{t: t, routes: routes, bodies: map[string][]byte{}}

	return r, &client.FakeClient{
		GetFunc:    func(p string) ([]byte, error) { return r.do("GET", p, nil) },
		PostFunc:   func(p string, b any) ([]byte, error) { return r.do("POST", p, b) },
		PutFunc:    func(p string, b any) ([]byte, error) { return r.do("PUT", p, b) },
		DeleteFunc: func(p string) error { _, err := r.do("DELETE", p, nil); return err },
	}
}

func (r *routeFake) do(method, path string, body any) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	key := method + " " + path
	r.calls = append(r.calls, key)

	if body != nil {
		r.bodies[key], _ = json.Marshal(body)
	}

	rs, found := r.routes[key]
	if !found || len(rs) == 0 {
		return nil, fmt.Errorf("unexpected call: %s", key)
	}

	rep := rs[0]
	if len(rs) > 1 {
		r.routes[key] = rs[1:]
	}

	if rep.status >= 400 {
		return nil, &client.APIError{Status: rep.status, Message: rep.body, Body: []byte(rep.body)}
	}

	return []byte(rep.body), nil
}

func (r *routeFake) count(prefix string) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	n := 0

	for _, c := range r.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}

	return n
}

func (r *routeFake) mutating() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	var out []string

	for _, c := range r.calls {
		if !strings.HasPrefix(c, "GET ") {
			out = append(out, c)
		}
	}

	return out
}

func page(items ...string) string {
	return fmt.Sprintf(`{"data":[%s],"pagination":{"page":1,"perPage":10,"pageCount":1,"totalCount":%d,"pageItemsCount":%d}}`,
		strings.Join(items, ","), len(items), len(items))
}

func publishEvent(id, number, label string) string {
	props := fmt.Sprintf(`"API_ID":"api-1","USER":"u-1","DEPLOYMENT_NUMBER":"%s"`, number)
	if label != "" {
		props += fmt.Sprintf(`,"DEPLOYMENT_LABEL":%q`, label)
	}

	return fmt.Sprintf(`{"id":%q,"type":"PUBLISH_API","createdAt":"2026-12-01T10:0%s:00Z","initiator":{"id":"u-1","displayName":"admin"},`+
		`"properties":{%s},"payload":"{\"endpoint\":\"SECRET-PAYLOAD\"}"}`, id, number, props)
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}

	return clierr.Classify(err).ExitCode()
}

func newTC(t *testing.T, routes map[string][]reply, format string) (*testutil.TestContext, *routeFake) {
	t.Helper()

	r, fc := newRouteFake(t, routes)
	tc := testutil.NewFactory(fc)
	tc.Factory.OutputFormat = format

	return tc, r
}

func stderrOf(tc *testutil.TestContext) string {
	if b, isBuf := tc.Factory.IOStreams.Err.(interface{ String() string }); isBuf {
		return b.String()
	}

	return ""
}
