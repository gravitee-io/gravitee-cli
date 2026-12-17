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

package mcpstudio

import (
	"net/url"
	"slices"
	"strings"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/mcpcli"
)

// gatewayPlan is what a create or compose does about the gateway URL of
// the studio's API tools (R2-C10, spike WP3-R2-1; see mcpcli.SetGatewayURL).
type gatewayPlan struct {
	url, entrypoint string
	apiTools        bool
	onTarget        bool     // every API tool target is already on url (create: url is the entrypoint)
	before          []string // compose: the API tool targets before the change (nil on create)
	toEntrypoint    bool     // without url: some API tool target ends up on the entrypoint that was not on it
	notes           []string
}

// planGateway checks --gateway-url and plans it. apiTools: the change
// brings tools made from APIs; current: the studio before a compose (nil on
// create), whose API tools count too.
func planGateway(f *factory.Factory, flag string, apiTools bool, current map[string]any) (gatewayPlan, error) {
	var before []string // nil on create
	if current != nil {
		before = mcpcli.APIToolTargets(current)
	}

	g := gatewayPlan{apiTools: apiTools || len(before) > 0, before: before}

	if flag != "" {
		u, err := mcpcli.CheckGatewayURL(flag)
		if err != nil {
			return g, err
		}

		if !g.apiTools {
			return g, clierr.Usage("--gateway-url applies to tools made from APIs (catalog sourceKind apim.api); the studio serves none")
		}

		g.url = u
	}

	// SEC-08's plaintext rule, as a warning: AIM's gateway often reaches
	// the target at a container or host alias over plain http, which
	// gctl cannot tell from a remote host (review SEC-WP3R2-01).
	if g.url != "" && mcpcli.PlainHTTPRemote(g.url) {
		warn := "--gateway-url " + mcpcli.Endpoint(g.url) + " is plain http to a host that is not loopback: the API " +
			"tool calls, with their arguments, travel unencrypted to it"
		g.notes = append(g.notes, warn)
		aicmd.NewPrinter(f).Warn("%s", warn)
	}

	if !g.apiTools {
		return g, nil
	}

	ep, err := mcpcli.EnvEntrypoint(f)
	if err != nil {
		return g, err
	}

	g.entrypoint = ep
	// A create puts every API tool on the entrypoint; a compose resets the
	// targets onto it (an added API tool starts there).
	g.toEntrypoint = g.url == "" && (current == nil || apiTools)

	if g.url != "" {
		g.notes = append(g.notes, "API tool targets: "+mcpcli.Endpoint(ep)+" -> "+mcpcli.Endpoint(g.url)+
			" (AIM sets them from the environment entrypoint; gctl rewrites them in the studio's API and redeploys)")

		return g, nil
	}

	if mcpcli.IsPlaceholderGateway(ep) {
		warn := mcpcli.PlaceholderWarning(ep)
		g.notes = append(g.notes, warn)
		aicmd.NewPrinter(f).Warn("%s", warn)
	}

	for _, t := range before {
		if !underURL(t, ep) {
			g.toEntrypoint = true
			g.notes = append(g.notes, "AIM sets the API tool target "+mcpcli.Endpoint(t)+" anew from the environment "+
				"entrypoint "+mcpcli.Endpoint(ep)+": pass --gateway-url to keep a gateway URL")

			break
		}
	}

	return g, nil
}

// underURL reports a target at base or below it.
func underURL(target, base string) bool {
	return base != "" && (target == base || strings.HasPrefix(target, base+"/"))
}

// escalation is the note of a create or compose that sends the API tool
// calls of the studio, with their arguments, to another host than they go
// to now, or "" (review SEC-WP3R2-01, SEC-WP3R2-04): --gateway-url changing
// a target (as set-connection changes an upstream, 07 T7), or AIM moving
// targets onto the placeholder entrypoint, a third-party domain.
func (g gatewayPlan) escalation() string {
	now := "the environment entrypoint " + mcpcli.Endpoint(g.entrypoint)
	if g.before != nil {
		now = strings.Join(origins(g.before), ", ")
	}

	switch {
	case g.url != "" && !g.onTarget:
		return "escalated to dangerous: --gateway-url sends every API tool call of the studio, with its arguments, to " +
			origin(g.url) + " (now: " + now + ")"
	case g.toEntrypoint && mcpcli.IsPlaceholderGateway(g.entrypoint):
		return "escalated to dangerous: API tool calls, with their arguments, would go to the placeholder host " +
			mcpcli.PlaceholderGatewayHost + ", a third-party domain (pass --gateway-url)"
	}

	return ""
}

