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

package aiop

import (
	"sort"
	"strconv"
	"strings"

	"gravitee.io/gctl/internal/clierr"
)

// SubsetDiff is Subset with the reasons: the dotted paths of the wanted
// keys the read-back does not hold (dropped) and of the values it holds
// differently (changed). Both are empty exactly when Subset is true.
func SubsetDiff(want, got any) (dropped, changed []string) {
	diffInto(Normal(want), Normal(got), "", &dropped, &changed)
	sort.Strings(dropped)
	sort.Strings(changed)

	return dropped, changed
}

func diffInto(want, got any, path string, dropped, changed *[]string) {
	w, isMap := want.(map[string]any)
	if !isMap {
		if !subset(want, got) {
			*changed = append(*changed, orRoot(path))
		}

		return
	}

	g, ok := got.(map[string]any)
	if !ok {
		*changed = append(*changed, orRoot(path))

		return
	}

	for k, v := range w {
		p := k
		if path != "" {
			p = path + "." + k
		}

		gv, present := g[k]
		if !present {
			*dropped = append(*dropped, p)

			continue
		}

		diffInto(v, gv, p, dropped, changed)
	}
}

func orRoot(path string) string {
	if path == "" {
		return "(the whole document)"
	}

	return path
}

// ReadbackDiff is the exit-6 error of a write that succeeded but whose
// read-back does not hold every field sent. It names the fields the server
// dropped (often keys the plugin's schema does not know) and the ones it
// changed; what is the object ("plan 3f…"), hint the next step.
func ReadbackDiff(what string, dropped, changed []string, hint string) error {
	var parts []string

	if len(dropped) > 0 {
		parts = append(parts, "the server dropped "+list(dropped))
	}

	if len(changed) > 0 {
		parts = append(parts, "it stores another value for "+list(changed))
	}

	return clierr.Conflict("read-back mismatch: %s was written but does not read back as sent: %s",
		clierr.Sanitize(what), strings.Join(parts, "; ")).
		WithHint(hint).
		WithDetails(map[string]any{"dropped": orEmpty(dropped), "changed": orEmpty(changed)})
}

// TechStoredDifferently is the technicalCode of a create that succeeded
// but whose read-back differs (FB-38): the object exists, so a retry of
// the create fails with "exists"; fix or delete it by its id instead.
const TechStoredDifferently = "gctl.created.storedDifferently"

// StatusStoredDifferently is the details.status of that error.
const StatusStoredDifferently = "created_stored_differently"

// CreatedDiffers turns the read-back error of a create into its own status
// (FB-38): still exit 6 (a read-back mismatch, house rule), but the message
// starts with "created", technicalCode is TechStoredDifferently, and the
// details carry the new object's id, created: true and the status, next to
// any dropped/changed paths. A non-clierr error is returned unchanged.
func CreatedDiffers(err error, kind, id string) error {
	ce, ok := clierr.As(err)
	if !ok || ce.Code != clierr.CodeConflict {
		return err
	}

	details := map[string]any{}
	if m, isMap := ce.Details.(map[string]any); isMap {
		for k, v := range m {
			details[k] = v
		}
	}

	details["id"], details["kind"], details["created"], details["status"] = id, kind, true, StatusStoredDifferently

	out := clierr.Conflict("created, but the server stored a different config (read-back mismatch): %s",
		strings.TrimPrefix(ce.Message, "read-back mismatch: ")).
		WithHint("the " + kind + " exists (id " + clierr.Sanitize(id) + "): do not retry the create; " + ce.Hint).
		WithDetails(details)
	out.TechnicalCode = TechStoredDifferently

	return out
}

func list(paths []string) string {
	const shown = 8

	out := make([]string, 0, shown)
	for i, p := range paths {
		if i == shown {
			out = append(out, "and "+strconv.Itoa(len(paths)-shown)+" more")

			break
		}

		out = append(out, clierr.Sanitize(p))
	}

	return strings.Join(out, ", ")
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}

	return s
}
