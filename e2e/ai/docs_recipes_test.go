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
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Docs recipes (05 §9 DOC-4, owner WP7): every fenced shell block of the
// docs that follows a `<!-- verify ... -->` comment runs here, in document
// order, against the live stack through the safety proxy.
//
// Attributes of the comment:
//   - exit=N       the block's expected exit code (default 0);
//   - mode=write   the block changes the stack (needs write mode);
//   - fixture=a,b  test fixtures the block needs: mcp (an MCP upstream the
//     stack can reach, $MCP_URL), user (a console user of this run,
//     $AGENT_USER_ID), secret (a synthetic provider key in
//     ./provider-key.txt), pat (the PAT in ./pat.txt, mode 0600);
//   - cleanup      the block tears down what earlier blocks made; it runs
//     even when an earlier block failed.
//
// Each block runs in bash with `set -euo pipefail`; the shell variables and
// functions a block defines are visible to the next blocks of the same file. The text is
// rewritten before it runs: http://localhost:8083 becomes the safety proxy,
// http://localhost:8082 a fenced gateway forwarder (this run's context paths
// only), and every name that starts with `demo-` starts with this run's
// prefix (dr-e2e-<runid8>-) instead, so the sweeper owns what a recipe makes.
// The CLI runs with a fresh HOME logged in to the context `local`; nothing
// from the caller's config or GCTL_* environment is inherited.
//
// E2E_DOCS_FILE=<path relative to the repo> runs one file.

// recipeBlock is one verified block of a docs file.
type recipeBlock struct {
	attrs  map[string]string
	script string
	line   int
}

var (
	verifyCommentRE = regexp.MustCompile(`^<!--\s*verify\b(.*?)-->\s*$`)
	demoNameRE      = regexp.MustCompile(`\bdemo-`)
)

// docsFiles lists the markdown files that may hold recipes: README.md,
// AGENTS.md and docs/** except the generated reference.
func docsFiles(t *testing.T) []string {
	t.Helper()

	root := repoRoot()

	if one := os.Getenv("E2E_DOCS_FILE"); one != "" {
		return []string{filepath.Clean(one)}
	}

	files := []string{"README.md", "AGENTS.md"}

	err := filepath.WalkDir(filepath.Join(root, "docs"), func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}

		rel, _ := filepath.Rel(root, path)
		if d.IsDir() && rel == filepath.Join("docs", "ai", "reference") {
			return filepath.SkipDir
		}

		if !d.IsDir() && strings.HasSuffix(path, ".md") {
			files = append(files, rel)
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	sort.Strings(files[2:])

	return files
}

// parseRecipes returns the verified blocks of a markdown file.
func parseRecipes(data []byte) ([]recipeBlock, error) {
	var (
		blocks  []recipeBlock
		pending map[string]string
		pendAt  int
		inBlock bool
		body    strings.Builder
		start   int
	)

	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 1<<20), 1<<20)

	n := 0

	for sc.Scan() {
		n++
		line := sc.Text()

		switch {
		case inBlock && strings.TrimSpace(line) == "```":
			blocks = append(blocks, recipeBlock{attrs: pending, script: body.String(), line: start})
			inBlock, pending = false, nil

			body.Reset()
		case inBlock:
			body.WriteString(line + "\n")
		case pending != nil && strings.TrimSpace(line) == "":
		case pending != nil:
			fence := strings.TrimSpace(line)
			if fence != "```bash" && fence != "```sh" {
				return nil, fmt.Errorf("line %d: a verify comment (line %d) must be followed by a ```bash block", n, pendAt)
			}

			inBlock, start = true, n
		default:
			if m := verifyCommentRE.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
				pending, pendAt = map[string]string{}, n

				for _, f := range strings.Fields(m[1]) {
					k, v, _ := strings.Cut(f, "=")
					pending[k] = v
				}
			}
		}
	}

	if inBlock || pending != nil {
		return nil, errors.New("unterminated verify block")
	}

	return blocks, sc.Err()
}

