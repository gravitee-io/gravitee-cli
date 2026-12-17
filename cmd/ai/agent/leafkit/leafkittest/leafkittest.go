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

// Package leafkittest runs `gctl ai` leaves against a scripted fake client
// for the agent command tests (agent, catalog, a2a-proxy). It is imported
// by tests only.
package leafkittest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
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
)

// AIM is the Gamma AIM base of the test context (org and env DEFAULT).
const AIM = "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/aim"

// V2 is the management v2 base of the test context.
const V2 = "/management/v2/organizations/DEFAULT/environments/DEFAULT"

// Resp is one scripted answer.
type Resp struct {
	Body   string
	Status int
}

// OK answers 200 with body.
func OK(body string) Resp { return Resp{Status: http.StatusOK, Body: body} }

// Status answers an HTTP error status with body.
func Status(code int, body string) Resp { return Resp{Status: code, Body: body} }

// NoContent answers 204 with no body.
func NoContent() Resp { return Resp{Status: http.StatusNoContent} }

type route struct {
	method string
	path   *regexp.Regexp
	resps  []Resp
	served int
}

// Fake routes requests by method and an anchored regexp on the path (with
// its query). Each route answers its responses in order, then repeats the
// last one. Every call is recorded.
type Fake struct {
	Rec    *client.RecordingClient
	routes []*route
	// Bodies holds the decoded request body of every non-GET call, in order.
	Bodies []any
	mu     sync.Mutex
}

// New returns an empty fake.
func New() *Fake {
	f := &Fake{}
	f.Rec = client.NewRecordingClient(&client.FakeClient{
		GetFunc:    func(p string) ([]byte, error) { return f.serve(http.MethodGet, p, nil) },
		PostFunc:   func(p string, b any) ([]byte, error) { return f.serve(http.MethodPost, p, b) },
		PutFunc:    func(p string, b any) ([]byte, error) { return f.serve(http.MethodPut, p, b) },
		PatchFunc:  func(p string, b any) ([]byte, error) { return f.serve(http.MethodPatch, p, b) },
		DeleteFunc: func(p string) error { _, err := f.serve(http.MethodDelete, p, nil); return err },
	})

	return f
}

// On adds a route; pathRE is anchored (^…$) and matched on "path[?query]".
func (f *Fake) On(method, pathRE string, resps ...Resp) *Fake {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.routes = append(f.routes, &route{method: method, path: regexp.MustCompile("^" + pathRE + "$"), resps: resps})

	return f
}

func (f *Fake) serve(method, path string, body any) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if method != http.MethodGet {
		var decoded any

		if body != nil {
			raw, _ := json.Marshal(body)
			_ = json.Unmarshal(raw, &decoded)
		}

		f.Bodies = append(f.Bodies, decoded)
	}

	for _, r := range f.routes {
		if r.method != method || !r.path.MatchString(path) {
			continue
		}

		resp := r.resps[min(r.served, len(r.resps)-1)]
		r.served++

		if resp.Status >= 400 {
			return nil, client.MapHTTPError(resp.Status, []byte(resp.Body))
		}

		return []byte(resp.Body), nil
	}

	return nil, client.MapHTTPError(http.StatusNotFound, []byte(`{"message":"no fake route for `+method+` `+path+`"}`))
}

// Calls renders the recorded calls as "METHOD path[?query]".
func (f *Fake) Calls() []string {
	var out []string
	for _, c := range f.Rec.Calls() {
		out = append(out, c.String())
	}

	return out
}

// Mutating renders the recorded non-GET calls.
func (f *Fake) Mutating() []string {
	var out []string
	for _, c := range f.Rec.MutatingCalls() {
		out = append(out, c.String())
	}

	return out
}

// Result is one leaf run.
type Result struct {
	Err    error
	Out    string
	Stderr string
	Code   int
}

// Opts tunes a run.
type Opts struct {
	Stdin     string
	Protected bool
	ReadOnly  bool
}

// Run executes `gctl ai <args>` with the fake as the injected client. The
// default output is json, like an agent with GCTL_OUTPUT=json.
func Run(t *testing.T, fk *Fake, opts Opts, args ...string) Result {
	t.Helper()

	return RunClient(t, fk.Rec, opts, args...)
}

