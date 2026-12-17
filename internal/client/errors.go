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
)

// MaxResponseBytes caps every response body read by a hardened client (SEC-08).
const MaxResponseBytes int64 = 32 << 20

// TransportError is a connection-level failure (refused, reset, timeout). Its
// message is the historical house text so non-ai commands are unchanged.
type TransportError struct {
	Err   error
	Debug bool
}

// Error implements error.
func (e *TransportError) Error() string {
	if e.Debug {
		return fmt.Sprintf("request failed: %v", e.Err)
	}

	return "connection failed\nHint: check that the server is running and the URL is correct (use --debug for details)"
}

// Unwrap returns the underlying network error.
func (e *TransportError) Unwrap() error {
	return e.Err
}

// BodyTooLargeError is returned when a response exceeds MaxResponseBytes.
type BodyTooLargeError struct {
	Limit int64
}

// Error implements error.
func (e *BodyTooLargeError) Error() string {
	return fmt.Sprintf("response body exceeds the %d byte limit", e.Limit)
}

// RedirectError is returned when a hardened client receives a redirect. The
// bearer token is never forwarded: the redirect is not followed at all.
type RedirectError struct {
	LocationHost string
	Status       int
}

// Error implements error.
func (e *RedirectError) Error() string {
	return fmt.Sprintf("refused HTTP %d redirect", e.Status)
}

// InsecureURLError is returned when a hardened client is asked to send the
// bearer over plain HTTP to a non-loopback host.
type InsecureURLError struct {
	Host string
}

// Error implements error.
func (e *InsecureURLError) Error() string {
	return "refusing to send credentials over plain http to a non-loopback host"
}

// GuardError is returned by ReadOnlyGuard when a request is not allowed.
type GuardError struct {
	Method string
	Path   string
}

// Error implements error.
func (e *GuardError) Error() string {
	return fmt.Sprintf("blocked by the read-only guard: %s is not allowed", e.Method)
}

// IDError is returned when an id fails validation before any request is sent.
type IDError struct {
	Reason string
}

// Error implements error.
func (e *IDError) Error() string {
	return "invalid id: " + e.Reason
}
