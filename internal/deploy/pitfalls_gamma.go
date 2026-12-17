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

package deploy

import (
	"strings"
)

// gammaEnabledEnv is the switch that turns Gamma on in a management API or
// gateway container (FB-02: Gamma ships disabled; the management API logs
// "Gamma is disabled. Plugin authz|apim|aim|edge not loaded").
const gammaEnabledEnv = "gravitee_gamma_enabled"

// checkGammaEnabled runs DEP-P021: a file that uses Gamma (AIM settings, a
// Gamma console, gamma.enabled) must enable it on the management API and on
// every gateway (Compose), or set gamma.enabled: true (values file).
func (c *checkCtx) checkGammaEnabled(aim bool) {
	if !aim {
		return
	}

	if c.opts.Kind != KindCompose {
		if scalar(getPath(c.doc, "gamma", "enabled")) != "true" {
			c.add(finding(RuleGammaDisabled, "gamma.enabled", 0,
				"the values use Gamma (AIM settings or the Gamma console) but gamma.enabled is not true"))
		}

		return
	}

	for _, comp := range c.components {
		if comp.role != roleAPIMMgmt && comp.role != roleAPIMGateway {
			continue
		}

		e, ok := lookupEnv(comp.env, gammaEnabledEnv)
		if ok && e.set && strings.EqualFold(strings.Trim(strings.TrimSpace(e.value), `"'`), "true") {
			continue
		}

		line := comp.imageLine
		if ok {
			line = e.line
		}

		c.add(finding(RuleGammaDisabled, comp.path, line,
			"%s: the file uses Gamma but %s does not set %s=true, so its Gamma modules (AIM, authz, PDP) do not load",
			comp.name, roleLabel(comp.role), gammaEnabledEnv))
	}
}

func roleLabel(role string) string {
	if role == roleAPIMGateway {
		return "this gateway"
	}

	return "the management API"
}

// checkAMCompose runs DEP-P022 and DEP-P023 on the AM services of a
// Compose file (FB-30).
func (c *checkCtx) checkAMCompose() {
	for _, comp := range c.components {
		if comp.role != roleAMMgmt && comp.role != roleAMGateway {
			continue
		}

		if hasEnvPrefix(comp.env, "gravitee_management_mongodb_") && !hasEnvPrefix(comp.env, "gravitee_ds_mongodb_") {
			c.add(finding(RuleAMDataPlaneMongo, comp.path, comp.imageLine,
				"%s: gravitee_management_mongodb_* is set but gravitee_ds_mongodb_* is not, so the data plane and the "+
					"system identity provider use localhost:27017 (user creation fails with HTTP 500)", comp.name))
		}

		if comp.role != roleAMMgmt {
			continue
		}

		if e, ok := lookupEnv(comp.env, "gravitee_gateway_url"); !ok || !e.set || strings.TrimSpace(e.value) == "" {
			c.add(finding(RuleAMGatewayURL, comp.path, comp.imageLine,
				"%s: gravitee_gateway_url is not set, so the AM management API assumes http://localhost:8092", comp.name))
		}
	}
}

func hasEnvPrefix(env []envVar, prefix string) bool {
	for _, e := range env {
		if e.set && len(e.name) >= len(prefix) && strings.EqualFold(e.name[:len(prefix)], prefix) {
			return true
		}
	}

	return false
}

// checkGammaUICORS runs DEP-P024: the Gamma console calls the management
// API from the browser, so a management API with an explicit CORS list
// must name the console's origin (FB-19). Only judged when the console
// publishes a host port; an unset or "*" list is not judged here.
func (c *checkCtx) checkGammaUICORS() {
	var ports []string

	for _, comp := range c.components {
		if comp.role == roleGammaUI {
			ports = append(ports, publishedPorts(comp)...)
		}
	}

	if len(ports) == 0 {
		return
	}

	for _, comp := range c.components {
		if comp.role != roleAPIMMgmt {
			continue
		}

		for _, e := range comp.env {
			if !e.set || !corsOriginKey(e.name) || anyOrigin(e.value) || strings.TrimSpace(e.value) == "" ||
				strings.Contains(strings.ToLower(e.name), "_portal_") || mentionsPort(e.value, ports) {
				continue
			}

			c.add(finding(RuleGammaUICORS, comp.path, e.line,
				"%s: %s does not name the Gamma console's origin (published port %s); the console's calls fail CORS",
				comp.name, e.name, strings.Join(ports, ", ")))
		}
	}
}

// publishedPorts returns the host ports a Compose service publishes
// (HOST:CONTAINER or IP:HOST:CONTAINER, optional /proto).
func publishedPorts(comp component) []string {
	var out []string

	for _, p := range items(get(comp.node, "ports")) {
		v, _, _ := strings.Cut(strings.Trim(p.Value, `"'`), "/")

		parts := strings.Split(v, ":")
		if len(parts) >= 2 && parts[len(parts)-2] != "" {
			out = append(out, parts[len(parts)-2])
		}
	}

	return out
}

func mentionsPort(origins string, ports []string) bool {
	for _, o := range strings.FieldsFunc(origins, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		for _, p := range ports {
			if strings.HasSuffix(strings.TrimRight(strings.Trim(o, `"'`), "/"), ":"+p) {
				return true
			}
		}
	}

	return false
}
