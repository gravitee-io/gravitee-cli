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

package client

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
)

// HTTPClient implements GraviteeClient using net/http.
type HTTPClient struct {
	httpClient        *http.Client
	debugOut          io.Writer
	baseURL           string
	token             string
	userAgent         string
	invocationID      string
	debug             bool
	hardened          bool
	allowInsecureHTTP bool
}

// HTTPClientConfig holds the configuration for creating an HTTPClient. The
// zero value of every field added for the ai subtree keeps the historical
// behaviour, so apim/am callers are unchanged.
type HTTPClientConfig struct {
	DebugOut io.Writer
	BaseURL  string
	Token    string
	// Version, when set, sends "User-Agent: gctl/<Version>" (SEC-12).
	Version string
	// Agent is appended to the User-Agent as " (agent=<Agent>)" when it
	// matches ^[A-Za-z0-9._-]{1,32}$; any other value is dropped.
	Agent string
	// InvocationID, when set, is sent as X-Gctl-Invocation-Id.
	InvocationID string
	Debug        bool
	// Hardened pins the bearer to the context host (SEC-08): proxy
	// environment variables are ignored, redirects are refused, bodies are capped at MaxResponseBytes, plain http is refused
	// for non-loopback hosts unless AllowInsecureHTTP, and the --debug token
	// mask has a constant length.
	Hardened          bool
	AllowInsecureHTTP bool
}

// NewHTTPClient creates a new HTTPClient.
func NewHTTPClient(cfg HTTPClientConfig) *HTTPClient {
	c := &HTTPClient{
		baseURL:           strings.TrimRight(cfg.BaseURL, "/"),
		token:             cfg.Token,
		httpClient:        &http.Client{Timeout: 30 * time.Second},
		debug:             cfg.Debug,
		debugOut:          cfg.DebugOut,
		invocationID:      cfg.InvocationID,
		hardened:          cfg.Hardened,
		allowInsecureHTTP: cfg.AllowInsecureHTTP,
	}

	if cfg.Version != "" {
		c.userAgent = UserAgent(cfg.Version, cfg.Agent)
	}

	if cfg.Hardened {
		// Never use a proxy from HTTP_PROXY/HTTPS_PROXY: it would receive
		// the bearer (in clear text for an http:// context such as
		// *.localhost, which Go does not exempt) and could answer as the
		// server. The context host is the only outbound host (SEC-08, SEC-12).
		c.httpClient.Transport = directTransport()

		// Never follow a redirect: Go re-sends Authorization when only the
		// hostname matches, even https -> http. doRequest turns the 3xx into
		// a RedirectError.
		c.httpClient.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}

	return c
}

// directTransport is a clone of the default transport that never proxies.
func directTransport() *http.Transport {
	if def, ok := http.DefaultTransport.(*http.Transport); ok {
		t := def.Clone()
		t.Proxy = nil

		return t
	}

	return &http.Transport{}
}

// V2Path builds a v2 management API path.
func V2Path(envID string, path string) string {
	return fmt.Sprintf("/management/v2/environments/%s/%s", envID, strings.TrimLeft(path, "/"))
}

// V1Path builds a v1 management API path.
func V1Path(orgID string, envID string, path string) string {
	return fmt.Sprintf("/management/organizations/%s/environments/%s/%s", orgID, envID, strings.TrimLeft(path, "/"))
}

// AMEnvPath builds an AM environment-scoped API path.
func AMEnvPath(orgID, envID, path string) string {
	return fmt.Sprintf("/management/organizations/%s/environments/%s/%s", orgID, envID, strings.TrimLeft(path, "/"))
}

// AMDomainPath builds an AM domain-scoped API path.
func AMDomainPath(orgID, envID, domainID, path string) string {
	return fmt.Sprintf("/management/organizations/%s/environments/%s/domains/%s/%s", orgID, envID, domainID, strings.TrimLeft(path, "/"))
}

func (c *HTTPClient) Get(path string) ([]byte, error) {
	return c.doRequest(http.MethodGet, path, nil)
}

func (c *HTTPClient) Post(path string, body any) ([]byte, error) {
	return c.doRequest(http.MethodPost, path, body)
}

func (c *HTTPClient) Put(path string, body any) ([]byte, error) {
	return c.doRequest(http.MethodPut, path, body)
}

func (c *HTTPClient) Patch(path string, body any) ([]byte, error) {
	return c.doRequest(http.MethodPatch, path, body)
}

