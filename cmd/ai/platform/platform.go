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

// Package platform holds `gctl ai platform` (wp1-discovery): the Gamma
// platform module's AM connection, AM environments and AM domains.
package platform

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aileaf"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/redact"
)

// amTokenKey is the request key that carries the AM access token in
// am-config writes: AmDtos$AmConnectionRequest of the platform 4.14.3
// module, the body of both PUT {PLAT}/am/am-config and POST …/_test (O-9).
// The server ignores an unknown key, so a wrong name would never send the
// token: live, a bogus token under this key makes _test fail with 401 while
// the same token under "accessToken" is dropped and the stored one is used
// (spikes.md WP1-C1). The GET reports only hasAccessToken.
const amTokenKey = "serviceAccountAccessToken"

// amConnectionKeys are the fields of AmConnectionRequest; baseUrl is
// @NotBlank on PUT (the _test route does not validate, and falls back to the
// stored connection for a field it does not get).
var amConnectionKeys = []string{
	"baseUrl", amTokenKey, "amOrganizationId", "environmentId", "defaultDomainId", "defaultDomainHrid", "gatewayUrl",
}

// NewPlatformCmd builds `gctl ai platform`.
func NewPlatformCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("platform", "Manage the Gamma platform settings (the AM connection)")
	aicmd.ROHelp(cmd, "Inspect the Gamma platform settings (the AM connection)", "")

	am := aicmd.GroupCmd("am", "Manage the platform AM connection")
	aicmd.ROHelp(am, "Inspect the platform AM connection", "")

	env := aicmd.GroupCmd("env", "Browse AM environments")
	env.AddCommand(aileaf.ListLeaf(f, aileaf.Help{
		Use: "list", Short: "List AM environments",
		Long:    "List the AM environments the platform AM connection can reach (GET {PLAT}/am/environments).",
		Example: "  gctl ai platform am env list -o json",
	}, aicmd.NoArgs, false, []aicmd.Column{aileaf.Col("ID", "id"), aileaf.Col("NAME", "name")},
		func(svc gamma.Service, _ []string, _ gamma.ListOpts) (gamma.Page, error) {
			return svc.PlatformAMEnvironments()
		}))

	am.AddCommand(
		aileaf.ReadLeaf(f, aileaf.Help{
			Use: "get", Short: "Show the platform AM connection (token redacted)",
			Long: "Show the AM connection Gamma uses: baseUrl, AM organization and environment, default domain and " +
				"gatewayUrl (GET {PLAT}/am/am-config). The access token is never returned: hasAccessToken is a boolean.",
			Example: "  gctl ai platform am get -o json",
		}, aicmd.NoArgs, func(svc gamma.Service, _ []string) ([]byte, error) { return svc.PlatformAMConfig() }),
		newSetCmd(f), newTestCmd(f), env, newDomainGroup(f))
	cmd.AddCommand(am)

	return cmd
}

