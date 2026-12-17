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
	"encoding/json"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/aicmd"
	kit "gravitee.io/gctl/internal/aileaf/aileaftest"
	"gravitee.io/gctl/internal/cmdmeta"
)

const disabledAgent = `{"id":"g1","name":"dr-agent","description":"d1","enabled":false,"clientId":"cid",` +
	`"redirectUris":["https://app.example.com/cb"],"settings":{"oauth":{"grantTypes":["client_credentials"]}}}`

func agentServer(cur string) *kit.Server {
	return kit.NewServer().On("GET", dom+"/agents/g1", kit.OK(cur)).On("PATCH", dom+"/agents/g1", kit.OK(cur))
}

// SR-WP1-03 escalation fixtures, at the classifier: a change that re-enables
// the agent, or changes how it authenticates or what it may access, is
// dangerous; cosmetic fields and disabling (a containment) stay write; an
// unchanged sensitive field next to a cosmetic change does not escalate.
// The CLI refuses every non-cosmetic change before the plan on aim 6.0.0
// (TestAMAgentUpdateRefusesFieldsThePatchDrops), so these classify the keys
// should agentPatchKeys grow.
func TestAgentUpdateTierClassifies(t *testing.T) {
	cur := decodeOrNil([]byte(disabledAgent))

	for _, tc := range []struct {
		change, tier string
	}{
		{`{"enabled":true}`, cmdmeta.TierDangerous},
		{`{"redirectUris":["https://app.example.com/cb","https://evil.example.com/cb"]}`, cmdmeta.TierDangerous},
		{`{"settings":{"oauth":{"grantTypes":["client_credentials","authorization_code"]}}}`, cmdmeta.TierDangerous},
		{`{"identityProviders":[{"identity":"x"}]}`, cmdmeta.TierDangerous},
		{`{"name":"renamed","enabled":true}`, cmdmeta.TierDangerous},
		{`{"name":"renamed","description":"d2"}`, cmdmeta.TierWrite},
		{`{"enabled":false}`, cmdmeta.TierWrite},
		{`{"description":"d2","redirectUris":["https://app.example.com/cb"]}`, cmdmeta.TierWrite},
	} {
		tier, notes := agentUpdateTier(cur, decodeOrNil([]byte(tc.change)))
		if tier != tc.tier {
			t.Fatalf("%s: tier %s, want %s", tc.change, tier, tc.tier)
		}

		if (tier == cmdmeta.TierDangerous) != (len(notes) > 0) {
			t.Fatalf("%s: notes %v do not match tier %s", tc.change, notes, tier)
		}

		for _, n := range notes {
			if strings.Contains(n, "evil") || strings.Contains(n, "authorization_code") {
				t.Fatalf("%s: a note carries a value: %s", tc.change, n)
			}
		}
	}
}

// WP1-R2S3: the AIM agent PATCH applies only name and description (aim 6.0.0
// UpdateAgentRequest; it drops the rest with a 200). A change to any other
// field exits 2 after the read and before any PATCH, in a plain run, a dry
// run and a run with a token, and the refusal names every dropped field.
func TestAMAgentUpdateRefusesFieldsThePatchDrops(t *testing.T) {
	enabled := strings.Replace(disabledAgent, `"enabled":false`, `"enabled":true`, 1)

	for _, tc := range []struct{ cur, change, names string }{
		{disabledAgent, `{"enabled":true}`, "enabled"},
		{enabled, `{"enabled":false}`, "enabled"},
		{disabledAgent, `{"redirectUris":["https://app.example.com/cb","https://evil.example.com/cb"]}`, "redirectUris"},
		{disabledAgent, `{"settings":{"oauth":{"grantTypes":["client_credentials","authorization_code"]}}}`, "settings"},
		{disabledAgent, `{"identityProviders":[{"identity":"x"}]}`, "identityProviders"},
		{disabledAgent, `{"name":"renamed","enabled":true,"redirectUris":[]}`, "enabled, redirectUris"},
	} {
		for _, extra := range [][]string{nil, {"--dry-run"}, {"--confirm", "dr-made-up-token"}} {
			e, root := newEnv(agentServer(tc.cur))

			args := append(append([]string{"am-agent", "update", "g1", "-f", file(t, tc.change)}, am...), extra...)
			if code := e.Run(t, root(), args...); code != 2 || e.Count("PATCH", dom+"/agents/g1") != 0 {
				t.Fatalf("%s %v: exit %d calls %v", tc.change, extra, code, e.Calls())
			}

			msg := e.Err.String()
			if !strings.Contains(msg, "drop the change to "+tc.names) || !strings.Contains(msg, "set-credential") {
				t.Fatalf("%s %v: the refusal does not name the fields: %s", tc.change, extra, msg)
			}

			if strings.Contains(msg, "evil") {
				t.Fatalf("%s: the refusal carries a value: %s", tc.change, msg)
			}
		}
	}
}

