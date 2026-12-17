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

// Package aie2e is the live e2e layer (L7) for gctl ai against a local Gamma
// stack. Credentials come ONLY from the environment (GCTL_APIM_URL,
// GCTL_APIM_TOKEN); the harness never reads a .env file and never prints the
// token. Every CLI run goes through the safety proxy (safetyproxy_test.go).
//
// Write approvals: G0-write and G0-nonpersist were granted on 2026-12-14
// (see writeApprovalGranted). The proxy still runs readonly unless a run
// asks for more: E2E_MODE=write with DR_E2E_ALLOW_WRITES=1, or
// E2E_MODE=nonpersist with E2E_ALLOW_NONPERSIST=1. In write mode it allows
// changes to this run's dr-e2e-<runid8>- objects only, and the run sweeps
// what it created before it exits (finish).
package aie2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gravitee.io/gctl/internal/redact"
)

// Approvals recorded by the stack owner. Flip only with a written approval.
//
// Both were granted in the plan amendment of 2026-12-14 ("G0-write APPROVED",
// "G0-nonpersist APPROVED"): live e2e may create, update, deploy and delete
// objects whose name, hrid or context path starts with dr-e2e-<runid8>-,
// fenced by the safety proxy and torn down by the run that created them, and
// may make validate / evaluate / dryRun calls. Nothing else may change.
const (
	writeApprovalGranted      = true // G0-write, amendment 2026-12-14
	nonpersistApprovalGranted = true // G0-nonpersist, amendment 2026-12-14
)

// CLIVersion is stamped into the e2e binaries.
const CLIVersion = "0.0.0-e2e"

var (
	liveURL     string
	liveToken   string
	runID       string
	binDir      string
	evidenceDir string
	proxy       *SafetyProxy
	evidenceMu  sync.Mutex
	tagCounter  atomic.Int64
)

func repoRoot() string {
	_, file, _, _ := runtime.Caller(0)

	return filepath.Join(filepath.Dir(file), "..", "..")
}

// runIDRE is the shape of a run id: 8 lowercase hex characters.
var runIDRE = regexp.MustCompile(`^[0-9a-f]{8}$`)

// newRunID returns E2E_RUN_ID when it is a valid run id AND the run is a
// sweep (E2E_RUN_SWEEP=1, set by make e2e-gamma-sweep), to clean up what a
// crashed run of yours left behind; else a fresh random one. A test run
// never adopts a given run id (review V-07): its teardown would delete that
// run's objects, and another work package may be running it live.
func newRunID() string {
	if v := os.Getenv("E2E_RUN_ID"); v != "" {
		if runIDRE.MatchString(v) && os.Getenv("E2E_RUN_SWEEP") == "1" {
			return v
		}

		fmt.Fprintln(os.Stderr, "e2e: E2E_RUN_ID is used only by make e2e-gamma-sweep (E2E_RUN_SWEEP=1); using a fresh run id")
	}

	var b [4]byte

	_, _ = rand.Read(b[:])

	return hex.EncodeToString(b[:])
}

// runPrefix is the name prefix of every object this run may create.
func runPrefix() string {
	return "dr-e2e-" + runID + "-"
}

// defaultEvidenceBase is the private evidence folder of the design workspace
// (amendment 2026-12-14): $HOME/dream-room/evidence. It is outside the repo.
func defaultEvidenceBase() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(os.TempDir(), "gctl-e2e-runs")
	}

	return filepath.Join(home, "dream-room", "evidence")
}

// liveMode picks the fence mode. It is readonly unless the approval is
// recorded AND the run asks for the mode AND sets that mode's switch.
func liveMode() fenceMode {
	switch os.Getenv("E2E_MODE") {
	case "write":
		if writeApprovalGranted && os.Getenv("DR_E2E_ALLOW_WRITES") == "1" {
			return modeWrite
		}

		fmt.Fprintln(os.Stderr, "e2e: write mode requested without G0-write or DR_E2E_ALLOW_WRITES=1; running readonly")
	case "nonpersist":
		if nonpersistApprovalGranted && os.Getenv("E2E_ALLOW_NONPERSIST") == "1" {
			return modeNonpersist
		}

		fmt.Fprintln(os.Stderr, "e2e: nonpersist mode requested without G0-nonpersist or E2E_ALLOW_NONPERSIST=1; running readonly")
	}

	return modeReadonly
}

