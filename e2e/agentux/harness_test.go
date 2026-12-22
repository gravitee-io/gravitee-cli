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

//go:build agentux

// Package agentux is the black-box agent-UX layer: the real gctl and
// gctl-ro binaries run as subprocesses against the gammafake replay server.
// It needs no stack and no licence, so it can run in public CI (make
// test-agentux). foundation owns this harness; verify adds the AX-01…AX-17
// tests in their own files.
package agentux

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"gravitee.io/gctl/internal/testutil/gammafake"
)

// CLIVersion is stamped into the test binaries.
const CLIVersion = "0.0.0-agentux"

var binDir string

func repoRoot() string {
	_, file, _, _ := runtime.Caller(0)

	return filepath.Join(filepath.Dir(file), "..", "..")
}

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "gctl-agentux-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "agentux:", err)
		os.Exit(1)
	}

	binDir = dir

	for out, pkg := range map[string]string{"gctl": ".", "gctl-ro": "./cmd/gctl-ro"} {
		build := exec.CommandContext(context.Background(), "go", "build", "-ldflags", "-X main.version="+CLIVersion, "-o", filepath.Join(dir, out), pkg)
		build.Dir = repoRoot()
		build.Stdout, build.Stderr = os.Stderr, os.Stderr

		if err := build.Run(); err != nil {
			fmt.Fprintln(os.Stderr, "agentux: build failed:", err)
			os.Exit(1)
		}
	}

	code := m.Run()

	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// Result is one subprocess run, streams kept apart.
type Result struct {
	Stdout   string
	Stderr   string
	Duration time.Duration
	Code     int
}

// Opts controls one run.
type Opts struct {
	// Env adds variables. The child never inherits the parent's GCTL_*.
	Env map[string]string
	// Stdin is the child's stdin; nil means /dev/null.
	Stdin io.Reader
	// Timeout kills the child (default 10s, AX-01).
	Timeout time.Duration
	// NoFake leaves GCTL_APIM_URL/TOKEN unset (no context).
	NoFake bool
	// Dir is the child's working directory (default: the test's), so a
	// command that writes a file never writes into the repository.
	Dir string
}

// Run executes bin ("gctl" or "gctl-ro") against fake.
func Run(t *testing.T, fake *gammafake.Server, bin string, opts Opts, args ...string) Result {
	t.Helper()

	timeout := opts.Timeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, filepath.Join(binDir, bin), args...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}

	if fake != nil && !opts.NoFake {
		cmd.Env = append(cmd.Env, "GCTL_APIM_URL="+fake.URL, "GCTL_APIM_TOKEN="+fake.Token)
	}

	for k, v := range opts.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}

	var stdout, stderr bytes.Buffer

	cmd.Stdout, cmd.Stderr, cmd.Stdin = &stdout, &stderr, opts.Stdin
	cmd.Dir = opts.Dir
	cmd.WaitDelay = 2 * time.Second

	start := time.Now()
	err := cmd.Run()
	res := Result{Stdout: stdout.String(), Stderr: stderr.String(), Duration: time.Since(start)}

	var exitErr *exec.ExitError

	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		res.Code = exitErr.ExitCode()
	default:
		t.Fatalf("run %s %v: %v", bin, args, err)
	}

	if ctx.Err() != nil {
		t.Fatalf("%s %v did not finish within %s (prompt or stdin read?)", bin, args, timeout)
	}

	return res
}

// Envelope decodes a stderr error envelope.
func Envelope(t *testing.T, stderr string) map[string]any {
	t.Helper()

	var env map[string]map[string]any
	if err := json.Unmarshal([]byte(stderr), &env); err != nil {
		t.Fatalf("stderr is not one JSON error envelope: %v\n%s", err, stderr)
	}

	return env["error"]
}

// The harness self-tests below prove the plumbing end to end; verify owns
// the full AX suite.

