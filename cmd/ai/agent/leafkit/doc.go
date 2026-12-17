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

package leafkit

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

// MaxDocBytes caps a -f document (an A2A export with its pages stays far
// below it).
const MaxDocBytes = 8 << 20

// ReadDoc reads a JSON or YAML document from path ("-" is stdin) and
// returns it as canonical JSON (a json.RawMessage, so a client encodes it
// as is and never as a base64 string). Before any HTTP call it:
//   - refuses a masked secret ("********", what gctl prints in place of a
//     secret): sending it would overwrite the stored secret with the mask;
//   - registers every value under a secret key with the scrubber, so a
//     server error that echoes it is never printed (SEC-03, 07 P1b-5).
//
// Every failure is a usage error (exit 2) and names no file content.
func ReadDoc(path string, stdin io.Reader, flag string) (json.RawMessage, error) {
	if path == "" {
		return nil, clierr.Usage("%s is required", flag)
	}

	raw, err := readLimited(path, stdin)
	if err != nil {
		return nil, err
	}

	var doc any
	if yaml.Unmarshal(raw, &doc) != nil {
		return nil, clierr.Usage("%s is not valid JSON or YAML", flag).WithHint("check the file syntax")
	}

	doc, err = normaliseYAML(doc)
	if err != nil {
		return nil, clierr.Usage("%s: %s", flag, err.Error())
	}

	if _, ok := doc.(map[string]any); !ok {
		return nil, clierr.Usage("%s must hold one JSON or YAML object", flag)
	}

	if p := maskedSecret("", doc); p != "" {
		return nil, clierr.Usage("%s holds a masked secret at %s", flag, clierr.Sanitize(p)).
			WithHint("put the real value (or a secret:// reference) in the file, or remove the key; gctl never sends a mask")
	}

	RegisterSecrets(doc)

	out, err := json.Marshal(doc)
	if err != nil {
		return nil, clierr.Usage("%s cannot be encoded as JSON", flag)
	}

	return out, nil
}

// ReadText reads a whole file ("-" is stdin) as text, capped at MaxDocBytes.
func ReadText(path string, stdin io.Reader, flag string) (string, error) {
	if path == "" {
		return "", clierr.Usage("%s is required", flag)
	}

	raw, err := readLimited(path, stdin)
	if err != nil {
		return "", err
	}

	return string(raw), nil
}

// ReadSecretLine reads one secret value from stdin (trailing newline
// removed) and registers it with the scrubber before any call (07 P1b-5).
func ReadSecretLine(stdin io.Reader, flag string) (string, error) {
	line, err := bufio.NewReader(io.LimitReader(stdin, 64<<10)).ReadString('\n')
	if err != nil && err != io.EOF {
		return "", clierr.Usage("%s: could not read stdin", flag)
	}

	v := strings.TrimRight(line, "\r\n")
	if v == "" {
		return "", clierr.Usage("%s: stdin is empty", flag)
	}

	aicmd.RegisterSecret(v)

	return v, nil
}

func readLimited(path string, stdin io.Reader) ([]byte, error) {
	var r io.Reader

	if path == "-" {
		r = stdin
	} else {
		fh, err := os.Open(path) //nolint:gosec // the user names the file to read
		if err != nil {
			return nil, clierr.Usage("cannot read %s", clierr.Sanitize(path)).WithHint("check the path and its permissions")
		}
		defer fh.Close()

		r = fh
	}

	raw, err := io.ReadAll(io.LimitReader(r, MaxDocBytes+1))
	if err != nil {
		return nil, clierr.Usage("cannot read %s", clierr.Sanitize(path))
	}

	if len(raw) > MaxDocBytes {
		return nil, clierr.Usage("%s is larger than %d bytes", clierr.Sanitize(path), MaxDocBytes)
	}

	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, clierr.Usage("%s is empty", clierr.Sanitize(path))
	}

	return raw, nil
}

// normaliseYAML converts YAML maps to JSON-compatible maps.
func normaliseYAML(v any) (any, error) {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			n, err := normaliseYAML(x)
			if err != nil {
				return nil, err
			}

			t[k] = n
		}

		return t, nil
	case map[any]any:
		return normaliseAnyMap(t)
	case []any:
		for i, x := range t {
			n, err := normaliseYAML(x)
			if err != nil {
				return nil, err
			}

			t[i] = n
		}

		return t, nil
	default:
		return v, nil
	}
}

// normaliseAnyMap converts a YAML map with interface keys; every key must
// be a string.
func normaliseAnyMap(t map[any]any) (any, error) {
	out := make(map[string]any, len(t))

	for k, x := range t {
		ks, ok := k.(string)
		if !ok {
			return nil, fmt.Errorf("object keys must be strings")
		}

		n, err := normaliseYAML(x)
		if err != nil {
			return nil, err
		}

		out[ks] = n
	}

	return out, nil
}

// maskedSecret returns the JSON pointer of the first string under a secret
// key (at any depth) that carries the mask, or "".
func maskedSecret(path string, v any) string {
	return findMask(path, v, false)
}

func findMask(path string, v any, secret bool) string {
	switch t := v.(type) {
	case string:
		if secret && redact.ContainsMask(t) {
			return path
		}
	case map[string]any:
		for k, x := range t {
			if q := findMask(path+"/"+k, x, secret || redact.IsSecretKey(k)); q != "" {
				return q
			}
		}
	case []any:
		for i, x := range t {
			if q := findMask(fmt.Sprintf("%s/%d", path, i), x, secret); q != "" {
				return q
			}
		}
	}

	return ""
}

// credentialValueKeys are request keys that carry a credential although the
// redaction key rules do not name them (yet): the transient header value of
// the AIM _fetchCard and _discover requests. Reported to the rules owner.
var credentialValueKeys = map[string]bool{"authHeaderValue": true}

// RegisterSecrets registers every string under a secret key (at any depth)
// with the scrubber. References (secret://, EL) are not secrets. A string
// that holds a JSON object (an agent-provider configuration) is walked
// decoded too (SEC-WP5C1-02): its secret keys register like any other. The
// decoded walk starts outside a secret: a JSON string under a secret key is
// registered whole, and its plain fields (a project id, a type) would
// otherwise be scrubbed from every output of the run.
func RegisterSecrets(v any) {
	var walk func(v any, secret bool)

	walk = func(v any, secret bool) {
		switch t := v.(type) {
		case map[string]any:
			for k, x := range t {
				walk(x, secret || redact.IsSecretKey(k) || credentialValueKeys[k])
			}
		case []any:
			for _, x := range t {
				walk(x, secret)
			}
		case string:
			if secret && t != "" && !redact.IsReference(t) {
				aicmd.RegisterSecret(t)
			}

			if obj, ok := jsonObjectString(t); ok {
				walk(obj, false)
			}
		}
	}

	walk(v, false)
}

// jsonObjectString decodes a string that holds a JSON object.
func jsonObjectString(s string) (map[string]any, bool) {
	if !strings.HasPrefix(strings.TrimSpace(s), "{") {
		return nil, false
	}

	var obj map[string]any
	if json.Unmarshal([]byte(s), &obj) != nil {
		return nil, false
	}

	return obj, true
}
