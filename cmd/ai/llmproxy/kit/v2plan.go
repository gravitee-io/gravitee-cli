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

package kit

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/redact"
)

// V2PlanPath is the display path of a management v2 plan.
func V2PlanPath(apiID, planID string) string { return "{V2}/apis/" + apiID + "/plans/" + planID }

// V2Plans lists the plans of an API that are not CLOSED through management
// v2 (the server lists only some statuses by default; unredacted:
// for comparisons and write-backs only, never printed as is).
func V2Plans(f *factory.Factory, apiID string) ([]map[string]any, error) {
	res, err := f.APIM().ListPlans(apiID, apim.ListPlansParams{Page: 1, PerPage: 100, Status: "STAGING,PUBLISHED,DEPRECATED"})
	if err != nil {
		return nil, err
	}

	out := make([]map[string]any, 0, len(res.Data))

	for _, raw := range res.Data {
		m, err := Object(raw)
		if err != nil {
			return nil, err
		}

		out = append(out, m)
	}

	return out, nil
}

// V2PlanByName returns the plan of that name that is not CLOSED, or nil.
func V2PlanByName(plans []map[string]any, name string) map[string]any {
	for _, p := range plans {
		if Str(p, "name") == name && Str(p, "status") != "CLOSED" {
			return p
		}
	}

	return nil
}

// UpdateV2Plan reads a plan through management v2, lets mutate change it,
// sends it back (PUT, the whole plan as read) and returns the plan read
// again. The plan is read unredacted, so a stored secret goes back as it is.
func UpdateV2Plan(f *factory.Factory, apiID, planID string, mutate func(plan map[string]any)) (map[string]any, error) {
	raw, err := f.APIM().GetPlan(apiID, planID)
	if err != nil {
		return nil, err
	}

	plan, err := Object(raw)
	if err != nil {
		return nil, err
	}

	mutate(plan)

	body, err := json.Marshal(plan)
	if err != nil {
		return nil, fmt.Errorf("failed to encode the plan: %w", err)
	}

	if _, err = f.APIM().UpdatePlan(apiID, planID, body); err != nil {
		return nil, err
	}

	if raw, err = f.APIM().GetPlan(apiID, planID); err != nil {
		return nil, err
	}

	return Object(raw)
}

// RepairV2Plan sets the dotted paths of a plan to their values in want
// through a management v2 PUT, and checks them on the v2 read. It returns
// the paths that read back and the paths that do not (all of them when the
// PUT fails). A value that holds the redaction mask (a redacted read pasted
// back) is refused before any call: exit 2 (see RepairRefused), nothing is
// sent, so the mask is never stored as a key.
func RepairV2Plan(f *factory.Factory, apiID, planID string, want map[string]any, paths []string) (fixed, missing []string, err error) {
	if masked := maskedAt(want, paths); len(masked) > 0 {
		return nil, paths, clierr.Usage("the management v2 repair of plan %s would send the masked value %s at %s: "+
			"nothing was sent to management v2", clierr.Sanitize(planID), redact.Mask, strings.Join(masked, ", ")).
			WithHint("pass the real value in the request (gctl prints secrets masked), or set it with 'gctl apim plan update'").
			WithCause(errMaskedRepair)
	}

	got, err := UpdateV2Plan(f, apiID, planID, func(plan map[string]any) {
		for _, p := range paths {
			if v, ok := Lookup(want, p); ok {
				setPath(plan, p, v)
			}
		}
	})
	if err != nil {
		return nil, paths, err
	}

	for _, p := range paths {
		w, _ := Lookup(want, p)
		if g, ok := Lookup(got, p); ok && Equal(w, g) {
			fixed = append(fixed, p)
		} else {
			missing = append(missing, p)
		}
	}

	return fixed, missing, nil
}

// maskedAt lists the dotted paths of want whose value holds the redaction
// mask, at any depth.
func maskedAt(want map[string]any, paths []string) []string {
	var out []string

	for _, p := range paths {
		if v, ok := Lookup(want, p); ok && len(redact.MaskedPaths(v)) > 0 {
			out = append(out, clierr.Sanitize(p))
		}
	}

	return out
}

// errMaskedRepair marks RepairV2Plan's refusal of a masked value.
var errMaskedRepair = errors.New("masked value in a plan repair")

// RepairRefused reports whether a RepairV2Plan error is its refusal of a
// masked value (exit 2, nothing sent): the caller returns it as is rather
// than as a read-back mismatch.
func RepairRefused(err error) bool {
	return errors.Is(err, errMaskedRepair)
}

// Lookup reads a dotted path of a JSON object.
func Lookup(m map[string]any, path string) (any, bool) {
	var cur any = m

	for _, k := range strings.Split(path, ".") {
		o, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}

		if cur, ok = o[k]; !ok {
			return nil, false
		}
	}

	return cur, true
}

// setPath writes a dotted path of a JSON object, creating the objects on
// the way.
func setPath(m map[string]any, path string, v any) {
	keys := strings.Split(path, ".")
	cur := m

	for _, k := range keys[:len(keys)-1] {
		next, ok := cur[k].(map[string]any)
		if !ok {
			next = map[string]any{}
			cur[k] = next
		}

		cur = next
	}

	cur[keys[len(keys)-1]] = v
}

// ApplySection writes want to a section unless it is already stored, and
// reads it back: it reports whether it wrote, and exit 6 when the read-back
// does not hold the request.
func ApplySection(sec Section, want any) (bool, error) {
	_, before, err := readSection(sec)
	if err != nil {
		return false, err
	}

	if sec.Complete != nil {
		want = sec.Complete(before, want)
	}

	if SameAs(want, before, sec.ServerKeys) {
		return false, nil
	}

	if _, err = sec.Write(want); err != nil {
		return true, err
	}

	_, after, err := readSection(sec)
	if err != nil {
		return true, err
	}

	if !ReadBackHolds(want, after) {
		return true, ReadBackMismatch("the " + sec.Name + " section read back differs from the request")
	}

	return true, nil
}

// NotStored is the exit-6 error of a write that succeeded on its main
// route but left parts of the request unstored: what names the write
// ("MCP proxy <id> was reimported"), id the object, parts the parts not
// stored; details carry the id and the parts.
func NotStored(what, id string, parts []string, cause error, hint string) *clierr.Error {
	msg := fmt.Sprintf("%s, but the server did not store %s", what, strings.Join(parts, ", "))
	if cause != nil {
		msg += ": " + clierr.Classify(cause).Message
	}

	return clierr.Conflict("%s", msg).WithHint(hint).
		WithDetails(map[string]any{"id": id, "notStored": parts, "status": "stored_partially"})
}
