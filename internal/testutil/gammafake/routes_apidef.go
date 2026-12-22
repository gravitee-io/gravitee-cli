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
	"io"
	"net/http"
	"strings"
	"sync"
)

// v2Orgless is the management v2 base the APIM service uses (no org).
const v2Orgless = "/management/v2/environments/{env}"

// apiDefs is the stateful management v2 API definition (the flows and
// analytics sections of MCP and A2A proxies): a PUT stores the body, a GET
// answers the stored body or the recorded MCP proxy definition.
type apiDefs struct {
	byID map[string][]byte
	mu   sync.Mutex
}

func (d *apiDefs) get(r *http.Request) Response {
	d.mu.Lock()
	body, ok := d.byID[lastSegment(r.URL.Path)]
	d.mu.Unlock()

	if ok {
		return Response{Status: http.StatusOK, Body: body}
	}

	return Fixture("v2.api.mcp-proxy")(r)
}

func (d *apiDefs) put(r *http.Request) Response {
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		return Response{Status: http.StatusBadRequest, Body: []byte(`{"message":"unreadable body"}`)}
	}

	d.mu.Lock()
	d.byID[lastSegment(r.URL.Path)] = body
	d.mu.Unlock()

	return Response{Status: http.StatusOK, Body: body}
}

func lastSegment(p string) string {
	return p[strings.LastIndex(p, "/")+1:]
}

func init() {
	register("apidef", func(s *Server) {
		d := &apiDefs{byID: map[string][]byte{}}
		s.Handle(http.MethodGet, v2Orgless+"/apis/{id}", d.get)
		s.Handle(http.MethodPut, v2Orgless+"/apis/{id}", d.put)
	})
}
