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

//go:build e2e_gamma

package aie2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"gravitee.io/gctl/internal/client"
)

// The e2e safety proxy (05 §6.2). Every live CLI run goes through it. It logs
// method, path, query, status and test for each request (never bodies or
// headers) and fences every non-GET request:
//
//   - readonly (the default, and the ONLY mode while no write approval
//     exists): every non-GET request gets 403 and a FENCE-VIOLATION;
//   - nonpersist: additionally allows the documented non-persisting POSTs and
//     Automation PUT ?dryRun=true;
//   - write (G0-write, amendment 2026-12-14): additionally allows requests
//     that target THIS run's objects. Ownership is positional (review
//     V-01): the path must start with the configured org/env base, and
//     every segment after it must be a route word (pathWords) or owned: a
//     registered id or a name that starts with dr-e2e-<runid8>- for this
//     run's id. A sub-resource of a demo object therefore never passes,
//     whatever comes after the demo id. A request with an owned segment is
//     allowed; one without is allowed only as a create on a known
//     collection whose identity fields all start with that prefix (POST:
//     the collection's identity pointers, default /hrid and /name;
//     Automation PUT: /hrid). Every create (top-level or nested) is refused
//     when its body names an existing object by a top-level id or crossId
//     that is not this run's (review V-04). Another run's prefix, a demo
//     object, or body content anywhere else never allows a write. The id
//     in the response of an allowed create is registered, so the run can
//     read, update and delete the object it made by id. An id found under
//     an owned object (an auto-created plan) is registered with Register.
//
// In every mode, a request carrying a method override (X-HTTP-Method-Override,
// X-Method-Override, X-HTTP-Method, X-Original-Method, in any case or with
// "_" for "-", or a _method query parameter in any case) is refused, so a
// GET can never be turned into a write upstream.
//
// A FENCE-VIOLATION fails the whole run (TestMain).

type fenceMode string

const (
	modeReadonly   fenceMode = "readonly"
	modeNonpersist fenceMode = "nonpersist"
	modeWrite      fenceMode = "write"
)

// nonpersistRule is one documented non-persisting call (G0-nonpersist).
type nonpersistRule struct {
	method string
	path   *regexp.Regexp
	// body, when set, must also accept the JSON body; owned tells this
	// run's ids and names. A body that is not JSON is refused.
	body func(doc any, owned func(string) bool) bool
}

// nonpersistAllowList is used in nonpersist and write mode. Area WPs add
// their validate / evaluate / dry-run routes with registerNonpersist from
// init() in e2e/ai/fence_<area>_test.go (07 §3.2).
var nonpersistAllowList = []nonpersistRule{
	{method: http.MethodPost, path: regexp.MustCompile(`^/gamma/organizations/[^/]+/environments/[^/]+/modules/authz/(evaluate|policies/validate)$`)},
	{method: http.MethodPost, path: regexp.MustCompile(`^/gamma/organizations/[^/]+/environments/[^/]+/modules/edge/configuration/_validate$`)},
}

// registerNonpersist allows one more non-persisting call. The pattern must
// be anchored (^…$); anything else panics, so a sloppy entry fails at once.
//
//nolint:unparam // the method stays a parameter: a rule is (method, path), and only POST routes are registered today.
func registerNonpersist(method, pathRegexp string) {
	re := regexp.MustCompile(pathRegexp)
	if !client.Anchored(re) {
		panic("registerNonpersist: pattern must be anchored with ^ and $: " + pathRegexp)
	}

	nonpersistAllowList = append(nonpersistAllowList, nonpersistRule{method: method, path: re})
}

// registerNonpersistBody is registerNonpersist for a call that persists
// nothing only for some bodies (a probe that refreshes a stored object when
// it names one): body decides.
//
//nolint:unparam // the method stays a parameter, as for registerNonpersist.
func registerNonpersistBody(method, pathRegexp string, body func(doc any, owned func(string) bool) bool) {
	registerNonpersist(method, pathRegexp)
	nonpersistAllowList[len(nonpersistAllowList)-1].body = body
}

// ownedWriteRule allows, in write mode, a write whose ownership the
// positional fence cannot see: an object keyed by a query value, named
// under a server-imposed namespace, or a non-persisting call whose only
// target is named in the body (wp12 metric definitions and ESM explorer
// reads, amendment 2026-12-15). owns gets the request, its body (read in
// memory only), this run's prefix and the run's ownership test (registered
// ids or the prefix), and must hold that every identity it finds is the
// run's.
type ownedWriteRule struct {
	method string
	path   *regexp.Regexp
	owns   ownsFunc
}

