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

package credential

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	kit "gravitee.io/gctl/internal/aileaf/aileaftest"
	"gravitee.io/gctl/internal/cmdmeta"
)

const (
	creds  = kit.Gamma + "/credentials"
	secret = "synthetic-credential-value-0123456789"
	ref    = "/gravitee/credential.c1.value"
	cred   = `{"id":"c1","name":"dr-1","strategy":"API_KEY","configuration":{"headerName":"X-Api-Key"},` +
		`"secretReferences":{"value":{"reference":"` + ref + `","managed":true}},"updatedAt":"t1"}`
	list = `{"data":[` + cred + `],"pagination":{"page":1,"perPage":10,"totalCount":1}}`
)

func newEnv(srv *kit.Server) (*kit.Env, func() *cobra.Command) {
	e := kit.New(srv)

	return e, func() *cobra.Command { return NewCredentialCmd(e.F) }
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
		"list": cmdmeta.TierRead, "get": cmdmeta.TierRead, "consumers": cmdmeta.TierRead,
		"create": cmdmeta.TierWrite, "update": cmdmeta.TierWrite,
		"rotate": cmdmeta.TierDangerous, "delete": cmdmeta.TierDangerous,
	}

	// update reaches dangerous when it moves an endpoint.
	maxTier := map[string]string{"update": cmdmeta.TierDangerous}

	for name, tier := range want {
		c, _, err := root().Find([]string{name})

		wantMax := tier
		if m, ok := maxTier[name]; ok {
			wantMax = m
		}

		if err != nil || cmdmeta.Tier(c) != tier || cmdmeta.MaxTierOf(c) != wantMax {
			t.Errorf("%s tier = %s/%s, want %s", name, cmdmeta.Tier(c), cmdmeta.MaxTierOf(c), tier)
		}
	}
}

// Mutant guard: secretReferences is masked whole in list and get.
func TestListAndGetMaskSecretReferences(t *testing.T) {
	e, root := newEnv(kit.NewServer().On("GET", creds, kit.OK(list)).On("GET", creds+"/c1", kit.OK(cred)))

	for _, args := range [][]string{{"list"}, {"get", "c1"}} {
		e.Out.Reset()

		if code := e.Run(t, root(), args...); code != 0 {
			t.Fatalf("%v exit = %d", args, code)
		}

		kit.MustNotContain(t, e.Out.String(), ref)

		if !strings.Contains(e.Out.String(), `"headerName": "X-Api-Key"`) || !strings.Contains(e.Out.String(), `"managed": true`) {
			t.Fatalf("non-secret fields must stay: %s", e.Out.String())
		}
	}

	if got := e.Calls()[0]; got != "GET "+creds+"?page=1&perPage=10" {
		t.Fatalf("list call = %s (page base 1)", got)
	}
}

func TestListPageZeroIsUsage(t *testing.T) {
	e, root := newEnv(kit.NewServer())

	if code := e.Run(t, root(), "list", "--page", "0"); code != 2 || len(e.Calls()) != 0 {
		t.Fatalf("exit %d calls %v", code, e.Calls())
	}
}

func TestConsumers(t *testing.T) {
	e, root := newEnv(kit.NewServer().On("GET", creds+"/c1/consumers", kit.OK(`{"data":[{"id":"api1","name":"x"}]}`)))

	if code := e.Run(t, root(), "consumers", "c1"); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	if d, _ := e.JSON(t)["data"].([]any); len(d) != 1 {
		t.Fatalf("out = %s", e.Out.String())
	}
}

func createServer(existing string) *kit.Server {
	return kit.NewServer().
		On("GET", creds, kit.OK(existing), kit.OK(list)).
		On("POST", creds, kit.OK(cred)).
		On("GET", creds+"/c1", kit.OK(cred))
}

func TestCreateReadsTheSecretFromStdinAndNeverPrintsIt(t *testing.T) {
	srv := createServer(`{"data":[],"pagination":{"totalCount":0}}`)
	e, root := newEnv(srv)
	e.In.WriteString(secret + "\n")

	code := e.Run(t, root(), "create", "--name", "dr-1", "--strategy", "API_KEY", "--header-name", "X-Api-Key", "--secret-stdin")
	if code != 0 {
		t.Fatalf("exit = %d: %s", code, e.Err.String())
	}

	body, _ := srv.Bodies("POST", creds)[0].(map[string]any)
	values, _ := body["values"].(map[string]any)

	if values["value"] != secret || body["strategy"] != "API_KEY" {
		t.Fatalf("POST body shape = %v", keysOf(body))
	}

	kit.MustNotContain(t, e.Out.String()+e.Err.String(), secret)

	if out := e.JSON(t); out["id"] != "c1" || out["status"] != "created" {
		t.Fatalf("output = %v", out)
	}
}

