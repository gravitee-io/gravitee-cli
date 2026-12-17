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

// Package apimtest is a scripted route fake for gctl apim command tests: it
// answers "METHOD path" from a map, in turn when a route has several
// replies, records every call and write body, and fails unknown routes.
package apimtest

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/testutil"
)

// Reply is one canned answer; Status >= 400 answers an APIError.
type Reply struct {
	Body   string
	Status int
}

// OK is a single 200 reply.
func OK(body string) []Reply { return []Reply{{Body: body}} }

// Fail is a single error reply.
func Fail(status int, body string) []Reply { return []Reply{{Status: status, Body: body}} }

// Fake is the scripted server.
type Fake struct {
	routes map[string][]Reply
	Bodies map[string][]byte
	Calls  []string
	mu     sync.Mutex
}

// New returns the fake and a FakeClient bound to it.
func New(routes map[string][]Reply) (*Fake, *client.FakeClient) {
	if routes == nil {
		routes = map[string][]Reply{}
	}

	r := &Fake{routes: routes, Bodies: map[string][]byte{}}

	return r, &client.FakeClient{
		GetFunc:    func(p string) ([]byte, error) { return r.do("GET", p, nil) },
		PostFunc:   func(p string, b any) ([]byte, error) { return r.do("POST", p, b) },
		PutFunc:    func(p string, b any) ([]byte, error) { return r.do("PUT", p, b) },
		DeleteFunc: func(p string) error { _, err := r.do("DELETE", p, nil); return err },
	}
}

// Context builds a test factory on the fake with the output format set.
func Context(routes map[string][]Reply, format string) (*testutil.TestContext, *Fake) {
	r, fc := New(routes)
	tc := testutil.NewFactory(fc)
	tc.Factory.OutputFormat = format

	return tc, r
}

func (r *Fake) do(method, path string, body any) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	key := method + " " + path
	r.Calls = append(r.Calls, key)

	if body != nil {
		r.Bodies[key], _ = json.Marshal(body)
	}

	rs := r.routes[key]
	if len(rs) == 0 {
		return nil, fmt.Errorf("unexpected call: %s", key)
	}

	rep := rs[0]
	if len(rs) > 1 {
		r.routes[key] = rs[1:]
	}

	if rep.Status >= 400 {
		return nil, &client.APIError{Status: rep.Status, Message: rep.Body, Body: []byte(rep.Body)}
	}

	return []byte(rep.Body), nil
}

// Writes lists the calls other than GET, list searches and path checks.
func (r *Fake) Writes() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	var out []string

	for _, c := range r.Calls {
		if !strings.HasPrefix(c, "GET ") && !strings.Contains(c, "/_search") && !strings.HasSuffix(c, "/_verify/paths") {
			out = append(out, c)
		}
	}

	return out
}

// Exit is the contract exit code of err (0 for nil).
func Exit(err error) int {
	if err == nil {
		return 0
	}

	return clierr.Classify(err).ExitCode()
}

// Page is a management v2 page of the given items.
func Page(items ...string) string {
	return fmt.Sprintf(`{"data":[%s],"pagination":{"page":1,"perPage":10,"pageCount":1,"totalCount":%d,"pageItemsCount":%d}}`,
		strings.Join(items, ","), len(items), len(items))
}

// ConfirmToken reads the confirm token of a JSON dry-run plan.
func ConfirmToken(out []byte) (string, string) {
	var plan struct {
		Tier  string `json:"tier"`
		Token string `json:"confirmToken"`
	}

	_ = json.Unmarshal(out, &plan)

	return plan.Token, plan.Tier
}
