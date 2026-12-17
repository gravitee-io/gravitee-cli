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

package plan

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/redact"
)

const createLong = `Create a plan on an API, either from flags or from a JSON definition (the
management v2 CreatePlan body) read from a file or stdin.

Flags: --name and --type (KEY_LESS, API_KEY, JWT, OAUTH2, MTLS) are required;
--config takes the security configuration as JSON (see 'gctl apim plugin schema
<jwt|oauth2|api-key|mtls>' for its fields), --config-file reads it from a file
(- for stdin) so a shared secret (a JWT GIVEN_KEY or HMAC key) stays off the
command line; --validation AUTO (default) or MANUAL.
The plan is created in STAGING: publish it with 'gctl apim plan publish'.

The flag form is safe to re-run: when the API already has a plan (not CLOSED)
with the same name, it exits 6 and sends nothing. --dry-run prints the body
(secrets masked) and the name check and sends no write. The -f form creates a
plan each time it runs (the server allows two plans with one name).
--example <TYPE> prints a complete V4 plan body of that type for -f, e.g.:

  {"name": "keyless", "definitionVersion": "V4", "mode": "STANDARD",
   "security": {"type": "KEY_LESS"}, "validation": "AUTO"}

Security notes:
  - MTLS checks the client certificate the gateway received, so the gateway
    needs a TLS listener with clientAuth (request or required), or a trusted
    proxy in front that forwards the client certificate in a header.
    gctl does not configure gateway listeners: set them in the gateway
    configuration (gravitee.yml or its environment variables).
    Without a truststore on that listener the plan matches the presented
    certificate with one registered on a subscribed application, and does not
    check its chain (CA) or validity dates: an expired certificate is accepted.
    'gctl apim app get|create|update' warn when an application's certificate
    is expired or not yet valid.
  - JWT has built-in scope and revocation-list checks (checkRequiredScopes
    with requiredScopes; revocationCheck, off by default, denies a token whose
    claim, jti by default, is on a revocation list). It accepts a token
    without an exp claim, and it validates the signature only: a user disabled
    in the identity provider (AM) keeps access until the token expires. Closing
    or revoking a subscription reaches the gateways on their next sync (about
    10 seconds by default), not at once. The expiry check allows a fixed 60 s
    clock skew that the plan configuration cannot change: a token is accepted
    up to 60 s after its exp. The plan has no issuer or audience field: pin
    them with a flow step condition on context.attributes['jwt.claims']
    ('gctl apim api update --help' shows condition examples).
  - Revocation: where access must end when a user is deleted or disabled, use
    an OAUTH2 plan: it asks the authorization server about the token (token
    introspection) on each call, unless its OAuth2 resource caches the answer,
    so a token AM deleted is refused on the next call.
    A JWT plan cannot see revocation by AM (a deleted token, a disabled user):
    its revocationCheck reads only the revocation list it is configured with.
    Keep JWT lifetimes short ('gctl am user disable --help').
  - OAUTH2 needs an OAuth2 resource on the API (oauthResource names it).
  - Rate-limit and quota counters are kept per gateway unless the gateways
    share a rate-limit repository (for example Redis): with N gateways and no
    shared repository, a client can get up to N times the limit.`

// planExamples are the --example bodies, one per security type.
var planExamples = map[string]map[string]any{
	"KEY_LESS": {"name": "keyless", "security": map[string]any{"type": "KEY_LESS"}},
	"API_KEY": {"name": "api-key", "security": map[string]any{"type": "API_KEY",
		"configuration": map[string]any{"propagateApiKey": false}}},
	"JWT": {"name": "jwt", "security": map[string]any{"type": "JWT", "configuration": map[string]any{
		"signature": "RSA_RS256", "publicKeyResolver": "JWKS_URL",
		"resolverParameter": "https://am.example.com/my-domain/oidc/.well-known/jwks.json",
		"userClaim":         "sub", "checkRequiredScopes": false, "requiredScopes": []any{},
	}}},
	"OAUTH2": {"name": "oauth2", "security": map[string]any{"type": "OAUTH2", "configuration": map[string]any{
		"oauthResource": "my-oauth2-resource", "checkRequiredScopes": false, "requiredScopes": []any{},
	}}},
	"MTLS": {"name": "mtls", "security": map[string]any{"type": "MTLS", "configuration": map[string]any{}}},
}

type planCreateOptions struct {
	apiID       string
	file        string
	name        string
	secType     string
	config      string
	configFile  string
	description string
	validation  string
	example     string
	dryRun      bool
}