func TestCreatePlanDigestDoesNotDependOnTheSecret(t *testing.T) {
	plans := []string{}

	for _, s := range []string{secret, secret + "-other"} {
		e, root := newEnv(createServer(`{"data":[]}`))
		e.In.WriteString(s)

		if code := e.Run(t, root(), "create", "--name", "dr-1", "--strategy", "API_KEY", "--secret-stdin", "--dry-run"); code != 0 {
			t.Fatalf("exit = %d", code)
		}

		kit.MustNotContain(t, e.Out.String(), s)

		items, _ := e.JSON(t)["items"].([]any)
		first, _ := items[0].(map[string]any)
		digest, _ := first["bodyDigest"].(string)
		plans = append(plans, digest)
	}

	if plans[0] != plans[1] {
		t.Fatal("the body digest changes with the secret: it would let a digest leak a guess")
	}
}

func TestCreateRefusals(t *testing.T) {
	cases := [][]string{
		{"create", "--name", "x", "--strategy", "API_KEY"},                                // no secret
		{"create", "--name", "x", "--strategy", "BOGUS", "--secret-stdin"},                // bad strategy
		{"create", "--strategy", "API_KEY", "--secret-stdin"},                             // no name
		{"create", "-f", "x.json", "--name", "x"},                                         // -f with flags
		{"create", "--name", "x", "--strategy", "API_KEY", "--secret-stdin", "--yes", ""}, // extra arg
	}

	for _, args := range cases {
		e, root := newEnv(kit.NewServer())
		e.In.WriteString(secret)

		if code := e.Run(t, root(), args...); code != 2 || len(e.Calls()) != 0 {
			t.Fatalf("%v: exit %d calls %v", args, code, e.Calls())
		}
	}

	e, root := newEnv(kit.NewServer())
	if code := e.Run(t, root(), "create", "--name", "x", "--strategy", "API_KEY", "--secret-stdin"); code != 2 {
		t.Fatalf("empty stdin: exit = %d", code)
	}
}

func TestCreateDuplicateNameExits6WithoutPOST(t *testing.T) {
	e, root := newEnv(createServer(list))
	e.In.WriteString(secret)

	if code := e.Run(t, root(), "create", "--name", "dr-1", "--strategy", "API_KEY", "--secret-stdin"); code != 6 {
		t.Fatalf("exit = %d, want 6", code)
	}

	if e.Count("POST", creds) != 0 {
		t.Fatalf("calls = %v", e.Calls())
	}
}

func TestUpdateMergesAndSkipsAnUnchangedPUT(t *testing.T) {
	changed := strings.Replace(cred, "X-Api-Key", "X-Other", 1)
	srv := kit.NewServer().On("GET", creds+"/c1", kit.OK(cred), kit.OK(changed)).On("PUT", creds+"/c1", kit.OK(changed))
	e, root := newEnv(srv)

	if code := e.Run(t, root(), "update", "c1", "-f", file(t, `{"configuration":{"headerName":"X-Other"}}`)); code != 0 {
		t.Fatalf("exit = %d: %s", code, e.Err.String())
	}

	body, _ := srv.Bodies("PUT", creds+"/c1")[0].(map[string]any)
	if body["name"] != "dr-1" || body["strategy"] != nil || body["secretReferences"] != nil {
		t.Fatalf("PUT body keys = %v", keysOf(body))
	}

	// Second identical run: the read already matches, so no PUT (idempotent).
	srv2 := kit.NewServer().On("GET", creds+"/c1", kit.OK(changed))
	e2, root2 := newEnv(srv2)

	if code := e2.Run(t, root2(), "update", "c1", "-f", file(t, `{"configuration":{"headerName":"X-Other"}}`)); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	if e2.Count("PUT", creds+"/c1") != 0 || e2.JSON(t)["status"] != "unchanged" {
		t.Fatalf("second run calls = %v", e2.Calls())
	}
}

