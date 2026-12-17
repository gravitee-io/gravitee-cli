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

// Package kittest is the command-test harness of the wp4-llm groups. It runs
// a leaf through the real ai tree (hook, scrubbing, service, printers)
// against a route-table fake client that records every call with its body.
// Only test files import it (it imports cmd/ai).
package kittest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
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
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// Base paths of the test target (org and env DEFAULT).
const (
	AIM   = "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim"
	V2    = "/management/v2/organizations/DEFAULT/environments/DEFAULT"
	V1Env = "/management/organizations/DEFAULT/environments/DEFAULT"
)

// Call is one recorded request.
type Call struct {
	Body   any
	Method string
	Path   string
	Query  string
}

// String renders "METHOD path[?query]".
func (c Call) String() string {
	if c.Query == "" {
		return c.Method + " " + c.Path
	}

	return c.Method + " " + c.Path + "?" + c.Query
}

// Handler answers one request: a status and a JSON body.
type Handler func(c Call) (int, string)

type route struct {
	re      *regexp.Regexp
	handler Handler
	method  string
}

// Fake is a route-table GraviteeClient.
type Fake struct {
	routes []route
	calls  []Call
	mu     sync.Mutex
}

// New returns an empty fake.
func New() *Fake { return &Fake{} }

// On answers METHOD on paths matching pattern (anchored, query excluded)
// with a fixed status and body. Later registrations win.
func (f *Fake) On(method, pattern string, status int, body string) *Fake {
	return f.Handle(method, pattern, func(Call) (int, string) { return status, body })
}

// Handle registers a handler. Later registrations win.
func (f *Fake) Handle(method, pattern string, h Handler) *Fake {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.routes = append([]route{{method: method, re: regexp.MustCompile("^" + pattern + "$"), handler: h}}, f.routes...)

	return f
}

// Calls returns the recorded calls.
func (f *Fake) Calls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]Call(nil), f.calls...)
}

// Mutations returns the recorded non-GET calls.
func (f *Fake) Mutations() []Call {
	var out []Call

	for _, c := range f.Calls() {
		if c.Method != http.MethodGet {
			out = append(out, c)
		}
	}

	return out
}

// Reset forgets the recorded calls.
func (f *Fake) Reset() {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.calls = nil
}

func (f *Fake) do(method, path string, body any) ([]byte, error) {
	p, q, _ := strings.Cut(path, "?")

	var decoded any

	if body != nil {
		b, _ := json.Marshal(body)
		_ = json.Unmarshal(b, &decoded)
	}

	c := Call{Method: method, Path: p, Query: q, Body: decoded}

	f.mu.Lock()
	f.calls = append(f.calls, c)
	routes := append([]route(nil), f.routes...)
	f.mu.Unlock()

	for _, r := range routes {
		if r.method == method && r.re.MatchString(p) {
			status, out := r.handler(c)
			if status >= 400 {
				return nil, client.MapHTTPError(status, []byte(out))
			}

			return []byte(out), nil
		}
	}

	return nil, client.MapHTTPError(404, []byte(`{"message":"no fake route for `+method+" "+p+`"}`))
}

// Get implements client.GraviteeClient.
func (f *Fake) Get(path string) ([]byte, error) { return f.do(http.MethodGet, path, nil) }

// Post implements client.GraviteeClient.
func (f *Fake) Post(path string, body any) ([]byte, error) { return f.do(http.MethodPost, path, body) }

// Put implements client.GraviteeClient.
func (f *Fake) Put(path string, body any) ([]byte, error) { return f.do(http.MethodPut, path, body) }

// Patch implements client.GraviteeClient.
func (f *Fake) Patch(path string, body any) ([]byte, error) {
	return f.do(http.MethodPatch, path, body)
}

// Delete implements client.GraviteeClient.
func (f *Fake) Delete(path string) error {
	_, err := f.do(http.MethodDelete, path, nil)

	return err
}

// Result is one leaf run.
type Result struct {
	Err    error
	Stdout string
	Stderr string
	Code   int
}

// Opts changes one run.
type Opts struct {
	Stdin     io.Reader
	Protected bool
}

// Run runs `gctl ai <args…>` against the fake.
func Run(t *testing.T, fake *Fake, args ...string) Result {
	t.Helper()

	return RunWith(t, fake, Opts{}, args...)
}

// RunWith runs `gctl ai <args…>` with options.
func RunWith(t *testing.T, fake *Fake, o Opts, args ...string) Result {
	t.Helper()
	t.Cleanup(aicmd.ResetSecrets)

	in := o.Stdin
	if in == nil {
		in = &bytes.Buffer{}
	}

	out, errb := &bytes.Buffer{}, &bytes.Buffer{}
	f := &factory.Factory{
		Resolved: &config.ResolvedContext{
			Name: "test", URL: "https://apim.example.com", Token: "test-token-not-secret",
			Org: "DEFAULT", Env: "DEFAULT", Protected: o.Protected,
		},
		Client:         fake,
		IOStreams:      factory.IOStreams{Out: out, Err: errb, In: in},
		OutputFormat:   "json",
		Version:        "test",
		InjectedClient: true,
	}

	root := &cobra.Command{Use: "gctl", SilenceErrors: true, SilenceUsage: true}
	root.PersistentFlags().String("context", "", "")
	root.PersistentFlags().String("org", "", "")
	root.PersistentFlags().String("env", "", "")
	root.PersistentFlags().Bool("debug", false, "")
	root.AddCommand(aicmdroot.NewAICmd(f))
	if !hasOutput(args) {
		args = append(args, "-o", "json")
	}

	root.SetArgs(append([]string{"ai"}, args...))
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)

	_, err := root.ExecuteC()

	r := Result{Err: err, Stdout: out.String(), Stderr: errb.String()}
	if err != nil {
		r.Code = int(clierr.Classify(err).Code)
	}

	return r
}