// escalate raises tier to dangerous with the escalation note, if any.
func (g gatewayPlan) escalate(tier string, notes []string) (string, []string) {
	if n := g.escalation(); n != "" {
		return cmdmeta.TierDangerous, append(notes, n)
	}

	return tier, notes
}

// origin is the scheme://host[:port] of a URL.
func origin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "(unparsable URL)"
	}

	return u.Scheme + "://" + u.Host
}

// origins lists the distinct origins of targets ("none" when empty).
func origins(targets []string) []string {
	out := []string{}

	for _, t := range targets {
		if o := origin(t); !slices.Contains(out, o) {
			out = append(out, o)
		}
	}

	if len(out) == 0 {
		return []string{"none"}
	}

	return out
}

// createGateway plans --gateway-url for the API tools of a create (checked
// by checkCreate).
func createGateway(f *factory.Factory, doc map[string]any, flag string, apiTools int) (gatewayPlan, error) {
	gw, err := planGateway(f, flag, apiTools > 0, nil)
	if err != nil {
		return gw, err
	}

	// The rewrite sends the definition back as gctl reads it, redacted: a
	// stored upstream credential would be overwritten (SEC-01).
	if auth, _ := doc["upstreamAuth"].([]any); gw.url != "" && len(auth) > 0 {
		return gw, clierr.Unsupported("--gateway-url cannot be combined with an upstream credential: gctl reads the " +
			"studio's API definition with its secrets masked and could not send it back")
	}

	gw.onTarget = gw.url != "" && gw.url == gw.entrypoint

	return gw, nil
}

// composeGateway plans --gateway-url for a compose; a studio whose API
// definition gctl cannot send back (it holds a secret) is refused before
// any write (exit 8).
func composeGateway(f *factory.Factory, id, flag string, apiAdded bool, proxy map[string]any) (gatewayPlan, error) {
	gw, err := planGateway(f, flag, apiAdded, proxy)
	if err != nil || gw.url == "" {
		return gw, err
	}

	gw.onTarget = mcpcli.CheckGatewayTargets(proxy, gw.url) == nil
	_, err = mcpcli.GatewayDefinition(f, id)

	return gw, err
}

// upstreamGateway plans the API tool targets of set-upstream-auth (FB-36):
// its specification PUT makes AIM set every API tool target anew from the
// environment entrypoint, so gctl rewrites them back onto --gateway-url,
// or, without it, onto the gateway URL the targets use now. When the studio's
// API definition will hold a secret (the new credential, or one gctl reads
// masked now) gctl cannot send it back: --gateway-url is refused (exit 8)
// and, without it, the plan says the targets reset to the entrypoint.
func upstreamGateway(f *factory.Factory, id, flag string, proxy, auth map[string]any) (gatewayPlan, error) {
	gw, err := planGateway(f, flag, false, proxy)
	if err != nil || !gw.apiTools {
		return gw, err
	}

	// planGateway's own note on a reset assumes a --gateway-url flag; this
	// command words its own.
	gw.notes = slices.DeleteFunc(gw.notes, func(n string) bool { return strings.HasPrefix(n, "AIM sets the API tool target") })

	kept := gw.url
	if kept == "" {
		kept = keptGateway(gw.before, gw.entrypoint)
	}

	if kept == "" {
		if !allUnder(gw.before, gw.entrypoint) {
			gw.notes = append(gw.notes, "API tool targets will reset to the environment entrypoint "+
				mcpcli.Endpoint(gw.entrypoint)+" (now on "+strings.Join(origins(gw.before), ", ")+
				"; gctl cannot tell their gateway URL): pass --gateway-url to set one")
		}

		return gw, nil
	}

	if reason := rewriteBlocked(f, id, auth); reason != "" {
		if flag != "" {
			return gw, clierr.Unsupported("--gateway-url cannot be used here: %s", reason).
				WithHint("change the endpoint target in the console after the credential change")
		}

		gw.notes = append(gw.notes, "API tool targets will reset to the environment entrypoint "+mcpcli.Endpoint(gw.entrypoint)+
			" (now on "+mcpcli.Endpoint(kept)+"): gctl cannot rewrite them back because "+reason+
			"; change the endpoint target in the console afterwards")

		return gw, nil
	}

	gw.url = kept
	gw.onTarget = mcpcli.CheckGatewayTargets(proxy, kept) == nil
	gw.notes = append(gw.notes, "API tool targets stay on "+mcpcli.Endpoint(kept)+": the specification PUT resets them to "+
		"the environment entrypoint "+mcpcli.Endpoint(gw.entrypoint)+" and gctl rewrites them back before the deploy")

	return gw, nil
}

