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

package mcpserver

import (
	"testing"

	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

// FB-37: a Docker service name with '_' in --url, --endpoint or
// --oauth-token-url is refused in the dry run (exit 2, nothing sent).
func TestImportRefusesUnderscoreHosts(t *testing.T) {
	for _, args := range [][]string{
		{"import", "--url", "http://mcp_tenant_a:8080/mcp", "--dry-run"},
		{"import", "--url", "https://mcp.example.com/mcp", "--endpoint", "http://mcp_tenant_a:8080/mcp", "--dry-run"},
		{"create", "--name", "n", "--source", "src1", "--url", "http://mcp_tenant_a:8080/mcp", "--dry-run"},
	} {
		s := importServer()
		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, args...)); code != 2 || len(s.Calls()) != 0 {
			t.Fatalf("%v: exit %d, calls %v", args, code, s.Calls())
		}
	}

	s := importServer()
	if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, "import", "--url", "http://mcp-tenant-a:8080/mcp", "--dry-run")); code != 0 {
		t.Fatalf("hyphen host: exit %d", code)
	}
}
