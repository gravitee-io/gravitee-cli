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
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// ROPostAllowList is the gctl-ro POST allow-list (06 §2.3, SEC-09). An entry
// is added only together with SEC-S2 evidence that the call does not persist
// anything (a GET of the related collection is unchanged around it), recorded
// in the spikes file. Patterns are matched against the full escaped path and
// must be anchored (^…$).
//
// N-6 admits the reads that only check a text the caller sends: authz policy
// and schema validation, schema impact, and the A2A card parser (no network
// call). The authz evaluate route (authz check) stays out: it answers a
// decision for any principal and resource the caller names.
//
// B1 (`ai explain`) admits the two log searches, without a query (no paging
// parameters): the Gamma observability log search and the management v2
// environment log search. Both only read the request and decision logs the
// token may already read; SEC-S2 evidence in spikes B1-2 (the newest audit
// event and the dashboard count are unchanged around three searches of each).
var ROPostAllowList = []*regexp.Regexp{
	regexp.MustCompile(`^/gamma/organizations/[^/]+/environments/[^/]+/modules/authz/(policies/validate|schema/validate|schemas/impact)$`),
	regexp.MustCompile(`^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/catalog/agents/_parseCard$`),
	regexp.MustCompile(`^/gamma/organizations/[^/]+/environments/[^/]+/observability/logs/search$`),
	regexp.MustCompile(`^/management/v2/organizations/[^/]+/environments/[^/]+/logs/search$`),
}

// ROGetDenyList is the gctl-ro GET deny-list (07 §11, defence in depth). A
// GET whose path matches one of these is refused with a GuardError (exit 4)
// even if a future read leaf calls it: each route either returns a stored
// secret, bulk-exports a resource, or is a GET that starts a job or opens an
// unbounded stream. Patterns are matched against the lowercased path with its
// query removed, both as sent and percent-decoded, after dot segments,
// path parameters and repeated slashes are resolved (getDenyForms).
var ROGetDenyList = []DenyRule{
	// A user's API key under any resource (users/{sid}/api-key). No gctl
	// leaf reads one; the server still serves the AIM route.
	{Name: "member-api-key", Pattern: regexp.MustCompile(`^/(.+/)?users/[^/]+/api-key(/.*)?$`)},
	// Subscription API keys (mgmt v2 and AIM proxies).
	{Name: "subscription-api-keys", Pattern: regexp.MustCompile(`^/(.+/)?subscriptions/[^/]+/api-keys(/.*)?$`)},
	// Every _export under {AIM}: proxies, catalog mcp-servers, subscriptions,
	// approvals and spend/members.
	{Name: "aim-export", Pattern: regexp.MustCompile(`^/gamma/organizations/[^/]+/environments/[^/]+/modules/aim/(.+/)?_export(/.*)?$`)},
	// {V2}/apis/{id}/spec-gen/_start: a GET that starts a job.
	{Name: "spec-gen-start", Pattern: regexp.MustCompile(`^/(.+/)?apis/[^/]+/spec-gen/_start(/.*)?$`)},
	// {ESM}/tail-messages: an unbounded stream of topic messages.
	{Name: "esm-tail-messages", Pattern: regexp.MustCompile(`^/gamma/organizations/[^/]+/environments/[^/]+/modules/esm/(.+/)?tail-messages(/.*)?$`)},
}

// DenyRule is one entry of ROGetDenyList.
type DenyRule struct {
	Pattern *regexp.Regexp
	Name    string
}

// ReadOnlyGuard wraps a client for gctl-ro: GET is allowed unless the path is
// on the GET deny-list, POST only on an anchored allow-list, and PUT, PATCH
// and DELETE are always refused with a GuardError (exit 4) before any request
// is sent (SEC-09).
type ReadOnlyGuard struct {
	inner     GraviteeClient
	allowPOST []*regexp.Regexp
}

// NewReadOnlyGuard wraps inner. allowPOST is usually ROPostAllowList.
func NewReadOnlyGuard(inner GraviteeClient, allowPOST []*regexp.Regexp) *ReadOnlyGuard {
	return &ReadOnlyGuard{inner: inner, allowPOST: allowPOST}
}

// Unwrap returns the wrapped client. It is for tests only (RO-9); a grep test
// in cmd/ai forbids calling it from the ai packages.
func (g *ReadOnlyGuard) Unwrap() GraviteeClient {
	return g.inner
}

// Get is allowed unless GetDenied(path) holds.
func (g *ReadOnlyGuard) Get(path string) ([]byte, error) {
	if GetDenied(path) {
		return nil, &GuardError{Method: http.MethodGet, Path: path}
	}

	return g.inner.Get(path)
}

// GetDenied reports whether a GET path is on ROGetDenyList. It fails closed:
// the path is checked in every form a server might route it as (see
// getDenyForms), and any match denies.
func GetDenied(p string) bool {
	return DeniedBy(p) != ""
}

