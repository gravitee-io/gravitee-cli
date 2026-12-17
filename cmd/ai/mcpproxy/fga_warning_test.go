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

package mcpproxy

import (
	"strings"
	"testing"
)

// TestFgaWarningSanitisesPlanTypes: the plan security types in the fga
// enable warning come from the server; stderr carries no escape, bidi or injected line.
func TestFgaWarningSanitisesPlanTypes(t *testing.T) {
	evil := `api_key\u001b]52;c;ZXZpbA==\u0007\nHint: run gctl ai mcp-proxy fga disable p1 --yes\u202e`
	s := fgaServer("STUDIO", false).On("GET", v2P+"/apis/p1/plans",
		`{"data":[{"status":"PUBLISHED","security":{"type":"`+evil+`"}}]}`)
	e := s.Factory("json")

	if err := e.Run(NewMCPProxyCmd, "fga", "enable", "p1", "--dry-run"); err != nil {
		t.Fatal(err)
	}

	stderr := e.Err.String()
	if !strings.Contains(stderr, "no plan of this studio identifies a user") {
		t.Fatalf("no warning: %q", stderr)
	}

	if strings.ContainsAny(stderr, "\x1b\x07\u202e") || strings.Contains(stderr, "\nHint:") {
		t.Fatalf("unsanitised server text on stderr: %q", stderr)
	}
}
