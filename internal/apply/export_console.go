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
	"net/url"
	"regexp"
	"strings"

	"gravitee.io/gctl/internal/automation"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

// automationAPIVersion is the apiVersion of an Automation kind manifest.
const automationAPIVersion = "gravitee.io/v1alpha1"

// fromConsoleObject reads one console object of the types that translate
// into an Automation kind with one GET, and translates it.
func fromConsoleObject(auto automation.Client, typ, parent, id, hrid string) (*Export, error) {
	rest := auto.REST()

	var b *client.PathBuilder

	switch typ {
	case "application":
		b = rest.V1().Lit("applications").ID(id)
	case "subscription":
		b = rest.V2().Lit("apis").ID(parent).Lit("subscriptions").ID(id)
	case "mcp-server":
		b = rest.Module("aim").Lit("catalog", "mcp-servers").ID(id)
	case "authz-policy":
		b = rest.Module("authz").Lit("policies").ID(id)
	case "authz-entity":
		b = rest.Module("authz").Lit("entities").ID(id)
	default:
		return nil, clierr.Usage("unknown --from-console type %q", clierr.Sanitize(typ)).
			WithHint("use one of " + strings.Join(ConsoleTypes, ", "))
	}

	p, err := b.Build()
	if err != nil {
		return nil, err
	}

	raw, err := rest.Get(p)
	if err != nil {
		return nil, err
	}

	cur := decodeObject(raw)

	switch typ {
	case "subscription":
		return subscriptionExport(newConsoleRefs(auto), cur, hrid)
	case "mcp-server":
		return catalogServerExport(cur, hrid), nil
	case "authz-policy":
		return authzPolicyExport(cur, hrid), nil
	case "authz-entity":
		return authzEntityExport(cur, hrid), nil
	default:
		return applicationExport(cur, hrid)
	}
}

// str returns a string field of m ("" when absent or not a string).
func str(m map[string]any, key string) string {
	s, _ := m[key].(string)

	return s
}

// objField returns an object field of m (nil when absent).
func objField(m map[string]any, key string) map[string]any {
	o, _ := m[key].(map[string]any)

	return o
}

// newExport starts the export of a console object as an Automation kind:
// key is --hrid, the object's own hrid, or derived from name. A console
// object without an hrid is not adopted by Automation (adoptWarning).
func newExport(kind string, cur, body map[string]any, hrid, name, prefix string) *Export {
	x := &Export{Kind: kind, APIVersion: automationAPIVersion, Body: body}

	switch own := str(cur, "hrid"); {
	case hrid != "":
		x.Key = hrid
	case own != "":
		x.Key = own
	default:
		x.Key = kindHrid(kind, hridWithPrefix(name, prefix))
	}

	body["hrid"] = x.Key

	if str(cur, "hrid") == "" {
		x.Warnings = append(x.Warnings, adoptWarning)
	}

	return x
}

// finish appends the placeholder warnings of every masked value.
func (x *Export) finish() *Export {
	x.Warnings = append(x.Warnings, maskedWarnings(x.Kind, x.Key, x.Body)...)

	return x
}

// applicationExport translates a management v1 application into an
// Application manifest. The owner, members, picture and metadata are not
// exported; an agent application has no Automation shape and is refused.
func applicationExport(cur map[string]any, hrid string) (*Export, error) {
	name := str(cur, "name")
	settings := objField(cur, "settings")

	if strings.EqualFold(str(cur, "type"), "AGENT") || objField(settings, "agent") != nil {
		return nil, clierr.Unsupported("application %q is an agent application: the Automation API has no shape for it",
			redact.Sanitize(name)).WithHint("agent applications are managed with 'gctl ai agent'")
	}

	body := map[string]any{"name": name}
	x := newExport("Application", cur, body, hrid, name, "app")

	body["description"] = str(cur, "description")
	if body["description"] == "" {
		body["description"] = name
		x.Warnings = append(x.Warnings, "/description is empty at the source: the export uses the name (the Automation API requires one)")
	}

	if d := str(cur, "domain"); d != "" {
		body["domain"] = d
	}

	if groups, _ := cur["groups"].([]any); len(groups) > 0 {
		body["groups"] = groups
		x.Warnings = append(x.Warnings, "/groups holds the source's group ids: replace them with group names or hrids "+
			"that exist in the target")
	}

	if st := str(cur, "status"); st == "ARCHIVED" {
		body["status"] = st
	}

	if s, w := applicationSettings(settings); s != nil {
		body["settings"] = s
		x.Warnings = append(x.Warnings, w...)
	}

	if str(cur, "api_key_mode") == "SHARED" {
		x.Warnings = append(x.Warnings, "the application shares one API key across its subscriptions (api_key_mode SHARED): "+
			"the Automation API cannot declare it; set it again in the console")
	}

	x.Warnings = append(x.Warnings, "not exported: the primary owner, members, picture, background and metadata")

	return x.finish(), nil
}

