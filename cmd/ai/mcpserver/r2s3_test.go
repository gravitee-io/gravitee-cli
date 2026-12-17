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

	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

// Completion r2s3 (spike WP3-R2S3-1): update refuses what create and add
// refuse (an unknown transport, a taken server name, a taken child name or
// uri) before any write, and the update and add read-backs check what they
// sent.

const plainServer = `{"id":"s1","sourceId":"src1","entityId":"mcp-server.weather","definition":{"serverInfo":{"name":"weather","version":"1"}},` +
	`"extensions":{"endpoint":"https://a.example.com","transport":"http"},"metadata":{"team":"a"}}`

func otherServer(id, name string) string {
	return `{"id":"` + id + `","entityId":"mcp-server.` + slug(name) + `","definition":{"serverInfo":{"name":"` + name + `"}}}`
}

// An unknown transport is exit 2 and a name another server answers to is
// exit 6, both before any write; the dry run refuses too.
func TestServerUpdateRefusesBogusTransportAndTakenName(t *testing.T) {
	list := page(otherServer("s1", "weather"), otherServer("s2", "Billing API"))

	for name, tc := range map[string]struct {
		patch string
		code  int
	}{
		"bogus transport":     {`{"extensions":{"transport":"bogus"}}`, 2},
		"empty transport":     {`{"extensions":{"transport":""}}`, 2},
		"taken name":          {`{"definition":{"serverInfo":{"name":"Billing API"}}}`, 6},
		"taken name any case": {`{"definition":{"serverInfo":{"name":"billing api"}}}`, 6},
		"taken slug":          {`{"definition":{"serverInfo":{"name":"billing_api"}}}`, 6},
	} {
		for _, extra := range [][]string{nil, {"--dry-run"}} {
			s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers", list).On("GET", aimP+"/catalog/mcp-servers/s1", plainServer).
				On("PUT", aimP+"/catalog/mcp-servers/s1", `{}`)

			args := append([]string{"update", "s1", "-f", writeFile(t, "p.json", tc.patch)}, extra...)
			if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, args...)); code != tc.code || len(s.Mutating()) != 0 {
				t.Fatalf("%s %v: exit %d (want %d), mutating %v", name, extra, code, tc.code, s.Mutating())
			}
		}
	}

	// A stored bogus transport the file leaves alone does not block an update.
	bogus := strings.Replace(plainServer, `"transport":"http"`, `"transport":"bogus"`, 1)
	meta := writeFile(t, "m.json", `{"metadata":{"team":"b"}}`)
	s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", bogus, strings.Replace(bogus, `"team":"a"`, `"team":"b"`, 1)).
		On("PUT", aimP+"/catalog/mcp-servers/s1", `{}`)

	if err := s.Factory("json").Run(NewMCPServerCmd, "update", "s1", "-f", meta); err != nil {
		t.Fatalf("metadata update of a server with a stored bogus transport: %v", err)
	}
}

// A rename to a free name (or its own name in another case) lists the
// servers, plans W with a note that the entityId is kept, and reads back.
func TestServerRenameNotesTheKeptEntityID(t *testing.T) {
	for _, newName := range []string{"weather-v2", "Weather"} {
		patch := writeFile(t, "p.json", `{"definition":{"serverInfo":{"name":"`+newName+`","version":"1"}}}`)
		after := strings.Replace(plainServer, `"name":"weather"`, `"name":"`+newName+`"`, 1)
		mk := func() *mcpclitest.Server {
			return mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers", page(otherServer("s1", "weather"), otherServer("s2", "billing"))).
				On("GET", aimP+"/catalog/mcp-servers/s1", plainServer, after).On("PUT", aimP+"/catalog/mcp-servers/s1", `{}`)
		}

		s := mk()

		plan := mcpclitest.Plan(t, s, NewMCPServerCmd, "update", "s1", "-f", patch)
		if notes := strings.Join(plan.Notes, " "); plan.Tier != cmdmeta.TierWrite || !strings.Contains(notes, "server name: weather -> "+newName) ||
			!strings.Contains(notes, "entityId mcp-server.weather is kept") || len(s.Mutating()) != 0 {
			t.Fatalf("%s: plan %s %v", newName, plan.Tier, plan.Notes)
		}

		s = mk()
		if err := s.Factory("json").Run(NewMCPServerCmd, "update", "s1", "-f", patch); err != nil {
			t.Fatalf("%s: %v", newName, err)
		}

		if b := s.Body(t, "PUT", aimP+"/catalog/mcp-servers/s1"); b["entityId"] != "mcp-server.weather" {
			t.Fatalf("%s: PUT entityId %v", newName, b["entityId"])
		}
	}
}

