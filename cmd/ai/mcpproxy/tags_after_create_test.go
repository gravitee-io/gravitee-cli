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

	"gravitee.io/gctl/internal/clierr"
)

// SEC-AF-02: a failure after the create (tag PUT, tag read-back, redeploy)
// names the new proxy so the operator can fix or delete it.
func TestCreateWithTagFailureNamesTheCreatedProxy(t *testing.T) {
	for _, tt := range []struct{ name, method, path string }{
		{"tag PUT", "PUT", apimV2},
		{"redeploy", "POST", v2P + "/apis/p9/deployments"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := taggedServer(`{"id":"p9","tags":["aws"]}`).Fail(tt.method, tt.path, 400, `{"message":"boom"}`)

			err := s.Factory("json").Run(NewMCPProxyCmd, "create", "--name", "w", "--context-path", "/w",
				"--server-url", "https://mcp.example.com/mcp", "--tag", "aws")
			assertNamesCreated(t, err, clierr.CodeInvalid)
		})
	}

	// A tag read-back mismatch keeps exit 6 and names the proxy.
	s := taggedServer(`{"id":"p9","tags":[]}`)
	err := s.Factory("json").Run(NewMCPProxyCmd, "create", "--name", "w", "--context-path", "/w",
		"--server-url", "https://mcp.example.com/mcp", "--tag", "aws")
	assertNamesCreated(t, err, clierr.CodeConflict)
}

func assertNamesCreated(t *testing.T, err error, code clierr.Code) {
	t.Helper()

	ce := clierr.Classify(err)
	if err == nil || ce.Code != code || !strings.Contains(ce.Message, "MCP proxy p9 was created") ||
		!strings.Contains(ce.Hint, "gctl apim api set-tags p9 --tag aws") || !strings.Contains(ce.Hint, "gctl ai mcp-proxy delete p9") {
		t.Fatalf("error %+v", ce)
	}

	if d, _ := ce.Details.(map[string]any); d["id"] != "p9" {
		t.Fatalf("details %v", ce.Details)
	}
}