// Moving the endpoint a stored secret may be sent to (an OAuth token URL,
// any URL value) is dangerous: refused without a token, sent with the token
// of its dry run. A header name change stays a write.
func TestUpdateMovingAnEndpointIsDangerous(t *testing.T) {
	oauth := `{"id":"c1","name":"dr-1","strategy":"OAUTH2","configuration":{"tokenUrl":"https://idp.example.com/token","scope":"a"}}`
	moved := `{"configuration":{"tokenUrl":"https://attacker.example.com/token","scope":"a"}}`
	after := strings.Replace(oauth, "idp.example.com", "attacker.example.com", 1)

	e, root := newEnv(kit.NewServer().On("GET", creds+"/c1", kit.OK(oauth)).On("PUT", creds+"/c1", kit.OK(after)))
	if code := e.Run(t, root(), "update", "c1", "-f", file(t, moved)); code != 2 || e.Count("PUT", creds+"/c1") != 0 {
		t.Fatalf("unconfirmed: exit %d calls %v", code, e.Calls())
	}

	eTok, rootTok := newEnv(kit.NewServer().On("GET", creds+"/c1", kit.OK(oauth)))
	tok := eTok.ConfirmToken(t, rootTok, "update", "c1", "-f", file(t, moved))

	e2, root2 := newEnv(kit.NewServer().On("GET", creds+"/c1", kit.OK(oauth), kit.OK(after)).On("PUT", creds+"/c1", kit.OK(after)))
	if code := e2.Run(t, root2(), "update", "c1", "-f", file(t, moved), "--confirm", tok); code != 0 || e2.Count("PUT", creds+"/c1") != 1 {
		t.Fatalf("confirmed: exit %d calls %v: %s", code, e2.Calls(), e2.Err.String())
	}

	if got := movedEndpoints(map[string]any{"headerName": "X-Api-Key"}, map[string]any{"headerName": "X-Other"}); len(got) != 0 {
		t.Fatalf("a header name change counts as a moved endpoint: %v", got)
	}

	if got := movedEndpoints(map[string]any{"a": map[string]any{"server": "https://a.example.com"}},
		map[string]any{"a": map[string]any{"server": "https://b.example.com"}}); len(got) != 1 || got[0] != "a.server" {
		t.Fatalf("a nested URL value: %v", got)
	}
}

func TestUpdateRefusesSecretsAndStrategy(t *testing.T) {
	for _, body := range []string{`{"strategy":"BASIC"}`, `{"values":{"value":"x"}}`} {
		e, root := newEnv(kit.NewServer())

		if code := e.Run(t, root(), "update", "c1", "-f", file(t, body)); code != 2 || len(e.Calls()) != 0 {
			t.Fatalf("%s: exit %d calls %v", body, code, e.Calls())
		}
	}
}

func TestUpdateReadBackMismatchExits6(t *testing.T) {
	srv := kit.NewServer().On("GET", creds+"/c1", kit.OK(cred)).On("PUT", creds+"/c1", kit.OK(cred))
	e, root := newEnv(srv)

	if code := e.Run(t, root(), "update", "c1", "-f", file(t, `{"name":"renamed"}`)); code != 6 {
		t.Fatalf("exit = %d, want 6", code)
	}
}

func rotateServer(after string) *kit.Server {
	return kit.NewServer().
		On("GET", creds+"/c1", kit.OK(cred), kit.OK(after)).
		On("GET", creds+"/c1/consumers", kit.OK(`{"data":[{"id":"api1"}]}`)).
		On("POST", creds+"/c1/_rotate", kit.OK(after))
}

// Mutant guard: rotate is dangerous, so it needs a token.
func TestRotateNeedsConfirmationAndReadsBack(t *testing.T) {
	rotated := strings.Replace(cred, `"updatedAt":"t1"`, `"updatedAt":"t2","rotatedAt":"t2"`, 1)

	e, root := newEnv(rotateServer(rotated))
	e.In.WriteString(secret)

	if code := e.Run(t, root(), "rotate", "c1", "--secret-stdin"); code != 2 || e.Count("POST", creds+"/c1/_rotate") != 0 {
		t.Fatalf("unconfirmed: exit %d calls %v", code, e.Calls())
	}

	kit.MustNotContain(t, e.Out.String()+e.Err.String(), secret)

	if !strings.Contains(e.Err.String(), "consumers using this credential switch at once: 1") {
		t.Fatalf("plan note missing: %s", e.Err.String())
	}

	e2, root2 := newEnv(rotateServer(rotated))
	e2.In.WriteString(secret)
	tok := e2.ConfirmToken(t, root2, "rotate", "c1", "--secret-stdin")

	srv := rotateServer(rotated)
	e3, root3 := newEnv(srv)
	e3.In.WriteString(secret)

	if code := e3.Run(t, root3(), "rotate", "c1", "--secret-stdin", "--confirm", tok); code != 0 {
		t.Fatalf("exit = %d: %s", code, e3.Err.String())
	}

	body, _ := json.Marshal(srv.Bodies("POST", creds+"/c1/_rotate")[0])
	if !strings.Contains(string(body), `"values":{"value":"`+secret+`"}`) {
		t.Fatal("the rotate body does not carry values.value")
	}

	kit.MustNotContain(t, e3.Out.String()+e3.Err.String(), secret)

	e4, root4 := newEnv(rotateServer(cred))
	e4.In.WriteString(secret)

	if code := e4.Run(t, root4(), "rotate", "c1", "--secret-stdin", "--confirm", tok); code != 6 {
		t.Fatalf("unchanged after rotate: exit = %d, want 6", code)
	}
}

