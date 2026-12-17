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

package mcpcli

import (
	"encoding/json"
	"net/url"
	"strings"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
)

// The gateway URL of API tools (rough2 acceptance R2-C10, spike WP3-R2-1):
// AIM 4.14.3 builds the endpoint target of a studio's API tools (endpoint
// type tools-http) from the environment's portal entrypoint and the API's
// context path, at studio create and at every specification PUT (compose,
// set-upstream-auth). The environment default is the placeholder
// https://api.company.com (PlaceholderGatewayHost): a registered
// third-party domain, so if that host ever resolves, the tool calls and
// their arguments go to its owner. AIM has no field for it:
// the apim-api source configuration is ignored and PUT connection on a
// studio is 400. gctl rewrites the target through a management v2 PUT of
// the API (the round trip keeps everything else; a definition that holds a
// secret is refused, see GatewayDefinition).

// PlaceholderGatewayHost is the host of the environment's default portal
// entrypoint, a third-party domain. Code and help refer to this constant.
const PlaceholderGatewayHost = "api.company.com"

// APIToolEndpointType is the endpoint type of a studio's API tools.
const APIToolEndpointType = "tools-http"

// APIToolSourceKind is the catalog source kind of a tool made from an API.
const APIToolSourceKind = "apim.api"

// CheckGatewayURL validates --gateway-url and returns it without a trailing
// slash: an absolute http(s) URL without user info, query or fragment.
func CheckGatewayURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", clierr.Usage("--gateway-url must be an absolute http(s) URL without user info, query or fragment")
	}

	return strings.TrimRight(raw, "/"), nil
}

// EnvEntrypoint is the environment's portal entrypoint (the base AIM puts
// in front of an API tool's context path), without a trailing slash.
func EnvEntrypoint(f *factory.Factory) (string, error) {
	raw, err := f.AI().EnvironmentSettings()
	if err != nil {
		return "", err
	}

	return strings.TrimRight(Str(Object(raw), "portal", "entrypoint"), "/"), nil
}

// IsPlaceholderGateway reports a URL on the placeholder host.
func IsPlaceholderGateway(raw string) bool {
	u, err := url.Parse(raw)

	return err == nil && strings.EqualFold(u.Hostname(), PlaceholderGatewayHost)
}

// PlaceholderWarning is the note (and stderr warning) for API tools that
// will call the placeholder entrypoint.
func PlaceholderWarning(entrypoint string) string {
	return "the API tools call " + Endpoint(entrypoint) + "/<api context path>: this environment's default entrypoint " +
		"is the placeholder " + PlaceholderGatewayHost + ", a third-party domain: if it resolves, the tool calls and " +
		"their arguments go to that third party; pass --gateway-url <the URL the gateway is reached at, e.g. " +
		"http://localhost:8082>"
}

// PlainHTTPRemote reports an http:// URL whose host is not loopback
// (localhost, *.localhost, 127.0.0.0/8, ::1): what it carries travels
// unencrypted off this machine (SEC-08's plaintext rule).
func PlainHTTPRemote(raw string) bool {
	u, err := url.Parse(raw)

	return err == nil && strings.EqualFold(u.Scheme, "http") && !client.IsLoopbackHost(u.Hostname())
}

// APIToolTargets lists the endpoint targets of a studio's API tools, from
// an AIM proxy or a management v2 API definition.
func APIToolTargets(def map[string]any) []string {
	out := []string{}

	for _, ep := range apiToolEndpoints(def) {
		cfg, _ := ep["configuration"].(map[string]any)
		out = append(out, Str(cfg, "target"))
	}

	return out
}

func apiToolEndpoints(def map[string]any) []map[string]any {
	var out []map[string]any

	groups, _ := def["endpointGroups"].([]any)
	for _, g := range groups {
		gm, _ := g.(map[string]any)
		eps, _ := gm["endpoints"].([]any)

		for _, e := range eps {
			if em, ok := e.(map[string]any); ok && Str(em, "type") == APIToolEndpointType {
				out = append(out, em)
			}
		}
	}

	return out
}

// RewriteAPIToolTargets moves every API tool target that starts with from
// onto to (the rest of the path is kept) and returns how many it changed and
// the targets it could not move.
func RewriteAPIToolTargets(def map[string]any, from, to string) (int, []string) {
	n, skipped := 0, []string{}

	for _, ep := range apiToolEndpoints(def) {
		cfg, _ := ep["configuration"].(map[string]any)
		t := Str(cfg, "target")

		switch {
		case strings.HasPrefix(t, to+"/") || t == to:
			continue
		case from != "" && (strings.HasPrefix(t, from+"/") || t == from):
			cfg["target"] = to + strings.TrimPrefix(t, from)
			n++
		default:
			skipped = append(skipped, t)
		}
	}

	return n, skipped
}

// GatewayDefinition reads the management v2 definition of a studio for a
// target rewrite. gctl reads it redacted (SEC-01: only doctor and apply read
// unredacted), so a definition that holds a secret (an upstream credential
// of a catalog server endpoint) cannot be sent back: that is exit 8 and
// nothing is sent (spike WP3-R2-1; product gap PG-WP3-11).
func GatewayDefinition(f *factory.Factory, id string) (map[string]any, error) {
	raw, err := f.AI().APIDefinition(id)
	if err != nil {
		return nil, err
	}

	var def map[string]any
	if err = json.Unmarshal(raw, &def); err != nil {
		return nil, clierr.Invalid("cannot read the API definition of %s", aicmd.Cell(id))
	}

	if paths := MaskedPaths(def); len(paths) > 0 {
		return nil, clierr.Unsupported("the API definition of %s holds %d secret value(s) that gctl reads masked (%s): "+
			"sending it back would overwrite them, so no target was rewritten", aicmd.Cell(id), len(paths),
			clierr.Sanitize(strings.Join(firstPaths(paths), ", "))).
			WithHint("--gateway-url works on studios whose servers store no upstream credential; otherwise change " +
				"the endpoint target in the console")
	}

	return def, nil
}

// SetGatewayURL rewrites the API tool targets of a studio from the
// environment entrypoint onto gatewayURL (management v2 GET, PUT) and
// returns the number rewritten. The caller redeploys. A target that does
// not start with the entrypoint is refused (exit 6, nothing sent): gctl
// cannot tell which part of it is the gateway.
func SetGatewayURL(f *factory.Factory, id, entrypoint, gatewayURL string) (int, error) {
	def, err := GatewayDefinition(f, id)
	if err != nil {
		return 0, err
	}

	n, skipped := RewriteAPIToolTargets(def, entrypoint, gatewayURL)
	if len(skipped) > 0 {
		return 0, clierr.Conflict("an API tool target of %s (%s) does not start with the environment entrypoint %s: "+
			"no target was rewritten (the studio keeps the targets AIM set)", aicmd.Cell(id), Endpoint(skipped[0]), Endpoint(entrypoint))
	}

	if n == 0 {
		return 0, nil
	}

	if _, err = f.AI().UpdateStudioAPI(id, def); err != nil {
		return 0, err
	}

	return n, nil
}

// CheckGatewayTargets is the read-back of a gateway URL rewrite: every API
// tool target of the proxy starts with gatewayURL.
func CheckGatewayTargets(proxy map[string]any, gatewayURL string) error {
	for _, t := range APIToolTargets(proxy) {
		if t != gatewayURL && !strings.HasPrefix(t, gatewayURL+"/") {
			return ReadbackMismatch("an API tool target is %s, not under %s", Endpoint(t), Endpoint(gatewayURL))
		}
	}

	return nil
}
