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

package doctor

import (
	"encoding/json"
	"strings"
)

// sharedSubjectSecurity are plan securities under which every caller of a
// plan is the same subject to a user-based PEP.
var sharedSubjectSecurity = map[string]bool{"KEY_LESS": true, "API_KEY": true}

func init() {
	register(Check{
		ID: "AI-PLAN-001", Severity: SeverityWarning, Title: "User-based authorization behind identifying plans",
		Requires: []string{"aim"}, APIScoped: true,
		Description: "An API whose authz-pep step uses a User subject has at least one published plan that " +
			"identifies the user (not only KEY_LESS or API_KEY plans, where every caller is the same subject).",
		Run: checkPlans,
	})
}

func checkPlans(e *Env) []Finding {
	c, _ := Lookup("AI-PLAN-001")

	steps, errs, err := e.pepSteps()
	if err != nil {
		return []Finding{e.skipErr(c, err)}
	}

	userAPIs := map[string]API{}

	for _, s := range steps {
		if v, _ := s.config["subjectType"].(string); strings.EqualFold(v, "User") {
			userAPIs[s.api.ID] = s.api
		}
	}

	var out []Finding

	apis, _ := e.AIAPIs()
	for _, a := range apis {
		if _, ok := userAPIs[a.ID]; !ok {
			continue
		}

		data, err := e.svc.APIPlans(a.ID)
		if err != nil {
			f := e.skipErr(c, err)
			f.Resource = apiResource(a)
			out = append(out, f)

			continue
		}

		if onlySharedSubjectPlans(data) {
			out = append(out, fail(c, c.Severity, "user-based authorization sits behind KEY_LESS or API_KEY plans only: every caller is the same subject",
				apiResource(a), map[string]any{"plans[published].security.identifiesUser": false},
				[]string{"gctl", "ai", "status"},
				[]string{"gctl", "ai", "plan", "list", "--api", "{id}"}, a.ID))
		}
	}

	out = append(out, detailSkips(e, c, errs)...)

	if len(out) == 0 {
		return []Finding{pass(c, "every API with user-based authorization has an identifying plan ("+plural(len(userAPIs), "API", "APIs")+" checked)")}
	}

	return out
}

// onlySharedSubjectPlans reports whether every published plan is KEY_LESS or
// API_KEY (and at least one is published).
func onlySharedSubjectPlans(data []byte) bool {
	var env struct {
		Data []struct {
			Status   string `json:"status"`
			Security struct {
				Type string `json:"type"`
			} `json:"security"`
		} `json:"data"`
	}

	if json.Unmarshal(data, &env) != nil {
		return false
	}

	published := 0

	for _, p := range env.Data {
		if !strings.EqualFold(p.Status, "PUBLISHED") {
			continue
		}

		published++

		if !sharedSubjectSecurity[strings.ToUpper(p.Security.Type)] {
			return false
		}
	}

	return published > 0
}
