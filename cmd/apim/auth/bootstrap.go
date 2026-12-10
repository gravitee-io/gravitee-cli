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
currently required before 'gctl login apim'.`,
		Example: `  gctl apim auth bootstrap --url http://localhost:8083 --user admin --password-stdin --save
  gctl apim auth bootstrap --url http://localhost:8083 --user admin --password adminadmin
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
	fmt.Fprintf(out, "Minted PAT %q (ID: %s).\n", o.tokenName, tokenID)
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Token value (store it now — it will not be shown again):")
	fmt.Fprintf(out, "  %s\n", tokenValue)

	if o.save {
		if err := o.saveTokenToConfig(tokenValue); err != nil {
			return err
		}
		fmt.Fprintln(out)
		fmt.Fprintf(out, "Saved to context %q in %s.\n", o.effectiveContext(), o.factory.ConfigPath)
	}

	return nil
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

	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return "", "", fmt.Errorf("token mint failed (status %d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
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