func newCreateCmd(f *factory.Factory) *cobra.Command {
	o := &planCreateOptions{}

	cmd := &cobra.Command{
		Use:   "create --api <apiId> [-f <file> | --name <name> --type <TYPE>]",
		Short: "Create a plan from flags, a JSON file or stdin",
		Long:  createLong,
		Example: `  gctl apim plan create --api /my/api --name keyless --type KEY_LESS
  gctl apim plan create --api /my/api --name partners --type API_KEY --validation MANUAL
  gctl apim plan create --api /my/api --name jwt --type JWT \
      --config '{"signature":"RSA_RS256","publicKeyResolver":"JWKS_URL","resolverParameter":"https://am.example.com/d/oidc/.well-known/jwks.json"}'
  gctl apim plan create --example JWT > plan.json
  gctl apim plan create --api /my/api -f plan.json
  envsubst < plan.json | gctl apim plan create --api /my/api`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("example") {
				return printExample(f, cmd, o.example)
			}

			if o.apiID == "" {
				return fmt.Errorf("required flag(s) \"api\" not set")
			}

			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			if flagForm(cmd) {
				if o.file != "" {
					return clierr.Usage("-f cannot be combined with --name, --type or --config")
				}

				body, err := o.body(f)
				if err != nil {
					return err
				}

				return createFromFlags(f, o, body)
			}

			if o.dryRun {
				return clierr.Usage("--dry-run works with the flag form (--name, --type)")
			}

			return runCreate(f, o.apiID, o.file)
		},
	}

	cmd.Flags().StringVar(&o.apiID, "api", "", "API id or context path (e.g. /my/api) (required)")
	cmd.Flags().StringVarP(&o.file, "file", "f", "", "Path to a JSON file (optional - reads from stdin if omitted)")
	cmd.Flags().StringVar(&o.name, "name", "", "Plan name (flag form)")
	cmd.Flags().StringVar(&o.secType, "type", "", "Security type: KEY_LESS, API_KEY, JWT, OAUTH2, MTLS (flag form)")
	cmd.Flags().StringVar(&o.config, "config", "", "Security configuration as a JSON object (flag form)")
	cmd.Flags().StringVar(&o.configFile, "config-file", "", "Read the security configuration JSON from this file, - for stdin (flag form)")
	cmd.Flags().BoolVar(&o.dryRun, "dry-run", false, "Flag form: print the body and the name check, send no write")
	cmd.Flags().StringVar(&o.description, "description", "", "Plan description (flag form)")
	cmd.Flags().StringVar(&o.validation, "validation", "AUTO", "Subscription validation: AUTO or MANUAL (flag form)")
	cmd.Flags().StringVar(&o.example, "example", "", "Print a V4 plan body of this security type for -f and exit")
	cmdmeta.FlagEnum(cmd, "type", validPlanSecurity...)
	cmdmeta.FlagEnum(cmd, "example", validPlanSecurity...)
	cmdmeta.FlagEnum(cmd, "validation", "AUTO", "MANUAL")
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.SecurityRelevant(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	return cmd
}

func flagForm(cmd *cobra.Command) bool {
	for _, n := range []string{"name", "type", "config", "config-file", "description", "validation"} {
		if cmd.Flags().Changed(n) {
			return true
		}
	}

	return false
}

func printExample(f *factory.Factory, cmd *cobra.Command, secType string) error {
	if flagForm(cmd) || cmd.Flags().Changed("file") || cmd.Flags().Changed("api") {
		return clierr.Usage("--example cannot be combined with other flags")
	}

	ex, ok := planExamples[strings.ToUpper(secType)]
	if !ok {
		return clierr.Usage("invalid --example %q", clierr.Sanitize(secType)).
			WithHint("allowed values are " + strings.Join(validPlanSecurity, ", "))
	}

	body := map[string]any{"definitionVersion": "V4", "mode": "STANDARD", "validation": "AUTO"}
	for k, v := range ex {
		body[k] = v
	}

	out, err := json.MarshalIndent(body, "", "  ")
	if err != nil {
		return err
	}

	_, err = fmt.Fprintln(f.IOStreams.Out, string(out))

	return err
}

// body builds the CreatePlan body of the flag form.
func (o *planCreateOptions) body(f *factory.Factory) (json.RawMessage, error) {
	if strings.TrimSpace(o.name) == "" {
		return nil, clierr.Usage("--name is required in the flag form")
	}

	secType := strings.ToUpper(o.secType)
	if err := cmdutil.ValidateEnum(secType, "type", validPlanSecurity); err != nil {
		return nil, clierr.Usage("--type is required: one of %s", strings.Join(validPlanSecurity, ", "))
	}

	validation := strings.ToUpper(o.validation)
	if validation != "AUTO" && validation != "MANUAL" {
		return nil, clierr.Usage("--validation must be AUTO or MANUAL")
	}

	security := map[string]any{"type": secType}

	raw, err := o.configJSON(f)
	if err != nil {
		return nil, err
	}

	if raw != nil {
		if secType == "KEY_LESS" {
			return nil, clierr.Usage("a KEY_LESS plan has no --config")
		}

		var cfg map[string]any
		if err := json.Unmarshal(raw, &cfg); err != nil || cfg == nil {
			return nil, clierr.Usage("--config must be a JSON object")
		}

		// The values under secret keys (a JWT GIVEN_KEY, an HMAC key) join
		// the known secrets: a server error that echoes one never prints
		// it (SEC-03).
		aiop.RegisterSecrets(cfg)

		if key := givenKey(cfg); key != "" {
			aicmd.RegisterSecret(key)
		}

		security["configuration"] = cfg
	}

	body := map[string]any{
		"name": o.name, "definitionVersion": "V4", "mode": "STANDARD",
		"security": security, "validation": validation,
	}

	if o.description != "" {
		body["description"] = o.description
	}

	return json.Marshal(body)
}

