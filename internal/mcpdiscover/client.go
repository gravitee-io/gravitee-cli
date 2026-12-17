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

package mcpdiscover

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// newHTTPClient is the discovery client. It is deliberately separate from
// the hardened Gravitee client (SEC-08): no bearer, no proxy, no redirects.
// Link-local and metadata addresses are refused at dial time unless
// allowLinkLocal (WP9-R1-09).
func newHTTPClient(allowLinkLocal bool) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second, Control: dialControl(allowLinkLocal)}

	return &http.Client{
		Timeout:   30 * time.Second,
		Transport: &http.Transport{Proxy: nil, ResponseHeaderTimeout: 20 * time.Second, DialContext: dialer.DialContext},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("the MCP server answered with a redirect, which discovery refuses")
		},
	}
}

// session is one MCP Streamable HTTP session.
type session struct {
	http      *http.Client
	opts      Options
	url       string
	sessionID string
	protocol  string
	nextID    int
}

type rpcError struct {
	Message string `json:"message"`
	Code    int    `json:"code"`
}

type rpcResponse struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

// Discover runs the discovery and returns the cleaned result.
func Discover(ctx context.Context, opts Options) (*Result, error) {
	u, err := CheckURL(opts.URL)
	if err != nil {
		return nil, err
	}

	if err := CheckHost(u.String(), opts.AllowLinkLocal); err != nil {
		return nil, err
	}

	s := &session{http: newHTTPClient(opts.AllowLinkLocal), opts: opts, url: u.String()}

	return s.run(ctx)
}

func (s *session) run(ctx context.Context) (*Result, error) {
	version := s.opts.ClientVersion
	if version == "" {
		version = "dev"
	}

	var init struct {
		Capabilities    map[string]any `json:"capabilities"`
		ServerInfo      ServerInfo     `json:"serverInfo"`
		ProtocolVersion string         `json:"protocolVersion"`
		Instructions    string         `json:"instructions"`
	}

	if err := s.call(ctx, "initialize", map[string]any{
		"protocolVersion": ProtocolVersion, "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "gctl", "version": version},
	}, &init); err != nil {
		return nil, err
	}

	s.protocol = init.ProtocolVersion

	if err := s.notify(ctx, "notifications/initialized"); err != nil {
		return nil, err
	}

	res := &Result{
		Capabilities: init.Capabilities, ProtocolVersion: init.ProtocolVersion, Instructions: clean(init.Instructions),
		ServerInfo: ServerInfo{Name: clean(init.ServerInfo.Name), Version: clean(init.ServerInfo.Version)},
		Tools:      []Tool{}, Prompts: []Prompt{}, Resources: []Resource{},
	}

	if res.Capabilities == nil {
		res.Capabilities = map[string]any{}
	}

	for _, list := range []struct {
		capability string
		fill       func(context.Context, *Result) error
	}{{"tools", s.tools}, {"prompts", s.prompts}, {"resources", s.resources}} {
		if _, ok := init.Capabilities[list.capability]; ok {
			if err := list.fill(ctx, res); err != nil {
				return nil, err
			}
		}
	}

	return res, nil
}

func (s *session) tools(ctx context.Context, res *Result) error {
	return s.listAll(ctx, "tools/list", "tools", func(raw json.RawMessage) error {
		var t Tool
		if err := json.Unmarshal(raw, &t); err != nil {
			return err
		}

		t.Name, t.Description = clean(t.Name), clean(t.Description)
		if t.InputSchema == nil {
			t.InputSchema = map[string]any{"type": "object"}
		}

		res.Tools = append(res.Tools, t)

		return nil
	})
}

func (s *session) prompts(ctx context.Context, res *Result) error {
	return s.listAll(ctx, "prompts/list", "prompts", func(raw json.RawMessage) error {
		var p Prompt
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}

		p.Name, p.Description = clean(p.Name), clean(p.Description)
		for i := range p.Arguments {
			p.Arguments[i].Name, p.Arguments[i].Description = clean(p.Arguments[i].Name), clean(p.Arguments[i].Description)
		}

		res.Prompts = append(res.Prompts, p)

		return nil
	})
}

func (s *session) resources(ctx context.Context, res *Result) error {
	return s.listAll(ctx, "resources/list", "resources", func(raw json.RawMessage) error {
		var r Resource
		if err := json.Unmarshal(raw, &r); err != nil {
			return err
		}

		r.URI, r.Name, r.Description, r.MimeType = clean(r.URI), clean(r.Name), clean(r.Description), clean(r.MimeType)
		res.Resources = append(res.Resources, r)

		return nil
	})
}