func TestHarnessVersionAgainstFake(t *testing.T) {
	fake := gammafake.New(t)

	res := Run(t, fake, "gctl", Opts{Env: map[string]string{"GCTL_AGENT": "agentux"}}, "ai", "version", "-o", "json")
	if res.Code != 0 {
		t.Fatalf("exit %d: %s", res.Code, res.Stderr)
	}

	dec := json.NewDecoder(strings.NewReader(res.Stdout))

	var out struct {
		Server struct {
			APIM string `json:"apim"`
		} `json:"server"`
		Verified bool `json:"verified"`
	}

	if err := dec.Decode(&out); err != nil || dec.More() || out.Server.APIM != "4.14.3" || !out.Verified {
		t.Fatalf("stdout is not exactly one version document: %v %q", err, res.Stdout)
	}

	// Two reads: the modules, then the gateway instances (their versions).
	reqs := fake.Requests()
	if len(reqs) != 2 {
		t.Fatalf("request log = %+v", reqs)
	}

	for _, r := range reqs {
		if r.Method != "GET" || r.UserAgent != "gctl/"+CLIVersion+" (agent=agentux)" || len(r.InvocationID) != 36 {
			t.Fatalf("request log = %+v", reqs)
		}
	}
}

func TestHarnessContractBasics(t *testing.T) {
	fake := gammafake.New(t)

	if r := Run(t, fake, "gctl", Opts{}, "ai", "frob", "-o", "json"); r.Code != 2 || Envelope(t, r.Stderr)["code"] != "USAGE" || r.Stdout != "" {
		t.Fatalf("unknown subcommand: exit %d stdout %q stderr %s", r.Code, r.Stdout, r.Stderr)
	}

	if r := Run(t, fake, "gctl", Opts{}, "ai", "version", "--help"); r.Code != 0 || !strings.Contains(r.Stdout, "Usage:") {
		t.Fatalf("--help: exit %d", r.Code)
	}

	if r := Run(t, fake, "gctl", Opts{Env: map[string]string{"GCTL_APIM_TOKEN": "bogus"}}, "ai", "version", "-o", "json"); r.Code != 3 || Envelope(t, r.Stderr)["code"] != "AUTH" {
		t.Fatalf("bogus token: exit %d %s", r.Code, r.Stderr)
	}

	before := len(fake.Requests())
	if r := Run(t, fake, "gctl", Opts{NoFake: true}, "ai", "version", "-o", "json"); r.Code != 3 {
		t.Fatalf("no context: exit %d, want 3", r.Code)
	}

	if len(fake.Requests()) != before {
		t.Fatal("no-context run made an HTTP request")
	}

	if r := Run(t, fake, "gctl-ro", Opts{}, "ai", "authz", "policy", "create"); r.Code != 2 {
		t.Fatalf("gctl-ro ai authz policy create: exit %d, want 2", r.Code)
	}

	if len(fake.MutatingRequests()) != 0 {
		t.Fatalf("mutating requests: %v", fake.MutatingRequests())
	}
}

// TestHarnessNeverReadsStdin: a pipe that never closes must not block a
// command that takes no stdin input (AX-02).
func TestHarnessNeverReadsStdin(t *testing.T) {
	fake := gammafake.New(t)

	// An *os.File pipe goes straight to the child (no copy goroutine), and the
	// write end stays open for the whole run.
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	defer pr.Close()
	defer pw.Close()

	if r := Run(t, fake, "gctl", Opts{Stdin: pr, Timeout: 5 * time.Second}, "ai", "version", "-o", "json"); r.Code != 0 {
		t.Fatalf("exit %d", r.Code)
	}
}

func TestHarnessTransientFault(t *testing.T) {
	fake := gammafake.New(t)
	fake.Fault("GET", "/gamma/organizations/{org}/environments/{env}/modules", gammafake.Fault{Status: 503})

	r := Run(t, fake, "gctl", Opts{}, "ai", "version", "-o", "json")
	if env := Envelope(t, r.Stderr); r.Code != 9 || env["retryable"] != true {
		t.Fatalf("503: exit %d envelope %v", r.Code, env)
	}
}
