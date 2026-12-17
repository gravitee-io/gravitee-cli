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

package gammafake

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// mcp routes (owner: wp3-mcp): MCP proxies and catalog MCP servers, served
// from the recorded 4.14.3 fixtures where one exists; writes answer the
// shapes recorded by the WP3 spikes (spikes.md).
func init() {
	register("mcp", func(s *Server) {
		const aim = "/gamma/organizations/{org}/environments/{env}/modules/aim"

		s.Handle(http.MethodGet, aim+"/mcp-proxies", ByQuery("page", map[string]string{"0": "aim.mcp-proxies.page0", "1": "aim.mcp-proxies.page1"}, "aim.mcp-proxies.past-end"))
		s.Handle(http.MethodGet, aim+"/mcp-proxies/{id}", Fixture("aim.mcp-proxy.proxy"))
		s.Handle(http.MethodGet, aim+"/mcp-proxies/{id}/human-approval", JSON(`{"enabled":false,"managedByAutomation":false}`))
		s.Handle(http.MethodGet, aim+"/mcp-proxies/{id}/_export", JSON(`{"export":{"source":"gamma"},"api":{"name":"proxy"},"gamma":{"mode":"PROXY"},"plans":[],"members":[],"metadata":[],"pages":[],"apiMedia":[]}`))
		s.Handle(http.MethodPost, aim+"/mcp-proxies/_verify/paths", JSON(`{"ok":true}`))
		s.Handle(http.MethodPost, aim+"/mcp-proxies/_import/preview", JSON(`{"name":"proxy","mode":"PROXY","contextPath":"/proxy","toolCount":0,"promptCount":0,"resourceCount":0,"upstreamAuthProvided":false,"plans":[]}`))
		s.Handle(http.MethodPost, aim+"/mcp-proxies/{id}/_import/preview", JSON(`{"name":"proxy","mode":"PROXY","contextPath":"/proxy","toolCount":0,"promptCount":0,"resourceCount":0,"upstreamAuthProvided":false,"plans":[]}`))
		s.Handle(http.MethodGet, aim+"/catalog/mcp-servers", Fixture("aim.catalog.mcp-servers"))
		s.Handle(http.MethodGet, aim+"/catalog/mcp-servers/{id}", Fixture("aim.catalog.mcp-server"))
		s.Handle(http.MethodGet, aim+"/catalog/mcp-servers/{id}/tools", Fixture("aim.catalog.mcp-server.tools"))
		s.Handle(http.MethodGet, aim+"/catalog/mcp-servers/{id}/prompts", JSON(`{"data":[],"pagination":{"page":1,"perPage":10,"totalCount":0}}`))
		s.Handle(http.MethodGet, aim+"/catalog/mcp-servers/{id}/resources", JSON(`{"data":[],"pagination":{"page":1,"perPage":10,"totalCount":0}}`))
		s.Handle(http.MethodGet, aim+"/catalog/mcp-servers/{id}/_export", JSON(`{"kind":"mcp-server","version":1,"entityId":"mcp-server.x","definition":{"serverInfo":{"name":"x","version":"1"}},"extensions":{"endpoint":"https://mcp.example.com/mcp","transport":"http"},"tools":[],"prompts":[],"resources":[]}`))
		s.Handle(http.MethodPost, aim+"/catalog/mcp-servers/_parse", JSON(`{"warnings":[]}`))

		// Writes of the completion r1s2 leaves (shapes from spikes SB-MCP-1/5/6/7,
		// WP3-COMPL-7/8). The fake is stateless: a read-back shows the
		// recorded fixture, not the written state.
		s.Handle(http.MethodPost, aim+"/mcp-proxies", wp3Status(http.StatusCreated, `{"id":"`+wp3ProxyID+`"}`))
		s.Handle(http.MethodPost, aim+"/mcp-proxies/_import/definition", wp3Status(http.StatusCreated, `{"id":"`+wp3ProxyID+`"}`))
		s.Handle(http.MethodPut, aim+"/mcp-proxies/{id}/_import/definition", JSON(`{"id":"`+wp3ProxyID+`"}`))
		// Round 2 session 2: the duplicate, the server create and the server
		// import keep what they wrote, so the CLI read-back (contextPath of
		// the copy; name and source of the server) sees it.
		st := &wp3Written{}
		s.Handle(http.MethodPost, aim+"/mcp-proxies/{id}/_duplicate", st.duplicate)
		s.Handle(http.MethodGet, aim+"/mcp-proxies/"+wp3CopyID, st.copyOf)
		s.Handle(http.MethodGet, aim+"/catalog/mcp-servers/"+wp3ServerID, st.server)

		for _, sec := range []string{"entrypoints", "protocol-versions", "connection"} {
			s.Handle(http.MethodPut, aim+"/mcp-proxies/{id}/"+sec, JSON(`{}`))
		}

		s.Handle(http.MethodPut, aim+"/mcp-proxies/{id}/human-approval", JSON(`{"enabled":true,"managedByAutomation":false,"deployment":"DEPLOYED"}`))
		s.Handle(http.MethodPost, aim+"/catalog/mcp-servers", st.createServer)
		s.Handle(http.MethodDelete, aim+"/catalog/mcp-servers/{id}", wp3Status(http.StatusNoContent, ``))
		s.Handle(http.MethodPost, aim+"/catalog/sources/{id}/imports/mcp-server", st.importServer)

		// Completion r1s3 (spikes WP3-COMPL-11/12): the server update, resync
		// (toolCount equals the recorded tools page, so the read-back holds),
		// the tool child writes and the API tool import. A child read names
		// the server of its path as parent, like a child of that server.
		s.Handle(http.MethodPut, aim+"/catalog/mcp-servers/{id}", Fixture("aim.catalog.mcp-server"))
		s.Handle(http.MethodPost, aim+"/catalog/sources/{id}/imports/mcp-server/resync",
			JSON(`{"server":{"id":"`+wp3ServerID+`"},"toolCount":1,"promptCount":0,"resourceCount":0}`))
		// Completion r1s4: the prompt and resource child writes share the
		// tool routes (WP3-COMPL-11 shapes).
		for _, kind := range []string{"tools", "prompts", "resources"} {
			s.Handle(http.MethodGet, aim+"/catalog/mcp-servers/{id}/"+kind+"/{childId}", st.child)
			s.Handle(http.MethodPost, aim+"/catalog/mcp-servers/{id}/"+kind, st.addChild)
			s.Handle(http.MethodPut, aim+"/catalog/mcp-servers/{id}/"+kind+"/{childId}", wp3Tool)
			s.Handle(http.MethodDelete, aim+"/catalog/mcp-servers/{id}/"+kind+"/{childId}", wp3Status(http.StatusNoContent, ``))
		}
		s.Handle(http.MethodPost, aim+"/catalog/mcp-servers/{id}/tools/_importFromApis",
			wp3Status(http.StatusCreated, `{"data":[{"id":"`+wp3ToolID+`","kind":"mcp-tool","sourceId":"`+wp3APISourceID+`","sourceKind":"apim.api",`+
				`"definition":{"name":"getThing","inputSchema":{"type":"object"}}}]}`))

		// Completion r1s4 (spikes SB-MCP, SB-MCP-2/3, WP3-COMPL-1/13b/14b): an
		// entry import answers the recorded mcp.manual server; a connection
		// test answers a discovery result; a studio create answers the
		// recorded studio, whose tools are catalog MCP tools.
		s.Handle(http.MethodPost, aim+"/catalog/mcp-servers/_import",
			wp3Status(http.StatusCreated, `{"server":{"id":"`+wp3ServerID+`"},"created":true,"toolCount":0,"promptCount":0,"resourceCount":0,"warnings":[]}`))
		s.Handle(http.MethodPost, aim+"/catalog/sources/{id}/imports/mcp-server/_test-connection",
			JSON(`{"protocolVersion":"2025-11-25","serverInfo":{"name":"fake","version":"1"},"capabilities":{},"tools":[{"name":"echo"}],"prompts":[],"resources":[]}`))
		s.Handle(http.MethodPost, aim+"/mcp-studios", wp3Status(http.StatusCreated, `{"id":"`+wp3StudioID+`"}`))
		s.Handle(http.MethodPut, aim+"/mcp-studios/{id}/specification", JSON(`{}`))
		s.Handle(http.MethodGet, aim+"/mcp-proxies/"+wp3StudioID, Fixture("aim.mcp-proxy.studio"))

		// Completion r1s5: the catalog server whose tools the recorded studio
		// serves (set-upstream-auth needs one).
		s.Handle(http.MethodGet, aim+"/catalog/mcp-servers/"+wp3StudioServerID,
			JSON(`{"id":"`+wp3StudioServerID+`","definition":{"serverInfo":{"name":"toolbelt-upstream"}},"extensions":{"endpoint":"https://mcp.example.com/mcp","transport":"http"}}`))
		s.Handle(http.MethodGet, aim+"/catalog/mcp-servers/"+wp3StudioServerID+"/tools", wp3StudioServerTools)

		for _, tool := range append(wp3StudioTools, wp3ExampleTools...) {
			s.Handle(http.MethodGet, aim+"/catalog/items/"+tool, JSON(`{"id":"`+tool+`","kind":"mcp-tool","entityId":"mcp-tool.fake","definition":{"name":"echo-`+tool[:8]+`"}}`))
		}
	})
}