// configJSON returns the security configuration from --config or
// --config-file (nil when neither is given).
func (o *planCreateOptions) configJSON(f *factory.Factory) ([]byte, error) {
	switch {
	case o.config != "" && o.configFile != "":
		return nil, clierr.Usage("--config and --config-file cannot be combined")
	case o.config != "":
		return []byte(o.config), nil
	case o.configFile == "":
		return nil, nil
	}

	path := o.configFile
	if path == "-" {
		path = ""
	}

	data, err := cmdutil.ReadJSONInput(path, f.IOStreams.In)
	if err != nil {
		return nil, clierr.Usage("--config-file: %s", clierr.Sanitize(err.Error()))
	}

	return data, nil
}

// createFromFlags refuses a name the API already uses (a re-run), prints
// the plan with --dry-run, else creates the plan.
func createFromFlags(f *factory.Factory, o *planCreateOptions, body json.RawMessage) error {
	apiID, err := f.APIM().ResolveAPI(o.apiID)
	if err != nil {
		return err
	}

	if verr := client.ValidateID(apiID); verr != nil {
		return clierr.Usage("invalid --api: %s", verr.Error())
	}

	existing, err := planNamed(f, apiID, o.name)
	if err != nil {
		return err
	}

	if existing != "" {
		return clierr.Conflict("the API already has a plan named %q; nothing was created", clierr.Sanitize(o.name)).
			WithHint("list its plans with 'gctl apim plan list <apiId>', or give another --name (the plan id is in error.details.id)").
			WithDetails(map[string]any{"id": existing})
	}

	if !o.dryRun {
		return createPlan(f, apiID, body)
	}

	shown, err := redact.JSON(maskGivenKey(body))
	if err != nil {
		return err
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	path := client.V2Path(f.Resolved.Env, "apis/"+apiID+"/plans")

	if f.OutputFormat == printer.FormatTable {
		p.PrintMessage("Would POST %s (no plan of the API is named %q).", path, clierr.Sanitize(o.name))
		p.PrintMessage("Body: %s", string(shown))

		return nil
	}

	return p.PrintDetail(map[string]any{
		"dryRun": true, "action": "create", "method": "POST", "path": path, "nameFree": true, "body": json.RawMessage(shown),
	})
}

// givenKey returns the key of a JWT configuration whose key resolver is
// GIVEN_KEY: resolverParameter then holds the key itself (an HMAC shared
// secret), under a name no redaction rule knows.
func givenKey(cfg map[string]any) string {
	if resolver, _ := cfg["publicKeyResolver"].(string); !strings.EqualFold(resolver, "GIVEN_KEY") {
		return ""
	}

	key, _ := cfg["resolverParameter"].(string)
	if redact.IsReference(key) {
		return ""
	}

	return key
}

// maskGivenKey masks a GIVEN_KEY resolverParameter in a plan body printed
// by --dry-run.
func maskGivenKey(body json.RawMessage) json.RawMessage {
	var b map[string]any
	if json.Unmarshal(body, &b) != nil {
		return body
	}

	sec, _ := b["security"].(map[string]any)
	cfg, _ := sec["configuration"].(map[string]any)

	if givenKey(cfg) == "" {
		return body
	}

	cfg["resolverParameter"] = redact.Mask
	out, _ := json.Marshal(b)

	return out
}

// planNamed returns the id of a plan of the API that is not CLOSED and has
// exactly this name, "" if none. The statuses are named: the server lists
// only PUBLISHED plans when none is given, and a new plan is STAGING.
func planNamed(f *factory.Factory, apiID, name string) (string, error) {
	items, err := apim.FetchAllPages(func(page int) (*apim.PaginatedResponse, error) {
		return f.APIM().ListPlans(apiID, apim.ListPlansParams{Page: page, PerPage: 100, Status: "STAGING,PUBLISHED,DEPRECATED"})
	})
	if err != nil {
		return "", err
	}

	for _, it := range items {
		var pl struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Status string `json:"status"`
		}

		if json.Unmarshal(it, &pl) == nil && pl.Name == name && !strings.EqualFold(pl.Status, "CLOSED") {
			return pl.ID, nil
		}
	}

	return "", nil
}

func runCreate(f *factory.Factory, apiID, file string) error {
	body, err := cmdutil.ReadJSONInput(file, f.IOStreams.In)
	if err != nil {
		return err
	}

	aiop.RegisterSecretsJSON(body)

	return createPlan(f, apiID, body)
}

func createPlan(f *factory.Factory, apiID string, body json.RawMessage) error {
	data, err := f.APIM().CreatePlan(apiID, body)
	if err != nil {
		return err
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if f.OutputFormat != printer.FormatTable {
		return p.PrintDetail(data)
	}

	return printPlanDetail(p, data)
}
