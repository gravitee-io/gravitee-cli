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

package ai

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/apply"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// runROOnFake runs a gctl-ro leaf against a fresh gammafake.
func runROOnFake(t *testing.T, args ...string) (fakeRun, string) {
	t.Helper()

	fake := gammafake.New(t)
	f := newFactory(client.NewHTTPClient(client.HTTPClientConfig{BaseURL: fake.URL, Token: gammafake.DefaultToken}), true)
	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
	f.IOStreams.Out, f.IOStreams.Err = out, errOut

	code := 0
	if err := runLeaf(t, f, true, args...); err != nil {
		code = clierr.Classify(err).ExitCode()
	}

	return fakeRun{code: code, out: out.String(), fake: fake}, errOut.String()
}

// gctl-ro exports the whole fake environment: one file per object in
// per-kind folders, a README of objects, placeholders and skips, exit 0,
// and nothing but reads.
func TestExportAllOnTheFake(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "bundle")

	r, stderr := runROOnFake(t, "export", "--all", "-d", dir, "-o", "json")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s\n%s", r.code, r.out, stderr)
	}

	var res struct {
		Status  string          `json:"status"`
		Skipped []apply.Skipped `json:"skipped"`
		Objects int             `json:"objects"`
	}

	if err := json.Unmarshal([]byte(r.out), &res); err != nil || res.Status != "exported" || res.Objects == 0 ||
		len(res.Skipped) == 0 {
		t.Fatalf("output %v\n%s", err, r.out)
	}

	for _, want := range []string{"05-application/fake-app.yaml", "README.md"} {
		if fi, err := os.Stat(filepath.Join(dir, want)); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v", want, err)
		}
	}

	subs, _ := filepath.Glob(filepath.Join(dir, "80-subscription", "*.yaml"))
	apis, _ := filepath.Glob(filepath.Join(dir, "70-api-v4-definition", "*.yaml"))

	if len(subs) == 0 || len(subs) != len(apis) {
		t.Fatalf("%d subscriptions for %d APIs", len(subs), len(apis))
	}

	sub, _ := os.ReadFile(subs[0])
	if !strings.Contains(string(sub), "applicationHrid: fake-app") || !strings.Contains(string(sub), "planHrid: fake-keys") ||
		!strings.Contains(string(sub), apply.NoteAnnotation) {
		t.Fatalf("subscription manifest:\n%s", sub)
	}

	readme, _ := os.ReadFile(filepath.Join(dir, "README.md"))
	if !strings.Contains(string(readme), "## Skipped") || !strings.Contains(string(readme), "fake-app.yaml") {
		t.Fatalf("README:\n%s", readme)
	}

	if !strings.Contains(stderr, "not exported (see skipped") || !strings.Contains(stderr, "AuthzEntity objects: synced from") {
		t.Fatalf("stderr: %s", stderr)
	}

	if m := r.fake.MutatingRequests(); len(m) != 0 {
		t.Fatalf("writes %v", m)
	}

	// the folder applies as one set: every subscription finds its plan.
	if _, err := apply.LoadWith([]string{dir}, nil, apply.LoadOptions{Recursive: true}); err != nil {
		t.Fatalf("the bundle does not load: %v", err)
	}

	exportAgain(t, dir)
}

// a second run refuses to overwrite, unless --force.
func exportAgain(t *testing.T, dir string) {
	t.Helper()

	if again, _ := runROOnFake(t, "export", "--all", "-d", dir); again.code != 6 {
		t.Fatalf("second run: exit %d", again.code)
	}

	if forced, _ := runROOnFake(t, "export", "--all", "-d", dir, "--force", "-o", "id"); forced.code != 0 {
		t.Fatalf("--force: exit %d", forced.code)
	}
}

func TestExportFromConsoleSubscriptionOnTheFake(t *testing.T) {
	const api = "136b15a5-871f-595d-89e0-c8a110c8b229"

	r, stderr := runROOnFake(t, "export", "--from-console", "subscription", gammafake.FakeSubscriptionID,
		"--parent", api, "-o", "yaml")
	if r.code != 0 || !strings.Contains(r.out, "planHrid: fake-keys") || !strings.Contains(r.out, "apiHrid: fake-api-136b15a5") ||
		!strings.Contains(stderr, "API keys are never exported") {
		t.Fatalf("exit %d\n%s\n%s", r.code, r.out, stderr)
	}
}

func TestExportAllUsage(t *testing.T) {
	for _, args := range [][]string{
		{"export", "--all"},
		{"export", "-d", "x"},
		{"export", "--all", "-d", "x", "Application", "a"},
		{"export", "--all", "-d", "x", "--from-console", "api"},
	} {
		if r, _ := runROOnFake(t, args...); r.code != 2 || len(r.fake.Requests()) != 0 {
			t.Errorf("%v: exit %d, %d requests", args, r.code, len(r.fake.Requests()))
		}
	}
}