func deleteServer(afterStatus int) *kit.Server {
	srv := kit.NewServer().
		On("GET", creds+"/c1/consumers", kit.OK(`{"data":[]}`)).
		On("DELETE", creds+"/c1", kit.OK(""))
	if afterStatus == 404 {
		return srv.On("GET", creds+"/c1", kit.OK(cred), kit.Status(404, `{"message":"not found"}`))
	}

	return srv.On("GET", creds+"/c1", kit.OK(cred))
}

func TestDeleteConfirmAndReadBack(t *testing.T) {
	e, root := newEnv(deleteServer(404))
	if code := e.Run(t, root(), "delete", "c1"); code != 2 || e.Count("DELETE", creds+"/c1") != 0 {
		t.Fatalf("unconfirmed: exit %d calls %v", code, e.Calls())
	}

	e2, root2 := newEnv(deleteServer(404))
	tok := e2.ConfirmToken(t, root2, "delete", "c1")

	e3, root3 := newEnv(deleteServer(404))
	if code := e3.Run(t, root3(), "delete", "c1", "--confirm", tok); code != 0 {
		t.Fatalf("exit = %d: %s", code, e3.Err.String())
	}

	e4, root4 := newEnv(deleteServer(200))
	if code := e4.Run(t, root4(), "delete", "c1", "--confirm", tok); code != 6 {
		t.Fatalf("still there: exit = %d, want 6", code)
	}
}

func TestErrorsMapToExitCodes(t *testing.T) {
	for status, want := range map[int]int{401: 3, 403: 4, 404: 5, 500: 9} {
		e, root := newEnv(kit.NewServer().On("GET", creds+"/c1", kit.Status(status, `{"message":"x"}`)))

		if code := e.Run(t, root(), "get", "c1"); code != want {
			t.Errorf("status %d: exit = %d, want %d", status, code, want)
		}
	}
}

func TestSecretIsRegisteredForScrubbing(t *testing.T) {
	e, root := newEnv(createServer(`{"data":[]}`))
	e.In.WriteString(secret)

	_ = e.Run(t, root(), "create", "--name", "x", "--strategy", "API_KEY", "--secret-stdin", "--dry-run")

	if got := aicmd.ScrubString("echo " + secret); strings.Contains(got, secret) {
		t.Fatal("the secret read from stdin is not registered with the scrubber")
	}
}

func keysOf(m map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}

	return out
}

