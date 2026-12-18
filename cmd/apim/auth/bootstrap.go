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

package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/redact"
	"gravitee.io/gctl/internal/secretout"
)

type bootstrapOptions struct {
	factory       *factory.Factory
	apimURL       string
	username      string
	password      string
	passwordStdin bool
	tokenName     string
	org           string
	contextName   string
	save          bool
}

type bootstrapClient interface {
	Do(req *http.Request) (*http.Response, error)
}

func newBootstrapCmd(f *factory.Factory) *cobra.Command {
	opts := &bootstrapOptions{factory: f}

	cmd := &cobra.Command{
		Use:   "bootstrap",
		Short: "Mint a Personal Access Token from username + password",
		Long: `Bootstrap a Personal Access Token (PAT) on a fresh APIM stack where no
PAT is available yet. POSTs to /management/organizations/{org}/user/tokens
authenticated with HTTP basic auth (e.g. admin/admin) to mint a PAT for the
authenticated user.

Useful for local-stack first-time CLI setup, avoiding the manual curl that's
currently required before 'gctl login apim'.

With --save the token goes to the config file only. Without it, the token is
written to a new file with mode 0600 under ~/.gctl/secrets and only the path is
printed (on stderr); --show-secrets prints the token instead.`,
		Example: `  gctl apim auth bootstrap --url http://localhost:8083 --user admin --password-stdin --save
  gctl apim auth bootstrap --user admin --password-stdin --token-name ci-token --context apim-restapi --save`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return opts.run(cmd.Context(), &http.Client{Timeout: 30 * time.Second})
		},
	}

	cmd.Flags().StringVar(&opts.apimURL, "url", "", "APIM management URL (falls back to current context's APIM URL)")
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

	tokenValue, tokenID, err := mintToken(ctx, httpClient, o.apimURL, o.org, o.username, pw, o.tokenName)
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
	if o.apimURL != "" {
		o.apimURL = strings.TrimRight(o.apimURL, "/")
		return nil
	}

	if o.factory.Resolved != nil && o.factory.Resolved.URL != "" {
		o.apimURL = strings.TrimRight(o.factory.Resolved.URL, "/")
		return nil
	}

	return fmt.Errorf("no APIM URL: pass --url or configure a context with 'gctl login apim'")
}

// tokenExists reports a 400 token.alreadyExists: the user already has a
// token with this name.
func tokenExists(status int, body []byte) bool {
	return status == http.StatusBadRequest && bytes.Contains(body, []byte("token.alreadyExists"))
}

func mintToken(ctx context.Context, httpClient bootstrapClient, apimURL, org, username, password, tokenName string) (value, id string, err error) {
	body, _ := json.Marshal(map[string]string{"name": tokenName})
	path := fmt.Sprintf("%s/management/organizations/%s/user/tokens", apimURL, url.PathEscape(org))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, path, bytes.NewReader(body))
	if err != nil {
		return "", "", fmt.Errorf("build token request: %w", err)
	}
	req.SetBasicAuth(username, password)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("token request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return "", "", fmt.Errorf("token mint failed: the server answered a redirect (status %d), which is not followed; "+
			"check the URL (scheme, host and path prefix)", resp.StatusCode)
	}

	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		if tokenExists(resp.StatusCode, raw) {
			return "", "", fmt.Errorf("token mint failed: this user already has a token named %q; nothing was created\n"+
				"Hint: pass another --token-name, or revoke the old token (console: user menu > Tokens, or "+
				"'gctl apim user token list <userId>' then 'gctl apim user token delete <userId> <tokenId>')", tokenName)
		}

		return "", "", fmt.Errorf("token mint failed (status %d): %s", resp.StatusCode, failureBody(raw))
	}

	var payload struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", "", fmt.Errorf("parse token response: %w", err)
	}
	if payload.Token == "" {
		return "", "", fmt.Errorf("token response missing token value")
	}
	return payload.Token, payload.ID, nil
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
	if ctx.APIM == nil {
		ctx.APIM = &config.ProductConfig{}
	}
	ctx.APIM.URL = o.apimURL
	ctx.APIM.Token = token
	if ctx.Org == "" {
		ctx.Org = o.org
	}

	return cfg.SaveTo(o.factory.ConfigPath)
}