// WP1-R2S3: cosmetic fields run without a token and the PATCH carries only
// name and description, also when the file is an edited 'get' output whose
// other fields keep the agent's values.
func TestAMAgentUpdateSendsOnlyThePatchFields(t *testing.T) {
	renamed := strings.Replace(strings.Replace(disabledAgent, `"dr-agent"`, `"renamed"`, 1), `"d1"`, `"d2"`, 1)

	for _, tc := range []struct{ change, after, sent string }{
		{`{"name":"renamed","description":"d2"}`, renamed, `{"description":"d2","name":"renamed"}`},
		{`{"description":"d2","redirectUris":["https://app.example.com/cb"]}`,
			strings.Replace(disabledAgent, `"d1"`, `"d2"`, 1), `{"description":"d2"}`},
		{renamed, renamed, `{"description":"d2","name":"renamed"}`},
		// An edited get output: a server-owned field (updatedAt) moves on the
		// write; only the sent fields are read back.
		{strings.Replace(disabledAgent, `"d1"`, `"d2","updatedAt":"t1"`, 1),
			strings.Replace(disabledAgent, `"d1"`, `"d2","updatedAt":"t2"`, 1), `{"description":"d2","name":"dr-agent"}`},
	} {
		cur := disabledAgent
		if strings.Contains(tc.change, "updatedAt") {
			cur = strings.Replace(disabledAgent, `"d1"`, `"d1","updatedAt":"t1"`, 1)
		}

		srv := kit.NewServer().On("GET", dom+"/agents/g1", kit.OK(cur), kit.OK(tc.after)).
			On("PATCH", dom+"/agents/g1", kit.OK(tc.after))
		e, root := newEnv(srv)

		code := e.Run(t, root(), append([]string{"am-agent", "update", "g1", "-f", file(t, tc.change)}, am...)...)
		if code != 0 || e.Count("PATCH", dom+"/agents/g1") != 1 {
			t.Fatalf("%s: exit %d calls %v: %s", tc.change, code, e.Calls(), e.Err.String())
		}

		sent := srv.Bodies("PATCH", dom+"/agents/g1")
		if b, _ := json.Marshal(sent[0]); len(sent) != 1 || string(b) != tc.sent {
			t.Fatalf("%s: PATCH body %s, want %s", tc.change, b, tc.sent)
		}
	}
}

// SR-WP1-06: a secret-keyed field at any depth is refused by update.
func TestAMAgentUpdateRefusesNestedSecretFields(t *testing.T) {
	e, root := newEnv(agentServer(disabledAgent))

	code := e.Run(t, root(), append([]string{"am-agent", "update", "g1", "-f",
		file(t, `{"settings":{"oauth":{"clientSecret":"synthetic-client-secret-0123456789"}}}`)}, am...)...)
	if code != 2 || len(e.Calls()) != 0 {
		t.Fatalf("exit %d calls %v", code, e.Calls())
	}

	if !strings.Contains(e.Err.String(), "settings.oauth.clientSecret") {
		t.Fatalf("the refusal does not name the field: %s", e.Err.String())
	}
}

