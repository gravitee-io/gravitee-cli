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
	"fmt"
	"net/http"
	"strings"
)

// Conditional PUT (wp11-platform, amendment 2026-12-14). The Gamma guardrail
// update refuses a PUT without If-Match (428, VERIFIED live, WP11 SB-GR-1),
// so the clients that gctl ai uses can send one. A client that does not
// implement IfMatchClient cannot update such an object; callers check with
// a type assertion and fail with an unsupported error.

// IfMatchClient sends a PUT with an If-Match header.
type IfMatchClient interface {
	PutIfMatch(path string, body any, etag string) ([]byte, error)
}

// validETag accepts "*" and a quoted or weak entity tag without control
// characters, so a header can never be split.
func validETag(etag string) error {
	if etag == "*" {
		return nil
	}

	t := strings.TrimPrefix(etag, "W/")
	if len(t) < 2 || t[0] != '"' || t[len(t)-1] != '"' {
		return fmt.Errorf("invalid entity tag")
	}

	for _, r := range t[1 : len(t)-1] {
		if r < 0x21 || r == '"' || r == 0x7f {
			return fmt.Errorf("invalid entity tag")
		}
	}

	return nil
}

// PutIfMatch implements IfMatchClient.
func (c *HTTPClient) PutIfMatch(path string, body any, etag string) ([]byte, error) {
	if err := validETag(etag); err != nil {
		return nil, err
	}

	return c.doRequestWithHeaders(http.MethodPut, path, body, http.Header{"If-Match": {etag}})
}

// PutIfMatch implements IfMatchClient: it is recorded as a PUT. An inner
// client without If-Match support receives a plain Put.
func (r *RecordingClient) PutIfMatch(path string, body any, etag string) ([]byte, error) {
	r.record(http.MethodPut, path, body)

	if r.Inner == nil {
		return []byte("{}"), nil
	}

	if im, ok := r.Inner.(IfMatchClient); ok {
		return im.PutIfMatch(path, body, etag)
	}

	return r.Inner.Put(path, body)
}

// PutIfMatch is always refused, like Put.
func (g *ReadOnlyGuard) PutIfMatch(path string, _ any, _ string) ([]byte, error) {
	return nil, &GuardError{Method: http.MethodPut, Path: path}
}

// PutIfMatch implements IfMatchClient through PutFunc.
func (f *FakeClient) PutIfMatch(path string, body any, _ string) ([]byte, error) {
	return f.Put(path, body)
}
