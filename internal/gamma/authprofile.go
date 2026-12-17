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

// AuthProfileService covers the AIM credentials vault (auth profiles,
// wp4-llm). A profile's secret is write-only: no GET returns it (SB-LLM-4),
// and every response is redacted anyway.
type AuthProfileService interface {
	// ListAuthProfiles is GET {AIM}/auth-profiles ({data,pagination}).
	ListAuthProfiles(opts ListOpts) (Page, error)
	// GetAuthProfile is GET {AIM}/auth-profiles/{id}.
	GetAuthProfile(id string) ([]byte, error)
	// AuthProfileUsages is GET {AIM}/auth-profiles/{id}/usages.
	AuthProfileUsages(id string) ([]byte, error)
	// CreateAuthProfile is POST {AIM}/auth-profiles.
	CreateAuthProfile(body any) ([]byte, error)
	// UpdateAuthProfile is PUT {AIM}/auth-profiles/{id} (absent fields are
	// kept; credentials replace the secret).
	UpdateAuthProfile(id string, body any) ([]byte, error)
	// DeleteAuthProfile is DELETE {AIM}/auth-profiles/{id}.
	DeleteAuthProfile(id string) error
	// TestAuthProfile is POST {AIM}/auth-profiles/{id}/_test: a candidate
	// secret tried against one provider, stored nowhere.
	TestAuthProfile(id string, body any) ([]byte, error)
}

func (s *service) authProfiles() *client.PathBuilder {
	return s.aim().Lit("auth-profiles")
}

// ListAuthProfiles implements AuthProfileService.
func (s *service) ListAuthProfiles(opts ListOpts) (Page, error) {
	return s.list(s.authProfiles(), AIMPage{}, opts, url.Values{})
}

// GetAuthProfile implements AuthProfileService.
func (s *service) GetAuthProfile(id string) ([]byte, error) {
	return s.get(s.authProfiles().ID(id).Build())
}

// AuthProfileUsages implements AuthProfileService.
func (s *service) AuthProfileUsages(id string) ([]byte, error) {
	return s.get(s.authProfiles().ID(id).Lit("usages").Build())
}

// CreateAuthProfile implements AuthProfileService.
func (s *service) CreateAuthProfile(body any) ([]byte, error) {
	return s.postTo(s.authProfiles().Build())(body)
}

// UpdateAuthProfile implements AuthProfileService.
func (s *service) UpdateAuthProfile(id string, body any) ([]byte, error) {
	return s.wp4Put(s.authProfiles().ID(id).Build())(body)
}

// DeleteAuthProfile implements AuthProfileService.
func (s *service) DeleteAuthProfile(id string) error {
	return s.wp4Delete(s.authProfiles().ID(id).Build())
}

// TestAuthProfile implements AuthProfileService.
func (s *service) TestAuthProfile(id string, body any) ([]byte, error) {
	return s.postTo(s.authProfiles().ID(id).Lit("_test").Build())(body)
}