// applicationSettings maps the v1 settings (snake case) to the Automation
// ApplicationSettings. A client secret is never read.
func applicationSettings(s map[string]any) (map[string]any, []string) {
	out := map[string]any{}

	var warns []string

	if app := objField(s, "app"); app != nil {
		a := map[string]any{}
		if t := str(app, "type"); t != "" {
			a["type"] = t
		}

		if c := str(app, "client_id"); c != "" {
			a["clientId"] = c
		}

		out["app"] = a
	}

	if oa := objField(s, "oauth"); oa != nil {
		o := map[string]any{"applicationType": strings.ToLower(str(oa, "application_type"))}

		for from, to := range map[string]string{"grant_types": "grantTypes", "redirect_uris": "redirectUris",
			"additional_client_metadata": "additionalClientMetadata"} {
			if v, ok := oa[from]; ok && v != nil {
				o[to] = v
			}
		}

		if o["redirectUris"] == nil {
			o["redirectUris"] = []any{}
		}

		out["oauth"] = o
		warns = append(warns, "/settings/oauth registers a new OAuth client (dynamic client registration) on apply: "+
			"its client id and secret will differ from the source's")
	}

	if tls := objField(s, "tls"); tls != nil {
		if c := str(tls, "client_certificate"); c != "" {
			out["tls"] = map[string]any{"clientCertificate": c}
		} else if len(tls) > 0 {
			warns = append(warns, "/settings/tls is not exported: add the client certificates again")
		}
	}

	if len(out) == 0 {
		return nil, warns
	}

	return out, warns
}

// apiKeyNote is the note every exported Subscription carries.
const apiKeyNote = "API keys are never exported: applying creates the subscription with a new API key " +
	"(to keep a known key, declare apiKeys with a valueFrom)."

// apiRef is what a Subscription needs of its API: the hrid the API's
// export carries and the hrid of each of its plans, by source plan id.
type apiRef struct {
	plans map[string]string
	hrid  string
}

// consoleRefs resolves console ids to the hrids their exports carry, so an
// exported Subscription names its API, plan and application exactly as
// their own exports do. A single export reads them on demand; a bulk export
// fills them from what it exported and refuses anything else (offline).
type consoleRefs struct {
	auto    automation.Client
	apis    map[string]*apiRef
	apps    map[string]string
	offline bool
}

func newConsoleRefs(auto automation.Client) *consoleRefs {
	return &consoleRefs{auto: auto, apis: map[string]*apiRef{}, apps: map[string]string{}}
}

func (r *consoleRefs) api(id string) (*apiRef, error) {
	if a := r.apis[id]; a != nil {
		return a, nil
	}

	if r.offline {
		return nil, clierr.NotFound("its API %s is not in the export", redact.Sanitize(id))
	}

	raw, err := r.auto.GetAPIByUUID(id)
	if err != nil {
		return nil, err
	}

	body := decodeObject(raw)
	_, plans := exportPlanHrids(body)
	a := &apiRef{hrid: exportHrid(body, "", "api"), plans: plans}
	r.apis[id] = a

	return a, nil
}

func (r *consoleRefs) app(id string) (string, error) {
	if h, ok := r.apps[id]; ok {
		return h, nil
	}

	if r.offline {
		return "", clierr.NotFound("its application %s is not in the export", redact.Sanitize(id))
	}

	p, err := r.auto.REST().V1().Lit("applications").ID(id).Build()
	if err != nil {
		return "", err
	}

	raw, err := r.auto.REST().Get(p)
	if err != nil {
		return "", err
	}

	cur := decodeObject(raw)

	h := str(cur, "hrid")
	if h == "" {
		h = hridWithPrefix(str(cur, "name"), "app")
	}

	r.apps[id] = h

	return h, nil
}

