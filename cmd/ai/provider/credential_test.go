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

package provider_test

import (
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit/kittest"
)

// plain is a stored provider without a credential or stored headers.
func plain(extra string) string {
	return `{"id":"` + pid + `","name":"p","slug":"p","visibility":"RESTRICTED",` +
		`"connection":{"type":"openai-compatible","targetUri":"https://llm.example.com/v1"},"models":[{"name":"m1","taskType":"CHAT"}]` + extra + `}`
}

func plan(t *testing.T, fk *kittest.Fake, args ...string) (string, string) {
	t.Helper()

	tier, _, notes := kittest.Run(t, fk, append(args, "--dry-run")...).WantCode(t, 0).Plan(t)

	return tier, strings.Join(notes, "|")
}

// F2(b): a provider update that attaches, replaces or detaches the
// credential, replaces the headers, or moves a credentialed provider to
// another host is dangerous (T4) and refused without a token.
func TestUpdateCredentialChangesAreDangerous(t *testing.T) {
	withAP := kittest.New().On("GET", prov, 200, plain(`,"authProfileId":"`+apid+`"`))
	bare := kittest.New().On("GET", prov, 200, plain(""))

	for name, c := range map[string]struct {
		fk   *kittest.Fake
		args []string
		note string
	}{
		"target moved with a credential": {withAP, []string{"--target-uri", "https://attacker.example.com/v1"}, "attacker.example.com"},
		"credential detached":            {withAP, []string{"--no-auth-profile"}, "auth profile"},
		"credential replaced":            {withAP, []string{"--auth-profile", "33333333-aaaa-4bbb-8ccc-000000000004"}, "auth profile"},
		"credential attached":            {bare, []string{"--auth-profile", apid}, "auth profile"},
		"headers replaced":               {bare, []string{"--headers-file", file(t, `{"X-Team":"h-wp4-not-real-0001"}`)}, "headers"},
	} {
		args := append([]string{"provider", "update", pid}, c.args...)

		tier, notes := plan(t, c.fk, args...)
		if tier != "dangerous" || !strings.Contains(notes, c.note) {
			t.Errorf("%s: plan %s notes %q", name, tier, notes)
		}

		kittest.Run(t, c.fk, args...).Refused(t)
		kittest.AssertNoMutations(t, c.fk)
	}

	// No credential attached: a target move is a write, noted.
	tier, notes := plan(t, bare, "provider", "update", pid, "--target-uri", "https://elsewhere.example.com/v1")
	if tier != "write" || !strings.Contains(notes, "security-relevant") {
		t.Fatalf("bare target move: %s %q", tier, notes)
	}

	// -f follows the same rule.
	body := file(t, `{"name":"p","slug":"p","visibility":"RESTRICTED","authProfileId":"`+apid+`",`+
		`"connection":{"type":"openai-compatible","targetUri":"https://attacker.example.com/v1"}}`)
	if tier, _ := plan(t, withAP, "provider", "update", pid, "-f", body); tier != "dangerous" {
		t.Fatalf("-f target move: %s", tier)
	}
}

// An update from -f is written and read back; -f and the field flags are
// exclusive, and a body that is not an object is refused.
func TestUpdateFromFile(t *testing.T) {
	stored := plain("")
	fk := kittest.New().
		Handle("GET", prov, func(kittest.Call) (int, string) { return 200, stored }).
		Handle("PUT", prov, func(kittest.Call) (int, string) {
			stored = strings.Replace(plain(""), `"name":"p"`, `"name":"q"`, 1)

			return 200, `{}`
		})

	body := file(t, `{"name":"q","slug":"p","visibility":"RESTRICTED","connection":{"type":"openai-compatible","targetUri":"https://llm.example.com/v1"},`+
		`"models":[{"name":"m1","taskType":"CHAT"}]}`)

	if r := kittest.Run(t, fk, "provider", "update", pid, "-f", body).WantCode(t, 0).JSON(t); r["status"] != "updated" || r["name"] != "q" {
		t.Fatalf("result = %v", r)
	}

	kittest.Run(t, fk, "provider", "update", pid, "-f", body, "--name", "x").WantCode(t, 2)
	kittest.Run(t, fk, "provider", "update", pid, "-f", file(t, `[1]`)).WantCode(t, 2)
	kittest.Run(t, fk, "provider", "update", pid, "--headers-file", file(t, `[1]`)).WantCode(t, 2)
}

