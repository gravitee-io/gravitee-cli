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

package oidctest

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/spf13/cobra"
	"gravitee.io/gctl/internal/factory"
)

func NewTestCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "test-oidc",
		Short: "OIDC testing utilities",
		Args:  cobra.NoArgs,
	}
	cmd.PersistentFlags().String("domain", "", "Domain ID (default: the domain set with 'gctl am set domain')")
	cmd.AddCommand(newDiscoverCmd(f))
	cmd.AddCommand(newLoginCmd(f))
	cmd.AddCommand(newClientCredsCmd(f))
	return cmd
}

func applyDomainFlag(cmd *cobra.Command, f *factory.Factory) {
	if domain, _ := cmd.Flags().GetString("domain"); domain != "" && f.Resolved != nil {
		f.Resolved.Domain = domain
	}
}

func decodeJWT(token string) (header, payload map[string]interface{}, err error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, nil, fmt.Errorf("invalid JWT: expected 3 parts, got %d", len(parts))
	}
	decode := func(s string) (map[string]interface{}, error) {
		b, decErr := base64.RawURLEncoding.DecodeString(s)
		if decErr != nil {
			return nil, decErr
		}
		var m map[string]interface{}
		if decErr := json.Unmarshal(b, &m); decErr != nil {
			return nil, decErr
		}
		return m, nil
	}
	header, err = decode(parts[0])
	if err != nil {
		return nil, nil, fmt.Errorf("failed to decode header: %w", err)
	}
	payload, err = decode(parts[1])
	if err != nil {
		return nil, nil, fmt.Errorf("failed to decode payload: %w", err)
	}
	return header, payload, nil
}

func truncateToken(token string, maxLen int) string {
	if len(token) <= maxLen {
		return token
	}
	return token[:maxLen] + "...(truncated)"
}

// validateGatewayURL rejects gateway URLs that look unsafe for sending
// credentials. Only http://localhost or 127.0.0.1 is allowed; everything else
// must be https.
func validateGatewayURL(gw string) error {
	u, err := url.Parse(gw)
	if err != nil {
		return fmt.Errorf("invalid gateway URL %q: %w", gw, err)
	}
	if u.Scheme != "https" && !isLoopback(u.Hostname()) {
		return fmt.Errorf("gateway URL %q must use https (got %s); credentials would be sent in cleartext", gw, u.Scheme)
	}
	return nil
}

// validateTokenEndpoint ensures the token endpoint advertised by discovery
// shares the same host as the gateway. This blocks credential exfiltration
// via tampered or compromised discovery documents.
func validateTokenEndpoint(tokenEndpoint, gw string) error {
	te, err := url.Parse(tokenEndpoint)
	if err != nil {
		return fmt.Errorf("invalid token_endpoint %q: %w", tokenEndpoint, err)
	}
	g, err := url.Parse(gw)
	if err != nil {
		return fmt.Errorf("invalid gateway URL %q: %w", gw, err)
	}
	if te.Scheme != "https" && !isLoopback(te.Hostname()) {
		return fmt.Errorf("token_endpoint %q must use https (got %s)", tokenEndpoint, te.Scheme)
	}
	if !strings.EqualFold(te.Hostname(), g.Hostname()) {
		return fmt.Errorf("token_endpoint host %q does not match gateway host %q — refusing to send credentials", te.Hostname(), g.Hostname())
	}
	return nil
}

func isLoopback(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}