func TestDocsRecipeParser(t *testing.T) {
	doc := "x\n<!-- verify exit=2 mode=write fixture=mcp,user -->\n\n```bash\ngctl ai version\n```\n" +
		"```bash\nnot verified\n```\n<!-- verify cleanup -->\n```sh\na\nb\n```\n"

	blocks, err := parseRecipes([]byte(doc))
	if err != nil || len(blocks) != 2 {
		t.Fatalf("parse: %v, %d blocks", err, len(blocks))
	}

	if blocks[0].attrs["exit"] != "2" || blocks[0].attrs["fixture"] != "mcp,user" || blocks[0].script != "gctl ai version\n" {
		t.Fatalf("block 0: %+v", blocks[0])
	}

	if _, ok := blocks[1].attrs["cleanup"]; !ok || blocks[1].script != "a\nb\n" {
		t.Fatalf("block 1: %+v", blocks[1])
	}

	if _, err := parseRecipes([]byte("<!-- verify -->\ntext\n")); err == nil {
		t.Fatal("a verify comment without a block must fail")
	}
}

func TestDocsRecipes(t *testing.T) {
	requireLive(t)

	ran := 0

	for _, rel := range docsFiles(t) {
		data, err := os.ReadFile(filepath.Join(repoRoot(), rel)) //nolint:gosec // repo docs
		if err != nil {
			t.Fatal(err)
		}

		blocks, err := parseRecipes(data)
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}

		if len(blocks) == 0 {
			continue
		}

		ran += len(blocks)

		t.Run(strings.ReplaceAll(rel, "/", "_"), func(t *testing.T) {
			runRecipeFile(t, rel, blocks)
		})
	}

	t.Logf("docs recipes: %d verified blocks", ran)
}

// recipeEnv is the per-file environment of the recipes.
type recipeEnv struct {
	vars    map[string]string
	work    string
	home    string
	state   string
	gateway string
	tag     string
}

func runRecipeFile(t *testing.T, rel string, blocks []recipeBlock) {
	fixtures := map[string]bool{}

	for _, b := range blocks {
		if b.attrs["mode"] == "write" && proxy.mode != modeWrite {
			t.Skip("the recipes of this file write: run with E2E_MODE=write")
		}

		for f := range strings.SplitSeq(b.attrs["fixture"], ",") {
			if f != "" {
				fixtures[f] = true
			}
		}
	}

	env := &recipeEnv{work: t.TempDir(), home: t.TempDir(), vars: map[string]string{}}
	env.state = filepath.Join(env.work, ".recipe-state")
	env.tag = rawTag(t)
	env.gateway = recipeGateway(t)

	recipeFixtures(t, env, fixtures)
	recipeLogin(t, env)

	failed := false

	for i, b := range blocks {
		_, cleanup := b.attrs["cleanup"]
		if failed && !cleanup {
			t.Logf("%s:%d skipped after an earlier failure", rel, b.line)

			continue
		}

		code, out := runRecipeBlock(t, env, rel, i, b)

		want := 0
		if v := b.attrs["exit"]; v != "" {
			want, _ = strconv.Atoi(v)
		}

		if code == want {
			continue
		}

		if cleanup && failed {
			t.Logf("%s:%d cleanup exit %d after an earlier failure", rel, b.line, code)

			continue
		}

		t.Errorf("%s:%d: exit %d, want %d\n%s", rel, b.line, code, want, out)

		failed = true
	}
}

// recipeLogin logs the fresh HOME in to the context `local` (the safety
// proxy), the token on stdin.
func recipeLogin(t *testing.T, env *recipeEnv) {
	t.Helper()

	cmd := exec.CommandContext(context.Background(), filepath.Join(binDir, "gctl"), "login", "apim", "--url", proxy.URL(),
		"--token-stdin", "--context", "local")
	cmd.Env = env.environ()
	cmd.Stdin = strings.NewReader(liveToken + "\n")

	var out bytes.Buffer

	cmd.Stdout, cmd.Stderr = &out, &out

	if err := cmd.Run(); err != nil {
		t.Fatalf("recipe login: %v (%d bytes of output)", err, out.Len())
	}

	if strings.Contains(out.String(), liveToken) {
		t.Fatal("login printed the token")
	}
}