// ownsFunc decides one owned-write request.
type ownsFunc func(r *http.Request, body []byte, prefix string, owned func(string) bool) bool

// ownedWriteRules are registered by area WPs with registerOwnedWrite.
var ownedWriteRules []ownedWriteRule

// registerOwnedWrite adds an owned-write rule. The pattern must be anchored
// (^…$); anything else panics. The org/env base, a clean path and no
// method override are still required.
func registerOwnedWrite(method, pathRegexp string, owns ownsFunc) {
	re := regexp.MustCompile(pathRegexp)
	if !client.Anchored(re) || owns == nil {
		panic("registerOwnedWrite: pattern must be anchored with ^ and $, owns must be set: " + pathRegexp)
	}

	ownedWriteRules = append(ownedWriteRules, ownedWriteRule{method: method, path: re, owns: owns})
}

// ownedWriteAllowed applies the owned-write rules.
func (p *SafetyProxy) ownedWriteAllowed(r *http.Request) bool {
	segs, ok := cleanSegments(r.URL.EscapedPath())
	if !ok {
		return false
	}

	if _, ok := p.restAfterBase(segs); !ok {
		return false
	}

	for _, rule := range ownedWriteRules {
		if r.Method != rule.method || !rule.path.MatchString(r.URL.EscapedPath()) {
			continue
		}

		body, err := readBody(r)
		if err != nil {
			return false
		}

		prefix := "dr-e2e-" + p.runID + "-"

		return rule.owns(r, body, prefix, p.ownedFunc(prefix))
	}

	return false
}

// defaultIdentity are the JSON pointers that name a new object when a
// collection registers none.
var defaultIdentity = []string{"/hrid", "/name"}

// createCollections are the collection routes on which a create (POST, or
// Automation PUT upsert by hrid) may be allowed in write mode
// (02-api-surface), with the JSON pointers that hold the new object's
// identity (nil: defaultIdentity). Area WPs add theirs with
// registerCreateCollection from init() in e2e/ai/fence_<area>_test.go.
var createCollections = map[string][]string{
	"apis": nil, "mcp-proxies": nil, "llm-proxies": nil, "a2a-proxies": nil, "mcp-studios": nil,
	"providers": nil, "agents": nil, "sources": nil, "mcp-servers": nil, "mcp-tools": nil,
	"mcp-prompts": nil, "mcp-resources": nil, "knowledge": nil, "policies": nil, "plans": nil,
	"auth-profiles": nil, "applications": nil,
}

// registerCreateCollection adds (or replaces) a collection on which a POST
// create may pass the write fence, with the JSON pointers (RFC 6901, such as
// /entityId, /definition/name or /title) that hold the new object's
// identity. Without pointers the default /hrid and /name apply. A pointer
// may hold one "*" array wildcard (/entities/*/entityId): then every
// element must be this run's.
func registerCreateCollection(name string, identityPointers ...string) {
	if name == "" || strings.Contains(name, "/") {
		panic("registerCreateCollection: a collection is one path segment: " + name)
	}

	for _, ptr := range identityPointers {
		if !strings.HasPrefix(ptr, "/") {
			panic("registerCreateCollection: identity pointers start with /: " + ptr)
		}
	}

	// Two areas may register the same route word (`_import` is both the
	// authz entity import and the MCP proxy import). Their pointer sets are
	// merged: every pointer present in a body must hold this run's prefix
	// and at least one must be present, so the union is never looser than
	// either registration (integration amendment 2026-12-15). A
	// registration without pointers stands for defaultIdentity.
	if len(identityPointers) == 0 {
		identityPointers = defaultIdentity
	}

	if registeredCollections[name] {
		for _, ptr := range identityPointers {
			if !slices.Contains(createCollections[name], ptr) {
				createCollections[name] = append(createCollections[name], ptr)
			}
		}

		return
	}

	registeredCollections[name] = true
	createCollections[name] = append([]string(nil), identityPointers...)
}

// createBodyIdentity reads the names a create body that is not JSON (a
// multipart upload) gives the new object, per collection route word. Area
// WPs register theirs with registerCreateBodyIdentity. A reader returns no
// name when it cannot tell, which refuses the request.
var createBodyIdentity = map[string]func(r *http.Request, body []byte) []string{}

