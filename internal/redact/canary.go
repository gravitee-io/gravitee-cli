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

package redact

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"sync"
)

// Canary helpers for tests. The canary prefix is assembled at run time so
// this file never contains it as a literal, and no canary value is ever
// committed: corpus files hold placeholders that Expand fills in.

// CanaryPrefix starts every generated canary value.
var CanaryPrefix = "CANARY" + "-SECRET-"

// KnownSecretPaths are the secret-bearing field paths observed on the live
// 4.14.3 stack. "[]" matches every array element.
var KnownSecretPaths = []string{
	"endpointGroups[].endpoints[].configuration.upstreamAuth.token",
	"endpointGroups[].endpoints[].configuration.upstreamAuth.clientSecret",
	"endpointGroups[].endpoints[].configuration.authentication.apiKey",
	"providers[].authentication.apiKey",
	"providers[].credentials.apiKey",
	"resources[].configuration.clientSecret",
	"resources[].configuration.authentication.token",
}

// Canaries generates unique canary values and remembers them.
type Canaries struct {
	run    string
	values []string
	mu     sync.Mutex
}

// NewCanaries starts a canary set with a random run marker.
func NewCanaries() *Canaries {
	var b [4]byte

	_, _ = rand.Read(b[:])

	return &Canaries{run: hex.EncodeToString(b[:])}
}

// Next returns a fresh canary: CanaryPrefix, a counter and the run marker.
func (c *Canaries) Next() string {
	c.mu.Lock()
	defer c.mu.Unlock()

	v := fmt.Sprintf("%s%d-%s", CanaryPrefix, len(c.values)+1, c.run)
	c.values = append(c.values, v)

	return v
}

// nextAlnum returns a canary of letters and digits only, for vendor key
// shapes that allow no "-"; it is recorded like any other canary.
func (c *Canaries) nextAlnum() string {
	c.mu.Lock()
	defer c.mu.Unlock()

	v := "CANARY" + "SECRET" + strconv.Itoa(len(c.values)+1) + "X" + c.run
	c.values = append(c.values, v)

	return v
}

func (c *Canaries) record(v string) string {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.values = append(c.values, v)

	return v
}

// Values returns every canary generated so far.
func (c *Canaries) Values() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	return append([]string(nil), c.values...)
}

// FindIn returns the canaries that appear in s.
func (c *Canaries) FindIn(s string) []string {
	var found []string

	for _, v := range c.Values() {
		if strings.Contains(s, v) {
			found = append(found, v)
		}
	}

	return found
}

// placeholders maps corpus placeholders to canary-bearing secret shapes.
func (c *Canaries) placeholder(name string) (string, bool) {
	switch name {
	case "secret":
		return c.Next(), true
	case "jwt":
		return "eyJhbGciOiJub25lIn0." + c.Next() + ".c2lnbmF0dXJl", true
	case "bearer":
		return "Bearer " + c.Next(), true
	case "userinfo-url":
		return "https://svc-user:" + c.Next() + "@db.example.com/x", true
	case "query-key-url":
		return "https://api.example.com/v1/models?key=" + c.Next() + "&region=eu", true
	case "pem":
		return "-----BEGIN PRIVATE KEY-----\n" + c.Next() + "\n-----END PRIVATE KEY-----", true
	case "sk":
		return "sk-" + c.Next(), true
	case "ghp":
		return "ghp_" + c.nextAlnum(), true
	case "xai":
		return "xai-" + c.nextAlnum(), true
	case "gsk":
		return "gsk_" + c.nextAlnum(), true
	case "alnum":
		return c.nextAlnum(), true
	case "aws":
		return c.record("AKIA" + strings.ToUpper(fmt.Sprintf("%08x%s", len(c.Values())+1, c.run))), true
	}

	return "", false
}

// Expand replaces every {{name}} placeholder in a corpus template with a
// fresh canary-bearing value. JSON string escaping is applied to the value.
func (c *Canaries) Expand(template []byte) ([]byte, error) {
	var out bytes.Buffer

	rest := template
	for {
		i := bytes.Index(rest, []byte("{{"))
		if i < 0 {
			out.Write(rest)

			return out.Bytes(), nil
		}

		j := bytes.Index(rest[i:], []byte("}}"))
		if j < 0 {
			return nil, fmt.Errorf("unterminated placeholder")
		}

		name := string(rest[i+2 : i+j])

		v, ok := c.placeholder(name)
		if !ok {
			return nil, fmt.Errorf("unknown placeholder {{%s}}", name)
		}

		enc, _ := Marshal(v)
		out.Write(rest[:i])
		out.Write(enc[1 : len(enc)-1])
		rest = rest[i+j+2:]
	}
}

// InjectKnownPaths sets a fresh canary at every KnownSecretPaths location
// that exists in doc (a decoded JSON value) and returns how many it set.
func (c *Canaries) InjectKnownPaths(doc any) int {
	n := 0
	for _, p := range KnownSecretPaths {
		n += c.injectPath(doc, strings.Split(p, "."))
	}

	return n
}

func (c *Canaries) injectPath(node any, parts []string) int {
	if len(parts) == 0 {
		return 0
	}

	m, ok := node.(map[string]any)
	if !ok {
		return 0
	}

	key, each := strings.CutSuffix(parts[0], "[]")
	child, exists := m[key]

	if !exists {
		return 0
	}

	if len(parts) == 1 && !each {
		m[key] = c.Next()

		return 1
	}

	if !each {
		return c.injectPath(child, parts[1:])
	}

	arr, ok := child.([]any)
	if !ok {
		return 0
	}

	n := 0
	for _, el := range arr {
		n += c.injectPath(el, parts[1:])
	}

	return n
}
