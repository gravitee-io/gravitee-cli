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

// Package mcpdiscover is the credential-free MCP discovery client behind
// `gctl ai mcp-server import --discover-locally` (07 §7.2, SEC-08). It runs
// MCP initialize, tools/list, prompts/list and resources/list against an MCP
// server the control plane cannot reach, over Streamable HTTP.
//
// It never uses the Gravitee client or its bearer: it has its own
// http.Client (client.go) with redirects refused, no proxy, a timeout and a
// body cap. The only credential it can send is the upstream header the user
// passes for that server. Everything the server answers is untrusted: errors
// quote status codes only, never a body, and strings are cleaned of control
// and invisible characters before they are stored (SEC-10).
package mcpdiscover

import (
	"errors"
	"net/url"
	"strings"
	"unicode"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/redact"
)

// Limits of one discovery.
const (
	MaxResponseBytes = 5 << 20
	MaxPages         = 50
	MaxItems         = 2000
	// ProtocolVersion is the version gctl asks for in initialize.
	ProtocolVersion = "2025-11-25"
)

// Options describe one discovery.
type Options struct {
	URL         string
	HeaderName  string
	HeaderValue string
	// ClientVersion is sent as clientInfo.version.
	ClientVersion string
	// AllowLinkLocal lets discovery reach a link-local or cloud-metadata
	// address (refused by default, WP9-R1-09).
	AllowLinkLocal bool
}

// Result is the discover result shape AIM imports (McpDiscoverResult).
type Result struct {
	Capabilities    map[string]any `json:"capabilities"`
	ServerInfo      ServerInfo     `json:"serverInfo"`
	ProtocolVersion string         `json:"protocolVersion"`
	Instructions    string         `json:"instructions,omitempty"`
	Tools           []Tool         `json:"tools"`
	Prompts         []Prompt       `json:"prompts"`
	Resources       []Resource     `json:"resources"`
}

// ServerInfo names the server.
type ServerInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// Tool is one tools/list entry.
type Tool struct {
	InputSchema  map[string]any `json:"inputSchema"`
	OutputSchema map[string]any `json:"outputSchema,omitempty"`
	Annotations  map[string]any `json:"annotations,omitempty"`
	Name         string         `json:"name"`
	Description  string         `json:"description,omitempty"`
}

// Prompt is one prompts/list entry.
type Prompt struct {
	Name        string           `json:"name"`
	Description string           `json:"description,omitempty"`
	Arguments   []PromptArgument `json:"arguments,omitempty"`
}

// PromptArgument is one prompt argument.
type PromptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

// Resource is one resources/list entry.
type Resource struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

// ErrInsecureURL refuses plain http to a non-loopback host and any scheme
// other than http(s).
var ErrInsecureURL = errors.New("the MCP server URL must be https (plain http only to a loopback host)")

// CheckURL validates the server URL.
func CheckURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return nil, errors.New("the MCP server URL is not an absolute http(s) URL without user info")
	}

	switch u.Scheme {
	case "https":
		return u, nil
	case "http":
		if client.IsLoopbackHost(u.Hostname()) {
			return u, nil
		}
	}

	return nil, ErrInsecureURL
}

// clean removes control (except tab and newline) and invisible characters
// from an untrusted string.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}

		if unicode.IsControl(r) || redact.IsInvisible(r) {
			return -1
		}

		return r
	}, s)
}
