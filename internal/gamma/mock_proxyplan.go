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

// MockProxyPlan is the test double for ProxyPlanService (wp11-platform). An unset func field
// makes the method fail with errNotMocked.
type MockProxyPlan struct {
	ResolveProxyTypeFunc func(apiID string) (ProxyType, error)
	ListProxyPlansFunc   func(t ProxyType, apiID string) ([]byte, error)
	CreateProxyPlanFunc  func(t ProxyType, apiID string, body any) ([]byte, error)
	UpdateProxyPlanFunc  func(t ProxyType, apiID, planID string, body any) ([]byte, error)
	ProxyPlanActionFunc  func(t ProxyType, apiID, planID, action string, body any) ([]byte, error)
}

// ResolveProxyType implements ProxyPlanService.
func (m *MockProxyPlan) ResolveProxyType(apiID string) (ProxyType, error) {
	if m.ResolveProxyTypeFunc == nil {
		return ProxyType{}, errNotMocked
	}

	return m.ResolveProxyTypeFunc(apiID)
}

// ListProxyPlans implements ProxyPlanService.
func (m *MockProxyPlan) ListProxyPlans(t ProxyType, apiID string) ([]byte, error) {
	if m.ListProxyPlansFunc == nil {
		return nil, errNotMocked
	}

	return m.ListProxyPlansFunc(t, apiID)
}

// CreateProxyPlan implements ProxyPlanService.
func (m *MockProxyPlan) CreateProxyPlan(t ProxyType, apiID string, body any) ([]byte, error) {
	if m.CreateProxyPlanFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateProxyPlanFunc(t, apiID, body)
}

// UpdateProxyPlan implements ProxyPlanService.
func (m *MockProxyPlan) UpdateProxyPlan(t ProxyType, apiID, planID string, body any) ([]byte, error) {
	if m.UpdateProxyPlanFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateProxyPlanFunc(t, apiID, planID, body)
}

// ProxyPlanAction implements ProxyPlanService.
func (m *MockProxyPlan) ProxyPlanAction(t ProxyType, apiID, planID, action string, body any) ([]byte, error) {
	if m.ProxyPlanActionFunc == nil {
		return nil, errNotMocked
	}

	return m.ProxyPlanActionFunc(t, apiID, planID, action, body)
}
