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

package declarative

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/testutil"
)

const autoBase = "/automation/organizations/DEFAULT/environments/DEFAULT/"

// store is an in-memory Automation API (a live probe semantics): 404
// hrid.notFound when absent, PUT stores unless ?dryRun=true.
type store struct {
	objects map[string]map[string]any
	mu      sync.Mutex
}

func newStore() *store { return &store{objects: map[string]map[string]any{}} }

func (s *store) client() *client.FakeClient {
	return &client.FakeClient{
		GetFunc:    s.get,
		PutFunc:    s.put,
		DeleteFunc: s.del,
	}
}

func (s *store) get(p string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	path, _, _ := strings.Cut(p, "?")

	if strings.HasSuffix(path, "/environments/DEFAULT/apis") && strings.HasPrefix(path, "/management/v2/") {
		return []byte(`{"data":[],"pagination":{"totalCount":0}}`), nil
	}

	// A module collection (reconcile kinds) is empty.
	if strings.HasPrefix(path, "/gamma/") && strings.HasSuffix(path, "/guardrails") {
		return []byte(`{"data":[],"pagination":{"totalCount":0}}`), nil
	}

	obj, ok := s.objects[strings.TrimPrefix(path, autoBase)]
	if !ok {
		return nil, client.MapHTTPError(404, []byte(`{"httpStatus":404,"technicalCode":"hrid.notFound","message":"x"}`))
	}

	return json.Marshal(obj)
}

func (s *store) put(p string, body any) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	path, q, _ := strings.Cut(p, "?")

	raw, _ := json.Marshal(body)

	var m map[string]any
	_ = json.Unmarshal(raw, &m)

	if !strings.Contains(q, "dryRun=true") {
		s.objects[strings.TrimPrefix(path, autoBase)+"/"+fmt.Sprint(m["hrid"])] = m
	}

	return raw, nil
}

func (s *store) del(p string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	path, q, _ := strings.Cut(p, "?")
	key := strings.TrimPrefix(path, autoBase)

	if _, ok := s.objects[key]; !ok {
		return client.MapHTTPError(404, []byte(`{"technicalCode":"hrid.notFound"}`))
	}

	if !strings.Contains(q, "dryRun=true") {
		delete(s.objects, key)
	}

	return nil
}

type run struct {
	tc  *testutil.TestContext
	rec *client.RecordingClient
	err error
}

func (r run) stdout() string { return r.tc.Out.String() }

func (r run) stderr() string {
	b, _ := r.tc.Factory.IOStreams.Err.(*bytes.Buffer)

	return b.String()
}

func (r run) code() clierr.Code {
	if r.err == nil {
		return clierr.CodeOK
	}

	return clierr.Classify(r.err).Code
}

func (r run) mutating() []string {
	var out []string
	for _, c := range r.rec.MutatingCalls() {
		out = append(out, c.String())
	}

	return out
}

// runCmd runs one declarative command against inner, in json unless the
// args set another format through format.
func runCmd(t *testing.T, inner client.GraviteeClient, format string, prepare func(*testutil.TestContext), args ...string) run {
	t.Helper()

	rec := client.NewRecordingClient(inner)
	tc := testutil.NewFactory(rec)
	tc.Factory.OutputFormat = format
	tc.Factory.Version = "0.0.0-test"
	tc.Factory.SetAIService(&gamma.MockService{MockDiscovery: gamma.MockDiscovery{
		CapabilitiesFunc: func() (*gamma.Capabilities, error) {
			return &gamma.Capabilities{APIM: "4.14.3", Modules: map[string]string{"apim": "4.14.3", "aim": "6.0.0", "authz": "3.25.3"}}, nil
		},
	}})

	if prepare != nil {
		prepare(tc)
	}

	var cmd *cobra.Command

	for _, c := range NewCommands(tc.Factory) {
		if c.Name() == args[0] {
			cmd = c
		}
	}

	if cmd == nil {
		t.Fatalf("no command %s", args[0])
	}

	err := testutil.Execute(cmd, args[1:]...)

	return run{tc: tc, rec: rec, err: err}
}

func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()

	dir := t.TempDir()

	for name, c := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	return dir
}

func decodeResult(t *testing.T, out string) map[string]any {
	t.Helper()

	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, out)
	}

	return m
}

const appDoc = `apiVersion: gravitee.io/v1alpha1
kind: Application
metadata:
  name: app-1
spec:
  hrid: app-1
  name: app-1
  description: consumer
`

const policyDoc = `kind: AuthzPolicy
hrid: pol-1
entityId: policy.pol-1
name: pol-1
policyType: MCP
policyText: 'forbid(principal, action, resource) when { false };'
`