func (e *recipeEnv) environ() []string {
	env := []string{
		"PATH=" + binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME=" + e.home, "GCTL_AGENT=" + e.tag, "RECIPE_STATE=" + e.state, "LC_ALL=C",
	}

	for k, v := range e.vars {
		env = append(env, k+"="+v)
	}

	return env
}

// rewrite points a recipe at this run: the stack through the safety proxy,
// the gateway through the fenced forwarder, demo- names under the run
// prefix.
func (e *recipeEnv) rewrite(script string) string {
	script = strings.ReplaceAll(script, "http://localhost:8083", proxy.URL())
	script = strings.ReplaceAll(script, "http://localhost:8082", e.gateway)

	return demoNameRE.ReplaceAllString(script, runPrefix())
}

// recipePrelude keeps the variables a block sets for the next blocks.
const recipePrelude = `set -euo pipefail
__before="$(compgen -v | sort)"
__fbefore="$(compgen -A function | sort || true)"
if [ -f "$RECIPE_STATE" ]; then . "$RECIPE_STATE" || { echo "recipe: cannot load the state of the earlier blocks" >&2; exit 97; }; fi
__save() {
  __rc=$?
  for __v in $(compgen -v | sort | comm -13 <(printf '%s\n' "$__before") - | grep -E '^[A-Za-z][A-Za-z0-9_]*$' |
      grep -vE '^(BASH.*|FUNCNAME|PIPESTATUS|GROUPS|DIRSTACK|LINENO|RANDOM|SECONDS|OPT.*|PPID|SHELLOPTS|COLUMNS|LINES|HIST.*|EUID|UID|IFS|PWD|OLDPWD|SHLVL|COMP_.*|MAILCHECK|PS[0-9])$' || true); do
    declare -p "$__v" 2>/dev/null >> "$RECIPE_STATE" || true
  done
  for __f in $(compgen -A function | sort | comm -13 <(printf '%s\n' "$__fbefore") - | grep -v '^__' || true); do
    declare -f "$__f" >> "$RECIPE_STATE" || true
  done
  exit $__rc
}
trap __save EXIT
`

func runRecipeBlock(t *testing.T, env *recipeEnv, rel string, i int, b recipeBlock) (int, string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, "bash", "--noprofile", "--norc", "-c", recipePrelude+env.rewrite(b.script))
	cmd.Dir = env.work
	cmd.Env = env.environ()

	var stdout, stderr bytes.Buffer

	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	start := time.Now()
	err := cmd.Run()

	code := 0

	var exitErr *exec.ExitError

	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		code = exitErr.ExitCode()
	default:
		t.Fatalf("%s:%d: %v", rel, b.line, err)
	}

	out := stdout.String() + stderr.String()
	if liveToken != "" && strings.Contains(out, liveToken) {
		t.Fatalf("%s:%d: the live token appears in the recipe output", rel, b.line)
	}

	recipeEvidence(rel, i, b, code, out, time.Since(start))
	registerRecipeObjects(env.work, stdout.Bytes())

	const limit = 4000
	if len(out) > limit {
		out = out[len(out)-limit:]
	}

	return code, out
}

// recipeEvidence keeps each block's output (token-free, checked above) in
// the run's evidence folder.
func recipeEvidence(rel string, i int, b recipeBlock, code int, out string, d time.Duration) {
	dir := filepath.Join(evidenceDir, "docs")
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}

	name := fmt.Sprintf("%s-%02d-line%d.log", strings.NewReplacer("/", "_", ".md", "").Replace(rel), i, b.line)
	head := fmt.Sprintf("# %s:%d exit=%d duration=%s attrs=%v\n", rel, b.line, code, d.Round(time.Millisecond), b.attrs)

	_ = os.WriteFile(filepath.Join(dir, name), []byte(head+out), 0o600)
}