func newDomainGroup(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("domain", "Browse AM domains")

	var listEnv, getEnv, epEnv string

	list := aileaf.ListLeaf(f, aileaf.Help{
		Use: "list", Short: "List AM domains",
		Long: "List the domains of an AM environment (GET {PLAT}/am/environments/{amEnvId}/domains). An environment " +
			"id AM does not hold exits 5.",
		Example: "  gctl ai platform am domain list --am-env <amEnvId> -o json",
	}, aicmd.NoArgs, false, []aicmd.Column{aileaf.Col("ID", "id"), aileaf.Col("HRID", "hrid"), aileaf.Col("NAME", "name")},
		func(svc gamma.Service, _ []string, _ gamma.ListOpts) (gamma.Page, error) {
			if err := requireEnv(listEnv); err != nil {
				return gamma.Page{}, err
			}

			page, err := svc.PlatformAMDomains(listEnv)

			return page, notFoundOr(svc, listEnv, "", err)
		})
	addEnvFlag(list, &listEnv)

	get := aileaf.ReadLeaf(f, aileaf.Help{
		Use: "get <domainId>", Short: "Show an AM domain",
		Long: "Show one AM domain {id, hrid, name} (GET {PLAT}/am/environments/{amEnvId}/domains/{domainId}). An " +
			"environment or domain id AM does not hold exits 5.",
		Example: "  gctl ai platform am domain get --am-env <amEnvId> <domainId> -o json",
	}, aicmd.ExactArgs("domainId"), func(svc gamma.Service, a []string) ([]byte, error) {
		if err := requireEnv(getEnv); err != nil {
			return nil, err
		}

		if err := aileaf.ValidateID("domain id", a[0]); err != nil {
			return nil, err
		}

		data, err := svc.PlatformAMDomain(getEnv, a[0])

		return data, notFoundOr(svc, getEnv, a[0], err)
	})
	addEnvFlag(get, &getEnv)

	eps := aileaf.ListLeaf(f, aileaf.Help{
		Use: "entrypoints <domainId>", Short: "List the entrypoints of an AM domain",
		Long: "List the gateway entrypoints of an AM domain (GET …/domains/{domainId}/entrypoints). An environment " +
			"or domain id AM does not hold exits 5.",
		Example: "  gctl ai platform am domain entrypoints --am-env <amEnvId> <domainId> -o json",
	}, aicmd.ExactArgs("domainId"), false, []aicmd.Column{
		aileaf.Col("ID", "id"), aileaf.Col("NAME", "name"), aileaf.Col("URL", "url"), aileaf.Col("DEFAULT", "defaultEntrypoint"),
	}, func(svc gamma.Service, a []string, _ gamma.ListOpts) (gamma.Page, error) {
		if err := requireEnv(epEnv); err != nil {
			return gamma.Page{}, err
		}

		if err := aileaf.ValidateID("domain id", a[0]); err != nil {
			return gamma.Page{}, err
		}

		page, err := svc.PlatformAMDomainEntrypoints(epEnv, a[0])

		return page, notFoundOr(svc, epEnv, a[0], err)
	})
	addEnvFlag(eps, &epEnv)

	cmd.AddCommand(list, get, eps)

	return cmd
}

// notFoundOr turns AIM's relay of an AM 403 into a not-found when the id is
// provably absent. The platform 4.14.3 module answers an AM environment or
// domain id that AM does not hold with 403 {code: am_upstream_error,
// upstreamStatus: 403, "Permission denied"}, not 404 (a product gap,
// spikes.md WP1-C8; the same relay as the AIM agent reads, WP1-C7). On that
// 403 the environments are listed and, for a domain, the environment's
// domains: when a list succeeds without the id, it exits 5; otherwise the
// 403 stands (exit 4).
func notFoundOr(svc gamma.Service, env, domain string, err error) error {
	if err == nil || !isAMUpstream403(err) {
		return err
	}

	envs, lerr := svc.PlatformAMEnvironments()
	if lerr != nil {
		return err
	}

	if !listed(envs, env) {
		return clierr.NotFound("the AM environment was not found").
			WithHint("run 'gctl ai platform am env list'; AM answers 403 for an id it does not hold")
	}

	if domain == "" {
		return err
	}

	domains, lerr := svc.PlatformAMDomains(env)
	if lerr != nil || listed(domains, domain) {
		return err
	}

	return clierr.NotFound("the AM domain was not found in the environment").
		WithHint("run 'gctl ai platform am domain list --am-env <amEnvId>'; AM answers 403 for an id it does not hold")
}

// listed reports whether a page holds an item with this id.
func listed(page gamma.Page, id string) bool {
	for _, raw := range page.Items {
		var item struct {
			ID string `json:"id"`
		}

		if json.Unmarshal(raw, &item) == nil && item.ID == id {
			return true
		}
	}

	return false
}

