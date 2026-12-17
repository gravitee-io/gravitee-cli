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

// Name/value rule (SEC-): any object with both "name" and "value", at any
// depth (headers[], addHeaders[], properties[] …), has its value masked when
// the name looks like a credential-bearing header or property. An object with
// "key" and "value" (APIM v4 API properties: key/value/encrypted) is treated
// the same way, "key" being the name. A name that the key rule
// treats as secret (password, db.password, pwd, credentials, DB_PASSWORD …) is
// secret here too. A JSON Patch operation (RFC 6902: "op", "path",
// "value"), as audit logs store them, counts too when the last segment of its
// path names a secret ("/proxy/password"). A headerName/headerValue pair (a
// stored header credential) is a name/value pair too. A name with "auth" as a
// word (X-Authorization-Extra) counts too (shapes.go).
var secretNameRE = regexp.MustCompile(
	`(?i)^(authorization|proxy-authorization|cookie|set-cookie|x-api-key|api-key|x-goog-api-key|` +
		`ocp-apim-subscription-key|x-auth-token|x-auth|` +
		`.*(token|secret|key|signature|session|password|passwd|pwd|passphrase|credential).*|.*auth)$`)

func isSecretNameValue(m map[string]any) bool {
	var name, key, path any

	hasValue, hasOp := false, false

	for k, v := range m {
		switch NormalizeKey(k) {
		case "name", "headername":
			name = v
		case "key":
			key = v
		case "value", "headervalue":
			hasValue = true
		case "op":
			hasOp = true
		case "path":
			path = v
		}
	}

	if !hasValue {
		return false
	}

	if p, ok := path.(string); ok && hasOp && strings.HasPrefix(p, "/") {
		last := p[strings.LastIndex(p, "/")+1:]
		if IsSecretKey(strings.NewReplacer("~1", "/", "~0", "~").Replace(last)) {
			return true
		}
	}

	for _, n := range []any{name, key} {
		if s, ok := n.(string); ok && (IsSecretName(s) || authNameRE.MatchString(s)) {
			return true
		}
	}

	return false
}

// IsSecretName reports whether a header or property name is credential-bearing:
// the name/value regex, or the key rule (IsSecretKey). A name that ends in
// an identifier "key" (identifierKeySuffixes: retrieval_context_key,
// X-Cache-Key, key_id) is secret only when the rest of it is. The rule
// covers every caller: name/value and key/value parameters, header maps,
// schema parameters and JSON Patch operations.
func IsSecretName(name string) bool {
	if IsSecretKey(name) {
		return true
	}

	if !secretNameRE.MatchString(name) {
		return false
	}

	n := NormalizeKey(name)

	for _, s := range identifierKeySuffixes {
		if rest, ok := strings.CutSuffix(n, s); ok {
			return rest != "" && secretNameRE.MatchString(rest)
		}
	}

	return true
}

// identifierKeySuffixes end a name whose "key" identifies something rather
// than authenticates: a cache key, the semantic cache's
// retrieval_context_key, a routing, partition or sort key, a foreign key,
// an idempotency key, a key id, name or type. A primary key is not one (an
// Azure-style subscription key pair is primaryKey and secondaryKey), nor is
// any other context key (an encryption context key).
var identifierKeySuffixes = []string{
	"retrievalcontextkey", "cachekey", "routingkey", "partitionkey", "sortkey", "foreignkey",
	"idempotencykey", "keyid", "keyname", "keytype",
}
