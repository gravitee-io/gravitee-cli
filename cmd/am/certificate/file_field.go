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

package certificate

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// applyFileFields reads each "key=path" file into configuration[key]. A plugin
// "file" widget field holds a JSON string {"name": <file name>, "content": <base64 bytes>},
// and configuration itself is a JSON string inside the body.
func applyFileFields(body json.RawMessage, fields []string) (json.RawMessage, error) {
	if len(fields) == 0 {
		return body, nil
	}

	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("--file-field needs a JSON object body: %w", err)
	}
	if m == nil {
		return nil, fmt.Errorf("--file-field needs a JSON object body, not null")
	}

	config := map[string]any{}
	switch c := m["configuration"].(type) {
	case map[string]any:
		config = c
	case string:
		if c != "" {
			if err := json.Unmarshal([]byte(c), &config); err != nil {
				return nil, fmt.Errorf("failed to parse configuration: %w", err)
			}
		}
	}
	if config == nil {
		config = map[string]any{}
	}

	for _, field := range fields {
		key, path, ok := strings.Cut(field, "=")
		if !ok || key == "" || path == "" {
			return nil, fmt.Errorf("--file-field must be key=path, got %q", field)
		}

		content, err := os.ReadFile(filepath.Clean(path))
		if err != nil {
			return nil, fmt.Errorf("failed to read %s: %w", path, err)
		}

		value, _ := json.Marshal(map[string]string{
			"name":    filepath.Base(path),
			"content": base64.StdEncoding.EncodeToString(content),
		})
		config[key] = string(value)
	}

	encoded, _ := json.Marshal(config)
	m["configuration"] = string(encoded)

	out, _ := json.Marshal(m)

	return out, nil
}
