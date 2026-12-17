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

package apikey

import (
	"encoding/json"
	"fmt"
	"io"

	"gravitee.io/gctl/internal/secretout"
)

// keyField is the field of an APIM API key that holds the key itself. Every
// api-key command masks it, in every -o format and in gctl and gctl-ro alike
// (FB-13, FB-E6); --secret-file is the only way out.
const keyField = "key"

// maskKey masks the key of one API key object.
func maskKey(data []byte) (json.RawMessage, []secretout.Secret) {
	return secretout.MaskPaths(data, keyField)
}

// maskKeys masks the key of every API key object of a list.
func maskKeys(items []json.RawMessage) ([]json.RawMessage, []secretout.Secret) {
	out := make([]json.RawMessage, 0, len(items))

	var found []secretout.Secret

	for _, it := range items {
		masked, f := maskKey(it)
		out = append(out, masked)
		found = append(found, f...)
	}

	return out, found
}

// revealHint says how to get a masked key.
func revealHint(apiID, subID string) string {
	return fmt.Sprintf("Write one to a new 0600 file with 'gctl ai subscription key reveal --api %s %s -f <file>'.", apiID, subID)
}

// noteMasked prints the masked-key note when keys were masked.
func noteMasked(errOut io.Writer, found []secretout.Secret, apiID, subID string) {
	_, _ = secretout.Deliver(errOut, found, secretout.Delivery{What: "the API key", Hint: revealHint(apiID, subID)})
}

func boolField(item any, key string) string {
	m, ok := item.(map[string]any)
	if !ok {
		return ""
	}

	v, ok := m[key]
	if !ok {
		return ""
	}

	b, ok := v.(bool)
	if !ok {
		return ""
	}

	return fmt.Sprintf("%t", b)
}