// subscriptionExport translates a management v2 subscription into a
// Subscription manifest that names its API, plan and application by the
// hrids their exports carry. API keys are never exported.
func subscriptionExport(refs *consoleRefs, cur map[string]any, hrid string) (*Export, error) {
	apiID := str(objField(cur, "api"), "id")
	planID := str(objField(cur, "plan"), "id")

	api, err := refs.api(apiID)
	if err != nil {
		return nil, err
	}

	app, err := refs.app(str(objField(cur, "application"), "id"))
	if err != nil {
		return nil, err
	}

	plan := api.plans[planID]
	if plan == "" {
		return nil, clierr.NotFound("plan %s of the subscription is not a plan of API %s", redact.Sanitize(planID),
			redact.Sanitize(api.hrid))
	}

	body := map[string]any{"apiHrid": api.hrid, "applicationHrid": app, "planHrid": plan}
	x := newExport("Subscription", cur, body, hrid, app+"-"+plan, "sub")
	x.Notes = []string{apiKeyNote}
	x.Warnings = append(x.Warnings, apiKeyNote)

	if e := str(cur, "endingAt"); e != "" {
		body["endingAt"] = e
	}

	if md := objField(cur, "metadata"); len(md) > 0 {
		body["metadata"] = md

		if masked := maskMetadata(md); len(masked) > 0 {
			x.Warnings = append(x.Warnings, "subscription metadata may carry a per-consumer credential that a flow reads "+
				"(#subscription.metadata[...]): "+strings.Join(masked, ", ")+" are exported as SECRET_ placeholders; "+
				"set each to the source value before applying")
		}
	}

	if cc := objField(cur, "consumerConfiguration"); len(cc) > 0 {
		body["consumerConfiguration"] = cc
	}

	if st := str(cur, "status"); st != "" && st != "ACCEPTED" {
		x.Warnings = append(x.Warnings, "the source subscription is "+redact.Sanitize(st)+
			": the Automation API declares no status, so applying creates an active one (subject to the plan's validation)")
	}

	return x.finish(), nil
}

// minOpaqueMetadata is the shortest metadata value maskMetadata treats as
// a possible credential: a tier, region or flag is shorter.
const minOpaqueMetadata = 12

// maskMetadata masks the subscription metadata values that may be a
// credential (finish turns each into a SECRET_ placeholder): one under a
// credential-named key (llm_key, backend_auth), and any other value of
// minOpaqueMetadata characters or more without a space that is not a
// reference (secret://, an EL expression). It returns the masked keys.
func maskMetadata(md map[string]any) []string {
	var masked []string

	for _, k := range sortedKeys(md) {
		v, ok := md[k].(string)
		if !ok || v == "" || redact.ContainsMask(v) || redact.IsReference(v) {
			continue
		}

		if redact.IsSecretName(k) || (len(v) >= minOpaqueMetadata && !strings.ContainsAny(v, " \t\n")) {
			md[k] = redact.Mask
			masked = append(masked, "/metadata/"+escapePointer(redact.Sanitize(k)))
		}
	}

	return masked
}

// catalogServerEntityID is the entityId grammar of a CatalogMcpServer.
var catalogServerEntityID = regexp.MustCompile(`^mcp-server\.[a-z0-9_-]+(\.[a-z0-9_-]+)*$`)

// catalogServerExport translates an AI catalog MCP server into a
// CatalogMcpServer manifest. The stored credential is never returned: the
// export reads it from a SECRET_ placeholder. Tools, prompts and resources
// are discovered again from the endpoint.
func catalogServerExport(cur map[string]any, hrid string) *Export {
	ext := objField(cur, "extensions")
	conn := map[string]any{"endpoint": str(ext, "endpoint"), "transport": strings.ToUpper(str(ext, "transport"))}

	if conn["transport"] == "" {
		conn["transport"] = "HTTP"
	}

	body := map[string]any{"entityId": str(cur, "entityId"), "connection": conn}
	name := str(cur, "slug")

	if name == "" {
		name = strings.TrimPrefix(str(cur, "entityId"), "mcp-server.")
	}

	x := newExport("CatalogMcpServer", cur, body, hrid, name, "mcp-server")

	if d := str(ext, "description"); d != "" {
		body["description"] = d
	}

	if !catalogServerEntityID.MatchString(str(cur, "entityId")) {
		body["entityId"] = "mcp-server." + strings.ReplaceAll(hridWithPrefix(name, "server"), ".", "-")
		x.Warnings = append(x.Warnings, "/entityId "+redact.Sanitize(str(cur, "entityId"))+
			" does not follow the CatalogMcpServer grammar: the export uses "+str(body, "entityId")+
			" (policies that name the server need the new id)")
	}

	conn["auth"] = catalogServerAuth(x, ext)

	if u, err := url.Parse(str(ext, "endpoint")); err == nil && u.Host != "" {
		x.Warnings = append(x.Warnings, "/connection/endpoint points at "+redact.Sanitize(u.Host)+
			": re-point it when the target reaches the server elsewhere")
	}

	x.Warnings = append(x.Warnings, "tools, prompts and resources are not exported: the target discovers them from the endpoint")

	return x.finish()
}

