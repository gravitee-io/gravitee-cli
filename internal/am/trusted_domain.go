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

package am

import (
	"encoding/json"
	"fmt"
)

type TrustedDomainService interface {
	ListTrustedDomains(domainID string) ([]json.RawMessage, error)
	GetTrustedDomain(domainID, trustedDomainID string) (json.RawMessage, error)
	CreateTrustedDomain(domainID string, body json.RawMessage) (json.RawMessage, error)
	UpdateTrustedDomain(domainID, trustedDomainID string, body json.RawMessage) (json.RawMessage, error)
	DeleteTrustedDomain(domainID, trustedDomainID string) error
}

func (s *service) ListTrustedDomains(domainID string) ([]json.RawMessage, error) {
	data, err := s.client.Get(s.domainPath(domainID, "trusted-domains"))
	if err != nil {
		return nil, fmt.Errorf("trusted domain list failed: %w", err)
	}

	page, err := parsePaginatedResponse(data)
	if err != nil {
		return nil, err
	}

	return page.Data, nil
}

func (s *service) GetTrustedDomain(domainID, trustedDomainID string) (json.RawMessage, error) {
	data, err := s.client.Get(s.domainPath(domainID, "trusted-domains/"+trustedDomainID))
	if err != nil {
		return nil, fmt.Errorf("trusted domain get failed: %w", err)
	}

	return json.RawMessage(data), nil
}

func (s *service) CreateTrustedDomain(domainID string, body json.RawMessage) (json.RawMessage, error) {
	data, err := s.client.Post(s.domainPath(domainID, "trusted-domains"), body)
	if err != nil {
		return nil, fmt.Errorf("trusted domain create failed: %w", err)
	}

	return json.RawMessage(data), nil
}

func (s *service) UpdateTrustedDomain(domainID, trustedDomainID string, body json.RawMessage) (json.RawMessage, error) {
	data, err := s.client.Put(s.domainPath(domainID, "trusted-domains/"+trustedDomainID), body)
	if err != nil {
		return nil, fmt.Errorf("trusted domain update failed: %w", err)
	}

	return json.RawMessage(data), nil
}

func (s *service) DeleteTrustedDomain(domainID, trustedDomainID string) error {
	if err := s.client.Delete(s.domainPath(domainID, "trusted-domains/"+trustedDomainID)); err != nil {
		return fmt.Errorf("trusted domain delete failed: %w", err)
	}

	return nil
}
