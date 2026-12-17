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

package deploy

import (
	"strings"
	"testing"
)

// syntheticDefaults swaps the catalogued defaults for fingerprints of
// synthetic values (the source holds no documented default) and returns
// those values.
func syntheticDefaults(t *testing.T) (string, string) {
	t.Helper()

	hash, secret := "$2a$10$"+strings.Repeat("S", 53), "synthetic-default-jwt-secret"
	old := defaultsFor
	defaultsFor = func(string) map[string]string {
		return map[string]string{"adminPasswordBcrypt": DefaultFingerprint(hash), "jwtSecret": DefaultFingerprint(secret)}
	}

	t.Cleanup(func() { defaultsFor = old })

	return hash, secret
}

func mgmtCompose(env ...string) []byte {
	return []byte("services:\n  management_api:\n    image: graviteeio/apim-management-api:4.14.3\n    environment:\n      - " +
		strings.Join(env, "\n      - ") + "\n")
}

// WP9-R1-07: the Compose checks compare overrides against the documented
// defaults (fingerprints read from the catalogued chart).
func TestComposeDocumentedDefaultsAreReported(t *testing.T) {
	hash, secret := syntheticDefaults(t)
	opts := CheckOptions{Kind: KindCompose, Version: "4.14"}

	rep := Check("x", mgmtCompose("gravitee_security_providers_0_users_0_password="+hash, "gravitee_jwt_secret="+secret), opts)
	if len(rulesIn(rep, RuleDefaultAdmin)) != 1 || len(rulesIn(rep, RuleDefaultJWTSecret)) != 1 {
		t.Fatalf("default hash and default secret: %+v", rep.Findings)
	}

	for _, f := range rep.Findings {
		if strings.Contains(f.Message, secret) || strings.Contains(f.Message, hash) {
			t.Fatalf("a finding quotes the value: %s", f.Message)
		}
	}

	rep = Check("x", mgmtCompose("gravitee_security_providers_0_users_0_password=${ADMIN_HASH}", "gravitee_jwt_secret=${JWT_SECRET}"), opts)
	if len(rulesIn(rep, RuleDefaultAdmin))+len(rulesIn(rep, RuleDefaultJWTSecret)) != 0 {
		t.Fatalf("references: %+v", rep.Findings)
	}

	rep = Check("x", mgmtCompose("gravitee_security_providers_0_users_0_password=$2a$10$"+strings.Repeat("T", 53), "gravitee_jwt_secret=another"), opts)
	if len(rulesIn(rep, RuleDefaultAdmin))+len(rulesIn(rep, RuleDefaultJWTSecret)) != 0 {
		t.Fatalf("own values: %+v", rep.Findings)
	}
}

// WP9-R2-02: Compose needs $$ for a literal dollar, so the documented
// default hash written as Compose requires it is still the default.
func TestComposeEscapedDefaultHashIsReported(t *testing.T) {
	hash, secret := syntheticDefaults(t)
	escaped := strings.ReplaceAll(hash, "$", "$$")

	rep := Check("x", mgmtCompose("gravitee_security_providers_0_users_0_password="+escaped, "gravitee_jwt_secret=own-secret"),
		CheckOptions{Kind: KindCompose, Version: "4.14"})
	if got := rulesIn(rep, RuleDefaultAdmin); len(got) != 1 || !strings.Contains(got[0].Message, "documented default hash") {
		t.Fatalf("$$-escaped default hash: %+v", rep.Findings)
	}

	rep = Check("x", mgmtCompose("gravitee_security_providers_0_users_0_password=own", "gravitee_jwt_secret="+strings.ReplaceAll("$"+secret, "$", "$$")),
		CheckOptions{Kind: KindCompose, Version: "4.14"})
	if len(rulesIn(rep, RuleDefaultJWTSecret)) != 0 {
		t.Fatalf("a different secret: %+v", rep.Findings)
	}

	if composeLiteral(" a$$b$c ") != "a$b$c" {
		t.Fatalf("composeLiteral = %q", composeLiteral(" a$$b$c "))
	}
}

