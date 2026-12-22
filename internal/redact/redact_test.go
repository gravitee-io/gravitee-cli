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

package redact

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

type corpusFile struct {
	Area  string `json:"area"`
	Cases []struct {
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
		Keep  []string        `json:"keep"`
	} `json:"cases"`
}

func pointer(doc any, ptr string) (any, bool) {
	cur := doc

	for _, tok := range strings.Split(strings.TrimPrefix(ptr, "/"), "/") {
		switch node := cur.(type) {
		case map[string]any:
			v, ok := node[tok]
			if !ok {
				return nil, false
			}

			cur = v
		case []any:
			i, err := strconv.Atoi(tok)
			if err != nil || i < 0 || i >= len(node) {
				return nil, false
			}

			cur = node[i]
		default:
			return nil, false
		}
	}

	return cur, true
}

func decode(t *testing.T, b []byte) any {
	t.Helper()

	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("decode: %v", err)
	}

	return v
}

// TestCorpus expands every corpus case into generated canaries, redacts it,
// and requires that no canary survives and every "keep" pointer is unchanged.
func TestCorpus(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "corpus", "*.json"))
	if err != nil || len(files) < 8 {
		t.Fatalf("expected 8 corpus files, found %d (%v)", len(files), err)
	}

	total := 0

	for _, path := range files {
		raw, err := os.ReadFile(path) //nolint:gosec // test fixture
		if err != nil {
			t.Fatal(err)
		}

		var cf corpusFile
		if err := json.Unmarshal(raw, &cf); err != nil {
			t.Fatalf("%s: %v", path, err)
		}

		for _, c := range cf.Cases {
			total++

			t.Run(cf.Area+"/"+c.Name, func(t *testing.T) {
				canaries := NewCanaries()

				expanded, err := canaries.Expand(c.Input)
				if err != nil {
					t.Fatal(err)
				}

				if len(canaries.Values()) == 0 && len(c.Keep) == 0 {
					t.Fatal("case has neither secrets nor keep pointers")
				}

				before := decode(t, expanded)

				out, err := JSON(expanded)
				if err != nil {
					t.Fatal(err)
				}

				if leaked := canaries.FindIn(string(out)); len(leaked) > 0 {
					t.Fatalf("%d canaries survived redaction", len(leaked))
				}

				after := decode(t, out)
				for _, p := range c.Keep {
					b, okB := pointer(before, p)
					a, okA := pointer(after, p)

					if !okB || !okA || !reflect.DeepEqual(a, b) {
						t.Errorf("keep %s changed: %v -> %v", p, b, a)
					}
				}
			})
		}
	}

	if total < 10 {
		t.Fatalf("corpus has only %d cases", total)
	}
}

func TestIsSecretKeyPositive(t *testing.T) {
	for _, k := range []string{
		"token", "accessToken", "refresh_token", "id-token", "clientSecret", "client_secret", "secret", "password",
		"apiKey", "api_key", "x-api-key", "X-Api-Key", "privateKey", "private.key", "credentials", "authorization",
		"Authorization", "proxy-authorization", "bearer", "cookie", "set-cookie", "clientAssertion", "passphrase",
		"secretAccessKey", "awsAccessKey", "connectionString", "sasToken", "serviceAccountKey", "serviceAccountJson",
		"sshKey", "git.ssh_key",
	} {
		if !IsSecretKey(k) {
			t.Errorf("IsSecretKey(%q) = false, want true", k)
		}
	}
}

// TestIsSecretKeyNegative pins the F5 non-secrets plus EL keys. A
// substring matcher would mask most of them: this list kills that mutant.
func TestIsSecretKeyNegative(t *testing.T) {
	for _, k := range []string{
		"apiKeyHeader", "tokenUrl", "authorizeUrl", "headerName", "headerNames", "discoverySecretStored", "key",
		"useKeyOnly", "keyStore", "type", "tokenEndpoint", "publicKey", "keyId", "accessTokenValiditySeconds",
		"passwordPolicy", "secretExpirationSettings", "nextPageToken", "name",
		"value", "id", "accessKeyId", "tokenType", "secretRef", "authentication", "sshKeyId", "",
	} {
		if IsSecretKey(k) {
			t.Errorf("IsSecretKey(%q) = true, want false", k)
		}
	}
}

