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

package mcpcli

import (
	"testing"
)

func TestGatewayURLHelpers(t *testing.T) {
	for raw, ok := range map[string]bool{
		"http://localhost:8082/": true, "https://gw.example.com/base": true, "localhost:8082": false, "ftp://gw.example.com": false,
		"http://u:p@gw.example.com": false, "http://gw.example.com/?a=1": false, "http://gw.example.com/#x": false,
	} {
		u, err := CheckGatewayURL(raw)
		if (err == nil) != ok || (ok && u[len(u)-1] == '/') {
			t.Errorf("CheckGatewayURL(%q) = %q, %v", raw, u, err)
		}
	}

	if !IsPlaceholderGateway("https://API.company.com/x") || IsPlaceholderGateway("https://gw.example.com") {
		t.Fatal("IsPlaceholderGateway")
	}

	def := map[string]any{"endpointGroups": []any{
		map[string]any{"endpoints": []any{
			map[string]any{"type": "tools-http", "configuration": map[string]any{"target": "https://api.company.com/a"}},
			map[string]any{"type": "tools-http", "configuration": map[string]any{"target": "http://localhost:8082/b"}},
			map[string]any{"type": "tools-mcp", "configuration": map[string]any{"target": "https://mcp.example.com/mcp"}},
		}},
		map[string]any{"endpoints": []any{
			map[string]any{"type": "tools-http", "configuration": map[string]any{"target": "https://other.example.com/c"}},
		}},
	}}

	if got := APIToolTargets(def); len(got) != 3 {
		t.Fatalf("APIToolTargets = %v", got)
	}

	n, skipped := RewriteAPIToolTargets(def, "https://api.company.com", "http://localhost:8082")
	if n != 1 || len(skipped) != 1 || skipped[0] != "https://other.example.com/c" {
		t.Fatalf("rewrite = %d %v", n, skipped)
	}

	if APIToolTargets(def)[0] != "http://localhost:8082/a" {
		t.Fatalf("targets = %v", APIToolTargets(def))
	}

	if err := CheckGatewayTargets(def, "http://localhost:8082"); err == nil {
		t.Fatal("a target off the gateway passed the read-back")
	}

	if n, skipped = RewriteAPIToolTargets(def, "", "http://localhost:8082"); n != 0 || len(skipped) != 1 {
		t.Fatalf("empty entrypoint: %d %v", n, skipped)
	}

	if PlaceholderWarning("https://api.company.com") == "" {
		t.Fatal("empty warning")
	}
}
