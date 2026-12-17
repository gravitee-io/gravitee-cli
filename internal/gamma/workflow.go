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

package gamma

import "net/url"

// WorkflowService covers workflow tools (Arazzo) and API tools. Owned by
// wp3-mcp. There is no execute route on aim 6.0.0: a published workflow tool
// runs as the catalog tool mcp-tool.<name> through a studio.
type WorkflowService interface {
	// ListWorkflowTools is GET {AIM}/workflow-tools (1-based AIM page).
	ListWorkflowTools(opts ListOpts) (Page, error)
	// GetWorkflowTool is GET {AIM}/workflow-tools/{id}.
	GetWorkflowTool(id string) ([]byte, error)
	// CreateWorkflowTool is POST {AIM}/workflow-tools.
	CreateWorkflowTool(body any) ([]byte, error)
	// UpdateWorkflowTool is PUT {AIM}/workflow-tools/{id}.
	UpdateWorkflowTool(id string, body any) ([]byte, error)
	// DeleteWorkflowTool is DELETE {AIM}/workflow-tools/{id}; it also
	// removes the published catalog tool (spike SB-WF-2).
	DeleteWorkflowTool(id string) error
	// ValidateWorkflowTool is POST {AIM}/workflow-tools/validate {draftArazzo}
	// (stores nothing).
	ValidateWorkflowTool(draftArazzo string) ([]byte, error)
	// PublishWorkflowTool is POST {AIM}/workflow-tools/{id}/publish.
	PublishWorkflowTool(id string) ([]byte, error)

	// ListAPIToolSources is GET {AIM}/catalog/api-tools/sources.
	ListAPIToolSources(opts ListOpts) (Page, error)
	// GenerateAPIToolCapabilities is POST
	// {AIM}/catalog/api-tools/_generateCapabilities {apiIds} (stores
	// nothing, spike SB-WF-3).
	GenerateAPIToolCapabilities(apiIDs []string) ([]byte, error)
}

// ListWorkflowTools implements WorkflowService.
func (s *service) ListWorkflowTools(opts ListOpts) (Page, error) {
	return s.list(s.aim().Lit("workflow-tools"), AIMPage{}, opts, url.Values{})
}

// GetWorkflowTool implements WorkflowService.
func (s *service) GetWorkflowTool(id string) ([]byte, error) {
	return s.get(s.aim().Lit("workflow-tools").ID(id).Build())
}

// CreateWorkflowTool implements WorkflowService.
func (s *service) CreateWorkflowTool(body any) ([]byte, error) {
	p, err := s.aim().Lit("workflow-tools").Build()

	return s.post(p, err, body)
}

// UpdateWorkflowTool implements WorkflowService.
func (s *service) UpdateWorkflowTool(id string, body any) ([]byte, error) {
	p, err := s.aim().Lit("workflow-tools").ID(id).Build()

	return s.mcpPut(p, err, body)
}

// DeleteWorkflowTool implements WorkflowService.
func (s *service) DeleteWorkflowTool(id string) error {
	return s.mcpDelete(s.aim().Lit("workflow-tools").ID(id).Build())
}

// ValidateWorkflowTool implements WorkflowService.
func (s *service) ValidateWorkflowTool(draftArazzo string) ([]byte, error) {
	p, err := s.aim().Lit("workflow-tools", "validate").Build()

	return s.post(p, err, map[string]string{"draftArazzo": draftArazzo})
}

// PublishWorkflowTool implements WorkflowService.
func (s *service) PublishWorkflowTool(id string) ([]byte, error) {
	p, err := s.aim().Lit("workflow-tools").ID(id).Lit("publish").Build()

	return s.mcpPost(p, err, nil)
}

// ListAPIToolSources implements WorkflowService.
func (s *service) ListAPIToolSources(opts ListOpts) (Page, error) {
	return s.list(s.aim().Lit("catalog", "api-tools", "sources"), AIMPage{}, opts, url.Values{})
}

// GenerateAPIToolCapabilities implements WorkflowService.
func (s *service) GenerateAPIToolCapabilities(apiIDs []string) ([]byte, error) {
	p, err := s.aim().Lit("catalog", "api-tools", "_generateCapabilities").Build()

	return s.post(p, err, map[string][]string{"apiIds": apiIDs})
}
