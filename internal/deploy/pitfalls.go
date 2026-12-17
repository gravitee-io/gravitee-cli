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
	"regexp"
	"strconv"
	"strings"

	"gravitee.io/gctl/internal/redact"
)

// minWorkflowHeapMB is the management API heap the AIM workflow engine
// needs: at 2g the WASI engine (Chicory) is OOM-killed while it parses a
// workflow; 4g runs it (field-verified on a Gamma stack).
const minWorkflowHeapMB = 4096

// imageDefaultHeapMB is what the APIM image start script uses when
// GIO_MAX_MEM is unset (bin/gravitee, 4.14.0 images).
const imageDefaultHeapMB = 256

var (
	localhostRE   = regexp.MustCompile(`(?i)(^|://|@)(localhost|127\.0\.0\.1)([:/]|$)`)
	browserEnvRE  = regexp.MustCompile(`(?i)(_url$|url_|portal|console|^ui_|cors|origin|redirect|callback|issuer|base_href)`)
	userinfoRE    = regexp.MustCompile(`://[^:/@\s]+:([^@/\s]+)@`)
	placeholderRE = regexp.MustCompile(`(?i)^\s*([<\[{(].*[>\]})]|.*(changeme|change_me|change-me|your[-_ ]|xxx|\*\*\*|example).*)\s*$`)
	xmxRE         = regexp.MustCompile(`-Xmx(\d+)([kKmMgG])`)
	memRE         = regexp.MustCompile(`^(\d+)([kKmMgG])?$`)
)

// jdwpRE finds a JDWP agent option and its option list
// (-agentlib:jdwp=… or the older -Xrunjdwp:…).
var jdwpRE = regexp.MustCompile(`(?:-agentlib:jdwp=|-Xrunjdwp:)(\S+)`)

// remoteDebugAgent reports a JDWP agent that listens (server=y) on an
// address other than loopback. A bare port listens on loopback only
// (Java 9 and later), as do localhost, 127.0.0.1 and ::1.
func remoteDebugAgent(v string) bool {
	for _, m := range jdwpRE.FindAllStringSubmatch(v, -1) {
		opts := map[string]string{}

		for _, kv := range strings.Split(m[1], ",") {
			k, val, _ := strings.Cut(kv, "=")
			opts[strings.ToLower(k)] = strings.Trim(val, `"'`)
		}

		if opts["server"] != "y" {
			continue
		}

		addr := opts["address"]
		if i := strings.LastIndex(addr, ":"); i >= 0 {
			host := strings.Trim(addr[:i], "[]")
			if host != "localhost" && host != "127.0.0.1" && host != "::1" {
				return true
			}
		}
	}

	return false
}

// corsOriginKey matches the management API CORS origin settings as
// environment variables (gravitee_http_cors_allow-origin and the
// per-API gravitee_http_api_<management|portal>_cors_allow-origin).
func corsOriginKey(name string) bool {
	n := strings.ToLower(name)

	return strings.HasPrefix(n, "gravitee_http_") && (strings.HasSuffix(n, "cors_allow-origin") || strings.HasSuffix(n, "cors_allow_origin"))
}

func anyOrigin(v string) bool {
	return strings.Trim(strings.TrimSpace(v), `"'`) == "*"
}

// checkPitfalls runs the DEP-P rules.
func (c *checkCtx) checkPitfalls() {
	aim := c.aimInUse()

	for _, comp := range c.components {
		c.checkEnvPitfalls(comp, aim)

		if c.opts.Kind == KindCompose {
			c.checkComposeService(comp)
		} else {
			c.checkHelmTag(comp)
		}
	}

	c.checkGammaEnabled(aim)

	if c.opts.Kind == KindCompose {
		c.checkGlobalNames()
		c.checkComposeAdmin()
		c.checkAMCompose()
		c.checkGammaUICORS()
	} else {
		c.checkHelmSecrets()
		c.checkHelmAdmin()
	}
}

