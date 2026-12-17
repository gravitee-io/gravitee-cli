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

import "net/http"

// studio routes (owner: wp3-mcp).
func init() {
	register("studio", func(s *Server) {
		const aim = "/gamma/organizations/{org}/environments/{env}/modules/aim"

		s.Handle(http.MethodGet, aim+"/mcp-studios/{id}/unavailable-items", Fixture("aim.mcp-studio.unavailable-items"))
		// Completion r2s1 (spike WP3-R2-1): the FGA / tools-list filter PUT
		// answers 200; the stateless fake keeps the recorded studio.
		s.Handle(http.MethodPut, aim+"/mcp-studios/{id}/fga", JSON(`{}`))
		// The tool of the 'mcp-studio create --gateway-url' example is made
		// from an API.
		s.Handle(http.MethodGet, aim+"/catalog/items/"+wp3APIToolExample,
			JSON(`{"id":"`+wp3APIToolExample+`","kind":"mcp-tool","sourceKind":"apim.api","entityId":"mcp-tool.orders-getorder","definition":{"name":"getOrder"}}`))
	})
}

// wp3APIToolExample is the API tool id of the mcp-studio create example.
const wp3APIToolExample = "5d2e6f7a-0000-4000-8000-000000000014"
