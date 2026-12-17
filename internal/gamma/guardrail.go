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
	"strconv"

	"gravitee.io/gctl/internal/client"
)

// GuardrailService covers the env-scoped Gamma guardrails and their
// deployments (wp11-platform). A guardrail reaches the APIs that reference
// it (an LLM proxy's guardrails section), never APIs it names itself
// (VERIFIED live, WP11 SB-GR-1).
type GuardrailService interface {
	// ListGuardrails is GET {GAMMA}/guardrails ({data,pagination}, 1-based).
	ListGuardrails(opts ListOpts) (Page, error)
	// GetGuardrail is GET {GAMMA}/guardrails/{id}.
	GetGuardrail(id string) ([]byte, error)
	// GuardrailAPIs is GET …/{id}/apis (every page).
	GuardrailAPIs(id string) (Page, error)
	// GuardrailDeployments is GET …/{id}/deployments.
	GuardrailDeployments(id string, opts ListOpts) (Page, error)
	// GuardrailDeployment is GET …/{id}/deployments/{deploymentId}.
	GuardrailDeployment(id, deploymentID string) ([]byte, error)
	// CreateGuardrail is POST {GAMMA}/guardrails.
	CreateGuardrail(body any) ([]byte, error)
	// UpdateGuardrail is PUT {GAMMA}/guardrails/{id} with If-Match set to
	// the version read before (the server answers 428 without it).
	UpdateGuardrail(id string, body any, version int) ([]byte, error)
	// DeployGuardrail is POST …/{id}/_deploy {deploymentLabel}.
	DeployGuardrail(id, label string) ([]byte, error)
	// UndeployGuardrail is POST …/{id}/_undeploy.
	UndeployGuardrail(id string) ([]byte, error)
	// RollbackGuardrail is POST …/{id}/deployments/{deploymentId}/_rollback.
	RollbackGuardrail(id, deploymentID string) ([]byte, error)
	// DeleteGuardrail is DELETE {GAMMA}/guardrails/{id}.
	DeleteGuardrail(id string) error
}

// MaxGuardrailLabel is the longest deployment label the server accepts.
const MaxGuardrailLabel = 256

func (s *service) guardrail(id string) *client.PathBuilder {
	return s.gamma().Lit("guardrails").ID(id)
}

// ListGuardrails implements GuardrailService.
func (s *service) ListGuardrails(opts ListOpts) (Page, error) {
	return s.list(s.gamma().Lit("guardrails"), AIMPage{}, opts, url.Values{})
}

// GetGuardrail implements GuardrailService.
func (s *service) GetGuardrail(id string) ([]byte, error) {
	return s.get(s.guardrail(id).Build())
}

// GuardrailAPIs implements GuardrailService.
func (s *service) GuardrailAPIs(id string) (Page, error) {
	return s.list(s.guardrail(id).Lit("apis"), AIMPage{}, ListOpts{All: true}, url.Values{})
}

// GuardrailDeployments implements GuardrailService.
func (s *service) GuardrailDeployments(id string, opts ListOpts) (Page, error) {
	return s.list(s.guardrail(id).Lit("deployments"), AIMPage{}, opts, url.Values{})
}

// GuardrailDeployment implements GuardrailService.
func (s *service) GuardrailDeployment(id, deploymentID string) ([]byte, error) {
	return s.get(s.guardrail(id).Lit("deployments").ID(deploymentID).Build())
}

// CreateGuardrail implements GuardrailService.
func (s *service) CreateGuardrail(body any) ([]byte, error) {
	path, err := s.gamma().Lit("guardrails").Build()

	return s.post(path, err, body)
}

// UpdateGuardrail implements GuardrailService.
func (s *service) UpdateGuardrail(id string, body any, version int) ([]byte, error) {
	path, err := s.guardrail(id).Build()

	return s.putIfMatch(path, err, body, `"`+strconv.Itoa(version)+`"`)
}

// DeployGuardrail implements GuardrailService.
func (s *service) DeployGuardrail(id, label string) ([]byte, error) {
	path, err := s.guardrail(id).Lit("_deploy").Build()

	var body map[string]string
	if label != "" {
		if r := []rune(label); len(r) > MaxGuardrailLabel {
			label = string(r[:MaxGuardrailLabel])
		}

		body = map[string]string{"deploymentLabel": label}
	}

	return s.post(path, err, body)
}

// UndeployGuardrail implements GuardrailService.
func (s *service) UndeployGuardrail(id string) ([]byte, error) {
	path, err := s.guardrail(id).Lit("_undeploy").Build()

	return s.post(path, err, nil)
}

// RollbackGuardrail implements GuardrailService.
func (s *service) RollbackGuardrail(id, deploymentID string) ([]byte, error) {
	path, err := s.guardrail(id).Lit("deployments").ID(deploymentID).Lit("_rollback").Build()

	return s.post(path, err, nil)
}

// DeleteGuardrail implements GuardrailService.
func (s *service) DeleteGuardrail(id string) error {
	return s.del(s.guardrail(id).Build())
}
