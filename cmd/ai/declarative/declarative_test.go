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
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/apply"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/testutil"
)

var tokenRE = regexp.MustCompile(`gct1\.\d+\.[0-9a-f]{16}`)

// apply --dry-run: the ApplyResult with the plan and its token on stdout,
// only server dry-run PUTs, nothing persisted.
func TestApplyDryRun(t *testing.T) {
	st := newStore()
	dir := writeFiles(t, map[string]string{"a.yaml": appDoc})

	// The golden records the context host, so it must be a reserved example
	// domain (public-repo hygiene), not the shared test factory's host.
	exampleHost := func(tc *testutil.TestContext) {
		tc.Factory.Resolved.URL = "https://apim.example.com"
		tc.Factory.Config.Contexts["test"].APIM.URL = "https://apim.example.com"
	}

	r := runCmd(t, st.client(), "json", exampleHost, "apply", "-f", dir, "--dry-run")
	if r.err != nil {
		t.Fatal(r.err)
	}

	if strings.Contains(r.stdout(), "test.com") {
		t.Fatalf("the golden would record a real domain: %s", r.stdout())
	}

	res := decodeResult(t, r.stdout())
	plan, _ := res["plan"].(map[string]any)
	token, _ := plan["confirmToken"].(string)

	if res["kind"] != "ApplyResult" || res["dryRun"] != true || res["serverDryRun"] != true || !tokenRE.MatchString(token) {
		t.Fatalf("result = %s", r.stdout())
	}

	if m := r.mutating(); len(m) != 1 || m[0] != "PUT "+autoBase+"applications?dryRun=true" {
		t.Fatalf("writes = %v", m)
	}

	if len(st.objects) != 0 {
		t.Fatal("the dry run persisted an object")
	}

	testutil.Golden(t, filepath.Join("testdata", "apply-dry-run.golden.json"), testutil.Normalise(r.tc.Out.Bytes()))
}

// A write plan on an unprotected context needs no token; the second run is
// a noop with zero writes; --exit-code gives 10 only when changes exist.
func TestApplyWriteIsIdempotent(t *testing.T) {
	st := newStore()
	dir := writeFiles(t, map[string]string{"a.yaml": appDoc})

	r := runCmd(t, st.client(), "json", nil, "apply", "-f", dir, "--exit-code")
	if r.code() != clierr.CodeFindings || len(st.objects) != 1 {
		t.Fatalf("first apply: %v, objects %d", r.err, len(st.objects))
	}

	r2 := runCmd(t, st.client(), "table", nil, "apply", "-f", dir, "--exit-code")
	if r2.err != nil || len(r2.mutating()) != 0 || !strings.Contains(r2.stdout(), "noop") {
		t.Fatalf("second apply: %v %v\n%s", r2.err, r2.mutating(), r2.stdout())
	}
}

// SEC-05 on a dangerous plan (an AuthzPolicy): no flag, a non-TTY --yes and
// a wrong token make zero mutating calls; the dry-run token runs the plan.
func TestApplyDangerousNeedsAToken(t *testing.T) {
	dir := writeFiles(t, map[string]string{"p.yaml": policyDoc})

	for name, tc := range map[string]struct {
		args []string
		code clierr.Code
	}{
		"no flag":     {nil, clierr.CodeUsage},
		"non-tty yes": {[]string{"--yes"}, clierr.CodeUsage},
		"wrong token": {[]string{"--confirm", "gct1.1.0123456789abcdef"}, clierr.CodeConflict},
	} {
		t.Run(name, func(t *testing.T) {
			r := runCmd(t, newStore().client(), "json", nil, append([]string{"apply", "-f", dir}, tc.args...)...)
			if r.code() != tc.code || len(r.mutating()) != 0 {
				t.Fatalf("code %d (%v), writes %v", r.code(), r.err, r.mutating())
			}
		})
	}

	st := newStore()
	dry := runCmd(t, st.client(), "json", nil, "apply", "-f", dir, "--dry-run")
	token := tokenRE.FindString(dry.stdout())

	res := decodeResult(t, dry.stdout())
	if res["tier"] != "dangerous" || token == "" {
		t.Fatalf("dry run: tier %v token %q", res["tier"], token)
	}

	ok := runCmd(t, st.client(), "json", nil, "apply", "-f", dir, "--confirm", token)
	if ok.err != nil {
		t.Fatal(ok.err)
	}

	want := []string{"PUT " + autoBase + "authz/policies?dryRun=true", "PUT " + autoBase + "authz/policies"}
	if strings.Join(ok.mutating(), "\n") != strings.Join(want, "\n") {
		t.Fatalf("writes = %v", ok.mutating())
	}
}

