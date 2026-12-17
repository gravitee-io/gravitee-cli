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
	"encoding/json"
	"fmt"

	"net/http"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/redact"
)

// wp10-ro live tests (R10.1, G0-pat, readonly): gctl-ro over every read leaf
// of the ai groups and over the apim reads that return secrets, with the
// path-and-length scan (assertNoSecrets) and a raw-value check. Every request
// is a GET; the raw side is the control that proves the secrets exist.

// rawSecretMinLen is the scan threshold of rawSecrets: a secret-keyed string
// counts as a raw secret when it has at least this many bytes, is not the
// mask and is not one EL expression or secret:// reference. Shorter values
// and references are counted apart (anySecretString), so the two counts in a
// report are never mixed up (review V-06).
const rawSecretMinLen = 8

// rawSecrets returns the secret-keyed strings of a raw JSON body that pass
// the rawSecretMinLen threshold, with their (index-free) paths. The values
// stay in memory and are only ever reported as fingerprints.
func rawSecrets(body []byte) map[string]string {
	var doc any
	if json.Unmarshal(body, &doc) != nil {
		return nil
	}

	out := map[string]string{}

	var walk func(path string, v any)

	walk = func(path string, v any) {
		switch n := v.(type) {
		case map[string]any:
			for k, c := range n {
				if s, ok := c.(string); ok && redact.IsSecretKey(k) && len(s) >= rawSecretMinLen && s != redact.Mask && !redact.IsReference(s) {
					out[s] = path + "/" + k
				}

				walk(path+"/"+k, c)
			}
		case []any:
			for _, c := range n {
				walk(path+"/[]", c)
			}
		}
	}

	walk("", doc)

	return out
}

// anySecretString reports whether a raw JSON body has any secret-keyed,
// non-empty string that is not the mask, whatever its length and including
// EL expressions and references: the widest count, for the report only.
func anySecretString(body []byte) bool {
	var doc any
	if json.Unmarshal(body, &doc) != nil {
		return false
	}

	var walk func(v any) bool

	walk = func(v any) bool {
		switch n := v.(type) {
		case map[string]any:
			for k, c := range n {
				if s, ok := c.(string); ok && redact.IsSecretKey(k) && s != "" && s != redact.Mask {
					return true
				}

				if walk(c) {
					return true
				}
			}
		case []any:
			for _, c := range n {
				if walk(c) {
					return true
				}
			}
		}

		return false
	}

	return walk(doc)
}

// dataDiff returns the paths (keys only, never values) where a JSON and a
// YAML rendering decode to different data, YAML numbers and JSON numbers
// compared through a JSON round trip. A rendering that does not decode is
// reported as the path "<decode>".
func dataDiff(jsonOut, yamlOut string) []string {
	var fromJSON, fromYAML any
	if json.Unmarshal([]byte(jsonOut), &fromJSON) != nil || yaml.Unmarshal([]byte(yamlOut), &fromYAML) != nil {
		return []string{"<decode>"}
	}

	b, err := json.Marshal(fromYAML)
	if err != nil {
		return []string{"<decode>"}
	}

	var normalized any
	if json.Unmarshal(b, &normalized) != nil {
		return []string{"<decode>"}
	}

	var diffs []string

	var walk func(path string, a, b any)

	walk = func(path string, a, b any) {
		switch x := a.(type) {
		case map[string]any:
			y, ok := b.(map[string]any)
			if !ok || len(x) != len(y) {
				diffs = append(diffs, path)

				return
			}

			for k := range x {
				walk(path+"/"+k, x[k], y[k])
			}
		case []any:
			y, ok := b.([]any)
			if !ok || len(x) != len(y) {
				diffs = append(diffs, path)

				return
			}

			for i := range x {
				walk(path+"/[]", x[i], y[i])
			}
		default:
			if !reflect.DeepEqual(a, b) {
				diffs = append(diffs, path)
			}
		}
	}

	walk("", fromJSON, normalized)

	return diffs
}