// isAMUpstream403 reports the relay of an AM 403 ({code: am_upstream_error});
// cmd/ai/identity has the same check for the AIM agent reads.
func isAMUpstream403(err error) bool {
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusForbidden {
		return false
	}

	var body struct {
		Code string `json:"code"`
	}

	return json.Unmarshal(apiErr.Body, &body) == nil && body.Code == "am_upstream_error"
}

func addEnvFlag(cmd *cobra.Command, v *string) {
	cmd.Flags().StringVar(v, "am-env", "", "AM environment id ('gctl ai platform am env list')")
}

func requireEnv(env string) error {
	if env == "" {
		return clierr.Usage("--am-env is required").WithHint("run 'gctl ai platform am env list'")
	}

	return aileaf.ValidateID("AM environment id", env)
}

// readAMConfig reads the -f body and, with --token-stdin, the token.
func readAMConfig(f *factory.Factory, file string, tokenStdin bool) (map[string]any, string, error) {
	if tokenStdin && file == "-" {
		return nil, "", clierr.Usage("-f - and --token-stdin both read stdin; pass -f a file")
	}

	body, err := aileaf.ReadJSONObject(f, file)
	if err != nil {
		return nil, "", err
	}

	for k := range body {
		if redact.IsSecretKey(k) {
			return nil, "", clierr.Usage("the file holds a secret field %q: pass the token with --token-stdin", clierr.Sanitize(k))
		}

		if !slices.Contains(amConnectionKeys, k) {
			return nil, "", clierr.Usage("the file has an unknown key %q: the server would ignore it", clierr.Sanitize(k)).
				WithHint("allowed keys: " + strings.Join(amConnectionKeys[:1], "") + ", " + strings.Join(amConnectionKeys[2:], ", "))
		}

		// Every AmConnectionRequest field is a String; null is accepted
		// (the same as leaving the key out).
		if _, ok := body[k].(string); !ok && body[k] != nil {
			return nil, "", clierr.Usage("the file's %q must be a string", clierr.Sanitize(k))
		}
	}

	token := ""
	if tokenStdin {
		if token, err = aileaf.ReadSecretStdin(f, "--token-stdin"); err != nil {
			return nil, "", err
		}

		// The server stores a token without text as no token: it would
		// clear the stored one (AmConnectionServiceImpl.encryptOrPreserve,
		// spikes.md WP1-R2S4).
		if strings.TrimSpace(token) == "" {
			return nil, "", clierr.Usage("--token-stdin read only whitespace: the server would clear the stored access token")
		}

		body[amTokenKey] = token
	}

	return body, token, nil
}

// amField is a connection field as the server stores it: "" for a missing
// or null value, baseUrl without trailing slashes (the save strips them).
func amField(m map[string]any, k string) string {
	v, _ := m[k].(string)
	if k == "baseUrl" {
		v = strings.TrimRight(v, "/")
	}

	return v
}

// amDiff compares a PUT body with the stored connection field by field,
// token excluded. The save replaces every field (AmConnectionServiceImpl.save
// copies each one from the request), so a field the file omits is cleared:
// changed lists every field that differs, cleared the ones the PUT empties.
func amDiff(body, stored map[string]any) (changed, cleared []string) {
	for _, k := range amConnectionKeys {
		if k == amTokenKey {
			continue
		}

		if b, s := amField(body, k), amField(stored, k); b != s {
			changed = append(changed, k)

			if b == "" {
				cleared = append(cleared, k)
			}
		}
	}

	return changed, cleared
}

// planBody is the body with the token masked, so a plan digest never
// depends on the secret.
func planBody(body map[string]any) map[string]any {
	out := make(map[string]any, len(body))
	for k, v := range body {
		out[k] = v
	}

	if _, ok := out[amTokenKey]; ok {
		out[amTokenKey] = redact.Mask
	}

	return out
}

