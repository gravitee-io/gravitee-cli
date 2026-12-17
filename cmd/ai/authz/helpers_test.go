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

package authz_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
)

// P is the authz module base on the test context.
const P = "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/authz"

// reply is one scripted answer.
type reply struct {
	body   string
	status int
}

// fakeAuthz routes "METHOD path-regexp" (anchored on the path without the
// query) to scripted replies. A route with several replies answers them in
// order and then repeats the last one. Request bodies are kept per call.
type fakeAuthz struct {
	t      *testing.T
	routes map[string][]reply
	hits   map[string]int
	bodies []string
}

func newFake(t *testing.T, routes map[string][]reply) *fakeAuthz {
	t.Helper()

	return &fakeAuthz{t: t, routes: routes, hits: map[string]int{}}
}

func ok(body string) []reply { return []reply{{body: body}} }

func (fk *fakeAuthz) answer(method, path string, body any) ([]byte, error) {
	p, _, _ := strings.Cut(path, "?")

	if body != nil {
		data, _ := json.Marshal(body)
		fk.bodies = append(fk.bodies, method+" "+p+" "+string(data))
	}

	for key, replies := range fk.routes {
		m, re, _ := strings.Cut(key, " ")
		if m != method || !regexp.MustCompile("^"+regexp.QuoteMeta(P)+re+"$").MatchString(p) {
			continue
		}

		i := min(fk.hits[key], len(replies)-1)
		fk.hits[key]++
		r := replies[i]

		if r.status >= 400 {
			return nil, client.MapHTTPError(r.status, []byte(r.body))
		}

		return []byte(r.body), nil
	}

	return nil, client.MapHTTPError(404, []byte(`{"error":"NoFakeRoute","message":"`+method+` `+p+`"}`))
}

func (fk *fakeAuthz) client() *client.RecordingClient {
	return client.NewRecordingClient(&client.FakeClient{
		GetFunc:  func(p string) ([]byte, error) { return fk.answer("GET", p, nil) },
		PostFunc: func(p string, b any) ([]byte, error) { return fk.answer("POST", p, orEmpty(b)) },
		PutFunc:  func(p string, b any) ([]byte, error) { return fk.answer("PUT", p, orEmpty(b)) },
		DeleteFunc: func(p string) error {
			_, err := fk.answer("DELETE", p, nil)

			return err
		},
	})
}

func orEmpty(b any) any {
	if b == nil {
		return struct{}{}
	}

	return b
}

// result is one CLI run.
type result struct {
	out, errOut string
	err         error
	rec         *client.RecordingClient
}

func (r result) code() clierr.Code {
	if r.err == nil {
		return clierr.CodeOK
	}

	return clierr.Classify(r.err).Code
}

func (r result) calls() []string {
	var out []string

	for _, c := range r.rec.Calls() {
		out = append(out, strings.Replace(c.String(), P, "", 1))
	}

	return out
}

func (r result) mutating() []string {
	var out []string

	for _, c := range r.rec.MutatingCalls() {
		out = append(out, strings.Replace(c.String(), P, "", 1))
	}

	return out
}

// runOpts tweaks one run.
type runOpts struct {
	stdin string
	ro    bool
}

// run executes `gctl ai <args>` through the real ai tree (setup hook,
// scrub writers, leaf tier) against the fake.
func run(t *testing.T, fk *fakeAuthz, args ...string) result {
	t.Helper()

	return runWith(t, fk, runOpts{}, args...)
}