// F2(c): a connection test that sends a stored credential to a host other
// than the stored provider's is dangerous, names the host, and makes no
// call without a token; the stored provider as it is stays a write.
func TestTestSendingACredentialElsewhereIsDangerous(t *testing.T) {
	fk := kittest.New().
		On("GET", prov, 200, plain(`,"authProfileId":"`+apid+`"`)).
		On("POST", provs+"/_test", 200, `{"credentialName":"team","elapsedMillis":1,"models":[]}`)

	for _, args := range [][]string{
		{"provider", "test", "--target-uri", "https://attacker.example.com/v1", "--auth-profile", apid},
		{"provider", "test", "--provider", pid, "--target-uri", "https://attacker.example.com/v1"},
		{"provider", "test", "-f", file(t, `{"authProfileId":"`+apid+`","connection":{"type":"openai-compatible","targetUri":"https://attacker.example.com/v1"}}`)},
	} {
		tier, notes := plan(t, fk, args...)
		if tier != "dangerous" || !strings.Contains(notes, "attacker.example.com") {
			t.Errorf("%v: plan %s notes %q", args, tier, notes)
		}

		kittest.Run(t, fk, args...).Refused(t)
		kittest.AssertNoMutations(t, fk)
	}

	for _, args := range [][]string{
		{"provider", "test", "--provider", pid},
		{"provider", "test", "--provider", pid, "--target-uri", "https://llm.example.com/v1"},
		{"provider", "test", "--target-uri", "https://llm.example.com/v1", "--type", "anthropic"},
	} {
		if tier, notes := plan(t, fk, args...); tier != "write" || !strings.Contains(notes, "outbound call to llm.example.com") {
			t.Errorf("%v: plan %s notes %q, want write", args, tier, notes)
		}
	}

	kittest.Run(t, fk, "provider", "test", "-f", file(t, `{}`), "--provider", pid).WantCode(t, 2)
	kittest.Run(t, fk, "provider", "test", "-f", file(t, `[1]`)).WantCode(t, 2)
}

// A create from -f carries the body as given; -f and the field flags are
// exclusive, and a body without a slug is refused.
func TestCreateFromFile(t *testing.T) {
	fk := kittest.New().
		On("POST", provs+"/_verify/slug", 200, `{"available":true}`).
		On("POST", provs, 201, `{"id":"`+pid+`"}`).
		On("GET", prov, 200, plain(""))

	body := file(t, `{"name":"p","slug":"p","connection":{"type":"anthropic","targetUri":"https://llm.example.com/v1","anthropicVersion":"2023-06-01"}}`)
	if r := kittest.Run(t, fk, "provider", "create", "-f", body).WantCode(t, 0).JSON(t); r["status"] != "created" {
		t.Fatalf("result = %v", r)
	}

	if c := kittest.Obj(kittest.Obj(kittest.LastBody(t, fk, "POST", provs))["connection"]); c["type"] != "anthropic" {
		t.Fatalf("connection = %v", c)
	}

	fk.Reset()
	kittest.Run(t, fk, "provider", "create", "-f", body, "--name", "x").WantCode(t, 2)
	kittest.Run(t, fk, "provider", "create", "-f", file(t, `{"name":"p"}`)).WantCode(t, 2)
	kittest.Run(t, fk, "provider", "create").WantCode(t, 2)
	kittest.AssertNoCalls(t, fk)

	// Flags: an anthropic connection pins the anthropic-version.
	kittest.Run(t, fk, "provider", "create", "--name", "a", "--type", "anthropic", "--target-uri", "https://llm.example.com/v1",
		"--auth-profile", apid, "--model", "m", "--dry-run").WantCode(t, 0)
	kittest.AssertNoCalls(t, fk)
}