// recipeFixtures prepares what the blocks of a file asked for.
func recipeFixtures(t *testing.T, env *recipeEnv, fixtures map[string]bool) {
	t.Helper()

	for f := range fixtures {
		switch f {
		case "mcp":
			up := newDocsMCP(t)
			u, _ := url.Parse(up.URL)
			env.vars["MCP_URL"] = "http://" + stackHostAlias() + ":" + u.Port() + "/mcp"
		case "user":
			env.vars["AGENT_USER_ID"] = userFixture(t, "agent")
		case "secret":
			// A synthetic provider key: the walkthrough's upstreams are
			// example.com placeholders that are never called with it.
			if err := os.WriteFile(filepath.Join(env.work, "provider-key.txt"), []byte(secretValue(t)+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		case "pat":
			if err := os.WriteFile(filepath.Join(env.work, "pat.txt"), []byte(liveToken+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatalf("unknown recipe fixture %q", f)
		}
	}
}

// recipeGateway starts a forwarder to the APIM gateway that admits only
// this run's context paths in write mode (N3) and records every call in
// the run's request log under the "gateway:" prefix.
func recipeGateway(t *testing.T) string {
	t.Helper()

	base := gatewayBase(t)
	client := &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := ProxyRecord{Method: r.Method, Path: "gateway:" + r.URL.Path}

		segs, ok := cleanSegments(r.URL.Path)
		if !ok || proxy.mode != modeWrite || !strings.HasPrefix(segs[0], runPrefix()) {
			rec.Blocked, rec.Status = true, http.StatusForbidden
			gatewayRecord(t, rec)
			http.Error(w, "outside the run's context paths", http.StatusForbidden)

			return
		}

		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))

		req, err := http.NewRequestWithContext(r.Context(), r.Method, base+r.URL.RequestURI(), bytes.NewReader(body))
		if err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)

			return
		}

		for k, vs := range r.Header {
			if strings.EqualFold(k, "Authorization") && liveToken != "" && strings.Contains(strings.Join(vs, ","), liveToken) {
				rec.Blocked, rec.Status = true, http.StatusForbidden
				gatewayRecord(t, rec)
				http.Error(w, "the management token never goes to the gateway", http.StatusForbidden)

				return
			}

			req.Header[k] = vs
		}

		resp, err := client.Do(req)
		if err != nil {
			rec.Status = http.StatusBadGateway
			gatewayRecord(t, rec)
			http.Error(w, "gateway unreachable", http.StatusBadGateway)

			return
		}
		defer resp.Body.Close()

		for k, vs := range resp.Header {
			w.Header()[k] = vs
		}

		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, io.LimitReader(resp.Body, 1<<20))

		rec.Status = resp.StatusCode
		gatewayRecord(t, rec)
	}))
	t.Cleanup(srv.Close)

	return srv.URL
}

// docsMCP is a small Streamable HTTP MCP server for the walkthrough: two
// tools, read_status and restart_service, that answer tools/call with a
// text result. It listens on loopback; the stack reaches it through its
// host alias.
type docsMCP struct {
	*httptest.Server
	mu    sync.Mutex
	calls []string
	seen  []string
}

const docsMCPSession = "docs-session-1"

func newDocsMCP(t *testing.T) *docsMCP {
	t.Helper()

	s := &docsMCP{}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(func() {
		s.Close()
		s.mu.Lock()
		defer s.mu.Unlock()
		t.Logf("docs MCP upstream: %d request(s): %v; tool calls %v", len(s.seen), s.seen, s.calls)
	})

	return s
}

