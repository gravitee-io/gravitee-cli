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

package api

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

// targetKeys name where a value is sent.
var targetKeys = map[string]bool{
	"target": true, "targeturl": true, "url": true, "uri": true, "endpoint": true, "host": true,
	"tokenendpoint": true, "issuer": true, "jwksurl": true, "bootstrapservers": true, "servers": true,
	"hosts": true, "trustall": true, "hostnameverifier": true,
}

// routeSubtrees name objects whose every value decides where, or over what
// connection, a value is sent (an upstream proxy, TLS settings).
var routeSubtrees = map[string]bool{"proxy": true, "ssl": true, "truststore": true, "keystore": true}

// endpointConfig is the path of an endpoint's configuration, all of which
// decides where its requests go.
var endpointConfig = regexp.MustCompile(`^/endpointGroups/[^/]+/endpoints/[^/]+/configuration(/|$)`)

// resourceConfig is the path of a resource's configuration (an OAuth2
// server, a cache, an LDAP or Redis connection): its server URLs sit next
// to the secrets sent to them, under names no list can enumerate, so all of
// it counts as routing.
var resourceConfig = regexp.MustCompile(`^/resources/[^/]+/configuration(/|$)`)

// routeSuffixes catch target keys by the end of their name
// (authorizationServerUrl, introspectionEndpoint, serverHost).
var routeSuffixes = []string{"url", "uri", "endpoint", "host", "hosts", "server", "servers"}

// isRouteKey reports whether a normalized key, or the object it names at
// path, decides where a value is sent.
func isRouteKey(n, path string) bool {
	if targetKeys[n] || routeSubtrees[n] || endpointConfig.MatchString(path) || resourceConfig.MatchString(path) {
		return true
	}

	for _, s := range routeSuffixes {
		if strings.HasSuffix(n, s) {
			return true
		}
	}

	return false
}

// pointerEscape escapes a list entry name for a path segment.
var pointerEscape = strings.NewReplacer("~", "~0", "/", "~1")

// keepMasked replaces every masked value of doc (a get saved from gctl's
// redacted output) with the value stored at the same place in current, the
// same API read now. List entries are matched by name when every entry has
// one, else by position when the lengths are equal. It returns the paths
// restored, sorted, and refuses (exit 2) when anything anywhere in the API
// that decides where a value is sent (a target or URL, an endpoint's
// configuration, an upstream proxy, TLS settings) differs from the stored
// API, since a stored secret would then go to the new place; and a masked
// value it cannot place, a masked map key, or a partly masked string whose
// unmasked text was edited.
func keepMasked(doc, current map[string]any) ([]string, error) {
	shown, err := printedCopy(current)
	if err != nil {
		return nil, err
	}

	if p, changed := routeChange(doc, current, shown); changed {
		return nil, clierr.Usage("the input holds masked values and changes where the API sends requests (first at "+
			"%s): a stored secret is not sent to a new place; nothing was sent", clierr.Sanitize(p)).
			WithHint("put the real values back (or a secret:// or EL reference) in the edited file, or make the " +
				"routing change on its own first")
	}

	k := &keeper{}
	k.walk(doc, current, shown, "")

	if len(k.refused) > 0 {
		sort.Strings(k.refused)

		return nil, clierr.Usage("the input holds %d masked value(s) that cannot be restored from the stored API (%s): "+
			"nothing was sent", len(k.refused), clierr.Sanitize(strings.Join(first(k.refused, 5), ", "))).
			WithHint("put the real values back (or a secret:// or EL reference), or save the API with " +
				"'gctl apim api export <id> -f <file>'")
	}

	sort.Strings(k.restored)

	return k.restored, nil
}

// printedCopy is a copy of the stored API as gctl prints it (redacted).
func printedCopy(current map[string]any) (map[string]any, error) {
	raw, err := json.Marshal(current)
	if err == nil {
		raw, err = redact.JSON(raw)
	}

	var shown map[string]any
	if err == nil {
		err = json.Unmarshal(raw, &shown)
	}

	if err != nil {
		return nil, fmt.Errorf("failed to read the stored API: %w", err)
	}

	return shown, nil
}

