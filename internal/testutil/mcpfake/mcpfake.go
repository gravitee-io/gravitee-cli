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

// Package mcpfake is a fake MCP server (Streamable HTTP, JSON-RPC 2.0) for
// tests of local discovery: unit tests of internal/mcpdiscover and the live
// e2e M3b.1, where it plays a private MCP server the control plane cannot
// reach. It records the headers it receives (in memory only) so a test can
// prove that no Gravitee bearer was sent to it.
package mcpfake

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
)

// Options shape the fake.
type Options struct {
	Name      string
	Tools     int
	Prompts   int
	Resources int
	// PageSize splits tools/list into pages with nextCursor (0: one page).
	PageSize int
	// SSE answers requests as text/event-stream.
	SSE bool
	// RequireHeader / RequireValue make every request without that header
	// value answer 401.
	RequireHeader, RequireValue string
	// ToolDescription overrides the description of every tool (to test
	// sanitising).
	ToolDescription string
	// OAuthClientID / OAuthClientSecret turn on an OAuth 2.0
	// client-credentials token endpoint at /token. Every MCP request must
	// then carry "Authorization: Bearer <OAuthToken>".
	OAuthClientID, OAuthClientSecret, OAuthToken string
}

// Server is a running fake.
type Server struct {
	*httptest.Server
	opts Options
	mu   sync.Mutex
	auth []string
	seen []string
	// tokens records the scope of every token request that succeeded.
	tokens []string
}

// SessionID is the session id the fake hands out.
const SessionID = "fake-session-1"

// New starts a fake; the caller closes it.
func New(opts Options) *Server {
	if opts.Name == "" {
		opts.Name = "mcpfake"
	}

	if opts.OAuthClientID != "" && opts.OAuthToken == "" {
		opts.OAuthToken = "mcpfake-access-token"
	}

	s := &Server{opts: opts}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))

	return s
}

// AuthorizationHeaders returns every Authorization header value received.
func (s *Server) AuthorizationHeaders() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]string(nil), s.auth...)
}

// SetTools changes how many tools the fake lists from now on (an upstream
// that changed, for resync tests).
func (s *Server) SetTools(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.opts.Tools = n
}

// TokenRequests returns the scope of every token request the fake
// answered with a token, in order (empty string: no scope).
func (s *Server) TokenRequests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]string(nil), s.tokens...)
}

// TokenPath is where the fake serves its OAuth token endpoint.
const TokenPath = "/token"

// token answers a client-credentials token request: the client id and
// secret come from the form or from HTTP basic auth.
func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil || r.PostForm.Get("grant_type") != "client_credentials" {
		w.WriteHeader(http.StatusBadRequest)

		return
	}

	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}

	w.Header().Set("Content-Type", "application/json")

	if id != s.opts.OAuthClientID || secret != s.opts.OAuthClientSecret {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid_client"}`))

		return
	}

	s.mu.Lock()
	s.tokens = append(s.tokens, r.PostForm.Get("scope"))
	s.mu.Unlock()

	data, _ := json.Marshal(map[string]any{"access_token": s.opts.OAuthToken, "token_type": "Bearer", "expires_in": 300})
	_, _ = w.Write(data)
}

// authorized checks the required header and, with OAuth on, the bearer
// the token endpoint hands out.
func (s *Server) authorized(r *http.Request) bool {
	if s.opts.RequireHeader != "" && r.Header.Get(s.opts.RequireHeader) != s.opts.RequireValue {
		return false
	}

	return s.opts.OAuthClientID == "" || r.Header.Get("Authorization") == "Bearer "+s.opts.OAuthToken
}

// Methods returns the JSON-RPC methods received, in order.
func (s *Server) Methods() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]string(nil), s.seen...)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	if s.opts.OAuthClientID != "" && r.URL.Path == TokenPath && r.Method == http.MethodPost {
		s.token(w, r)

		return
	}

	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)

		return
	}

	var msg struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Cursor string `json:"cursor"`
		} `json:"params"`
	}

	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))

	s.mu.Lock()
	if a := r.Header.Get("Authorization"); a != "" {
		s.auth = append(s.auth, a)
	}
	s.mu.Unlock()

	if !s.authorized(r) {
		w.WriteHeader(http.StatusUnauthorized)

		return
	}

	if err := json.Unmarshal(body, &msg); err != nil {
		w.WriteHeader(http.StatusBadRequest)

		return
	}

	s.mu.Lock()
	s.seen = append(s.seen, msg.Method)
	s.mu.Unlock()

	if len(msg.ID) == 0 {
		w.WriteHeader(http.StatusAccepted)

		return
	}

	if msg.Method != "initialize" && r.Header.Get("Mcp-Session-Id") != SessionID {
		w.WriteHeader(http.StatusBadRequest)

		return
	}

	s.mu.Lock()
	result, ok := s.result(msg.Method, msg.Params.Cursor)
	s.mu.Unlock()

	out := map[string]any{"jsonrpc": "2.0", "id": msg.ID}
	if ok {
		out["result"] = result
	} else {
		out["error"] = map[string]any{"code": -32601, "message": "method not found"}
	}

	data, _ := json.Marshal(out)

	w.Header().Set("Mcp-Session-Id", SessionID)

	if s.opts.SSE {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", data)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

// result answers one method; the caller holds s.mu (SetTools may run
// concurrently).
func (s *Server) result(method, cursor string) (any, bool) {
	switch method {
	case "initialize":
		caps := map[string]any{}
		if s.opts.Tools > 0 {
			caps["tools"] = map[string]any{}
		}

		if s.opts.Prompts > 0 {
			caps["prompts"] = map[string]any{}
		}

		if s.opts.Resources > 0 {
			caps["resources"] = map[string]any{}
		}

		return map[string]any{
			"protocolVersion": "2025-11-25", "capabilities": caps,
			"serverInfo": map[string]any{"name": s.opts.Name, "version": "1.0.0"},
		}, true
	case "tools/list":
		return s.tools(cursor), true
	case "prompts/list":
		var ps []any
		for i := 1; i <= s.opts.Prompts; i++ {
			ps = append(ps, map[string]any{"name": "prompt" + strconv.Itoa(i), "arguments": []any{map[string]any{"name": "a"}}})
		}

		return map[string]any{"prompts": ps}, true
	case "resources/list":
		var rs []any
		for i := 1; i <= s.opts.Resources; i++ {
			rs = append(rs, map[string]any{"uri": "file:///r" + strconv.Itoa(i), "name": "r" + strconv.Itoa(i)})
		}

		return map[string]any{"resources": rs}, true
	}

	return nil, false
}

func (s *Server) tools(cursor string) map[string]any {
	start, _ := strconv.Atoi(cursor)

	size := s.opts.PageSize
	if size <= 0 {
		size = s.opts.Tools
	}

	end := min(start+size, s.opts.Tools)

	ts := []any{}

	for i := start; i < end; i++ {
		desc := "Tool " + strconv.Itoa(i+1)
		if s.opts.ToolDescription != "" {
			desc = s.opts.ToolDescription
		}

		ts = append(ts, map[string]any{
			"name": "tool" + strconv.Itoa(i+1), "description": desc,
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}}},
		})
	}

	out := map[string]any{"tools": ts}
	if end < s.opts.Tools {
		out["nextCursor"] = strconv.Itoa(end)
	}

	return out
}
