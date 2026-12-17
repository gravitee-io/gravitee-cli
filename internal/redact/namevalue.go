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

// Name/value rule (SEC-02 §2): any object with both "name" and "value", at any
// depth (headers[], addHeaders[], properties[] …), has its value masked when
// the name looks like a credential-bearing header or property. An object
// with "key" and "value" (APIM v4 API properties: key/value/encrypted) is
// treated the same way, "key" being the name (review SR2-07). A name that the
// key rule treats as secret (password, db.password, pwd, credentials,
// DB_PASSWORD …) is secret here too (review F1). A JSON Patch operation
// (RFC 6902: "op", "path", "value"), as audit logs store them, counts too
// when the last segment of its path names a secret ("/proxy/password").
// A headerName/headerValue pair (a stored header credential) is a name/value
// pair too (WP9-R1-06). A name with "auth" as a word (X-Authorization-Extra)
// counts too (shapes.go, WP9-R3-02).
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
// the name/value regex, or the key rule (IsSecretKey).
func IsSecretName(name string) bool {
	return secretNameRE.MatchString(name) || IsSecretKey(name)
}
