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
	"net/url"

	"gravitee.io/gctl/internal/client"
)

// ProviderService covers LLM providers and their models (wp4-llm). The
// bodies follow the bundled aim 6.0.0 provider spec; the merge rules
// (headers omitted keep the stored values, a price override survives a
// provider PUT) were checked by spike SB-LLM-3.
type ProviderService interface {
	// ListProviders is GET {AIM}/providers ({data,pagination}).
	ListProviders(opts ListOpts) (Page, error)
	// GetProvider is GET {AIM}/providers/{id}.
	GetProvider(id string) ([]byte, error)
	// ProviderServices is GET {AIM}/providers/_services.
	ProviderServices() ([]byte, error)
	// VerifyProviderSlug is POST {AIM}/providers/_verify/slug (no persistence).
	VerifyProviderSlug(body any) ([]byte, error)
	// CreateProvider is POST {AIM}/providers.
	CreateProvider(body any) ([]byte, error)
	// UpdateProvider is PUT {AIM}/providers/{id} (full body).
	UpdateProvider(id string, body any) ([]byte, error)
	// DeleteProvider is DELETE {AIM}/providers/{id}.
	DeleteProvider(id string) error
	// TestProvider is POST {AIM}/providers/_test: an outbound connection
	// test that stores nothing.
	TestProvider(body any) ([]byte, error)
	// ListModels is GET {AIM}/providers/models ({data,pagination}).
	ListModels(opts ListOpts) (Page, error)
	// GetModel is GET {AIM}/providers/{providerId}/models/{modelId}.
	GetModel(providerID, modelID string) ([]byte, error)
	// UpdateModel is PUT {AIM}/providers/{providerId}/models/{modelId}.
	UpdateModel(providerID, modelID string, body any) ([]byte, error)
}

func (s *service) providers() *client.PathBuilder {
	return s.aim().Lit("providers")
}

// ListProviders implements ProviderService.
func (s *service) ListProviders(opts ListOpts) (Page, error) {
	return s.list(s.providers(), AIMPage{}, opts, url.Values{})
}

// GetProvider implements ProviderService.
func (s *service) GetProvider(id string) ([]byte, error) {
	return s.get(s.providers().ID(id).Build())
}

// ProviderServices implements ProviderService.
func (s *service) ProviderServices() ([]byte, error) {
	return s.get(s.providers().Lit("_services").Build())
}

// VerifyProviderSlug implements ProviderService.
func (s *service) VerifyProviderSlug(body any) ([]byte, error) {
	return s.postTo(s.providers().Lit("_verify", "slug").Build())(body)
}

// CreateProvider implements ProviderService.
func (s *service) CreateProvider(body any) ([]byte, error) {
	return s.postTo(s.providers().Build())(body)
}

// UpdateProvider implements ProviderService.
func (s *service) UpdateProvider(id string, body any) ([]byte, error) {
	return s.wp4Put(s.providers().ID(id).Build())(body)
}

// DeleteProvider implements ProviderService.
func (s *service) DeleteProvider(id string) error {
	return s.wp4Delete(s.providers().ID(id).Build())
}

// TestProvider implements ProviderService.
func (s *service) TestProvider(body any) ([]byte, error) {
	return s.postTo(s.providers().Lit("_test").Build())(body)
}

// ListModels implements ProviderService.
func (s *service) ListModels(opts ListOpts) (Page, error) {
	return s.list(s.providers().Lit("models"), AIMPage{}, opts, url.Values{})
}

// GetModel implements ProviderService.
func (s *service) GetModel(providerID, modelID string) ([]byte, error) {
	return s.get(s.providers().ID(providerID).Lit("models").ID(modelID).Build())
}

// UpdateModel implements ProviderService.
func (s *service) UpdateModel(providerID, modelID string, body any) ([]byte, error) {
	return s.wp4Put(s.providers().ID(providerID).Lit("models").ID(modelID).Build())(body)
}
