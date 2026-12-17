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

package platform

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	kit "gravitee.io/gctl/internal/aileaf/aileaftest"
)

// am403 is the platform module's relay of AM's 403 for an environment or
// domain id AM does not hold (live 4.14.3, spikes.md WP1-C8).
const am403 = `{"code":"am_upstream_error","message":"Permission denied","upstreamStatus":403}`

const (
	envs    = kit.Plat + "/environments"
	doms    = envs + "/e1/domains"
	dom1    = doms + "/d1"
	domain1 = `{"id":"d1","hrid":"agents","name":"Agents"}`
)

type readCase struct {
	args  []string
	route string
	body  string
	ids   string // -o id output ("" for an object)
	head  string // table header prefix ("" for an object)
}

func platformReads() map[string]readCase {
	return map[string]readCase{
		"am get":       {[]string{"am", "get"}, amCfg, cfgWithTk, "", ""},
		"env list":     {[]string{"am", "env", "list"}, envs, `[{"id":"e1","name":"Default"}]`, "e1", "ID"},
		"domain list":  {[]string{"am", "domain", "list", "--am-env", "e1"}, doms, `[` + domain1 + `]`, "d1", "ID"},
		"domain get":   {[]string{"am", "domain", "get", "d1", "--am-env", "e1"}, dom1, domain1, "", ""},
		"domain entry": {[]string{"am", "domain", "entrypoints", "d1", "--am-env", "e1"}, dom1 + "/entrypoints", `[{"id":"x","name":"n","url":"https://am.example.com/agents","defaultEntrypoint":true}]`, "x", "ID"},
	}
}

func norm(v any) any {
	b, _ := json.Marshal(v)

	var out any
	_ = json.Unmarshal(b, &out)

	return out
}

// Output class (05 §4.2): json and yaml carry equal data, -o id prints only
// the ids of a list, the table has its header.
func TestPlatformReadsOutputFormats(t *testing.T) {
	for name, rc := range platformReads() {
		run := func(format string) string {
			e, root := newEnv(kit.NewServer().On("GET", rc.route, kit.OK(rc.body)))
			e.F.OutputFormat = format

			if code := e.Run(t, root(), rc.args...); code != 0 {
				t.Fatalf("%s -o %s: exit %d: %s", name, format, code, e.Err.String())
			}

			return e.Out.String()
		}

		var fromJSON, fromYAML any
		if err := json.Unmarshal([]byte(run("json")), &fromJSON); err != nil {
			t.Fatalf("%s: json: %v", name, err)
		}

		if err := yaml.Unmarshal([]byte(run("yaml")), &fromYAML); err != nil {
			t.Fatalf("%s: yaml: %v", name, err)
		}

		if !reflect.DeepEqual(norm(fromJSON), norm(fromYAML)) {
			t.Errorf("%s: json and yaml differ:\n%v\n%v", name, fromJSON, fromYAML)
		}

		if rc.ids != "" {
			if got := strings.TrimSpace(run("id")); got != rc.ids {
				t.Errorf("%s: -o id = %q, want %q", name, got, rc.ids)
			}
		}

		if rc.head != "" {
			if got := run("table"); !strings.HasPrefix(got, rc.head) {
				t.Errorf("%s: table = %q", name, got)
			}
		}
	}
}

// Errors class: a server error on the first call keeps its exit code and the
// JSON error envelope, and no write leaf sends a mutating request after it.
func TestPlatformLeavesKeepServerErrorCodes(t *testing.T) {
	body := file(t, `{"baseUrl":"https://am.example.com"}`)
	leaves := map[string]struct {
		args          []string
		method, route string
	}{
		"am get":       {[]string{"am", "get"}, "GET", amCfg},
		"env list":     {[]string{"am", "env", "list"}, "GET", envs},
		"domain list":  {[]string{"am", "domain", "list", "--am-env", "e1"}, "GET", doms},
		"domain get":   {[]string{"am", "domain", "get", "d1", "--am-env", "e1"}, "GET", dom1},
		"domain entry": {[]string{"am", "domain", "entrypoints", "d1", "--am-env", "e1"}, "GET", dom1 + "/entrypoints"},
		"am set":       {[]string{"am", "set", "-f", file(t, `{"baseUrl":"https://am.example.com","amOrganizationId":"o"}`), "--dry-run"}, "GET", amCfg},
		"am test":      {[]string{"am", "test", "-f", body}, "POST", amCfg + "/_test"},
	}

	for name, l := range leaves {
		for status, want := range map[int]int{401: 3, 403: 4, 500: 9} {
			srv := kit.NewServer().On(l.method, l.route, kit.Status(status, `{"message":"synthetic"}`))
			if l.method == "POST" {
				srv.On("GET", amCfg, kit.OK(cfgWithTk))
			}

			e, root := newEnv(srv)

			if code := e.Run(t, root(), l.args...); code != want {
				t.Errorf("%s / %d: exit %d, want %d", name, status, code, want)

				continue
			}

			if env := e.ErrorEnvelope(t); env["code"] == nil {
				t.Errorf("%s / %d: no error envelope", name, status)
			}

			if l.method == "GET" && len(e.Mutating()) != 0 {
				t.Errorf("%s / %d: calls %v", name, status, e.Calls())
			}
		}
	}

	// A 400 of the _test route (a body the server cannot read) is exit 7.
	e, root := newEnv(kit.NewServer().On("GET", amCfg, kit.OK(cfgWithTk)).On("POST", amCfg+"/_test", kit.Status(400, `{"message":"bad request"}`)))
	if code := e.Run(t, root(), "am", "test", "-f", body); code != 7 {
		t.Fatalf("am test 400: exit %d, want 7", code)
	}
}

