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
	"regexp"
	"strings"
)

// Key rule (SEC-02 §1). Keys are normalised (lowercase, "-", "_" and "."
// removed) and matched exactly or by suffix, never by substring, so that
// non-secrets such as apiKeyHeader, tokenUrl or rate.key stay visible (05 F5).

var exactSecretKeys = map[string]bool{
	"authorization":      true,
	"proxyauthorization": true,
	"bearer":             true,
	"cookie":             true,
	"setcookie":          true,
	"cookies":            true,
	"clientassertion":    true,
	// The Azure APIM subscription header, also seen as a header-map key.
	"ocpapimsubscriptionkey": true,
	// Short password spellings (review SR2-07).
	"pwd":    true,
	"pass":   true,
	"passwd": true,
	// The stored upstream header credential of an AIM catalog MCP server
	// (extensions.authHeaderValue; WP3 L3 canary finding). authHeaderName
	// stays visible.
	"authheadervalue": true,
}

// secretSuffixes match the end of a normalised key, singular or with a
// trailing "s" (apiKeys, clientSecrets, tokens …).
var secretSuffixes = []string{
	"secret",
	"password",
	"passphrase",
	"token",
	"apikey",
	"privatekey",
	"accesskey",
	"secretaccesskey",
	"secretkey",
	"credential",
	"credentials",
	"connectionstring",
	"sastoken",
	"serviceaccountkey",
	"serviceaccountjson",
	"keycontent",
	"signingkey",
	"encryptionkey",
	"hmackey",
	"subscriptionkey",
	// A secret noun followed by "value" or an encoding (review SR2-07).
	"tokenvalue",
	"secretvalue",
	"apikeyvalue",
	"passwordvalue",
	"privatekeypem",
	// A signature's value, never its algorithm name (WP9-R2-05).
	"signaturevalue",
	// Review F7. "signature" is not added: it names the algorithm in the
	// JWT policy configuration ("signature": "RSA_RS256").
	"sessionid",
	"basicauth",
	// Kafka JAAS login module text: sasl.jaas.config holds the SASL
	// password or OAuth secret inline (wp12-observe, ESM connections).
	"jaasconfig",
	// Storage, cache and licence keys (WP9-R1-06): Azure AccountKey and
	// SharedKey, a master or client key, a licence key (license.key).
	"accountkey",
	"sharedkey",
	"sharedaccesskey",
	"masterkey",
	"clientkey",
	"licensekey",
	"licencekey",
	// Keystore passwords (AM java keystore certificate: storepass,
	// keypass), first masked by the gctl-ro printer only (WP9-R3-02).
	"storepass",
	"keypass",
}

// safeKeys are false positives of the suffix rule, merged from the AM support
// dump allow-list plus pagination cursors.
var safeKeys = map[string]bool{
	"tokenendpoint":               true,
	"tokenexchangesettings":       true,
	"tokenexpiresin":              true,
	"passwordpolicy":              true,
	"passwordsettings":            true,
	"passwordpolicies":            true,
	"secretexpirationsettings":    true,
	"accesstokenvalidityseconds":  true,
	"refreshtokenvalidityseconds": true,
	"idtokenvalidityseconds":      true,
	"publickey":                   true,
	"publickeys":                  true,
	"keyids":                      true,
	"keyid":                       true,
	"nexttoken":                   true,
	"pagetoken":                   true,
	"nextpagetoken":               true,
	"continuationtoken":           true,
	// gctl's own SEC-05 confirm token: an unkeyed digest of a plan, not a
	// credential. It must survive redaction of the error envelope details.
	"confirmtoken": true,
}

// passKeyRE is "pass" as the last word of a key: DB_PASS, db-pass, smtp.pass,
// dbPass (review V-05). It is matched on the raw key, so that "bypass" and
// "compass" stay visible.
var passKeyRE = regexp.MustCompile(`(?:(?i:(?:^|[_.-])pass(?:es)?)|[a-z0-9]Pass(?:es)?)$`)

// isSessionKey reports whether a key names a session (session, mcpSession,
// user_session). A string under it is a session id and is masked; an
// object under it is configuration (timeouts, flags) and is not (review
// V-05).
func isSessionKey(k string) bool {
	return strings.HasSuffix(NormalizeKey(k), "session")
}

// isAuthKey reports whether a key is "auth" or ends with it (auth,
// registryAuth). A string under it is masked only when it is a Basic
// credential (base64 of user:password, as in a Docker config); "oauth2" or
// "none" stay (review V-05).
func isAuthKey(k string) bool {
	return strings.HasSuffix(NormalizeKey(k), "auth")
}

// jwkPrivateMembers are masked only inside an object that has "kty".
var jwkPrivateMembers = map[string]bool{
	"d": true, "p": true, "q": true, "dp": true, "dq": true, "qi": true, "k": true,
}

// NormalizeKey lowercases a key and strips "-", "_" and ".".
func NormalizeKey(k string) string {
	k = strings.ToLower(k)

	return strings.NewReplacer("-", "", "_", "", ".", "").Replace(k)
}

// IsSecretKey reports whether a JSON key names a secret value.
func IsSecretKey(k string) bool {
	n := NormalizeKey(k)
	if n == "" || safeKeys[n] {
		return false
	}

	if exactSecretKeys[n] || passKeyRE.MatchString(k) {
		return true
	}

	// A secret noun followed by an encoding: hmacSecretBase64,
	// clientSecretB64 (WP9-R2-05).
	for _, enc := range []string{"base64", "b64"} {
		if base, ok := strings.CutSuffix(n, enc); ok && base != "" {
			n = base

			break
		}
	}

	for _, s := range secretSuffixes {
		if strings.HasSuffix(n, s) || strings.HasSuffix(n, s+"s") {
			return true
		}
	}

	return false
}

// isTokenCountKey reports whether a secret key is a plural "...tokens" key,
// whose numeric values are token counts (maxTokens, promptTokens …) on the
// LLM surfaces, not credentials. Strings, objects and arrays under such a key
// are still masked.
func isTokenCountKey(k string) bool {
	return strings.HasSuffix(NormalizeKey(k), "tokens")
}

// isHeaderMapKey reports whether a key holds a header map keyed by header
// name (headers, addHeaders, requestHeaders …).
func isHeaderMapKey(k string) bool {
	return strings.HasSuffix(NormalizeKey(k), "headers")
}

func isJWKPrivateMember(k string) bool {
	return jwkPrivateMembers[k]
}

// isKeyStoreKey reports whether a key holds a key store (keyStore,
// ssl.keystore, clientKeyStore). Its content is a PKCS12/JKS/PEM bundle that
// holds a private key (WP9-R1-02).
func isKeyStoreKey(k string) bool {
	return strings.HasSuffix(NormalizeKey(k), "keystore")
}

// keyStorePublicFields stay visible inside a key store: they say what it is
// and where it lives, never what it holds.
var keyStorePublicFields = map[string]bool{"type": true, "path": true, "certpath": true, "keypath": true}