// aimInUse reports whether the file runs Gamma AIM: a Gamma console, AIM
// settings, or gamma.enabled in a values file.
func (c *checkCtx) aimInUse() bool {
	if scalar(getPath(c.doc, "gamma", "enabled")) == "true" {
		return true
	}

	for _, comp := range c.components {
		if comp.role == roleGammaUI {
			return true
		}

		for _, e := range comp.env {
			if hasPrefixFold(e.name, "AIM_") || strings.Contains(strings.ToLower(e.name+e.value), "modules.aim") ||
				strings.Contains(strings.ToLower(e.name), "modules_aim") {
				return true
			}
		}
	}

	return false
}

func (c *checkCtx) checkEnvPitfalls(comp component, aim bool) {
	for _, e := range comp.env {
		norm := redact.NormalizeKey(e.name)
		if strings.Contains(norm, "allowprivateendpoints") {
			c.add(finding(RulePrivateEndpointEnv, comp.path, e.line,
				"%s: %s is an environment variable, which the management API ignores", comp.name, e.name))
		}

		if strings.Contains(e.value, "allow-private-endpoints=true") {
			c.add(finding(RulePrivateEndpointOn, comp.path, e.line,
				"%s: allow-private-endpoints=true lets AIM reach private and loopback addresses", comp.name))
		}

		c.checkLocalhostEnv(comp, e)
		c.checkInlineEnvSecret(comp, e)

		if e.set && tlsVerifyOff(e.name, e.value) {
			c.add(finding(RuleTLSVerifyOff, comp.path, e.line, "%s: %s turns TLS verification off", comp.name, e.name))
		}

		if e.set && remoteDebugAgent(e.value) {
			c.add(finding(RuleRemoteDebug, comp.path, e.line, "%s: %s starts a JDWP debug agent listening beyond localhost", comp.name, e.name))
		}

		if e.set && (comp.role == roleAPIMMgmt || comp.role == roleAMMgmt) && corsOriginKey(e.name) && anyOrigin(e.value) {
			c.add(finding(RuleCORSAnyOrigin, comp.path, e.line, "%s: %s allows every origin", comp.name, e.name))
		}
	}

	if comp.role == roleAPIMMgmt && aim {
		c.checkHeap(comp)
		c.checkWorkflowOrigin(comp)
	}
}

func (c *checkCtx) checkLocalhostEnv(comp component, e envVar) {
	// Only Gravitee components: a third-party image pointing at itself
	// (a single-node Kafka quorum) is deliberate.
	if !e.set || !comp.gravitee() || isUI(comp.role) || browserEnvRE.MatchString(e.name) || hasPrefixFold(e.name, "AIM_WORKFLOW") {
		return
	}

	if localhostRE.MatchString(e.value) {
		c.add(finding(RuleLocalhostTarget, comp.path, e.line, "%s: %s points at localhost, which is the %s container itself",
			comp.name, e.name, comp.name))
	}
}

func isUI(role string) bool {
	return role == roleAPIMConsole || role == roleAPIMPortal || role == roleGammaUI || role == roleAMConsole
}

func (c *checkCtx) checkInlineEnvSecret(comp component, e envVar) {
	if !e.set || e.value == "" || isReference(e.value) || notSecretValue(e.value) {
		return
	}

	if redact.IsSecretKey(e.name) && !placeholderRE.MatchString(e.value) {
		c.add(finding(RuleInlineSecret, comp.path, e.line, "%s: %s holds its value inline", comp.name, e.name))

		return
	}

	if uriPassword(e.value) {
		c.add(finding(RuleInlineSecret, comp.path, e.line, "%s: %s carries a password in its URI", comp.name, e.name))
	}
}

// uriPassword reports a URI whose userinfo holds a literal password (not a
// reference or a placeholder).
func uriPassword(v string) bool {
	m := userinfoRE.FindStringSubmatch(v)

	return m != nil && !isReference(m[1]) && !placeholderRE.MatchString(m[1])
}