func TestMain(m *testing.M) {
	liveURL = strings.TrimRight(os.Getenv("GCTL_APIM_URL"), "/")
	liveToken = os.Getenv("GCTL_APIM_TOKEN")
	runID = newRunID()

	setBases()

	// Evidence goes to $E2E_EVIDENCE_DIR/<runId>; the default base is
	// $HOME/dream-room/evidence (amendment 2026-12-14), private and outside
	// the repo.
	base := os.Getenv("E2E_EVIDENCE_DIR")
	if base == "" {
		base = defaultEvidenceBase()
	}

	evidenceDir = filepath.Join(base, runID)

	dir, err := os.MkdirTemp("", "gctl-e2e-bin-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		os.Exit(1)
	}

	binDir = dir

	if err = buildBinaries(); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: build failed:", err)
		os.Exit(1)
	}

	if liveURL != "" {
		proxy, err = NewSafetyProxy(liveURL, liveMode(), runID)
		if err != nil {
			fmt.Fprintln(os.Stderr, "e2e:", err)
			os.Exit(1)
		}
	}

	code := m.Run()
	code = finish(code)

	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func buildBinaries() error {
	for out, pkg := range map[string]string{"gctl": ".", "gctl-ro": "./cmd/gctl-ro"} {
		build := exec.CommandContext(context.Background(), "go", "build", "-ldflags", "-X main.version="+CLIVersion, "-o", filepath.Join(binDir, out), pkg)
		build.Dir = repoRoot()
		build.Stdout, build.Stderr = os.Stderr, os.Stderr

		if err := build.Run(); err != nil {
			return err
		}
	}

	return nil
}

// finish writes the proxy log and fails the run on any fence violation or
// any forwarded non-GET request.
func finish(code int) int {
	if proxy == nil {
		fmt.Fprintf(os.Stderr, "e2e: run %s: no GCTL_APIM_URL, live tests skipped (pending G0-pat)\n", runID)

		return code
	}

	defer proxy.Close()

	// Teardown: in write mode the run deletes whatever of ITS OWN objects
	// is left (dr-e2e-<runid8>- only; other runs are never touched), and
	// fails when something it created survives.
	// A target that cannot be listed leaves the count unknown, and an
	// unknown count fails the run (review V-03).
	leftover := 0
	if proxy.mode == modeWrite {
		found, remaining, err := sweepRun(func(format string, args ...any) {
			fmt.Fprintf(os.Stderr, "e2e: "+format+"\n", args...)
		}, true)
		leftover = remaining

		if err != nil {
			leftover = max(leftover, 1)
			fmt.Fprintf(os.Stderr, "e2e: run %s teardown sweep: found=%d remaining=unknown (%v)\n", runID, found, err)
		} else {
			fmt.Fprintf(os.Stderr, "e2e: run %s teardown sweep: found=%d remaining=%d\n", runID, found, remaining)
		}
	}

	if err := proxy.WriteLog(evidenceDir); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: could not write the request log:", err)
	}

	for _, v := range proxy.Violations() {
		fmt.Fprintf(os.Stderr, "FENCE-VIOLATION %s %s (test %s)\n", v.Method, v.Path, v.Test)
	}

	nonGET := proxy.ForwardedNonGET()
	fmt.Fprintf(os.Stderr, "e2e: run %s mode=%s requests=%d forwardedNonGET=%d violations=%d evidence=%s\n",
		runID, proxy.mode, len(proxy.Records()), nonGET, len(proxy.Violations()), evidenceDir)

	if len(proxy.Violations()) > 0 || (proxy.mode == modeReadonly && nonGET > 0) || leftover > 0 {
		return 1
	}

	return code
}

// requireLive skips a live test when no PAT is configured.
func requireLive(t *testing.T) {
	t.Helper()

	if liveURL == "" || liveToken == "" || proxy == nil {
		t.Skip("pending G0-pat: GCTL_APIM_URL and GCTL_APIM_TOKEN are not set")
	}
}

// requireWrite skips a test that needs to change the stack.
func requireWrite(t *testing.T) {
	t.Helper()
	requireLive(t)

	if proxy.mode != modeWrite {
		t.Skip("G0-write not approved")
	}
}

// Result is one CLI run with the streams kept apart.
type Result struct {
	Stdout string
	Stderr string
	Code   int
}

