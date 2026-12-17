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

package main

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

var slugCleanRE = regexp.MustCompile(`[^a-z0-9]+`)

// assignIDs gives every block a stable id: product-version-kind-pageslug,
// plus -N when a page holds several blocks of that kind. The page slug is
// the shortest path suffix that is unique for the product and kind across
// every version, so the same page has the same slug in 4.14 and 4.15 and an
// upgrade is a re-diff against the id with the new version.
func assignIDs(all []*found) {
	slugs := pageSlugs(all)
	counts := map[string]int{}
	seen := map[string]int{}

	for _, f := range all {
		counts[groupKey(f)]++
	}

	for _, f := range all {
		t := &f.tpl
		id := fmt.Sprintf("%s-%s-%s-%s", t.Product, t.Version, t.Kind, slugs[t.Product+"|"+t.Kind+"|"+f.pageKey])

		if counts[groupKey(f)] > 1 {
			seen[groupKey(f)]++
			id = fmt.Sprintf("%s-%d", id, seen[groupKey(f)])
		}

		t.ID, t.File = id, "templates/"+id+".txt"
	}

	sort.SliceStable(all, func(i, j int) bool { return all[i].tpl.ID < all[j].tpl.ID })
}

func groupKey(f *found) string {
	return f.tpl.Product + "|" + f.tpl.Version + "|" + f.tpl.Kind + "|" + f.pageKey
}

func pageSlugs(all []*found) map[string]string {
	depth := map[string]int{}

	for _, f := range all {
		depth[f.tpl.Product+"|"+f.tpl.Kind+"|"+f.pageKey] = 1
	}

	for range 10 {
		bySlug := map[string][]string{}

		for k, d := range depth {
			product, kind, page := splitKey(k)
			s := product + "|" + kind + "|" + slugOf(page, d)
			bySlug[s] = append(bySlug[s], k)
		}

		clash := false

		for _, keys := range bySlug {
			if len(keys) > 1 {
				clash = true

				for _, k := range keys {
					depth[k]++
				}
			}
		}

		if !clash {
			break
		}
	}

	out := map[string]string{}

	for k, d := range depth {
		_, _, page := splitKey(k)
		out[k] = slugOf(page, d)
	}

	return out
}

func splitKey(k string) (string, string, string) {
	parts := strings.SplitN(k, "|", 3)

	return parts[0], parts[1], parts[2]
}

// slugOf joins the last depth path segments of a page (README dropped).
func slugOf(page string, depth int) string {
	segs := strings.Split(strings.TrimSuffix(page, ".md"), "/")
	if len(segs) > 1 && segs[len(segs)-1] == "README" {
		segs = segs[:len(segs)-1]
	}

	if depth > len(segs) {
		depth = len(segs)
	}

	s := strings.ToLower(strings.Join(segs[len(segs)-depth:], "-"))

	return strings.Trim(slugCleanRE.ReplaceAllString(s, "-"), "-")
}
