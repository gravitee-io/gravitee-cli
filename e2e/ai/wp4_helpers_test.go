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

//go:build e2e_gamma

package aie2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Shared helpers of the wp4-llm live tests (L4.*, L4b.*).

// runIn is runCLI with a stdin (secrets are read from stdin, 07 P1b-5).
// The env is built from scratch like runCLI's; the stdin value is never
// logged (evidence keeps argv, exit code and hashes only).
func runIn(t *testing.T, acceptanceID, stdin string, args ...string) Result {
	t.Helper()

	tag := fmt.Sprintf("dr-e2e-%s-t%d", runID, tagCounter.Add(1))
	if proxy != nil {
		proxy.Tag(tag, t.Name())
	}

	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GCTL_AGENT=" + tag}
	if proxy != nil {
		env = append(env, "GCTL_APIM_URL="+proxy.URL(), "GCTL_APIM_TOKEN="+liveToken)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, filepath.Join(binDir, "gctl"), args...)
	cmd.Env = env
	cmd.Stdin = strings.NewReader(stdin)

	var stdout, stderr bytes.Buffer

	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	start := time.Now()
	err := cmd.Run()
	res := Result{Stdout: stdout.String(), Stderr: stderr.String()}

	var exitErr *exec.ExitError

	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		res.Code = exitErr.ExitCode()
	default:
		t.Fatalf("run gctl: %v", err)
	}

	writeEvidence(t, acceptanceID, "gctl", args, res, time.Since(start))

	return res
}

// gctl runs `gctl ai <args> -o json` and requires the exit code.
func gctl(t *testing.T, id string, code int, args ...string) Result {
	t.Helper()

	return gctlIn(t, id, "", code, args...)
}

func gctlIn(t *testing.T, id, stdin string, code int, args ...string) Result {
	t.Helper()

	r := runIn(t, id, stdin, append(append([]string{"ai"}, args...), "-o", "json")...)
	if r.Code != code {
		t.Fatalf("%s: gctl ai %s: exit %d, want %d (%s)", id, strings.Join(args[:min(3, len(args))], " "), r.Code, code, errCode(r.Stderr))
	}

	return r
}

// errCode is the error envelope's code and technical code, never its text.
func errCode(stderr string) string {
	var env struct {
		Error struct {
			Code          string `json:"code"`
			TechnicalCode string `json:"technicalCode"`
		} `json:"error"`
	}

	_ = json.Unmarshal([]byte(stderr), &env)

	return "code=" + env.Error.Code + " technicalCode=" + env.Error.TechnicalCode
}

// confirmed runs a W/D leaf the agent way: --dry-run for the plan and its
// token, then the same command with --confirm, and returns the result.
func confirmed(t *testing.T, id, stdin string, args ...string) Result {
	t.Helper()

	dry := gctlIn(t, id, stdin, 0, append(args, "--dry-run")...)
	plan := doc(t, dry)

	tok, _ := plan["confirmToken"].(string)
	if tok == "" {
		t.Fatalf("%s: the dry-run plan has no token", id)
	}

	return gctlIn(t, id, stdin, 0, append(args, "--confirm", tok)...)
}

// doc checks stdout for leaks and decodes it: an object, or an empty map
// for a JSON array (sections such as plans and endpoint-groups).
func doc(t *testing.T, r Result) map[string]any {
	t.Helper()
	assertNoSecrets(t, r.Stdout, r.Stderr)

	var v any
	if err := json.Unmarshal([]byte(r.Stdout), &v); err != nil {
		t.Fatalf("stdout is not one JSON document")
	}

	m, _ := v.(map[string]any)
	if m == nil {
		m = map[string]any{}
	}

	return m
}

// mutationsDuring counts the non-GET requests the proxy forwarded while fn
// ran (the idempotency proof of 05 WP6 (a): the safety-proxy log).
func mutationsDuring(fn func()) []ProxyRecord {
	before := len(proxy.Records())

	fn()

	var out []ProxyRecord

	for _, r := range proxy.Records()[before:] {
		if r.Method != http.MethodGet && !r.Blocked {
			out = append(out, r)
		}
	}

	return out
}

// secretValue is a synthetic secret for this run (never printed).
func secretValue(t *testing.T) string {
	t.Helper()

	var b [16]byte

	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}

	return "drsynthetic-" + hex.EncodeToString(b[:])
}

// rawObject GETs a path and decodes the object (status must be 200).
func rawObject(t *testing.T, path string) map[string]any {
	t.Helper()

	status, body := rawGet(t, path)
	if status != http.StatusOK {
		t.Fatalf("raw GET: %d", status)
	}

	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal("raw GET: not a JSON object")
	}

	return m
}

func strOf(m map[string]any, k string) string {
	s, _ := m[k].(string)

	return s
}

func listOf(v any) []any {
	l, _ := v.([]any)

	return l
}

func objOf(v any) map[string]any {
	m, _ := v.(map[string]any)

	return m
}

// writeFile writes a body file in the test's temp dir.
func writeFile(t *testing.T, name string, v any) string {
	t.Helper()

	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}

	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

func jsonUnmarshal(s string, v any) error { return json.Unmarshal([]byte(s), v) }

// jsonNumber renders a decoded JSON number the same way on both sides of a
// comparison.
func jsonNumber(v any) string {
	switch n := v.(type) {
	case float64:
		return fmt.Sprintf("%g", n)
	case nil:
		return "<none>"
	default:
		return fmt.Sprint(n)
	}
}
