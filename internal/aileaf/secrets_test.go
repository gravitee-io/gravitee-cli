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

package aileaf

import (
	"encoding/json"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/aicmd"
)

func doc(t *testing.T, s string) any {
	t.Helper()

	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}

	return v
}

func TestMaskedPath(t *testing.T) {
	for in, want := range map[string]string{
		`{"a":"plain","b":[1,true,null]}`:                                  "",
		`"********"`:                                                       "(value)",
		`{"token":"********"}`:                                             "token",
		`{"c":{"url":"https://********@up.example.com"}}`:                  "c.url",
		`{"h":{"Authorization":"Bearer ********"}}`:                        "h.Authorization",
		`{"r":[{"u":"ok"},{"u":"https://x.example.com/?token=********"}]}`: "r[1].u",
		`{"m":{"x-********":"v"}}`:                                         "m.x-********",
		`{"b":"********","a":"********"}`:                                  "a",
	} {
		if got := MaskedPath(doc(t, in)); got != want {
			t.Errorf("%s: MaskedPath = %q, want %q", in, got, want)
		}
	}
}

func TestSecretKeyPath(t *testing.T) {
	for in, want := range map[string]string{
		`{"name":"x","settings":{"grantTypes":["a"]}}`: "",
		`{"settings":{"oauth":{"clientSecret":"x"}}}`:  "settings.oauth.clientSecret",
		`{"list":[{"ok":1},{"password":"x"}]}`:         "list[1].password",
		`{"apiKey":"x"}`:                               "apiKey",
	} {
		if got := SecretKeyPath(doc(t, in)); got != want {
			t.Errorf("%s: SecretKeyPath = %q, want %q", in, got, want)
		}
	}
}

func TestRegisterSecrets(t *testing.T) {
	const (
		keyed = "synthetic-keyed-secret-0123456789abc"
		deep  = "synthetic-deep-value-0123456789abcd"
		plain = "synthetic-plain-field-0123456789ab"
	)

	aicmd.ResetSecrets()
	t.Cleanup(aicmd.ResetSecrets)

	v := doc(t, `{"name":"`+plain+`","cfg":{"auth":[{"clientSecret":"`+keyed+`"}]}}`)
	if n := RegisterSecrets(v, false); n != 1 {
		t.Fatalf("registered %d, want 1", n)
	}

	if n := RegisterSecrets(doc(t, `{"pair":{"inner":["`+deep+`",""]}}`), true); n != 1 {
		t.Fatalf("all: registered %d, want 1", n)
	}

	for _, s := range []string{keyed, deep} {
		if strings.Contains(aicmd.ScrubString(s), s) {
			t.Fatalf("not registered")
		}
	}

	if !strings.Contains(aicmd.ScrubString(plain), plain) {
		t.Fatal("a non-secret field was registered")
	}
}

func TestMaskedValueErrorIsUsage(t *testing.T) {
	err := MaskedValueError("a.b", "hint")
	if err.ExitCode() != 2 || !strings.Contains(err.Error(), "a.b") || err.Hint != "hint" {
		t.Fatalf("err = %v (exit %d)", err, err.ExitCode())
	}
}

// SR-WP1C-03: the private members of a JSON Web Key are secrets for the
// scrubber (the redact rule masks them only inside an object with "kty"),
// and JWKPrivateMemberPath names the first one.
func TestJWKPrivateMembersAreSecrets(t *testing.T) {
	const (
		priv = "synthetic-jwk-private-d-0123456789ab"
		pub  = "synthetic-jwk-public-n-0123456789abc"
	)

	aicmd.ResetSecrets()
	t.Cleanup(aicmd.ResetSecrets)

	v := doc(t, `{"enabled":true,"jwks":{"keys":[{"kty":"RSA","n":"`+pub+`","e":"AQAB","d":"`+priv+`"}]}}`)
	if n := RegisterSecrets(v, false); n != 1 {
		t.Fatalf("registered %d, want 1 (the d member)", n)
	}

	if strings.Contains(aicmd.ScrubString(priv), priv) {
		t.Fatal("the private JWK member is not registered")
	}

	if !strings.Contains(aicmd.ScrubString(pub), pub) {
		t.Fatal("a public JWK member was registered")
	}

	for in, want := range map[string]string{
		`{"keys":[{"kty":"RSA","n":"x","e":"AQAB","p":"y"}]}`:   "keys[0].p",
		`{"kty":"oct","k":"x"}`:                                 "k",
		`{"keys":[{"kty":"EC","crv":"P-256","x":"a","y":"b"}]}`: "",
		`{"d":"not a JWK without kty"}`:                         "",
	} {
		if got := JWKPrivateMemberPath(doc(t, in)); got != want {
			t.Errorf("%s: JWKPrivateMemberPath = %q, want %q", in, got, want)
		}
	}
}