// notSecretValue reports a value that cannot be a credential: a boolean or
// a number (cors-allow-credentials: "true").
func notSecretValue(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "false", "yes", "no", "on", "off", "none", "null":
		return true
	}

	_, err := strconv.ParseFloat(strings.TrimSpace(v), 64)

	return err == nil
}

// isReference reports a value taken from elsewhere: ${VAR}, a Kubernetes
// or Gravitee secret reference, a Helm template.
func isReference(v string) bool {
	v = strings.TrimSpace(v)

	return strings.HasPrefix(v, "${") || strings.HasPrefix(v, "$") || strings.HasPrefix(v, "secret://") ||
		strings.HasPrefix(v, "secrets://") || strings.Contains(v, "{{") || strings.HasPrefix(v, "kubernetes://")
}

func (c *checkCtx) checkHeap(comp component) {
	mb, set := heapMB(comp.env)
	if set && mb >= minWorkflowHeapMB {
		return
	}

	why := "GIO_MAX_MEM is not set, so the JVM starts with -Xmx" + strconv.Itoa(imageDefaultHeapMB) + "m"
	if set {
		why = "the heap is " + strconv.Itoa(mb) + "m"
	}

	c.add(finding(RuleMgmtHeap, comp.path, comp.imageLine, "%s: %s; the AIM workflow engine needs %dm", comp.name, why, minWorkflowHeapMB))
}

// heapMB reads -Xmx from JAVA_OPTS/GIO_OPTS, else GIO_MAX_MEM.
func heapMB(env []envVar) (int, bool) {
	for _, e := range env {
		if m := xmxRE.FindStringSubmatch(e.value); m != nil && (strings.EqualFold(e.name, "JAVA_OPTS") || strings.EqualFold(e.name, "GIO_OPTS")) {
			return toMB(m[1], m[2]), true
		}
	}

	if e, ok := lookupEnv(env, "GIO_MAX_MEM"); ok {
		if m := memRE.FindStringSubmatch(strings.TrimSpace(e.value)); m != nil {
			return toMB(m[1], m[2]), true
		}
	}

	return 0, false
}

func toMB(n, unit string) int {
	v := atoi(n)

	switch strings.ToLower(unit) {
	case "g":
		return v * 1024
	case "k":
		return v / 1024
	case "":
		return v / (1024 * 1024)
	default:
		return v
	}
}

func (c *checkCtx) checkWorkflowOrigin(comp component) {
	e, ok := lookupEnv(comp.env, "AIM_WORKFLOW_GATEWAY_ORIGIN")

	switch {
	case !ok || e.value == "":
		c.add(finding(RuleWorkflowOrigin, comp.path, comp.imageLine,
			"%s: AIM_WORKFLOW_GATEWAY_ORIGIN is not set; workflow tools run in this container and cannot reach the gateway", comp.name))
	case localhostRE.MatchString(e.value):
		c.add(finding(RuleWorkflowOrigin, comp.path, e.line,
			"%s: AIM_WORKFLOW_GATEWAY_ORIGIN points at localhost, which is the management API container", comp.name))
	}
}

// tlsVerifyOff reports a setting that turns TLS verification off: a
// trustAll key set to true, or a hostname-verification key set to false
// (environment variable or values key, any spelling).
func tlsVerifyOff(name, value string) bool {
	n := redact.NormalizeKey(name)
	v := strings.ToLower(strings.TrimSpace(value))

	switch {
	case strings.HasSuffix(n, "trustall"):
		return v == "true" || v == "yes" || v == "on"
	case strings.HasSuffix(n, "hostnameverifier"), strings.HasSuffix(n, "verifyhostname"), strings.HasSuffix(n, "verifyhost"):
		return v == "false" || v == "no" || v == "off"
	}

	return false
}
