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
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	kit "gravitee.io/gctl/internal/aileaf/aileaftest"
	"gravitee.io/gctl/internal/cmdmeta"
)

const (
	amCfg     = kit.Plat + "/am-config"
	token     = "synthetic-am-access-token-0123456789"
	cfgNoTok  = `{"baseUrl":"https://am.example.com","amOrganizationId":"o","hasAccessToken":false,"defaultDomainHrid":"d"}`
	cfgWithTk = `{"baseUrl":"https://am.example.com","amOrganizationId":"o","hasAccessToken":true,"defaultDomainHrid":"d"}`
)

func newEnv(srv *kit.Server) (*kit.Env, func() *cobra.Command) {
	e := kit.New(srv)

	return e, func() *cobra.Command { return NewPlatformCmd(e.F) }
}

func file(t *testing.T, content string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "in.json")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

func TestTiers(t *testing.T) {
	_, root := newEnv(kit.NewServer())

	for path, tier := range map[string]string{"am get": "read", "am set": "dangerous", "am test": "write", "am env list": "read",
		"am domain list": "read", "am domain get": "read", "am domain entrypoints": "read"} {
		c, _, err := root().Find(strings.Fields(path))
		if err != nil || cmdmeta.Tier(c) != tier || cmdmeta.MaxTierOf(c) != tier {
			t.Errorf("%s tier = %s/%s, want %s", path, cmdmeta.Tier(c), cmdmeta.MaxTierOf(c), tier)
		}
	}
}

// hasAccessToken stays a boolean; a token value under a secret key is masked.
func TestAMGetKeepsHasAccessTokenBoolean(t *testing.T) {
	e, root := newEnv(kit.NewServer().On("GET", amCfg, kit.OK(`{"baseUrl":"https://am.example.com","hasAccessToken":true,"accessToken":"`+token+`"}`)))

	if code := e.Run(t, root(), "am", "get"); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	kit.MustNotContain(t, e.Out.String(), token)

	if e.JSON(t)["hasAccessToken"] != true {
		t.Fatalf("hasAccessToken must stay a boolean: %s", e.Out.String())
	}
}

func TestEnvAndDomainReads(t *testing.T) {
	srv := kit.NewServer().
		On("GET", kit.Plat+"/environments", kit.OK(`[{"id":"e1","name":"Default"}]`)).
		On("GET", kit.Plat+"/environments/e1/domains", kit.OK(`[{"id":"d1","hrid":"agents","name":"Agents"}]`)).
		On("GET", kit.Plat+"/environments/e1/domains/d1", kit.OK(`{"id":"d1","hrid":"agents","name":"Agents"}`)).
		On("GET", kit.Plat+"/environments/e1/domains/d1/entrypoints", kit.OK(`[{"id":"x","name":"n","url":"https://am.example.com/agents","defaultEntrypoint":true}]`))

	for args, want := range map[string]string{
		"am env list":                          "GET " + kit.Plat + "/environments",
		"am domain list --am-env e1":           "GET " + kit.Plat + "/environments/e1/domains",
		"am domain get d1 --am-env e1":         "GET " + kit.Plat + "/environments/e1/domains/d1",
		"am domain entrypoints d1 --am-env e1": "GET " + kit.Plat + "/environments/e1/domains/d1/entrypoints",
	} {
		e, root := newEnv(srv)
		if code := e.Run(t, root(), strings.Fields(args)...); code != 0 || strings.Join(e.Calls(), ",") != want {
			t.Errorf("%s: exit %d calls %v", args, code, e.Calls())
		}
	}

	e, root := newEnv(srv)
	if code := e.Run(t, root(), "am", "domain", "list"); code != 2 || len(e.Calls()) != 0 {
		t.Fatalf("missing --am-env: exit %d calls %v", code, e.Calls())
	}
}

func setServer(after string) *kit.Server {
	return kit.NewServer().On("GET", amCfg, kit.OK(cfgNoTok), kit.OK(after)).On("PUT", amCfg, kit.OK("{}"))
}

