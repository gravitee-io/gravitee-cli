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
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

const value = "sk-test-secretout-0123456789"

func TestSecretNeverRenders(t *testing.T) {
	t.Cleanup(redact.ResetKnown)

	s := New(value)

	type holder struct {
		Key Secret `json:"key"`
		N   int    `json:"n"`
	}

	outs := []string{
		fmt.Sprint(s), fmt.Sprintf("%v %s %q %+v %#v %x", s, s, s, s, s, s), s.String(), s.GoString(),
		fmt.Sprintf("%v %+v", holder{Key: s}, &holder{Key: s}),
	}

	j, err := json.Marshal(holder{Key: s, N: 1})
	if err != nil {
		t.Fatal(err)
	}

	txt, _ := s.MarshalText()
	outs = append(outs, string(j), string(txt))

	for _, o := range outs {
		if strings.Contains(o, value) || !strings.Contains(o, Placeholder) {
			t.Errorf("rendered %q", o)
		}
	}

	if s.UnsafeValue() != value || s.Len() != len(value) || s.IsZero() {
		t.Fatal("the value is lost")
	}
}

func TestNewRegistersWithTheScrubber(t *testing.T) {
	t.Cleanup(redact.ResetKnown)

	_ = New(value)

	if got := redact.ScrubKnownString("echo " + value); strings.Contains(got, value) {
		t.Fatalf("not scrubbed: %q", got)
	}
}

func TestWriteFileIsPrivateAndExclusive(t *testing.T) {
	t.Cleanup(redact.ResetKnown)

	path := filepath.Join(t.TempDir(), "key")

	n, err := New(value).WriteFile(path, false)
	if err != nil || n != len(value)+1 {
		t.Fatalf("write: n=%d err=%v", n, err)
	}

	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v err %v", info.Mode().Perm(), err)
	}

	data, _ := os.ReadFile(path) //nolint:gosec // test file
	if string(data) != value+"\n" {
		t.Fatal("content differs")
	}

	_, err = New(value).WriteFile(path, false)
	if ce, ok := clierr.As(err); !ok || ce.Code != clierr.CodeUsage {
		t.Fatalf("existing file without --force: %v", err)
	}

	if _, err = New(value+"2").WriteFile(path, true); err != nil {
		t.Fatalf("--force: %v", err)
	}

	data, _ = os.ReadFile(path) //nolint:gosec // test file
	if string(data) != value+"2\n" {
		t.Fatal("--force did not replace the content")
	}
}

func TestWriteFileRefusesSymlinksAndDirs(t *testing.T) {
	t.Cleanup(redact.ResetKnown)

	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	link := filepath.Join(dir, "link")
	dangling := filepath.Join(dir, "dangling")

	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(filepath.Join(dir, "nowhere"), dangling); err != nil {
		t.Fatal(err)
	}

	for _, p := range []string{link, dangling, dir} {
		for _, force := range []bool{false, true} {
			if _, err := New(value).WriteFile(p, force); err == nil {
				t.Errorf("%s force=%v: written", filepath.Base(p), force)
			}
		}
	}

	if data, _ := os.ReadFile(target); string(data) != "x" { //nolint:gosec // test file
		t.Fatal("the link target was changed")
	}

	if _, err := os.Stat(filepath.Join(dir, "nowhere")); err == nil {
		t.Fatal("the dangling link target was created")
	}
}

func TestWriteFileRefusesEmpty(t *testing.T) {
	if _, err := (Secret{}).WriteFile(filepath.Join(t.TempDir(), "k"), false); err == nil {
		t.Fatal("an empty secret was written")
	}

	if _, err := New(value).WriteFile("", false); err == nil {
		t.Fatal("an empty path was accepted")
	}
}

func TestReadStdin(t *testing.T) {
	t.Cleanup(redact.ResetKnown)

	for in, want := range map[string]string{value + "\n": value, value + "\r\n": value, value: value} {
		cmd := &cobra.Command{}
		cmd.SetIn(bytes.NewBufferString(in))

		s, err := ReadStdin(cmd)
		if err != nil || s.UnsafeValue() != want {
			t.Fatalf("read %q: err %v", in, err)
		}

		if strings.Contains(redact.ScrubKnownString(want), want) {
			t.Fatal("the stdin secret is not registered with the scrubber")
		}
	}

	for _, in := range []string{"", "\n", strings.Repeat("a", MaxStdinBytes+1)} {
		cmd := &cobra.Command{}
		cmd.SetIn(bytes.NewBufferString(in))

		if _, err := ReadStdin(cmd); err == nil {
			t.Errorf("accepted %d bytes", len(in))
		}
	}
}