// catalogServerAuth maps the stored authType to the Automation auth: none,
// oauth2, or a header (bearer, basic, api key, custom) whose full value
// comes from a SECRET_ placeholder.
func catalogServerAuth(x *Export, ext map[string]any) map[string]any {
	secret := func(field, how string) map[string]any {
		env := placeholderEnv(x.Kind, x.Key, "/connection/auth/"+field)
		x.Warnings = append(x.Warnings, "/connection/auth/"+field+" is never returned: the export reads it from valueFrom.env "+
			env+"; set that variable ("+how+") or put a secret:// reference there before applying")

		return map[string]any{"valueFrom": map[string]any{"env": env}}
	}

	switch t := strings.ToLower(str(ext, "authType")); {
	case t == "oauth2":
		a := map[string]any{"type": "OAUTH2", "clientId": str(ext, "oauthClientId"), "tokenUrl": str(ext, "oauthTokenUrl"),
			"clientSecret": secret("clientSecret", "the OAuth client secret")}
		if sc := str(ext, "oauthScope"); sc != "" {
			a["scope"] = sc
		}

		return a
	case str(ext, "authHeaderName") != "":
		return map[string]any{"type": "HEADER", "name": str(ext, "authHeaderName"),
			"value": secret("value", "the full header value, for example 'Bearer <token>' for "+redact.Sanitize(t)+" auth")}
	case t != "" && t != "none":
		x.Warnings = append(x.Warnings, "the source authenticates with "+redact.Sanitize(t)+
			", which the export cannot express: the server is exported without authentication")
	}

	return map[string]any{"type": "NONE"}
}

var (
	// authzPolicyEntityID is the entityId grammar of an AuthzPolicy.
	authzPolicyEntityID = regexp.MustCompile(`^policy(\.[A-Za-z0-9_:-]+)+$`)
	uuidInText          = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)
)

// authzPolicyExport translates an authz module policy into an AuthzPolicy
// manifest (applying it deploys it).
func authzPolicyExport(cur map[string]any, hrid string) *Export {
	body := map[string]any{"entityId": str(cur, "entityId"), "name": str(cur, "name"),
		"policyType": str(cur, "policyType"), "policyText": str(cur, "policyText")}
	x := newExport("AuthzPolicy", cur, body, hrid, str(cur, "entityId"), "policy")

	if targets, ok := cur["targets"].([]any); ok {
		body["targets"] = targets
	}

	if !authzPolicyEntityID.MatchString(str(cur, "entityId")) {
		body["entityId"] = "policy." + strings.ReplaceAll(hridWithPrefix(str(cur, "name"), "policy"), ".", "-")
		x.Warnings = append(x.Warnings, "/entityId "+redact.Sanitize(str(cur, "entityId"))+
			" does not follow the AuthzPolicy grammar: the export uses "+str(body, "entityId"))
	}

	if st := str(cur, "status"); st != "" && st != "DEPLOYED" {
		x.Warnings = append(x.Warnings, "the source policy is "+redact.Sanitize(st)+": applying the manifest deploys it")
	}

	if k := str(cur, "kind"); k != "" && k != "GLOBAL" {
		x.Warnings = append(x.Warnings, "the source policy is of kind "+redact.Sanitize(k)+
			": the Automation API declares no kind, so it is applied as a policy of type "+redact.Sanitize(str(body, "policyType")))
	}

	if uuidInText.MatchString(str(body, "policyText")) {
		x.Warnings = append(x.Warnings, "/policyText names ids (UUIDs) of the source environment: re-point them")
	}

	return x.finish()
}

// authzEntityExport translates an authz module entity into an AuthzEntity
// manifest. Attributes the module reserves (a leading "_") are not
// exported; an entity synced from a source (the AI catalog, AM) is named in
// a warning.
func authzEntityExport(cur map[string]any, hrid string) *Export {
	body := map[string]any{"entityId": str(cur, "entityId"), "kind": str(cur, "kind"), "entityType": str(cur, "entityType")}
	x := newExport("AuthzEntity", cur, body, hrid, str(cur, "entityId"), "entity")

	var reserved []string

	if attrs := objField(cur, "attributes"); attrs != nil {
		kept := map[string]any{}

		for _, k := range sortedKeys(attrs) {
			if strings.HasPrefix(k, "_") {
				reserved = append(reserved, redact.Sanitize(k))
			} else {
				kept[k] = attrs[k]
			}
		}

		body["attributes"] = kept
	}

	if len(reserved) > 0 {
		x.Warnings = append(x.Warnings, "module attributes are not exported (the server refuses a key that starts with _): "+
			strings.Join(reserved, ", "))
	}

	if parents, ok := cur["parents"].([]any); ok {
		body["parents"] = keepFields(parents, "entityType", "entityId")
	}

	for _, k := range []string{"active", "targets"} {
		if v, ok := cur[k]; ok && v != nil {
			body[k] = v
		}
	}

	if src := str(cur, "source"); src != "" && src != entitySourceLocal {
		x.Warnings = append(x.Warnings, "the entity is synced from "+redact.Sanitize(src)+
			": the target creates it from there too; applying this copy makes it Automation-managed")
	}

	return x.finish()
}

// entitySourceLocal is the source of an entity created in the console or
// by the API (not synced).
const entitySourceLocal = "local"
