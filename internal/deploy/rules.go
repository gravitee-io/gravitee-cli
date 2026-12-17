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
	"fmt"
	"sort"
)

// Severities of a finding.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
	SeverityInfo    = "info"
)

// Rule scopes.
const (
	scopeAny = "any"
)

// guide is the gctl guide that documents every rule (one anchor per rule).
const guide = "docs/ai/guides/deploy.md#"

// Official documentation pages the rules point to.
const (
	docsCompose = "https://documentation.gravitee.io/apim/4.14/self-hosted-installation-guides/docker/docker-compose"
	docsHelm    = "https://documentation.gravitee.io/apim/4.14/self-hosted-installation-guides/kubernetes"
	docsLicence = "https://documentation.gravitee.io/apim/4.14/introduction/enterprise-edition-installation"
	docsAMHelm  = "https://documentation.gravitee.io/am/4.14/getting-started/install-and-upgrade-guides/deploy-in-kubernetes"
	// docsAMLicence is the AM page on mounting the licence (its EE deployment section).
	docsAMLicence = "https://documentation.gravitee.io/am/4.14/getting-started/install-and-upgrade-guides/run-in-docker/docker-compose-install#ee-deployment"
)

// Rule is one `deploy check` rule.
type Rule struct {
	ID       string `json:"id"`
	Severity string `json:"severity"`
	Kind     string `json:"kind"`
	Title    string `json:"title"`
	Fix      string `json:"fix"`
	Docs     string `json:"docs"`
}

// Finding is one rule hit in a file.
type Finding struct {
	Rule     string `json:"rule"`
	Severity string `json:"severity"`
	Path     string `json:"path,omitempty"`
	Line     int    `json:"line,omitempty"`
	Message  string `json:"message"`
	Fix      string `json:"fix"`
	Docs     string `json:"docs"`
}

// The rule ids. They are part of the output contract: never renumber.
const (
	RuleYAMLInvalid          = "DEP-S001"
	RuleComposeTopKey        = "DEP-C001"
	RuleComposeNoServices    = "DEP-C002"
	RuleComposeServiceKey    = "DEP-C003"
	RuleComposeNoImage       = "DEP-C004"
	RuleComposeDependsOn     = "DEP-C005"
	RuleComposeNetwork       = "DEP-C006"
	RuleComposeVolume        = "DEP-C007"
	RuleComposePort          = "DEP-C008"
	RuleComposeVersionKey    = "DEP-C009"
	RuleComposeInterpolation = "DEP-C010"
	RuleHelmTopKey           = "DEP-H001"
	RuleHelmNestedKey        = "DEP-H002"
	RuleHelmChartFallback    = "DEP-H003"
	RuleHelmTypeMismatch     = "DEP-H004"
	RuleHelmRequiredTogether = "DEP-H005"
	RuleVersionMixed         = "DEP-V001"
	RuleVersionTarget        = "DEP-V002"
	RulePluginIncompatible   = "DEP-V003"
	RuleLicenceBase64        = "DEP-P001"
	RuleLicenceWritable      = "DEP-P002"
	RuleMgmtHeap             = "DEP-P003"
	RulePrivateEndpointEnv   = "DEP-P004"
	RulePrivateEndpointOn    = "DEP-P005"
	RuleWorkflowOrigin       = "DEP-P006"
	RuleLocalhostTarget      = "DEP-P007"
	RuleInlineSecret         = "DEP-P008"
	RuleDefaultAdmin         = "DEP-P009"
	RuleDefaultJWTSecret     = "DEP-P010"
	RuleUnpinnedTag          = "DEP-P011"
	RuleFloatingTag          = "DEP-P012"
	RuleStoreHealthcheck     = "DEP-P013"
	RuleStoreVolume          = "DEP-P014"
	RuleESDataPath           = "DEP-P015"
	RuleHealthcheckURL       = "DEP-P016"
	RuleGlobalNames          = "DEP-P017"
	RuleTLSVerifyOff         = "DEP-P018"
	RuleRemoteDebug          = "DEP-P019"
	RuleCORSAnyOrigin        = "DEP-P020"
	RuleGammaDisabled        = "DEP-P021"
	RuleAMDataPlaneMongo     = "DEP-P022"
	RuleAMGatewayURL         = "DEP-P023"
	RuleGammaUICORS          = "DEP-P024"
)