// W1b.8 (unit only, P1b-8): am set is never sent live.
func TestAMSetReadsTheTokenFromStdinAndNeedsConfirmation(t *testing.T) {
	body := file(t, `{"baseUrl":"https://am.example.com","amOrganizationId":"o","defaultDomainHrid":"d"}`)

	e, root := newEnv(setServer(cfgWithTk))
	e.In.WriteString(token)

	if code := e.Run(t, root(), "am", "set", "-f", body, "--token-stdin"); code != 2 || e.Count("PUT", amCfg) != 0 {
		t.Fatalf("unconfirmed: exit %d calls %v", code, e.Calls())
	}

	kit.MustNotContain(t, e.Out.String()+e.Err.String(), token)

	e2, root2 := newEnv(setServer(cfgWithTk))
	e2.In.WriteString(token)
	tok := e2.ConfirmToken(t, root2, "am", "set", "-f", body, "--token-stdin")

	srv := setServer(cfgWithTk)
	e3, root3 := newEnv(srv)
	e3.In.WriteString(token)

	if code := e3.Run(t, root3(), "am", "set", "-f", body, "--token-stdin", "--confirm", tok); code != 0 {
		t.Fatalf("exit = %d: %s", code, e3.Err.String())
	}

	sent, _ := srv.Bodies("PUT", amCfg)[0].(map[string]any)
	if sent[amTokenKey] != token || sent["baseUrl"] != "https://am.example.com" {
		t.Fatalf("PUT body keys wrong")
	}

	kit.MustNotContain(t, e3.Out.String()+e3.Err.String(), token)

	if want := []string{"GET " + amCfg, "PUT " + amCfg, "GET " + amCfg}; strings.Join(e3.Calls(), "|") != strings.Join(want, "|") {
		t.Fatalf("calls = %v", e3.Calls())
	}

	e4, root4 := newEnv(setServer(cfgNoTok))
	e4.In.WriteString(token)

	if code := e4.Run(t, root4(), "am", "set", "-f", body, "--token-stdin", "--confirm", tok); code != 6 {
		t.Fatalf("hasAccessToken false after sending one: exit = %d, want 6", code)
	}
}

func TestAMSetRefusesATokenInTheFile(t *testing.T) {
	e, root := newEnv(setServer(cfgWithTk))

	if code := e.Run(t, root(), "am", "set", "-f", file(t, `{"baseUrl":"x","accessToken":"`+token+`"}`)); code != 2 || len(e.Calls()) != 0 {
		t.Fatalf("exit %d calls %v", code, e.Calls())
	}

	kit.MustNotContain(t, e.Out.String()+e.Err.String(), token)
}

func TestAMTestIsWriteAndPostsOnce(t *testing.T) {
	srv := kit.NewServer().On("GET", amCfg, kit.OK(cfgWithTk)).On("POST", amCfg+"/_test", kit.OK(`{"ok":true,"status":200}`))
	e, root := newEnv(srv)
	e.In.WriteString(token)

	if code := e.Run(t, root(), "am", "test", "-f", file(t, `{"baseUrl":"https://am.example.com"}`), "--token-stdin"); code != 0 {
		t.Fatalf("exit = %d: %s", code, e.Err.String())
	}

	if e.Count("POST", amCfg+"/_test") != 1 || len(e.Mutating()) != 1 || e.JSON(t)["ok"] != true {
		t.Fatalf("calls %v out %s", e.Calls(), e.Out.String())
	}

	kit.MustNotContain(t, e.Out.String()+e.Err.String(), token)
}

// O-9: AmDtos$AmConnectionRequest (platform 4.14.3) is the body of both the
// PUT and _test; the token travels as serviceAccountAccessToken.
var amConnectionDTO = []string{
	"baseUrl", "serviceAccountAccessToken", "amOrganizationId", "environmentId", "defaultDomainId", "defaultDomainHrid", "gatewayUrl",
}

func assertAMConnectionShape(t *testing.T, body any) {
	t.Helper()

	m, _ := body.(map[string]any)
	if m == nil {
		t.Fatalf("body is not an object: %T", body)
	}

	for k := range m {
		if !slices.Contains(amConnectionDTO, k) {
			t.Errorf("the body sends %q, which AmConnectionRequest does not read", k)
		}
	}
}

