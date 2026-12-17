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

// MockGuardrail is the test double for GuardrailService (wp11-platform). An unset func field
// makes the method fail with errNotMocked.
type MockGuardrail struct {
	ListGuardrailsFunc       func(opts ListOpts) (Page, error)
	GetGuardrailFunc         func(id string) ([]byte, error)
	GuardrailAPIsFunc        func(id string) (Page, error)
	GuardrailDeploymentsFunc func(id string, opts ListOpts) (Page, error)
	GuardrailDeploymentFunc  func(id, deploymentID string) ([]byte, error)
	CreateGuardrailFunc      func(body any) ([]byte, error)
	UpdateGuardrailFunc      func(id string, body any, version int) ([]byte, error)
	DeployGuardrailFunc      func(id, label string) ([]byte, error)
	UndeployGuardrailFunc    func(id string) ([]byte, error)
	RollbackGuardrailFunc    func(id, deploymentID string) ([]byte, error)
	DeleteGuardrailFunc      func(id string) error
}

// ListGuardrails implements GuardrailService.
func (m *MockGuardrail) ListGuardrails(opts ListOpts) (Page, error) {
	if m.ListGuardrailsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListGuardrailsFunc(opts)
}

// GetGuardrail implements GuardrailService.
func (m *MockGuardrail) GetGuardrail(id string) ([]byte, error) {
	if m.GetGuardrailFunc == nil {
		return nil, errNotMocked
	}

	return m.GetGuardrailFunc(id)
}

// GuardrailAPIs implements GuardrailService.
func (m *MockGuardrail) GuardrailAPIs(id string) (Page, error) {
	if m.GuardrailAPIsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.GuardrailAPIsFunc(id)
}

// GuardrailDeployments implements GuardrailService.
func (m *MockGuardrail) GuardrailDeployments(id string, opts ListOpts) (Page, error) {
	if m.GuardrailDeploymentsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.GuardrailDeploymentsFunc(id, opts)
}

// GuardrailDeployment implements GuardrailService.
func (m *MockGuardrail) GuardrailDeployment(id, deploymentID string) ([]byte, error) {
	if m.GuardrailDeploymentFunc == nil {
		return nil, errNotMocked
	}

	return m.GuardrailDeploymentFunc(id, deploymentID)
}

// CreateGuardrail implements GuardrailService.
func (m *MockGuardrail) CreateGuardrail(body any) ([]byte, error) {
	if m.CreateGuardrailFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateGuardrailFunc(body)
}

// UpdateGuardrail implements GuardrailService.
func (m *MockGuardrail) UpdateGuardrail(id string, body any, version int) ([]byte, error) {
	if m.UpdateGuardrailFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateGuardrailFunc(id, body, version)
}

// DeployGuardrail implements GuardrailService.
func (m *MockGuardrail) DeployGuardrail(id, label string) ([]byte, error) {
	if m.DeployGuardrailFunc == nil {
		return nil, errNotMocked
	}

	return m.DeployGuardrailFunc(id, label)
}

// UndeployGuardrail implements GuardrailService.
func (m *MockGuardrail) UndeployGuardrail(id string) ([]byte, error) {
	if m.UndeployGuardrailFunc == nil {
		return nil, errNotMocked
	}

	return m.UndeployGuardrailFunc(id)
}

// RollbackGuardrail implements GuardrailService.
func (m *MockGuardrail) RollbackGuardrail(id, deploymentID string) ([]byte, error) {
	if m.RollbackGuardrailFunc == nil {
		return nil, errNotMocked
	}

	return m.RollbackGuardrailFunc(id, deploymentID)
}

// DeleteGuardrail implements GuardrailService.
func (m *MockGuardrail) DeleteGuardrail(id string) error {
	if m.DeleteGuardrailFunc == nil {
		return errNotMocked
	}

	return m.DeleteGuardrailFunc(id)
}
