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

// Package aileaftest is the test kit of the wp1-discovery commands: a routed
// fake Gamma client (method + path → body or status) under a
// RecordingClient, a factory wired to the real gamma service, and a runner
// that executes one group command and classifies its error.
package aileaftest

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
)

// Base paths of the test context (org DEFAULT, env DEFAULT).
const (
	Gamma = "/gamma/organizations/DEFAULT/environments/DEFAULT"
	AIM   = Gamma + "/modules/aim"
	Edge  = Gamma + "/modules/edge"
	Plat  = Gamma + "/modules/platform/am"
	OrgG  = "/gamma/organizations/DEFAULT"
	V2    = "/management/v2/organizations/DEFAULT/environments/DEFAULT"
)

// Reply is one routed answer: a status (200 when 0) and a body.
type Reply struct {
	Body   string
	Status int
}

// Server routes "METHOD path" (the path without its query) to replies. A
// route may hold several replies, served in order; the last one repeats.
type Server struct {
	routes map[string][]Reply
	served map[string]int
	bodies map[string][]any
	mu     sync.Mutex
}

// NewServer builds an empty server.
func NewServer() *Server {
	return &Server{routes: map[string][]Reply{}, served: map[string]int{}, bodies: map[string][]any{}}
}

// On adds replies for method and path.
func (s *Server) On(method, path string, replies ...Reply) *Server {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.routes[method+" "+path] = append(s.routes[method+" "+path], replies...)

	return s
}

// OK is a 200 reply.
func OK(body string) Reply { return Reply{Body: body, Status: http.StatusOK} }

// Status is an error reply.
func Status(code int, body string) Reply { return Reply{Body: body, Status: code} }

// Bodies returns the request bodies sent to method and path, in order.
func (s *Server) Bodies(method, path string) []any {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]any(nil), s.bodies[method+" "+path]...)
}

func (s *Server) answer(method, path string, body any) ([]byte, error) {
	p, _, _ := strings.Cut(path, "?")
	key := method + " " + p

	s.mu.Lock()
	defer s.mu.Unlock()

	if body != nil {
		s.bodies[key] = append(s.bodies[key], body)
	}

	replies, ok := s.routes[key]
	if !ok {
		return nil, client.MapHTTPError(http.StatusNotFound, []byte(`{"message":"no test route"}`))
	}

	i := min(s.served[key], len(replies)-1)
	s.served[key]++

	r := replies[i]
	if r.Status >= 400 {
		return nil, client.MapHTTPError(r.Status, []byte(r.Body))
	}

	return []byte(r.Body), nil
}

// Get implements client.GraviteeClient.
func (s *Server) Get(path string) ([]byte, error) { return s.answer(http.MethodGet, path, nil) }

// Post implements client.GraviteeClient.
func (s *Server) Post(path string, body any) ([]byte, error) {
	return s.answer(http.MethodPost, path, body)
}

// Put implements client.GraviteeClient.
func (s *Server) Put(path string, body any) ([]byte, error) {
	return s.answer(http.MethodPut, path, body)
}

// Patch implements client.GraviteeClient.
func (s *Server) Patch(path string, body any) ([]byte, error) {
	return s.answer(http.MethodPatch, path, body)
}

// Delete implements client.GraviteeClient.
func (s *Server) Delete(path string) error {
	_, err := s.answer(http.MethodDelete, path, nil)

	return err
}

// Env is one test run's factory, recorder and streams.
type Env struct {
	F      *factory.Factory
	Rec    *client.RecordingClient
	Server *Server
	Out    *bytes.Buffer
	Err    *bytes.Buffer
	In     *bytes.Buffer
}

// New builds a factory over the real gamma service, a RecordingClient and
// srv, with -o json by default.
func New(srv *Server) *Env {
	rec := client.NewRecordingClient(srv)
	out, errOut, in := &bytes.Buffer{}, &bytes.Buffer{}, &bytes.Buffer{}

	f := &factory.Factory{
		Resolved: &config.ResolvedContext{Name: "test", URL: "https://apim.example.com", Token: "tok",
			Org: "DEFAULT", Env: "DEFAULT"},
		Client:       rec,
		IOStreams:    factory.IOStreams{Out: out, Err: errOut, In: in},
		OutputFormat: "json",
		Version:      "test",
	}

	return &Env{F: f, Rec: rec, Server: srv, Out: out, Err: errOut, In: in}
}

// Run executes root with args (the words below root), setting the leaf's
// tier like the ai hook does. It returns the classified exit code.
func (e *Env) Run(t *testing.T, root *cobra.Command, args ...string) int {
	t.Helper()

	t.Cleanup(aicmd.ResetSecrets)

	root.SilenceErrors, root.SilenceUsage = true, true
	root.SetArgs(args)
	root.SetOut(e.Out)
	root.SetErr(e.Err)

	if leaf, _, err := root.Find(args); err == nil {
		e.F.LeafTier = cmdmeta.Tier(leaf)
	}

	_, err := root.ExecuteC()
	if err == nil {
		return 0
	}

	ce := clierr.Classify(err)
	_ = clierr.Render(e.Err, ce, "json")

	return ce.ExitCode()
}

// Calls returns the recorded calls as "METHOD path[?query]".
func (e *Env) Calls() []string {
	var out []string

	for _, c := range e.Rec.Calls() {
		out = append(out, c.String())
	}

	return out
}

// Mutating returns the recorded non-GET calls.
func (e *Env) Mutating() []string {
	var out []string

	for _, c := range e.Rec.MutatingCalls() {
		out = append(out, c.String())
	}

	return out
}

// Count returns how many recorded calls have this method and path prefix.
func (e *Env) Count(method, path string) int {
	n := 0

	for _, c := range e.Rec.Calls() {
		if c.Method == method && c.Path == path {
			n++
		}
	}

	return n
}

// JSON decodes stdout as one JSON document.
func (e *Env) JSON(t *testing.T) map[string]any {
	t.Helper()

	var v map[string]any
	if err := json.Unmarshal(e.Out.Bytes(), &v); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, e.Out.String())
	}

	return v
}

// ErrorEnvelope decodes the JSON error envelope on stderr.
func (e *Env) ErrorEnvelope(t *testing.T) map[string]any {
	t.Helper()

	s := e.Err.String()
	if i := strings.Index(s, "{\"error\""); i >= 0 {
		s = s[i:]
	}

	var v struct {
		Error map[string]any `json:"error"`
	}

	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("stderr has no error envelope: %v\n%s", err, e.Err.String())
	}

	return v.Error
}

// ConfirmToken runs the command with --dry-run and returns the plan's token.
func (e *Env) ConfirmToken(t *testing.T, root func() *cobra.Command, args ...string) string {
	t.Helper()

	e.Out.Reset()

	if code := e.Run(t, root(), append(args, "--dry-run")...); code != 0 {
		t.Fatalf("--dry-run exit = %d: %s", code, e.Err.String())
	}

	plan := e.JSON(t)

	tok, _ := plan["confirmToken"].(string)
	if !strings.HasPrefix(tok, "gct1.") {
		t.Fatalf("no confirm token in the plan: %s", e.Out.String())
	}

	e.Out.Reset()
	e.Rec.Reset()

	return tok
}

// MustNotContain fails when s holds any of the values.
func MustNotContain(t *testing.T, s string, values ...string) {
	t.Helper()

	for _, v := range values {
		if v != "" && strings.Contains(s, v) {
			t.Fatalf("output holds a value it must not (length %d)", len(v))
		}
	}
}