func TestAMWriteBodiesMatchTheDTO(t *testing.T) {
	full := file(t, `{"baseUrl":"https://am.example.com","amOrganizationId":"o","environmentId":"e",`+
		`"defaultDomainId":"d1","defaultDomainHrid":"d","gatewayUrl":"https://amgw.example.com"}`)

	e, root := newEnv(setServer(cfgWithTk))
	e.In.WriteString(token)
	tok := e.ConfirmToken(t, root, "am", "set", "-f", full, "--token-stdin")

	srv := setServer(strings.Replace(cfgWithTk, `}`, `,"environmentId":"e","defaultDomainId":"d1",`+
		`"defaultDomainHrid":"d","gatewayUrl":"https://amgw.example.com"}`, 1))
	e2, root2 := newEnv(srv)
	e2.In.WriteString(token)

	if code := e2.Run(t, root2(), "am", "set", "-f", full, "--token-stdin", "--confirm", tok); code != 0 {
		t.Fatalf("exit = %d: %s", code, e2.Err.String())
	}

	sent := srv.Bodies("PUT", amCfg)[0]
	assertAMConnectionShape(t, sent)

	if m, _ := sent.(map[string]any); m["serviceAccountAccessToken"] != token || m["accessToken"] != nil {
		t.Fatal("the token is not sent as serviceAccountAccessToken")
	}

	tsrv := kit.NewServer().On("GET", amCfg, kit.OK(cfgWithTk)).On("POST", amCfg+"/_test", kit.OK(`{"ok":true,"status":200}`))
	e3, root3 := newEnv(tsrv)
	e3.In.WriteString(token)

	if code := e3.Run(t, root3(), "am", "test", "-f", full, "--token-stdin"); code != 0 {
		t.Fatalf("test exit = %d", code)
	}

	assertAMConnectionShape(t, tsrv.Bodies("POST", amCfg+"/_test")[0])
}

func TestAMWritesRefuseUnknownKeysAndNeedBaseURL(t *testing.T) {
	for _, leaf := range []string{"set", "test"} {
		e, root := newEnv(setServer(cfgWithTk))
		if code := e.Run(t, root(), "am", leaf, "-f", file(t, `{"baseUrl":"https://am.example.com","domain":"x"}`), "--dry-run"); code != 2 || len(e.Calls()) != 0 {
			t.Errorf("%s with an unknown key: exit %d calls %v", leaf, code, e.Calls())
		}
	}

	e, root := newEnv(setServer(cfgWithTk))
	if code := e.Run(t, root(), "am", "set", "-f", file(t, `{"defaultDomainHrid":"d"}`), "--dry-run"); code != 2 || len(e.Calls()) != 0 {
		t.Errorf("set without baseUrl: exit %d calls %v", code, e.Calls())
	}

	// _test falls back to the stored connection: baseUrl is optional there.
	srv := kit.NewServer().On("POST", amCfg+"/_test", kit.OK(`{"ok":true,"status":200}`))
	e2, root2 := newEnv(srv)

	if code := e2.Run(t, root2(), "am", "test", "-f", file(t, `{}`)); code != 0 {
		t.Errorf("test with an empty file: exit %d", code)
	}
}

func TestAMTestRefusedConnectionExits10(t *testing.T) {
	srv := kit.NewServer().On("GET", amCfg, kit.OK(cfgWithTk)).On("POST", amCfg+"/_test",
		kit.OK(`{"ok":false,"status":401,"message":"Access Management rejected the connection"}`))
	e, root := newEnv(srv)
	e.In.WriteString(token)

	if code := e.Run(t, root(), "am", "test", "-f", file(t, `{"baseUrl":"https://am.example.com"}`), "--token-stdin"); code != 10 {
		t.Fatalf("exit = %d, want 10", code)
	}

	if out := e.JSON(t); out["ok"] != false {
		t.Fatalf("the result is not printed: %s", e.Out.String())
	}

	if !strings.Contains(e.Err.String(), "status 401") {
		t.Fatalf("stderr = %s", e.Err.String())
	}

	e2, root2 := newEnv(kit.NewServer().On("POST", amCfg+"/_test", kit.OK(`{"status":200}`)))
	if code := e2.Run(t, root2(), "am", "test", "-f", file(t, `{}`)); code != 1 {
		t.Fatalf("an answer without ok: exit %d, want 1", code)
	}
}