func (c *HTTPClient) Delete(path string) error {
	_, err := c.doRequest(http.MethodDelete, path, nil)

	return err
}

func (c *HTTPClient) doRequest(method, path string, body any) ([]byte, error) {
	return c.doRequestWithHeaders(method, path, body, nil)
}

// doRequestWithHeaders is doRequest plus extra request headers (If-Match,
// ifmatch.go). Extra headers never replace Authorization, Content-Type,
// User-Agent or the invocation id: those are set after them.
func (c *HTTPClient) doRequestWithHeaders(method, path string, body any, extra http.Header) ([]byte, error) {
	data, _, err := c.doRequestFull(method, path, body, extra)

	return data, err
}

// doRequestFull is doRequestWithHeaders that also returns the response
// headers of a successful request (the ETag of a read, etag.go).
func (c *HTTPClient) doRequestFull(method, path string, body any, extra http.Header) ([]byte, http.Header, error) {
	target := c.baseURL + path

	if c.hardened && !c.allowInsecureHTTP {
		if err := CheckTransportSecurity(c.baseURL); err != nil {
			return nil, nil, err
		}
	}

	var reqBody io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to marshal request body: %w", err)
		}

		reqBody = bytes.NewReader(data)
	}

	req, err := http.NewRequestWithContext(context.Background(), method, target, reqBody)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create request: %w", err)
	}

	c.setHeaders(req, extra)

	if c.debug && c.debugOut != nil {
		c.logRequest(method, debugURL(target))
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, nil, &TransportError{Err: err, Debug: c.debug}
	}
	defer resp.Body.Close()

	respBody, err := c.readBody(resp.Body)
	if err != nil {
		return nil, nil, err
	}

	if c.debug && c.debugOut != nil {
		c.logResponse(resp.StatusCode)
	}

	if c.hardened && resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return nil, nil, &RedirectError{Status: resp.StatusCode, LocationHost: locationHost(resp.Header.Get("Location"))}
	}

	if resp.StatusCode >= 400 {
		return nil, nil, MapHTTPError(resp.StatusCode, respBody)
	}

	return respBody, resp.Header, nil
}

// setHeaders adds the extra headers, then sets the ones gctl owns, so an
// extra header can never replace them.
func (c *HTTPClient) setHeaders(req *http.Request, extra http.Header) {
	for k, vs := range extra {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}

	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")

	if c.userAgent != "" {
		req.Header.Set("User-Agent", c.userAgent)
	}

	if c.invocationID != "" {
		req.Header.Set(InvocationIDHeader, c.invocationID)
	}
}

// readBody reads the response body; hardened clients cap it and fail rather
// than return a partial body.
func (c *HTTPClient) readBody(body io.Reader) ([]byte, error) {
	if !c.hardened {
		data, err := io.ReadAll(body)
		if err != nil {
			return nil, fmt.Errorf("failed to read response: %w", err)
		}

		return data, nil
	}

	data, err := io.ReadAll(io.LimitReader(body, MaxResponseBytes+1))
	if err != nil {
		return nil, &TransportError{Err: err, Debug: c.debug}
	}

	if int64(len(data)) > MaxResponseBytes {
		return nil, &BodyTooLargeError{Limit: MaxResponseBytes}
	}

	return data, nil
}

func locationHost(location string) string {
	u, err := url.Parse(location)
	if err != nil {
		return ""
	}

	return u.Hostname()
}

// debugURL is the request URL as --debug shows it: scheme, host, any base
// path prefix and the API path, so a missing reverse-proxy prefix is
// visible. Userinfo is never shown.
func debugURL(target string) string {
	u, err := url.Parse(target)
	if err != nil || u.User == nil {
		return target
	}

	u.User = nil

	return u.String()
}

func (c *HTTPClient) logRequest(method, path string) {
	maskedToken := maskToken(c.token)
	if c.hardened {
		maskedToken = ConstantMask(c.token)
	}
	fmt.Fprintf(c.debugOut, "> %s %s\n> Authorization: Bearer %s\n>\n", method, path, maskedToken)
}

func (c *HTTPClient) logResponse(status int) {
	fmt.Fprintf(c.debugOut, "< HTTP %d\n<\n", status)
}

func maskToken(token string) string {
	if len(token) <= 3 {
		return "***"
	}

	return strings.Repeat("*", len(token)-3) + token[len(token)-3:]
}
