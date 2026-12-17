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

package apply

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"gravitee.io/gctl/internal/redact"
)

// bulletMask is the literal the Automation API returns for a stored
// encrypted dictionary value (automation-core spec, EncryptableValue).
const bulletMask = "••••••••••••"

// Change is one field-level difference, by JSON pointer. From is the server
// value (absent: nil), To the manifest value. Secret paths are masked in
// output (see MaskChanges).
type Change struct {
	From any    `json:"from"`
	To   any    `json:"to"`
	Path string `json:"path"`
}

// Subset compares the manifest (desired) with the server state (current):
// only the fields present in the manifest are compared, so server-filled
// defaults never make a false diff (the `am domain apply` matches() rule,
// 01 §4.3). Lists are compared positionally. It returns nil when equal.
func Subset(desired, current any) []Change {
	var out []Change

	subset(desired, current, "", &out)

	return out
}

func subset(desired, current any, path string, out *[]Change) {
	if equalLeaf(desired, current) {
		return
	}

	switch d := desired.(type) {
	case map[string]any:
		c, ok := current.(map[string]any)
		if !ok {
			*out = append(*out, Change{Path: pathOrRoot(path), From: current, To: desired})

			return
		}

		for _, k := range sortedKeys(d) {
			subset(d[k], c[k], path+"/"+escapePointer(k), out)
		}
	case []any:
		c, ok := current.([]any)
		if !ok || len(c) != len(d) {
			*out = append(*out, Change{Path: pathOrRoot(path), From: current, To: desired})

			return
		}

		for i := range d {
			subset(d[i], c[i], path+"/"+itoa(i), out)
		}
	default:
		*out = append(*out, Change{Path: pathOrRoot(path), From: current, To: desired})
	}
}

func pathOrRoot(p string) string {
	if p == "" {
		return "/"
	}

	return p
}

// equalLeaf decides the cases that end the walk: a nil manifest value means
// "not managed here"; a masked server value cannot be compared and counts as
// equal (a secret change is not detectable by reading, as for `am domain
// apply`); an empty manifest value equals an absent server value.
func equalLeaf(desired, current any) bool {
	if desired == nil {
		return true
	}

	if s, ok := current.(string); ok && (s == redact.Mask || s == bulletMask) {
		return true
	}

	if current == nil {
		switch d := desired.(type) {
		case map[string]any:
			return len(d) == 0
		case []any:
			return len(d) == 0
		case string:
			return d == ""
		case bool:
			return !d
		}

		return false
	}

	switch d := desired.(type) {
	case map[string]any, []any:
		return false
	case float64:
		c, ok := current.(float64)

		return ok && c == d
	default:
		return fmt.Sprint(desired) == fmt.Sprint(current) && sameScalarType(desired, current)
	}
}

func sameScalarType(a, b any) bool {
	return fmt.Sprintf("%T", a) == fmt.Sprintf("%T", b)
}

// MaskChanges masks every change on a secret path (a segment that is a
// secret key) and redacts the remaining values, so a diff never prints a
// secret (06 §7.6, SEC-01).
func MaskChanges(changes []Change) []Change {
	out := make([]Change, 0, len(changes))

	for _, c := range changes {
		if secretPath(c.Path) {
			c.From, c.To = maskIfSet(c.From), maskIfSet(c.To)
		} else {
			c.From, c.To = maskKnown(redact.Value(c.From)), maskKnown(redact.Value(c.To))
		}

		out = append(out, c)
	}

	return out
}

// maskKnown masks a value that holds a registered secret anywhere (a
// valueFrom file or env value, or a ref that read a secret), whatever path
// it is written to (review SR-WP6-06, SR-WP6-07).
func maskKnown(v any) any {
	if v == nil {
		return nil
	}

	b, err := json.Marshal(v)
	if err != nil || !bytes.Equal(redact.ScrubKnown(b), b) {
		return redact.Mask
	}

	return v
}

func maskIfSet(v any) any {
	if v == nil {
		return nil
	}

	return redact.Mask
}

// manifestSecretKeys are manifest fields whose values are secrets though
// the generic deny-list does not name them: a Dictionary's
// encryptedProperties hold plaintext the server encrypts (automation spec).
var manifestSecretKeys = map[string]bool{"encryptedProperties": true}

func secretSegment(seg string) bool {
	return redact.IsSecretKey(seg) || manifestSecretKeys[seg]
}

func secretPath(p string) bool {
	// A catalog MCP server's HEADER auth holds the full header value
	// (aim automation spec, writeOnly).
	if strings.HasSuffix(p, "/auth/value") {
		return true
	}

	for _, seg := range strings.Split(strings.TrimPrefix(p, "/"), "/") {
		seg = strings.ReplaceAll(strings.ReplaceAll(seg, "~1", "/"), "~0", "~")
		if secretSegment(seg) {
			return true
		}
	}

	return false
}

// discriminators are keys that name a type or strategy, never a secret,
// even under a secret-keyed object.
var discriminators = map[string]bool{"type": true, "strategy": true, "headerName": true, "source": true}

// literalSecret reports whether the string at path (under key) is a secret.
func literalSecret(path, key string) bool {
	if discriminators[key] {
		return false
	}

	return secretSegment(key) || strings.Contains(path, "/encryptedProperties/") || strings.HasSuffix(path, "/auth/value")
}

// registerSecrets registers every literal secret of a resolved body with
// the known-secrets scrubber before any request (SEC-03, 06 §7.6): a value
// under a secret key at any depth, except references (secret://, EL).
func registerSecrets(v any, underSecret bool) {
	switch t := v.(type) {
	case map[string]any:
		header := t["type"] == "HEADER"

		for k, c := range t {
			if !discriminators[k] {
				registerSecrets(c, underSecret || secretSegment(k) || (header && k == "value"))
			}
		}
	case []any:
		for _, c := range t {
			registerSecrets(c, underSecret)
		}
	case string:
		if underSecret && !redact.IsReference(t) && t != redact.Mask && t != bulletMask {
			redact.RegisterKnown(t)
		}
	}
}