// SR-WP1-04: replacing the issuer URL is dangerous (a trust anchor); a
// rename stays write. The issuer is validated on update as on create.
func TestProviderUpdateIssuerChangeIsDangerous(t *testing.T) {
	mk := func() *kit.Server {
		return kit.NewServer().On("GET", idps+"/i1", kit.OK(idp)).On("PUT", idps+"/i1", kit.OK(idp))
	}

	change := file(t, `{"issuerUrl":"https://other-idp.example.com"}`)

	e, root := newEnv(mk())
	if code := e.Run(t, root(), "provider", "update", "i1", "-f", change); code != 2 || e.Count("PUT", idps+"/i1") != 0 {
		t.Fatalf("unconfirmed issuer change: exit %d calls %v", code, e.Calls())
	}

	e2, root2 := newEnv(mk())
	tok := e2.ConfirmToken(t, root2, "provider", "update", "i1", "-f", change)

	moved := strings.Replace(idp, "https://idp.example.com", "https://other-idp.example.com", 1)
	srv := kit.NewServer().On("GET", idps+"/i1", kit.OK(idp), kit.OK(moved)).On("PUT", idps+"/i1", kit.OK(moved))
	e3, root3 := newEnv(srv)

	if code := e3.Run(t, root3(), "provider", "update", "i1", "-f", change, "--confirm", tok); code != 0 || e3.Count("PUT", idps+"/i1") != 1 {
		t.Fatalf("confirmed: exit %d calls %v: %s", code, e3.Calls(), e3.Err.String())
	}

	for _, bad := range []string{`{"issuerUrl":"not-a-url"}`, `{"issuerUrl":"http://idp.example.com"}`, `{"issuerUrl":"https://"}`, `{"issuerUrl":7}`} {
		e4, root4 := newEnv(mk())
		if code := e4.Run(t, root4(), "provider", "update", "i1", "-f", file(t, bad)); code != 2 || len(e4.Calls()) != 0 {
			t.Fatalf("%s: exit %d calls %v", bad, code, e4.Calls())
		}
	}
}

// SR-WP1-01 (identity): an issuer URL that reads back masked is not written
// back by a rename.
func TestProviderUpdateRefusesAMaskedReadBack(t *testing.T) {
	withUserinfo := strings.Replace(idp, "https://idp.example.com", "https://svc:synthetic-pw-0123456789@idp.example.com", 1)
	e, root := newEnv(kit.NewServer().On("GET", idps+"/i1", kit.OK(withUserinfo)).On("PUT", idps+"/i1", kit.OK(withUserinfo)))

	if code := e.Run(t, root(), "provider", "update", "i1", "-f", file(t, `{"name":"renamed"}`)); code != 2 || e.Count("PUT", idps+"/i1") != 0 {
		t.Fatalf("exit %d calls %v", code, e.Calls())
	}

	if !strings.Contains(e.Err.String(), "issuerUrl") {
		t.Fatalf("the refusal does not name the field: %s", e.Err.String())
	}
}

// SR-WP1-04: create accepts https, and http only for a loopback host.
func TestProviderCreateIssuerRule(t *testing.T) {
	for issuer, want := range map[string]int{
		"https://idp.example.com": 0, "http://localhost:8092/idp": 0, "http://127.0.0.1/idp": 0, "http://[::1]/idp": 0,
		"http://idp.example.com": 2, "https://": 2, "ftp://idp.example.com": 2, "idp.example.com": 2,
	} {
		created := strings.Replace(idp, "https://idp.example.com", issuer, 1)
		srv := kit.NewServer().On("GET", idps, kit.OK(`{"data":[],"pagination":{"totalCount":0}}`)).
			On("POST", idps, kit.OK(created)).On("GET", idps+"/i1", kit.OK(created))
		e, root := newEnv(srv)

		if code := e.Run(t, root(), "provider", "create", "--name", "dr-idp", "--issuer-url", issuer); code != want {
			t.Fatalf("%s: exit %d, want %d: %s", issuer, code, want, e.Err.String())
		}
	}
}

// SR-WP1-03/04/05: the leaves that grant trust or access are marked
// securityRelevant, and the two updates that escalate reach dangerous.
func TestSecurityRelevantAndMaxTiers(t *testing.T) {
	_, root := newEnv(kit.NewServer())

	for _, path := range []string{"provider create", "provider update", "am-agent create", "am-agent update", "trust-domain create"} {
		c, _, err := root().Find(strings.Fields(path))
		if err != nil || c.Annotations[cmdmeta.KeySecurityRelevant] != "true" {
			t.Errorf("%s is not securityRelevant", path)
		}
	}

	for path, maxTier := range map[string]string{"provider update": cmdmeta.TierDangerous, "am-agent update": cmdmeta.TierDangerous} {
		c, _, _ := root().Find(strings.Fields(path))
		if cmdmeta.Tier(c) != cmdmeta.TierWrite || cmdmeta.MaxTierOf(c) != maxTier {
			t.Errorf("%s tier = %s/%s, want write/%s", path, cmdmeta.Tier(c), cmdmeta.MaxTierOf(c), maxTier)
		}
	}
}

