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

// Shape rule: a value whose key name is not secret by itself, but whose
// sibling fields make it one. These shapes were first masked only by the
// gctl-ro printer; they apply at ingress for every response now
// (WP9-R3-02), and the gctl-ro printer keeps its copy as a second layer.
//
//   - the "content" of an object whose "type" is a binary keystore format
//     (PKCS12, JKS …) or whose "name" is a keystore or key file (x.p12,
//     x.jks, x.pem, x.key), as in an AM certificate or a trust store;
//   - the "value" of an encrypted property ({key, value, encrypted: true});
//   - the "resolverParameter" of a JWT configuration whose "signature" is
//     HMAC*: it is the shared secret, not a public key or a JWKS URL.
//
// Keys ending in storepass or keypass (keystore passwords) are in the key
// rule (secretSuffixes), and a name/value pair named with "auth" as a word
// (X-Authorization-Extra) in the name/value rule (authNameRE).

// shape reports, for one object, the normalised child keys the shape rule
// masks; nil when none applies.
func shape(m map[string]any) map[string]bool {
	var keys map[string]bool

	add := func(k string) {
		if keys == nil {
			keys = map[string]bool{}
		}

		keys[k] = true
	}

	name, _ := m["name"].(string)
	if isKeystoreType(m["type"]) || keystoreFileRE.MatchString(name) {
		add("content")
	}

	if enc, _ := m["encrypted"].(bool); enc {
		add("value")
	}

	if s, _ := m["signature"].(string); strings.HasPrefix(strings.ToUpper(s), "HMAC") {
		add("resolverparameter")
	}

	return keys
}

// keystoreFileRE matches the file name of a stored keystore or private key
// (AM certificate configuration: {"name": "x.p12", "content": "<base64>"}).
var keystoreFileRE = regexp.MustCompile(`(?i)\.(p12|pfx|jks|jceks|keystore|pem|key)$`)

// keystoreTypes are the binary keystore formats: their "content" holds a
// private key or a password-protected store. A PEM trust store's content is
// a public certificate and stays.
var keystoreTypes = map[string]bool{"pkcs12": true, "p12": true, "pfx": true, "jks": true, "jceks": true}

func isKeystoreType(v any) bool {
	s, _ := v.(string)

	return keystoreTypes[strings.ToLower(s)]
}

// authNameRE is a header or property name with "auth" as a word of its own
// (X-Custom-Auth, upstream_auth, X-Authorization-Extra), which secretNameRE
// misses. "Author" and "Authority" stay visible.
var authNameRE = regexp.MustCompile(`(?i)(?:^|[-_.\s:])(?:auth|authorization|authentication)(?:[-_.\s]|$)|[a-z]Auth(?:[-_.]|$)`)
