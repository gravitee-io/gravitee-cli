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

package agentux

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strings"
	"testing"
	"time"

	"gravitee.io/gctl/internal/testutil/gammafake"
)

const (
	axModules = "/gamma/organizations/{org}/environments/{env}/modules"
	axAIM     = axModules + "/aim"
	axProxyID = "600c04be-e2f4-5d1e-b27c-914c8a67bb75"
)

// AX-05: the exit-code matrix (05 §7.3) through the real binary: each
// server answer gives exactly its exit code and envelope code.
func TestAX05ExitCodeMatrix(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		exit   int
		code   string
	}{
		{"401 empty body", 401, "", 3, "AUTH"},
		{"403", 403, `{"message":"forbidden","http_status":403}`, 4, "FORBIDDEN"},
		{"404 AIM", 404, `{"http_status":404,"message":"Proxy not found."}`, 5, "NOT_FOUND"},
		{"409", 409, `{"http_status":409,"message":"conflict"}`, 6, "CONFLICT"},
		{"400", 400, `{"http_status":400,"message":"bad"}`, 7, "INVALID"},
		{"503", 503, "", 9, "TRANSIENT"},
	}

	for _, c := range cases {
		fake := gammafake.New(t)
		fake.Fault("GET", axAIM+"/mcp-proxies/{id}", gammafake.Fault{Status: c.status, Body: []byte(c.body)})

		r := Run(t, fake, "gctl", Opts{}, "ai", "mcp-proxy", "get", axProxyID, "-o", "json")
		if env := Envelope(t, r.Stderr); r.Code != c.exit || env["code"] != c.code || r.Stdout != "" {
			t.Errorf("%s: exit %d code %v, want %d %s", c.name, r.Code, env["code"], c.exit, c.code)
		}
	}

	fake := gammafake.New(t)
	for _, c := range []struct {
		args []string
		exit int
	}{
		{[]string{"ai", "mcp-proxy", "get", axProxyID}, 0},
		{[]string{"ai", "mcp-proxy", "list", "--frob"}, 2},
		{[]string{"ai", "doctor", "--check", "nope"}, 2},
	} {
		if r := Run(t, fake, "gctl", Opts{}, append(c.args, "-o", "json")...); r.Code != c.exit {
			t.Errorf("%v: exit %d, want %d", c.args, r.Code, c.exit)
		}
	}

	if r := Run(t, fake, "gctl-ro", Opts{}, "ai", "authz", "policy", "create", "-o", "json"); r.Code != 2 {
		t.Errorf("gctl-ro write verb: exit %d, want 2 (unknown command)", r.Code)
	}
}

// AX-07: the same argv against the same fake twice gives byte-identical
// stdout (after normalising invocation ids and timestamps).
func TestAX07Determinism(t *testing.T) {
	fake := gammafake.New(t)

	for _, argv := range [][]string{
		{"ai", "mcp-proxy", "list"}, {"ai", "mcp-proxy", "get", axProxyID}, {"ai", "version"},
		{"ai", "capabilities"}, {"ai", "llm-proxy", "list"}, {"ai", "status"},
	} {
		for _, format := range []string{"json", "yaml", "table"} {
			args := append(append([]string{}, argv...), "-o", format)
			a := Run(t, fake, "gctl", Opts{}, args...)
			b := Run(t, fake, "gctl", Opts{}, args...)

			if a.Code != b.Code || normalise(a.Stdout) != normalise(b.Stdout) {
				t.Errorf("%v: two runs differ (exit %d/%d)", args, a.Code, b.Code)
			}
		}
	}
}

func normalise(s string) string {
	for _, re := range []string{`"invocationId":\s*"[0-9a-f-]{36}"`, `\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})`} {
		s = mustRE(re).ReplaceAllString(s, "<X>")
	}

	return s
}

// AX-12 (rewritten, 06 §2.3): -o beats GCTL_OUTPUT; inside ai a GCTL_ORG
// that conflicts with --org exits 2, and equal values pass.
func TestAX12Precedence(t *testing.T) {
	fake := gammafake.New(t)

	r := Run(t, fake, "gctl", Opts{Env: map[string]string{"GCTL_OUTPUT": "yaml"}}, "ai", "version", "-o", "json")
	if r.Code != 0 || !json.Valid([]byte(r.Stdout)) {
		t.Fatalf("-o json under GCTL_OUTPUT=yaml: exit %d %.80q", r.Code, r.Stdout)
	}

	if r := Run(t, fake, "gctl", Opts{Env: map[string]string{"GCTL_OUTPUT": "json"}}, "ai", "version"); !json.Valid([]byte(r.Stdout)) {
		t.Fatalf("GCTL_OUTPUT=json alone is not JSON: %.80q", r.Stdout)
	}

	if r := Run(t, fake, "gctl", Opts{Env: map[string]string{"GCTL_ORG": "A"}}, "ai", "version", "--org", "B", "-o", "json"); r.Code != 2 {
		t.Fatalf("GCTL_ORG=A with --org B: exit %d, want 2", r.Code)
	}

	if r := Run(t, fake, "gctl", Opts{Env: map[string]string{"GCTL_ORG": "DEFAULT"}}, "ai", "version", "--org", "DEFAULT", "-o", "json"); r.Code != 0 {
		t.Fatalf("equal GCTL_ORG and --org: exit %d", r.Code)
	}
}

