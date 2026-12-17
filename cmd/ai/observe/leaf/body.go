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

package leaf

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/redact"
)

// MaxBodyBytes caps a -f body file.
const MaxBodyBytes = 4 << 20

// ReadBody reads a JSON or YAML object from path ("-" is stdin). Every
// string under a secret key is registered with the known-secrets scrubber
// before any request (07 P1b-5, SEC-03).
func ReadBody(f *factory.Factory, path string) (map[string]any, error) {
	if path == "" {
		return nil, clierr.Usage("a body file is required: pass -f <file> (or -f - for stdin)")
	}

	var (
		data []byte
		err  error
	)

	if path == "-" {
		data, err = io.ReadAll(io.LimitReader(f.IOStreams.In, MaxBodyBytes+1))
	} else {
		data, err = readFile(path)
	}

	if err != nil {
		return nil, clierr.Usage("cannot read the body file: %s", clierr.Sanitize(err.Error()))
	}

	if len(data) > MaxBodyBytes {
		return nil, clierr.Usage("the body file is larger than %d bytes", MaxBodyBytes)
	}

	body, err := ParseObject(data)
	if err != nil {
		return nil, err
	}

	RegisterSecrets(body)

	return body, nil
}

func readFile(path string) ([]byte, error) {
	fh, err := os.Open(path) //nolint:gosec // the user names the body file
	if err != nil {
		return nil, errors.New("the file cannot be opened")
	}
	defer fh.Close()

	return io.ReadAll(io.LimitReader(fh, MaxBodyBytes+1))
}

// ParseObject decodes JSON (numbers kept exact) or YAML into an object.
func ParseObject(data []byte) (map[string]any, error) {
	trimmed := bytes.TrimSpace(data)

	if !bytes.HasPrefix(trimmed, []byte("{")) {
		var y any
		if err := yaml.Unmarshal(trimmed, &y); err != nil {
			return nil, clierr.Usage("the body is neither a JSON nor a YAML object")
		}

		if _, ok := y.(map[string]any); !ok {
			return nil, clierr.Usage("the body must be an object")
		}

		// Round-trip through JSON so nested YAML maps become map[string]any.
		j, err := json.Marshal(y)
		if err != nil {
			return nil, clierr.Usage("the body is neither a JSON nor a YAML object")
		}

		trimmed = j
	}

	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()

	var m map[string]any
	if err := dec.Decode(&m); err != nil || m == nil {
		return nil, clierr.Usage("the body is not a valid JSON object")
	}

	return m, nil
}

// RegisterSecrets walks v and registers every string under a secret key.
func RegisterSecrets(v any) {
	switch n := v.(type) {
	case map[string]any:
		for k, c := range n {
			if s, ok := c.(string); ok && redact.IsSecretKey(k) {
				aicmd.RegisterSecret(s)
			}

			if redact.IsSecretKey(k) {
				registerAll(c)
			}

			RegisterSecrets(c)
		}
	case []any:
		for _, c := range n {
			RegisterSecrets(c)
		}
	}
}

func registerAll(v any) {
	switch n := v.(type) {
	case string:
		aicmd.RegisterSecret(n)
	case map[string]any:
		for _, c := range n {
			registerAll(c)
		}
	case []any:
		for _, c := range n {
			registerAll(c)
		}
	}
}

// ReadSecretStdin reads one secret line from stdin (07 P1b-5) and registers
// it with the scrubber before any request.
func ReadSecretStdin(f *factory.Factory) (string, error) {
	r := bufio.NewReader(io.LimitReader(f.IOStreams.In, 64<<10))

	line, err := r.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", clierr.Usage("cannot read the secret from stdin")
	}

	secret := strings.TrimRight(line, "\r\n")
	if secret == "" {
		return "", clierr.Usage("--secret-stdin needs the secret on stdin, got nothing")
	}

	aicmd.RegisterSecret(secret)

	return secret, nil
}

// IDFor returns a name-based UUID (version 5 layout over SHA-256) of the
// body, for objects whose id the client chooses (dashboards, SB-OBS-2). The
// same file always gives the same id, so a --dry-run token confirms the
// same request, and a second run of a create answers a conflict instead of
// a duplicate.
func IDFor(body any) string {
	data, _ := json.Marshal(normalise(body))
	sum := sha256.Sum256(data)
	b := sum[:16]
	b[6] = (b[6] & 0x0f) | 0x50
	b[8] = (b[8] & 0x3f) | 0x80

	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Merge returns base with every top-level key of patch set (a shallow
// replace, the documented update semantics of the -f leaves).
func Merge(base, patch map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(patch))

	for k, v := range base {
		out[k] = v
	}

	for k, v := range patch {
		out[k] = v
	}

	return out
}

// Same reports whether two bodies encode to the same JSON (key order and
// number spelling ignored).
func Same(a, b any) bool {
	return reflect.DeepEqual(normalise(a), normalise(b))
}

func normalise(v any) any {
	data, err := json.Marshal(v)
	if err != nil {
		return v
	}

	var out any
	if json.Unmarshal(data, &out) != nil {
		return v
	}

	return out
}

// Pick returns the subset of m with the given keys that are present.
func Pick(m map[string]any, keys ...string) map[string]any {
	out := map[string]any{}

	for _, k := range keys {
		if v, ok := m[k]; ok {
			out[k] = v
		}
	}

	return out
}

// RefuseMask fails with exit 2 when a string of body holds the redaction
// mask (SEC-02 item 4): a value read back redacted and sent again would
// overwrite the stored secret with the mask. allowed lists the paths where
// the server documents that a masked value keeps the stored one; a path is
// the keys joined by "." with "[]" for an array element, such as
// "notifications.destinations[].target".
func RefuseMask(body any, allowed ...string) error {
	ok := map[string]bool{}
	for _, p := range allowed {
		ok[p] = true
	}

	var found []string

	walkStrings(body, "", func(path, s string) {
		if redact.ContainsMask(s) && !ok[path] {
			found = append(found, path)
		}
	})

	if len(found) == 0 {
		return nil
	}

	sort.Strings(found)

	return clierr.Usage("the request body holds the redaction mask %s at %s: sending it would overwrite a stored secret",
		redact.Mask, strings.Join(found, ", ")).
		WithHint("put the real value in the file (it is never printed), or leave the field out of the patch")
}

func walkStrings(v any, path string, visit func(path, s string)) {
	join := func(k string) string {
		if path == "" {
			return k
		}

		return path + "." + k
	}

	switch n := v.(type) {
	case string:
		visit(path, n)
	case map[string]any:
		for k, c := range n {
			walkStrings(c, join(k), visit)
		}
	case []any:
		for _, c := range n {
			walkStrings(c, path+"[]", visit)
		}
	}
}

// RefuseUnknown fails with exit 2, before any request, when the patch has
// a top-level key that is neither writable nor a read-only field of the
// object as read (a typo such as "enable" would otherwise be dropped and
// the run would report "unchanged").
func RefuseUnknown(patch map[string]any, writable, readOnly []string) error {
	known := map[string]bool{}
	for _, k := range append(append([]string{}, writable...), readOnly...) {
		known[k] = true
	}

	var unknown []string

	for k := range patch {
		if !known[k] {
			unknown = append(unknown, clierr.Sanitize(k))
		}
	}

	if len(unknown) == 0 {
		return nil
	}

	sort.Strings(unknown)

	return clierr.Usage("unknown field(s) in the patch: %s", strings.Join(unknown, ", ")).
		WithHint("the writable fields are " + strings.Join(writable, ", "))
}
