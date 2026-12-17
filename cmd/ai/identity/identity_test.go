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

package identity

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	kit "gravitee.io/gctl/internal/aileaf/aileaftest"
	"gravitee.io/gctl/internal/cmdmeta"
)

const (
	idps     = kit.AIM + "/catalog/agent-identity-providers"
	dom      = kit.AIM + "/identity/environments/e1/domains/d1"
	idp      = `{"id":"i1","name":"dr-idp","issuerUrl":"https://idp.example.com","agentCount":0}`
	agent    = `{"id":"g1","name":"dr-agent","clientId":"cid","settings":{"agent":{"agentType":"AUTONOMOUS"}}}`
	clientSc = "synthetic-client-secret-0123456789abcdef"
)

var am = []string{"--am-env", "e1", "--domain", "d1"}

func newEnv(srv *kit.Server) (*kit.Env, func() *cobra.Command) {
	e := kit.New(srv)

	return e, func() *cobra.Command { return NewIdentityCmd(e.F) }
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

	want := map[string]string{
		"provider list": "read", "provider create": "write", "provider update": "write", "provider delete": "dangerous",
		"am-agent create": "write", "am-agent update": "write", "am-agent delete": "dangerous",
		"am-agent set-credential": "dangerous", "trust-domain create": "dangerous", "cimd validate": "write",
		"cimd status": "read", "idp list": "read",
	}

	// provider update and am-agent update escalate at runtime (SR-WP1-03/04).
	maxTier := map[string]string{"provider update": "dangerous", "am-agent update": "dangerous"}

	for path, tier := range want {
		c, _, err := root().Find(strings.Fields(path))

		wantMax := tier
		if m, ok := maxTier[path]; ok {
			wantMax = m
		}

		if err != nil || cmdmeta.Tier(c) != tier || cmdmeta.MaxTierOf(c) != wantMax {
			t.Errorf("%s tier = %s/%s, want %s/%s", path, cmdmeta.Tier(c), cmdmeta.MaxTierOf(c), tier, wantMax)
		}
	}
}

func TestProviderListPagesFromOne(t *testing.T) {
	e, root := newEnv(kit.NewServer().On("GET", idps, kit.OK(`{"data":[`+idp+`],"pagination":{"page":1,"perPage":10,"totalCount":1}}`)))

	if code := e.Run(t, root(), "provider", "list", "--page", "2", "--per-page", "5"); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	if got := e.Calls()[0]; got != "GET "+idps+"?page=2&perPage=5" {
		t.Fatalf("call = %s", got)
	}
}

func providerCreateServer(existing string) *kit.Server {
	return kit.NewServer().
		On("GET", idps, kit.OK(existing)).
		On("POST", idps, kit.OK(idp)).
		On("GET", idps+"/i1", kit.OK(idp))
}

func TestProviderCreate(t *testing.T) {
	srv := providerCreateServer(`{"data":[],"pagination":{"totalCount":0}}`)
	e, root := newEnv(srv)

	if code := e.Run(t, root(), "provider", "create", "--name", "dr-idp", "--issuer-url", "https://idp.example.com"); code != 0 {
		t.Fatalf("exit = %d: %s", code, e.Err.String())
	}

	if out := e.JSON(t); out["id"] != "i1" || out["status"] != "created" {
		t.Fatalf("output = %v", out)
	}

	e2, root2 := newEnv(providerCreateServer(`{"data":[` + idp + `]}`))
	if code := e2.Run(t, root2(), "provider", "create", "--name", "dr-idp", "--issuer-url", "https://other.example.com"); code != 6 {
		t.Fatalf("taken name: exit = %d, want 6", code)
	}

	if e2.Count("POST", idps) != 0 {
		t.Fatalf("calls = %v", e2.Calls())
	}

	e3, root3 := newEnv(kit.NewServer())
	if code := e3.Run(t, root3(), "provider", "create", "--name", "x", "--issuer-url", "ftp://x"); code != 2 || len(e3.Calls()) != 0 {
		t.Fatalf("bad issuer: exit %d calls %v", code, e3.Calls())
	}
}

