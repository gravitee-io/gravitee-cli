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
	"strings"
	"testing"

	"gravitee.io/gctl/internal/aicmd"
)

// SEC-WP3R2-05 (SEC-08's plaintext rule): an OAuth token URL, or the
// endpoint of a server imported with a credential, on plain http to a host
// that is not loopback is warned in the plan and on stderr.
func TestImportWarnsAboutPlainHTTPCredentials(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	const warn = "is plain http to a host that is not loopback"

	for name, tc := range map[string]struct {
		args []string
		want int
	}{
		"https everywhere": {oauthArgs("https://mcp.example.com/mcp"), 0},
		"http token url":   {withTokenURL(oauthArgs("https://mcp.example.com/mcp"), "http://auth.example.com/token"), 1},
		"http endpoint":    {oauthArgs("http://mcp.example.com/mcp"), 1},
		"both":             {withTokenURL(oauthArgs("http://mcp.example.com/mcp"), "http://auth.example.com/token"), 2},
		"loopback":         {withTokenURL(oauthArgs("http://localhost:9000/mcp"), "http://127.0.0.1:9000/token"), 0},
		"stored endpoint":  {append(oauthArgs("https://mcp.example.com/mcp"), "--endpoint", "http://mcp.example.com/mcp"), 1},
	} {
		t.Run(name, func(t *testing.T) {
			s := oauthServer(map[string]any{})
			e := s.Factory("json")
			e.In.WriteString(clientSecret + "\n")

			if err := e.Run(NewMCPServerCmd, append(tc.args, "--dry-run")...); err != nil {
				t.Fatal(err)
			}

			if got := strings.Count(e.Err.String(), warn); got != tc.want {
				t.Fatalf("stderr warnings %d, want %d: %q", got, tc.want, e.Err.String())
			}

			if got := strings.Count(e.Out.String(), warn); got != tc.want {
				t.Fatalf("plan notes %d, want %d", got, tc.want)
			}

			if len(s.Mutating()) != 0 || strings.Contains(e.Out.String()+e.Err.String(), clientSecret) {
				t.Fatalf("dry run: mutating %v or the secret printed", s.Mutating())
			}
		})
	}

	// Without a credential a plain http endpoint carries nothing secret.
	s := importServer()
	e := s.Factory("json")

	if err := e.Run(NewMCPServerCmd, "import", "--url", "http://mcp.example.com/mcp", "--name", "weather", "--dry-run"); err != nil ||
		strings.Contains(e.Err.String(), warn) {
		t.Fatalf("no credential: err %v, stderr %q", err, e.Err.String())
	}
}

func withTokenURL(args []string, url string) []string {
	out := append([]string{}, args...)
	for i, a := range out {
		if a == "--oauth-token-url" {
			out[i+1] = url
		}
	}

	return out
}
