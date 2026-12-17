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

// Package gamma is the service layer for the Gamma module REST APIs (aim,
// authz, edge, esm, platform) and the env-scoped Gamma core routes, plus the management v2 routes the ai subtree needs (deploy,
// analytics, the full API list). It is hand-written and raw-JSON in house
// style (01 D3) and must not import factory.
//
// Every method returns JSON that has already been through internal/redact
// (SEC-01). Raw bodies are reachable only through methods whose name contains
// "Unredacted"; a grep test allows those only in internal/doctor and
// internal/apply.
//
// Service is composed of one sub-interface per area. Each area file
// (authz.go, mcp.go, …) and its mock_<area>.go are owned by that area's work
// package, so packages never edit each other's files.
package gamma

import (
	"encoding/json"
	"fmt"
	"sync"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/redact"
)

// Service is the whole Gamma surface used by gctl ai.
type Service interface {
	DiscoveryService
	DeployableService
	AnalyticsService
	AuthzService
	MCPService
	LLMService
	A2AService
	ProviderService
	AgentService
	CatalogService
	EdgeService
	// Phase-1b areas (07 §3.2); each file is owned by the area's work package.
	PlatformService
	PluginService
	CredentialService
	IdentityService
	StudioService
	WorkflowService
	AuthProfileService
	PortalService
	ProxyPlanService
	SubscriptionService
	ApplicationService
	DeployableAdminService
	GuardrailService
	ObserveService
	ApprovalService
	ESMService
}

type service struct {
	client   client.GraviteeClient
	resolved *config.ResolvedContext
	caps     *Capabilities
	capsErr  error
	capsOnce sync.Once
}

// NewService builds the Gamma service on top of a client and a context.
func NewService(c client.GraviteeClient, r *config.ResolvedContext) Service {
	return &service{client: c, resolved: r}
}

// get performs a GET and redacts the response (the default path).
func (s *service) get(path string, err error) ([]byte, error) {
	if err != nil {
		return nil, err
	}

	body, err := s.client.Get(path)
	if err != nil {
		return nil, err
	}

	return redact.JSON(body)
}

// getUnredacted performs a GET and returns the raw body. Only methods named
// …Unredacted… may call it.
func (s *service) getUnredacted(path string, err error) ([]byte, error) {
	if err != nil {
		return nil, err
	}

	return s.client.Get(path)
}

// post performs a POST and redacts the response.
func (s *service) post(path string, err error, body any) ([]byte, error) {
	if err != nil {
		return nil, err
	}

	resp, err := s.client.Post(path, body)
	if err != nil {
		return nil, err
	}

	return redact.JSON(resp)
}

// decode unmarshals redacted JSON into v.
func decode(data []byte, v any) error {
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("failed to parse the server response: %w", err)
	}

	return nil
}