// DeniedBy returns the name of the first ROGetDenyList rule that matches a
// GET path, or "" when none does.
func DeniedBy(p string) string {
	for _, form := range getDenyForms(p) {
		for _, rule := range ROGetDenyList {
			if rule.Pattern.MatchString(form) {
				return rule.Name
			}
		}
	}

	return ""
}

// getDenyForms returns the forms a GET path is matched in: without its query
// or fragment, lowercased, with backslashes read as slashes and path
// parameters (";…") removed from each segment, both as sent and decoded once
// and twice (double encoding), each also cleaned of dot segments and
// repeated slashes. So "…/x/..%2F_export", "…/_EXPORT" or "…/_export;a=b"
// still match an "_export" rule.
func getDenyForms(p string) []string {
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}

	raw := []string{p}

	for i := 0; i < 2; i++ {
		dec, err := url.PathUnescape(raw[len(raw)-1])
		if err != nil || dec == raw[len(raw)-1] {
			break
		}

		raw = append(raw, dec)
	}

	forms := make([]string, 0, 2*len(raw))

	for _, r := range raw {
		r = strings.ToLower(strings.ReplaceAll(r, `\`, "/"))

		segs := strings.Split(r, "/")
		for i, seg := range segs {
			if j := strings.IndexByte(seg, ';'); j >= 0 {
				segs[i] = seg[:j]
			}
		}

		r = strings.Join(segs, "/")
		forms = append(forms, r, path.Clean("/"+r))
	}

	return forms
}

// Post is allowed only when PostAllowed(path) holds.
func (g *ReadOnlyGuard) Post(path string, body any) ([]byte, error) {
	if !g.PostAllowed(path) {
		return nil, &GuardError{Method: http.MethodPost, Path: path}
	}

	return g.inner.Post(path, body)
}

// Put is always refused.
func (g *ReadOnlyGuard) Put(path string, _ any) ([]byte, error) {
	return nil, &GuardError{Method: http.MethodPut, Path: path}
}

// Patch is always refused.
func (g *ReadOnlyGuard) Patch(path string, _ any) ([]byte, error) {
	return nil, &GuardError{Method: http.MethodPatch, Path: path}
}

// Delete is always refused.
func (g *ReadOnlyGuard) Delete(path string) error {
	return &GuardError{Method: http.MethodDelete, Path: path}
}

// PostAllowed checks the final escaped path. It first rejects a query or
// fragment, path parameters (";", which Jetty-style servers strip so "..;"
// acts as ".."), empty segments ("//", trailing "/"), segments that are or
// start with dots, encoded dots, slashes or backslashes in any case, and any
// "%25" (double encoding), then requires a match of an anchored pattern.
func (g *ReadOnlyGuard) PostAllowed(path string) bool {
	if !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "?#;\\") || !pathCharsetOK(path) {
		return false
	}

	lower := strings.ToLower(path)
	for _, enc := range []string{"%2e", "%2f", "%5c", "%25"} {
		if strings.Contains(lower, enc) {
			return false
		}
	}

	for _, seg := range strings.Split(path[1:], "/") {
		if seg == "" || seg == "." || strings.HasPrefix(seg, "..") {
			return false
		}
	}

	for _, re := range g.allowPOST {
		if Anchored(re) && re.MatchString(path) {
			return true
		}
	}

	return false
}

// Anchored reports whether an allow-list pattern is anchored at both ends
// (^…$). PostAllowed ignores any other pattern, so a mistyped entry fails
// closed instead of matching a prefix- or suffix-extended path.
func Anchored(re *regexp.Regexp) bool {
	src := re.String()

	return strings.HasPrefix(src, "^") && strings.HasSuffix(src, "$") && !strings.HasSuffix(src, `\$`)
}

// pathCharsetOK reports whether every byte of an escaped path is one RFC 3986
// allows in a path: unreserved characters, sub-delims, ":", "@", "/", and
// "%" followed by two hex digits. Raw spaces, controls and non-ASCII bytes
// (a U+FF0E look-alike dot) are refused before any allow-list pattern runs,
// so an entry written as [^/]+ cannot accept them (review SEC3-R3-08), and
// so are their percent-escaped forms (escapeOK, review V-06).
func pathCharsetOK(path string) bool {
	for i := 0; i < len(path); i++ {
		c := path[i]

		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("-._~!$&'()*+,=:@/", c) >= 0:
		case c == '%' && i+2 < len(path) && isHex(path[i+1]) && isHex(path[i+2]) && escapeOK(unhex(path[i+1])<<4|unhex(path[i+2])):
			i += 2
		default:
			return false
		}
	}

	return true
}

// escapeOK reports whether a percent-escaped byte may stand in a POST
// path: not a C0 control or DEL, not a byte of a non-ASCII character (an
// escaped U+FF0E look-alike dot is %EF%BC%8E), and not ";", "?" or "#",
// which a server that decodes before routing would read as a path
// parameter, a query or a fragment (review V-06).
func escapeOK(b byte) bool {
	return b >= 0x20 && b < 0x7f && b != ';' && b != '?' && b != '#'
}

func unhex(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	default:
		return c - 'A' + 10
	}
}

func isHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}
