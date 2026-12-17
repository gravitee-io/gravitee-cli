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
	"net/url"
	"unicode/utf8"
)

// AITypes are the v2 API types the ai subtree manages.
var AITypes = map[string]bool{"LLM_PROXY": true, "MCP_PROXY": true, "A2A_PROXY": true}

// MaxDeploymentLabel is the longest deployment label the server accepts
// (gotcha #44); longer labels are truncated.
const MaxDeploymentLabel = 32

// DeployableService covers deployment state and the management v2 API
// objects behind every AI proxy (AIM proxy id = APIM API id).
type DeployableService interface {
	// ListAIAPIs lists every v2 API (all pages) and keeps the AI types on
	// the client, because v2 ignores ?types= (01 §2.3).
	ListAIAPIs() (Page, error)
	// DeployableGeneral is GET {AIM}/deployable/{id}/general (no secrets).
	DeployableGeneral(id string) ([]byte, error)
	// DeploymentState returns deployableGeneral.deploymentState.
	DeploymentState(id string) (string, error)
	// DeployAPI is POST {V2}/apis/{id}/deployments with a label ≤32 chars.
	DeployAPI(id, label string) ([]byte, error)
	// APIDefinition is GET {V2}/apis/{id}, redacted.
	APIDefinition(id string) ([]byte, error)
	// APIDefinitionUnredacted is the raw v2 detail. It carries plaintext
	// upstream secrets: doctor and apply inspect it in memory only.
	APIDefinitionUnredacted(id string) ([]byte, error)
	// APIPlans is GET {V2}/apis/{id}/plans.
	APIPlans(id string) ([]byte, error)
}

// ListAIAPIs implements DeployableService.
func (s *service) ListAIAPIs() (Page, error) {
	page, err := s.list(s.v2().Lit("apis"), V2Page{}, ListOpts{All: true}, url.Values{})
	if err != nil {
		return Page{}, err
	}

	kept := make([]json.RawMessage, 0, len(page.Items))

	for _, raw := range page.Items {
		var item struct {
			Type string `json:"type"`
		}

		if decode(raw, &item) == nil && AITypes[item.Type] {
			kept = append(kept, raw)
		}
	}

	return Page{Items: kept, Page: 1, PerPage: len(kept), TotalCount: len(kept), Truncated: page.Truncated}, nil
}

// DeployableGeneral implements DeployableService.
func (s *service) DeployableGeneral(id string) ([]byte, error) {
	return s.get(s.aim().Lit("deployable").ID(id).Lit("general").Build())
}

// DeploymentState implements DeployableService.
func (s *service) DeploymentState(id string) (string, error) {
	data, err := s.DeployableGeneral(id)
	if err != nil {
		return "", err
	}

	var general struct {
		DeploymentState string `json:"deploymentState"`
	}

	if err := decode(data, &general); err != nil {
		return "", err
	}

	return general.DeploymentState, nil
}

// TruncateLabel cuts a deployment label to MaxDeploymentLabel characters.
func TruncateLabel(label string) string {
	if utf8.RuneCountInString(label) <= MaxDeploymentLabel {
		return label
	}

	return string([]rune(label)[:MaxDeploymentLabel])
}

// DeployAPI implements DeployableService.
func (s *service) DeployAPI(id, label string) ([]byte, error) {
	path, err := s.v2().Lit("apis").ID(id).Lit("deployments").Build()

	return s.post(path, err, map[string]string{"deploymentLabel": TruncateLabel(label)})
}

// APIDefinition implements DeployableService.
func (s *service) APIDefinition(id string) ([]byte, error) {
	return s.get(s.v2().Lit("apis").ID(id).Build())
}

// APIDefinitionUnredacted implements DeployableService.
func (s *service) APIDefinitionUnredacted(id string) ([]byte, error) {
	return s.getUnredacted(s.v2().Lit("apis").ID(id).Build())
}

// APIPlans implements DeployableService.
func (s *service) APIPlans(id string) ([]byte, error) {
	return s.get(s.v2().Lit("apis").ID(id).Lit("plans").Build())
}
