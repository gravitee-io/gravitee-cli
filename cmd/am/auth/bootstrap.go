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

// Package auth provides first-mile authentication helpers — notably
// `am auth bootstrap`, which mints a Personal Access Token from a username +
// password on a fresh AM stack where no PAT is available yet.
package auth

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/redact"
	"gravitee.io/gctl/internal/secretout"
)

const sessionCookieName = "Auth-Graviteeio-AM"

type bootstrapOptions struct {
	factory       *factory.Factory
	amURL         string
	username      string
	password      string
	passwordStdin bool
	tokenName     string
	org           string
	contextName   string
	save          bool
}

// bootstrapClient is the minimal interface bootstrap needs — defined so
// tests can stub HTTP without spinning up a server.
type bootstrapClient interface {
	Do(req *http.Request) (*http.Response, error)
}

func newBootstrapCmd(f *factory.Factory) *cobra.Command {
	opts := &bootstrapOptions{factory: f}

	cmd := &cobra.Command{
		Use:   "bootstrap",
		Short: "Mint a Personal Access Token from username + password",
		Long: `Bootstrap a Personal Access Token (PAT) on a fresh AM stack where no
PAT is available yet. Performs a form login at /management/auth/login, captures
the session cookie, then POSTs to /organizations/{org}/users/{userId}/tokens to
mint a PAT.

Useful for local-stack first-time CLI setup (e.g. the default admin user), avoiding
the UI click-through that's currently required before 'gctl login am'.

With --save the token goes to the config file only. Without it, the token is
written to a new file with mode 0600 under ~/.gctl/secrets and only the path is
printed (on stderr); --show-secrets prints the token instead.`,
		Example: `  gctl am auth bootstrap --url http://localhost:8093 --user admin --password-stdin --save
  gctl am auth bootstrap --user admin --password-stdin --token-name ci-token --save`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return opts.run(cmd.Context(), newLoginClient())
		},
	}

	cmd.Flags().StringVar(&opts.amURL, "url", "", "AM management URL (falls back to current context's AM URL)")
	cmd.Flags().StringVar(&opts.username, "user", "", "Username (required)")
	cmd.Flags().StringVar(&opts.password, "password", "", "Password (use --password-stdin to avoid leaks)")
	cmd.Flags().BoolVar(&opts.passwordStdin, "password-stdin", false, "Read password from stdin")
	cmd.Flags().StringVar(&opts.tokenName, "token-name", "gctl", "Name to give the minted PAT")
	cmd.Flags().StringVar(&opts.org, "org", config.DefaultOrg, "Organization ID")
	cmd.Flags().StringVar(&opts.contextName, "context", "", "Context name to update when --save is set (defaults to current context)")
	cmd.Flags().BoolVar(&opts.save, "save", false, "Write the minted PAT into ~/.gctl/config.yaml for the chosen context")
	_ = cmd.MarkFlagRequired("user")

	return cmd
}