// SR-WP1-06: secret-keyed values of a set-credential or am-agent create
// body, at any depth, are registered with the scrubber.
func TestSecretKeyedValuesAreRegistered(t *testing.T) {
	const (
		inCred   = "synthetic-nested-secret-0123456789abc"
		inCreate = "synthetic-nested-secret-0123456789xyz"
	)

	aicmd.ResetSecrets()
	t.Cleanup(aicmd.ResetSecrets)

	e, root := newEnv(kit.NewServer().On("GET", dom+"/agents/g1", kit.OK(agent)))
	_ = e.Run(t, root(), append([]string{"am-agent", "set-credential", "g1", "--kind", "identity", "-f",
		file(t, `{"providerId":"p1","auth":{"clientSecret":"`+inCred+`"}}`), "--dry-run"}, am...)...)

	e2, root2 := newEnv(agentCreateServer())
	_ = e2.Run(t, root2(), append([]string{"am-agent", "create", "-f",
		file(t, `{"name":"dr-agent","agentType":"AUTONOMOUS","settings":{"x":{"apiKey":"`+inCreate+`"}}}`), "--dry-run"}, am...)...)

	for _, s := range []string{inCred, inCreate} {
		if strings.Contains(aicmd.ScrubString("echo "+s), s) {
			t.Fatal("a nested secret-keyed value is not registered with the scrubber")
		}
	}
}

// An edited am-agent get output, applied, then re-run: the server moved
// updatedAt on the PATCH, so the file's updatedAt is stale. The re-run is
// unchanged (no PATCH, exit 0), not a refused change to updatedAt (review
// r2s4 finding). A file whose id names another agent exits 2 before any call.
func TestAMAgentUpdateRerunOfAnEditedGetOutputIsUnchanged(t *testing.T) {
	stamped := func(desc, updated string) string {
		return strings.Replace(disabledAgent, `"d1"`, `"`+desc+`","createdAt":"t0","updatedAt":"`+updated+`"`, 1)
	}

	edited := stamped("d2", "t1")

	// First run: the file holds the current updatedAt; one PATCH of the patch fields.
	srv := kit.NewServer().On("GET", dom+"/agents/g1", kit.OK(stamped("d1", "t1")), kit.OK(stamped("d2", "t2"))).
		On("PATCH", dom+"/agents/g1", kit.OK(stamped("d2", "t2")))
	e, root := newEnv(srv)

	if code := e.Run(t, root(), append([]string{"am-agent", "update", "g1", "-f", file(t, edited)}, am...)...); code != 0 ||
		e.Count("PATCH", dom+"/agents/g1") != 1 {
		t.Fatalf("first run: exit %d calls %v: %s", code, e.Calls(), e.Err.String())
	}

	if b, _ := json.Marshal(srv.Bodies("PATCH", dom+"/agents/g1")[0]); string(b) != `{"description":"d2","name":"dr-agent"}` {
		t.Fatalf("PATCH body %s", b)
	}

	// Re-run of the same file: updatedAt moved to t2 on the server.
	for _, extra := range [][]string{nil, {"--dry-run"}} {
		e2, root2 := newEnv(kit.NewServer().On("GET", dom+"/agents/g1", kit.OK(stamped("d2", "t2"))))

		args := append(append([]string{"am-agent", "update", "g1", "-f", file(t, edited)}, am...), extra...)
		if code := e2.Run(t, root2(), args...); code != 0 || len(e2.Mutating()) != 0 {
			t.Fatalf("re-run %v: exit %d calls %v: %s", extra, code, e2.Calls(), e2.Err.String())
		}

		if extra == nil {
			if out := e2.JSON(t); out["status"] != "unchanged" {
				t.Fatalf("re-run output %v", out)
			}
		}
	}

	// The file's id names another agent: exit 2, no call at all.
	other := strings.Replace(edited, `"id":"g1"`, `"id":"g2"`, 1)
	e3, root3 := newEnv(agentServer(stamped("d1", "t1")))

	if code := e3.Run(t, root3(), append([]string{"am-agent", "update", "g1", "-f", file(t, other)}, am...)...); code != 2 ||
		len(e3.Calls()) != 0 || !strings.Contains(e3.Err.String(), "not the agent of the command") {
		t.Fatalf("other id: exit %d calls %v: %s", code, e3.Calls(), e3.Err.String())
	}
}