func TestApplyProtectedContextNeedsATokenForWrites(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.yaml": appDoc})

	r := runCmd(t, newStore().client(), "json", func(tc *testutil.TestContext) { tc.Factory.Resolved.Protected = true },
		"apply", "-f", dir)
	if r.code() != clierr.CodeUsage || len(r.mutating()) != 0 {
		t.Fatalf("protected write: %v %v", r.err, r.mutating())
	}
}

func TestApplyRefusesMaskedManifestsBeforeAnyCall(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.yaml": strings.Replace(appDoc, "consumer", `"********"`, 1)})

	r := runCmd(t, newStore().client(), "json", nil, "apply", "-f", dir)
	if r.code() != clierr.CodeUsage || len(r.rec.Calls()) != 0 {
		t.Fatalf("mask: %v calls %v", r.err, r.rec.Calls())
	}
}

func TestDiffReadsOnlyAndReportsChanges(t *testing.T) {
	st := newStore()
	st.objects["applications/app-1"] = map[string]any{"hrid": "app-1", "name": "old", "description": "consumer"}
	dir := writeFiles(t, map[string]string{"a.yaml": appDoc})

	r := runCmd(t, st.client(), "json", nil, "diff", "-f", dir, "--exit-code")
	if r.code() != clierr.CodeFindings || len(r.mutating()) != 0 {
		t.Fatalf("diff: %v writes %v", r.err, r.mutating())
	}

	if !strings.Contains(r.stdout(), `"path": "/name"`) {
		t.Fatalf("diff = %s", r.stdout())
	}

	srv := runCmd(t, st.client(), "json", nil, "diff", "-f", dir, "--server")
	if srv.err != nil || len(srv.mutating()) != 1 || !strings.HasSuffix(srv.mutating()[0], "?dryRun=true") {
		t.Fatalf("diff --server: %v %v", srv.err, srv.mutating())
	}
}

func TestDeleteNeedsATokenAndRunsInReverse(t *testing.T) {
	st := newStore()
	st.objects["applications/app-1"] = map[string]any{"hrid": "app-1"}
	st.objects["authz/policies/pol-1"] = map[string]any{"hrid": "pol-1"}
	dir := writeFiles(t, map[string]string{"a.yaml": appDoc, "p.yaml": policyDoc})

	r := runCmd(t, st.client(), "json", nil, "delete", "-f", dir)
	if r.code() != clierr.CodeUsage || len(r.mutating()) != 0 {
		t.Fatalf("unconfirmed delete: %v %v", r.err, r.mutating())
	}

	// 4.14: the dry run sends a DELETE ?dryRun=true for the policy only.
	dry := runCmd(t, st.client(), "json", nil, "delete", "-f", dir, "--dry-run")
	if m := dry.mutating(); len(m) != 1 || m[0] != "DELETE "+autoBase+"authz/policies/pol-1?dryRun=true" {
		t.Fatalf("dry-run writes = %v", m)
	}

	ok := runCmd(t, st.client(), "json", nil, "delete", "-f", dir, "--confirm", tokenRE.FindString(dry.stdout()))
	if ok.err != nil {
		t.Fatal(ok.err)
	}

	want := []string{"DELETE " + autoBase + "authz/policies/pol-1", "DELETE " + autoBase + "applications/app-1"}
	if strings.Join(ok.mutating(), "\n") != strings.Join(want, "\n") || len(st.objects) != 0 {
		t.Fatalf("deletes = %v", ok.mutating())
	}

	one := runCmd(t, st.client(), "json", nil, "delete", "Subscription", "s-1")
	if one.code() != clierr.CodeUsage || len(one.rec.Calls()) != 0 {
		t.Fatalf("nested kind without --parent: %v", one.err)
	}
}

