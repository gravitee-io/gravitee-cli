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

import (
	"encoding/json"

	"gravitee.io/gctl/internal/redact"
)

// PortalService is the developer-portal backend (07 §4: the Gamma portals
// module serves no REST route; its backend is management v2 portals,
// portal-categories and subscription-forms). Owner: wp6-declarative.
// Every read is redacted at ingress (SEC-01).
type PortalService interface {
	// ListPortals: GET {V2}/portals ({data,pagination}).
	ListPortals(opts ListOpts) (Page, error)
	// GetPortal: GET {V2}/portals/{portalId}.
	GetPortal(portalID string) ([]byte, error)
	// ListPortalNav: GET {V2}/portals/{portalId}/navigation-items[?area=]
	// ({items}, unpaged).
	ListPortalNav(portalID, area string) ([]json.RawMessage, error)
	// AddPortalNavItem: POST {V2}/portals/{portalId}/navigation-items.
	AddPortalNavItem(portalID string, body map[string]any) ([]byte, error)
	// RemovePortalNavItem: DELETE {V2}/portals/{portalId}/navigation-items/{navId}.
	RemovePortalNavItem(portalID, navID string) error
	// ListPortalCategories: GET {V2}/portal-categories (bare array).
	ListPortalCategories() ([]json.RawMessage, error)
	// ListSubscriptionForms: GET {V2}/subscription-forms (bare array).
	ListSubscriptionForms() ([]json.RawMessage, error)
	// GetSubscriptionForm: GET {V2}/subscription-forms/{id}.
	GetSubscriptionForm(id string) ([]byte, error)
	// SubscriptionFormTemplate: GET {V2}/subscription-forms/_template.
	SubscriptionFormTemplate() ([]byte, error)
	// CreateSubscriptionForm: POST {V2}/subscription-forms (created disabled).
	CreateSubscriptionForm(body map[string]any) ([]byte, error)
	// UpdateSubscriptionForm: PUT {V2}/subscription-forms/{id}.
	UpdateSubscriptionForm(id string, body map[string]any) ([]byte, error)
	// SetSubscriptionFormEnabled: POST {V2}/subscription-forms/{id}/_enable|_disable.
	SetSubscriptionFormEnabled(id string, enabled bool) ([]byte, error)
	// DeleteSubscriptionForm: DELETE {V2}/subscription-forms/{id}.
	DeleteSubscriptionForm(id string) error
}

func (s *service) ListPortals(opts ListOpts) (Page, error) {
	return s.list(s.v2().Lit("portals"), V2Page{}, opts, nil)
}

func (s *service) GetPortal(portalID string) ([]byte, error) {
	return s.get(s.v2().Lit("portals").ID(portalID).Build())
}

func (s *service) ListPortalNav(portalID, area string) ([]json.RawMessage, error) {
	body, err := s.get(s.v2().Lit("portals").ID(portalID).Lit("navigation-items").Query("area", area).Build())
	if err != nil {
		return nil, err
	}

	var env struct {
		Items []json.RawMessage `json:"items"`
	}

	if err := decode(body, &env); err != nil {
		return nil, err
	}

	return nonNil(env.Items), nil
}

func (s *service) AddPortalNavItem(portalID string, body map[string]any) ([]byte, error) {
	return s.postBody(body)(s.v2().Lit("portals").ID(portalID).Lit("navigation-items").Build())
}

func (s *service) RemovePortalNavItem(portalID, navID string) error {
	path, err := s.v2().Lit("portals").ID(portalID).Lit("navigation-items").ID(navID).Build()
	if err != nil {
		return err
	}

	return s.client.Delete(path)
}

func (s *service) bareList(path string, err error) ([]json.RawMessage, error) {
	body, err := s.get(path, err)
	if err != nil {
		return nil, err
	}

	var items []json.RawMessage
	if err := decode(body, &items); err != nil {
		return nil, err
	}

	return nonNil(items), nil
}

func (s *service) ListPortalCategories() ([]json.RawMessage, error) {
	return s.bareList(s.v2().Lit("portal-categories").Build())
}

func (s *service) ListSubscriptionForms() ([]json.RawMessage, error) {
	return s.bareList(s.v2().Lit("subscription-forms").Build())
}

func (s *service) GetSubscriptionForm(id string) ([]byte, error) {
	return s.get(s.v2().Lit("subscription-forms").ID(id).Build())
}

func (s *service) SubscriptionFormTemplate() ([]byte, error) {
	return s.get(s.v2().Lit("subscription-forms", "_template").Build())
}

func (s *service) CreateSubscriptionForm(body map[string]any) ([]byte, error) {
	return s.postBody(body)(s.v2().Lit("subscription-forms").Build())
}

func (s *service) UpdateSubscriptionForm(id string, body map[string]any) ([]byte, error) {
	path, err := s.v2().Lit("subscription-forms").ID(id).Build()
	if err != nil {
		return nil, err
	}

	resp, err := s.client.Put(path, body)
	if err != nil {
		return nil, err
	}

	return redact.JSON(resp)
}

func (s *service) SetSubscriptionFormEnabled(id string, enabled bool) ([]byte, error) {
	action := "_disable"
	if enabled {
		action = "_enable"
	}

	return s.postBody(nil)(s.v2().Lit("subscription-forms").ID(id).Lit(action).Build())
}

func (s *service) DeleteSubscriptionForm(id string) error {
	path, err := s.v2().Lit("subscription-forms").ID(id).Build()
	if err != nil {
		return err
	}

	return s.client.Delete(path)
}

// postBody adapts post to a PathBuilder's (path, err) result.
func (s *service) postBody(body any) func(string, error) ([]byte, error) {
	return func(path string, err error) ([]byte, error) {
		return s.post(path, err, body)
	}
}
