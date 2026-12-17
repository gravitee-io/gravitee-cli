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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
)

// Call is one request seen by a RecordingClient.
type Call struct {
	Method string
	Path   string
	Query  string
	// BodySHA256 is the hex sha256 of the JSON-encoded body ("" when none).
	// Bodies themselves are never kept.
	BodySHA256 string
}

// String renders the call as "METHOD path[?query]".
func (c Call) String() string {
	if c.Query == "" {
		return c.Method + " " + c.Path
	}

	return c.Method + " " + c.Path + "?" + c.Query
}

// Mutating reports whether the call is not a GET.
func (c Call) Mutating() bool {
	return c.Method != http.MethodGet
}

// RecordingClient wraps any GraviteeClient and records every call (05 F13).
// It is safe for concurrent use.
type RecordingClient struct {
	Inner GraviteeClient
	calls []Call
	mu    sync.Mutex
}

// NewRecordingClient wraps inner; a nil inner answers every call with "{}".
func NewRecordingClient(inner GraviteeClient) *RecordingClient {
	return &RecordingClient{Inner: inner}
}

// Calls returns a copy of the recorded calls, in order.
func (r *RecordingClient) Calls() []Call {
	r.mu.Lock()
	defer r.mu.Unlock()

	out := make([]Call, len(r.calls))
	copy(out, r.calls)

	return out
}

// MutatingCalls returns the recorded calls that are not GETs.
func (r *RecordingClient) MutatingCalls() []Call {
	var out []Call

	for _, c := range r.Calls() {
		if c.Mutating() {
			out = append(out, c)
		}
	}

	return out
}

// Reset forgets every recorded call.
func (r *RecordingClient) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.calls = nil
}

func (r *RecordingClient) record(method, path string, body any) {
	p, q, _ := strings.Cut(path, "?")

	c := Call{Method: method, Path: p, Query: q}

	if body != nil {
		data, _ := json.Marshal(body)
		sum := sha256.Sum256(data)
		c.BodySHA256 = hex.EncodeToString(sum[:])
	}

	r.mu.Lock()
	r.calls = append(r.calls, c)
	r.mu.Unlock()
}

// Get records and delegates.
func (r *RecordingClient) Get(path string) ([]byte, error) {
	r.record(http.MethodGet, path, nil)

	if r.Inner == nil {
		return []byte("{}"), nil
	}

	return r.Inner.Get(path)
}

// Post records and delegates.
func (r *RecordingClient) Post(path string, body any) ([]byte, error) {
	r.record(http.MethodPost, path, body)

	if r.Inner == nil {
		return []byte("{}"), nil
	}

	return r.Inner.Post(path, body)
}

// Put records and delegates.
func (r *RecordingClient) Put(path string, body any) ([]byte, error) {
	r.record(http.MethodPut, path, body)

	if r.Inner == nil {
		return []byte("{}"), nil
	}

	return r.Inner.Put(path, body)
}

// Patch records and delegates.
func (r *RecordingClient) Patch(path string, body any) ([]byte, error) {
	r.record(http.MethodPatch, path, body)

	if r.Inner == nil {
		return []byte("{}"), nil
	}

	return r.Inner.Patch(path, body)
}

// Delete records and delegates.
func (r *RecordingClient) Delete(path string) error {
	r.record(http.MethodDelete, path, nil)

	if r.Inner == nil {
		return nil
	}

	return r.Inner.Delete(path)
}
