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

// MockDeployable is the test double for DeployableService.
type MockDeployable struct {
	ListAIAPIsFunc              func() (Page, error)
	DeployableGeneralFunc       func(id string) ([]byte, error)
	DeploymentStateFunc         func(id string) (string, error)
	DeployAPIFunc               func(id, label string) ([]byte, error)
	APIDefinitionFunc           func(id string) ([]byte, error)
	APIDefinitionUnredactedFunc func(id string) ([]byte, error)
	APIPlansFunc                func(id string) ([]byte, error)
}

// ListAIAPIs implements DeployableService.
func (m *MockDeployable) ListAIAPIs() (Page, error) {
	if m.ListAIAPIsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListAIAPIsFunc()
}

// DeployableGeneral implements DeployableService.
func (m *MockDeployable) DeployableGeneral(id string) ([]byte, error) {
	if m.DeployableGeneralFunc == nil {
		return nil, errNotMocked
	}

	return m.DeployableGeneralFunc(id)
}

// DeploymentState implements DeployableService.
func (m *MockDeployable) DeploymentState(id string) (string, error) {
	if m.DeploymentStateFunc == nil {
		return "", errNotMocked
	}

	return m.DeploymentStateFunc(id)
}

// DeployAPI implements DeployableService.
func (m *MockDeployable) DeployAPI(id, label string) ([]byte, error) {
	if m.DeployAPIFunc == nil {
		return nil, errNotMocked
	}

	return m.DeployAPIFunc(id, label)
}

// APIDefinition implements DeployableService.
func (m *MockDeployable) APIDefinition(id string) ([]byte, error) {
	if m.APIDefinitionFunc == nil {
		return nil, errNotMocked
	}

	return m.APIDefinitionFunc(id)
}

// APIDefinitionUnredacted implements DeployableService.
func (m *MockDeployable) APIDefinitionUnredacted(id string) ([]byte, error) {
	if m.APIDefinitionUnredactedFunc == nil {
		return nil, errNotMocked
	}

	return m.APIDefinitionUnredactedFunc(id)
}

// APIPlans implements DeployableService.
func (m *MockDeployable) APIPlans(id string) ([]byte, error) {
	if m.APIPlansFunc == nil {
		return nil, errNotMocked
	}

	return m.APIPlansFunc(id)
}