func TestExport(t *testing.T) {
	st := newStore()
	st.objects["apis/llm-1"] = map[string]any{"hrid": "llm-1", "id": "u", "crossId": "c", "name": "n",
		"proxy": map[string]any{"upstreamAuth": map[string]any{"token": "literal-token-value-9876"}}}

	r := runCmd(t, st.client(), "table", nil, "export", "ApiV4Definition", "llm-1")
	if r.err != nil || !strings.HasPrefix(r.stdout(), "apiVersion: gravitee.io/v1alpha1\n") ||
		strings.Contains(r.stdout(), "literal-token-value-9876") || strings.Contains(r.stdout(), "crossId") {
		t.Fatalf("export: %v\n%s", r.err, r.stdout())
	}

	if !strings.Contains(r.stderr(), "masked") {
		t.Fatalf("no masked-path warning: %s", r.stderr())
	}

	out := filepath.Join(t.TempDir(), "x.yaml")

	if w := runCmd(t, st.client(), "json", nil, "export", "ApiV4Definition", "llm-1", "-f", out); w.err != nil {
		t.Fatal(w.err)
	}

	if fi, err := os.Stat(out); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file mode: %v %v", fi, err)
	}

	if again := runCmd(t, st.client(), "json", nil, "export", "ApiV4Definition", "llm-1", "-f", out); again.code() != clierr.CodeConflict {
		t.Fatalf("existing file: %v", again.err)
	}

	if forced := runCmd(t, st.client(), "json", nil, "export", "ApiV4Definition", "llm-1", "-f", out, "--force"); forced.err != nil {
		t.Fatal(forced.err)
	}

	link := filepath.Join(t.TempDir(), "link.yaml")
	if err := os.Symlink(out, link); err != nil {
		t.Fatal(err)
	}

	if sym := runCmd(t, st.client(), "json", nil, "export", "ApiV4Definition", "llm-1", "-f", link, "--force"); sym.code() != clierr.CodeUsage {
		t.Fatalf("symlink: %v", sym.err)
	}

	if bad := runCmd(t, st.client(), "json", nil, "export", "ApiV4Definition"); bad.code() != clierr.CodeUsage {
		t.Fatalf("one arg: %v", bad.err)
	}
}

func TestSchema(t *testing.T) {
	r := runCmd(t, newStore().client(), "json", nil, "schema")
	if r.err != nil || !strings.Contains(r.stdout(), `"id": "ApiV4Definition"`) || !strings.Contains(r.stdout(), `"available": true`) {
		t.Fatalf("schema: %v\n%s", r.err, r.stdout())
	}

	one := runCmd(t, newStore().client(), "table", nil, "schema", "Subscription")
	if one.err != nil || !strings.Contains(one.stdout(), "SERVER DRY RUN: false") {
		t.Fatalf("schema Subscription: %v\n%s", one.err, one.stdout())
	}

	if miss := runCmd(t, newStore().client(), "json", nil, "schema", "Agent"); miss.code() != clierr.CodeUnsupported {
		t.Fatalf("imperative kind: %v", miss.err)
	}
}

