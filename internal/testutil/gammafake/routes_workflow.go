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

// workflow routes (owner: wp3-mcp): workflow tools and API tools. The list
// and item shapes are the ones recorded by spikes SB-WF-1..3 and
// WP3-COMPL-17/18. The fake is stateless: the stored tool is a published
// one, so a publish reads back, and a write's read-back shows it.
func init() {
	register("workflow", func(s *Server) {
		const aim = "/gamma/organizations/{org}/environments/{env}/modules/aim"

		const tool = `{"id":"` + wp3WorkflowToolID + `","name":"onboard","entityId":"workflow-tool.onboard","status":"ACTIVE",` +
			`"publishedMcpToolId":"` + wp3WorkflowItemID + `","description":"Onboard an engineer",` +
			`"draftArazzo":"arazzo: 1.1.0","sourceAuth":[],"createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z"}`

		s.Handle(http.MethodGet, aim+"/workflow-tools", JSON(`{"data":[`+tool+`],"pagination":{"page":1,"perPage":10,"totalCount":1}}`))
		s.Handle(http.MethodGet, aim+"/workflow-tools/{id}", JSON(tool))
		s.Handle(http.MethodPost, aim+"/workflow-tools/validate", JSON(`{"valid":true,"issues":[]}`))
		s.Handle(http.MethodPost, aim+"/workflow-tools", wp3Status(http.StatusCreated, tool))
		s.Handle(http.MethodPut, aim+"/workflow-tools/{id}", JSON(tool))
		s.Handle(http.MethodDelete, aim+"/workflow-tools/{id}", wp3Status(http.StatusNoContent, ``))
		s.Handle(http.MethodPost, aim+"/workflow-tools/{id}/publish",
			JSON(`{"deployedToGateway":false,"mustBeResavedIn":[],"tool":`+tool+`}`))
		s.Handle(http.MethodGet, aim+"/catalog/items/"+wp3WorkflowItemID,
			JSON(`{"id":"`+wp3WorkflowItemID+`","kind":"mcp-tool","entityId":"mcp-tool.onboard","definition":{"name":"onboard"}}`))
		s.Handle(http.MethodGet, aim+"/catalog/api-tools/sources", JSON(`{"data":[],"pagination":{"page":1,"perPage":10,"totalCount":0}}`))
		// Stores nothing: one generated tool per requested API (an API
		// without an OpenAPI page would answer errors[].key missingOas).
		s.Handle(http.MethodPost, aim+"/catalog/api-tools/_generateCapabilities",
			JSON(`{"data":[{"apiId":"a1","tools":[{"toolDefinition":{"name":"getThing"}}],"errors":[]}]}`))
	})
}

// Ids of the fake workflow tool and of its published catalog tool.
const (
	wp3WorkflowToolID = "3c9e0d1a-0000-4000-8000-000000000001"
	wp3WorkflowItemID = "5d0e1f2a-0000-4000-8000-0000000000c3"
)