// hasOutput reports whether args set -o/--output (else Run uses json).
func hasOutput(args []string) bool {
	for _, a := range args {
		if a == "-o" || a == "--output" || strings.HasPrefix(a, "-o=") || strings.HasPrefix(a, "--output=") {
			return true
		}
	}

	return false
}

// JSON decodes stdout.
func (r Result) JSON(t *testing.T) map[string]any {
	t.Helper()

	var m map[string]any
	if err := json.Unmarshal([]byte(r.Stdout), &m); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.Stdout)
	}

	return m
}

// Token returns the confirm token from a --dry-run plan on stdout, or from
// the exit-2 refusal's details.
func (r Result) Token(t *testing.T) string {
	t.Helper()

	if r.Stdout != "" {
		if tok, ok := r.JSON(t)["confirmToken"].(string); ok && tok != "" {
			return tok
		}
	}

	if ce, ok := clierr.As(r.Err); ok {
		if d, ok := ce.Details.(map[string]any); ok {
			if tok, ok := d["confirmToken"].(string); ok {
				return tok
			}
		}
	}

	t.Fatalf("no confirm token (exit %d)\nstdout: %s\nstderr: %s", r.Code, r.Stdout, r.Stderr)

	return ""
}

// WantCode fails unless the run exited with code.
func (r Result) WantCode(t *testing.T, code int) Result {
	t.Helper()

	if r.Code != code {
		t.Fatalf("exit %d, want %d (err: %v)\nstdout: %s\nstderr: %s", r.Code, code, r.Err, r.Stdout, r.Stderr)
	}

	return r
}

// AssertNoMutations fails when the fake saw a non-GET call.
func AssertNoMutations(t *testing.T, fake *Fake) {
	t.Helper()

	if m := fake.Mutations(); len(m) != 0 {
		t.Fatalf("expected no mutating call, got %v", m)
	}
}

// AssertNoCalls fails when the fake saw any call.
func AssertNoCalls(t *testing.T, fake *Fake) {
	t.Helper()

	if c := fake.Calls(); len(c) != 0 {
		t.Fatalf("expected zero calls, got %v", c)
	}
}

// AssertCalls requires exactly this "METHOD path[?query]" sequence.
func AssertCalls(t *testing.T, fake *Fake, want ...string) {
	t.Helper()

	calls := fake.Calls()
	got := make([]string, len(calls))

	for i, c := range calls {
		got[i] = c.String()
	}

	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls differ\n--- want\n%s\n--- got\n%s", strings.Join(want, "\n"), strings.Join(got, "\n"))
	}
}

// LastBody returns the body of the last call with this method and path.
func LastBody(t *testing.T, fake *Fake, method, path string) any {
	t.Helper()

	calls := fake.Calls()
	for i := len(calls) - 1; i >= 0; i-- {
		if calls[i].Method == method && calls[i].Path == path {
			return calls[i].Body
		}
	}

	t.Fatalf("no %s %s call", method, path)

	return nil
}

// Confirmed runs args with --dry-run, then again with the plan's token. It
// returns the dry-run result and the confirmed run.
func Confirmed(t *testing.T, fake *Fake, args ...string) (Result, Result) {
	t.Helper()

	dry := Run(t, fake, append(args, "--dry-run")...).WantCode(t, 0)
	tok := dry.Token(t)

	return dry, Run(t, fake, append(args, "--confirm", tok)...)
}

// Must panics on a marshalling error (fixtures only).
func Must(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprint(err))
	}

	return string(b)
}

// Fixture returns the body of a recorded 4.14.3 fixture (gammafake).
func Fixture(t *testing.T, name string) string {
	t.Helper()

	resp, err := gammafake.LoadFixture(name)
	if err != nil {
		t.Fatal(err)
	}

	return string(resp.Body)
}

// Plan decodes a --dry-run plan from stdout.
func (r Result) Plan(t *testing.T) (tier string, methods []string, notes []string) {
	t.Helper()

	m := r.JSON(t)
	tier, _ = m["tier"].(string)

	items, _ := m["items"].([]any)
	for _, it := range items {
		im, _ := it.(map[string]any)
		methods = append(methods, fmt.Sprint(im["method"]))
	}

	ns, _ := m["notes"].([]any)
	for _, n := range ns {
		notes = append(notes, fmt.Sprint(n))
	}

	return tier, methods, notes
}

// Refused requires the exit-2 confirmation refusal (SEC-05).
func (r Result) Refused(t *testing.T) {
	t.Helper()

	r.WantCode(t, 2)

	ce, ok := clierr.As(r.Err)
	if !ok {
		t.Fatalf("not a clierr: %v", r.Err)
	}

	d, _ := ce.Details.(map[string]any)
	if d["reason"] != "confirmation-required" {
		t.Fatalf("exit 2 but not a confirmation refusal: %v", r.Err)
	}
}

// Rendered is the error as the CLI renders it on stderr (json envelope and
// text), so leak checks see what a caller sees.
func (r Result) Rendered() string {
	if r.Err == nil {
		return ""
	}

	var js, txt bytes.Buffer

	ce := clierr.Classify(r.Err)
	_ = clierr.Render(&js, ce, "json")
	_ = clierr.Render(&txt, ce, "table")

	return js.String() + txt.String()
}

// Obj asserts a decoded JSON object (nil when it is not one).
func Obj(v any) map[string]any {
	m, _ := v.(map[string]any)

	return m
}

// List asserts a decoded JSON array (nil when it is not one).
func List(v any) []any {
	l, _ := v.([]any)

	return l
}

// Str asserts a decoded JSON string ("" when it is not one).
func Str(v any) string {
	s, _ := v.(string)

	return s
}