// Every template loads and lints clean, and -f writes 0600 files that are
// never overwritten without --force.
func TestBundleInit(t *testing.T) {
	for _, name := range templateNames() {
		t.Run(name, func(t *testing.T) {
			r := runCmd(t, newStore().client(), "table", nil, "bundle", "init", "--template", name, "--name", "t1")
			if r.err != nil {
				t.Fatal(r.err)
			}

			t.Setenv("LLM_API_TOKEN", "x")

			set, err := apply.Load([]string{"-"}, strings.NewReader(r.stdout()))
			if err != nil {
				t.Fatalf("the %s bundle does not load: %v", name, err)
			}

			for _, d := range set.Docs {
				for _, f := range apply.Lint(d, apply.LintOptions{Protected: true}) {
					t.Errorf("%s: %s %s", d.Source, f.Rule, f.Message)
				}
			}

			if _, err := apply.Order(set.Docs); err != nil {
				t.Fatalf("order: %v", err)
			}

			for _, d := range set.Docs {
				studioNamesEveryServer(t, d)
			}
		})
	}

	dir := filepath.Join(t.TempDir(), "b")

	if w := runCmd(t, newStore().client(), "json", nil, "bundle", "init", "--template", "llm-proxy", "-f", dir); w.err != nil {
		t.Fatal(w.err)
	}

	if fi, err := os.Stat(filepath.Join(dir, "20-llm-proxy.yaml")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file: %v %v", fi, err)
	}

	if again := runCmd(t, newStore().client(), "json", nil, "bundle", "init", "--template", "llm-proxy", "-f", dir); again.code() != clierr.CodeConflict {
		t.Fatalf("overwrite: %v", again.err)
	}

	if bad := runCmd(t, newStore().client(), "json", nil, "bundle", "init", "--template", "llm-proxy", "--name", "a/b"); bad.code() != clierr.CodeUsage {
		t.Fatalf("bad name: %v", bad.err)
	}
}

// studioNamesEveryServer checks the 4.14.3 AimMcpProxyStudio rule: tools
// and upstreamAuth are required, and every catalog server a tool comes from
// has exactly one upstreamAuth entry (an entry for a server no tool uses is
// rejected too).
func studioNamesEveryServer(t *testing.T, d *apply.Doc) {
	t.Helper()

	if d.Kind != "McpProxy" || d.Body["mode"] != "STUDIO" {
		return
	}

	studio, _ := d.Body["studio"].(map[string]any)
	tools, _ := studio["tools"].([]any)
	auths, _ := studio["upstreamAuth"].([]any)

	servers := map[string]int{}

	for _, tl := range tools {
		m, _ := tl.(map[string]any)
		servers[fmt.Sprint(m["server"])] = 0
	}

	for _, a := range auths {
		m, _ := a.(map[string]any)
		server := fmt.Sprint(m["server"])

		if _, used := servers[server]; !used {
			t.Errorf("%s: upstreamAuth for %s, which no tool uses", d.Source, server)
		}

		servers[server]++
	}

	if len(tools) == 0 {
		t.Errorf("%s: a STUDIO needs tools", d.Source)
	}

	for server, n := range servers {
		if n != 1 {
			t.Errorf("%s: server %s has %d upstreamAuth entries, want 1", d.Source, server, n)
		}
	}
}

// Review SR-WP6-13 (SEC-09): -o id prints an id raw only when it is safe
// to: a reconcile natural key from the manifest or an --hrid that is not
// printable is skipped with a warning.
func TestIDOutputPrintsOnlyPrintableIDs(t *testing.T) {
	st := newStore()
	dir := writeFiles(t, map[string]string{
		"a.yaml": appDoc,
		"g.yaml": "apiVersion: gctl.gravitee.io/v1alpha1\nkind: Guardrail\nname: \"bad name\\u001b[31m\"\n",
	})

	r := runCmd(t, st.client(), "id", nil, "diff", "-f", dir)
	if r.err != nil {
		t.Fatal(r.err)
	}

	if r.stdout() != "app-1\n" || !strings.Contains(r.stderr(), "not printable") {
		t.Fatalf("stdout %q stderr %q", r.stdout(), r.stderr())
	}

	const uuid = "6c530064-0b2c-4004-9300-640b2ca00499"

	st.objects["apis/"+uuid] = map[string]any{"id": uuid, "name": "Support LLM", "type": "LLM_PROXY"}

	x := runCmd(t, st.client(), "id", nil, "export", "--from-console", "llm-proxy", uuid, "--hrid", "a b")
	if x.err != nil || x.stdout() != "" || !strings.Contains(x.stderr(), "not printable") {
		t.Fatalf("export: %v stdout %q stderr %q", x.err, x.stdout(), x.stderr())
	}

	ok := runCmd(t, st.client(), "id", nil, "export", "--from-console", "llm-proxy", uuid)
	if ok.err != nil || ok.stdout() != "support-llm\n" {
		t.Fatalf("export: %v stdout %q", ok.err, ok.stdout())
	}
}