func TestProviderUpdateIdempotent(t *testing.T) {
	renamed := strings.Replace(idp, "dr-idp", "dr-idp-b", 1)
	srv := kit.NewServer().On("GET", idps+"/i1", kit.OK(idp), kit.OK(renamed)).On("PUT", idps+"/i1", kit.OK(renamed))
	e, root := newEnv(srv)
	change := file(t, `{"name":"dr-idp-b"}`)

	if code := e.Run(t, root(), "provider", "update", "i1", "-f", change); code != 0 {
		t.Fatalf("exit = %d: %s", code, e.Err.String())
	}

	body, _ := srv.Bodies("PUT", idps+"/i1")[0].(map[string]any)
	if body["name"] != "dr-idp-b" || body["issuerUrl"] != "https://idp.example.com" {
		t.Fatalf("PUT body = %v", body)
	}

	e2, root2 := newEnv(kit.NewServer().On("GET", idps+"/i1", kit.OK(renamed)))
	if code := e2.Run(t, root2(), "provider", "update", "i1", "-f", change); code != 0 || e2.Count("PUT", idps+"/i1") != 0 {
		t.Fatalf("second run: exit %d calls %v", code, e2.Calls())
	}
}

func TestProviderDelete(t *testing.T) {
	mk := func(after kit.Reply) *kit.Server {
		return kit.NewServer().On("GET", idps+"/i1", kit.OK(idp), after).On("DELETE", idps+"/i1", kit.OK(""))
	}

	e, root := newEnv(mk(kit.Status(404, "{}")))
	if code := e.Run(t, root(), "provider", "delete", "i1"); code != 2 || e.Count("DELETE", idps+"/i1") != 0 {
		t.Fatalf("unconfirmed: exit %d calls %v", code, e.Calls())
	}

	e2, root2 := newEnv(mk(kit.Status(404, "{}")))
	tok := e2.ConfirmToken(t, root2, "provider", "delete", "i1")

	e3, root3 := newEnv(mk(kit.Status(404, "{}")))
	if code := e3.Run(t, root3(), "provider", "delete", "i1", "--confirm", tok); code != 0 {
		t.Fatalf("exit = %d: %s", code, e3.Err.String())
	}

	e4, root4 := newEnv(mk(kit.OK(idp)))
	if code := e4.Run(t, root4(), "provider", "delete", "i1", "--confirm", tok); code != 6 {
		t.Fatalf("still there: exit = %d, want 6", code)
	}
}

func TestAMScopedLeavesNeedEnvAndDomain(t *testing.T) {
	for _, args := range [][]string{
		{"am-agent", "list"}, {"am-agent", "list", "--am-env", "e1"}, {"trust-domain", "list", "--domain", "d1"},
		{"idp", "list"}, {"cimd", "status"}, {"am-agent", "list", "--am-env", "e/1", "--domain", "d1"},
	} {
		e, root := newEnv(kit.NewServer())
		if code := e.Run(t, root(), args...); code != 2 || len(e.Calls()) != 0 {
			t.Fatalf("%v: exit %d calls %v", args, code, e.Calls())
		}
	}
}

// AIM identity paging is 0-based: CLI page 1 sends page=0.
func TestAMAgentListPageBaseIsZero(t *testing.T) {
	e, root := newEnv(kit.NewServer().On("GET", dom+"/agents", kit.OK(`{"items":[`+agent+`],"page":0,"perPage":10,"total":1}`)))

	if code := e.Run(t, root(), append([]string{"am-agent", "list"}, am...)...); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	if got := e.Calls()[0]; got != "GET "+dom+"/agents?page=0&perPage=10" {
		t.Fatalf("call = %s", got)
	}

	if pg, _ := e.JSON(t)["pagination"].(map[string]any); pg["page"] != float64(1) || pg["totalCount"] != float64(1) {
		t.Fatalf("envelope pagination = %v", pg)
	}
}

func agentCreateServer() *kit.Server {
	created := strings.TrimSuffix(agent, "}") + `,"clientSecret":"` + clientSc + `"}`

	return kit.NewServer().
		On("GET", dom+"/agents", kit.OK(`{"items":[],"page":0,"perPage":100,"total":0}`)).
		On("POST", dom+"/agents", kit.OK(created)).
		On("GET", dom+"/agents/g1", kit.OK(agent))
}