// wp3Tool answers a catalog MCP tool (or prompt or resource) whose parent
// is the server of the path (the stateless fake keeps no children).
func wp3Tool(r *http.Request) Response {
	segs := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	server, tool := segs[len(segs)-3], segs[len(segs)-1]

	return Response{Status: http.StatusOK, Body: []byte(`{"id":"` + tool + `","kind":"mcp-tool","parentId":"` + server +
		`","sourceId":"b864f177-c062-59c2-8b0a-e6ccf1e9a6e4","entityId":"mcp-tool.fake.echo",` +
		`"definition":{"name":"echo","uri":"file:///fake/echo","description":"Echo","inputSchema":{"type":"object"}}}`)}
}

// addChild keeps the name (uri for a resource) of a child added through the
// fake, so the add read-back of wp3ToolID shows it (round 2 session 3).
func (w *wp3Written) addChild(r *http.Request) Response {
	var b struct {
		Definition struct {
			Name string `json:"name"`
			URI  string `json:"uri"`
		} `json:"definition"`
	}

	_ = json.NewDecoder(r.Body).Decode(&b)

	segs := split(r.URL.Path)

	w.mu.Lock()
	if w.added == nil {
		w.added = map[string][2]string{}
	}

	w.added[segs[len(segs)-1]] = [2]string{b.Definition.Name, b.Definition.URI}
	w.mu.Unlock()

	return Response{Status: http.StatusCreated, Body: []byte(`{"id":"` + wp3ToolID + `"}`)}
}

