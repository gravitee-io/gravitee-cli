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
	"regexp"
)

// DryRunStop is the error DryRunGuard returns in place of the first write:
// the request was not sent. Method, Path and Body describe it.
type DryRunStop struct {
	Body   any
	Method string
	Path   string
}

func (e *DryRunStop) Error() string {
	return "dry run: stopped before " + e.Method + " " + e.Path + " (nothing was sent)"
}

// DryRunGuard wraps a client for the --dry-run of an apim or am command that
// has no plan of its own: reads go through, so the command resolves names
// and builds its request as usual, and the first write (PUT, PATCH, DELETE,
// or a POST outside allowPOST) is not sent but returned as a *DryRunStop.
type DryRunGuard struct {
	inner    GraviteeClient
	readOnly *ReadOnlyGuard
	first    *DryRunStop
}

// Stopped returns the first write the guard held back, or nil when the run
// sent none. A command that ignores the error of a best-effort write still
// leaves it here.
func (g *DryRunGuard) Stopped() *DryRunStop {
	return g.first
}

func (g *DryRunGuard) stop(method, path string, body any) *DryRunStop {
	s := &DryRunStop{Method: method, Path: path, Body: body}
	if g.first == nil {
		g.first = s
	}

	return s
}

// NewDryRunGuard wraps inner. allowPOST lists the POST routes proved not to
// persist anything (usually ROPostAllowList); every other POST is a write.
func NewDryRunGuard(inner GraviteeClient, allowPOST []*regexp.Regexp) *DryRunGuard {
	return &DryRunGuard{inner: inner, readOnly: NewReadOnlyGuard(inner, allowPOST)}
}

// Get is sent.
func (g *DryRunGuard) Get(path string) ([]byte, error) {
	return g.inner.Get(path)
}

// GetWithETag is sent when the wrapped client supports it.
func (g *DryRunGuard) GetWithETag(path string) ([]byte, string, error) {
	if eg, ok := g.inner.(ETagGetter); ok {
		return eg.GetWithETag(path)
	}

	data, err := g.inner.Get(path)

	return data, "", err
}

// Post is sent only on the allow-list; any other POST stops the run.
func (g *DryRunGuard) Post(path string, body any) ([]byte, error) {
	if g.readOnly.PostAllowed(path) {
		return g.inner.Post(path, body)
	}

	return nil, g.stop(http.MethodPost, path, body)
}

// Put stops the run.
func (g *DryRunGuard) Put(path string, body any) ([]byte, error) {
	return nil, g.stop(http.MethodPut, path, body)
}

// PutIfMatch stops the run.
func (g *DryRunGuard) PutIfMatch(path string, body any, _ string) ([]byte, error) {
	return nil, g.stop(http.MethodPut, path, body)
}

// Patch stops the run.
func (g *DryRunGuard) Patch(path string, body any) ([]byte, error) {
	return nil, g.stop(http.MethodPatch, path, body)
}

// Delete stops the run.
func (g *DryRunGuard) Delete(path string) error {
	return g.stop(http.MethodDelete, path, nil)
}