// Mutant guard: the one-time client secret goes to the file, never stdout.
func TestAMAgentCreateWritesTheSecretToAFileOnly(t *testing.T) {
	e, root := newEnv(agentCreateServer())
	out := filepath.Join(t.TempDir(), "agent.secret")

	args := append([]string{"am-agent", "create", "--name", "dr-agent", "--agent-type", "AUTONOMOUS", "--secret-file", out}, am...)
	if code := e.Run(t, root(), args...); code != 0 {
		t.Fatalf("exit = %d: %s", code, e.Err.String())
	}

	kit.MustNotContain(t, e.Out.String()+e.Err.String(), clientSc)

	data, err := os.ReadFile(out) //nolint:gosec // test file
	if err != nil || string(data) != clientSc {
		t.Fatalf("secret file = %q, %v", data, err)
	}

	fi, _ := os.Stat(out)
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", fi.Mode().Perm())
	}

	res := e.JSON(t)
	sf, _ := res["secretFile"].(map[string]any)

	if res["id"] != "g1" || sf["path"] != out || sf["bytes"] != float64(len(clientSc)) {
		t.Fatalf("output = %v", res)
	}
}

func TestAMAgentCreateRefusesAnExistingFileOrASymlink(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "exists")
	_ = os.WriteFile(existing, []byte("keep"), 0o600)

	link := filepath.Join(dir, "link")
	_ = os.Symlink(filepath.Join(dir, "target"), link)

	for path, want := range map[string]int{existing: 6, link: 2} {
		e, root := newEnv(agentCreateServer())

		args := append([]string{"am-agent", "create", "--name", "dr-agent", "--agent-type", "AUTONOMOUS", "--secret-file", path}, am...)
		if code := e.Run(t, root(), args...); code != want {
			t.Fatalf("%s: exit = %d, want %d", filepath.Base(path), code, want)
		}

		kit.MustNotContain(t, e.Out.String()+e.Err.String(), clientSc)

		if e.Count("POST", dom+"/agents") != 0 {
			t.Fatalf("%s: the agent was created although its secret could not be saved", filepath.Base(path))
		}
	}

	if data, _ := os.ReadFile(existing); string(data) != "keep" { //nolint:gosec // test file
		t.Fatal("an existing secret file was overwritten without --force")
	}
}

func TestAMAgentCreateValidation(t *testing.T) {
	base := []string{"am-agent", "create"}

	for _, extra := range [][]string{
		{"--name", "x", "--agent-type", "AUTONOMOUS"},                           // no --secret-file
		{"--name", "x", "--agent-type", "ROBOT", "--secret-file", "/tmp/never"}, // bad type
		{"--agent-type", "AUTONOMOUS", "--secret-file", "/tmp/never"},           // no name
		{"-f", "x.json", "--name", "x", "--secret-file", "/tmp/never"},          // -f with flags
	} {
		e, root := newEnv(kit.NewServer())
		if code := e.Run(t, root(), append(append(append([]string{}, base...), extra...), am...)...); code != 2 || len(e.Calls()) != 0 {
			t.Fatalf("%v: exit %d calls %v", extra, code, e.Calls())
		}
	}
}

func TestAMAgentUpdatePatchesOnlyOnChange(t *testing.T) {
	updated := strings.Replace(agent, `"name":"dr-agent"`, `"name":"dr-agent","description":"d2"`, 1)
	srv := kit.NewServer().On("GET", dom+"/agents/g1", kit.OK(agent), kit.OK(updated)).On("PATCH", dom+"/agents/g1", kit.OK(updated))
	e, root := newEnv(srv)
	change := file(t, `{"description":"d2"}`)

	if code := e.Run(t, root(), append([]string{"am-agent", "update", "g1", "-f", change}, am...)...); code != 0 {
		t.Fatalf("exit = %d: %s", code, e.Err.String())
	}

	if e.Count("PATCH", dom+"/agents/g1") != 1 {
		t.Fatalf("calls = %v", e.Calls())
	}

	e2, root2 := newEnv(kit.NewServer().On("GET", dom+"/agents/g1", kit.OK(updated)))
	if code := e2.Run(t, root2(), append([]string{"am-agent", "update", "g1", "-f", change}, am...)...); code != 0 || e2.Count("PATCH", dom+"/agents/g1") != 0 {
		t.Fatalf("second run: exit %d calls %v", code, e2.Calls())
	}

	e3, root3 := newEnv(kit.NewServer())
	if code := e3.Run(t, root3(), append([]string{"am-agent", "update", "g1", "-f", file(t, `{"clientSecret":"x"}`)}, am...)...); code != 2 {
		t.Fatalf("secret field: exit = %d, want 2", code)
	}
}

