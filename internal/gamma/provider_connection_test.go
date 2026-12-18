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

package gamma

import (
	"reflect"
	"testing"
)

func TestProviderWriteConnection(t *testing.T) {
	cases := map[string]struct {
		in, want map[string]any
	}{
		"anthropic read shape": {
			map[string]any{"type": "anthropic", "apiVersion": "2023-06-01", "deploymentName": nil, "targetUri": "https://a.example.com"},
			map[string]any{"type": "anthropic", "anthropicVersion": "2023-06-01", "targetUri": "https://a.example.com"},
		},
		"anthropic write shape maps onto itself": {
			map[string]any{"type": "anthropic", "anthropicVersion": "2023-06-01"},
			map[string]any{"type": "anthropic", "anthropicVersion": "2023-06-01"},
		},
		"anthropicVersion wins over apiVersion": {
			map[string]any{"type": "anthropic", "anthropicVersion": "2024-01-01", "apiVersion": "2023-06-01"},
			map[string]any{"type": "anthropic", "anthropicVersion": "2024-01-01"},
		},
		"vertex-ai drops the target": {
			map[string]any{"type": "vertex-ai", "region": "europe-west1", "targetUri": "https://x.example.com"},
			map[string]any{"type": "vertex-ai", "region": "europe-west1"},
		},
		"openai-compatible keeps apiVersion": {
			map[string]any{"type": "openai-compatible", "apiVersion": "v1", "headerNames": []any{"x"}},
			map[string]any{"type": "openai-compatible", "apiVersion": "v1", "headerNames": []any{"x"}},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			in := map[string]any{}
			for k, v := range tc.in {
				in[k] = v
			}

			if got := ProviderWriteConnection(in); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}

			if !reflect.DeepEqual(in, tc.in) {
				t.Fatalf("the input was changed: %v", in)
			}
		})
	}

	if ProviderWriteConnection(nil) != nil {
		t.Fatal("a nil connection maps to non-nil")
	}
}

func TestProviderWriteShape(t *testing.T) {
	p := map[string]any{"slug": "p", "connection": map[string]any{"type": "anthropic", "apiVersion": "2023-06-01"}}

	got := ProviderWriteShape(p)
	if c, _ := got["connection"].(map[string]any); c["anthropicVersion"] != "2023-06-01" || got["slug"] != "p" {
		t.Fatalf("shape = %v", got)
	}

	if c, _ := p["connection"].(map[string]any); c["apiVersion"] != "2023-06-01" {
		t.Fatalf("the input was changed: %v", p)
	}

	noConn := map[string]any{"slug": "p"}
	if got := ProviderWriteShape(noConn); !reflect.DeepEqual(got, noConn) {
		t.Fatalf("shape without a connection = %v", got)
	}
}
