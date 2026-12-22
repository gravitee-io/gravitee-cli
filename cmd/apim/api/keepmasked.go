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
	"sort"
	"strconv"
	"strings"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

// targetKeys name where a value is sent: a stored secret is restored only
// when the object that holds it (or one of its two parents) keeps the same
// target, so an edited target never receives the old credential.
var targetKeys = map[string]bool{
	"target": true, "targeturl": true, "url": true, "uri": true, "endpoint": true, "host": true,
	"tokenendpoint": true, "issuer": true, "jwksurl": true,
}

// maxTargetDepth is how many enclosing objects are checked for a target.
const maxTargetDepth = 3

// keepMasked replaces every masked value of doc (a get saved from gctl's
// redacted output) with the value stored at the same place in current, the
// same API read now. List entries are matched by name when every entry has
// one, else by position when the lists have the same length. It returns the
// paths restored, sorted, and refuses (exit 2) a masked value it cannot
// place, a masked map key, or one whose target changed.
func keepMasked(doc, current map[string]any) ([]string, error) {
	k := &keeper{}
	k.walk(doc, current, "", nil)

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

type pair struct{ doc, cur map[string]any }

type keeper struct {
	restored, refused []string
}

func (k *keeper) walk(doc, cur any, path string, parents []pair) {
	switch d := doc.(type) {
	case map[string]any:
		c, _ := cur.(map[string]any)
		parents = append(parents, pair{d, c})

		for key, child := range d {
			p := path + "/" + key
			if redact.ContainsMask(key) {
				k.refused = append(k.refused, p)

				continue
			}

			var cc any
			if c != nil {
				cc = c[key]
			}

			if s, ok := child.(string); ok && redact.ContainsMask(s) {
				k.restore(d, key, cc, c != nil && hasKey(c, key), p, parents)

				continue
			}

			k.walk(child, cc, p, parents)
		}
	case []any:
		c, _ := cur.([]any)
		matched := matchList(d, c)

		for i, child := range d {
			p := path + "/" + strconv.Itoa(i)

			if s, ok := child.(string); ok && redact.ContainsMask(s) {
				k.refused = append(k.refused, p)

				continue
			}

			k.walk(child, matched[i], p, parents)
		}
	}
}

// restore puts the stored value back, when there is one and no enclosing
// target changed.
func (k *keeper) restore(m map[string]any, key string, stored any, present bool, path string, parents []pair) {
	if s, isStr := stored.(string); !present || stored == nil || (isStr && redact.ContainsMask(s)) || targetChanged(parents) {
		k.refused = append(k.refused, path)

		return
	}

	m[key] = stored
	k.restored = append(k.restored, path)
}

func targetChanged(parents []pair) bool {
	for i := len(parents) - 1; i >= 0 && i >= len(parents)-maxTargetDepth; i-- {
		p := parents[i]
		if p.cur == nil {
			return true
		}

		for key, v := range p.doc {
			if targetKeys[redact.NormalizeKey(key)] {
				if s, ok := v.(string); ok && s != p.cur[key] {
					return true
				}
			}
		}
	}

	return false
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

func hasKey(m map[string]any, key string) bool {
	_, ok := m[key]

	return ok
}

func first(list []string, n int) []string {
	if len(list) > n {
		return list[:n]
	}

	return list
}