// CLIOpts controls one CLI run.
type CLIOpts struct {
	Env     map[string]string
	Token   string // overrides the PAT (e.g. a bogus one)
	NoCreds bool   // run without GCTL_APIM_URL/TOKEN
	Dir     string // working directory (default: the test's)
}

// runCLI runs bin through the safety proxy. The env is built from scratch:
// the child never inherits the parent's GCTL_* or HOME.
func runCLI(t *testing.T, acceptanceID string, opts CLIOpts, bin string, args ...string) Result {
	t.Helper()

	tag := fmt.Sprintf("dr-e2e-%s-t%d", runID, tagCounter.Add(1))
	if proxy != nil {
		proxy.Tag(tag, t.Name())
	}

	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GCTL_AGENT=" + tag}

	if !opts.NoCreds && proxy != nil {
		token := liveToken
		if opts.Token != "" {
			token = opts.Token
		}

		env = append(env, "GCTL_APIM_URL="+proxy.URL(), "GCTL_APIM_TOKEN="+token)
	}

	for k, v := range opts.Env {
		env = append(env, k+"="+v)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, filepath.Join(binDir, bin), args...)
	cmd.Env = env
	cmd.Dir = opts.Dir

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
		t.Fatalf("run %s: %v", bin, err)
	}

	writeEvidence(t, acceptanceID, bin, args, res, time.Since(start))

	return res
}

func writeEvidence(t *testing.T, acceptanceID, bin string, args []string, res Result, d time.Duration) {
	t.Helper()

	sum := sha256.Sum256([]byte(res.Stdout))
	first, _, _ := strings.Cut(res.Stderr, "\n")

	line, _ := json.Marshal(map[string]any{
		"test": t.Name(), "acceptanceId": acceptanceID, "argv": append([]string{bin}, args...),
		"exitCode": res.Code, "stdoutSha256": hex.EncodeToString(sum[:]), "stdoutBytes": len(res.Stdout),
		"stderrFirstLine": redact.Truncate(redact.Sanitize(redact.String(first)), 200), "durationMs": d.Milliseconds(),
	})

	evidenceMu.Lock()
	defer evidenceMu.Unlock()

	if err := os.MkdirAll(evidenceDir, 0o700); err != nil {
		return
	}

	f, err := os.OpenFile(filepath.Join(evidenceDir, "evidence.ndjson"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()

	_, _ = f.Write(append(line, '\n'))
}

// rawGet is the harness's independent cross-check client. It sends GET only
// and never logs a body. Like every live request it goes through the safety
// proxy, so it is fenced and recorded in requests.ndjson (review SEC3-R3-06).
func rawGet(t *testing.T, path string) (int, []byte) {
	t.Helper()

	return rawDo(t, http.MethodGet, path)
}

// rawClient never follows a redirect (Go re-sends Authorization on a
// same-host redirect, even from https to http, so a redirect is returned as
// the response instead) and never uses HTTP(S)_PROXY: its only peer is the
// loopback safety proxy.
var rawClient = &http.Client{
	Transport: &http.Transport{Proxy: nil},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func rawDo(t *testing.T, method, path string) (int, []byte) {
	t.Helper()

	if method != http.MethodGet {
		panic("e2e raw client: rawDo is GET only (use rawDoJSON for a fenced write), got " + method)
	}

	status, body, err := rawRequest(method, path, nil, rawTag(t))
	if err != nil {
		t.Fatalf("raw GET %s failed (%v)", path, err)
	}

	return status, body
}

// rawDoJSON sends one request with a JSON body through the safety proxy,
// for e2e fixtures that another work package's leaf would create (07
// P1b-11). The fence decides: outside write mode, or for an object that is
// not this run's, it answers 403 and the run fails with a FENCE-VIOLATION.
// The body is never logged.
func rawDoJSON(t *testing.T, method, path string, body any) (int, []byte) {
	t.Helper()

	var payload []byte

	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			t.Fatalf("raw %s %s: body does not encode", method, path)
		}
	}

	status, out, err := rawRequest(method, path, payload, rawTag(t))
	if err != nil {
		t.Fatalf("raw %s %s failed (%v)", method, path, err)
	}

	return status, out
}

// rawTag maps a fresh agent tag to the test, so the proxy log names it.
func rawTag(t *testing.T) string {
	tag := fmt.Sprintf("dr-e2e-%s-r%d", runID, tagCounter.Add(1))
	if proxy != nil {
		proxy.Tag(tag, t.Name())
	}

	return tag
}

// errNoProxy is returned when a raw request is made without a live proxy.
var errNoProxy = errors.New("no safety proxy (GCTL_APIM_URL is not set)")

// rawRequest sends one request to the safety proxy with the PAT. Transport
// errors are reported by type only: they can quote the URL.
func rawRequest(method, path string, body []byte, tag string) (int, []byte, error) {
	if proxy == nil {
		return 0, nil, errNoProxy
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, proxy.URL()+path, reader)
	if err != nil {
		return 0, nil, errors.New("invalid request")
	}

	req.Header.Set("Authorization", "Bearer "+liveToken)
	req.Header.Set("User-Agent", "gctl-e2e-raw (agent="+tag+")")

	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := rawClient.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("transport error %T", err)
	}
	defer resp.Body.Close()

	out, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))

	return resp.StatusCode, out, nil
}