func runWith(t *testing.T, fk *fakeAuthz, o runOpts, args ...string) result {
	t.Helper()
	t.Cleanup(aicmd.ResetSecrets)

	rec := fk.client()
	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
	f := &factory.Factory{
		Resolved:       &config.ResolvedContext{Name: "test", URL: "https://apim.example.com", Token: "test-context-token-123", Org: "DEFAULT", Env: "DEFAULT"},
		Client:         rec,
		IOStreams:      factory.IOStreams{Out: out, Err: errOut, In: strings.NewReader(o.stdin)},
		OutputFormat:   "json",
		ReadOnly:       o.ro,
		Version:        "test",
		InjectedClient: true,
	}

	if !hasOutputFlag(args) {
		args = append(args, "-o", "json")
	}

	aiCmd := ai.NewAICmd(f)
	if o.ro {
		aiCmd = ai.NewAICmdRO(f)
	}

	root := &cobra.Command{Use: "gctl", SilenceErrors: true, SilenceUsage: true}
	root.PersistentFlags().String("context", "", "")
	root.PersistentFlags().String("org", "", "")
	root.PersistentFlags().String("env", "", "")
	root.AddCommand(aiCmd)
	root.SetArgs(append([]string{"ai"}, args...))

	_, err := root.ExecuteC()

	return result{out: out.String(), errOut: errOut.String(), err: err, rec: rec}
}

// decodeOut decodes stdout as one JSON document.
func decodeOut(t *testing.T, r result) map[string]any {
	t.Helper()

	var m map[string]any
	if err := json.Unmarshal([]byte(r.out), &m); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s\nstderr: %s\nerr: %v", err, r.out, r.errOut, r.err)
	}

	return m
}

// planToken runs the command with --dry-run -o json and returns the
// confirm token and the plan.
func planToken(t *testing.T, fk *fakeAuthz, args ...string) (string, map[string]any) {
	t.Helper()

	r := run(t, fk, append(args, "--dry-run", "-o", "json")...)
	if r.err != nil {
		t.Fatalf("dry run: %v (%s)", r.err, r.errOut)
	}

	if m := r.mutating(); len(m) != 0 && !allPreviews(m) {
		t.Fatalf("dry run made mutating calls: %v", m)
	}

	plan := decodeOut(t, r)
	tok, _ := plan["confirmToken"].(string)

	if !strings.HasPrefix(tok, "gct1.") {
		t.Fatalf("no token in plan: %v", plan)
	}

	return tok, plan
}

// allPreviews reports that every mutating call is a non-persisting read
// made to build a plan: the import preview (dryRun=true), a schema impact
// preview or a validate (spikes SB-AZ-3/4: they persist nothing).
func allPreviews(calls []string) bool {
	for _, c := range calls {
		if !strings.Contains(c, "dryRun=true") && !strings.HasSuffix(c, "/schemas/impact") && !strings.HasSuffix(c, "/validate") {
			return false
		}
	}

	return true
}

// fixture returns the body of a recorded 4.14.3 fixture.
func fixture(t *testing.T, name string) string {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "internal", "gamma", "testdata", "recorded", "4.14.3", name+".json"))
	if err != nil {
		t.Fatal(err)
	}

	var fx struct {
		Body json.RawMessage `json:"body"`
	}

	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatal(err)
	}

	return string(fx.Body)
}

// writeFile writes a temp file and returns its path.
func writeFile(t *testing.T, name, content string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

func policyJSON(id, name, status, text string) string {
	data, _ := json.Marshal(map[string]any{
		"id": id, "name": name, "status": status, "policyText": text, "policyType": "MCP", "kind": "GLOBAL",
		"entityId": "policy." + name, "targets": []string{"t1"},
	})

	return string(data)
}

func listOf(items ...string) string {
	return fmt.Sprintf(`{"data":[%s],"page":1,"perPage":100,"total":%d}`, strings.Join(items, ","), len(items))
}

func hasOutputFlag(args []string) bool {
	for _, a := range args {
		if a == "-o" || a == "--output" || strings.HasPrefix(a, "--output=") {
			return true
		}
	}

	return false
}

// arr and obj read decoded JSON values in assertions.
func arr(v any) []any {
	a, _ := v.([]any)

	return a
}

func obj(v any) map[string]any {
	m, _ := v.(map[string]any)

	return m
}
