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

package mcpstudio

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
)

// SEC-AF-02: a failure after the studio create (tag PUT, redeploy) names the
// created studio, keeps the exit code and puts the id in error.details.
func TestCreateStudioWithTagFailureNamesTheStudio(t *testing.T) {
	for _, tt := range []struct{ name, method, path string }{
		{"tag PUT", "PUT", apimV2},
		{"redeploy", "POST", v2P + "/apis/st1/deployments"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := taggedStudio(`{"id":"st1","tags":["aws"]}`).Fail(tt.method, tt.path, 400, `{"message":"boom"}`)
			err := s.Factory("json").Run(NewMCPStudioCmd, "create", "--name", "toolbelt", "--context-path", "tb",
				"--tool", "t1", "--fga", "--tag", "aws")

			ce := clierr.Classify(err)
			if err == nil || ce.Code != clierr.CodeInvalid || !strings.Contains(ce.Message, "MCP proxy st1 was created") ||
				!strings.Contains(ce.Hint, "set-tags st1 --tag aws") || !strings.Contains(ce.Hint, "mcp-proxy delete st1") {
				t.Fatalf("error %+v", ce)
			}

			if d, _ := ce.Details.(map[string]any); d["id"] != "st1" {
				t.Fatalf("details %v", ce.Details)
			}
		})
	}
}