// registerCreateBodyIdentity lets a non-JSON create on a registered create
// collection pass the write fence when every name read returns carries this
// run's prefix (and at least one is read).
func registerCreateBodyIdentity(collection string, read func(r *http.Request, body []byte) []string) {
	if _, ok := createCollections[collection]; !ok {
		panic("registerCreateBodyIdentity: register the create collection first: " + collection)
	}

	createBodyIdentity[collection] = read
}

// namesOnlyThisRun holds when names is not empty and every name starts
// with prefix.
func namesOnlyThisRun(names []string, prefix string) bool {
	for _, n := range names {
		if !strings.HasPrefix(n, prefix) {
			return false
		}
	}

	return len(names) > 0
}

// registeredCollections are the route words an area registered (as opposed
// to the built-in createCollections entries, which a registration replaces).
var registeredCollections = map[string]bool{}

// methodOverrideHeaders are compared lowercased, with "_" read as "-"
// (review V-07: X_HTTP_METHOD_OVERRIDE, X-Original-Method).
var methodOverrideHeaders = map[string]bool{
	"x-http-method-override": true, "x-method-override": true, "x-http-method": true, "x-original-method": true,
}

// ProxyRecord is one logged request.
type ProxyRecord struct {
	Time    string `json:"time"`
	Method  string `json:"method"`
	Path    string `json:"path"`
	Query   string `json:"query,omitempty"`
	Test    string `json:"test,omitempty"`
	Status  int    `json:"status"`
	Blocked bool   `json:"blocked"`
}

// SafetyProxy is a fenced reverse proxy in front of the live stack.
type SafetyProxy struct {
	server     *httptest.Server
	upstream   *url.URL
	registry   map[string]bool
	testByTag  map[string]string
	mode       fenceMode
	runID      string
	org, env   string
	log        []ProxyRecord
	violations []ProxyRecord
	mu         sync.Mutex
}

// NewSafetyProxy starts a proxy to upstream in the given mode. The org/env
// base the write fence accepts is GCTL_ORG / GCTL_ENV (default DEFAULT).
func NewSafetyProxy(upstream string, mode fenceMode, runID string) (*SafetyProxy, error) {
	u, err := url.Parse(upstream)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("invalid upstream URL")
	}

	org, env := orgEnv()
	p := &SafetyProxy{
		upstream: u, mode: mode, runID: runID, registry: map[string]bool{}, testByTag: map[string]string{},
		org: url.PathEscape(org), env: url.PathEscape(env),
	}
	p.server = httptest.NewServer(http.HandlerFunc(p.serve))

	return p, nil
}

// URL is the proxy address handed to the CLI (loopback http).
func (p *SafetyProxy) URL() string { return p.server.URL }

// Close stops the proxy.
func (p *SafetyProxy) Close() { p.server.Close() }