// The GET is redacted, so a field the file does not set can read back
// masked (here a token URL with userinfo). Merging it into the PUT would
// overwrite the stored value with the mask: exit 2, nothing sent.
func TestUpdateRefusesToWriteBackAMaskedField(t *testing.T) {
	withUserinfo := `{"id":"c1","name":"dr-1","strategy":"OAUTH2","configuration":{"tokenUrl":"https://svc:` +
		`synthetic-pw-0123456789@idp.example.com/token"},"updatedAt":"t1"}`

	srv := kit.NewServer().On("GET", creds+"/c1", kit.OK(withUserinfo)).On("PUT", creds+"/c1", kit.OK(withUserinfo))
	e, root := newEnv(srv)

	if code := e.Run(t, root(), "update", "c1", "-f", file(t, `{"name":"renamed"}`)); code != 2 || e.Count("PUT", creds+"/c1") != 0 {
		t.Fatalf("rename over a masked configuration: exit %d calls %v", code, e.Calls())
	}

	if !strings.Contains(e.Err.String(), "configuration.tokenUrl") {
		t.Fatalf("the refusal does not name the field: %s", e.Err.String())
	}

	// The file's own masked value (a get → edit → update round trip) is refused too.
	e2, root2 := newEnv(kit.NewServer().On("GET", creds+"/c1", kit.OK(cred)))
	if code := e2.Run(t, root2(), "update", "c1", "-f",
		file(t, `{"configuration":{"headerName":"Bearer ********"}}`)); code != 2 || e2.Count("PUT", creds+"/c1") != 0 {
		t.Fatalf("masked file value: exit %d calls %v", code, e2.Calls())
	}

	// Supplying the configuration in full makes the update possible.
	full := `{"name":"renamed","configuration":{"tokenUrl":"https://idp.example.com/token"}}`
	renamed := `{"id":"c1","name":"renamed","strategy":"OAUTH2","configuration":{"tokenUrl":"https://idp.example.com/token"}}`
	srv3 := kit.NewServer().On("GET", creds+"/c1", kit.OK(withUserinfo), kit.OK(renamed)).On("PUT", creds+"/c1", kit.OK(renamed))
	e3, root3 := newEnv(srv3)

	if code := e3.Run(t, root3(), "update", "c1", "-f", file(t, full)); code != 0 || e3.Count("PUT", creds+"/c1") != 1 {
		t.Fatalf("full configuration: exit %d calls %v: %s", code, e3.Calls(), e3.Err.String())
	}
}

// Every string below values (any depth) and every secret-keyed string
// elsewhere in a -f body is registered with the scrubber.
func TestCreateRegistersNestedSecrets(t *testing.T) {
	const (
		nested = "synthetic-nested-value-0123456789abc"
		keyed  = "synthetic-client-secret-0123456789xyz"
	)

	aicmd.ResetSecrets()
	t.Cleanup(aicmd.ResetSecrets)

	e, root := newEnv(createServer(`{"data":[]}`))
	body := `{"name":"x","strategy":"OAUTH2","configuration":{"auth":{"clientSecret":"` + keyed + `"}},` +
		`"values":{"pair":{"inner":"` + nested + `"}}}`

	_ = e.Run(t, root(), "create", "-f", file(t, body), "--dry-run")

	for _, s := range []string{nested, keyed} {
		if got := aicmd.ScrubString("echo " + s); strings.Contains(got, s) {
			t.Fatalf("a nested secret is not registered with the scrubber")
		}
	}
}

// V1-02 /: the rotate token binds the target, the before-state, the value
// names and the consumers, never the secret value (a printed token must
// not be derived from a secret). The help says so, and the behaviour is
// pinned: a token from a dry run with one secret confirms another.
func TestRotateTokenDoesNotBindTheSecretValue(t *testing.T) {
	_, root := newEnv(kit.NewServer())

	c, _, _ := root().Find([]string{"rotate"})
	if !strings.Contains(c.Long, "never a secret value") {
		t.Fatal("rotate help does not say the token does not bind the secret value")
	}

	rotated := strings.Replace(cred, `"updatedAt":"t1"`, `"updatedAt":"t2","rotatedAt":"t2"`, 1)

	e, root1 := newEnv(rotateServer(rotated))
	e.In.WriteString(secret)
	tok := e.ConfirmToken(t, root1, "rotate", "c1", "--secret-stdin")

	e2, root2 := newEnv(rotateServer(rotated))
	e2.In.WriteString(secret + "-other")

	if code := e2.Run(t, root2(), "rotate", "c1", "--secret-stdin", "--confirm", tok); code != 0 {
		t.Fatalf("exit = %d", code)
	}

	// A -f with a key that is not the strategy's secret field is refused
	// before the token is even checked: an API_KEY credential takes value.
	e3, root3 := newEnv(rotateServer(rotated))
	if code := e3.Run(t, root3(), "rotate", "c1", "-f", file(t, `{"values":{"other":"`+secret+`"}}`), "--confirm", tok); code != 2 ||
		e3.Count("POST", creds+"/c1/_rotate") != 0 {
		t.Fatalf("another value key: exit %d calls %v", code, e3.Calls())
	}
}

