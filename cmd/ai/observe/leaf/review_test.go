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

package leaf

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/redact"
)

// TestMarkKeepsIdempotent: an idempotent declaration made before MarkWrite
// or MarkDangerous survives them (review F1: the catalogue said false).
func TestMarkKeepsIdempotent(t *testing.T) {
	for name, mark := range map[string]func(*cobra.Command, *aicmd.ConfirmOpts){
		"write":     func(c *cobra.Command, o *aicmd.ConfirmOpts) { MarkWrite(c, cmdmeta.TierDangerous, o) },
		"dangerous": func(c *cobra.Command, o *aicmd.ConfirmOpts) { MarkDangerous(c, o) },
	} {
		var opts aicmd.ConfirmOpts

		c := &cobra.Command{Use: "x"}
		cmdmeta.Idempotent(c, true)
		mark(c, &opts)

		if got := c.Annotations[cmdmeta.KeyIdempotent]; got != "true" {
			t.Errorf("%s: idempotent = %q after the mark", name, got)
		}

		plain := &cobra.Command{Use: "y"}
		mark(plain, &opts)

		if got := plain.Annotations[cmdmeta.KeyIdempotent]; got != "false" {
			t.Errorf("%s: undeclared idempotent = %q, want false", name, got)
		}
	}
}

// TestWriteFileForceResetsMode: --force over a world-readable file leaves a
// 0600 file (review SEC-WP12-05).
func TestWriteFileForceResetsMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes")
	}

	dir := t.TempDir()
	p := filepath.Join(dir, "export.json")

	if err := os.WriteFile(p, []byte("old content that is longer"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Chmod(p, 0o644); err != nil { //nolint:gosec // the test makes the file world-readable on purpose
		t.Fatal(err)
	}

	if n, err := WriteFile(p, []byte("{}"), true); err != nil || n != 2 {
		t.Fatalf("forced write: %d %v", n, err)
	}

	info, err := os.Lstat(p)
	if err != nil || info.Mode().Perm() != 0o600 || !info.Mode().IsRegular() {
		t.Fatalf("mode after --force: %v %v", info.Mode(), err)
	}

	if data, _ := os.ReadFile(p); string(data) != "{}" { //nolint:gosec // test file
		t.Fatalf("content %q", data)
	}

	if left, _ := filepath.Glob(filepath.Join(dir, ".gctl-export-*")); len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}

// TestRefuseMask: a body with the redaction mask is a usage error naming
// the paths; an allowed path passes (review SEC-WP12-02).
func TestRefuseMask(t *testing.T) {
	body := map[string]any{
		"name":     "n",
		"security": map[string]any{"ssl": map[string]any{"keyStore": map[string]any{"password": redact.Mask}}},
		"notifications": map[string]any{"destinations": []any{
			map[string]any{"target": "https://hooks.example.com/" + redact.Mask},
			map[string]any{"headers": map[string]any{"Authorization": "Bearer " + redact.Mask}},
		}},
	}

	err := RefuseMask(body, "notifications.destinations[].target")
	if clierr.Classify(err).Code != clierr.CodeUsage {
		t.Fatalf("masked body: %v", err)
	}

	msg := clierr.Classify(err).Message
	if !strings.Contains(msg, "security.ssl.keyStore.password") || !strings.Contains(msg, "notifications.destinations[].headers.Authorization") ||
		strings.Contains(msg, "destinations[].target") {
		t.Fatalf("message = %s", msg)
	}

	if err := RefuseMask(map[string]any{"target": redact.Mask, "name": "x"}, "target"); err != nil {
		t.Fatalf("allowed path refused: %v", err)
	}

	if err := RefuseMask(map[string]any{"name": "clean", "n": 1}); err != nil {
		t.Fatalf("clean body refused: %v", err)
	}

	if err := RefuseMask(nil); err != nil {
		t.Fatalf("nil body refused: %v", err)
	}
}

// TestRefuseUnknown: a typo is refused, read-only fields of the GET shape
// are tolerated (review F3).
func TestRefuseUnknown(t *testing.T) {
	writable, readOnly := []string{"enabled", "name"}, []string{"id", "version"}

	err := RefuseUnknown(map[string]any{"enable": true, "nmae": "x"}, writable, readOnly)
	if c := clierr.Classify(err); c.Code != clierr.CodeUsage || !strings.Contains(c.Message, "enable, nmae") {
		t.Fatalf("typo: %v", err)
	}

	if err := RefuseUnknown(map[string]any{"enabled": true, "id": "r1", "version": 3}, writable, readOnly); err != nil {
		t.Fatalf("known keys refused: %v", err)
	}
}