// SR-WP1C-01: without --token-stdin the server sends the STORED access token
// to the file's baseUrl, so only the stored baseUrl is accepted; another URL
// exits 2 with no POST (dry run too). With a token from stdin a new https
// URL is tested and the plan names it. Userinfo and a plain-http
// non-loopback URL that is not the stored one are refused (test and set).
func TestAMTestNeverSendsTheStoredTokenToANewURL(t *testing.T) {
	const inNetwork = `{"baseUrl":"http://am-management.example.com:8093","hasAccessToken":true}`

	srvFor := func(cfg string) *kit.Server {
		return kit.NewServer().On("GET", amCfg, kit.OK(cfg)).On("POST", amCfg+"/_test", kit.OK(`{"ok":true,"status":200}`))
	}

	for name, c := range map[string]struct {
		cfg, body string
		token     bool
		want      int
	}{
		"new URL, stored token":        {cfgWithTk, `{"baseUrl":"https://attacker.example.com"}`, false, 2},
		"new URL, dry run":             {cfgWithTk, `{"baseUrl":"https://attacker.example.com"}`, false, 2},
		"userinfo, own token":          {cfgWithTk, `{"baseUrl":"https://u:p@am.example.com"}`, true, 2},
		"plain http elsewhere, token":  {cfgWithTk, `{"baseUrl":"http://am-plain.example.com"}`, true, 2},
		"not a string":                 {cfgWithTk, `{"baseUrl":42}`, false, 2},
		"stored URL, stored token":     {cfgWithTk, `{"baseUrl":"https://am.example.com/"}`, false, 0},
		"no baseUrl, stored token":     {cfgWithTk, `{"defaultDomainHrid":"d"}`, false, 0},
		"new https URL, own token":     {cfgWithTk, `{"baseUrl":"https://am2.example.com"}`, true, 0},
		"stored in-network http URL":   {inNetwork, `{"baseUrl":"http://am-management.example.com:8093"}`, false, 0},
		"loopback http URL, own token": {cfgWithTk, `{"baseUrl":"http://127.0.0.1:8093"}`, true, 0},
	} {
		srv := srvFor(c.cfg)
		e, root := newEnv(srv)

		args := []string{"am", "test", "-f", file(t, c.body)}
		if c.token {
			e.In.WriteString(token)
			args = append(args, "--token-stdin")
		}

		if strings.HasSuffix(name, "dry run") {
			args = append(args, "--dry-run")
		}

		if code := e.Run(t, root(), args...); code != c.want {
			t.Errorf("%s: exit %d, want %d: %s", name, code, c.want, e.Err.String())
		}

		if posts := srv.Bodies("POST", amCfg+"/_test"); (c.want == 0) != (len(posts) == 1) {
			t.Errorf("%s: %d POSTs", name, len(posts))
		}

		kit.MustNotContain(t, e.Out.String()+e.Err.String(), token)
	}

	// The plan names the URL and the token used.
	e, root := newEnv(srvFor(cfgWithTk))
	e.In.WriteString(token)

	if code := e.Run(t, root(), "am", "test", "-f", file(t, `{"baseUrl":"https://am2.example.com"}`), "--token-stdin", "--dry-run"); code != 0 {
		t.Fatalf("dry run exit %d", code)
	}

	if out := e.Out.String(); !strings.Contains(out, "https://am2.example.com") || !strings.Contains(out, "access token from stdin") {
		t.Fatalf("the plan does not name the URL and the token: %s", out)
	}

	// am set applies the same URL rule before any PUT.
	for _, body := range []string{`{"baseUrl":"https://u:p@am.example.com"}`, `{"baseUrl":"http://am-plain.example.com"}`} {
		se, sroot := newEnv(setServer(cfgWithTk))
		if code := se.Run(t, sroot(), "am", "set", "-f", file(t, body), "--dry-run"); code != 2 || len(se.Mutating()) != 0 {
			t.Errorf("set %s: exit %d calls %v", body, code, se.Calls())
		}
	}

	c, _, err := root().Find([]string{"am", "test"})
	if err != nil || c.Annotations[cmdmeta.KeySecurityRelevant] != "true" {
		t.Fatal("am test is not securityRelevant")
	}
}