// RunClient is Run with any client (a real HTTP client against gammafake).
func RunClient(t *testing.T, c client.GraviteeClient, opts Opts, args ...string) Result {
	t.Helper()
	t.Cleanup(aicmd.ResetSecrets)

	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
	f := &factory.Factory{
		Resolved: &config.ResolvedContext{
			Name: "test", URL: "https://apim.example.com", Token: "test-token-value", Org: "DEFAULT", Env: "DEFAULT",
			Protected: opts.Protected,
		},
		Client:         c,
		IOStreams:      factory.IOStreams{Out: out, Err: errOut, In: strings.NewReader(opts.Stdin)},
		OutputFormat:   "json",
		Version:        "test",
		InjectedClient: true,
		ReadOnly:       opts.ReadOnly,
	}

	tree := ai.NewAICmd(f)
	if opts.ReadOnly {
		tree = ai.NewAICmdRO(f)
	}

	root := &cobra.Command{Use: "gctl", SilenceErrors: true, SilenceUsage: true}
	root.PersistentFlags().String("context", "", "")
	root.PersistentFlags().String("org", "", "")
	root.PersistentFlags().String("env", "", "")
	root.PersistentFlags().Bool("debug", false, "")
	root.AddCommand(tree)
	if !hasOutput(args) {
		args = append(append([]string{}, args...), "-o", "json")
	}

	root.SetArgs(append([]string{"ai"}, args...))

	_, err := root.ExecuteC()

	res := Result{Err: err}
	if err != nil {
		// Render like cmd/contract.go does: through the scrubber, in the
		// run's output format, so a test sees what a user would.
		ce := clierr.Classify(err)
		res.Code = ce.ExitCode()
		_ = clierr.Render(aicmd.NewScrubWriter(errOut), ce, outputOf(args))
	}

	res.Out, res.Stderr = out.String(), errOut.String()

	return res
}

func outputOf(args []string) string {
	for i, a := range args {
		if (a == "-o" || a == "--output") && i+1 < len(args) {
			return args[i+1]
		}
	}

	return "json"
}

func hasOutput(args []string) bool {
	for _, a := range args {
		if a == "-o" || a == "--output" || strings.HasPrefix(a, "-o=") || strings.HasPrefix(a, "--output=") {
			return true
		}
	}

	return false
}

// Token runs args with --dry-run and returns the plan's confirm token.
func Token(t *testing.T, fk *Fake, opts Opts, args ...string) string {
	t.Helper()

	return TokenClient(t, fk.Rec, opts, args...)
}

// TokenClient is Token with any client (a real HTTP client against gammafake).
func TokenClient(t *testing.T, c client.GraviteeClient, opts Opts, args ...string) string {
	t.Helper()

	res := RunClient(t, c, opts, append(args, "--dry-run")...)
	if res.Err != nil {
		t.Fatalf("dry run %v: exit %d: %v\n%s", args, res.Code, res.Err, res.Stderr)
	}

	var plan struct {
		ConfirmToken string `json:"confirmToken"`
		DryRun       bool   `json:"dryRun"`
	}

	if err := json.Unmarshal([]byte(res.Out), &plan); err != nil || plan.ConfirmToken == "" || !plan.DryRun {
		t.Fatalf("dry run %v printed no plan with a token: %s", args, res.Out)
	}

	return plan.ConfirmToken
}

// Doc decodes a JSON stdout.
func Doc(t *testing.T, out string) map[string]any {
	t.Helper()

	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, out)
	}

	return m
}

// Want fails when got differs from want, rendering both.
func Want[T comparable](t *testing.T, what string, got, want T) {
	t.Helper()

	if got != want {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

// WantCalls fails unless the recorded calls equal want, in order.
func WantCalls(t *testing.T, fk *Fake, want ...string) {
	t.Helper()

	got := fk.Calls()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls differ\n--- want\n%s\n--- got\n%s", strings.Join(want, "\n"), strings.Join(got, "\n"))
	}
}

// Q renders a quoted JSON string (for building fixture bodies).
func Q(s string) string {
	b, _ := json.Marshal(s)

	return string(b)
}

// Sprintf is fmt.Sprintf, for fixture templates.
func Sprintf(format string, args ...any) string { return fmt.Sprintf(format, args...) }