// Refusal class: bad ids and a missing --am-env exit 2 before any request.
func TestPlatformReadsRefuseBadIDsWithoutACall(t *testing.T) {
	for _, args := range [][]string{
		{"am", "domain", "get", "a/b", "--am-env", "e1"},
		{"am", "domain", "entrypoints", "a/b", "--am-env", "e1"},
		{"am", "domain", "get", "d1"},
		{"am", "domain", "entrypoints", "d1"},
		{"am", "domain", "list", "--am-env", "a/b"},
		{"am", "env", "list", "extra"},
		{"am", "get", "extra"},
	} {
		e, root := newEnv(kit.NewServer())
		if code := e.Run(t, root(), args...); code != 2 || len(e.Calls()) != 0 {
			t.Errorf("%v: exit %d calls %v", args, code, e.Calls())
		}
	}
}

// Product gap (spikes.md WP1-C8): the platform module answers an AM
// environment or domain id that AM does not hold with 403 am_upstream_error.
// The leaf lists the environments (and the domains): an id they do not hold
// exits 5; a listed id, a list that cannot be read, or another 403 keeps the
// 403 (exit 4).
func TestPlatformUnknownIDIsNotFound(t *testing.T) {
	envList := kit.OK(`[{"id":"e1","name":"Default"}]`)
	domList := kit.OK(`[` + domain1 + `]`)
	other := kit.OK(`[{"id":"d9","hrid":"x","name":"X"}]`)

	cases := []struct {
		name  string
		args  []string
		route string
		get   kit.Reply
		envs  kit.Reply
		doms  kit.Reply
		want  int
	}{
		{"domain get, unknown domain", []string{"am", "domain", "get", "d1", "--am-env", "e1"}, dom1, kit.Status(403, am403), envList, other, 5},
		{"domain get, listed domain", []string{"am", "domain", "get", "d1", "--am-env", "e1"}, dom1, kit.Status(403, am403), envList, domList, 4},
		{"domain get, domain list refused", []string{"am", "domain", "get", "d1", "--am-env", "e1"}, dom1, kit.Status(403, am403), envList, kit.Status(403, am403), 4},
		{"entrypoints, unknown domain", []string{"am", "domain", "entrypoints", "d1", "--am-env", "e1"}, dom1 + "/entrypoints", kit.Status(403, am403), envList, other, 5},
		{"domain get, unknown env", []string{"am", "domain", "get", "d1", "--am-env", "e2"}, envs + "/e2/domains/d1", kit.Status(403, am403), envList, other, 5},
		{"domain list, unknown env", []string{"am", "domain", "list", "--am-env", "e2"}, envs + "/e2/domains", kit.Status(403, am403), envList, other, 5},
		{"domain list, listed env", []string{"am", "domain", "list", "--am-env", "e1"}, doms, kit.Status(403, am403), envList, other, 4},
		{"domain get, env list refused", []string{"am", "domain", "get", "d1", "--am-env", "e1"}, dom1, kit.Status(403, am403), kit.Status(500, "{}"), other, 4},
		{"domain get, another 403", []string{"am", "domain", "get", "d1", "--am-env", "e1"}, dom1, kit.Status(403, `{"message":"no"}`), envList, other, 4},
	}

	for _, tc := range cases {
		srv := kit.NewServer().On("GET", tc.route, tc.get).On("GET", envs, tc.envs)
		if tc.route != doms {
			srv.On("GET", doms, tc.doms)
		}

		e, root := newEnv(srv)
		if code := e.Run(t, root(), tc.args...); code != tc.want {
			t.Errorf("%s: exit %d, want %d: %s", tc.name, code, tc.want, e.Err.String())
		}

		if tc.want == 5 && strings.TrimSpace(e.Out.String()) != "" {
			t.Errorf("%s: stdout %q", tc.name, e.Out.String())
		}
	}
}

