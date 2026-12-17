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

package secretout

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/redact"
)

func TestMaskPathsMasksEveryPathAndReturnsTheValues(t *testing.T) {
	t.Cleanup(redact.ResetKnown)

	doc := `{"id":"a1","settings":{"oauth":{"clientId":"c","clientSecret":"cs-1"}},
"secrets":[{"id":"s1","secret":"cs-1"},{"id":"s2","secret":"cs-two-secret"},{"id":"s3","secret":""},{"id":"s4","secret":7},"x"],
"data":[{"key":"k-1"},{"key":"********"}],"n":12345678901234567890}`

	out, found := MaskPaths([]byte(doc), "settings.oauth.clientSecret", "secrets[].secret", "data[].key", "missing.path", "id.x", "data.key")

	s := string(out)
	for _, gone := range []string{"cs-1", "cs-two-secret", "k-1"} {
		if strings.Contains(s, gone) {
			t.Errorf("%q survived: %s", gone, s)
		}
	}

	if !strings.Contains(s, `"clientId":"c"`) || !strings.Contains(s, `"secret":7`) || !strings.Contains(s, "12345678901234567890") {
		t.Errorf("non-secret fields changed: %s", s)
	}

	got := make([]string, 0, len(found))
	for _, f := range found {
		got = append(got, f.UnsafeValue())
	}

	if strings.Join(got, ",") != "cs-1,cs-two-secret,k-1" {
		t.Fatalf("found %v", got)
	}

	// The values are registered with the known-secrets scrubber.
	if redact.ScrubKnownString("echo cs-two-secret") == "echo cs-two-secret" {
		t.Error("a found value is not registered")
	}

	top, found := MaskPaths([]byte(`[{"key":"k-9"},{"key":"k-10"}]`), "[].key")
	if strings.Contains(string(top), "k-9") || len(found) != 2 {
		t.Fatalf("top-level array: %s %d", top, len(found))
	}

	for _, in := range []string{"not json", `{"key":"k"}`} {
		if out, found := MaskPaths([]byte(in), "other"); string(out) != in || found != nil {
			t.Errorf("%q: %s %v", in, out, found)
		}
	}
}

func TestCheckPath(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "f")

	if err := os.WriteFile(existing, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	link := filepath.Join(dir, "l")
	if err := os.Symlink(filepath.Join(dir, "nowhere"), link); err != nil {
		t.Fatal(err)
	}

	if CheckPath("") != nil || CheckPath(filepath.Join(dir, "new")) != nil {
		t.Fatal("an empty or new path must pass")
	}

	for _, p := range []string{existing, link, dir, filepath.Join(dir, "no", "such", "file")} {
		if err := CheckPath(p); err == nil {
			t.Errorf("%s: no error", p)
		}
	}
}

//nolint:cyclop // one linear walk through the delivery cases
func TestDeliver(t *testing.T) {
	t.Cleanup(redact.ResetKnown)

	home := t.TempDir()
	t.Setenv("HOME", home)

	var errb bytes.Buffer

	if p, err := Deliver(&errb, nil, Delivery{Once: true}); p != "" || err != nil || errb.Len() != 0 {
		t.Fatalf("nothing found: %q %v %q", p, err, errb.String())
	}

	two := []Secret{New("v-one"), New("v-two")}

	file := filepath.Join(t.TempDir(), "s")
	if p, err := Deliver(&errb, two, Delivery{Path: file, What: "the client secret"}); p != file || err != nil {
		t.Fatalf("--secret-file: %q %v", p, err)
	}

	if data, _ := os.ReadFile(file); string(data) != "v-one\nv-two\n" { //nolint:gosec // test file
		t.Fatalf("file holds %q", data)
	}

	if !strings.Contains(errb.String(), "the client secret was written to "+file) || strings.Contains(errb.String(), "v-one") {
		t.Fatalf("stderr %q", errb.String())
	}

	if _, err := Deliver(&errb, two, Delivery{Path: file}); err == nil {
		t.Fatal("an existing --secret-file must be refused")
	}

	errb.Reset()

	p, err := Deliver(&errb, two[:1], Delivery{What: "the client secret", ID: "app/1 x", Once: true})
	if err != nil || !strings.HasPrefix(p, filepath.Join(home, ".gctl", "secrets", "client-secret-app-1-x-")) {
		t.Fatalf("automatic file %q %v", p, err)
	}

	if info, _ := os.Stat(filepath.Dir(p)); info.Mode().Perm() != 0o700 {
		t.Fatalf("secrets dir mode %v", info.Mode().Perm())
	}

	errb.Reset()

	if hp, herr := Deliver(&errb, two, Delivery{What: "the API key", Hint: "Use reveal."}); hp != "" || herr != nil ||
		!strings.Contains(errb.String(), "the API key is masked (********). Use reveal.") {
		t.Fatalf("hint: %q %v %q", hp, herr, errb.String())
	}

	errb.Reset()

	if _, err := Deliver(&errb, two, Delivery{What: "the API key"}); err != nil || errb.Len() != 0 {
		t.Fatalf("no hint: %v %q", err, errb.String())
	}

	// A group- or world-readable secrets directory is refused.
	if err := os.Chmod(filepath.Dir(p), 0o755); err != nil { //nolint:gosec // the test widens the mode on purpose
		t.Fatal(err)
	}

	if _, err := Deliver(&errb, two, Delivery{What: "the client secret", Once: true}); err == nil || !strings.Contains(err.Error(), "could not be written") {
		t.Fatalf("open secrets dir: %v", err)
	}
}

func TestAddFileFlag(t *testing.T) {
	var path string

	cmd := &cobra.Command{Use: "x"}
	AddFileFlag(cmd, &path, "the key")

	if f := cmd.Flags().Lookup(FlagName); f == nil || !strings.Contains(f.Usage, "Write the key to this new file") {
		t.Fatalf("flag %+v", f)
	}
}

func TestAutoDirWithoutHome(t *testing.T) {
	t.Setenv("HOME", "")

	if _, err := AutoDir(); err == nil {
		t.Skip("this platform finds a home directory without $HOME")
	}

	if _, err := Deliver(&bytes.Buffer{}, []Secret{New("v-three")}, Delivery{Once: true, What: "x"}); err == nil {
		t.Fatal("no home directory: the write must fail")
	}
}
