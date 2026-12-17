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
	"crypto/rand"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
)

// InvocationIDHeader carries the per-process invocation id (SEC-12).
const InvocationIDHeader = "X-Gctl-Invocation-Id"

var agentRE = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)

// UserAgent builds "gctl/<version>" plus " (agent=<agent>)" when agent is a
// valid identifier; an invalid agent value is dropped, never sanitised in.
func UserAgent(version, agent string) string {
	ua := "gctl/" + version
	if agentRE.MatchString(agent) {
		ua += " (agent=" + agent + ")"
	}

	return ua
}

// NewInvocationID returns a random UUIDv4.
func NewInvocationID() string {
	var b [16]byte

	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80

	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// ConstantMask masks a token as "****" plus its last 3 characters, so the
// mask length never reveals the token length.
func ConstantMask(token string) string {
	if len(token) <= 3 {
		return "****"
	}

	return "****" + token[len(token)-3:]
}

// IsLoopbackHost reports whether host is localhost, *.localhost, 127.0.0.0/8
// or ::1.
func IsLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}

	ip := net.ParseIP(strings.Trim(h, "[]"))

	return ip != nil && ip.IsLoopback()
}

// CheckTransportSecurity refuses a base URL that would send the bearer over
// plain http to a non-loopback host.
func CheckTransportSecurity(baseURL string) error {
	u, err := url.Parse(baseURL)
	if err != nil {
		return &InsecureURLError{}
	}

	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		if IsLoopbackHost(u.Hostname()) {
			return nil
		}

		return &InsecureURLError{Host: u.Hostname()}
	default:
		return &InsecureURLError{Host: u.Hostname()}
	}
}
