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
	"fmt"
	"sort"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/gamma"
)

// requiredModules must be present for gctl ai to work (AI-MOD-001).
var requiredModules = []string{"aim", "authz"}

func init() {
	register(Check{
		ID: "AI-CONN-001", Severity: SeverityError, Title: "Token valid and organization reachable",
		Description: "GET /management/organizations/{org}/user answers 200. A 401 stops the run with exit 3; an " +
			"unreachable server or a 5xx answer fails the check and the run exits 9 (retryable), since no other " +
			"check can run.",
		Run: checkConn, Standalone: true,
	})
	register(Check{
		ID: "AI-VER-001", Severity: SeverityWarning, Title: "Module versions inside the verified matrix",
		Description: "Every module of the verified matrix is present at the verified major.minor (GET {GAMMA}/modules); " +
			"a patch release that differs passes.",
		Run: checkVersions,
	})
	register(Check{
		ID: "AI-MOD-001", Severity: SeverityError, Title: "Required modules present",
		Description: "The aim and authz modules are present (GET {GAMMA}/modules). edge and esm are informational. When none of aim, authz and edge is present, one finding says Gamma is installed but disabled (gravitee_gamma_enabled).",
		Run:         checkModules,
	})
}

func checkConn(e *Env) []Finding {
	c, _ := Lookup("AI-CONN-001")

	if _, err := e.svc.CurrentUser(); err != nil {
		code := clierr.Classify(err).Code

		switch code {
		case clierr.CodeAuth:
			panic(errAbort{err: err})
		case clierr.CodeForbidden:
			return []Finding{skip(c, "insufficient permission to read the current user")}
		}

		evidence := map[string]any{"user.reachable": false, "user.transient": code == clierr.CodeTransient}

		if code == clierr.CodeTransient {
			return []Finding{fail(c, c.Severity, "the management API is unreachable or failing (TRANSIENT): no other "+
				"check can run; retry when it answers again",
				&Resource{Kind: "Context"}, evidence, nil, []string{"gctl", "ai", "status"})}
		}

		return []Finding{fail(c, c.Severity, "the management API could not be reached with this context ("+code.Name()+")",
			&Resource{Kind: "Context"}, evidence, nil, []string{"gctl", "login"})}
	}

	return []Finding{pass(c, "the token is valid and the organization is reachable")}
}

func checkVersions(e *Env) []Finding {
	c, _ := Lookup("AI-VER-001")

	caps, err := e.capabilities()
	if err != nil {
		return []Finding{e.skipErr(c, err)}
	}

	ids := make([]string, 0, len(gamma.VerifiedMatrix))
	for id := range gamma.VerifiedMatrix {
		ids = append(ids, id)
	}

	sort.Strings(ids)

	var out []Finding

	patch := 0

	for _, id := range ids {
		switch {
		case caps.Modules[id] == gamma.VerifiedMatrix[id]:
		case gamma.SameMinor(caps.Modules[id], gamma.VerifiedMatrix[id]):
			patch++
		default:
			out = append(out, fail(c, c.Severity, "this module version is outside the verified matrix (another "+
				"major.minor, or absent): gctl ai may behave differently",
				&Resource{Kind: "Module", ID: id}, map[string]any{"modules." + id + ".verified": false}, nil,
				[]string{"gctl", "ai", "version"}))
		}
	}

	switch {
	case len(out) > 0:
		return out
	case patch > 0:
		return []Finding{pass(c, fmt.Sprintf("every module has its verified major.minor (%s at another patch release)",
			plural(patch, "module", "modules")))}
	default:
		return []Finding{pass(c, "every module is at its verified version")}
	}
}

func checkModules(e *Env) []Finding {
	c, _ := Lookup("AI-MOD-001")

	caps, err := e.capabilities()
	if err != nil {
		return []Finding{e.skipErr(c, err)}
	}

	if gamma.GammaDisabled(caps.Modules) {
		return []Finding{fail(c, c.Severity, gamma.GammaDisabledHint, &Resource{Kind: "Module", ID: "aim"},
			map[string]any{"modules.gamma.enabled": false}, nil, []string{"gctl", "ai", "capabilities"})}
	}

	var out []Finding

	for _, id := range requiredModules {
		if _, ok := caps.Modules[id]; !ok {
			out = append(out, fail(c, c.Severity, "a required module is absent: the commands that need it exit 8",
				&Resource{Kind: "Module", ID: id}, map[string]any{"modules." + id + ".present": false}, nil,
				[]string{"gctl", "ai", "capabilities"}))
		}
	}

	if len(out) == 0 {
		return []Finding{pass(c, "the aim and authz modules are present")}
	}

	return out
}
