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

import "gravitee.io/gctl/internal/secretout"

// MockSubscription is the test double for SubscriptionService (wp11-platform). An unset func field
// makes the method fail with errNotMocked.
type MockSubscription struct {
	ListProxySubscriptionsFunc     func(t ProxyType, apiID string, opts ListOpts, status string) (Page, error)
	GetProxySubscriptionFunc       func(t ProxyType, apiID, subID string) ([]byte, error)
	CreateProxySubscriptionFunc    func(t ProxyType, apiID, applicationID, planID string) ([]byte, error)
	ProxySubscriptionActionFunc    func(t ProxyType, apiID, subID, action string, body any) ([]byte, error)
	ExportProxySubscriptionsFunc   func(t ProxyType, apiID, status string) ([]byte, error)
	RenewProxySubscriptionKeyFunc  func(t ProxyType, apiID, subID string) ([]byte, error)
	ProxySubscriptionKeyActionFunc func(t ProxyType, apiID, subID, keyID, action string, body any) ([]byte, error)
	SubscriptionAPIKeysFunc        func(apiID, subID string) ([]byte, error)
	RevealSubscriptionAPIKeyFunc   func(apiID, subID, keyID string) (secretout.Secret, string, error)
}

// ListProxySubscriptions implements SubscriptionService.
func (m *MockSubscription) ListProxySubscriptions(t ProxyType, apiID string, opts ListOpts, status string) (Page, error) {
	if m.ListProxySubscriptionsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListProxySubscriptionsFunc(t, apiID, opts, status)
}

// GetProxySubscription implements SubscriptionService.
func (m *MockSubscription) GetProxySubscription(t ProxyType, apiID, subID string) ([]byte, error) {
	if m.GetProxySubscriptionFunc == nil {
		return nil, errNotMocked
	}

	return m.GetProxySubscriptionFunc(t, apiID, subID)
}

// CreateProxySubscription implements SubscriptionService.
func (m *MockSubscription) CreateProxySubscription(t ProxyType, apiID, applicationID, planID string) ([]byte, error) {
	if m.CreateProxySubscriptionFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateProxySubscriptionFunc(t, apiID, applicationID, planID)
}

// ProxySubscriptionAction implements SubscriptionService.
func (m *MockSubscription) ProxySubscriptionAction(t ProxyType, apiID, subID, action string, body any) ([]byte, error) {
	if m.ProxySubscriptionActionFunc == nil {
		return nil, errNotMocked
	}

	return m.ProxySubscriptionActionFunc(t, apiID, subID, action, body)
}

// ExportProxySubscriptions implements SubscriptionService.
func (m *MockSubscription) ExportProxySubscriptions(t ProxyType, apiID, status string) ([]byte, error) {
	if m.ExportProxySubscriptionsFunc == nil {
		return nil, errNotMocked
	}

	return m.ExportProxySubscriptionsFunc(t, apiID, status)
}

// RenewProxySubscriptionKey implements SubscriptionService.
func (m *MockSubscription) RenewProxySubscriptionKey(t ProxyType, apiID, subID string) ([]byte, error) {
	if m.RenewProxySubscriptionKeyFunc == nil {
		return nil, errNotMocked
	}

	return m.RenewProxySubscriptionKeyFunc(t, apiID, subID)
}

// ProxySubscriptionKeyAction implements SubscriptionService.
func (m *MockSubscription) ProxySubscriptionKeyAction(t ProxyType, apiID, subID, keyID, action string, body any) ([]byte, error) {
	if m.ProxySubscriptionKeyActionFunc == nil {
		return nil, errNotMocked
	}

	return m.ProxySubscriptionKeyActionFunc(t, apiID, subID, keyID, action, body)
}

// SubscriptionAPIKeys implements SubscriptionService.
func (m *MockSubscription) SubscriptionAPIKeys(apiID, subID string) ([]byte, error) {
	if m.SubscriptionAPIKeysFunc == nil {
		return nil, errNotMocked
	}

	return m.SubscriptionAPIKeysFunc(apiID, subID)
}

// RevealSubscriptionAPIKey implements SubscriptionService.
func (m *MockSubscription) RevealSubscriptionAPIKey(apiID, subID, keyID string) (secretout.Secret, string, error) {
	if m.RevealSubscriptionAPIKeyFunc == nil {
		return secretout.Secret{}, "", errNotMocked
	}

	return m.RevealSubscriptionAPIKeyFunc(apiID, subID, keyID)
}