// --secret-stdin stores the secret under the strategy's one secret field
// (the server wants exactly those keys); BASIC and OAUTH2 need two and
// refuse stdin; -f values with other keys exit 2 before any call.
func TestSecretFieldFollowsTheStrategy(t *testing.T) {
	for strategy, field := range map[string]string{"API_KEY": "value", "BEARER": "token", "SERVICE_ACCOUNT": "serviceAccountKey"} {
		stored := strings.Replace(cred, `"strategy":"API_KEY"`, `"strategy":"`+strategy+`"`, 1)
		srv := kit.NewServer().
			On("GET", creds, kit.OK(`{"data":[]}`), kit.OK(list)).
			On("POST", creds, kit.OK(stored)).
			On("GET", creds+"/c1", kit.OK(stored))

		e, root := newEnv(srv)
		e.In.WriteString(secret + "\n")

		if code := e.Run(t, root(), "create", "--name", "dr-1", "--strategy", strategy, "--secret-stdin"); code != 0 {
			t.Fatalf("%s: exit %d: %s", strategy, code, e.Err.String())
		}

		body, _ := srv.Bodies("POST", creds)[0].(map[string]any)
		if values, _ := body["values"].(map[string]any); len(values) != 1 || values[field] != secret {
			t.Fatalf("%s: values keys %v, want [%s]", strategy, keysOf(values), field)
		}
	}

	for _, args := range [][]string{
		{"create", "--name", "x", "--strategy", "BASIC", "--secret-stdin"},
		{"create", "--name", "x", "--strategy", "OAUTH2", "--secret-stdin"},
		{"create", "-f", file(t, `{"name":"x","strategy":"BEARER","values":{"value":"`+secret+`"}}`)},
		{"create", "-f", file(t, `{"name":"x","strategy":"BASIC","values":{"username":"u"}}`)},
	} {
		e, root := newEnv(kit.NewServer())
		e.In.WriteString(secret + "\n")

		if code := e.Run(t, root(), args...); code != 2 || len(e.Calls()) != 0 {
			t.Fatalf("%v: exit %d, calls %v", args, code, e.Calls())
		}

		kit.MustNotContain(t, e.Out.String()+e.Err.String(), secret)
	}

	// A BASIC body with both fields goes through to the server.
	basic := strings.Replace(cred, `"strategy":"API_KEY"`, `"strategy":"BASIC"`, 1)
	srv := kit.NewServer().On("GET", creds, kit.OK(`{"data":[]}`)).On("POST", creds, kit.OK(basic)).On("GET", creds+"/c1", kit.OK(basic))

	e, root := newEnv(srv)
	if code := e.Run(t, root(), "create", "-f", file(t, `{"name":"dr-1","strategy":"BASIC","values":{"username":"u","password":"`+secret+`"}}`)); code != 0 {
		t.Fatalf("BASIC -f: exit %d: %s", code, e.Err.String())
	}
}

// rotate reads the stored strategy: a BEARER credential rotates its token.
func TestRotateUsesTheStoredStrategy(t *testing.T) {
	bearer := strings.Replace(cred, `"strategy":"API_KEY"`, `"strategy":"BEARER"`, 1)
	rotated := strings.Replace(bearer, `"updatedAt":"t1"`, `"updatedAt":"t2","rotatedAt":"t2"`, 1)
	server := func() *kit.Server {
		return kit.NewServer().
			On("GET", creds+"/c1", kit.OK(bearer), kit.OK(rotated)).
			On("GET", creds+"/c1/consumers", kit.OK(`{"data":[]}`)).
			On("POST", creds+"/c1/_rotate", kit.OK(rotated))
	}

	e, root := newEnv(server())
	e.In.WriteString(secret)
	tok := e.ConfirmToken(t, root, "rotate", "c1", "--secret-stdin")

	srv := server()
	e2, root2 := newEnv(srv)
	e2.In.WriteString(secret)

	if code := e2.Run(t, root2(), "rotate", "c1", "--secret-stdin", "--confirm", tok); code != 0 {
		t.Fatalf("exit %d: %s", code, e2.Err.String())
	}

	body, _ := srv.Bodies("POST", creds+"/c1/_rotate")[0].(map[string]any)
	if values, _ := body["values"].(map[string]any); values["token"] != secret || len(values) != 1 {
		t.Fatalf("rotate values keys %v, want [token]", keysOf(values))
	}

	// -f values with the wrong key: exit 2, nothing rotated.
	e3, root3 := newEnv(server())
	if code := e3.Run(t, root3(), "rotate", "c1", "-f", file(t, `{"values":{"value":"x"}}`), "--confirm", tok); code != 2 ||
		e3.Count("POST", creds+"/c1/_rotate") != 0 {
		t.Fatalf("wrong key: exit %d calls %v", code, e3.Calls())
	}
}
