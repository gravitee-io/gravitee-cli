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

// Package aioptest is the command-test kit of the wp11-platform leaves: a
// routing fake server behind a RecordingClient, and a runner that executes a
// leaf through the whole `gctl ai` tree (so the setup hook, the output flags
// and the leaf tier apply exactly as in production).
package aioptest

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/redact"
)

// Base paths as the fake sees them (org and env DEFAULT).
const (
	GammaBase = "/gamma/organizations/DEFAULT/environments/DEFAULT"
	AIMBase   = GammaBase + "/modules/aim"
	V2Base    = "/management/v2/organizations/DEFAULT/environments/DEFAULT"
)

// Handler answers one request (its path with the query, and the JSON body):
// status (0 = 200) and a JSON body.
type Handler func(path string, body []byte) (int, string)

type route struct {
	re      *regexp.Regexp
	handler Handler
	method  string
}

// Server is a routing fake: the first route whose method matches and whose
// anchored pattern matches the path (query included) answers.
type Server struct {
	Rec    *client.RecordingClient
	routes []route
	mu     sync.Mutex
}

// New builds an empty server.
func New() *Server {
	s := &Server{}
	s.Rec = client.NewRecordingClient(&client.FakeClient{
		GetFunc:    func(p string) ([]byte, error) { return s.serve("GET", p, nil) },
		PostFunc:   func(p string, b any) ([]byte, error) { return s.serve("POST", p, b) },
		PutFunc:    func(p string, b any) ([]byte, error) { return s.serve("PUT", p, b) },
		PatchFunc:  func(p string, b any) ([]byte, error) { return s.serve("PATCH", p, b) },
		DeleteFunc: func(p string) error { _, err := s.serve("DELETE", p, nil); return err },
	})

	return s
}

// Handle registers a route; pattern is anchored with ^…$ automatically.
func (s *Server) Handle(method, pattern string, h Handler) *Server {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.routes = append(s.routes, route{method: method, re: regexp.MustCompile("^" + pattern + "$"), handler: h})

	return s
}

// JSON registers a route that always answers 200 with body.
func (s *Server) JSON(method, pattern, body string) *Server {
	return s.Handle(method, pattern, func(string, []byte) (int, string) { return 200, body })
}

// Status registers a route that always answers status with body.
func (s *Server) Status(method, pattern string, status int, body string) *Server {
	return s.Handle(method, pattern, func(string, []byte) (int, string) { return status, body })
}

func (s *Server) serve(method, path string, body any) ([]byte, error) {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}

	s.mu.Lock()
	routes := append([]route(nil), s.routes...)
	s.mu.Unlock()

	for _, r := range routes {
		if r.method == method && r.re.MatchString(path) {
			status, out := r.handler(path, raw)
			if status == 0 {
				status = 200
			}

			if status >= 400 {
				return nil, client.MapHTTPError(status, []byte(out))
			}

			return []byte(out), nil
		}
	}

	return nil, client.MapHTTPError(404, []byte(`{"message":"no fake route","http_status":404}`))
}

// Calls returns "METHOD path[?query]" for every request.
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

// Result is one leaf run.
type Result struct {
	Err    error
	Stdout string
	Stderr string
	Code   int
}

// Opts tunes a run.
type Opts struct {
	Stdin     string
	Protected bool
	ReadOnly  bool
}

// Run executes `gctl ai <args>` against the fake. The output format is
// whatever args say (default table).
func Run(t *testing.T, s *Server, args ...string) Result {
	t.Helper()

	return RunWith(t, s, Opts{}, args...)
}

// RunWith is Run with options.
func RunWith(t *testing.T, s *Server, o Opts, args ...string) Result {
	t.Helper()
	t.Cleanup(aicmd.ResetSecrets)
	t.Cleanup(redact.ResetKnown)

	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	f := &factory.Factory{
		Resolved: &config.ResolvedContext{
			Name: "test", URL: "https://apim.example.com", Token: "test-token-value", Org: "DEFAULT", Env: "DEFAULT",
			Protected: o.Protected,
		},
		Client:         s.Rec,
		IOStreams:      factory.IOStreams{Out: stdout, Err: stderr, In: strings.NewReader(o.Stdin)},
		Version:        "test",
		ReadOnly:       o.ReadOnly,
		InjectedClient: true,
	}

	tree := ai.NewAICmd(f)
	if o.ReadOnly {
		tree = ai.NewAICmdRO(f)
	}

	root := &cobra.Command{Use: "gctl", SilenceErrors: true, SilenceUsage: true}
	root.PersistentFlags().String("context", "", "")
	root.PersistentFlags().String("org", "", "")
	root.PersistentFlags().String("env", "", "")
	root.AddCommand(tree)
	root.SetArgs(append([]string{"ai"}, args...))
	root.SetIn(strings.NewReader(o.Stdin))

	_, err := root.ExecuteC()

	res := Result{Err: err}
	if err != nil {
		// Render the envelope like the root command does (cmd/contract.go),
		// through the scrub writer, so tests see the real stderr.
		ce := clierr.Classify(err)
		format := f.OutputFormat

		if format == "" {
			format = "table"
		}

		_ = clierr.Render(aicmd.NewScrubWriter(stderr), ce, format)
		res.Code = ce.ExitCode()
	}

	res.Stdout, res.Stderr = stdout.String(), stderr.String()

	return res
}

// Token extracts the confirm token from an exit-2 refusal.
func Token(t *testing.T, r Result) string {
	t.Helper()

	ce, ok := clierr.As(r.Err)
	if !ok || ce.Code != clierr.CodeUsage {
		t.Fatalf("expected the exit-2 confirmation refusal, got code %d: %v", r.Code, r.Err)
	}

	d, _ := ce.Details.(map[string]any)

	tok, _ := d["confirmToken"].(string)
	if tok == "" {
		t.Fatalf("no confirm token in the refusal: %v", r.Err)
	}

	return tok
}

// PlanTier returns the tier of the plan in an exit-2 refusal.
func PlanTier(t *testing.T, r Result) string {
	t.Helper()

	ce, ok := clierr.As(r.Err)
	if !ok {
		t.Fatalf("not a CLI error: %v", r.Err)
	}

	d, _ := ce.Details.(map[string]any)

	plan, ok := d["plan"].(*aicmd.Plan)
	if !ok {
		t.Fatalf("no plan in the refusal")
	}

	return plan.Tier
}

// PlanText renders the plan of an exit-2 refusal as JSON text.
func PlanText(t *testing.T, r Result) string {
	t.Helper()

	ce, ok := clierr.As(r.Err)
	if !ok {
		t.Fatalf("not a CLI error: %v", r.Err)
	}

	d, _ := ce.Details.(map[string]any)

	b, err := json.Marshal(d["plan"])
	if err != nil {
		t.Fatal(err)
	}

	return string(b)
}

// DecodeJSON decodes stdout as one JSON document.
func DecodeJSON(t *testing.T, r Result) map[string]any {
	t.Helper()

	var m map[string]any
	if err := json.Unmarshal([]byte(r.Stdout), &m); err != nil {
		t.Fatalf("stdout is not a JSON object: %v\n%s", err, r.Stdout)
	}

	return m
}