// agentWithJWKS is the agent after PUT …/jwks {enabled:true, jwksUri}
// (spikes.md WP1-C3: AM switches the client to private_key_jwt).
const agentWithJWKS = `{"id":"g1","name":"dr-agent","clientId":"cid","settings":{"agent":{"agentType":"AUTONOMOUS"},` +
	`"oauth":{"clientId":"cid","jwksUri":"https://keys.example.com/jwks.json","tokenEndpointAuthMethod":"private_key_jwt"}}}`

func credServer(before, after string) func() *kit.Server {
	return func() *kit.Server {
		return kit.NewServer().
			On("GET", dom+"/agents/g1", kit.OK(before), kit.OK(after)).
			On("PUT", dom+"/agents/g1/jwks", kit.OK(after)).
			On("PUT", dom+"/agents/g1/spiffe", kit.OK(after)).
			On("PUT", dom+"/agents/g1/identity", kit.OK(after))
	}
}

func credArgs(t *testing.T, kind, body string) []string {
	t.Helper()

	return append([]string{"am-agent", "set-credential", "g1", "--kind", kind, "-f", file(t, body)}, am...)
}

func TestAMAgentSetCredentialIsDangerous(t *testing.T) {
	mk := credServer(agent, agentWithJWKS)
	args := credArgs(t, "jwks", `{"enabled":true,"jwksUri":"https://keys.example.com/jwks.json"}`)

	e, root := newEnv(mk())
	if code := e.Run(t, root(), args...); code != 2 || e.Count("PUT", dom+"/agents/g1/jwks") != 0 {
		t.Fatalf("unconfirmed: exit %d calls %v", code, e.Calls())
	}

	e2, root2 := newEnv(mk())
	tok := e2.ConfirmToken(t, root2, args...)

	srv := mk()
	e3, root3 := newEnv(srv)

	if code := e3.Run(t, root3(), append(args, "--confirm", tok)...); code != 0 || e3.Count("PUT", dom+"/agents/g1/jwks") != 1 {
		t.Fatalf("confirmed: exit %d calls %v", code, e3.Calls())
	}

	if out := e3.JSON(t); out["status"] != "credential-set" {
		t.Fatalf("output = %v", out)
	}

	sent, _ := srv.Bodies("PUT", dom+"/agents/g1/jwks")[0].(map[string]any)
	if sent["enabled"] != true || sent["jwksUri"] != "https://keys.example.com/jwks.json" || len(sent) != 2 {
		t.Fatalf("PUT body = %v", sent)
	}

	e4, root4 := newEnv(mk())
	if code := e4.Run(t, root4(), credArgs(t, "password", `{"enabled":true}`)...); code != 2 {
		t.Fatalf("bad kind: exit = %d", code)
	}
}

