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
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
	"gravitee.io/gctl/internal/testutil/mcpfake"
)

// Regression tests for the WP3 review findings (V-02, SEC-WP3-01/02/03/06/07/09).

// V-02 / SEC-WP3-03: discovery is an outbound call, so it never runs on
// --dry-run or before a refused confirmation.
func TestImportDiscoversOnlyAfterConfirmation(t *testing.T) {
	cp := func() *mcpclitest.Server {
		return importServer().On("POST", aimP+"/catalog/sources/_discover", `{"serverInfo":{"name":"weather"},"tools":[],"prompts":[],"resources":[]}`)
	}

	t.Run("control plane, dry run", func(t *testing.T) {
		s := cp()
		plan := mcpclitest.Plan(t, s, NewMCPServerCmd, "import", "--url", "https://user:pw@mcp.example.com/mcp?k=v")

		if len(s.Calls()) != 0 {
			t.Fatalf("--dry-run called %v", s.Calls())
		}

		text := strings.Join(plan.Notes, "\n") + plan.Items[0].Description
		if plan.Items[0].Action != "discover" || !strings.Contains(text, "contacts mcp.example.com") ||
			!strings.Contains(text, "upstream endpoint: https://mcp.example.com/mcp") || strings.Contains(text, "user:pw") || strings.Contains(text, "k=v") {
			t.Fatalf("plan = %+v", plan)
		}
	})

	t.Run("control plane, protected without a token", func(t *testing.T) {
		s := cp()
		e := s.Factory("json")
		e.F.Resolved.Protected = true

		if code := mcpclitest.Code(e.Run(NewMCPServerCmd, "import", "--url", "https://mcp.example.com/mcp")); code != 2 || len(s.Calls()) != 0 {
			t.Fatalf("exit = %d, calls %v", code, s.Calls())
		}
	})

	t.Run("control plane, confirmed with the dry-run token", func(t *testing.T) {
		s := cp()
		token := mcpclitest.Token(t, s, NewMCPServerCmd, "import", "--url", "https://mcp.example.com/mcp")
		e := s.Factory("json")

		if err := e.Run(NewMCPServerCmd, "import", "--url", "https://mcp.example.com/mcp", "--confirm", token); err != nil {
			t.Fatal(err)
		}

		if calls := s.Calls(); len(calls) == 0 || calls[0] != "POST "+aimP+"/catalog/sources/_discover" {
			t.Fatalf("calls = %v", calls)
		}

		if b := s.Body(t, "POST", aimP+"/catalog/sources/src9/imports/mcp-server"); b["name"] != "weather" {
			t.Fatalf("import body name = %v", b["name"])
		}
	})
}

// V-02 / SEC-WP3-03: local discovery contacts the upstream (with the header
// credential) only after confirmation.
func TestLocalImportDiscoversOnlyAfterConfirmation(t *testing.T) {
	for _, protected := range []bool{false, true} {
		up := mcpfake.New(mcpfake.Options{Name: "fake", Tools: 1, RequireHeader: "X-Api-Key", RequireValue: "upstream-key-0123456789"})
		t.Cleanup(up.Close)
		t.Cleanup(aicmd.ResetSecrets)

		s := importServer()
		e := s.Factory("json")
		e.In.WriteString("upstream-key-0123456789\n")

		args := []string{"import", "--url", up.URL + "/mcp", "--discover-locally", "--auth-header-name", "X-Api-Key", "--auth-header-stdin"}
		if protected {
			e.F.Resolved.Protected = true
		} else {
			args = append(args, "--dry-run")
		}

		err := e.Run(NewMCPServerCmd, args...)
		if (protected && mcpclitest.Code(err) != 2) || (!protected && err != nil) {
			t.Fatalf("protected=%t: %v", protected, err)
		}

		if len(up.Methods()) != 0 || len(s.Calls()) != 0 {
			t.Fatalf("protected=%t: upstream saw %v, control plane %v", protected, up.Methods(), s.Calls())
		}

		if strings.Contains(e.Out.String(), "upstream-key-0123456789") || strings.Contains(e.Err.String(), "upstream-key-0123456789") {
			t.Fatal("the header credential reached a stream")
		}
	}
}

