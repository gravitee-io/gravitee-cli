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

	"gravitee.io/gctl/internal/mcpcli/mcpclitest"
)

// Completion r1s4 (spike WP3-COMPL-14b): the unit-test classes (route,
// refusal, read-back, errors, output) of create and compose, and the
// catalog tool check both make before any write.

func createServer() *mcpclitest.Server {
	return newFake().
		On("POST", aimP+"/mcp-proxies/_verify/paths", `{"ok":true}`).
		On("POST", aimP+"/mcp-studios", `{"id":"st1"}`).
		On("GET", aimP+"/mcp-proxies/st1", created(false, "tb", "/tb", "t1")).
		On("GET", aimP+"/deployable/st1/general", deployed)
}

var createArgs = []string{"create", "--name", "tb", "--context-path", "/tb", "--tool", "t1"}

func TestCreateOutputsAndErrors(t *testing.T) {
	for _, format := range []string{"json", "yaml", "table", "id"} {
		e := createServer().Factory(format)
		if err := e.Run(NewMCPStudioCmd, createArgs...); err != nil || !strings.Contains(e.Out.String(), "st1") {
			t.Fatalf("-o %s: %v %s", format, err, e.Out.String())
		}
	}

	for name, tc := range map[string]struct {
		s    *mcpclitest.Server
		code int
	}{
		"path taken": {newFake().On("POST", aimP+"/mcp-proxies/_verify/paths", `{"ok":false}`), 6},
		"400":        {createServer().Fail("POST", aimP+"/mcp-studios", 400, `{"message":"bad"}`), 7},
		"500":        {createServer().Fail("POST", aimP+"/mcp-studios", 500, `{}`), 9},
		"no id":      {createServer().On("POST", aimP+"/mcp-studios", `{}`), 6},
	} {
		if code := mcpclitest.Code(tc.s.Factory("json").Run(NewMCPStudioCmd, createArgs...)); code != tc.code {
			t.Errorf("%s: exit %d, want %d", name, code, tc.code)
		}
	}
}

// AIM stores a studio that names a tool the catalog does not hold (spike
// WP3-COMPL-14b): create and compose refuse an unknown id, or a catalog item
// that is not an MCP tool, with exit 2 before any write.
func TestUnknownToolsAreRefusedBeforeAnyWrite(t *testing.T) {
	for name, item := range map[string]string{"missing": "!404", "not a tool": `{"kind":"model"}`} {
		c := createServer().On("GET", aimP+"/catalog/items/t1", item)
		for _, extra := range [][]string{nil, {"--dry-run"}} {
			if code := mcpclitest.Code(c.Factory("json").Run(NewMCPStudioCmd, append(createArgs, extra...)...)); code != 2 || len(c.Mutating()) != 0 {
				t.Fatalf("create, %s tool %v: exit %d, mutating %v", name, extra, code, c.Mutating())
			}
		}

		s := composeServer(true, []string{"t1"}, []string{"t1", "t9"}).On("GET", aimP+"/catalog/items/t9", item)
		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPStudioCmd, "compose", "st1", "--add", "t9")); code != 2 || len(s.Mutating()) != 0 {
			t.Fatalf("compose, %s tool: exit %d, mutating %v", name, code, s.Mutating())
		}
	}

	// compose checks only the added ids: a served tool the catalog lost
	// does not block removing another one.
	s := composeServer(false, []string{"t1", "t2"}, []string{"t1"}).On("GET", aimP+"/catalog/items/t1", "!404")
	if err := s.Factory("json").Run(NewMCPStudioCmd, "compose", "st1", "--remove", "t2"); err != nil {
		t.Fatalf("remove next to a lost tool: %v", err)
	}
}

func TestComposeOutputsAndErrors(t *testing.T) {
	for _, format := range []string{"json", "yaml", "table", "id"} {
		e := composeServer(true, []string{"t1"}, []string{"t1", "t2"}).Factory(format)
		if err := e.Run(NewMCPStudioCmd, "compose", "st1", "--add", "t2"); err != nil || !strings.Contains(e.Out.String(), "st1") {
			t.Fatalf("-o %s: %v %s", format, err, e.Out.String())
		}
	}

	for status, want := range map[int]int{400: 7, 404: 5, 500: 9} {
		s := composeServer(true, []string{"t1"}, []string{"t1", "t2"}).Fail("PUT", aimP+"/mcp-studios/st1/specification", status, `{}`)
		if code := mcpclitest.Code(s.Factory("json").Run(NewMCPStudioCmd, "compose", "st1", "--add", "t2")); code != want {
			t.Errorf("PUT %d: exit %d, want %d", status, code, want)
		}
	}

	missing := newFake().On("GET", aimP+"/mcp-proxies/st9", "!404")
	if code := mcpclitest.Code(missing.Factory("json").Run(NewMCPStudioCmd, "compose", "st9", "--add", "t2")); code != 5 || len(missing.Mutating()) != 0 {
		t.Fatalf("missing studio: exit %d", code)
	}

	// --tool replaces the whole set (aliases of kept tools stay).
	s := composeServer(true, []string{"t1", "t2"}, []string{"t3"})
	if err := s.Factory("json").Run(NewMCPStudioCmd, "compose", "st1", "--tool", "t3"); err != nil {
		t.Fatal(err)
	}

	spec, _ := s.Body(t, "PUT", aimP+"/mcp-studios/st1/specification")["specification"].(map[string]any)
	if mcpclitest.Len(spec["tools"]) != 1 {
		t.Fatalf("specification = %v", spec)
	}
}