// A second identical run sends no PUT (status unchanged), for every kind.
func TestAMAgentSetCredentialUnchangedSendsNoPUT(t *testing.T) {
	spiffeAgent := `{"id":"g1","settings":{"spiffe":{"trustDomain":"example.org","subject":"spiffe://example.org/a","subjectMatchMode":"EXACT"}}}`
	idpAgent := `{"id":"g1","identityProviders":[{"identity":"idp1","priority":0}],"settings":{}}`

	cases := []struct{ name, agent, kind, body string }{
		{"jwks enabled", agentWithJWKS, "jwks", `{"enabled":true,"jwksUri":"https://keys.example.com/jwks.json"}`},
		{"jwks disabled", agent, "jwks", `{"enabled":false}`},
		{"spiffe enabled", spiffeAgent, "spiffe", `{"enabled":true,"trustDomain":"example.org","subject":"spiffe://example.org/a"}`},
		{"spiffe disabled", agent, "spiffe", `{"enabled":false}`},
		{"identity linked", idpAgent, "identity", `{"idpId":"idp1"}`},
		{"identity unlinked", agent, "identity", `{}`},
	}

	for _, tc := range cases {
		e, root := newEnv(credServer(tc.agent, tc.agent)())
		if code := e.Run(t, root(), credArgs(t, tc.kind, tc.body)...); code != 0 {
			t.Errorf("%s: exit %d: %s", tc.name, code, e.Err.String())

			continue
		}

		if len(e.Mutating()) != 0 || e.JSON(t)["status"] != "unchanged" {
			t.Errorf("%s: calls %v out %s", tc.name, e.Calls(), e.Out.String())
		}

		// The dry run of a no-op has no items and needs no token.
		e2, root2 := newEnv(credServer(tc.agent, tc.agent)())
		if code := e2.Run(t, root2(), append(credArgs(t, tc.kind, tc.body), "--dry-run")...); code != 0 {
			t.Errorf("%s dry run: exit %d", tc.name, code)
		}

		if items, _ := e2.JSON(t)["items"].([]any); len(items) != 0 {
			t.Errorf("%s dry run: items %v", tc.name, items)
		}
	}

	// A different value is a change: the plan holds the PUT.
	e, root := newEnv(credServer(agentWithJWKS, agentWithJWKS)())
	if code := e.Run(t, root(), append(credArgs(t, "jwks", `{"enabled":true,"jwksUri":"https://other.example.com/k.json"}`), "--dry-run")...); code != 0 {
		t.Fatalf("exit %d", code)
	}

	if items, _ := e.JSON(t)["items"].([]any); len(items) != 2 {
		t.Fatalf("a changed jwksUri plans %d items, want PUT + read-back", len(items))
	}
}

// SR-WP1C-04: "unchanged" needs every field of the kind's DTO to match. A
// field the agent holds and the body omits is a change (the PUT is planned),
// except subjectMatchMode, whose omitted value AIM stores as EXACT (live).
func TestAMAgentSetCredentialUnchangedComparesEveryField(t *testing.T) {
	const both = `{"id":"g1","settings":{"oauth":{"jwksUri":"https://keys.example.com/jwks.json",` +
		`"jwks":{"keys":[{"kty":"RSA","kid":"k1","n":"AQAB","e":"AQAB"}]},"tokenEndpointAuthMethod":"private_key_jwt"}}}`

	prefix := `{"id":"g1","settings":{"spiffe":{"trustDomain":"example.com","subject":"spiffe://example.com/a","subjectMatchMode":`
	prefixMode := prefix + `"PREFIX"}}}`
	exact := prefix + `"EXACT"}}}`
	spiffeBody := `{"enabled":true,"trustDomain":"example.com","subject":"spiffe://example.com/a"}`

	for name, c := range map[string]struct {
		agent, kind, body string
		items             int
	}{
		"agent PREFIX, body omits the mode":         {prefixMode, "spiffe", spiffeBody, 2},
		"agent EXACT, body omits the mode":          {exact, "spiffe", spiffeBody, 0},
		"agent jwks + jwksUri, body jwksUri only":   {both, "jwks", `{"enabled":true,"jwksUri":"https://keys.example.com/jwks.json"}`, 2},
		"agent jwksUri only, body jwksUri only":     {agentWithJWKS, "jwks", `{"enabled":true,"jwksUri":"https://keys.example.com/jwks.json"}`, 0},
		"agent jwksUri, body jwks only (same keys)": {agentWithJWKS, "jwks", `{"enabled":true,"jwks":{"keys":[{"kty":"RSA","kid":"k1","n":"AQAB","e":"AQAB"}]}}`, 2},
	} {
		e, root := newEnv(credServer(c.agent, c.agent)())
		if code := e.Run(t, root(), append(credArgs(t, c.kind, c.body), "--dry-run")...); code != 0 {
			t.Errorf("%s: exit %d: %s", name, code, e.Err.String())

			continue
		}

		if items, _ := e.JSON(t)["items"].([]any); len(items) != c.items {
			t.Errorf("%s: %d plan items, want %d", name, len(items), c.items)
		}
	}
}