var rules = []Rule{
	{RuleYAMLInvalid, SeverityError, scopeAny, "The file is not valid YAML", "fix the syntax at the reported line", guide + "dep-s001"},
	{RuleComposeTopKey, SeverityError, KindCompose, "Unknown top-level Compose key", "use only services, networks, volumes, configs, secrets, include, name or x-* keys", docsCompose},
	{RuleComposeNoServices, SeverityError, KindCompose, "No services mapping", "declare the services under a top-level services: key", docsCompose},
	{RuleComposeServiceKey, SeverityError, KindCompose, "Unknown service attribute", "check the attribute name against the Compose specification", docsCompose},
	{RuleComposeNoImage, SeverityError, KindCompose, "Service has neither image nor build", "set image: (or check the file as an override with --fragment)", docsCompose},
	{RuleComposeDependsOn, SeverityError, KindCompose, "depends_on names an undefined service", "depend only on services defined in the file", docsCompose},
	{RuleComposeNetwork, SeverityError, KindCompose, "Service uses an undeclared network", "declare the network under the top-level networks: key", docsCompose},
	{RuleComposeVolume, SeverityError, KindCompose, "Service uses an undeclared named volume", "declare the volume under the top-level volumes: key, or use a ./path bind mount", docsCompose},
	{RuleComposePort, SeverityError, KindCompose, "Malformed port mapping", "use HOST:CONTAINER, IP:HOST:CONTAINER or CONTAINER, optionally with /tcp or /udp", docsCompose},
	{RuleComposeVersionKey, SeverityInfo, KindCompose, "The version key is obsolete", "remove version:; Compose v2 ignores it and warns", docsCompose},
	{RuleComposeInterpolation, SeverityError, KindCompose, "Malformed ${VAR} interpolation", "close every ${ with }, or write $$ for a literal dollar", docsCompose},
	{RuleHelmTopKey, SeverityWarning, KindHelm, "Top-level key unknown to the chart", "Helm ignores unknown keys silently: check the key against the chart's values.yaml", docsHelm},
	{RuleHelmNestedKey, SeverityWarning, KindHelm, "Key not read anywhere by the chart", "Helm ignores unknown keys silently: check the spelling and the nesting against the chart's values.yaml", docsHelm},
	{RuleHelmChartFallback, SeverityInfo, KindHelm, "Checked against a chart of another version", "pass --version with a catalogued version for an exact key check", guide + "dep-h003"},
	{RuleHelmTypeMismatch, SeverityError, KindHelm, "Scalar where the chart expects a mapping", "write the value under the sub-keys the chart's values.yaml shows (for example secret: {value: …})", docsHelm},
	{RuleHelmRequiredTogether, SeverityError, KindHelm, "Values the chart needs together", "add the companion keys the message names; without them helm template fails", docsHelm},
	{RuleVersionMixed, SeverityError, scopeAny, "Gravitee components on different versions", "run every component of one product (gateway, management API, console, portal) on the same version", guide + "dep-v001"},
	{RuleVersionTarget, SeverityWarning, scopeAny, "Gravitee version differs from the target version", "pin the images or chart tags to the version you deploy", guide + "dep-v002"},
	{RulePluginIncompatible, SeverityError, scopeAny, "Plugin version known to break on this core", "use the plugin version the table in the guide names for this core", guide + "dep-v003"},
	{RuleLicenceBase64, SeverityError, KindCompose, "Licence file is base64 text, not the decoded binary", "decode it (base64 -d) before mounting, or pass the base64 string through the licence environment variable", docsLicence},
	{RuleLicenceWritable, SeverityWarning, KindCompose, "Licence mounted read-write", "append :ro to the licence bind mount", docsLicence},
	{RuleMgmtHeap, SeverityWarning, scopeAny, "Management API heap too small for the AIM workflow engine", "set GIO_MAX_MEM (or -Xmx) to at least 4g on the management API when Gamma AIM runs", guide + "dep-p003"},
	{RulePrivateEndpointEnv, SeverityError, scopeAny, "AIM private-endpoint opt-out set as an environment variable", "set it as a JVM flag: JAVA_OPTS=-Dmodules.aim.catalog.mcp-discovery.allow-private-endpoints=true (the hyphens do not survive the env-var mapping)", guide + "dep-p004"},
	{RulePrivateEndpointOn, SeverityWarning, scopeAny, "AIM SSRF protection disabled", "keep allow-private-endpoints for development stacks only", guide + "dep-p005"},
	{RuleWorkflowOrigin, SeverityWarning, scopeAny, "AIM_WORKFLOW_GATEWAY_ORIGIN missing or pointing at localhost", "set AIM_WORKFLOW_GATEWAY_ORIGIN on the management API to the gateway's in-network address", guide + "dep-p006"},
	{RuleLocalhostTarget, SeverityWarning, scopeAny, "Server-side target points at localhost inside a container", "use the service name (mongodb, elasticsearch, gateway …): localhost inside a container is that container", guide + "dep-p007"},
	{RuleInlineSecret, SeverityWarning, scopeAny, "Secret written inline", "reference it (${VAR} with an .env file, a Kubernetes Secret, or a secret:// reference) instead of the value", guide + "dep-p008"},
	{RuleDefaultAdmin, SeverityWarning, scopeAny, "Default admin credentials left active", "set your own admin password (bcrypt) or disable the in-memory admin account", guide + "dep-p009"},
	{RuleDefaultJWTSecret, SeverityWarning, scopeAny, "Default or missing JWT signing secret", "set jwtSecret (Helm) or gravitee_jwt_secret (Compose) to a random value of 32 characters or more", guide + "dep-p010"},
	{RuleUnpinnedTag, SeverityWarning, scopeAny, "Image tag latest or missing", "pin the image to a release, for example 4.14.3", guide + "dep-p011"},
	{RuleFloatingTag, SeverityInfo, scopeAny, "Image tag floats on a minor or major line", "pin a patch release (4.14.3, not 4.14) so a redeploy cannot change versions", guide + "dep-p012"},
	{RuleStoreHealthcheck, SeverityWarning, KindCompose, "Datastore without a healthcheck", "add a healthcheck and make the Gravitee services depend on it with condition: service_healthy", guide + "dep-p013"},
	{RuleStoreVolume, SeverityWarning, KindCompose, "Datastore without a persistent volume", "mount a volume on the datastore's data directory", guide + "dep-p014"},
	{RuleESDataPath, SeverityWarning, KindCompose, "Elasticsearch volume mounted outside the data directory", "mount the data volume on /usr/share/elasticsearch/data", guide + "dep-p015"},
	{RuleHealthcheckURL, SeverityError, KindCompose, "Healthcheck URL wrapped in angle brackets", "remove the < > around the URL: the probe calls the literal text and always fails", guide + "dep-p016"},
	{RuleTLSVerifyOff, SeverityWarning, scopeAny, "TLS verification turned off", "remove trustAll / turn hostname verification back on; trust the upstream CA with a trust store instead (development stacks only)", guide + "dep-p018"},
	{RuleRemoteDebug, SeverityWarning, scopeAny, "JVM debug agent listening on a non-loopback address", "remove the -agentlib:jdwp option, or bind it to localhost:<port> (development stacks only): a JDWP listener runs any code it is sent", guide + "dep-p019"},
	{RuleCORSAnyOrigin, SeverityWarning, scopeAny, "Management API allows every CORS origin", "set allow-origin to the console and portal origins instead of *", guide + "dep-p020"},
	{RuleGammaDisabled, SeverityError, scopeAny, "Gamma used but not enabled", "set gravitee_gamma_enabled=true on the management API and on every gateway (gamma.enabled: true in a values file); Gamma ships disabled", guide + "dep-p021"},
	{RuleAMDataPlaneMongo, SeverityWarning, KindCompose, "AM data plane MongoDB left at its localhost default", "set gravitee_ds_mongodb_host/port/dbname (or gravitee_ds_mongodb_uri) next to gravitee_management_mongodb_*: the data plane and the system identity provider default to localhost:27017", guide + "dep-p022"},
	{RuleAMGatewayURL, SeverityWarning, KindCompose, "AM management API does not know the AM gateway URL", "set gravitee_gateway_url on the AM management API to the AM gateway's address (it defaults to http://localhost:8092)", guide + "dep-p023"},
	{RuleGammaUICORS, SeverityWarning, KindCompose, "Gamma console origin missing from the management API CORS list", "add the Gamma console origin (for example http://localhost:<published port>) to gravitee_http_cors_allow-origin", guide + "dep-p024"},
	{RuleGlobalNames, SeverityInfo, KindCompose, "Fixed container or network name", "drop container_name and networks.*.name, or make them unique, so two stacks can run on one host", guide + "dep-p017"},
}

// Rules returns every rule, sorted by id.
func Rules() []Rule {
	out := append([]Rule{}, rules...)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })

	return out
}

// RuleByID returns the rule with this id.
func RuleByID(id string) (Rule, bool) {
	for _, r := range rules {
		if r.ID == id {
			return r, true
		}
	}

	return Rule{}, false
}

// finding builds a finding of a rule. It panics on an unknown id: rule ids
// are constants, so that is a programming error caught by the tests.
func finding(id, path string, line int, format string, args ...any) Finding {
	r, ok := RuleByID(id)
	if !ok {
		panic("deploy: unknown rule " + id)
	}

	return Finding{
		Rule: r.ID, Severity: r.Severity, Path: path, Line: line,
		Message: fmt.Sprintf(format, args...), Fix: r.Fix, Docs: r.Docs,
	}
}
