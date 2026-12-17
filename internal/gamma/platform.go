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

// PlatformService covers the platform module's AM connection ({PLAT} =
// {GAMMA}/modules/platform). Owned by wp1-discovery.
type PlatformService interface {
	// PlatformAMConfig is GET {PLAT}/am/am-config (hasAccessToken is a
	// boolean; no token value is returned).
	PlatformAMConfig() ([]byte, error)
	// PlatformSetAMConfig is PUT {PLAT}/am/am-config (carries a token).
	PlatformSetAMConfig(body any) ([]byte, error)
	// PlatformTestAMConfig is POST {PLAT}/am/am-config/_test (outbound to AM).
	PlatformTestAMConfig(body any) ([]byte, error)
	// PlatformAMEnvironments is GET {PLAT}/am/environments (bare array).
	PlatformAMEnvironments() (Page, error)
	// PlatformAMDomains is GET {PLAT}/am/environments/{amEnvId}/domains.
	PlatformAMDomains(amEnvID string) (Page, error)
	// PlatformAMDomain is GET …/domains/{domainId}.
	PlatformAMDomain(amEnvID, domainID string) ([]byte, error)
	// PlatformAMDomainEntrypoints is GET …/domains/{domainId}/entrypoints.
	PlatformAMDomainEntrypoints(amEnvID, domainID string) (Page, error)
}

func (s *service) plat() *client.PathBuilder {
	return s.module("platform").Lit("am")
}

// PlatformAMConfig implements PlatformService.
func (s *service) PlatformAMConfig() ([]byte, error) {
	return s.get(s.plat().Lit("am-config").Build())
}

// PlatformSetAMConfig implements PlatformService.
func (s *service) PlatformSetAMConfig(body any) ([]byte, error) {
	path, err := s.plat().Lit("am-config").Build()

	return s.w1Put(path, err, body)
}

// PlatformTestAMConfig implements PlatformService.
func (s *service) PlatformTestAMConfig(body any) ([]byte, error) {
	path, err := s.plat().Lit("am-config", "_test").Build()

	return s.post(path, err, body)
}

// PlatformAMEnvironments implements PlatformService.
func (s *service) PlatformAMEnvironments() (Page, error) {
	return s.list(s.plat().Lit("environments"), BareArray{}, ListOpts{All: true}, url.Values{})
}

// PlatformAMDomains implements PlatformService.
func (s *service) PlatformAMDomains(amEnvID string) (Page, error) {
	return s.list(s.plat().Lit("environments").ID(amEnvID).Lit("domains"), BareArray{}, ListOpts{All: true}, url.Values{})
}

// PlatformAMDomain implements PlatformService.
func (s *service) PlatformAMDomain(amEnvID, domainID string) ([]byte, error) {
	return s.get(s.plat().Lit("environments").ID(amEnvID).Lit("domains").ID(domainID).Build())
}

// PlatformAMDomainEntrypoints implements PlatformService.
func (s *service) PlatformAMDomainEntrypoints(amEnvID, domainID string) (Page, error) {
	b := s.plat().Lit("environments").ID(amEnvID).Lit("domains").ID(domainID).Lit("entrypoints")

	return s.list(b, BareArray{}, ListOpts{All: true}, url.Values{})
}
