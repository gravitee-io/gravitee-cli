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
	"errors"
	"fmt"
	"net/url"
	"strconv"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/redact"
)

// DiscoveryExt holds the reads that `ai capabilities` and `ai doctor` (WP1)
// need from areas other work packages own (authz, mcp, llm, observe). They
// are read-only and live here, owned by WP1, so WP1 never edits another
// area's file (amendment 2026-12-14). It is not part of Service (service.go
// is WP0's): callers get it with ExtOf.
type DiscoveryExt interface {
	// ObservabilityCapabilities is GET {GAMMA}/observability/capabilities.
	ObservabilityCapabilities() ([]byte, error)
	// DoctorPDPs is GET {AUTHZ}/pdps (bare array).
	DoctorPDPs() ([]byte, error)
	// DoctorPolicies lists every authz policy (all pages).
	DoctorPolicies() (Page, error)
	// DoctorUsersSync is GET {AUTHZ}/users/sync.
	DoctorUsersSync() ([]byte, error)
	// DoctorMCPProxy is GET {AIM}/mcp-proxies/{id}, redacted.
	DoctorMCPProxy(id string) ([]byte, error)
	// DoctorLLMProxies lists every AIM LLM proxy (all pages).
	DoctorLLMProxies() (Page, error)
	// DoctorGatewayInstances is GET {V1ENV}/instances?includeStopped=false
	// (first page of DoctorInstancePageSize; the v1 page is 0-based).
	DoctorGatewayInstances() ([]byte, error)
	// DoctorPublishEvents is GET {V1ENV}/platform/events?type=PUBLISH_API
	// between from and to (epoch ms), page (0-based) of DoctorEventPageSize.
	DoctorPublishEvents(from, to int64, page int) ([]byte, error)
	// DoctorGatewayInstance is GET {V1ENV}/instances/{event} (the detail,
	// with the plugins the gateway loaded).
	DoctorGatewayInstance(event string) ([]byte, error)
}

// DoctorInstancePageSize and DoctorEventPageSize are the page sizes of the
// two v1 reads above.
const (
	DoctorInstancePageSize = 100
	DoctorEventPageSize    = 100
)

// ExtOf returns the DiscoveryExt of a service: the real service implements
// it, and so does a test double that embeds MockDiscoveryExt.
func ExtOf(s Service) (DiscoveryExt, bool) {
	ext, ok := s.(DiscoveryExt)

	return ext, ok
}

// ObservabilityCapabilities (DiscoveryExt) is implemented once, in
// observe.go (wp12): the same GET {GAMMA}/observability/capabilities.

// DoctorPDPs implements DiscoveryExt.
func (s *service) DoctorPDPs() ([]byte, error) {
	return s.get(s.authz().Lit("pdps").Build())
}

// DoctorPolicies implements DiscoveryExt.
func (s *service) DoctorPolicies() (Page, error) {
	return s.list(s.authz().Lit("policies"), AuthzPage{}, ListOpts{All: true}, url.Values{})
}

// DoctorUsersSync implements DiscoveryExt.
func (s *service) DoctorUsersSync() ([]byte, error) {
	return s.get(s.authz().Lit("users", "sync").Build())
}

// DoctorMCPProxy implements DiscoveryExt.
func (s *service) DoctorMCPProxy(id string) ([]byte, error) {
	return s.get(s.aim().Lit("mcp-proxies").ID(id).Build())
}

// DoctorLLMProxies implements DiscoveryExt.
func (s *service) DoctorLLMProxies() (Page, error) {
	return s.list(s.aim().Lit("llm-proxies"), SpringPage{}, ListOpts{All: true}, url.Values{})
}

// v1env is /management/organizations/{org}/environments/{env}.
func (s *service) v1env() *client.PathBuilder {
	return s.v1org().Lit("environments").ID(s.resolved.Env)
}

// DoctorGatewayInstances implements DiscoveryExt.
func (s *service) DoctorGatewayInstances() ([]byte, error) {
	return s.get(s.v1env().Lit("instances").Query("includeStopped", "false").Query("page", "0").
		Query("size", strconv.Itoa(DoctorInstancePageSize)).Build())
}

// DoctorGatewayInstance implements DiscoveryExt.
func (s *service) DoctorGatewayInstance(event string) ([]byte, error) {
	return s.get(s.v1env().Lit("instances").ID(event).Build())
}

// DoctorPublishEvents implements DiscoveryExt.
func (s *service) DoctorPublishEvents(from, to int64, page int) ([]byte, error) {
	return s.get(s.v1env().Lit("platform", "events").Query("type", "PUBLISH_API").
		Query("from", strconv.FormatInt(from, 10)).Query("to", strconv.FormatInt(to, 10)).
		Query("page", strconv.Itoa(page)).Query("size", strconv.Itoa(DoctorEventPageSize)).Build())
}

// The write helpers of the WP1 areas. They are prefixed (w1…) so they never
// clash with helpers another work package adds to the shared service type.

// w1Put performs a PUT and redacts the response.
func (s *service) w1Put(path string, err error, body any) ([]byte, error) {
	if err != nil {
		return nil, err
	}

	resp, err := s.client.Put(path, body)
	if err != nil {
		return nil, err
	}

	return redact.JSON(resp)
}

// w1Patch performs a PATCH and redacts the response.
func (s *service) w1Patch(path string, err error, body any) ([]byte, error) {
	if err != nil {
		return nil, err
	}

	resp, err := s.client.Patch(path, body)
	if err != nil {
		return nil, err
	}

	return redact.JSON(resp)
}

// w1Delete performs a DELETE.
func (s *service) w1Delete(path string, err error) error {
	if err != nil {
		return err
	}

	return s.client.Delete(path)
}

// errEdgeAPINotFound is the 404 EdgeAPI returns for an empty answer.
var errEdgeAPINotFound = &client.APIError{Status: 404, Message: "resource not found"}

func errUnknownSection(section string) error {
	return fmt.Errorf("unknown section %q", section)
}

// ErrNoDiscoveryExt is returned when a test double lacks DiscoveryExt.
var ErrNoDiscoveryExt = errors.New("the Gamma service does not provide the WP1 discovery reads")
