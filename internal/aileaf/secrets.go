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
	"sort"
	"strconv"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

// MaskedPath returns the path ("configuration.tokenUrl", "routes[2].url") of
// the first string or map key in v that contains the redaction mask anywhere
// (redact.ContainsMask, SEC-02 §4: a partly masked value such as
// "https://********@host" or "Bearer ********" counts), or "" when none does.
// Map keys are visited in sorted order so the answer is stable. The path is
// built from key names only, never from a value, and is sanitised for a
// terminal.
func MaskedPath(v any) string {
	return findPath(v, "", redact.ContainsMask, redact.ContainsMask)
}

// findPath returns the sanitised path of the first map key for which
// keyHit is true, or of the first string for which strHit is true (nil:
// strings are not checked), walking maps in sorted key order.
func findPath(v any, at string, keyHit, strHit func(string) bool) string {
	switch n := v.(type) {
	case map[string]any:
		return findInMap(n, at, keyHit, strHit)
	case []any:
		for i, c := range n {
			if q := findPath(c, at+"["+strconv.Itoa(i)+"]", keyHit, strHit); q != "" {
				return q
			}
		}
	case string:
		if strHit != nil && strHit(n) {
			if at == "" {
				return "(value)"
			}

			return clierr.Sanitize(at)
		}
	}

	return ""
}

func findInMap(m map[string]any, at string, keyHit, strHit func(string) bool) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	for _, k := range keys {
		p := k
		if at != "" {
			p = at + "." + k
		}

		if keyHit(k) {
			return clierr.Sanitize(p)
		}

		if q := findPath(m[k], p, keyHit, strHit); q != "" {
			return q
		}
	}

	return ""
}

// MaskedValueError is the exit-2 refusal of a write whose body holds a
// masked value: sending it would overwrite the real stored value with the
// mask (SEC-02 §4). Nothing has been sent.
func MaskedValueError(path, hint string) *clierr.Error {
	return clierr.Usage("the request would write a masked value (%s) at %s: it would overwrite the real value; nothing was sent",
		redact.Mask, path).WithHint(hint)
}

// jwkPrivateMembers are the private members of a JSON Web Key (RFC 7518
// §6.2.2, §6.3.2, §6.4.1), the same list internal/redact masks inside an
// object that has "kty".
var jwkPrivateMembers = map[string]bool{
	"d": true, "p": true, "q": true, "dp": true, "dq": true, "qi": true, "k": true,
}

// JWKPrivateMemberPath returns the path of the first private member of a
// JSON Web Key (an object with "kty") in v at any depth, or "" when there
// is none. Like MaskedPath it names keys only, sanitised.
func JWKPrivateMemberPath(v any) string {
	return jwkPrivatePath(v, "")
}

func jwkPrivatePath(v any, at string) string {
	switch n := v.(type) {
	case map[string]any:
		return jwkPrivateInMap(n, at)
	case []any:
		for i, c := range n {
			if q := jwkPrivatePath(c, at+"["+strconv.Itoa(i)+"]"); q != "" {
				return q
			}
		}
	}

	return ""
}

func jwkPrivateInMap(m map[string]any, at string) string {
	_, isJWK := m["kty"]

	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	for _, k := range keys {
		p := k
		if at != "" {
			p = at + "." + k
		}

		if isJWK && jwkPrivateMembers[k] {
			return clierr.Sanitize(p)
		}

		if q := jwkPrivatePath(m[k], p); q != "" {
			return q
		}
	}

	return ""
}

// RegisterSecrets registers with the known-secrets scrubber (SEC-03) every
// string in v, at any depth, that sits under a secret key (redact.IsSecretKey)
// or under a private member of a JSON Web Key (an object with "kty"), or,
// when all is true, every string in v. It returns the number registered.
func RegisterSecrets(v any, all bool) int {
	n := 0

	switch t := v.(type) {
	case map[string]any:
		_, isJWK := t["kty"]

		for k, c := range t {
			n += RegisterSecrets(c, all || redact.IsSecretKey(k) || (isJWK && jwkPrivateMembers[k]))
		}
	case []any:
		for _, c := range t {
			n += RegisterSecrets(c, all)
		}
	case string:
		if all && t != "" {
			aicmd.RegisterSecret(t)

			n++
		}
	}

	return n
}

// SecretKeyPath returns the path of the first secret-keyed field
// (redact.IsSecretKey) in v at any depth, or "" when there is none. Like
// MaskedPath it names keys only, sanitised.
func SecretKeyPath(v any) string {
	return findPath(v, "", redact.IsSecretKey, nil)
}