// child answers wp3Tool, with the name and uri of the last child of that
// kind added through the fake when the id is the one the add answered.
func (w *wp3Written) child(r *http.Request) Response {
	segs := split(r.URL.Path)

	w.mu.Lock()
	added, ok := w.added[segs[len(segs)-2]]
	w.mu.Unlock()

	resp := wp3Tool(r)
	if !ok || segs[len(segs)-1] != wp3ToolID {
		return resp
	}

	var m map[string]any
	if json.Unmarshal(resp.Body, &m) != nil {
		return resp
	}

	if def, _ := m["definition"].(map[string]any); def != nil {
		def["name"], def["uri"] = added[0], added[1]
	}

	resp.Body, _ = json.Marshal(m)

	return resp
}

// Ids of the recorded aim.mcp-proxy.proxy and aim.catalog.mcp-server
// fixtures (a read-back of a write finds them), and of a duplicate.
const (
	wp3ProxyID  = "91b4d8f1-2d72-59a9-8073-7ea05e0638d4"
	wp3ServerID = "fba58f71-0c00-5bf2-b210-ae7a67b933e8"
	wp3CopyID   = "91b4d8f1-0000-4000-8000-0000000000c0"

	wp3StudioID = "189177bd-018d-5e43-9b71-cf25e35af662"

	wp3ToolID      = "0f4f2520-0000-4000-8000-000000000002"
	wp3APISourceID = "9a1c7e52-0000-4000-8000-0000000000cc"
)

// wp3StudioTools are the tool ids the recorded aim.mcp-proxy.studio serves.
var wp3StudioTools = []string{
	"629d7d81-59ca-54dc-ad46-30af797ceb91", "0f4f2520-ef33-56c4-b6ec-c501342ad2b0", "d16f6533-f272-5c58-af23-efac58a22b29",
}