func (s *docsMCP) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.seen = append(s.seen, r.Method+" "+r.URL.Path+" from="+r.RemoteAddr+" ua="+r.Header.Get("User-Agent")+" proto="+r.Proto)
	s.mu.Unlock()

	switch r.Method {
	case http.MethodPost:
	case http.MethodGet:
		// The server-to-client stream: open, empty, held until the client
		// leaves.
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}

		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Minute):
		}

		return
	case http.MethodDelete:
		w.WriteHeader(http.StatusOK)

		return
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)

		return
	}

	var msg struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Name            string `json:"name"`
			ProtocolVersion string `json:"protocolVersion"`
		} `json:"params"`
	}

	if json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&msg) != nil {
		w.WriteHeader(http.StatusBadRequest)

		return
	}

	s.mu.Lock()
	s.seen = append(s.seen, "rpc "+msg.Method)
	s.mu.Unlock()

	if len(msg.ID) == 0 {
		w.WriteHeader(http.StatusAccepted)

		return
	}

	out := map[string]any{"jsonrpc": "2.0", "id": msg.ID}

	switch msg.Method {
	case "initialize":
		version := msg.Params.ProtocolVersion
		if version == "" {
			version = "2025-11-25"
		}

		out["result"] = map[string]any{
			"protocolVersion": version, "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{"name": runPrefix() + "tools", "version": "1.0.0"},
		}
	case "tools/list":
		tool := func(name, desc string) map[string]any {
			return map[string]any{"name": name, "description": desc, "inputSchema": map[string]any{
				"type": "object", "properties": map[string]any{"service": map[string]any{"type": "string", "description": "Service name"}},
			}}
		}
		out["result"] = map[string]any{"tools": []any{
			tool("read_status", "Read the service status"), tool("restart_service", "Restart the service"),
		}}
	case "tools/call":
		s.mu.Lock()
		s.calls = append(s.calls, msg.Params.Name)
		s.mu.Unlock()

		out["result"] = map[string]any{"content": []any{map[string]any{"type": "text", "text": msg.Params.Name + ": ok"}}}
	case "ping":
		out["result"] = map[string]any{}
	default:
		out["error"] = map[string]any{"code": -32601, "message": "method not found"}
	}

	data, _ := json.Marshal(out)

	w.Header().Set("Mcp-Session-Id", docsMCPSession)

	if strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", data)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

// registerRecipeObjects registers with the fence the ids of this run's
// objects that a block printed or saved (*.json in the work folder): the
// capstones register the ids the CLI prints (X2's proxy.Register), and a
// recipe runs the CLI from a shell. An object counts as this run's only
// when its name, entityId or context path carries the run prefix, which no
// pre-existing object can.
func registerRecipeObjects(work string, stdout []byte) {
	sources := [][]byte{stdout}

	files, _ := filepath.Glob(filepath.Join(work, "*.json"))
	for _, f := range files {
		if data, err := os.ReadFile(f); err == nil { //nolint:gosec // the recipe's own work folder
			sources = append(sources, data)
		}
	}

	var walk func(v any)

	walk = func(v any) {
		switch n := v.(type) {
		case map[string]any:
			id, _ := n["id"].(string)
			if id != "" && namesThisRun(n) {
				proxy.Register(id)
			}

			for _, c := range n {
				walk(c)
			}
		case []any:
			for _, c := range n {
				walk(c)
			}
		}
	}

	for _, src := range sources {
		for _, doc := range jsonDocs(src) {
			walk(doc)
		}
	}
}

func namesThisRun(obj map[string]any) bool {
	for _, k := range []string{"name", "entityId", "contextPath"} {
		if s, ok := obj[k].(string); ok && strings.Contains(s, runPrefix()) {
			return true
		}
	}

	return false
}

// jsonDocs decodes every JSON object or array in data, skipping the text
// between them (table output, log lines).
func jsonDocs(data []byte) []any {
	var docs []any

	for len(data) > 0 {
		i := bytes.IndexAny(data, "{[")
		if i < 0 {
			break
		}

		dec := json.NewDecoder(bytes.NewReader(data[i:]))

		var doc any
		if err := dec.Decode(&doc); err != nil {
			data = data[i+1:]

			continue
		}

		docs = append(docs, doc)
		data = data[i+int(dec.InputOffset()):]
	}

	return docs
}