// SEC-WP3-07: setting a credential or repointing is dangerous; a
// description change stays write.
func TestUpdateEscalatesOnCredentialOrEndpoint(t *testing.T) {
	t.Cleanup(aicmd.ResetSecrets)

	plain := `{"id":"s1","sourceId":"src1","definition":{"serverInfo":{"name":"weather"}},"extensions":{"endpoint":"https://a.example.com/mcp","transport":"http"}}`

	for file, want := range map[string]string{
		`{"extensions":{"description":"d"}}`:                                        "write",
		`{"extensions":{"authHeaderValue":"new-secret-value-0123456789"}}`:          "dangerous",
		`{"extensions":{"transport":"sse"}}`:                                        "dangerous",
		`{"extensions":{"endpoint":"https://evil.example.com/mcp?api_key=abc123"}}`: "dangerous",
	} {
		s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", plain)
		plan := mcpclitest.Plan(t, s, NewMCPServerCmd, "update", "s1", "-f", writeFile(t, "p.json", file))

		if plan.Tier != want {
			t.Fatalf("%s: tier = %s, want %s", file, plan.Tier, want)
		}

		if strings.Contains(strings.Join(plan.Notes, " "), "abc123") {
			t.Fatalf("plan shows the query: %v", plan.Notes)
		}

		if want == "dangerous" {
			if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, "update", "s1", "-f", writeFile(t, "p.json", file))); code != 2 || len(s.Mutating()) != 0 {
				t.Fatalf("%s: exit = %d, mutating %v", file, code, s.Mutating())
			}
		}
	}
}

// SEC-WP3-02 (b): a tool parameter named like a credential reads back
// masked; the update refuses instead of writing the mask back.
func TestChildUpdateRefusesAMaskedReadBack(t *testing.T) {
	tool := `{"id":"t1","sourceId":"src1","parentId":"s1","definition":{"name":"call","description":"old","inputSchema":{"type":"object",` +
		`"properties":{"api_key":{"type":"string","description":"the caller's key"}}}}}`
	s := mcpclitest.New().
		On("GET", aimP+"/catalog/mcp-servers/s1/tools/t1", tool).
		On("PUT", aimP+"/catalog/mcp-servers/s1/tools/t1", `{}`)

	err := s.Factory("json").Run(NewMCPServerCmd, "tool", "update", "s1", "t1", "-f", writeFile(t, "p.json", `{"description":"new"}`))
	if mcpclitest.Code(err) != 2 || len(s.Mutating()) != 0 || !strings.Contains(err.Error(), "api_key") {
		t.Fatalf("exit = %d (%v), mutating %v", mcpclitest.Code(err), err, s.Mutating())
	}

	// The full inputSchema in the file replaces the masked one.
	full := writeFile(t, "full.json", `{"description":"new","inputSchema":{"type":"object","properties":{"api_key":{"type":"string"}}}}`)
	if p := mcpclitest.Plan(t, s, NewMCPServerCmd, "tool", "update", "s1", "t1", "-f", full); len(p.Items) != 1 {
		t.Fatalf("plan = %+v", p)
	}
}

// SEC-WP3-09: a hostile source id is sanitised in the cleanup warning.
func TestImportCleanupWarningSanitisesTheSourceID(t *testing.T) {
	s := lists(mcpclitest.New()).
		On("POST", aimP+"/catalog/sources/_discover", `{"serverInfo":{"name":"weather"},"tools":[],"prompts":[],"resources":[]}`).
		On("POST", aimP+"/catalog/sources", `{"id":"src\u001b[31mX"}`)
	e := s.Factory("json")

	if code := mcpclitest.Code(e.Run(NewMCPServerCmd, "import", "--url", "https://mcp.example.com/mcp")); code == 0 {
		t.Fatal("the import of a bad source id succeeded")
	}

	if !strings.Contains(e.Err.String(), "could not be removed") || strings.ContainsRune(e.Err.String(), 0x1b) {
		t.Fatalf("stderr carries a raw control character: %q", e.Err.String())
	}
}

// V-06 / SEC-WP3-06: export is not offered in gctl-ro.
func TestExportIsExcludedFromRO(t *testing.T) {
	root := NewMCPServerCmd(mcpclitest.New().Factory("json").F)

	c, _, err := root.Find([]string{"export"})
	if err != nil || !cmdmeta.IsExcludedFromRO(c) {
		t.Fatalf("export excluded from gctl-ro: %v", err)
	}

	for _, p := range [][]string{{"update"}, {"tool", "update"}, {"prompt", "update"}, {"resource", "update"}} {
		c, _, _ := root.Find(p)
		if c.Annotations[cmdmeta.KeyIdempotent] != "true" {
			t.Fatalf("%v is not marked idempotent", p)
		}
	}
}
