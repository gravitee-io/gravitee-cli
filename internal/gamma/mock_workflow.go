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

// MockWorkflow is the test double for WorkflowService. An unset func field makes the
// method fail with errNotMocked.
type MockWorkflow struct {
	ListWorkflowToolsFunc           func(opts ListOpts) (Page, error)
	GetWorkflowToolFunc             func(id string) ([]byte, error)
	CreateWorkflowToolFunc          func(body any) ([]byte, error)
	UpdateWorkflowToolFunc          func(id string, body any) ([]byte, error)
	DeleteWorkflowToolFunc          func(id string) error
	ValidateWorkflowToolFunc        func(draftArazzo string) ([]byte, error)
	PublishWorkflowToolFunc         func(id string) ([]byte, error)
	ListAPIToolSourcesFunc          func(opts ListOpts) (Page, error)
	GenerateAPIToolCapabilitiesFunc func(apiIDs []string) ([]byte, error)
}

// ListWorkflowTools implements WorkflowService.
func (m *MockWorkflow) ListWorkflowTools(opts ListOpts) (Page, error) {
	if m.ListWorkflowToolsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListWorkflowToolsFunc(opts)
}

// GetWorkflowTool implements WorkflowService.
func (m *MockWorkflow) GetWorkflowTool(id string) ([]byte, error) {
	if m.GetWorkflowToolFunc == nil {
		return nil, errNotMocked
	}

	return m.GetWorkflowToolFunc(id)
}

// CreateWorkflowTool implements WorkflowService.
func (m *MockWorkflow) CreateWorkflowTool(body any) ([]byte, error) {
	if m.CreateWorkflowToolFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateWorkflowToolFunc(body)
}

// UpdateWorkflowTool implements WorkflowService.
func (m *MockWorkflow) UpdateWorkflowTool(id string, body any) ([]byte, error) {
	if m.UpdateWorkflowToolFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateWorkflowToolFunc(id, body)
}

// DeleteWorkflowTool implements WorkflowService.
func (m *MockWorkflow) DeleteWorkflowTool(id string) error {
	if m.DeleteWorkflowToolFunc == nil {
		return errNotMocked
	}

	return m.DeleteWorkflowToolFunc(id)
}

// ValidateWorkflowTool implements WorkflowService.
func (m *MockWorkflow) ValidateWorkflowTool(draftArazzo string) ([]byte, error) {
	if m.ValidateWorkflowToolFunc == nil {
		return nil, errNotMocked
	}

	return m.ValidateWorkflowToolFunc(draftArazzo)
}

// PublishWorkflowTool implements WorkflowService.
func (m *MockWorkflow) PublishWorkflowTool(id string) ([]byte, error) {
	if m.PublishWorkflowToolFunc == nil {
		return nil, errNotMocked
	}

	return m.PublishWorkflowToolFunc(id)
}

// ListAPIToolSources implements WorkflowService.
func (m *MockWorkflow) ListAPIToolSources(opts ListOpts) (Page, error) {
	if m.ListAPIToolSourcesFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListAPIToolSourcesFunc(opts)
}

// GenerateAPIToolCapabilities implements WorkflowService.
func (m *MockWorkflow) GenerateAPIToolCapabilities(apiIDs []string) ([]byte, error) {
	if m.GenerateAPIToolCapabilitiesFunc == nil {
		return nil, errNotMocked
	}

	return m.GenerateAPIToolCapabilitiesFunc(apiIDs)
}