// SR-WP1C-03: a JWKS with a private key member is refused before any call,
// and the private value never reaches the output.
func TestAMAgentSetCredentialRefusesPrivateJWKMembers(t *testing.T) {
	const priv = "synthetic-private-d-member-0123456789"

	for _, body := range []string{
		`{"enabled":true,"jwks":{"keys":[{"kty":"RSA","n":"AQAB","e":"AQAB","d":"` + priv + `","p":"x","q":"y"}]}}`,
		`{"enabled":true,"jwks":{"keys":[{"kty":"oct","k":"` + priv + `"}]}}`,
	} {
		e, root := newEnv(credServer(agent, agent)())
		if code := e.Run(t, root(), append(credArgs(t, "jwks", body), "--dry-run")...); code != 2 || len(e.Calls()) != 0 {
			t.Errorf("exit %d calls %v, want 2 and no call", code, e.Calls())
		}

		kit.MustNotContain(t, e.Out.String()+e.Err.String(), priv)
	}
}

// F3: set-credential has an "unchanged" branch (no PUT on a re-run), so a
// retry after exit 9 is safe: the leaf is idempotent.
func TestAMAgentSetCredentialIsIdempotent(t *testing.T) {
	_, root := newEnv(kit.NewServer())

	c, _, err := root().Find([]string{"am-agent", "set-credential"})
	if err != nil || c.Annotations[cmdmeta.KeyIdempotent] != "true" {
		t.Fatalf("set-credential idempotent = %q", c.Annotations[cmdmeta.KeyIdempotent])
	}
}

func TestAMAgentSetCredentialReadBackMismatchExits6(t *testing.T) {
	args := credArgs(t, "jwks", `{"enabled":true,"jwksUri":"https://keys.example.com/jwks.json"}`)

	e, root := newEnv(credServer(agent, agent)())
	tok := e.ConfirmToken(t, root, args...)

	// The server answers 200 but the agent still has no JWKS credential.
	e2, root2 := newEnv(credServer(agent, agent)())
	if code := e2.Run(t, root2(), append(args, "--confirm", tok)...); code != 6 {
		t.Fatalf("exit = %d, want 6", code)
	}

	// A JWKS value that reads back masked is accepted.
	masked := strings.Replace(agentWithJWKS, `"jwksUri":"https://keys.example.com/jwks.json"`, `"jwksUri":"********"`, 1)
	e3, root3 := newEnv(credServer(agent, masked)())
	tok3 := e3.ConfirmToken(t, root3, args...)

	e4, root4 := newEnv(credServer(agent, masked)())
	if code := e4.Run(t, root4(), append(args, "--confirm", tok3)...); code != 0 {
		t.Fatalf("masked read-back: exit = %d: %s", code, e4.Err.String())
	}
}

// O-9: the DTOs read an explicit primitive "enabled" and ignore unknown
// keys, so both are refused before any call.
func TestAMAgentSetCredentialRefusesBodiesTheDTOMisreads(t *testing.T) {
	cases := map[string][]string{
		"jwks without enabled":       {"jwks", `{"jwksUri":"https://keys.example.com/jwks.json"}`},
		"jwks unknown key":           {"jwks", `{"enabled":true,"keys":[]}`},
		"jwks enabled without keys":  {"jwks", `{"enabled":true}`},
		"spiffe without subject":     {"spiffe", `{"enabled":true,"trustDomain":"example.org"}`},
		"spiffe enabled as a string": {"spiffe", `{"enabled":"true","trustDomain":"example.org","subject":"s"}`},
		"identity unknown key":       {"identity", `{"idp":"x"}`},
		"identity id not a string":   {"identity", `{"idpId":3}`},
	}

	for name, c := range cases {
		e, root := newEnv(credServer(agent, agent)())
		if code := e.Run(t, root(), credArgs(t, c[0], c[1])...); code != 2 || len(e.Calls()) != 0 {
			t.Errorf("%s: exit %d calls %v", name, code, e.Calls())
		}
	}
}