// AX-13: connection refused, a reset and a truncated body are exit 9 with
// retryable true, within the timeout.
func TestAX13TransportFailuresAreTransient(t *testing.T) {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	closed := "http://" + ln.Addr().String()
	_ = ln.Close()

	refused := Run(t, nil, "gctl", Opts{NoFake: true, Env: map[string]string{"GCTL_APIM_URL": closed, "GCTL_APIM_TOKEN": "t"}}, "ai", "version", "-o", "json")
	if env := Envelope(t, refused.Stderr); refused.Code != 9 || env["retryable"] != true {
		t.Errorf("connection refused: exit %d %v", refused.Code, env)
	}

	for name, f := range map[string]gammafake.Fault{"reset": {Reset: true}, "truncated": {Truncate: true, Status: 200, Body: []byte(`{"long":"body"}`)}} {
		fake := gammafake.New(t)
		fake.Fault("GET", axModules, f)

		r := Run(t, fake, "gctl", Opts{Timeout: 40 * time.Second}, "ai", "version", "-o", "json")
		if env := Envelope(t, r.Stderr); r.Code != 9 || env["retryable"] != true {
			t.Errorf("%s: exit %d %v", name, r.Code, env)
		}
	}
}

// AX-14: --all past the 10,000-item cap stops, says truncated: true and
// warns once on stderr, exit 0.
func TestAX14TruncationIsReported(t *testing.T) {
	items := make([]map[string]any, 100)
	for i := range items {
		items[i] = map[string]any{"id": fmt.Sprintf("p-%03d", i), "name": "n", "mode": "STUDIO", "status": "RUNNING"}
	}

	body, _ := json.Marshal(map[string]any{"content": items, "pageElements": 100, "pageNumber": 1, "totalElements": 10050})

	fake := gammafake.New(t)
	fake.Fault("GET", axAIM+"/mcp-proxies", gammafake.Fault{Status: 200, Body: body})

	r := Run(t, fake, "gctl", Opts{Timeout: 60 * time.Second}, "ai", "mcp-proxy", "list", "--all", "-o", "json")

	var out struct {
		Data      []any `json:"data"`
		Truncated bool  `json:"truncated"`
	}

	if err := json.Unmarshal([]byte(r.Stdout), &out); err != nil || r.Code != 0 || !out.Truncated || len(out.Data) > 10000 {
		t.Fatalf("exit %d truncated %v items %d: %v", r.Code, out.Truncated, len(out.Data), err)
	}

	if n := strings.Count(strings.TrimSpace(r.Stderr), "\n") + 1; r.Stderr == "" || n != 1 {
		t.Fatalf("want exactly one stderr warning line, got %d: %q", n, r.Stderr)
	}
}

// AX-16: ids with ".", ":", space, "/" and "%" are refused before any
// request or reach the fake escaped as one path segment, never as a path
// traversal (the replay fake answers any one-segment id).
func TestAX16LargeIDEscaping(t *testing.T) {
	for _, id := range []string{"a.b", "a:b", "a b", "a/b", "a%2Fb", "..", "../x", "%2e%2e"} {
		fake := gammafake.New(t)
		Run(t, fake, "gctl", Opts{}, "ai", "mcp-proxy", "get", id, "-o", "json")

		for _, req := range fake.Requests() {
			if !strings.HasPrefix(req.Path, "/gamma/organizations/DEFAULT/environments/DEFAULT/modules") {
				t.Errorf("%q: request outside the module tree: %s", id, req.Path)
			}

			if strings.Contains(req.Path, "/../") || strings.HasSuffix(req.Path, "/..") {
				t.Errorf("%q: path traversal reached the server: %s", id, req.Path)
			}

			// The fake logs the escaped path: an id is one segment, so a "/"
			// inside it must arrive as %2F.
			if strings.Contains(id, "/") && strings.HasSuffix(req.Path, "/mcp-proxies/"+id) {
				t.Errorf("%q: the id was split into two path segments: %s", id, req.Path)
			}
		}
	}

	fake := gammafake.New(t)
	Run(t, fake, "gctl", Opts{}, "ai", "mcp-proxy", "get", "a b:c", "-o", "json")

	for _, req := range fake.Requests() {
		if strings.Contains(req.Path, "/mcp-proxies/") && !strings.HasSuffix(req.Path, "/mcp-proxies/"+url.PathEscape("a b:c")) &&
			!strings.HasSuffix(req.Path, "/mcp-proxies/a b:c") {
			t.Errorf("the id did not reach the server as one segment: %s", req.Path)
		}
	}
}

// AX-17: `gctl commands --json` is accurate. Every listed flag exists on the
// command (its --help names it), availableInReadOnly is true iff
// `gctl-ro <path> --help` exits 0, and tier, maxTier and dryRun are set.
func TestAX17CommandsJSONIsAccurate(t *testing.T) {
	leaves := aiLeaves(t)

	for _, l := range leaves {
		t.Run(l.Path, func(t *testing.T) {
			t.Parallel()

			words := strings.Fields(l.Path)

			help := Run(t, nil, "gctl", Opts{NoFake: true}, append(words, "--help")...)
			for _, f := range l.Flags {
				if !strings.Contains(help.Stdout, "--"+f.Name) {
					t.Errorf("flag --%s is listed but not in --help", f.Name)
				}
			}

			ro := Run(t, nil, "gctl-ro", Opts{NoFake: true}, append(words, "--help")...)
			if (ro.Code == 0) != l.AvailableInReadOnly {
				t.Errorf("availableInReadOnly %v, gctl-ro --help exit %d", l.AvailableInReadOnly, ro.Code)
			}

			if l.AvailableInReadOnly && l.Tier != "read" {
				t.Errorf("a %s leaf is in gctl-ro", l.Tier)
			}

			if l.Tier == "" || l.MaxTier == "" || l.DryRun == "" {
				t.Errorf("tier %q maxTier %q dryRun %q", l.Tier, l.MaxTier, l.DryRun)
			}
		})
	}
}