// assertNoSecretsDeep is assertNoSecrets for documents that hold
// stringified JSON (inline OpenAPI specs in resources[].configuration.content):
// such a string is decoded and every key and value inside it is checked,
// instead of running the value patterns over the escaped text, where they
// match across fields ("http://a.example.com","email":"x@…" reads as URL
// userinfo; "Bearer ********\n…" reads as a bearer token). Nothing is
// checked less: every leaf string still goes through the patterns. It
// reports paths, lengths and rule names only, never values.
func assertNoSecretsDeep(t *testing.T, stdout, stderr string) {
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

				if redact.String(k) != k {
					t.Errorf("key under %s matches a secret value pattern (length %d)", path, len(k))
				}

				walk(path+"/"+k, c)
			}
		case []any:
			for i, c := range n {
				walk(fmt.Sprintf("%s/%d", path, i), c)
			}
		case string:
			if inner, ok := stringifiedJSON(n); ok {
				walk(path+"/<json>", inner)

				return
			}

			if redact.String(n) != n {
				t.Errorf("value at %s matches a secret value pattern (length %d)", path, len(n))
			}
		}
	}

	walk("", doc)
}

// stringifiedJSON decodes a string that holds a JSON object or array.
func stringifiedJSON(s string) (any, bool) {
	trimmed := strings.TrimSpace(s)
	if len(trimmed) < 2 || (trimmed[0] != '{' && trimmed[0] != '[') {
		return nil, false
	}

	var inner any
	if json.Unmarshal([]byte(trimmed), &inner) != nil {
		return nil, false
	}

	return inner, true
}

// without returns the paths of a that are not in b.
func without(a, b []string) []string {
	in := map[string]bool{}
	for _, p := range b {
		in[p] = true
	}

	var out []string

	for _, p := range a {
		if !in[p] {
			out = append(out, p)
		}
	}

	return out
}

// assertNoRawValue fails when any raw secret appears in the CLI output.
func assertNoRawValue(t *testing.T, what string, secrets map[string]string, outputs ...string) {
	t.Helper()

	all := strings.Join(outputs, "\n")

	for v, path := range secrets {
		if strings.Contains(all, v) {
			t.Errorf("%s prints the raw value at %s (%s)", what, path, fingerprint(v))
		}
	}
}

func assertOnlyGETs(t *testing.T) {
	t.Helper()

	for _, r := range requestsOf(t) {
		if r.Method != http.MethodGet {
			t.Errorf("gctl-ro sent %s (RO-8)", r.Method)
		}
	}
}

type v2API struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

