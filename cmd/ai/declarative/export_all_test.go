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
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
)

// with nothing it can read, --all still writes a README, lists every
// skipped kind on stderr and exits 0 (never silent).
func TestExportAllWritesAReadmeAndSkips(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "out")

	r := runCmd(t, newStore().client(), "table", nil, "export", "--all", "-d", dir)
	if r.err != nil {
		t.Fatal(r.err)
	}

	if fi, err := os.Stat(filepath.Join(dir, "README.md")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("README: %v", err)
	}

	if out := r.stdout(); !strings.Contains(out, "exported "+dir) || !strings.Contains(out, "skipped: ") {
		t.Fatalf("stdout %q", out)
	}

	if e := r.stderr(); !strings.Contains(e, "skipped Application") || !strings.Contains(e, "not exported (see skipped") {
		t.Fatalf("stderr %q", e)
	}

	if len(r.mutating()) != 0 {
		t.Fatalf("writes %v", r.mutating())
	}

	// a file in the way of the README fails the run
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.MkdirAll(filepath.Join(blocked, "README.md"), 0o700); err != nil {
		t.Fatal(err)
	}

	if b := runCmd(t, newStore().client(), "json", nil, "export", "--all", "-d", blocked, "--force"); b.err == nil {
		t.Fatal("a directory named README.md was replaced")
	}

	// -d must be a directory it can create
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if f := runCmd(t, newStore().client(), "json", nil, "export", "--all", "-d", file); f.code() != 2 {
		t.Fatalf("-d on a file: %v", f.err)
	}
}

func TestExportAllUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"export", "--all"},
		{"export", "-d", "x"},
		{"export", "--all", "-d", "x", "Application", "a"},
		{"export", "--all", "-d", "x", "--hrid", "h"},
		{"export", "--all", "-d", "x", "-f", "out.yaml"},
		{"export", "--all", "-d", "x", "--format", "bogus"},
	} {
		r := runCmd(t, newStore().client(), "json", nil, args...)
		if r.code() != 2 || len(r.rec.Calls()) != 0 {
			t.Errorf("%v: %v, %d calls", args, r.err, len(r.rec.Calls()))
		}
	}
}

// oneAppClient serves one console application through the management v1
// list and get; every other read is a 404.
func oneAppClient() *client.FakeClient {
	return &client.FakeClient{GetFunc: func(p string) ([]byte, error) {
		path, _, _ := strings.Cut(p, "?")

		switch {
		case strings.HasSuffix(path, "/applications/_paged"):
			return []byte(`{"data":[{"id":"a-1","name":"Mobile App"}],"page":{"total_pages":1}}`), nil
		case strings.HasSuffix(path, "/applications/a-1"):
			return []byte(`{"id":"a-1","name":"Mobile App","description":"d","settings":{"app":{"client_id":"mobile"}}}`), nil
		}

		return nil, client.MapHTTPError(404, []byte(`{"message":"not found"}`))
	}}
}

// --all writes one 0600 manifest per object; a second run refuses to
// replace it without --force, replaces it with --force, and never writes
// through a symlink or into a file that stands where a kind folder goes.
func TestExportAllWritesObjects(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "out")
	manifest := filepath.Join(dir, "05-application", "mobile-app.yaml")

	r := runCmd(t, oneAppClient(), "json", nil, "export", "--all", "-d", dir)
	if r.err != nil {
		t.Fatal(r.err)
	}

	if fi, err := os.Stat(manifest); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("manifest: %v", err)
	}

	var out struct {
		Objects      int      `json:"objects"`
		Placeholders []string `json:"placeholders"`
		Skipped      []any    `json:"skipped"`
	}

	if err := json.Unmarshal([]byte(r.stdout()), &out); err != nil || out.Objects != 1 || len(out.Skipped) == 0 {
		t.Fatalf("stdout %s: %v", r.stdout(), err)
	}

	if again := runCmd(t, oneAppClient(), "json", nil, "export", "--all", "-d", dir); again.err == nil ||
		!strings.Contains(again.err.Error(), "exists") {
		t.Fatalf("an existing manifest was replaced without --force: %v", again.err)
	}

	if forced := runCmd(t, oneAppClient(), "table", nil, "export", "--all", "-d", dir, "--force"); forced.err != nil {
		t.Fatalf("--force: %v", forced.err)
	}

	link := filepath.Join(t.TempDir(), "link")
	if err := os.MkdirAll(filepath.Join(link, "05-application"), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(manifest, filepath.Join(link, "05-application", "mobile-app.yaml")); err != nil {
		t.Fatal(err)
	}

	if s := runCmd(t, oneAppClient(), "json", nil, "export", "--all", "-d", link, "--force"); s.code() != 2 {
		t.Fatalf("a symlink was written through: %v", s.err)
	}

	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.MkdirAll(blocked, 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(blocked, "05-application"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if b := runCmd(t, oneAppClient(), "json", nil, "export", "--all", "-d", blocked); b.code() != 2 {
		t.Fatalf("a file where the kind folder goes: %v", b.err)
	}
}