// am set: the dry run plans the PUT and its read-back and sends nothing; a
// field that reads back differently exits 6 after exactly one PUT.
func TestAMSetDryRunAndReadBackMismatch(t *testing.T) {
	body := file(t, `{"baseUrl":"https://am.example.com","amOrganizationId":"o","defaultDomainHrid":"d2"}`)

	e, root := newEnv(setServer(cfgWithTk))
	if code := e.Run(t, root(), "am", "set", "-f", body, "--dry-run"); code != 0 {
		t.Fatalf("dry run exit %d: %s", code, e.Err.String())
	}

	out := e.JSON(t)
	items, _ := out["items"].([]any)
	tok, _ := out["confirmToken"].(string)

	if out["tier"] != "dangerous" || len(items) != 2 || tok == "" || len(e.Mutating()) != 0 {
		t.Fatalf("plan %v calls %v", out, e.Calls())
	}

	moved := strings.Replace(cfgWithTk, `"defaultDomainHrid":"d"`, `"defaultDomainHrid":"other"`, 1)

	e2, root2 := newEnv(setServer(moved))
	if code := e2.Run(t, root2(), "am", "set", "-f", body, "--confirm", tok); code != 6 || e2.Count("PUT", amCfg) != 1 {
		t.Fatalf("read-back mismatch: exit %d calls %v", code, e2.Calls())
	}
}

// am test: the dry run plans the one POST and sends nothing.
func TestAMTestDryRunSendsNothing(t *testing.T) {
	e, root := newEnv(kit.NewServer().On("GET", amCfg, kit.OK(cfgWithTk)))

	if code := e.Run(t, root(), "am", "test", "-f", file(t, `{"baseUrl":"https://am.example.com"}`), "--dry-run"); code != 0 {
		t.Fatalf("exit %d: %s", code, e.Err.String())
	}

	if items, _ := e.JSON(t)["items"].([]any); len(items) != 1 || len(e.Mutating()) != 0 {
		t.Fatalf("items %v calls %v", items, e.Calls())
	}
}

// ---- am set: full replace, unchanged, value rules (WP1-R2S4) -------------

// cfgFull is a stored connection with every field set.
const cfgFull = `{"baseUrl":"https://am.example.com","amOrganizationId":"o","environmentId":"e","defaultDomainId":"d1",` +
	`"defaultDomainHrid":"d","gatewayUrl":"https://amgw.example.com","hasAccessToken":true}`

// A file equal to the stored connection (baseUrl compared without trailing
// slashes, as the server stores it) and no token: status unchanged, no PUT,
// no confirmation; its dry run has no item. The same file with a token
// plans the PUT (the token cannot be compared).
func TestAMSetUnchangedSendsNothing(t *testing.T) {
	same := file(t, `{"baseUrl":"https://am.example.com/","amOrganizationId":"o","environmentId":"e","defaultDomainId":"d1",`+
		`"defaultDomainHrid":"d","gatewayUrl":"https://amgw.example.com"}`)

	e, root := newEnv(kit.NewServer().On("GET", amCfg, kit.OK(cfgFull)))
	if code := e.Run(t, root(), "am", "set", "-f", same); code != 0 {
		t.Fatalf("exit %d: %s", code, e.Err.String())
	}

	if out := e.JSON(t); out["status"] != "unchanged" || out["hasAccessToken"] != true || len(e.Mutating()) != 0 {
		t.Fatalf("output %v calls %v", out, e.Calls())
	}

	e2, root2 := newEnv(kit.NewServer().On("GET", amCfg, kit.OK(cfgFull)))
	if code := e2.Run(t, root2(), "am", "set", "-f", same, "--dry-run"); code != 0 {
		t.Fatalf("dry run exit %d", code)
	}

	if items, _ := e2.JSON(t)["items"].([]any); len(items) != 0 || len(e2.Mutating()) != 0 {
		t.Fatalf("dry run items %v calls %v", items, e2.Calls())
	}

	e3, root3 := newEnv(kit.NewServer().On("GET", amCfg, kit.OK(cfgFull)))
	e3.In.WriteString(token)

	if code := e3.Run(t, root3(), "am", "set", "-f", same, "--token-stdin", "--dry-run"); code != 0 {
		t.Fatalf("token dry run exit %d", code)
	}

	items, _ := e3.JSON(t)["items"].([]any)
	if len(items) != 2 || !strings.Contains(e3.Out.String(), "replaces the access token") {
		t.Fatalf("token dry run plan %s", e3.Out.String())
	}

	kit.MustNotContain(t, e3.Out.String()+e3.Err.String(), token)
}