// fingerprint identifies a value in a failure message without printing it:
// the raw side is unredacted, so it may hold a secret (review SR2-10).
func fingerprint(v string) string {
	sum := sha256.Sum256([]byte(v))

	return fmt.Sprintf("sha256:%s len:%d", hex.EncodeToString(sum[:6]), len(v))
}

// sandwich implements the 05 §6.4 rule: raw A, CLI, raw B; pass when A == B
// and the CLI equals A. Drift is retried 3 times, then skipped. Values are
// reported as fingerprints only.
func sandwich(t *testing.T, raw, cli func() string) {
	t.Helper()

	var a, c, b string

	for range 3 {
		a, c, b = raw(), cli(), raw()
		if a == b {
			if c != a {
				t.Fatalf("CLI value differs from the raw value (cli %s, raw %s)", fingerprint(c), fingerprint(a))
			}

			return
		}
	}

	t.Skipf("external-drift: raw values changed during the sandwich (%s -> %s)", fingerprint(a), fingerprint(b))
}

// eventually polls fn until it holds or the deadline passes (no fixed sleeps).
func eventually(t *testing.T, deadline, interval time.Duration, fn func() (bool, string)) {
	t.Helper()

	end := time.Now().Add(deadline)

	var observed string

	for time.Now().Before(end) {
		var ok bool
		if ok, observed = fn(); ok {
			return
		}

		time.Sleep(interval)
	}

	t.Fatalf("condition not met within %s; last observed: %s", deadline, observed)
}

// assertNoSecrets fails when CLI output carries a secret. On stdout (one
// JSON document) a secret-keyed value must be masked or a single reference,
// and no string may match a value pattern. On stderr no text may match a
// value pattern. Neither stream may contain the live token. It reports
// paths, lengths and rule names only, never values (review SR2-10).
func assertNoSecrets(t *testing.T, stdout, stderr string) {
	t.Helper()

	if liveToken != "" && strings.Contains(stdout+stderr, liveToken) {
		t.Errorf("the live token appears in the CLI output (rule: live-token)")
	}

	if redact.String(stderr) != stderr {
		t.Errorf("stderr matches a secret value pattern (length %d)", len(stderr))
	}

	var doc any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("output is not JSON")
	}

	var walk func(path string, v any)

	walk = func(path string, v any) {
		switch n := v.(type) {
		case map[string]any:
			for k, c := range n {
				if s, ok := c.(string); ok && redact.IsSecretKey(k) && s != "" && s != redact.Mask && !redact.IsReference(s) {
					t.Errorf("unmasked secret at %s/%s (length %d)", path, k, len(s))
				}

				walk(path+"/"+k, c)
			}
		case []any:
			for i, c := range n {
				walk(fmt.Sprintf("%s/%d", path, i), c)
			}
		case string:
			if redact.String(n) != n {
				t.Errorf("value at %s matches a secret value pattern (length %d)", path, len(n))
			}
		}
	}

	walk("", doc)
}

// requestsOf returns the proxy records of the current test.
func requestsOf(t *testing.T) []ProxyRecord {
	t.Helper()

	var out []ProxyRecord

	for _, r := range proxy.Records() {
		if r.Test == t.Name() {
			out = append(out, r)
		}
	}

	return out
}

func getenv(k string) string { return os.Getenv(k) }