// Register adds an id created by this run (write mode only). An id that is
// unsafe as a path segment ("..", "a;b" …), a route word ("apis") or the
// org or env id is ignored: none of them names an object of this run, and
// registering one would make every path that contains it look owned
// (review V-04).
func (p *SafetyProxy) Register(id string) {
	if client.ValidatePrintableID(id) != nil || isPathWord(id) || id == p.org || id == p.env {
		return
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	p.registry[id] = true
}

// Tag maps a GCTL_AGENT tag to a test name for the log.
func (p *SafetyProxy) Tag(tag, test string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.testByTag[tag] = test
}

// Records returns the request log.
func (p *SafetyProxy) Records() []ProxyRecord {
	p.mu.Lock()
	defer p.mu.Unlock()

	return append([]ProxyRecord(nil), p.log...)
}

// Violations returns the FENCE-VIOLATION records.
func (p *SafetyProxy) Violations() []ProxyRecord {
	p.mu.Lock()
	defer p.mu.Unlock()

	return append([]ProxyRecord(nil), p.violations...)
}

// ForwardedNonGET counts non-GET requests that reached the upstream.
func (p *SafetyProxy) ForwardedNonGET() int {
	n := 0

	for _, r := range p.Records() {
		if r.Method != http.MethodGet && !r.Blocked {
			n++
		}
	}

	return n
}

var agentTagRE = regexp.MustCompile(`\(agent=([A-Za-z0-9._-]+)\)`)

func (p *SafetyProxy) testOf(r *http.Request) string {
	m := agentTagRE.FindStringSubmatch(r.UserAgent())
	if m == nil {
		return ""
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if name, ok := p.testByTag[m[1]]; ok {
		return name
	}

	return m[1]
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (p *SafetyProxy) serve(w http.ResponseWriter, r *http.Request) {
	rec := ProxyRecord{
		Time: time.Now().UTC().Format(time.RFC3339Nano), Method: r.Method,
		Path: r.URL.EscapedPath(), Query: r.URL.RawQuery, Test: p.testOf(r),
	}

	if !p.allowed(r) {
		rec.Blocked, rec.Status = true, http.StatusForbidden

		p.mu.Lock()
		p.log = append(p.log, rec)
		p.violations = append(p.violations, rec)
		p.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"http_status":403,"message":"blocked by the e2e safety proxy (FENCE-VIOLATION)"}`))

		return
	}

	sr := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(p.upstream)
		},
		ModifyResponse: p.registerCreated,
		ErrorLog:       nil,
	}
	rp.ServeHTTP(sr, r)

	rec.Status = sr.status

	p.mu.Lock()
	p.log = append(p.log, rec)
	p.mu.Unlock()
}

// allowed applies the fence. GET is always allowed; everything else depends
// on the mode. Bodies are read in memory only and never logged.
func (p *SafetyProxy) allowed(r *http.Request) bool {
	if hasMethodOverride(r) {
		return false
	}

	if r.Method == http.MethodGet {
		return true
	}

	switch p.mode {
	case modeNonpersist:
		return p.nonpersistAllowed(r)
	case modeWrite:
		return p.nonpersistAllowed(r) || p.writeAllowed(r) || p.ownedWriteAllowed(r)
	default:
		return false
	}
}

func (p *SafetyProxy) nonpersistAllowed(r *http.Request) bool {
	path := r.URL.EscapedPath()

	// Every rule needs a clean path: a dot segment or an encoded dot must
	// never reach the upstream, also not as an Automation dry run (review
	// V-02).
	if _, ok := cleanSegments(path); !ok {
		return false
	}

	for _, rule := range nonpersistAllowList {
		if r.Method == rule.method && rule.path.MatchString(path) {
			return rule.body == nil || p.bodyAllowed(r, rule.body)
		}
	}

	// Exactly one dryRun parameter, and it is "true": "dryRun=true&dryRun=false"
	// is refused, whichever value the server would read.
	dry := r.URL.Query()["dryRun"]

	return r.Method == http.MethodPut && strings.HasPrefix(path, "/automation/") && len(dry) == 1 && dry[0] == "true"
}

// bodyAllowed applies a body-aware nonpersist rule.
func (p *SafetyProxy) bodyAllowed(r *http.Request, accept func(doc any, owned func(string) bool) bool) bool {
	body, err := readBody(r)
	if err != nil {
		return false
	}

	var doc any
	if json.Unmarshal(body, &doc) != nil {
		return false
	}

	return accept(doc, p.ownedFunc("dr-e2e-"+p.runID+"-"))
}

func hasMethodOverride(r *http.Request) bool {
	for name := range r.Header {
		if methodOverrideHeaders[strings.ReplaceAll(strings.ToLower(name), "_", "-")] {
			return true
		}
	}

	for name := range r.URL.Query() {
		if strings.EqualFold(name, "_method") {
			return true
		}
	}

	return false
}

// cleanSegments splits an escaped path into segments, or returns ok=false
// when the path could be re-interpreted upstream: dot segments (also "..;"
// or "...x"), path parameters (";"), backslashes, empty segments, and
// encoded dots, slashes, backslashes or percent signs.
func cleanSegments(escaped string) (segs []string, ok bool) {
	if !strings.HasPrefix(escaped, "/") || strings.ContainsAny(escaped, ";\\") {
		return nil, false
	}

	lower := strings.ToLower(escaped)
	for _, enc := range []string{"%2e", "%2f", "%5c", "%25"} {
		if strings.Contains(lower, enc) {
			return nil, false
		}
	}

	segs = strings.Split(escaped[1:], "/")
	for _, s := range segs {
		if s == "" || strings.HasPrefix(s, ".") {
			return nil, false
		}
	}

	return segs, true
}

// restAfterBase returns the segments after the org/env base, or ok=false
// when the path has no base this run may write under. The org and env ids
// must be the configured ones (review V-01: a prefixed "environment" id is
// not this run's object).
//
//	/gamma/organizations/{org}/environments/{env}/…
//	/gamma/organizations/{org}/…
//	/management[/v2]/organizations/{org}[/environments/{env}]/…
//	/automation/organizations/{org}/environments/{env}/…
func (p *SafetyProxy) restAfterBase(segs []string) (rest []string, ok bool) {
	i := 1

	if rest, isOrgless, ok := p.orglessV2(segs); isOrgless {
		return rest, ok
	}

	switch {
	case len(segs) > 2 && segs[0] == "management" && segs[1] == "v2":
		i = 2
	case len(segs) > 1 && (segs[0] == "management" || segs[0] == "gamma" || segs[0] == "automation"):
	default:
		return nil, false
	}

	if len(segs) < i+2 || segs[i] != "organizations" || segs[i+1] != p.org {
		return nil, false
	}

	i += 2

	if len(segs) >= i+2 && segs[i] == "environments" {
		if segs[i+1] != p.env {
			return nil, false
		}

		i += 2
	} else if segs[0] == "automation" {
		return nil, false
	}

	if i >= len(segs) {
		return nil, false
	}

	return segs[i:], true
}

// orglessV2 handles the org-less management v2 form gctl apim uses
// (/management/v2/environments/{env}/...): the org is the token's, so only
// the configured environment is accepted (wp15).
func (p *SafetyProxy) orglessV2(segs []string) (rest []string, isOrgless, ok bool) {
	if len(segs) < 3 || segs[0] != "management" || segs[1] != "v2" || segs[2] != "environments" {
		return nil, false, false
	}

	if len(segs) < 5 || segs[3] != p.env {
		return nil, true, false
	}

	return segs[4:], true, true
}

func (p *SafetyProxy) writeAllowed(r *http.Request) bool {
	prefix := "dr-e2e-" + p.runID + "-"

	segs, ok := cleanSegments(r.URL.EscapedPath())
	if !ok {
		return false
	}

	rest, ok := p.restAfterBase(segs)
	if !ok {
		return false
	}

	owned := p.ownedFunc(prefix)

	ownsOne, ok := pathIsOwned(rest, owned)
	if !ok {
		return false
	}

	isAutomationPut := r.Method == http.MethodPut && segs[0] == "automation"
	_, isCollection := createCollections[rest[len(rest)-1]]
	isCreate := isCollection && (r.Method == http.MethodPost || isAutomationPut)

	if !isCreate && !isAutomationPut {
		return ownsOne
	}

	body, err := readBody(r)
	if err != nil {
		return false
	}

	var doc any
	if json.Unmarshal(body, &doc) != nil {
		return nonJSONWriteAllowed(r, rest[len(rest)-1], body, ownsOne, prefix)
	}

	if namesForeignObject(doc, owned) {
		return false
	}

	// An Automation PUT upserts by hrid: the name says nothing about which
	// object it overwrites.
	if isAutomationPut {
		hrid, isStr := jsonPointer(doc, "/hrid").(string)
		if isStr && hrid != "" {
			return strings.HasPrefix(hrid, prefix) && (ownsOne || isCollection)
		}

		return ownsOne
	}

	if ownsOne {
		return true
	}

	pointers := createCollections[rest[len(rest)-1]]
	if len(pointers) == 0 {
		pointers = defaultIdentity
	}

	return identityIsThisRuns(doc, pointers, prefix)
}

// nonJSONWriteAllowed decides a create or upsert whose body is not JSON, so
// has no JSON identity to check: only a request under an object of this run
// may go on (an upload into it, a body-less action), or a POST create whose
// collection registered a reader for its upload (a multipart package that
// names the object inside) when every name it reads is this run's.
func nonJSONWriteAllowed(r *http.Request, collection string, body []byte, ownsOne bool, prefix string) bool {
	if read := createBodyIdentity[collection]; read != nil && !ownsOne && r.Method == http.MethodPost {
		return namesOnlyThisRun(read(r, body), prefix)
	}

	return ownsOne
}

// ownedFunc returns a test for "this run's": a registered id (snapshot of
// the registry now) or a name with this run's prefix.
func (p *SafetyProxy) ownedFunc(prefix string) func(string) bool {
	p.mu.Lock()
	registry := make(map[string]bool, len(p.registry))
	for k := range p.registry {
		registry[k] = true
	}
	p.mu.Unlock()

	return func(s string) bool { return registry[s] || strings.HasPrefix(s, prefix) }
}

// pathIsOwned applies positional ownership (review V-01): every segment is
// a route word or this run's. A demo object's id anywhere in the path
// refuses the request (ok=false), so a write can never reach a sub-resource
// of it. ownsOne reports whether a segment is this run's.
func pathIsOwned(rest []string, owned func(string) bool) (ownsOne, ok bool) {
	for _, seg := range rest {
		switch {
		case owned(seg):
			ownsOne = true
		case isPathWord(seg):
		default:
			return false, false
		}
	}

	return ownsOne, true
}

// readBody reads the request body (in memory only, never logged) and
// restores it for the upstream.
func readBody(r *http.Request) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 10<<20))
	if err != nil {
		return nil, err
	}

	r.Body = io.NopCloser(bytes.NewReader(body))

	return body, nil
}

// namesForeignObject reports whether a create or upsert body names an
// existing object that is not this run's by a top-level id or crossId
// (review V-04).
func namesForeignObject(doc any, owned func(string) bool) bool {
	for _, ptr := range []string{"/id", "/crossId"} {
		if v, isStr := jsonPointer(doc, ptr).(string); isStr && v != "" && !owned(v) {
			return true
		}
	}

	return false
}

// identityIsThisRuns holds when at least one identity pointer holds a
// string and every identity string starts with prefix: a body that names
// this run's object in one field and another object in a second identity
// field is refused.
func identityIsThisRuns(doc any, pointers []string, prefix string) bool {
	seen := false

	for _, ptr := range pointers {
		if strings.Contains(ptr, "/*") {
			ok, found := everyElementIsThisRuns(doc, ptr, prefix)
			if !ok {
				return false
			}

			seen = seen || found

			continue
		}

		v, ok := jsonPointer(doc, ptr).(string)
		if !ok || v == "" {
			continue
		}

		if !strings.HasPrefix(v, prefix) {
			return false
		}

		seen = true
	}

	return seen
}

// everyElementIsThisRuns resolves a pointer with one "*" array wildcard
// (/entities/*/entityId, /entityIds/*): every element of the array must
// hold a string with the run prefix, so a bulk body cannot carry one foreign
// object among this run's (WP2 amendment). An absent array names nothing
// (ok, none); an element without the field refuses the request.
func everyElementIsThisRuns(doc any, ptr, prefix string) (ok, found bool) {
	head, tail, _ := strings.Cut(ptr, "/*")

	list, isList := jsonPointer(doc, head).([]any)
	if jsonPointer(doc, head) == nil {
		return true, false
	}

	if !isList {
		return false, false
	}

	for _, el := range list {
		v, isStr := jsonPointer(el, tail).(string)
		if !isStr || !strings.HasPrefix(v, prefix) {
			return false, false
		}
	}

	return true, len(list) > 0
}

// jsonPointer resolves an RFC 6901 pointer in a decoded JSON document, or
// returns nil.
func jsonPointer(doc any, ptr string) any {
	if ptr == "" {
		return doc
	}

	cur := doc

	for _, raw := range strings.Split(strings.TrimPrefix(ptr, "/"), "/") {
		tok := strings.ReplaceAll(strings.ReplaceAll(raw, "~1", "/"), "~0", "~")

		switch n := cur.(type) {
		case map[string]any:
			cur = n[tok]
		case []any:
			i, err := strconv.Atoi(tok)
			if err != nil || i < 0 || i >= len(n) {
				return nil
			}

			cur = n[i]
		default:
			return nil
		}
	}

	return cur
}

// registerCreated registers the id of an object this run just created
// through the fence (write mode, a 2xx answer to a POST or PUT on a create
// collection, or to an Automation PUT), so the run can later address it by
// id. Only a top-level "id" or "crossId" counts.
//
// Outside the Automation API (whose PUT is an upsert keyed by this run's
// hrid, which the fence already checked) only a 201 or an answer that names
// this run counts: some AIM creates answer 200 with an EXISTING object (the
// manual catalog source is an environment singleton; name-keyed provider
// sources), and registering that id let a run's cleanup delete a
// pre-existing object (SR-WP5-08, incident N-1).
func (p *SafetyProxy) registerCreated(resp *http.Response) error {
	r := resp.Request
	if p.mode != modeWrite || resp.StatusCode < 200 || resp.StatusCode > 299 ||
		(r.Method != http.MethodPost && r.Method != http.MethodPut) {
		return nil
	}

	segs, ok := cleanSegments(r.URL.EscapedPath())
	if !ok {
		return nil
	}

	rest, ok := p.restAfterBase(segs)
	if !ok {
		return nil
	}

	_, isCollection := createCollections[rest[len(rest)-1]]
	if !isCollection && (r.Method != http.MethodPut || segs[0] != "automation") {
		return nil
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(body))

	if err != nil {
		return nil
	}

	if segs[0] != "automation" && resp.StatusCode != http.StatusCreated && !answerNamesThisRun(body, p.runID, createCollections[rest[len(rest)-1]]) {
		return nil
	}

	var created struct {
		ID      string `json:"id"`
		CrossID string `json:"crossId"`
	}

	// Register refuses a route word or the org/env id, so a misbehaving
	// upstream cannot widen the fence (review V-04).
	if json.Unmarshal(body, &created) == nil {
		for _, id := range []string{created.ID, created.CrossID} {
			if id != "" {
				p.Register(id)
			}
		}
	}

	p.registerChildren(rest[len(rest)-1], body)

	return nil
}

// answerNamesThisRun reports whether a create answer carries this run's
// prefix in one of the name fields the stack echoes (/name, /hrid,
// /definition/name, /contextPath, plus the identity pointers the collection
// registered, such as a user's /firstname and /email). A 200 that returns a pre-existing object
// keeps that object's own name and so is never this run's.
func answerNamesThisRun(body []byte, runID string, collectionPointers []string) bool {
	var doc any
	if json.Unmarshal(body, &doc) != nil {
		return false
	}

	prefix := "dr-e2e-" + runID + "-"

	pointers := append([]string{"/name", "/hrid", "/definition/name", "/contextPath"}, collectionPointers...)

	for _, ptr := range pointers {
		if s, ok := jsonPointer(doc, ptr).(string); ok && strings.HasPrefix(strings.TrimPrefix(s, "/"), prefix) {
			return true
		}
	}

	return false
}

// createdChildren are, per create collection, the JSON pointers (each with
// one "*" array wildcard) of the ids a create answer returns for objects
// made under the new one (a provider's models): they are this run's too.
var createdChildren = map[string][]string{}

// registerCreatedChildren lets an area name the child ids of a create
// answer on a collection (from init() in e2e/ai/fence_<area>_test.go).
func registerCreatedChildren(collection string, pointers ...string) {
	createdChildren[collection] = append(createdChildren[collection], pointers...)
}

func (p *SafetyProxy) registerChildren(collection string, body []byte) {
	pointers := createdChildren[collection]
	if len(pointers) == 0 {
		return
	}

	var doc any
	if json.Unmarshal(body, &doc) != nil {
		return
	}

	for _, ptr := range pointers {
		list, field, ok := strings.Cut(ptr, "/*")
		if !ok {
			continue
		}

		items, _ := jsonPointer(doc, list).([]any)
		for _, it := range items {
			if id, isStr := jsonPointer(it, field).(string); isStr && id != "" {
				p.Register(id)
			}
		}
	}
}

// WriteLog writes the request log (methods and paths only) to dir:
// requests.ndjson, or sweep-requests.ndjson for a sweep, which reuses the
// id of the run it cleans up and must not overwrite that run's log.
func (p *SafetyProxy) WriteLog(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	var buf bytes.Buffer

	enc := json.NewEncoder(&buf)
	for _, r := range p.Records() {
		_ = enc.Encode(r)
	}

	return os.WriteFile(filepath.Join(dir, logFileName()), buf.Bytes(), 0o600)
}

func logFileName() string {
	if os.Getenv("E2E_RUN_SWEEP") == "1" {
		return "sweep-requests.ndjson"
	}

	return "requests.ndjson"
}

// pathWords are the literal segments of the 4.14.3 routes (management v1
// and v2, Gamma core and modules, Automation), taken from the OpenAPI
// specs and the route tables of the module jars. In write mode a path
// segment after the org/env base is either one of these or this run's
// (review V-01). Area WPs add a word their routes need with
// registerPathWord from init() in e2e/ai/fence_<area>_test.go.
var pathWords = map[string]bool{}

const pathWordList = `
	_accept _agent-options _all _bulk _bulk-active _bulk-delete _canCreate _capabilities _catalog-tools
	_changeConsumerStatus _change_end_date _children-counts _close _debug _decide _default-pages _deploy
	_deprecate _depreciate _disable _discover _discover-agents _duplicate _enable _end _evaluate _export _facets
	_fetch _fetchCard _fetchRemote _filterValues _flows _generate _generateCapabilities _import _import-agents
	_importFromApis _latest _limits _link _paged _parse _parseCard _pause _process _promote _providers _publish
	_purge _reactivate _reject _renew _reorder _restore _resume _resumeFailure _resync-models _retire _revoke
	_rollback _rotate _saved-notifications _schema _schema-shape _search _services _set_expiry _settings _start
	_stats _stop _subscribe _sync _template _test _test-connection _transfer _transfer-ownership _undeploy
	_unpublish _validate _verify a2a-proxies a2aCard access-management agent-identity-providers agent-providers
	agents ai-workspaces aim alerts am am-config analytics answers api-key api-keys api-products api-roles api-
	tools apiheaders apikeys apis applications approval-notifications approval-rules approvals assets audit
	audits auth auth-profiles authz automation avatar average azure-deployments background backgroundImage
	bootstrap branded-senders browse-messages budgets capabilities catalog catalog-schema categories certificate
	certificates changePassword cimd cimd-status clients clusters cockpit configuration configuration-schema
	connection connection-settings connections connectors console consumers content cors crd credentials current
	custom-user-fields daemon daemon-authentication dashboards decisions declared-resources definition
	definition-url delete-impact deploy deployable deployment-request deployments describe-broker describe-
	cluster describe-consumer-group describe-topic dictionaries disable discovered-agents docs documentation
	documentations domains draft-policy-problems duplicate dynamic-provider edge el email endpoint-groups
	endpoints entities entity-id entrypoints environments error-keys esm evaluate events exchange export external
	facets failover favicon fetchers fga filters finalize flow-schema flows functions gamma gateway-subscriptions
	general generic grammar groups guardrails headers health histories hooks human-approval icon identities
	identity identity-providers impact import import-candidates import-crd import-path-mappings import-url
	imports instances invitations items jwks kafka-explorer knowledge lineage links list-consumer-groups list-
	topics listings llm-proxies login logo logout logs management mcp-prompts mcp-proxies mcp-resources mcp-
	server mcp-servers mcp-studios mcp-tools measures media meetings members memberships messages metadata
	methods metric-definitions metrics model-price-lists models modules monitoring navigation-items newsletter
	newtai notification-templates notifications notificationsettings notifiers oauth2 observability optionalLogo
	organizations overview page-contents pages parsed password-policy paths pdps permissions picture plans
	platform platform-urls plugins policies policy-plugins portal portal-categories portal-navigation-items
	portal-page-contents portal-pages portal-themes portals preview preview-url promotion-context promotion-
	targets promotions prompts properties protocol-versions providers proxy publish quality quality-rules ratings
	recipients record redirect registration renew_secret request-response-time reset resetPassword resolve
	resources response-status-overtime response-status-ranges response-templates response-time-over-time
	restrictedDomains resync reviews roles rolescopes rollback router rulesets runs schema schema-problems
	schemas scim scoring search secrets serviceAccount services-discovery settings shadow-ai sharding-tags
	shared-policy-groups skills slug social-identities sources specification spel spend spiffe started-apis state
	stats status strict subscribed subscribers subscription-forms subscription-settings subscriptions suggestion
	summary swagger switch sync sync-runs syncs taglines tags tail-messages tasks templates tenants themes
	tickets time-series tokens tools top-apis top-apps-by-request-count top-failed-apis top-hits traces
	transfer_ownership trust-domains types ui unavailable-items upload urls usage usages user users v1 v2
	validate validation values verify workflow-tools
`

func init() {
	for _, w := range strings.Fields(pathWordList) {
		pathWords[w] = true
	}
}

// pathWordRE is the shape of a route word.
var pathWordRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

// registerPathWord adds literal route segments. A word is never an id: it
// must not carry a run prefix and must look like a route literal.
func registerPathWord(words ...string) {
	for _, w := range words {
		if !pathWordRE.MatchString(w) || strings.HasPrefix(w, "dr-e2e-") {
			panic("registerPathWord: not a route word: " + w)
		}

		pathWords[w] = true
	}
}

func isPathWord(s string) bool { return pathWords[s] }