// wp3ExampleTools are the tool ids of the mcp-studio help examples.
var wp3ExampleTools = []string{"4c1d2e3f-0000-4000-8000-000000000011", "9e2a5b6c-0000-4000-8000-000000000012"}

// wp3StudioServerID is the catalog server of the recorded studio's tools.
const wp3StudioServerID = "7b2f0c1d-0000-4000-8000-000000000013"

func wp3StudioServerTools(*http.Request) Response {
	items := make([]string, 0, len(wp3StudioTools))
	for _, id := range wp3StudioTools {
		items = append(items, `{"id":"`+id+`","kind":"mcp-tool","parentId":"`+wp3StudioServerID+`","definition":{"name":"t-`+id[:4]+`"}}`)
	}

	return Response{Status: http.StatusOK, Body: []byte(`{"data":[` + strings.Join(items, ",") +
		`],"pagination":{"page":1,"perPage":100,"totalCount":` + strconv.Itoa(len(items)) + `}}`)}
}

// wp3Written is what the duplicate, server create and server import of one
// fake wrote; the reads of the copy and of the recorded server show it.
type wp3Written struct {
	mu                 sync.Mutex
	copyPath           string
	serverName, source string
	added              map[string][2]string // child kind -> name, uri
}

func (w *wp3Written) duplicate(r *http.Request) Response {
	var b struct {
		ContextPath string `json:"contextPath"`
	}

	_ = json.NewDecoder(r.Body).Decode(&b)

	w.mu.Lock()
	w.copyPath = b.ContextPath
	w.mu.Unlock()

	return Response{Status: http.StatusCreated, Body: []byte(`{"id":"` + wp3CopyID + `"}`)}
}

func (w *wp3Written) copyOf(*http.Request) Response {
	w.mu.Lock()
	defer w.mu.Unlock()

	return wp3Patched("aim.mcp-proxy.proxy", func(m map[string]any) {
		m["id"] = wp3CopyID
		if w.copyPath != "" {
			m["contextPath"] = w.copyPath
		}
	})
}

func (w *wp3Written) createServer(r *http.Request) Response {
	var b struct {
		SourceID   string `json:"sourceId"`
		Definition struct {
			ServerInfo struct {
				Name string `json:"name"`
			} `json:"serverInfo"`
		} `json:"definition"`
	}

	_ = json.NewDecoder(r.Body).Decode(&b)

	w.mu.Lock()
	w.serverName, w.source = b.Definition.ServerInfo.Name, b.SourceID
	w.mu.Unlock()

	return Response{Status: http.StatusCreated, Body: []byte(`{"id":"` + wp3ServerID + `"}`)}
}

func (w *wp3Written) importServer(r *http.Request) Response {
	segs := split(r.URL.Path)

	w.mu.Lock()
	w.source = segs[len(segs)-3]
	w.mu.Unlock()

	return Response{Status: http.StatusOK,
		Body: []byte(`{"server":{"id":"` + wp3ServerID + `"},"toolCount":1,"promptCount":0,"resourceCount":0}`)}
}

func (w *wp3Written) server(*http.Request) Response {
	w.mu.Lock()
	defer w.mu.Unlock()

	return wp3Patched("aim.catalog.mcp-server", func(m map[string]any) {
		if w.source != "" {
			m["sourceId"] = w.source
		}

		if w.serverName != "" {
			def, _ := m["definition"].(map[string]any)
			if def == nil {
				def = map[string]any{}
				m["definition"] = def
			}

			def["serverInfo"] = map[string]any{"name": w.serverName, "version": "1.0.0"}
		}
	})
}

// wp3Patched serves a recorded fixture with some keys changed.
func wp3Patched(name string, patch func(map[string]any)) Response {
	resp, err := LoadFixture(name)
	if err != nil {
		return Response{Status: http.StatusInternalServerError, Body: []byte(`{"message":"missing fixture"}`)}
	}

	var m map[string]any
	if err := json.Unmarshal(resp.Body, &m); err != nil {
		return Response{Status: http.StatusInternalServerError, Body: []byte(`{"message":"bad fixture"}`)}
	}

	patch(m)

	resp.Body, _ = json.Marshal(m)

	return resp
}

func wp3Status(code int, body string) Handler {
	return func(*http.Request) Response {
		return Response{Status: code, Body: []byte(body)}
	}
}