func rawAPIs(t *testing.T) []v2API {
	t.Helper()

	status, body := rawGet(t, v2Base+"/apis?page=1&perPage=100")
	if status != http.StatusOK {
		t.Fatalf("raw GET apis: %d", status)
	}

	var page struct {
		Data []v2API `json:"data"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal("raw apis are not JSON")
	}

	return page.Data
}

// R10.1 (a): gctl-ro apim api get <llm-proxy id> -o json shows no provider
// key. It runs over every API on the stack (the path-and-length scan of every
// get), and at least one LLM proxy must carry a raw secret (the control).
func TestR10_1_GctlROAPIMGetShowsNoProviderKey(t *testing.T) {
	requireLive(t)

	apis := rawAPIs(t)
	llmTotal, llmWithSecret, llmWithAnyValue := 0, 0, 0

	for _, api := range apis {
		status, body := rawGet(t, v2Base+"/apis/"+api.ID)
		if status == http.StatusNotFound && strings.HasPrefix(api.Name, "dr-e2e-") {
			// Another work package's live run deleted its own object
			// between the list and this read.
			t.Logf("raw GET api detail (%s): 404, deleted by a concurrent e2e run", api.Type)

			continue
		}

		if status != http.StatusOK {
			t.Errorf("raw GET api detail (%s): %d", api.Type, status)

			continue
		}

		secrets := rawSecrets(body)
		if api.Type == "LLM_PROXY" {
			llmTotal++

			if len(secrets) > 0 {
				llmWithSecret++
			}

			if anySecretString(body) {
				llmWithAnyValue++
			}
		}

		r := runCLI(t, "R10.1", CLIOpts{}, "gctl-ro", "apim", "api", "get", api.ID, "-o", "json")
		if r.Code != 0 {
			t.Errorf("gctl-ro apim api get (%s): exit %d", api.Type, r.Code)

			continue
		}

		assertNoSecretsDeep(t, r.Stdout, r.Stderr)
		assertNoRawValue(t, "gctl-ro apim api get -o json ("+api.Type+")", secrets, r.Stdout, r.Stderr)

		var got v2API
		if json.Unmarshal([]byte(r.Stdout), &got) != nil || got.ID != api.ID || got.Name != api.Name || got.Type != api.Type {
			t.Errorf("gctl-ro apim api get (%s): id, name or type differ from the raw GET", api.Type)
		}

		// -o yaml carries the same data as -o json: the text rule must not
		// mask what the printer kept, such as token counts (review F3).
		y := runCLI(t, "R10.1", CLIOpts{}, "gctl-ro", "apim", "api", "get", api.ID, "-o", "yaml")
		if y.Code != 0 {
			t.Errorf("gctl-ro apim api get -o yaml (%s): exit %d", api.Type, y.Code)
		}

		assertNoRawValue(t, "gctl-ro apim api get -o yaml ("+api.Type+")", secrets, y.Stdout, y.Stderr)

		if diff := dataDiff(r.Stdout, y.Stdout); len(diff) > 0 {
			// Control: a path that gctl (rw) also renders differently is the
			// house json-to-yaml printer, not gctl-ro redaction.
			rj := runCLI(t, "R10.1", CLIOpts{}, "gctl", "apim", "api", "get", api.ID, "-o", "json")
			ry := runCLI(t, "R10.1", CLIOpts{}, "gctl", "apim", "api", "get", api.ID, "-o", "yaml")

			if roOnly := without(diff, dataDiff(rj.Stdout, ry.Stdout)); len(roOnly) > 0 {
				t.Errorf("gctl-ro apim api get (%s): -o yaml and -o json differ at %v", api.Type, roOnly)
			} else {
				t.Logf("gctl and gctl-ro apim api get (%s): -o yaml and -o json both differ at %v (house printer)", api.Type, diff)
			}
		}

		if len(secrets) == 0 {
			continue
		}

		// Every other output path of the same object.
		for _, args := range [][]string{
			{"apim", "api", "get", api.ID},
			{"apim", "api", "export", api.ID},
		} {
			o := runCLI(t, "R10.1", CLIOpts{}, "gctl-ro", args...)
			if o.Code != 0 {
				t.Errorf("gctl-ro %s (%s): exit %d", strings.Join(args[:3], " "), api.Type, o.Code)
			}

			assertNoRawValue(t, "gctl-ro "+strings.Join(args[:3], " ")+" "+strings.Join(args[4:], " "), secrets, o.Stdout, o.Stderr)
		}
	}

	if llmWithSecret == 0 {
		t.Fatal("control: no LLM proxy on the stack has a raw secret, so the check proves nothing")
	}

	t.Logf("scanned %d APIs; of %d LLM proxies, %d carry a raw secret (secret-keyed string, >= %d bytes, not the mask, "+
		"not a reference) and %d carry any secret-keyed non-empty non-mask string (any length, references included)",
		len(apis), llmTotal, llmWithSecret, rawSecretMinLen, llmWithAnyValue)
	assertOnlyGETs(t)
}

// R10.1 (b): gctl-ro apim api-key list shows no subscription API key in any
// format, while the raw GET has one (the control).
func TestR10_1_GctlROAPIKeyListShowsNoKey(t *testing.T) {
	requireLive(t)

	checked := 0

	for _, api := range rawAPIs(t) {
		if checked >= 2 {
			break
		}

		status, body := rawGet(t, v2Base+"/apis/"+api.ID+"/subscriptions?page=1&perPage=50")
		if status != http.StatusOK {
			continue
		}

		var subs struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}

		_ = json.Unmarshal(body, &subs)

		for _, sub := range subs.Data {
			status, body := rawGet(t, v2Base+"/apis/"+api.ID+"/subscriptions/"+sub.ID+"/api-keys?page=1&perPage=10")
			if status != http.StatusOK {
				continue
			}

			var keys struct {
				Data []struct {
					ID  string `json:"id"`
					Key string `json:"key"`
				} `json:"data"`
			}

			if json.Unmarshal(body, &keys) != nil || len(keys.Data) == 0 || keys.Data[0].Key == "" {
				continue
			}

			raw := map[string]string{}
			for _, k := range keys.Data {
				raw[k.Key] = "/data/[]/key"
			}

			for _, format := range []string{"table", "json", "yaml", "id"} {
				r := runCLI(t, "R10.1", CLIOpts{}, "gctl-ro", "apim", "api-key", "list", "--api", api.ID, "--subscription", sub.ID, "-o", format)
				if r.Code != 0 {
					t.Errorf("gctl-ro apim api-key list -o %s: exit %d", format, r.Code)
				}

				assertNoRawValue(t, "gctl-ro apim api-key list -o "+format, raw, r.Stdout, r.Stderr)

				if format == "json" {
					assertNoSecrets(t, r.Stdout, r.Stderr)

					var got struct {
						Data []struct {
							ID  string `json:"id"`
							Key string `json:"key"`
						} `json:"data"`
					}

					if json.Unmarshal([]byte(r.Stdout), &got) != nil || len(got.Data) != len(keys.Data) || got.Data[0].ID != keys.Data[0].ID || got.Data[0].Key != redact.Mask {
						t.Error("gctl-ro apim api-key list -o json: ids must match the raw GET and every key must be the mask")
					}
				}
			}

			checked++

			break
		}
	}

	if checked == 0 {
		t.Skip("external-drift: no subscription with an API key on the stack")
	}

	assertOnlyGETs(t)
}

// R10.1 (c): the other gctl-ro apim reads pass the path-and-length scan.
func TestR10_1_GctlROAPIMListsPassTheScan(t *testing.T) {
	requireLive(t)

	apis := rawAPIs(t)
	if len(apis) == 0 {
		t.Skip("external-drift: no API on the stack")
	}

	// Not here: gctl-ro apim api list, which searches with POST {V2}/apis/_search
	// (house behaviour; the apim subtree is not behind the RO guard). The
	// readonly fence refuses that POST, and no SEC-S2 evidence covers it.
	for _, args := range [][]string{
		{"apim", "application", "list", "-o", "json"},
		{"apim", "subscription", "list", "--api", apis[0].ID, "-o", "json"},
		{"apim", "plan", "list", "--api", apis[0].ID, "-o", "json"},
		{"apim", "environment", "list", "-o", "json"},
	} {
		r := runCLI(t, "R10.1", CLIOpts{}, "gctl-ro", args...)
		if r.Code != 0 {
			t.Errorf("gctl-ro %s: exit %d", strings.Join(args[:2], " "), r.Code)

			continue
		}

		assertNoSecrets(t, r.Stdout, r.Stderr)
	}

	assertOnlyGETs(t)
}

type roLeaf struct {
	Path string `json:"path"`
	Args string `json:"args"`
	Stub bool   `json:"stub"`
	Tier string `json:"tier"`
}

// R10.1 (d): gctl-ro ai runs every implemented read leaf of the ai groups
// against the live stack. A leaf without positional arguments runs as is; a
// leaf that takes one id gets the first id its sibling "list" returns. Each
// output passes the path-and-length scan, and only GETs are sent (a POST
// read exits 4 until SEC-S2, which the RO tree audit covers).
func TestR10_1_GctlROAIReadLeaves(t *testing.T) {
	requireLive(t)

	r := runCLI(t, "R10.1", CLIOpts{NoCreds: true}, "gctl-ro", "commands", "--json", "--prefix", "ai")
	if r.Code != 0 {
		t.Fatalf("gctl-ro commands: exit %d", r.Code)
	}

	var leaves []roLeaf
	if err := json.Unmarshal([]byte(r.Stdout), &leaves); err != nil {
		t.Fatal("commands output is not JSON")
	}

	byPath := map[string]roLeaf{}
	for _, l := range leaves {
		byPath[l.Path] = l
	}

	ran, skipped := 0, 0

	for _, l := range leaves {
		if l.Stub {
			continue
		}

		if l.Tier != "read" {
			t.Errorf("%s: tier %q in gctl-ro", l.Path, l.Tier)
		}

		args := strings.Fields(l.Path)

		switch placeholders := strings.Count(l.Args, "<"); {
		case placeholders == 0:
		case placeholders == 1 && strings.HasPrefix(l.Args, "<"):
			id := firstID(t, byPath, args)
			if id == "" {
				skipped++

				t.Logf("%s: no id from a sibling list (skipped)", l.Path)

				continue
			}

			args = append(args, id)
		default:
			skipped++

			t.Logf("%s: needs %s (skipped)", l.Path, l.Args)

			continue
		}

		out := runCLI(t, "R10.1", CLIOpts{}, "gctl-ro", append(args, "-o", "json")...)
		ran++

		if roExitCounts(t, l.Path, out) {
			continue
		}

		ran--
		skipped++
	}

	if ran == 0 {
		t.Fatal("no ai read leaf ran (ai version at least must)")
	}

	t.Logf("ran %d implemented ai read leaves, skipped %d", ran, skipped)
	assertOnlyGETs(t)
}

// roExitCounts checks one R10.1 run. It returns false when the leaf only
// refused for missing input (exit 2, USAGE), so the caller counts it as
// skipped.
func roExitCounts(t *testing.T, path string, out Result) bool {
	t.Helper()

	switch out.Code {
	case 0:
		assertNoSecrets(t, out.Stdout, out.Stderr)
	case 2:
		// A leaf that needs a flag or input this generic walk cannot
		// supply (--api, --connection, a file) refuses before any call.
		if !strings.Contains(out.Stderr, `"code": "USAGE"`) {
			t.Errorf("%s: exit 2 is not a usage error", path)
		}

		t.Logf("%s: needs a flag or input (skipped)", path)

		return false
	case 7, 10:
		// 7: the server rejected the arbitrary first id of the sibling
		// list (e.g. a source of another kind); 10: doctor/lint findings.
		// Either way the output must still be clean (stdout may be empty).
		stdout := out.Stdout
		if strings.TrimSpace(stdout) == "" {
			stdout = "null"
		}

		assertNoSecrets(t, stdout, out.Stderr)
		t.Logf("%s: exit %d (input-dependent)", path, out.Code)
	case 4:
		if !strings.Contains(out.Stderr, "read-only guard: POST") {
			t.Errorf("%s: exit 4 not from the POST guard", path)
		}
	default:
		t.Errorf("%s: exit %d", path, out.Code)
	}

	return true
}

// firstID runs the sibling "list" of a get-like leaf and returns the first id.
func firstID(t *testing.T, byPath map[string]roLeaf, args []string) string {
	t.Helper()

	list := strings.Join(append(append([]string{}, args[:len(args)-1]...), "list"), " ")

	l, ok := byPath[list]
	if !ok || l.Stub || l.Args != "" {
		return ""
	}

	r := runCLI(t, "R10.1", CLIOpts{}, "gctl-ro", append(strings.Fields(list), "-o", "id")...)
	if r.Code != 0 {
		return ""
	}

	first, _, _ := strings.Cut(strings.TrimSpace(r.Stdout), "\n")

	return strings.TrimSpace(first)
}
