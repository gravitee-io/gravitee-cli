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

package observe

import (
	"regexp"
	"slices"
	"strings"

	"gravitee.io/gctl/cmd/ai/observe/leaf"
	"gravitee.io/gctl/internal/clierr"
)

// dashboardCreated are the fields a dashboard create sends and reads back.
var dashboardCreated = append([]string{"module"}, dashboardWritable...)

// moduleRE is the server's rule for a dashboard module (a 400 otherwise,
// spike WP12-R2S5).
var moduleRE = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

// checkModule refuses, before any request, a module the server rejects.
func checkModule(v any) error {
	m, _ := v.(string)
	if moduleRE.MatchString(m) {
		return nil
	}

	return clierr.Usage("invalid dashboard module %q: 1 to 64 lowercase letters, digits or hyphens", clierr.Sanitize(m)).
		WithHint("the AIM dashboards use the module aim")
}

// dashboardDiff returns the keys whose value read back (data, a GET) is not
// the intended one. The server's defaults count as equal (spike WP12-R2S5):
// a filter without "editable" is stored with editable false, an absent or
// null description reads back absent, absent filters/widgets read back
// empty or null.
func dashboardDiff(data []byte, want map[string]any, keys ...string) []string {
	got := leaf.Observed(data, keys...)

	var diff []string

	for _, k := range keys {
		if !leaf.Same(dashboardField(k, want[k]), dashboardField(k, got[k])) {
			diff = append(diff, k)
		}
	}

	return diff
}

// dashboardField is a field value with the server's defaults applied.
func dashboardField(key string, v any) any {
	switch key {
	case "description":
		if v == nil {
			return ""
		}
	case "widgets":
		if v == nil {
			return []any{}
		}
	case "filters":
		list, ok := v.([]any)
		if v != nil && !ok {
			return v
		}

		out := make([]any, 0, len(list))

		for _, it := range list {
			if f, ok := it.(map[string]any); ok {
				if _, set := f["editable"]; !set {
					f = leaf.Merge(f, map[string]any{"editable": false})
				}

				it = f
			}

			out = append(out, it)
		}

		return out
	}

	return v
}

// takenDashboard is nil when the dashboard read (data) already holds every
// field of the create body, else a conflict (exit 6) naming the fields.
func takenDashboard(id string, data []byte, body map[string]any) error {
	diff := dashboardDiff(data, body, dashboardCreated...)
	if len(diff) == 0 {
		return nil
	}

	details := map[string]any{"id": id, "differs": diff}

	if slices.Contains(diff, "title") || slices.Contains(diff, "module") {
		return clierr.Conflict("a dashboard with id %s already exists with another title or module", clierr.Sanitize(id)).
			WithDetails(details).
			WithHint("choose another id, or delete the existing dashboard first")
	}

	return clierr.Conflict("a dashboard with id %s already exists with other values: %s", clierr.Sanitize(id), strings.Join(diff, ", ")).
		WithDetails(details).
		WithHint("gctl ai observe dashboard update " + clierr.Sanitize(id) + " -f <file> changes it")
}

// readBackDiffers is the exit 6 of a write whose read-back is not the
// intended state.
func readBackDiffers(diff []string) error {
	return clierr.Conflict("the read-back differs from the intended state: %s", strings.Join(diff, ", ")).
		WithHint("re-read the object; another writer may have changed it")
}