// listAll follows nextCursor for at most MaxPages pages and MaxItems items.
func (s *session) listAll(ctx context.Context, method, key string, add func(json.RawMessage) error) error {
	cursor := ""
	count := 0

	for page := 0; page < MaxPages; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}

		var out map[string]json.RawMessage
		if err := s.call(ctx, method, params, &out); err != nil {
			return err
		}

		var items []json.RawMessage
		if err := json.Unmarshal(out[key], &items); err != nil && len(out[key]) > 0 {
			return fmt.Errorf("%s: the %s list is malformed", method, key)
		}

		for _, it := range items {
			if count++; count > MaxItems {
				return fmt.Errorf("%s: more than %d items", method, MaxItems)
			}

			if err := add(it); err != nil {
				return fmt.Errorf("%s: an item is malformed", method)
			}
		}

		cursor = ""
		_ = json.Unmarshal(out["nextCursor"], &cursor)

		if cursor == "" {
			return nil
		}
	}

	return fmt.Errorf("%s: more than %d pages", method, MaxPages)
}

func (s *session) call(ctx context.Context, method string, params any, out any) error {
	s.nextID++
	id := s.nextID

	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})

	resp, err := s.post(ctx, body)
	if err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("%s: the MCP server answered HTTP %d", method, resp.StatusCode)
	}

	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		s.sessionID = sid
	}

	msg, err := readResponse(resp, id)
	if err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}

	if msg.Error != nil {
		return fmt.Errorf("%s: the MCP server returned JSON-RPC error %d", method, msg.Error.Code)
	}

	if err := json.Unmarshal(msg.Result, out); err != nil {
		return fmt.Errorf("%s: the result is malformed", method)
	}

	return nil
}

func (s *session) notify(ctx context.Context, method string) error {
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method})

	resp, err := s.post(ctx, body)
	if err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	defer resp.Body.Close()

	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, MaxResponseBytes))

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("%s: the MCP server answered HTTP %d", method, resp.StatusCode)
	}

	return nil
}

func (s *session) post(ctx context.Context, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("invalid MCP server URL")
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("User-Agent", "gctl-mcp-discover")

	if s.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", s.sessionID)
	}

	if s.protocol != "" {
		req.Header.Set("Mcp-Protocol-Version", s.protocol)
	}

	if s.opts.HeaderName != "" && s.opts.HeaderValue != "" {
		req.Header.Set(s.opts.HeaderName, s.opts.HeaderValue)
	}

	resp, err := s.http.Do(req)
	if err != nil {
		// The error text can quote the URL; report the type only.
		return nil, fmt.Errorf("cannot reach the MCP server (%T)", errors.Unwrap(err))
	}

	return resp, nil
}

// readResponse reads a JSON or an event-stream answer and returns the
// JSON-RPC response with the request id.
func readResponse(resp *http.Response, id int) (*rpcResponse, error) {
	body := io.LimitReader(resp.Body, MaxResponseBytes+1)

	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if mt == "text/event-stream" {
		return readEventStream(body, id)
	}

	data, err := io.ReadAll(body)
	if err != nil {
		return nil, errors.New("cannot read the answer")
	}

	if len(data) > MaxResponseBytes {
		return nil, fmt.Errorf("the answer is larger than %d bytes", MaxResponseBytes)
	}

	return pick(data, id)
}

func readEventStream(r io.Reader, id int) (*rpcResponse, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), MaxResponseBytes)

	var data strings.Builder

	flush := func() (*rpcResponse, bool) {
		if data.Len() == 0 {
			return nil, false
		}

		msg, err := pick([]byte(data.String()), id)
		data.Reset()

		return msg, err == nil
	}

	for sc.Scan() {
		line := sc.Text()

		switch {
		case line == "":
			if msg, ok := flush(); ok {
				return msg, nil
			}
		case strings.HasPrefix(line, "data:"):
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}

	if msg, ok := flush(); ok {
		return msg, nil
	}

	return nil, errors.New("the event stream has no answer to the request")
}

// pick decodes one message or a batch and returns the response with id.
func pick(data []byte, id int) (*rpcResponse, error) {
	want := strconv.Itoa(id)

	var one rpcResponse
	if json.Unmarshal(data, &one) == nil && string(one.ID) == want {
		return &one, nil
	}

	var batch []rpcResponse
	if json.Unmarshal(data, &batch) == nil {
		for i := range batch {
			if string(batch[i].ID) == want {
				return &batch[i], nil
			}
		}
	}

	return nil, errors.New("the answer is not the JSON-RPC response to the request")
}