func TestTrustDomainCreate(t *testing.T) {
	in := `{"name":"dr-td","jwksUrl":"https://spire.example.com/keys"}`
	td := `{"id":"t1","name":"dr-td","bundleSource":"JWKS_URL","jwksUrl":"https://spire.example.com/keys"}`
	srv := kit.NewServer().
		On("GET", dom+"/trust-domains", kit.OK(`[]`), kit.OK(`[`+td+`]`)).
		On("POST", dom+"/trust-domains", kit.OK(td))
	args := append([]string{"trust-domain", "create", "-f", file(t, in)}, am...)

	// WP9-R1-04: a trust anchor with no delete route is dangerous: unconfirmed
	// it exits 2 and sends nothing, even on an unprotected context.
	e0, root0 := newEnv(kit.NewServer().On("GET", dom+"/trust-domains", kit.OK(`[]`)))
	if code := e0.Run(t, root0(), args...); code != 2 || len(e0.Mutating()) != 0 {
		t.Fatalf("unconfirmed: exit %d calls %v", code, e0.Calls())
	}

	eTok, rootTok := newEnv(kit.NewServer().On("GET", dom+"/trust-domains", kit.OK(`[]`)))
	tok := eTok.ConfirmToken(t, rootTok, args...)

	e, root := newEnv(srv)

	if code := e.Run(t, root(), append(args, "--confirm", tok)...); code != 0 {
		t.Fatalf("exit = %d: %s", code, e.Err.String())
	}

	sent, _ := srv.Bodies("POST", dom+"/trust-domains")[0].(map[string]any)
	if len(sent) != 2 || sent["jwksUrl"] != "https://spire.example.com/keys" {
		t.Fatalf("POST body = %v", sent)
	}

	e2, root2 := newEnv(kit.NewServer().On("GET", dom+"/trust-domains", kit.OK(`[`+td+`]`)))
	if code := e2.Run(t, root2(), append([]string{"trust-domain", "create", "-f", file(t, in)}, am...)...); code != 0 || len(e2.Mutating()) != 0 {
		t.Fatalf("re-run: exit = %d calls %v, want 0 (exists) and no POST", code, e2.Calls())
	}

	for _, bad := range []string{
		`{"name":"dr-td"}`, `{"name":"dr-td","jwksUrl":"http://spire.example.com/keys"}`,
		`{"name":"dr-td","jwksUrl":"https://u:p@spire.example.com/keys"}`, td,
	} {
		e3, root3 := newEnv(kit.NewServer())
		if code := e3.Run(t, root3(), append([]string{"trust-domain", "create", "-f", file(t, bad)}, am...)...); code != 2 || len(e3.Calls()) != 0 {
			t.Errorf("%s: exit %d calls %v", bad, code, e3.Calls())
		}
	}
}

func TestCimdValidate(t *testing.T) {
	srv := kit.NewServer().On("POST", dom+"/cimd/validate",
		kit.OK(`{"clientName":"c","redirectUris":["https://example.com/cb"],"grantTypes":[],"responseTypes":[],"scopes":[],"raw":{}}`))
	e, root := newEnv(srv)

	if code := e.Run(t, root(), append([]string{"cimd", "validate", "--url", "https://client.example.com/m.json"}, am...)...); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	body, _ := srv.Bodies("POST", dom+"/cimd/validate")[0].(map[string]any)
	if body["url"] != "https://client.example.com/m.json" {
		t.Fatalf("body = %v", body)
	}

	e2, root2 := newEnv(kit.NewServer())
	if code := e2.Run(t, root2(), append([]string{"cimd", "validate", "--url", "file:///etc/passwd"}, am...)...); code != 2 || len(e2.Calls()) != 0 {
		t.Fatalf("bad url: exit %d calls %v", code, e2.Calls())
	}
}

func TestReadLeavesRoutes(t *testing.T) {
	srv := kit.NewServer().
		On("GET", idps+"/access-management", kit.OK(`{"connected":true}`)).
		On("GET", dom+"/identity-providers", kit.OK(`[{"id":"p","name":"n","type":"oidc"}]`)).
		On("GET", dom+"/cimd-status", kit.OK(`{"enabled":false}`)).
		On("GET", dom+"/agents/g1", kit.OK(agent))

	for args, want := range map[string]string{
		"provider am-status":                      "GET " + idps + "/access-management",
		"idp list --am-env e1 --domain d1":        "GET " + dom + "/identity-providers",
		"cimd status --am-env e1 --domain d1":     "GET " + dom + "/cimd-status",
		"am-agent get g1 --am-env e1 --domain d1": "GET " + dom + "/agents/g1",
	} {
		e, root := newEnv(srv)
		if code := e.Run(t, root(), strings.Fields(args)...); code != 0 || strings.Join(e.Calls(), ",") != want {
			t.Errorf("%s: exit %d calls %v", args, code, e.Calls())
		}
	}
}
