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

	"gravitee.io/gctl/internal/gamma"
)

func init() {
	register(Check{
		ID: "AI-EDGE-001", Severity: SeverityError, Title: "Edge routes pass validation", Requires: []string{"edge"},
		Description: "No edge route check has severity FAIL and status NOT_MET (GET {EDGE}/configuration/validation). " +
			"NOT_APPLICABLE is never a failure (05 F9).",
		Run: checkEdgeValidation,
	})
	register(Check{
		ID: "AI-EDGE-002", Severity: SeverityWarning, Title: "Daemon authentication is not keyless", Requires: []string{"edge"},
		Description: "Keyless daemon authentication is off (GET {EDGE}/daemon-authentication): with it on, daemon " +
			"traffic is unauthenticated.",
		Run: checkDaemonKeyless,
	})
}

func checkEdgeValidation(e *Env) []Finding {
	c, _ := Lookup("AI-EDGE-001")

	data, err := e.svc.EdgeValidation()
	if err != nil {
		return []Finding{e.skipErr(c, err)}
	}

	failures, err := gamma.EdgeFailures(data)
	if err != nil {
		return []Finding{skip(c, "the validation document is not the expected shape")}
	}

	var out []Finding

	for _, fl := range failures {
		out = append(out, fail(c, c.Severity, "an edge route check fails (severity FAIL, status NOT_MET)",
			&Resource{Kind: "EdgeRoute", ID: fl.Check, Name: fl.App + " " + fl.Route},
			map[string]any{"apps[].routes[].outcomes[].failing": true}, nil, []string{"gctl", "ai", "edge", "config", "validate"}))
	}

	if len(out) == 0 {
		return []Finding{pass(c, "no edge route check fails")}
	}

	return out
}

func checkDaemonKeyless(e *Env) []Finding {
	c, _ := Lookup("AI-EDGE-002")

	data, err := e.svc.EdgeDaemonAuth()
	if err != nil {
		return []Finding{e.skipErr(c, err)}
	}

	var doc struct {
		Methods struct {
			Keyless bool `json:"keyless"`
		} `json:"methods"`
	}

	if err := json.Unmarshal(data, &doc); err != nil {
		return []Finding{skip(c, "the daemon authentication document is not the expected shape")}
	}

	if doc.Methods.Keyless {
		return []Finding{fail(c, c.Severity, "keyless daemon authentication is on: daemon traffic is unauthenticated",
			&Resource{Kind: "DaemonAuthentication"}, map[string]any{"methods.keyless": true}, nil,
			[]string{"gctl", "ai", "edge", "daemon-auth", "set-methods", "--keyless", "off"})}
	}

	return []Finding{pass(c, "keyless daemon authentication is off")}
}
