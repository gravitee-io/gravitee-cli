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

// Package leaftest drives the wp12-observe leaves in tests: a scripted
// client wrapped in a RecordingClient, a factory, and a run through the
// whole `ai` tree (so the setup hook, scrubbing and tiers apply). It is
// imported by tests only.
package leaftest

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"

	aicmdroot "gravitee.io/gctl/cmd/ai"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
)

// Route answers one request: Method and a regexp over "path?query".
// Status 0 is 200; a status of 400 or more becomes an APIError. Bodies
// are queued: each match takes the next one, the last one repeats.
type Route struct {
	Method  string
	Pattern string
	Status  int
	Bodies  []string
	// Statuses, when set, gives each queued body its own status (0 is
	// 200), so a route can answer 404 first and the object after a create.
	Statuses []int
}

// R is a 200 route with one body.
func R(method, pattern, body string) Route {
	return Route{Method: method, Pattern: pattern, Bodies: []string{body}}
}

// E is an error route.
func E(method, pattern string, status int, body string) Route {
	return Route{Method: method, Pattern: pattern, Status: status, Bodies: []string{body}}
}

// Server is a scripted fake behind a RecordingClient.
type Server struct {
	*client.RecordingClient
	routes []*route
	Bodies []any
	mu     sync.Mutex
}

type route struct {
	re *regexp.Regexp
	Route
	hits int
}

// New builds a scripted fake. Unmatched calls answer 404.
func New(routes ...Route) *Server {
	s := &Server{}

	for _, r := range routes {
		s.routes = append(s.routes, &route{Route: r, re: regexp.MustCompile(r.Pattern)})
	}

	fake := &client.FakeClient{
		GetFunc:    func(p string) ([]byte, error) { return s.answer("GET", p, nil) },
		PostFunc:   func(p string, b any) ([]byte, error) { return s.answer("POST", p, b) },
		PutFunc:    func(p string, b any) ([]byte, error) { return s.answer("PUT", p, b) },
		PatchFunc:  func(p string, b any) ([]byte, error) { return s.answer("PATCH", p, b) },
		DeleteFunc: func(p string) error { _, err := s.answer("DELETE", p, nil); return err },
	}
	s.RecordingClient = client.NewRecordingClient(fake)

	return s
}

func (s *Server) answer(method, path string, body any) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if body != nil {
		s.Bodies = append(s.Bodies, body)
	}

	for _, r := range s.routes {
		if r.Method != method || !r.re.MatchString(path) {
			continue
		}

		i := min(r.hits, len(r.Bodies)-1)
		r.hits++

		out := []byte(r.Bodies[i])

		status := r.Status
		if len(r.Statuses) > 0 {
			status = r.Statuses[min(i, len(r.Statuses)-1)]
		}

		if status >= 400 {
			return nil, client.MapHTTPError(status, out)
		}

		return out, nil
	}

	return nil, client.MapHTTPError(404, []byte(`{"message":"no route","http_status":404}`))
}

// LastBody returns the last request body sent, as JSON-decoded data.
func (s *Server) LastBody(t *testing.T) map[string]any {
	t.Helper()

	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.Bodies) == 0 {
		t.Fatal("no request body was sent")
	}

	data, _ := json.Marshal(s.Bodies[len(s.Bodies)-1])

	var m map[string]any
	_ = json.Unmarshal(data, &m)

	return m
}

// Calls returns the recorded calls as "METHOD path?query".
func (s *Server) Strings() []string {
	calls := s.Calls()
	out := make([]string, len(calls))

	for i, c := range calls {
		out[i] = c.String()
	}

	return out
}

// Result is one run.
type Result struct {
	Err    error
	Stdout string
	Stderr string
}

// Code is the exit code of the run.
func (r Result) Code() int {
	if r.Err == nil {
		return 0
	}

	return int(clierr.Classify(r.Err).Code)
}

// Run runs `gctl ai <args…>` against c with the given stdin and protected
// flag, through the whole ai tree.
func Run(t *testing.T, c client.GraviteeClient, stdin string, protected bool, args ...string) Result {
	t.Helper()
	t.Cleanup(aicmd.ResetSecrets)

	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
	f := &factory.Factory{
		Resolved: &config.ResolvedContext{
			Name: "test", URL: "https://apim.example.com", Token: "tok", Org: "DEFAULT", Env: "DEFAULT", Protected: protected,
		},
		Client:         c,
		IOStreams:      factory.IOStreams{Out: out, Err: errOut, In: io.NopCloser(strings.NewReader(stdin))},
		OutputFormat:   "table",
		Version:        "test",
		InjectedClient: true,
	}

	root := &cobra.Command{Use: "gctl", SilenceErrors: true, SilenceUsage: true}
	root.PersistentFlags().String("context", "", "")
	root.PersistentFlags().String("org", "", "")
	root.PersistentFlags().String("env", "", "")
	root.PersistentFlags().Bool("debug", false, "")
	root.AddCommand(aicmdroot.NewAICmd(f))
	root.SetArgs(append([]string{"ai"}, args...))

	_, err := root.ExecuteC()
	if err != nil {
		// Render the envelope as cmd/contract.go does, through the scrubber.
		_ = clierr.Render(aicmd.NewScrubWriter(errOut), clierr.Classify(err), f.OutputFormat)
	}

	return Result{Err: err, Stdout: out.String(), Stderr: errOut.String()}
}

// Token runs the command with --dry-run -o json and returns the confirm
// token of the plan.
func Token(t *testing.T, c client.GraviteeClient, stdin string, args ...string) (string, map[string]any) {
	t.Helper()

	r := Run(t, c, stdin, false, append(args, "--dry-run", "-o", "json")...)
	if r.Err != nil {
		t.Fatalf("dry run failed: %v (%s)", r.Err, r.Stderr)
	}

	var plan map[string]any
	if err := json.Unmarshal([]byte(r.Stdout), &plan); err != nil {
		t.Fatalf("dry run did not print one plan: %v\n%s", err, r.Stdout)
	}

	tok, _ := plan["confirmToken"].(string)
	if !strings.HasPrefix(tok, "gct1.") {
		t.Fatalf("no confirm token in the plan: %s", r.Stdout)
	}

	return tok, plan
}

// JSON decodes stdout.
func JSON(t *testing.T, r Result) map[string]any {
	t.Helper()

	var m map[string]any
	if err := json.Unmarshal([]byte(r.Stdout), &m); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.Stdout)
	}

	return m
}

// Mutating returns the non-GET calls.
func (s *Server) Mutating() []string {
	var out []string

	for _, c := range s.MutatingCalls() {
		out = append(out, c.String())
	}

	return out
}
