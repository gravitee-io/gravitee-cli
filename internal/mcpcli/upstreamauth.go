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

package mcpcli

import (
	"reflect"
	"slices"
	"sort"
	"strings"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

// upstreamAuthShape is what one upstream auth type takes: the keys it needs,
// the keys it may have, and which of them are secrets.
type upstreamAuthShape struct {
	required []string
	optional []string
	secrets  []string
}

// upstreamAuthShapes are the studio upstream auth types (spikes WP3-COMPL-3/4).
// AIM 4.14.3 stores a bearer without a token, an api-key without a key and a
// basic auth without a password (200), and answers 500 to an unknown type
// (spike WP3-COMPL-16, PG-WP3-8), so the CLI checks the shape itself.
var upstreamAuthShapes = map[string]upstreamAuthShape{
	"none":              {},
	"passthrough":       {},
	"bearer":            {required: []string{"token"}, secrets: []string{"token"}},
	"api-key":           {required: []string{"apiKey"}, optional: []string{"apiKeyHeader"}, secrets: []string{"apiKey"}},
	"basic":             {required: []string{"username", "password"}, secrets: []string{"password"}},
	"elicitation-oauth": {required: []string{"authorizeUrl", "tokenUrl", "clientId"}, optional: []string{"clientSecret", "scopes"}, secrets: []string{"clientSecret"}},
}

// UpstreamAuthHasSecret reports whether an upstream auth object carries a
// secret (a bearer token, an API key, a password, a client secret): the
// studio's API definition then holds a value gctl reads masked.
func UpstreamAuthHasSecret(auth map[string]any) bool {
	for _, k := range upstreamAuthShapes[Str(auth, "type")].secrets {
		if present(auth[k]) {
			return true
		}
	}

	return false
}

// UpstreamAuthTypes lists the upstream auth types a studio server takes.
func UpstreamAuthTypes() []string {
	out := make([]string, 0, len(upstreamAuthShapes))
	for t := range upstreamAuthShapes {
		out = append(out, t)
	}

	sort.Strings(out)

	return out
}

// CheckUpstreamAuth refuses (exit 2) an upstream auth object of an unknown
// type, one that lacks a key its type needs, or one with a key its type does
// not take (a misspelt key would be dropped or stored as is).
func CheckUpstreamAuth(auth map[string]any) error {
	typ := Str(auth, "type")

	shape, ok := upstreamAuthShapes[typ]
	if !ok {
		return clierr.Usage("unknown upstream auth type %q", clierr.Sanitize(typ)).
			WithHint("use one of " + strings.Join(UpstreamAuthTypes(), ", "))
	}

	for _, k := range shape.required {
		if !present(auth[k]) {
			return clierr.Usage("upstream auth type %s needs %s", typ, k).
				WithHint("the server would store it without " + k)
		}
	}

	for k, v := range auth {
		if k == "type" {
			continue
		}

		if !slices.Contains(shape.required, k) && !slices.Contains(shape.optional, k) {
			return clierr.Usage("upstream auth type %s takes no key %q", typ, clierr.Sanitize(k)).
				WithHint("keys of " + typ + ": " + strings.Join(append(slices.Clone(shape.required), shape.optional...), ", "))
		}

		if k == "scopes" {
			if err := checkScopes(v); err != nil {
				return err
			}
		} else if s, ok := v.(string); !ok || strings.TrimSpace(s) == "" {
			return clierr.Usage("upstream auth key %s must be a non-empty string", k)
		}
	}

	return nil
}

func checkScopes(v any) error {
	list, ok := v.([]any)
	if !ok {
		return clierr.Usage("upstream auth key scopes must be a list of strings")
	}

	for _, s := range list {
		if str, ok := s.(string); !ok || strings.TrimSpace(str) == "" {
			return clierr.Usage("upstream auth key scopes must be a list of non-empty strings")
		}
	}

	return nil
}

func present(v any) bool {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x) != ""
	case nil:
		return false
	default:
		return true
	}
}

// UpstreamAuthDiff compares an upstream auth object that was sent with the
// one a (redacted) read-back stores. It returns "" when the read-back shows
// it, else what differs: the type, a non-secret key (a masked value is not
// compared) or a secret key that is absent.
func UpstreamAuthDiff(sent, stored map[string]any) string {
	typ := Str(sent, "type")
	if got := AuthType(stored); got != typ {
		return "type " + got
	}

	shape := upstreamAuthShapes[typ]

	for k, v := range sent {
		if k == "type" {
			continue
		}

		got, ok := stored[k]

		switch {
		case slices.Contains(shape.secrets, k):
			if !ok || !present(got) {
				return "no " + k
			}
		case got == redact.Mask:
			continue
		case !reflect.DeepEqual(normalize(v), normalize(got)):
			return k
		}
	}

	return ""
}

// PatchDiff compares the keys of an object that was sent (one level: the
// keys of a patch section such as extensions or metadata) with a redacted
// read-back. It returns "" when every key reads back as sent, else the first
// key (sorted) that does not: a credential key must be present (its value is
// masked), a masked value is not compared, any other value must be equal.
func PatchDiff(sent, stored map[string]any) string {
	keys := make([]string, 0, len(sent))
	for k := range sent {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	for _, k := range keys {
		got, ok := stored[k]

		switch {
		case redact.IsSecretKey(k) || extraSecretKeys[redact.NormalizeKey(k)]:
			if present(sent[k]) && (!ok || !present(got)) {
				return k
			}
		case got == redact.Mask:
			continue
		case !reflect.DeepEqual(normalize(sent[k]), normalize(got)):
			return k
		}
	}

	return ""
}

// normalize makes a decoded document and a Go literal comparable ([]string
// next to []any).
func normalize(v any) any {
	if list, ok := v.([]string); ok {
		out := make([]any, len(list))
		for i, s := range list {
			out[i] = s
		}

		return out
	}

	return v
}
