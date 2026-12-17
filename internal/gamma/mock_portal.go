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

import "encoding/json"

// MockPortal implements PortalService with optional funcs (owner:
// declarative).
type MockPortal struct {
	ListPortalsFunc                func(ListOpts) (Page, error)
	GetPortalFunc                  func(string) ([]byte, error)
	ListPortalNavFunc              func(string, string) ([]json.RawMessage, error)
	AddPortalNavItemFunc           func(string, map[string]any) ([]byte, error)
	RemovePortalNavItemFunc        func(string, string) error
	ListPortalCategoriesFunc       func() ([]json.RawMessage, error)
	ListSubscriptionFormsFunc      func() ([]json.RawMessage, error)
	GetSubscriptionFormFunc        func(string) ([]byte, error)
	SubscriptionFormTemplateFunc   func() ([]byte, error)
	CreateSubscriptionFormFunc     func(map[string]any) ([]byte, error)
	UpdateSubscriptionFormFunc     func(string, map[string]any) ([]byte, error)
	SetSubscriptionFormEnabledFunc func(string, bool) ([]byte, error)
	DeleteSubscriptionFormFunc     func(string) error
}

func (m *MockPortal) ListPortals(o ListOpts) (Page, error) {
	if m.ListPortalsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.ListPortalsFunc(o)
}

func (m *MockPortal) GetPortal(id string) ([]byte, error) {
	if m.GetPortalFunc == nil {
		return nil, errNotMocked
	}

	return m.GetPortalFunc(id)
}

func (m *MockPortal) ListPortalNav(id, area string) ([]json.RawMessage, error) {
	if m.ListPortalNavFunc == nil {
		return nil, errNotMocked
	}

	return m.ListPortalNavFunc(id, area)
}

func (m *MockPortal) AddPortalNavItem(id string, body map[string]any) ([]byte, error) {
	if m.AddPortalNavItemFunc == nil {
		return nil, errNotMocked
	}

	return m.AddPortalNavItemFunc(id, body)
}

func (m *MockPortal) RemovePortalNavItem(id, nav string) error {
	if m.RemovePortalNavItemFunc == nil {
		return errNotMocked
	}

	return m.RemovePortalNavItemFunc(id, nav)
}

func (m *MockPortal) ListPortalCategories() ([]json.RawMessage, error) {
	if m.ListPortalCategoriesFunc == nil {
		return nil, errNotMocked
	}

	return m.ListPortalCategoriesFunc()
}

func (m *MockPortal) ListSubscriptionForms() ([]json.RawMessage, error) {
	if m.ListSubscriptionFormsFunc == nil {
		return nil, errNotMocked
	}

	return m.ListSubscriptionFormsFunc()
}

func (m *MockPortal) GetSubscriptionForm(id string) ([]byte, error) {
	if m.GetSubscriptionFormFunc == nil {
		return nil, errNotMocked
	}

	return m.GetSubscriptionFormFunc(id)
}

func (m *MockPortal) SubscriptionFormTemplate() ([]byte, error) {
	if m.SubscriptionFormTemplateFunc == nil {
		return nil, errNotMocked
	}

	return m.SubscriptionFormTemplateFunc()
}

func (m *MockPortal) CreateSubscriptionForm(body map[string]any) ([]byte, error) {
	if m.CreateSubscriptionFormFunc == nil {
		return nil, errNotMocked
	}

	return m.CreateSubscriptionFormFunc(body)
}

func (m *MockPortal) UpdateSubscriptionForm(id string, body map[string]any) ([]byte, error) {
	if m.UpdateSubscriptionFormFunc == nil {
		return nil, errNotMocked
	}

	return m.UpdateSubscriptionFormFunc(id, body)
}

func (m *MockPortal) SetSubscriptionFormEnabled(id string, enabled bool) ([]byte, error) {
	if m.SetSubscriptionFormEnabledFunc == nil {
		return nil, errNotMocked
	}

	return m.SetSubscriptionFormEnabledFunc(id, enabled)
}

func (m *MockPortal) DeleteSubscriptionForm(id string) error {
	if m.DeleteSubscriptionFormFunc == nil {
		return errNotMocked
	}

	return m.DeleteSubscriptionFormFunc(id)
}