func TestMaskValueKinds(t *testing.T) {
	// Numbers under a secret key are masked (TestMaskNumbersAndPluralValues);
	// booleans, null, empty and already-masked values and references are kept.
	in := `{"password":true,"apiKey":null,"secret":"","clientSecret":"********","privateKey":{},"credentials":[],"accessToken":"{#context.attributes['t']}","refreshToken":"secret://vault/x"}`

	out, err := JSON([]byte(in))
	if err != nil {
		t.Fatal(err)
	}

	got, _ := decode(t, out).(map[string]any)
	want, _ := decode(t, []byte(in)).(map[string]any)

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("non-secret value kinds changed:\n got %v\nwant %v", got, want)
	}
}

func TestStringPatterns(t *testing.T) {
	jwt := "eyJ" + "hbGciOiJIUzI1NiJ9" + "." + "eyJzdWIiOiJ4In0" + "." + "abc"
	tests := []struct {
		in, want string
	}{
		{"short Bearer abc", "short Bearer abc"},
		{"auth: " + jwt + " done", "auth: " + Mask + " done"},
		{"header Bearer " + strings.Repeat("A", 20), "header Bearer " + Mask},
		{"dsn postgres://app:pw0rd@db.example.com/x", "dsn postgres://" + Mask + "@db.example.com/x"},
		{"https://api.example.com/x?api_key=abcdef&q=1", "https://api.example.com/x?api_key=" + Mask + "&q=1"},
		{"a perfectly ordinary sentence about tokens", "a perfectly ordinary sentence about tokens"},
	}

	for _, tt := range tests {
		if got := String(tt.in); got != tt.want {
			t.Errorf("String(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestRedactIsIdempotentAndHandlesText(t *testing.T) {
	c := NewCanaries()

	in, _ := c.Expand([]byte(`{"a":{"token":"{{secret}}"},"b":"x {{bearer}} y"}`))

	once, _ := JSON(in)
	twice, _ := JSON(once)

	if string(once) != string(twice) {
		t.Fatalf("redaction is not idempotent:\n%s\n%s", once, twice)
	}

	text, _ := JSON([]byte("plain text with Bearer " + strings.Repeat("Q", 30)))
	if strings.Contains(string(text), strings.Repeat("Q", 30)) {
		t.Fatal("non-JSON body not redacted as text")
	}

	empty, _ := JSON(nil)
	if len(empty) != 0 {
		t.Fatal("empty body must stay empty")
	}
}

func TestJSONPreservesNumbersAndOrderIsDeterministic(t *testing.T) {
	in := []byte(`{"b":1793385687504,"a":1.50,"big":12345678901234567890}`)

	out, err := JSON(in)
	if err != nil {
		t.Fatal(err)
	}

	if string(out) != `{"a":1.50,"b":1793385687504,"big":12345678901234567890}` {
		t.Fatalf("JSON() = %s", out)
	}
}

func TestContainsMask(t *testing.T) {
	if !ContainsMask("prefix"+Mask+"suffix") || ContainsMask("*******") {
		t.Fatal("ContainsMask must match the mask as a substring only")
	}
}

func TestInjectKnownPaths(t *testing.T) {
	doc := decode(t, []byte(`{"endpointGroups":[{"endpoints":[{"configuration":{"upstreamAuth":{"token":"x","clientSecret":"y"}}},{"configuration":{}}]}],"providers":[{"authentication":{"apiKey":"z"}}]}`))

	c := NewCanaries()
	if n := c.InjectKnownPaths(doc); n != 3 {
		t.Fatalf("injected %d canaries, want 3", n)
	}

	out, _ := Marshal(Value(doc))
	if leaked := c.FindIn(string(out)); len(leaked) > 0 {
		t.Fatalf("canaries survived: %v", leaked)
	}
}

// TestIsSecretKeyPluralAndAdjacent covers plural suffixes and the adjacent
// key names a review found leaking.
func TestIsSecretKeyPluralAndAdjacent(t *testing.T) {
	for _, k := range []string{
		"apiKeys", "tokens", "secrets", "passwords", "clientSecrets", "privateKeys", "accessKeys", "credential",
		"secretKey", "secret_key", "keyContent", "signingKey", "encryptionKey", "hmacKey", "subscriptionKey",
		"ocp-apim-subscription-key", "Ocp-Apim-Subscription-Key", "passphrases", "sasTokens",
	} {
		if !IsSecretKey(k) {
			t.Errorf("IsSecretKey(%q) = false, want true", k)
		}
	}

	// EL keys stay visible. Token-count keys (maxTokens …) match the plural
	// rule, but their numbers are kept: see TestMaskNumbersAndPluralValues.
	for _, k := range []string{"rate.key", "onMatch.key", "publicKeys", "keyIds", "keyStore", "apiKeyHeaders"} {
		if IsSecretKey(k) {
			t.Errorf("IsSecretKey(%q) = true, want false", k)
		}
	}
}

// TestMaskNumbersAndPluralValues: a number under a secret key is masked, and
// plural or adjacent secret keys mask their objects and arrays.
func TestMaskNumbersAndPluralValues(t *testing.T) {
	in := `{"password":12345678,"pin":{"secret":4242},"apiKeys":["live-key-value-aaaaaaaa"],` +
		`"secrets":{"x":"plural-secret-value"},"tokens":["plural-token-value"],"clientSecrets":["cs-value"],` +
		`"aws":{"secretKey":"aws-secret-value"},"keyStore":{"keyContent":"QUJDREVGR0g="},"credential":"cred-value",` +
		`"encryptionKey":"enc-value","usage":{"maxTokens":4096,"promptTokens":12},"flags":{"useClientSecret":true}}`

	out, err := JSON([]byte(in))
	if err != nil {
		t.Fatal(err)
	}

	for _, leaked := range []string{
		"12345678", "4242", "live-key-value", "plural-secret-value", "plural-token-value", "cs-value",
		"aws-secret-value", "QUJDREVGR0g", "cred-value", "enc-value",
	} {
		if strings.Contains(string(out), leaked) {
			t.Errorf("%q survived redaction: %s", leaked, out)
		}
	}

	for _, kept := range []string{`"maxTokens":4096`, `"promptTokens":12`, `"useClientSecret":true`} {
		if !strings.Contains(string(out), kept) {
			t.Errorf("%s must be kept: %s", kept, out)
		}
	}
}

// TestHeaderMapKeys: a header map keyed by header name is masked by the
// name rule, not only name/value lists.
func TestHeaderMapKeys(t *testing.T) {
	in := `{"headers":{"Ocp-Apim-Subscription-Key":"sub-key-value-aaaa","signature":"sig-value","Accept":"application/json"},` +
		`"addHeaders":{"X-Auth-Token":"hdr-token-value"},"config":{"apiKeyHeader":"X-Api-Key","keyId":"kid-1"}}`

	out, err := JSON([]byte(in))
	if err != nil {
		t.Fatal(err)
	}

	for _, leaked := range []string{"sub-key-value-aaaa", "sig-value", "hdr-token-value"} {
		if strings.Contains(string(out), leaked) {
			t.Errorf("%q survived redaction: %s", leaked, out)
		}
	}

	for _, kept := range []string{`"Accept":"application/json"`, `"apiKeyHeader":"X-Api-Key"`, `"keyId":"kid-1"`} {
		if !strings.Contains(string(out), kept) {
			t.Errorf("%s must be kept: %s", kept, out)
		}
	}
}

func TestBasicAuthPattern(t *testing.T) {
	cred := "dXNlcjpwYXNzd29yZA==" // base64("user:password"), synthetic

	if got := String("Authorization: Basic " + cred); strings.Contains(got, cred) {
		t.Errorf("Basic credentials survived: %q", got)
	}

	for _, keep := range []string{
		"Basic authentication is configured for this endpoint",
		"the basic tier includes 1000000 requests per month",
	} {
		if got := String(keep); got != keep {
			t.Errorf("String(%q) = %q, want unchanged", keep, got)
		}
	}
}

// rule additions. Each input carries a canary that must not survive.
func TestRedactionGapsSR207(t *testing.T) {
	c := NewCanaries()

	inputs := map[string]string{
		"stringified JSON":     `{"configuration": "{\"auth\":{\"clientSecret\":\"` + c.Next() + `\"}}"}`,
		"key/value property":   `{"properties": [{"key": "api-key", "value": "` + c.Next() + `", "encrypted": false}]}`,
		"PGP private block":    `{"note": "-----BEGIN PGP PRIVATE KEY BLOCK-----\n` + c.Next() + `\n-----END PGP PRIVATE KEY BLOCK-----"}`,
		"EL prefix trick":      `{"apiKey": "{#'x'}` + c.Next() + `"}`,
		"secret ref with text": `{"apiKey": "secret://a ` + c.Next() + `"}`,
		"tokenValue":           `{"tokenValue": "` + c.Next() + `"}`,
		"secretValue":          `{"secretValue": "` + c.Next() + `"}`,
		"apiKeyValue":          `{"apiKeyValue": "` + c.Next() + `"}`,
		"pwd":                  `{"pwd": "` + c.Next() + `"}`,
		"pass":                 `{"pass": "` + c.Next() + `"}`,
		"privateKeyPem":        `{"privateKeyPem": "` + c.Next() + `"}`,
	}

	for name, in := range inputs {
		out, err := JSON([]byte(in))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		if leaked := c.FindIn(string(out)); len(leaked) > 0 {
			t.Errorf("%s: canary survived: %s", name, out)
		}
	}

	// What must stay: a single EL expression, a secret reference, a
	// non-secret key/value property, and a stringified document without
	// secrets, byte for byte.
	keep := map[string]string{
		`{"apiKey":"{#context.attributes['api-key']}"}`:   "{#context.attributes['api-key']}",
		`{"apiKey":"secret://kubernetes/llm:key"}`:        "secret://kubernetes/llm:key",
		`{"properties":[{"key":"timeout","value":"30"}]}`: `"value":"30"`,
		`{"configuration":"{\"b\": 1,  \"a\": \"x\"}"}`:   `{\"b\": 1,  \"a\": \"x\"}`,
	}

	for in, want := range keep {
		out, err := JSON([]byte(in))
		if err != nil || !strings.Contains(string(out), want) {
			t.Errorf("JSON(%s) = %s, want it to keep %s", in, out, want)
		}
	}
}

// Round-3 rules that must not over-mask: a URL with a port, a path and an
// "@" later on is not userinfo; field-name keys under a secret key stay,
// secret-shaped keys go; prose about passwords keeps its words.
func TestRound3RulesKeepNonSecrets(t *testing.T) {
	for in, want := range map[string]string{
		"https://api.example.com:8443/v1/users?email=someone@example.com&page=2": "https://api.example.com:8443/v1/users?email=someone@example.com&page=2",
		"http://h.example.com:80?mail=someone@example.com and more text":         "http://h.example.com:80?mail=someone@example.com and more text",
		"redis://:averylongrandomsecretvalue@h.example.com:6379":                 "redis://********@h.example.com:6379",
		"the password policy requires 12 characters minimum":                     "the password policy requires 12 characters minimum",
		"use the token endpoint, then refresh the access token":                  "use the token endpoint, then refresh the access token",
	} {
		if got := String(in); got != want {
			t.Errorf("String(%q) = %q, want %q", in, got, want)
		}
	}

	for k, want := range map[string]bool{
		"type": true, "apiKey": true, "clientSecret": true, "X-Api-Key": true, "OPENAI_API_KEY": true, "header1": true,
		"serviceAccountJson": true, "FAKEKEYASKEY0123456789abcd": false, "live-fake-0123456789abcdef": false,
		"AbCdEfGhIjKlMnOpQrSt": false, "a-key-that-is-much-longer-than-32-chars": false, "": false, "k=v": false,
	} {
		if got := structuralKey(k); got != want {
			t.Errorf("structuralKey(%q) = %v, want %v", k, got, want)
		}
	}

	out, err := JSON([]byte(`{"credentials":{"FAKEKEYASKEY0123456789abcd":"x","B-0123456789":"y"}}`))
	if err != nil || strings.Contains(string(out), "FAKEKEYASKEY") || strings.Contains(string(out), "B-0123456789") ||
		!strings.Contains(string(out), `"********-1":"********"`) || !strings.Contains(string(out), `"********-2":"********"`) {
		t.Fatalf("secret map keys not masked deterministically: %s (%v)", out, err)
	}
}

// the gaps a probe found are masked, and their
// look-alikes that carry no secret stay.
func TestRound4RedactionGaps(t *testing.T) {
	v := "synthetic" + "Value0123456789"
	basic := base64.StdEncoding.EncodeToString([]byte("app:" + v))

	masked := map[string]string{
		`{"env":[{"name":"DB_PASS","value":"` + v + `"}]}`:     v,
		`{"dbPass":"` + v + `","smtp.pass":"` + v + `"}`:       v,
		`{"auths":{"r.example.com":{"auth":"` + basic + `"}}}`: basic,
		`{"registryAuth":"Basic ` + basic + `"}`:               basic,
		`{"session":"` + v + `"}`:                              v,
		`{"mcpSession":"` + v + `"}`:                           v,
	}

	for in, secret := range masked {
		out, err := JSON([]byte(in))
		if err != nil || strings.Contains(string(out), secret) {
			t.Errorf("JSON(%s) = %s (%v), want the value masked", in, out, err)
		}
	}

	kept := map[string]string{
		`{"bypass":"cache","compass":"north"}`:            `"bypass":"cache","compass":"north"`,
		`{"auth":"oauth2","auth2":{"type":"basic"}}`:      `"auth":"oauth2"`,
		`{"auth":{"type":"basic","user":"svc"}}`:          `"type":"basic"`,
		`{"session":{"timeout":30,"sticky":true}}`:        `"timeout":30`,
		`{"apiKey":"secret://kubernetes/llm:key"}`:        "secret://kubernetes/llm:key",
		`{"description":"read secret://vault/llm first"}`: "secret://vault/llm",
	}

	for in, want := range kept {
		out, err := JSON([]byte(in))
		if err != nil || !strings.Contains(string(out), want) {
			t.Errorf("JSON(%s) = %s (%v), want it to keep %s", in, out, err, want)
		}
	}

	for in, want := range map[string]string{
		"https://user:" + "1234/abc@example.com":                    "https://" + Mask + "@example.com",
		"https://user:" + "99#frag@example.com and more":            "https://" + Mask + "@example.com and more",
		"conn passphrase=" + v + " end":                             "conn passphrase=" + Mask + " end",
		"set api_key: " + v + " now":                                "set api_key: " + Mask + " now",
		"the secret: " + v + " was rotated":                         "the secret: " + Mask + " was rotated",
		"https://api.example.com/x?access-token=" + v + "&q=1":      "https://api.example.com/x?access-token=" + Mask + "&q=1",
		"https://api.example.com/x?Api-Key=" + v:                    "https://api.example.com/x?Api-Key=" + Mask,
		"Pwd=" + "hunter2;Srv=a":                                    "Pwd=" + Mask + ";Srv=a",
		"secret=" + "abc":                                           "secret=" + Mask,
		"http://localhost:8083/x?mail=someone@example.com":          "http://localhost:8083/x?mail=someone@example.com",
		"https://api.example.com:8443/v1/users?email=a@example.com": "https://api.example.com:8443/v1/users?email=a@example.com",
		"reference secret://vault/x stays in prose":                 "reference secret://vault/x stays in prose",
		"a short note": "a short note",
		"the password policy requires 12 characters minimum, always": "the password policy requires 12 characters minimum, always",
	} {
		if got := String(in); got != want {
			t.Errorf("String(%q) = %q, want %q", in, got, want)
		}
	}

	for k, want := range map[string]bool{
		"DB_PASS": true, "db-pass": true, "smtp.pass": true, "dbPass": true, "pass": true, "PASSES": true,
		"bypass": false, "compass": false, "BYPASS": false, "passenger": false, "passMode": false,
	} {
		if got := IsSecretKey(k); got != want {
			t.Errorf("IsSecretKey(%q) = %v, want %v", k, got, want)
		}
	}
}

// A Basic credential is masked at any length, a quoted value keeps its
// quotes, and prose stays.
func TestShortBasicAndQuotedValues(t *testing.T) {
	short := base64.StdEncoding.EncodeToString([]byte("u:p"))

	tests := []struct{ in, want string }{
		{"Basic " + short, "Basic " + Mask},
		{"Basic authentication", "Basic authentication"},
		{"Basic dGV4dA==", "Basic dGV4dA=="}, // "text": no colon, not a credential
		{`password="pw1" user="u"`, `password="` + Mask + `" user="u"`},
		{`pwd='pw2';`, `pwd='` + Mask + `';`},
		{`password=""`, `password=""`},
		{"secret: \"secret://vault/x\"", "secret: \"secret://vault/x\""},
		// An SDK snippet keeps its placeholders, and a quote never spans lines.
		{`    api_key="unused",`, `    api_key="unused",`},
		{"-H 'X-Gravitee-Api-Key: '\"$GRAVITEE_API_KEY\" \\\n  -d '{}'", "-H 'X-Gravitee-Api-Key: '\"$GRAVITEE_API_KEY\" \\\n  -d '{}'"},
		{"password='a\nb'", "password='a\nb'"},
	}

	for _, tt := range tests {
		if got := String(tt.in); got != tt.want {
			t.Errorf("String(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}

	out, err := JSON([]byte(`{"value":"Basic ` + short + `"}`))
	if err != nil || strings.Contains(string(out), short) {
		t.Fatalf("JSON short Basic: %s %v", out, err)
	}
}

func TestConstantExpression(t *testing.T) {
	for s, want := range map[string]bool{
		"{#'v'}": true, `{#"v"}`: true, "{# 'a' + 'b' }": true, "{#'v'.trim()}": true,
		"{#secrets.get('k')}": false, "{#context.attributes['k']}": false, "{#request.headers['h'][0]}": false,
	} {
		if got := constantExpression(s); got != want {
			t.Errorf("constantExpression(%q) = %v, want %v", s, got, want)
		}

		if IsReference(s) == want {
			t.Errorf("IsReference(%q) = %v", s, !want)
		}
	}
}

// TestTallyPassCountIsKept: a numeric "pass" next to a numeric "fail" is a
// count of passed checks (the doctor summary), not a password. A string or
// a "pass" without a "fail" count is still masked.
func TestTallyPassCountIsKept(t *testing.T) {
	out, err := JSON([]byte(`{"summary":{"pass":14,"fail":2,"skip":0},"db":{"pass":"tally-pass-value","fail":1},` +
		`"cfg":{"pass":4242}}`))
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(out), `"pass":14`) {
		t.Errorf("summary.pass must be kept: %s", out)
	}

	for _, leaked := range []string{"tally-pass-value", "4242"} {
		if strings.Contains(string(out), leaked) {
			t.Errorf("%q survived redaction: %s", leaked, out)
		}
	}
}

// TestAPIKeyRecordsKeepTheirIDs: under a subscription's apiKeys only the key
// is masked; the record id ('key revoke' takes it), dates and flags stay. A
// list of bare keys is still masked whole.
func TestAPIKeyRecordsKeepTheirIDs(t *testing.T) {
	in := `{"apiKeys":[{"id":"8f0c2a8e-key-record","key":"record-key-value-aaaaaaaa","createdAt":"2026-01-02T00:00:00Z",` +
		`"expireAt":null,"revoked":false,"paused":false,"application":{"clientSecret":"nested-cs-value"}}],` +
		`"other":{"apiKeys":["bare-key-value-bbbbbbbb"]}}`

	out, err := JSON([]byte(in))
	if err != nil {
		t.Fatal(err)
	}

	for _, kept := range []string{`"id":"8f0c2a8e-key-record"`, `"createdAt":"2026-01-02T00:00:00Z"`, `"revoked":false`, `"paused":false`} {
		if !strings.Contains(string(out), kept) {
			t.Errorf("%s must be kept: %s", kept, out)
		}
	}

	for _, leaked := range []string{"record-key-value", "nested-cs-value", "bare-key-value"} {
		if strings.Contains(string(out), leaked) {
			t.Errorf("%q survived redaction: %s", leaked, out)
		}
	}
}