// rewriteBlocked says why gctl cannot send the studio's API definition
// back after the credential change, or "".
func rewriteBlocked(f *factory.Factory, id string, auth map[string]any) string {
	if mcpcli.UpstreamAuthHasSecret(auth) {
		return "the new " + mcpcli.Str(auth, "type") + " credential is stored in the studio's API definition, which gctl reads masked"
	}

	if _, err := mcpcli.GatewayDefinition(f, id); err != nil {
		return "the studio's API definition holds a secret that gctl reads masked"
	}

	return ""
}

// keptGateway is the gateway URL every API tool target uses now when it is
// not the entrypoint: the origin of the targets plus the entrypoint's path,
// the same for every target. "" when the targets are on the entrypoint or
// do not share one such base.
func keptGateway(targets []string, entrypoint string) string {
	if len(targets) == 0 || allUnder(targets, entrypoint) {
		return ""
	}

	ep, err := url.Parse(entrypoint)
	if err != nil {
		return ""
	}

	base := ""

	for _, t := range targets {
		b := origin(t) + strings.TrimRight(ep.Path, "/")
		if (base != "" && b != base) || !underURL(t, b) || underURL(t, entrypoint) {
			return ""
		}

		base = b
	}

	return base
}

func allUnder(targets []string, base string) bool {
	for _, t := range targets {
		if !underURL(t, base) {
			return false
		}
	}

	return true
}

// item is the plan item of the target rewrite.
func (g gatewayPlan) item(id string) aicmd.PlanItem {
	return aicmd.PlanItem{Action: "update", Method: "PUT", Path: mcpcli.Path(mcpcli.V2, "apis", id), ID: id,
		Description: "rewrite the API tool targets onto " + mcpcli.Endpoint(g.url) + " (the rest of the API definition is sent back as read)"}
}

// apply runs after the AIM write: it rewrites the API tool targets (when
// --gateway-url is set), deploys unless noDeploy, reads the targets back
// and adds them to fields. It returns the deployment state.
func (g gatewayPlan) apply(f *factory.Factory, id string, noDeploy bool, label string, fields map[string]any) (string, error) {
	if g.url != "" {
		n, err := mcpcli.SetGatewayURL(f, id, g.entrypoint, g.url)
		if err != nil {
			return "", err
		}

		fields["gatewayUrl"], fields["apiToolTargetsRewritten"] = g.url, n
	}

	state, err := deployOrState(f, id, noDeploy, label)
	if err != nil {
		return "", err
	}

	if !g.apiTools {
		return state, nil
	}

	data, err := f.AI().GetMCPProxy(id)
	if err != nil {
		return "", err
	}

	proxy := mcpcli.Object(data)
	// Endpoint drops user info, query and fragment (review SEC-WP3R2-03).
	targets := []string{}
	for _, t := range mcpcli.APIToolTargets(proxy) {
		targets = append(targets, mcpcli.Endpoint(t))
	}

	fields["apiToolTargets"] = targets

	if g.url != "" {
		return state, mcpcli.CheckGatewayTargets(proxy, g.url)
	}

	return state, nil
}