// The PUT replaces every field (AmConnectionServiceImpl.save): a field the
// file leaves out is cleared, the plan names it, and the read-back requires
// it to be empty. A baseUrl with a trailing slash reads back without it.
func TestAMSetNamesAndChecksClearedFields(t *testing.T) {
	partial := file(t, `{"baseUrl":"https://am2.example.com/","amOrganizationId":"o","environmentId":"e"}`)

	e, root := newEnv(kit.NewServer().On("GET", amCfg, kit.OK(cfgFull)))
	if code := e.Run(t, root(), "am", "set", "-f", partial, "--dry-run"); code != 0 {
		t.Fatalf("dry run exit %d: %s", code, e.Err.String())
	}

	out := e.Out.String()
	for _, want := range []string{"leaves out defaultDomainId, defaultDomainHrid, gatewayUrl", "changes baseUrl, defaultDomainId"} {
		if !strings.Contains(out, want) {
			t.Fatalf("the plan does not say %q: %s", want, out)
		}
	}

	tok, _ := e.JSON(t)["confirmToken"].(string)
	cleared := `{"baseUrl":"https://am2.example.com","amOrganizationId":"o","environmentId":"e","defaultDomainId":null,` +
		`"defaultDomainHrid":null,"gatewayUrl":null,"hasAccessToken":true}`

	for after, want := range map[string]int{cleared: 0, strings.Replace(cfgFull, "am.example.com", "am2.example.com", 1): 6} {
		srv := kit.NewServer().On("GET", amCfg, kit.OK(cfgFull), kit.OK(after)).On("PUT", amCfg, kit.OK(after))
		e2, root2 := newEnv(srv)

		if code := e2.Run(t, root2(), "am", "set", "-f", partial, "--confirm", tok); code != want || e2.Count("PUT", amCfg) != 1 {
			t.Fatalf("read-back %s: exit %d (want %d) calls %v", after, code, want, e2.Calls())
		}

		if sent, _ := srv.Bodies("PUT", amCfg)[0].(map[string]any); len(sent) != 3 || sent[amTokenKey] != nil {
			t.Fatalf("PUT body %v", sent)
		}
	}
}

// amOrganizationId is required (the save refuses a blank one); every value
// is a string; a token of only whitespace would clear the stored token. All
// exit 2 before any request.
func TestAMWritesRefuseBadValuesBeforeAnyCall(t *testing.T) {
	cases := map[string]struct {
		leaf, body, stdin string
	}{
		"set without org":     {"set", `{"baseUrl":"https://am.example.com"}`, ""},
		"set blank org":       {"set", `{"baseUrl":"https://am.example.com","amOrganizationId":"  "}`, ""},
		"set number":          {"set", `{"baseUrl":"https://am.example.com","amOrganizationId":7}`, ""},
		"test object":         {"test", `{"baseUrl":{"u":"https://am.example.com"}}`, ""},
		"set space token":     {"set", `{"baseUrl":"https://am.example.com","amOrganizationId":"o"}`, "   \n"},
		"test space token":    {"test", `{"baseUrl":"https://am.example.com"}`, " \t\n"},
		"set null is allowed": {"set", `{"baseUrl":"https://am.example.com","amOrganizationId":"o","gatewayUrl":null}`, ""},
	}

	for name, tc := range cases {
		e, root := newEnv(kit.NewServer().On("GET", amCfg, kit.OK(cfgWithTk)))
		args := []string{"am", tc.leaf, "-f", file(t, tc.body), "--dry-run"}

		if tc.stdin != "" {
			e.In.WriteString(tc.stdin)

			args = append(args, "--token-stdin")
		}

		want, calls := 2, 0
		if strings.HasSuffix(name, "allowed") {
			want, calls = 0, 1
		}

		if code := e.Run(t, root(), args...); code != want || len(e.Calls()) != calls {
			t.Errorf("%s: exit %d calls %v", name, code, e.Calls())
		}
	}
}