// routeChange returns the first path (sorted) of a routing value of doc that
// the stored API (current, or shown: as gctl prints it) does not hold at the
// same path with the same value: a masked URL whose host was edited is a
// change too. List entries are keyed by name when every entry has a
// distinct one (so a reorder is not a change), else by position.
func routeChange(doc, current, shown map[string]any) (string, bool) {
	want, stored, printed := map[string]any{}, map[string]any{}, map[string]any{}
	routes(doc, "", false, want)
	routes(current, "", false, stored)
	routes(shown, "", false, printed)

	paths := make([]string, 0, len(want))
	for p := range want {
		paths = append(paths, p)
	}

	sort.Strings(paths)

	for _, p := range paths {
		if !holds(stored, p, want[p]) && !holds(printed, p, want[p]) {
			return p, true
		}
	}

	return "", false
}

func holds(m map[string]any, path string, v any) bool {
	got, ok := m[path]

	return ok && reflect.DeepEqual(got, v)
}

// routes collects, by path, every leaf value at or under a routing key.
func routes(v any, path string, in bool, out map[string]any) {
	switch t := v.(type) {
	case map[string]any:
		for key, c := range t {
			n := redact.NormalizeKey(key)
			p := path + "/" + key
			routes(c, p, in || isRouteKey(n, p), out)
		}
	case []any:
		named, byName := names(t)

		for i, c := range t {
			seg := strconv.Itoa(i)
			if byName {
				seg = "[" + pointerEscape.Replace(named[i]) + "]"
			}

			routes(c, path+"/"+seg, in, out)
		}
	default:
		if in {
			out[path] = t
		}
	}
}

type keeper struct {
	restored, refused []string
}

// walk restores the masked values of doc from cur, the stored API at the
// same place; shown is cur as gctl prints it.
func (k *keeper) walk(doc, cur, shown any, path string) {
	switch d := doc.(type) {
	case map[string]any:
		c, _ := cur.(map[string]any)
		sh, _ := shown.(map[string]any)

		for key, child := range d {
			p := path + "/" + key
			if redact.ContainsMask(key) {
				k.refused = append(k.refused, p)

				continue
			}

			if s, ok := child.(string); ok && redact.ContainsMask(s) {
				k.restore(d, c, sh, key, s, p)

				continue
			}

			k.walk(child, c[key], sh[key], p)
		}
	case []any:
		c, _ := cur.([]any)
		sh, _ := shown.([]any)
		matched, matchedShown := matchList(d, c), matchList(d, sh)

		for i, child := range d {
			p := path + "/" + strconv.Itoa(i)

			if s, ok := child.(string); ok && redact.ContainsMask(s) {
				k.refused = append(k.refused, p)

				continue
			}

			k.walk(child, matched[i], matchedShown[i], p)
		}
	}
}

// restore puts the stored value of key back in m, when the stored object
// cur has one that is not itself masked, and the masked text is the whole
// mask or what gctl prints for the stored value (a partly masked string
// whose clear part was edited would lose the edit).
func (k *keeper) restore(m, cur, shown map[string]any, key, masked, path string) {
	if !restorable(cur, shown, key, masked) {
		k.refused = append(k.refused, path)

		return
	}

	m[key] = cur[key]
	k.restored = append(k.restored, path)
}

func restorable(cur, shown map[string]any, key, masked string) bool {
	stored, present := cur[key]
	if !present || stored == nil {
		return false
	}

	s, isStr := stored.(string)
	if !isStr {
		return masked == redact.Mask
	}

	return !redact.ContainsMask(s) && (masked == redact.Mask || masked == shown[key])
}

// matchList returns, for each entry of doc, the entry of cur it updates
// (nil when none): by name when every entry of both lists has a distinct
// name, else by position when the lengths are equal.
func matchList(doc, cur []any) []any {
	out := make([]any, len(doc))

	if docNames, ok := names(doc); ok {
		if curNames, ok := names(cur); ok {
			byName := map[string]any{}
			for i, n := range curNames {
				byName[n] = cur[i]
			}

			for i, n := range docNames {
				out[i] = byName[n]
			}

			return out
		}
	}

	if len(doc) == len(cur) {
		copy(out, cur)
	}

	return out
}

// names returns the "name" of every entry, ok only when each entry is an
// object with a distinct, non-empty name.
func names(list []any) ([]string, bool) {
	out := make([]string, 0, len(list))
	seen := map[string]bool{}

	for _, e := range list {
		m, _ := e.(map[string]any)
		n, _ := m["name"].(string)

		if n == "" || seen[n] {
			return nil, false
		}

		seen[n] = true
		out = append(out, n)
	}

	return out, len(out) > 0
}

func first(list []string, n int) []string {
	if len(list) > n {
		return list[:n]
	}

	return list
}
