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

package mcpserver

import (
	"net"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/mcpcli"
)

// oauthAuthType is the authType AIM stores an OAuth discovery client under
// (the console sends it; spike WP3-R2-2).
const oauthAuthType = "oauth2"

// oauthFlags are the OAuth 2.0 client-credentials flags of an import.
type oauthFlags struct {
	clientID, tokenURL, scope, secret string
	secretStdin                       bool
}

func (o oauthFlags) set() bool { return o.clientID != "" }

// check refuses an incomplete OAuth client, or one combined with what AIM
// or gctl cannot use with it, before anything is read or sent.
func (o oauthFlags) check(header, local bool) error {
	if o.clientID == "" && o.tokenURL == "" && o.scope == "" && !o.secretStdin {
		return nil
	}

	if o.clientID == "" || o.tokenURL == "" || !o.secretStdin {
		return clierr.Usage("--oauth-client-id, --oauth-token-url and --oauth-client-secret-stdin go together")
	}

	if header {
		// AIM answers 400 discover.input.invalid (spike WP3-R2-2).
		return clierr.Usage("an OAuth client and --auth-header-stdin cannot be combined")
	}

	if local {
		return clierr.Usage("an OAuth client is used by the control plane: drop --discover-locally").
			WithHint("local discovery sends only a header credential (--auth-header-stdin)")
	}

	if err := checkHTTPURL("--oauth-token-url", o.tokenURL); err != nil {
		return err
	}

	return nil
}

// addImportR2Flags registers --endpoint and the OAuth client flags of
// 'mcp-server import' (completion r2s1).
func addImportR2Flags(cmd *cobra.Command, stored *string, oauth *oauthFlags) {
	cmd.Flags().StringVar(stored, "endpoint", "", "Endpoint URL to store with the server (default: --url)")
	cmd.Flags().StringVar(&oauth.clientID, "oauth-client-id", "", "OAuth client id for discovery (client credentials; stored)")
	cmd.Flags().StringVar(&oauth.tokenURL, "oauth-token-url", "", "OAuth token URL of the client (stored)")
	cmd.Flags().StringVar(&oauth.scope, "oauth-scope", "", "OAuth scope to request (optional; stored)")
	cmd.Flags().BoolVar(&oauth.secretStdin, "oauth-client-secret-stdin", false, "Read the OAuth client secret from stdin (stored, never printed)")
}

// importChecks are the import flags checked before anything is read.
type importChecks struct {
	endpoint, transport, stored     string
	local, hdrStdin, allowLinkLocal bool
}

// importCredentials checks the import flags, then reads the header value
// and the OAuth client secret from stdin (one of them at most).
func importCredentials(f *factory.Factory, c importChecks, oauth *oauthFlags) (string, error) {
	if err := checkImportFlags(c.endpoint, c.transport, c.local, c.allowLinkLocal); err != nil {
		return "", err
	}

	if err := checkStoredEndpoint(c.stored); err != nil {
		return "", err
	}

	if err := oauth.check(c.hdrStdin, c.local); err != nil {
		return "", err
	}

	hdrValue, err := stdinHeader(f, c.hdrStdin)
	if err != nil {
		return "", err
	}

	if oauth.secretStdin {
		if oauth.secret, err = mcpcli.ReadStdinSecret(f, "oauth-client-secret-stdin"); err != nil {
			return "", err
		}
	}

	return hdrValue, nil
}

// checkStoredEndpoint checks --endpoint (empty: the discovered --url).
func checkStoredEndpoint(raw string) error {
	if raw == "" {
		return nil
	}

	return checkHTTPURL("--endpoint", raw)
}