//nolint:gocognit,cyclop,funlen // one linear validate → plan → confirm → write → read-back sequence, kept in one place so the order is reviewable
func newSetCmd(f *factory.Factory) *cobra.Command {
	var (
		opts       aicmd.ConfirmOpts
		file       string
		tokenStdin bool
	)

	cmd := &cobra.Command{
		Use:   "set",
		Short: "Replace the platform AM connection",
		Long: "Replace the AM connection Gamma uses (PUT {PLAT}/am/am-config) from a JSON file {baseUrl, " +
			"amOrganizationId, environmentId, defaultDomainId, defaultDomainHrid, gatewayUrl} of strings; baseUrl " +
			"(https, http only for a loopback host or the stored baseUrl, no userinfo) and amOrganizationId are " +
			"required and any other key is refused (exit 2). The PUT replaces every field: a field the file leaves " +
			"out is cleared, and the plan names it. The server strips trailing slashes from baseUrl. A file equal to " +
			"the stored connection, without --token-stdin, is reported as unchanged and nothing is sent. Without " +
			"--token-stdin the stored access token is kept. The access " +
			"token is read from stdin with --token-stdin, never from a flag or the file. This replaces an environment-wide credential, so it is " +
			"dangerous: confirm with --confirm <token> from --dry-run. The token binds the file's fields and the " +
			"current connection, never the access token value: a token from a --dry-run with one access token also " +
			"confirms a run with another. The command reads the connection back and exits 6 if a field differs from " +
			"the file (a left-out field must read back empty), or hasAccessToken is false after sending a token.",
		Example: "  gctl ai platform am set -f am.json --token-stdin --dry-run -o json < token.txt\n" +
			"  gctl ai platform am set -f am.json --token-stdin --confirm <token> < token.txt",
		Args: aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			body, token, err := readAMConfig(f, file, tokenStdin)
			if err != nil {
				return err
			}

			// The save refuses a blank amOrganizationId ("AM organization is
			// required"); baseUrl is @NotBlank.
			for _, k := range []string{"baseUrl", "amOrganizationId"} {
				if strings.TrimSpace(amField(body, k)) == "" {
					return clierr.Usage("the file needs %s; nothing was sent", k).
						WithHint("start from 'gctl ai platform am get -o json' and keep the fields you do not change")
				}
			}

			svc, err := aileaf.Service(f)
			if err != nil {
				return err
			}

			before, err := svc.PlatformAMConfig()
			if err != nil {
				return err
			}

			stored, _ := decodeObject(before)

			if err = checkAMBaseURL(amField(body, "baseUrl"), aileaf.Field(stored, "baseUrl")); err != nil {
				return err
			}

			changed, cleared := amDiff(body, stored)
			plan := aileaf.NewPlan(f, c, cmdmeta.TierDangerous)

			if token == "" && len(changed) == 0 {
				return amSetUnchanged(f, opts, plan, stored)
			}

			description := "keeps the stored access token"
			if token != "" {
				description = "replaces the access token"
			}

			if len(changed) > 0 {
				description = "changes " + strings.Join(changed, ", ") + "; " + description
			}

			plan.Add(aicmd.PlanItem{Action: "replace", Method: "PUT", Path: "{PLAT}/am/am-config", Kind: "AmConnection",
				Description: description, BeforeDigest: aicmd.BeforeDigest(before), BodyDigest: aicmd.BodyDigest(planBody(body))})
			plan.Add(aicmd.PlanItem{Action: "read-back", Method: "GET", Path: "{PLAT}/am/am-config"})

			if token != "" {
				plan.Note("the request carries an AM access token (read from stdin, never printed)")
			}

			if len(cleared) > 0 {
				plan.Note("the PUT replaces every field: the file leaves out " + strings.Join(cleared, ", ") +
					", which the server clears")
			}

			proceed, err := aicmd.Confirm(f, opts, plan)
			if !proceed || err != nil {
				return err
			}

			if _, werr := svc.PlatformSetAMConfig(body); werr != nil {
				return werr
			}

			after, err := svc.PlatformAMConfig()
			if err != nil {
				return err
			}

			got, err := aileaf.Decode(after)
			if err != nil {
				return err
			}

			gm, _ := got.(map[string]any)
			differ, _ := amDiff(body, gm)

			if has, _ := gm["hasAccessToken"].(bool); token != "" && !has {
				differ = append(differ, "hasAccessToken")
			}

			if len(differ) > 0 {
				return aileaf.ReadBackMismatch("fields " + strings.Join(differ, ", "))
			}

			has, _ := gm["hasAccessToken"].(bool)

			return aicmd.PrintAction(f, aicmd.Action{ID: "am-config", Status: "replaced", Target: target(f),
				Fields: map[string]any{"hasAccessToken": has}})
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "The AM connection as JSON (no token); - for stdin")
	cmd.Flags().BoolVar(&tokenStdin, "token-stdin", false, "Read the AM access token from stdin")
	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	cmdmeta.VerifiedOn(cmd, cmdmeta.VerifiedScratch) // drift check: proved on the scratch stack (07 P1b-8)

	return cmd
}

