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

// Package gammafake is an httptest replay server for the Gamma surfaces. It
// routes by method and path template, serves the recorded 4.14.3 fixtures,
// supports scripted faults (status, delay, connection reset, truncated
// body) and records every request. Unit tests, the agent-UX suite (L6) and
// e2e harness self-tests use it; it needs no stack and no licence.
//
// Routes are registered per area (routes_<area>.go), so each work package
// edits only its own file.
package gammafake

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
)

// DefaultToken is the bearer the fake accepts by default.
const DefaultToken = "fake-token"

// Response is what a handler answers. A nil Body is an empty body.
type Response struct {
	Header http.Header
	Body   []byte
	Status int
}

// Handler answers one request.
type Handler func(r *http.Request) Response

// Request is one logged request. Bodies and the token are never kept.
type Request struct {
	Method       string
	Path         string
	Query        string
	UserAgent    string
	InvocationID string
	HasAuth      bool
}

// String renders "METHOD path[?query]".
func (r Request) String() string {
	if r.Query == "" {
		return r.Method + " " + r.Path
	}

	return r.Method + " " + r.Path + "?" + r.Query
}

type route struct {
	handler  Handler
	method   string
	template string
	segs     []string
}

// Server is the fake. Embeds the httptest server (URL, Close).
type Server struct {
	*httptest.Server
	faults map[string][]*Fault
	Token  string
	routes []route
	log    []Request
	mu     sync.Mutex
}

var (
	registryMu sync.Mutex
	areaRoutes = map[string]func(*Server){}
)

// register adds an area's routes; called from routes_<area>.go init().
func register(area string, fn func(*Server)) {
	registryMu.Lock()
	defer registryMu.Unlock()

	areaRoutes[area] = fn
}

// New starts a fake with every area's routes and closes it with the test.
func New(t testing.TB) *Server {
	t.Helper()

	s := &Server{Token: DefaultToken, faults: map[string][]*Fault{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)

	registryMu.Lock()

	areas := make([]string, 0, len(areaRoutes))
	for a := range areaRoutes {
		areas = append(areas, a)
	}

	sort.Strings(areas)

	fns := make([]func(*Server), 0, len(areas))
	for _, a := range areas {
		fns = append(fns, areaRoutes[a])
	}

	registryMu.Unlock()

	for _, fn := range fns {
		fn(s)
	}

	return s
}

// Handle registers a route. Template segments in braces ({org}, {id})
// match any one segment; more literal segments win.
func (s *Server) Handle(method, template string, h Handler) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.routes = append(s.routes, route{method: method, template: template, segs: split(template), handler: h})
}

func split(p string) []string {
	return strings.Split(strings.Trim(p, "/"), "/")
}

func (r route) match(method string, segs []string) (int, bool) {
	if r.method != method || len(r.segs) != len(segs) {
		return 0, false
	}

	literal := 0

	for i, seg := range r.segs {
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			continue
		}

		if seg != segs[i] {
			return 0, false
		}

		literal++
	}

	return literal, true
}

// Requests returns a copy of the request log.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]Request(nil), s.log...)
}

// MutatingRequests returns the logged requests that are not GETs.
func (s *Server) MutatingRequests() []Request {
	var out []Request

	for _, r := range s.Requests() {
		if r.Method != http.MethodGet {
			out = append(out, r)
		}
	}

	return out
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.log = append(s.log, Request{
		Method: r.Method, Path: r.URL.EscapedPath(), Query: r.URL.RawQuery,
		UserAgent: r.UserAgent(), InvocationID: r.Header.Get("X-Gctl-Invocation-Id"),
		HasAuth: r.Header.Get("Authorization") != "",
	})
	s.mu.Unlock()

	if auth := r.Header.Get("Authorization"); auth != "" && auth != "Bearer "+s.Token {
		w.WriteHeader(http.StatusUnauthorized)

		return
	}

	h, template := s.lookup(r)

	if f := s.takeFault(r.Method + " " + template); f != nil {
		f.apply(s, w, r)

		return
	}

	if h == nil {
		write(w, Response{Status: http.StatusNotFound, Body: []byte(`{"http_status":404,"message":"no fake route"}`)})

		return
	}

	write(w, h(r))
}

func (s *Server) lookup(r *http.Request) (Handler, string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	segs := split(r.URL.EscapedPath())
	best, bestScore := -1, -1

	for i, rt := range s.routes {
		if score, ok := rt.match(r.Method, segs); ok && score > bestScore {
			best, bestScore = i, score
		}
	}

	if best < 0 {
		return nil, r.URL.Path
	}

	return s.routes[best].handler, s.routes[best].template
}

func write(w http.ResponseWriter, resp Response) {
	for k, vs := range resp.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}

	if len(resp.Body) > 0 && w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "application/json")
	}

	status := resp.Status
	if status == 0 {
		status = http.StatusOK
	}

	w.WriteHeader(status)
	_, _ = w.Write(resp.Body)
}

// FixtureDir is the directory of the recorded fixtures.
func FixtureDir() string {
	_, file, _, _ := runtime.Caller(0)

	return filepath.Join(filepath.Dir(file), "..", "..", "gamma", "testdata", "recorded", "4.14.3")
}

// LoadFixture reads a recorded fixture ({"body":…,"status":…}).
// {"emptyBody":true} becomes an empty body.
func LoadFixture(name string) (Response, error) {
	raw, err := os.ReadFile(filepath.Join(FixtureDir(), name+".json")) //nolint:gosec // repo fixture
	if err != nil {
		return Response{}, fmt.Errorf("fixture %s: %w", name, err)
	}

	var fx struct {
		Body   json.RawMessage `json:"body"`
		Status int             `json:"status"`
	}

	if err := json.Unmarshal(raw, &fx); err != nil {
		return Response{}, fmt.Errorf("fixture %s: %w", name, err)
	}

	var empty struct {
		EmptyBody bool `json:"emptyBody"`
	}

	if json.Unmarshal(fx.Body, &empty) == nil && empty.EmptyBody {
		return Response{Status: fx.Status}, nil
	}

	return Response{Status: fx.Status, Body: fx.Body}, nil
}

// Fixture returns a handler that serves one recorded fixture.
func Fixture(name string) Handler {
	resp, err := LoadFixture(name)

	return func(*http.Request) Response {
		if err != nil {
			return Response{Status: http.StatusInternalServerError, Body: []byte(`{"message":"missing fixture"}`)}
		}

		return resp
	}
}

// ByQuery serves a fixture chosen by one query parameter's value, falling
// back to def when the value has no entry.
func ByQuery(param string, fixtures map[string]string, def string) Handler {
	return func(r *http.Request) Response {
		name, ok := fixtures[r.URL.Query().Get(param)]
		if !ok {
			name = def
		}

		return Fixture(name)(r)
	}
}

// JSON serves a fixed JSON body with status 200.
func JSON(body string) Handler {
	return func(*http.Request) Response {
		return Response{Status: http.StatusOK, Body: []byte(body)}
	}
}
