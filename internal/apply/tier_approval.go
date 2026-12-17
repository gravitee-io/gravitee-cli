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
	"strings"

	"gravitee.io/gctl/internal/automation"
)

// validationAuto is the plan validation that needs no approval.
const validationAuto = "AUTO"

// subscriptionEscalations: the server accepts an Automation subscription at
// once, also on a plan with MANUAL validation (spike WP6R2-1): the plan's
// approval gate is skipped. A create, or an update that moves the
// subscription to another plan, is dangerous unless the target plan's
// validation is known to be AUTO (fail closed, the rule of `subscription
// create` and `subscription transfer`, WP11-SEC-R1-01/05).
func (e *Engine) subscriptionEscalations(d *Doc, action string, current, body map[string]any) ([]string, error) {
	if d.Kind != "Subscription" || (action != ActionCreate && action != ActionUpdate) {
		return nil, nil
	}

	planHrid, _ := body["planHrid"].(string)

	if action == ActionUpdate {
		if prev, _ := current["planHrid"].(string); prev != "" && prev == planHrid {
			return nil, nil
		}
	}

	validation, err := e.planValidation(d.Parent, planHrid)
	if err != nil {
		return nil, err
	}

	if strings.EqualFold(validation, validationAuto) {
		return nil, nil
	}

	name := planHrid
	if name == "" || strings.HasPrefix(name, "${ref:") {
		name = "(not known before apply)"
	}

	what := "does not validate subscriptions automatically"
	if validation == "" {
		what = "has a validation gctl cannot read (treated as MANUAL)"
	}

	return []string{"plan " + name + " " + what + ", but the server accepts an Automation subscription at once: " +
		"this plan's approval is skipped (T6)"}, nil
}

// planValidation returns the validation the plan apiHrid/planHrid has once
// the set is applied, or "" when it cannot be known. A plan declared in the
// set wins over the server: an explicit value is what the PUT stores, an
// omitted one is AUTO on a new plan (Automation default, spike WP6R2-1) and
// otherwise the stored value. A plan outside the set is read from the
// server (one Automation GET of the API).
func (e *Engine) planValidation(apiHrid, planHrid string) (string, error) {
	if planHrid == "" || strings.HasPrefix(planHrid, "${ref:") {
		return "", nil
	}

	if api := e.apiDoc(apiHrid); api != nil {
		declared := planByHrid(api.Body, planHrid)
		if declared == nil {
			return "", nil
		}

		if v, set := declared["validation"]; set {
			s, _ := v.(string)

			return s, nil
		}

		storedAPI, err := e.storedAPI(api)
		if err != nil {
			return "", err
		}

		stored := planByHrid(storedAPI, planHrid)
		if stored == nil {
			return validationAuto, nil
		}

		s, _ := stored["validation"].(string)

		return s, nil
	}

	raw, err := e.Auto.GetUnredacted(automation.Ref{Kind: automation.KindByName("ApiV4Definition"), Hrid: apiHrid})
	if err != nil {
		if isNotFound(err) {
			return "", nil
		}

		return "", err
	}

	s, _ := planByHrid(decodeObject(raw), planHrid)["validation"].(string)

	return s, nil
}

// storedAPI returns the server state of a declared API (nil when it does
// not exist yet). Plan fills e.out in apply order; a Subscription can come
// before its API when the API references a document of a higher rank
// (WP6R2-SEC-02), so an API not planned yet is read here.
func (e *Engine) storedAPI(api *Doc) (map[string]any, error) {
	if e.planned[api] {
		return e.out[api], nil
	}

	current, _, err := e.read(api)

	return current, err
}

// apiDoc returns the ApiV4Definition document of the set with this hrid.
func (e *Engine) apiDoc(hrid string) *Doc {
	for _, d := range e.docs {
		if d.Kind == "ApiV4Definition" && d.Hrid == hrid {
			return d
		}
	}

	return nil
}

// planByHrid returns the plan with this hrid in an API object, or nil.
func planByHrid(api map[string]any, hrid string) map[string]any {
	plans, _ := api["plans"].([]any)
	for _, p := range plans {
		if pm, _ := p.(map[string]any); pm != nil && pm["hrid"] == hrid {
			return pm
		}
	}

	return nil
}

// validationEscalations: a plan of an API that stops requiring approval of
// its subscriptions, MANUAL to AUTO (T2, the `plan update` rule). Fail
// closed (WP11-SEC-R1-05): over a stored MANUAL plan, anything the PUT sends
// that is not MANUAL counts as AUTO. For an ApiV4Definition that is also an
// omitted key (Automation default, spike WP6R2-1), null, "" or a non-string;
// for other kinds (default not proven) only a declared key counts, with any
// value but MANUAL.
func validationEscalations(d *Doc, current, body map[string]any) []string {
	if current == nil || !hasPath(body, "plans") {
		return nil
	}

	var reasons []string

	have := plansByHrid(current)

	for key, w := range plansByHrid(body) {
		prev, ok := have[key]
		if !ok {
			continue
		}

		if was, _ := prev["validation"].(string); !strings.EqualFold(was, "MANUAL") {
			continue
		}

		v, declared := w["validation"]
		if !declared && d.Kind != "ApiV4Definition" {
			continue
		}

		want, _ := v.(string)
		if strings.EqualFold(want, "MANUAL") {
			continue
		}

		reason := "plan " + key + " stops requiring approval of subscriptions: validation MANUAL to AUTO (T2)"
		if !strings.EqualFold(want, validationAuto) && declared {
			reason += "; the declared value is not MANUAL, so it is treated as AUTO"
		}

		reasons = append(reasons, reason)
	}

	return sortedStrings(reasons)
}