// newLoginClient does not follow redirects. AM's /management/auth/login
// returns a 302 with a Location header that can be invalid (e.g.
// /managementnull) when no redirect_uri form param is supplied. The auth
// cookies are already on the 302 response; following the redirect loses them
// and surfaces a misleading 404.
func newLoginClient() *http.Client {
	return &http.Client{
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func MintPAT(ctx context.Context, amURL, org, username, password, tokenName string) (string, error) {
	return mintPAT(ctx, newLoginClient(), amURL, org, username, password, tokenName)
}

func mintPAT(ctx context.Context, httpClient bootstrapClient, amURL, org, username, password, tokenName string) (string, error) {
	cookie, err := loginAndGetCookie(ctx, httpClient, amURL, username, password)
	if err != nil {
		return "", err
	}

	userID, err := lookupCurrentUserID(httpClient, amURL, org, cookie)
	if err != nil {
		return "", err
	}

	token, _, err := mintToken(ctx, httpClient, amURL, org, userID, cookie, tokenName)

	return token, err
}

func (o *bootstrapOptions) run(ctx context.Context, httpClient bootstrapClient) error {
	if err := o.resolveURL(); err != nil {
		return err
	}

	pw, err := cmdutil.ResolvePassword(
		o.password,
		o.passwordStdin,
		fmt.Sprintf("Password for %s: ", o.username),
		o.factory.IOStreams.In,
		o.factory.IOStreams.Err,
	)
	if err != nil {
		return err
	}

	cookie, err := loginAndGetCookie(ctx, httpClient, o.amURL, o.username, pw)
	if err != nil {
		return err
	}

	userID, err := lookupCurrentUserID(httpClient, o.amURL, o.org, cookie)
	if err != nil {
		return err
	}

	tokenValue, tokenID, err := mintToken(ctx, httpClient, o.amURL, o.org, userID, cookie, o.tokenName)
	if err != nil {
		return err
	}

	out := o.factory.IOStreams.Out

	// With --save the token goes to the config file only: it is never
	// printed, so it cannot land in a terminal log or an agent transcript.
	if o.save {
		if saveErr := o.saveTokenToConfig(tokenValue); saveErr != nil {
			return fmt.Errorf("minted PAT %q (ID: %s) but could not save it, so revoke it and retry: %w", o.tokenName, tokenID, saveErr)
		}
		fmt.Fprintf(out, "Minted PAT %q (ID: %s) and saved it to context %q in %s. The token value is not printed.\n",
			o.tokenName, tokenID, o.effectiveContext(), o.factory.ConfigPath)

		return nil
	}

	fmt.Fprintf(out, "Minted PAT %q (ID: %s).\n", o.tokenName, tokenID)

	// Without --save the token is shown once: it goes to a new 0600 file
	// (the one rule for secrets in output), or is printed with
	// --show-secrets.
	if o.factory.ShowSecrets {
		fmt.Fprintln(out)
		fmt.Fprintln(out, "Token value (store it now — it will not be shown again; use --save to keep it off the screen):")
		fmt.Fprintf(out, "  %s\n", tokenValue)

		return nil
	}

	_, err = secretout.Deliver(o.factory.IOStreams.Err, []secretout.Secret{secretout.New(tokenValue)},
		secretout.Delivery{What: "the token", ID: o.tokenName, Once: true})

	return err
}

// failureBody is a server error body made safe to show: secrets masked,
// control characters escaped, and cut to 200 characters.
func failureBody(raw []byte) string {
	red, err := redact.JSON(raw)
	if err != nil {
		red = []byte(redact.String(string(raw)))
	}

	return redact.Truncate(redact.Sanitize(strings.TrimSpace(string(red))), 200)
}

func (o *bootstrapOptions) resolveURL() error {
	if o.amURL != "" {
		o.amURL = strings.TrimRight(o.amURL, "/")
		return nil
	}

	if o.factory.Resolved != nil && o.factory.Resolved.URL != "" {
		o.amURL = strings.TrimRight(o.factory.Resolved.URL, "/")
		return nil
	}

	return fmt.Errorf("no AM URL: pass --url or configure a context with 'gctl login am'")
}

func loginAndGetCookie(ctx context.Context, httpClient bootstrapClient, amURL, username, password string) (string, error) {
	form := url.Values{}
	form.Set("username", username)
	form.Set("password", password)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, amURL+"/management/auth/login", strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("build login request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("login request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return "", fmt.Errorf("login failed (status %d): %s", resp.StatusCode, failureBody(body))
	}

	for _, c := range resp.Cookies() {
		if c.Name == sessionCookieName && c.Value != "" {
			return c.Value, nil
		}
	}

	if loc, err := url.Parse(resp.Header.Get("Location")); err == nil && loc.Query().Has("error") {
		return "", fmt.Errorf("login failed: AM rejected the username or password")
	}

	return "", fmt.Errorf("login succeeded but no %s cookie returned", sessionCookieName)
}

// lookupCurrentUserID extracts the user id from the session JWT. The AM
// session cookie value is "Bearer <jwt>"; the JWT's `sub` claim is the
// user id we need to mint a PAT against. We parse the cookie locally
// rather than making a second HTTP call because no /user-style endpoint
// is consistently available across AM versions.
//
// httpClient, amURL, org are kept in the signature to preserve the
// existing test seams and call-site shape.
func lookupCurrentUserID(_ bootstrapClient, _, _, cookie string) (string, error) {
	jwt := strings.TrimPrefix(cookie, "Bearer ")
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return "", fmt.Errorf("session cookie is not a JWT (expected 3 segments, got %d)", len(parts))
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		// some encoders pad; try standard urlsafe
		payload, err = base64.URLEncoding.DecodeString(parts[1])
		if err != nil {
			return "", fmt.Errorf("decode JWT payload: %w", err)
		}
	}
	var claims struct {
		Sub string `json:"sub"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return "", fmt.Errorf("parse JWT claims: %w", err)
	}
	if claims.Sub == "" {
		return "", fmt.Errorf("JWT missing sub claim")
	}
	return claims.Sub, nil
}

func mintToken(ctx context.Context, httpClient bootstrapClient, amURL, org, userID, cookie, tokenName string) (value, id string, err error) {
	body, _ := json.Marshal(map[string]string{"name": tokenName})
	path := fmt.Sprintf("%s/management/organizations/%s/users/%s/tokens",
		amURL, url.PathEscape(org), url.PathEscape(userID))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, path, bytes.NewReader(body))
	if err != nil {
		return "", "", fmt.Errorf("build token request: %w", err)
	}
	// Use the session JWT as a Bearer token. Cookie auth requires an
	// X-Xsrf-Token header on POSTs which we don't capture; Bearer auth
	// skips the CSRF check entirely.
	req.Header.Set("Authorization", cookie)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("token request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return "", "", fmt.Errorf("token mint failed (status %d): %s", resp.StatusCode, failureBody(raw))
	}

	var payload struct {
		ID string `json:"id"`
		// AM mgmt-api emits `tokenId` (newer) — keep `id` as fallback.
		TokenID string `json:"tokenId"`
		Token   string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", "", fmt.Errorf("parse token response: %w", err)
	}
	if payload.Token == "" {
		return "", "", fmt.Errorf("token response missing token value")
	}
	tokenID := payload.TokenID
	if tokenID == "" {
		tokenID = payload.ID
	}
	return payload.Token, tokenID, nil
}

func (o *bootstrapOptions) effectiveContext() string {
	if o.contextName != "" {
		return config.NormalizeContextName(o.contextName)
	}
	if o.factory.Config != nil && o.factory.Config.Current != "" {
		return o.factory.Config.Current
	}
	return "default"
}

func (o *bootstrapOptions) saveTokenToConfig(token string) error {
	if o.factory.ConfigPath == "" {
		return fmt.Errorf("--save requires a config file path; none configured")
	}

	cfg := o.factory.Config
	if cfg == nil {
		cfg = &config.Config{Contexts: map[string]*config.Context{}}
		o.factory.Config = cfg
	}

	ctxName := o.effectiveContext()
	ctx := cfg.EnsureContext(ctxName)
	if cfg.Current == "" {
		cfg.Current = ctxName
	}
	if ctx.AM == nil {
		ctx.AM = &config.ProductConfig{}
	}
	ctx.AM.URL = o.amURL
	ctx.AM.Token = token
	if ctx.Org == "" {
		ctx.Org = o.org
	}

	return cfg.SaveTo(o.factory.ConfigPath)
}