// Every extensions and metadata key of the patch must read back: a key AIM
// dropped (spike: an unknown extensions key) or a value it changed is exit 6
// after the write; a credential reads back masked and only needs to be there.
func TestServerUpdateReadsBackExtensionsAndMetadata(t *testing.T) {
	for name, tc := range map[string]struct {
		patch, after string
		code         int
	}{
		"dropped extensions key": {`{"extensions":{"customKey":"y"}}`, plainServer, 6},
		"metadata not stored": {`{"metadata":{"team":"b"}}`,
			plainServer, 6},
		"metadata stored": {`{"metadata":{"team":"b"}}`,
			strings.Replace(plainServer, `"team":"a"`, `"team":"b"`, 1), 0},
		"credential stored masked": {`{"extensions":{"authHeaderName":"X-Key","authHeaderValue":"s3cret"}}`,
			strings.Replace(plainServer, `"transport":"http"`, `"transport":"http","authHeaderName":"X-Key","authHeaderValue":"s3cret"`, 1), 0},
		"credential not stored": {`{"extensions":{"authHeaderName":"X-Key","authHeaderValue":"s3cret"}}`,
			strings.Replace(plainServer, `"transport":"http"`, `"transport":"http","authHeaderName":"X-Key"`, 1), 6},
	} {
		args := []string{"update", "s1", "-f", writeFile(t, "p.json", tc.patch)}
		mk := func() *mcpclitest.Server {
			return mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", plainServer, tc.after).On("PUT", aimP+"/catalog/mcp-servers/s1", `{}`)
		}

		if strings.Contains(tc.patch, "authHeaderValue") {
			token := mcpclitest.Token(t, mk(), NewMCPServerCmd, args...)
			args = append(args, "--confirm", token)
		}

		s := mk()
		err := s.Factory("json").Run(NewMCPServerCmd, args...)

		if code := mcpclitest.Code(err); code != tc.code || len(s.Mutating()) != 1 {
			t.Fatalf("%s: exit %d (want %d), mutating %v", name, code, tc.code, s.Mutating())
		}

		if tc.code == 6 && !strings.Contains(err.Error(), "does not read back as sent") {
			t.Fatalf("%s: error %q", name, err)
		}
	}
}

// A child update to a name (uri for a resource) another child of the server
// holds is exit 6 before any write (AIM would store it, PG-WP3-13); its own
// name in another case is not a clash; a blank name is exit 2.
func TestChildUpdateRefusesATakenName(t *testing.T) {
	siblings := page(tool("c1", "s1", "echo"), tool("c2", "s1", "Lookup Thing"))

	for name, tc := range map[string]struct {
		kind, patch string
		code        int
	}{
		"tool taken":         {"tool", `{"name":"Lookup Thing"}`, 6},
		"tool taken case":    {"tool", `{"name":"lookup thing"}`, 6},
		"tool taken slug":    {"tool", `{"name":"lookup_thing"}`, 6},
		"tool blank":         {"tool", `{"name":" "}`, 2},
		"prompt taken":       {"prompt", `{"name":"Lookup Thing"}`, 6},
		"resource uri taken": {"resource", `{"uri":"file:///b"}`, 6},
	} {
		kinds := map[string]string{"tool": "tools", "prompt": "prompts", "resource": "resources"}[tc.kind]
		cur := tool("c1", "s1", "echo")
		list := siblings

		if tc.kind == "resource" {
			cur = `{"id":"c1","sourceId":"src1","parentId":"s1","definition":{"uri":"file:///a","name":"a"}}`
			list = page(cur, `{"id":"c2","parentId":"s1","definition":{"uri":"file:///b","name":"b"}}`)
		}

		for _, extra := range [][]string{nil, {"--dry-run"}} {
			s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1/"+kinds+"/c1", cur).On("GET", aimP+"/catalog/mcp-servers/s1/"+kinds, list).
				On("PUT", aimP+"/catalog/mcp-servers/s1/"+kinds+"/c1", `{}`)

			args := append([]string{tc.kind, "update", "s1", "c1", "-f", writeFile(t, "p.json", tc.patch)}, extra...)
			if code := mcpclitest.Code(s.Factory("json").Run(NewMCPServerCmd, args...)); code != tc.code || len(s.Mutating()) != 0 {
				t.Fatalf("%s %v: exit %d (want %d), mutating %v", name, extra, code, tc.code, s.Mutating())
			}
		}
	}

	// Its own name in another case: the list skips the child itself.
	patch := writeFile(t, "p.json", `{"name":"ECHO"}`)
	cur := tool("c1", "s1", "echo")
	s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1/tools/c1", cur, strings.Replace(cur, `"name":"echo"`, `"name":"ECHO"`, 1)).
		On("GET", aimP+"/catalog/mcp-servers/s1/tools", siblings).On("PUT", aimP+"/catalog/mcp-servers/s1/tools/c1", `{}`)

	if err := s.Factory("json").Run(NewMCPServerCmd, "tool", "update", "s1", "c1", "-f", patch); err != nil {
		t.Fatalf("rename to its own name in upper case: %v", err)
	}

	mcpclitest.WantCalls(t, s, "GET "+aimP+"/catalog/mcp-servers/s1/tools/c1", "GET "+aimP+"/catalog/mcp-servers/s1/tools?page=1&perPage=100",
		"PUT "+aimP+"/catalog/mcp-servers/s1/tools/c1", "GET "+aimP+"/catalog/mcp-servers/s1/tools/c1", "GET "+aimP+"/catalog/mcp-servers/s1/tools/c1")
}

// The add read-back requires the requested name (uri for a resource).
func TestChildAddReadsBackTheName(t *testing.T) {
	for kind, def := range map[string]string{"tool": `{"name":"Echo"}`, "resource": `{"uri":"file:///a","name":"a"}`} {
		kinds := map[string]string{"tool": "tools", "resource": "resources"}[kind]
		other := tool("c1", "s1", "Other")

		if kind == "resource" {
			other = `{"id":"c1","parentId":"s1","definition":{"uri":"file:///z"}}`
		}

		s := mcpclitest.New().On("GET", aimP+"/catalog/mcp-servers/s1", server("s1")).On("GET", aimP+"/catalog/mcp-servers/s1/"+kinds, page()).
			On("POST", aimP+"/catalog/mcp-servers/s1/"+kinds, `{"id":"c1"}`).On("GET", aimP+"/catalog/mcp-servers/s1/"+kinds+"/c1", other)

		err := s.Factory("json").Run(NewMCPServerCmd, kind, "add", "s1", "-f", writeFile(t, "d.json", def))
		if code := mcpclitest.Code(err); code != 6 || !strings.Contains(err.Error(), "reads back with another") {
			t.Fatalf("%s add read-back with another name: exit %d (%v)", kind, code, err)
		}
	}
}