func newTestCmd(f *factory.Factory) *cobra.Command {
	var (
		opts       aicmd.ConfirmOpts
		file       string
		tokenStdin bool
	)

	cmd := &cobra.Command{
		Use:   "test",
		Short: "Test an AM connection without saving it",
		Long: "Ask Gamma to connect to AM with a candidate connection (POST {PLAT}/am/am-config/_test); nothing is " +
			"saved. The file takes the fields of 'platform am set'; a field it omits falls back to the stored " +
			"connection. Without --token-stdin the server uses the STORED access token, so the file may then only " +
			"name the stored baseUrl (or omit it): any other baseUrl exits 2 before a request, because the stored " +
			"environment-wide token would be sent to that host. With --token-stdin the token read from stdin is " +
			"used and baseUrl may be a new AM URL. baseUrl must be https (http only for a loopback host or the " +
			"stored baseUrl), without userinfo. The server makes an outbound call to the AM URL, so this is a " +
			"write-tier command that gctl-ro does not offer; the plan names the URL and which token is used. " +
			"Prints {ok, status, message}; exits 10 when AM refuses the connection (ok false).",
		Example: "  gctl ai platform am test -f am.json --token-stdin -o json < token.txt\n" +
			"  gctl ai platform am test -f am.json --dry-run -o json",
		Args: aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			body, token, err := readAMConfig(f, file, tokenStdin)
			if err != nil {
				return err
			}

			svc, err := aileaf.Service(f)
			if err != nil {
				return err
			}

			to, err := checkTestTarget(svc, body, token != "")
			if err != nil {
				return err
			}

			with := "the stored access token"
			if token != "" {
				with = "the access token from stdin"
			}

			plan := aileaf.NewPlan(f, c, cmdmeta.TierWrite)
			plan.Add(aicmd.PlanItem{Action: "test", Method: "POST", Path: "{PLAT}/am/am-config/_test", Kind: "AmConnection",
				Description: "outbound call from Gamma to " + to + " with " + with, BodyDigest: aicmd.BodyDigest(planBody(body))})

			proceed, err := aicmd.Confirm(f, opts, plan)
			if !proceed || err != nil {
				return err
			}

			data, err := svc.PlatformTestAMConfig(body)
			if err != nil {
				return err
			}

			if err := aileaf.PrintObject(f, data); err != nil {
				return err
			}

			return testOutcome(data)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "The candidate AM connection as JSON (no token)")
	cmd.Flags().BoolVar(&tokenStdin, "token-stdin", false, "Read the AM access token from stdin")
	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Idempotent(cmd, true)
	// The server sends an AM access token (the stored one by default) to the
	// URL of the file (SR-WP1C-01).
	cmdmeta.SecurityRelevant(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// amSetUnchanged is an am set whose file equals the stored connection and
// that carries no token: nothing is sent, no confirmation is needed (a dry
// run prints a plan with no item).
func amSetUnchanged(f *factory.Factory, opts aicmd.ConfirmOpts, plan *aicmd.Plan, stored map[string]any) error {
	plan.Note("no change: the file equals the stored connection and no token is sent, no PUT is sent")

	if opts.DryRun {
		_, err := aicmd.Confirm(f, opts, plan)

		return err
	}

	has, _ := stored["hasAccessToken"].(bool)

	return aicmd.PrintAction(f, aicmd.Action{ID: "am-config", Status: "unchanged", Target: target(f),
		Fields: map[string]any{"hasAccessToken": has}})
}

// decodeObject decodes a JSON object answer (nil when it is not one).
func decodeObject(data []byte) (map[string]any, error) {
	v, err := aileaf.Decode(data)
	m, _ := v.(map[string]any)

	return m, err
}

// checkTestTarget applies the baseUrl rules of am test and returns the URL
// the server will call, for the plan. A file without baseUrl tests the
// stored connection. Without a token from stdin the server uses the stored
// access token, so only the stored baseUrl is accepted (SR-WP1C-01).
func checkTestTarget(svc gamma.Service, body map[string]any, withToken bool) (string, error) {
	raw, has := body["baseUrl"]
	if !has {
		return "the stored AM URL", nil
	}

	u, _ := raw.(string)

	stored, err := storedBaseURL(svc)
	if err != nil {
		return "", err
	}

	if err := checkAMBaseURL(u, stored); err != nil {
		return "", err
	}

	if !withToken && !sameAMURL(u, stored) {
		return "", clierr.Usage("baseUrl is not the stored AM URL: without --token-stdin the server sends the stored " +
			"environment-wide access token to it; nothing was sent").
			WithHint("pass the access token for that AM with --token-stdin, or omit baseUrl to test the stored connection")
	}

	return clierr.Sanitize(u), nil
}

// storedBaseURL reads the baseUrl of the stored AM connection ("" when none).
func storedBaseURL(svc gamma.Service) (string, error) {
	data, err := svc.PlatformAMConfig()
	if err != nil {
		return "", err
	}

	var cfg struct {
		BaseURL string `json:"baseUrl"`
	}

	_ = json.Unmarshal(data, &cfg)

	return cfg.BaseURL, nil
}

// checkAMBaseURL is the URL rule of a baseUrl a file sets (exit 2): an
// absolute URL without userinfo, https, or http for a loopback host or the
// stored baseUrl (an in-network http AM URL the connection already uses).
func checkAMBaseURL(u, stored string) error {
	p, err := url.Parse(u)
	if err == nil && p.Host != "" && p.User == nil && p.Opaque == "" {
		switch strings.ToLower(p.Scheme) {
		case "https":
			return nil
		case "http":
			if sameAMURL(u, stored) || isLoopback(p.Hostname()) {
				return nil
			}
		}
	}

	return clierr.Usage("baseUrl must be an https URL (http only for a loopback host or the stored baseUrl), without userinfo; nothing was sent")
}

func sameAMURL(a, b string) bool {
	return b != "" && strings.TrimRight(a, "/") == strings.TrimRight(b, "/")
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}

	ip := net.ParseIP(host)

	return ip != nil && ip.IsLoopback()
}

// testOutcome maps the AmConnectionTestResultResponse {ok, status, message}
// to the exit code: ok false is a negative answer (exit 10).
func testOutcome(data []byte) error {
	var res struct {
		OK     *bool `json:"ok"`
		Status *int  `json:"status"`
	}

	if err := json.Unmarshal(data, &res); err != nil || res.OK == nil {
		return clierr.New(clierr.CodeError, "the AM connection test answer has no ok field")
	}

	if *res.OK {
		return nil
	}

	status := "no status"
	if res.Status != nil {
		status = "status " + strconv.Itoa(*res.Status)
	}

	return clierr.Findings("AM refused the candidate connection (%s); nothing was saved", status).
		WithHint("check baseUrl and the access token, then run 'gctl ai platform am test' again")
}

func target(f *factory.Factory) *aicmd.Target {
	t := aicmd.TargetOf(f)

	return &t
}
