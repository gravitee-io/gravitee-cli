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

package aiop

import (
	"encoding/json"
	"fmt"
	"reflect"

	"gravitee.io/gctl/internal/redact"
)

// Normal round-trips v through JSON so values decoded with json.Number,
// typed Go values and server JSON compare alike.
func Normal(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return v
	}

	var out any

	_ = json.Unmarshal(b, &out)

	return out
}

// Subset reports whether every value in want is present and equal in got,
// recursively: objects compare key by key (got may hold more keys), arrays
// element by element with the same length. A string got as the redaction
// mask matches any wanted string (a secret the read-back cannot show).
func Subset(want, got any) bool {
	return subset(Normal(want), Normal(got))
}

func subset(want, got any) bool {
	switch w := want.(type) {
	case map[string]any:
		return subsetMap(w, got)
	case []any:
		return subsetList(w, got)
	case string:
		if s, ok := got.(string); ok && s == redact.Mask {
			return true
		}
	}

	return reflect.DeepEqual(want, got)
}

func subsetMap(w map[string]any, got any) bool {
	g, ok := got.(map[string]any)
	if !ok {
		return false
	}

	for k, v := range w {
		if !subset(v, g[k]) {
			return false
		}
	}

	return true
}

func subsetList(w []any, got any) bool {
	g, ok := got.([]any)
	if !ok || len(g) != len(w) {
		return false
	}

	for i := range w {
		if !subset(w[i], g[i]) {
			return false
		}
	}

	return true
}

// HasMask reports whether a document holds the redaction mask anywhere: a
// value that would overwrite a secret with "********" if sent.
func HasMask(v any) bool {
	b, err := json.Marshal(v)

	return err == nil && redact.ContainsMask(string(b))
}

// MaskRefusal is the usage error for a body that would send the mask back.
func MaskRefusal(what string) error {
	return usageMask(fmt.Sprintf("%s holds the redaction mask %s: sending it would overwrite a secret", what, redact.Mask))
}