// cleartextWarnings name the import credentials that would travel over
// plain http to a host that is not loopback (SEC-08's plaintext rule, as a
// warning: the control plane often reaches a local server or token
// endpoint at a host alias over plain http, e.g. host.docker.internal,
// which gctl cannot tell from a remote host; review SEC-WP3R2-05).
func cleartextWarnings(d discoverReq) []string {
	var out []string

	if d.oauth.set() && mcpcli.PlainHTTPRemote(d.oauth.tokenURL) {
		out = append(out, "--oauth-token-url "+mcpcli.Endpoint(d.oauth.tokenURL)+" is plain http to a host that is not "+
			"loopback: the OAuth client secret travels unencrypted to it (on this discovery, and on every resync and "+
			"test-connection)")
	}

	if d.hdrValue == "" && !d.oauth.set() {
		return out
	}

	urls := []string{d.endpoint}
	if d.stored != "" && d.stored != d.endpoint {
		urls = append(urls, d.stored)
	}

	for _, u := range urls {
		if mcpcli.PlainHTTPRemote(u) {
			out = append(out, "the upstream endpoint "+mcpcli.Endpoint(u)+" is plain http to a host that is not "+
				"loopback: the upstream credential travels unencrypted to it")
		}
	}

	return out
}

// checkHTTPURL requires an absolute http(s) URL without user info.
func checkHTTPURL(flag, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return clierr.Usage("%s must be an absolute http(s) URL without user info", flag)
	}

	return mcpcli.CheckURLHost(flag, raw)
}

// privateHost reports a host the control plane may not reach or may refuse
// to contact: a name like localhost, a loopback, private or link-local
// address, or a name that only resolves inside a Docker network.
func privateHost(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}

	h := strings.ToLower(u.Hostname())
	if client.IsLoopbackHost(h) || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") {
		return true
	}

	ip := net.ParseIP(h)

	return ip != nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified())
}

// privateRefusal is the text some AIM builds answer for a private or
// loopback endpoint (the rough2 acceptance run): 400 with this message.
const privateRefusal = "private or loopback"

// discoverHint adds the --discover-locally hint to a control-plane
// discovery that failed for a private endpoint: AIM 4.14.3 answers 400
// discover.failed when it cannot reach the URL (spike WP3-R2-2), other
// builds refuse private and loopback addresses outright.
func discoverHint(err error, endpoint string) error {
	ce := clierr.Classify(err)
	if ce == nil || ce.HTTPStatus != 400 {
		return err
	}

	refused := strings.Contains(strings.ToLower(ce.ServerMessage), privateRefusal)
	if !refused && (ce.TechnicalCode != "discover.failed" || !privateHost(endpoint)) {
		return err
	}

	return ce.WithHint("the control plane runs elsewhere and cannot use " + mcpcli.Host(endpoint) + ": rerun with " +
		"--discover-locally (gctl contacts the server from this machine) and --endpoint <the URL the gateway reaches it " +
		"at, e.g. http://host.docker.internal:<port>/mcp>")
}

// importReadBack checks what the import stored: the --endpoint and, for an
// OAuth client, its id, authType and a stored secret.
func importReadBack(f *factory.Factory, id string, d discoverReq) error {
	if d.stored == "" && !d.oauth.set() {
		return nil
	}

	_, srv, err := getServer(f, id)
	if err != nil {
		return err
	}

	ext, _ := srv["extensions"].(map[string]any)
	if got := mcpcli.Str(ext, "endpoint"); d.stored != "" && got != d.stored {
		return mcpcli.ReadbackMismatch("the server stores the endpoint %s, not %s", mcpcli.Endpoint(got), mcpcli.Endpoint(d.storedEndpoint()))
	}

	if !d.oauth.set() {
		return nil
	}

	if mcpcli.Str(ext, "authType") != oauthAuthType || mcpcli.Str(ext, "oauthClientId") != d.oauth.clientID || !mcpcli.Bool(ext, "discoverySecretStored") {
		return mcpcli.ReadbackMismatch("the server does not store the OAuth client %s with its secret (authType %s)",
			aicmd.Cell(d.oauth.clientID), aicmd.Cell(mcpcli.Str(ext, "authType")))
	}

	return nil
}
