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

// Package mcpclitest is the command-test harness of the mcp groups: a
// routed fake server behind a RecordingClient, a factory wired to it, and
// helpers to run a leaf, confirm a plan and read the exit code. Tests only.
package mcpclitest

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/testutil"
)

// Path bases of the test context (org and env DEFAULT).
const (
	AIM = "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim"
	V2  = "/management/v2/organizations/DEFAULT/environments/DEFAULT"
)

type answer struct {
	err  error
	body string
}

type route struct {
	re      *regexp.Regexp
	method  string
	answers []answer
	n       int
}

// Server routes requests by method and a regexp on the path (query
// included). Each route answers its responses in order; the last repeats.
type Server struct {
	Rec    *client.RecordingClient
	mu     sync.Mutex
	routes []*route
	Bodies map[string][]any
}

// New starts an empty server.
func New() *Server {
	s := &Server{Bodies: map[string][]any{}}
	s.Rec = client.NewRecordingClient(&client.FakeClient{
		GetFunc:  func(p string) ([]byte, error) { return s.answer("GET", p, nil) },
		PostFunc: func(p string, b any) ([]byte, error) { return s.answer("POST", p, b) },
		PutFunc:  func(p string, b any) ([]byte, error) { return s.answer("PUT", p, b) },
		DeleteFunc: func(p string) error {
			_, err := s.answer("DELETE", p, nil)

			return err
		},
	})

	return s
}

// On adds answers for METHOD and a path regexp (anchored at the end). An
// answer "!404" (any status) is an HTTP error with an empty body.
func (s *Server) On(method, pathRE string, bodies ...string) *Server {
	r := &route{method: method, re: regexp.MustCompile("^" + pathRE + `(\?.*)?$`)}
	for _, b := range bodies {
		if code, err := strconv.Atoi(strings.TrimPrefix(b, "!")); strings.HasPrefix(b, "!") && err == nil {
			r.answers = append(r.answers, answer{err: client.MapHTTPError(code, nil)})

			continue
		}

		r.answers = append(r.answers, answer{body: b})
	}

	s.mu.Lock()
	s.routes = append(s.routes, r)
	s.mu.Unlock()

	return s
}

// Fail makes METHOD on the path answer an HTTP error.
func (s *Server) Fail(method, pathRE string, status int, body string) *Server {
	r := &route{method: method, re: regexp.MustCompile("^" + pathRE + `(\?.*)?$`),
		answers: []answer{{err: client.MapHTTPError(status, []byte(body))}}}

	s.mu.Lock()
	s.routes = append(s.routes, r)
	s.mu.Unlock()

	return s
}

func (s *Server) answer(method, path string, body any) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if body != nil {
		s.Bodies[method+" "+strings.SplitN(path, "?", 2)[0]] = append(s.Bodies[method+" "+strings.SplitN(path, "?", 2)[0]], body)
	}

	for i := len(s.routes) - 1; i >= 0; i-- {
		r := s.routes[i]
		if r.method != method || !r.re.MatchString(path) {
			continue
		}

		a := r.answers[min(r.n, len(r.answers)-1)]
		r.n++

		if a.err != nil {
			return nil, a.err
		}

		return []byte(a.body), nil
	}

	return nil, client.MapHTTPError(404, []byte(`{"message":"no fake route"}`))
}

// Body returns the last body sent with METHOD to the exact path, decoded.
func (s *Server) Body(t *testing.T, method, path string) map[string]any {
	t.Helper()

	s.mu.Lock()
	bodies := s.Bodies[method+" "+path]
	s.mu.Unlock()

	if len(bodies) == 0 {
		t.Fatalf("no body sent with %s %s", method, path)
	}

	raw, err := json.Marshal(bodies[len(bodies)-1])
	if err != nil {
		t.Fatal(err)
	}

	m := map[string]any{}
	_ = json.Unmarshal(raw, &m)

	return m
}

// Calls returns "METHOD path[?query]" for every call.
func (s *Server) Calls() []string {
	var out []string
	for _, c := range s.Rec.Calls() {
		out = append(out, c.String())
	}

	return out
}

// Mutating returns the non-GET calls.
func (s *Server) Mutating() []string {
	var out []string
	for _, c := range s.Rec.MutatingCalls() {
		out = append(out, c.String())
	}

	return out
}

// Env is one test run's factory and streams.
type Env struct {
	F   *factory.Factory
	Out *bytes.Buffer
	Err *bytes.Buffer
	In  *bytes.Buffer
}

// Factory builds a factory over the server, in the given output format.
func (s *Server) Factory(format string) *Env {
	out, errb, in := &bytes.Buffer{}, &bytes.Buffer{}, &bytes.Buffer{}

	return &Env{Out: out, Err: errb, In: in, F: &factory.Factory{
		Resolved: &config.ResolvedContext{Name: "test", URL: "https://apim.example.com", Token: "t",
			Org: "DEFAULT", Env: "DEFAULT"},
		Client:       s.Rec,
		IOStreams:    factory.IOStreams{Out: out, Err: errb, In: in},
		OutputFormat: format,
		Version:      "test",
	}}
}

// Run executes args against a fresh group built by mk.
func (e *Env) Run(mk func(*factory.Factory) *cobra.Command, args ...string) error {
	return testutil.Execute(mk(e.F), args...)
}

// Code is the exit code of an error (0 for nil).
func Code(err error) int {
	if err == nil {
		return 0
	}

	return int(clierr.Classify(err).Code)
}

// Token runs args with --dry-run -o json and returns the confirm token.
func Token(t *testing.T, s *Server, mk func(*factory.Factory) *cobra.Command, args ...string) string {
	t.Helper()

	e := s.Factory("json")
	if err := e.Run(mk, append(args, "--dry-run")...); err != nil {
		t.Fatalf("dry run: %v", err)
	}

	var plan aicmd.Plan
	if err := json.Unmarshal(e.Out.Bytes(), &plan); err != nil || plan.ConfirmToken == "" {
		t.Fatalf("dry run printed no plan: %s", e.Out.String())
	}

	return plan.ConfirmToken
}

// Plan runs args with --dry-run -o json and returns the plan.
func Plan(t *testing.T, s *Server, mk func(*factory.Factory) *cobra.Command, args ...string) aicmd.Plan {
	t.Helper()

	e := s.Factory("json")
	if err := e.Run(mk, append(args, "--dry-run")...); err != nil {
		t.Fatalf("dry run: %v", err)
	}

	var plan aicmd.Plan
	if err := json.Unmarshal(e.Out.Bytes(), &plan); err != nil {
		t.Fatalf("dry run printed no plan: %s", e.Out.String())
	}

	return plan
}

// Action decodes an action result printed with -o json.
func Action(t *testing.T, e *Env) map[string]any {
	t.Helper()

	m := map[string]any{}
	if err := json.Unmarshal(e.Out.Bytes(), &m); err != nil {
		t.Fatalf("stdout is not one JSON document: %q", e.Out.String())
	}

	return m
}

// WantCalls requires exactly this call sequence.
func WantCalls(t *testing.T, s *Server, want ...string) {
	t.Helper()

	got := s.Calls()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls differ\n--- want\n%s\n--- got\n%s", strings.Join(want, "\n"), strings.Join(got, "\n"))
	}
}

// Reset forgets the recorded calls (not the routes).
func (s *Server) Reset() {
	s.Rec.Reset()
}

// Len is the length of a decoded JSON array (0 for anything else).
func Len(v any) int {
	a, ok := v.([]any)
	if !ok {
		return 0
	}

	return len(a)
}