// WP9-R2-04: the catalogue holds fingerprints of the chart defaults, never
// the defaults themselves.
func TestCatalogueDefaultsAreFingerprints(t *testing.T) {
	d := apimDefaults("4.14")
	if len(d) != len(defaultKeys) {
		t.Fatalf("catalogued defaults = %d keys, want %d", len(d), len(defaultKeys))
	}

	for k, v := range d {
		if !strings.HasPrefix(v, fingerprintPrefix) || len(v) != len(fingerprintPrefix)+64 {
			t.Errorf("default %s is not a fingerprint", k)
		}
	}

	if isDefault("x", "") || isDefault("x", "x") || !isDefault("x", DefaultFingerprint("x")) {
		t.Error("isDefault")
	}

	k, err := BuildChartKeys("apim", "1.0.0", "1.0.0", []byte("adminPasswordBcrypt: h\njwtSecret: s\nother: o\n"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	if k.Defaults["adminPasswordBcrypt"] != DefaultFingerprint("h") || k.Defaults["jwtSecret"] != DefaultFingerprint("s") || len(k.Defaults) != 2 {
		t.Fatalf("defaults = %v", k.Defaults)
	}
}

// WP9-R1-07: an inline licence key is an inline secret (Compose and Helm).
func TestInlineLicenceKeyIsReported(t *testing.T) {
	rep := Check("x", []byte("services:\n  gateway:\n    image: graviteeio/apim-gateway:4.14.3\n    environment:\n"+
		"      - GRAVITEE_LICENSE_KEY=SWM1T1hnQUFBQ0FBQUFBQ0FBQUFEQUFB\n"), CheckOptions{Kind: KindCompose, Version: "4.14"})
	if len(rulesIn(rep, RuleInlineSecret)) != 1 {
		t.Fatalf("compose licence: %+v", rep.Findings)
	}

	rep = Check("x", []byte("license:\n  key: SWM1T1hnQUFBQ0FBQUFBQ0FBQUFEQUFB\n"), CheckOptions{Kind: KindHelm, Product: ProductAPIM, Version: "4.14"})
	if len(rulesIn(rep, RuleInlineSecret)) != 1 {
		t.Fatalf("helm licence: %+v", rep.Findings)
	}

	rep = Check("x", []byte("license:\n  key: ${LICENSE_KEY}\n"), CheckOptions{Kind: KindHelm, Product: ProductAPIM, Version: "4.14"})
	if len(rulesIn(rep, RuleInlineSecret)) != 0 {
		t.Fatalf("helm licence reference: %+v", rep.Findings)
	}
}

func TestTLSVerifyOff(t *testing.T) {
	for name, want := range map[string]bool{
		"gravitee_http_ssl_trustall=true": true, "GRAVITEE_HTTP_SSL_TRUSTALL=yes": true, "trustAll=false": false,
		"ssl.hostnameVerifier=false": true, "verifyHostname=false": true, "hostnameVerifier=true": false, "trust_all_hosts=x": false,
	} {
		k, v, _ := strings.Cut(name, "=")
		if got := tlsVerifyOff(k, v); got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
}

// WP9-R2-03: a listening JDWP agent beyond loopback is reported; a client
// agent, a bare port and loopback hosts are not.
func TestRemoteDebugAgent(t *testing.T) {
	for v, want := range map[string]bool{
		"-agentlib:jdwp=transport=dt_socket,server=y,suspend=n,address=*:5005":       true,
		"-Xmx1g -Xrunjdwp:transport=dt_socket,server=y,address=0.0.0.0:8000 -Dx=y":   true,
		"-agentlib:jdwp=transport=dt_socket,server=y,address=debug.example.com:5005": true,
		"-agentlib:jdwp=transport=dt_socket,server=y,address=5005":                   false,
		"-agentlib:jdwp=transport=dt_socket,server=y,address=localhost:5005":         false,
		"-agentlib:jdwp=transport=dt_socket,server=y,address=127.0.0.1:5005":         false,
		"-agentlib:jdwp=transport=dt_socket,server=y,address=[::1]:5005":             false,
		"-agentlib:jdwp=transport=dt_socket,server=n,address=ide.example.com:5005":   false,
		"-Dsome.property=jdwp": false,
	} {
		if got := remoteDebugAgent(v); got != want {
			t.Errorf("%q: %v, want %v", v, got, want)
		}
	}
}

// WP9-R2-03: CORS * is reported on the management API only.
func TestCORSAnyOriginOnManagementAPIOnly(t *testing.T) {
	opts := CheckOptions{Kind: KindCompose, Version: "4.14"}
	gw := []byte("services:\n  gateway:\n    image: graviteeio/apim-gateway:4.14.3\n    environment:\n      - gravitee_http_cors_allow-origin=*\n")

	if got := rulesIn(Check("x", gw, opts), RuleCORSAnyOrigin); len(got) != 0 {
		t.Fatalf("gateway: %+v", got)
	}

	for _, env := range []string{"gravitee_http_api_management_cors_allow-origin='*'", "GRAVITEE_HTTP_CORS_ALLOW_ORIGIN=*"} {
		if got := rulesIn(Check("x", mgmtCompose(env, "gravitee_jwt_secret=${J}"), opts), RuleCORSAnyOrigin); len(got) != 1 {
			t.Errorf("%s: %d findings", env, len(got))
		}
	}
}

// WP9-R2-03: a Helm scalar with a password in its URI is reported once, and
// never quotes the value; an env entry is reported by the env check only.
func TestHelmURIPassword(t *testing.T) {
	opts := CheckOptions{Kind: KindHelm, Product: ProductAPIM, Version: "4.14"}
	lit := "helm-literal-" + "pw"

	rep := Check("x", []byte("mongo:\n  uri: mongodb://root:"+lit+"@mongo:27017/gravitee\n"), opts)
	if got := rulesIn(rep, RuleInlineSecret); len(got) != 1 || got[0].Path != "mongo.uri" || strings.Contains(got[0].Message, lit) {
		t.Fatalf("mongo.uri: %+v", rep.Findings)
	}

	rep = Check("x", []byte("api:\n  env:\n    - name: gravitee_management_mongodb_uri\n      value: mongodb://root:"+lit+"@mongo:27017/gravitee\n"), opts)
	if got := rulesIn(rep, RuleInlineSecret); len(got) != 1 {
		t.Fatalf("env entry: %+v", rep.Findings)
	}

	for _, v := range []string{"mongodb://root:${MONGO_PW}@mongo/gravitee", "mongodb://root:<password>@mongo/gravitee", "mongodb://mongo/gravitee"} {
		if got := rulesIn(Check("x", []byte("mongo:\n  uri: "+v+"\n"), opts), RuleInlineSecret); len(got) != 0 {
			t.Errorf("%s: %+v", v, got)
		}
	}
}
