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
	"fmt"
	"net/url"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/redact"
)

// LLMService covers LLM proxies (wp4-llm). The create, section and import
// bodies have no OpenAPI spec; their shapes come from spikes SB-LLM-1, -2
// and -5 (design/spikes.md).
type LLMService interface {
	// ListLLMProxies is GET {AIM}/llm-proxies (Spring page, 0-based).
	ListLLMProxies(opts ListOpts) (Page, error)
	// GetLLMProxy is GET {AIM}/llm-proxies/{id}, redacted.
	GetLLMProxy(id string) ([]byte, error)
	// LLMProxySection is GET {AIM}/llm-proxies/{id}/<section>, one of
	// LLMReadSections.
	LLMProxySection(id, section string) ([]byte, error)
	// LLMProxySchema is GET {AIM}/llm-proxies/_schema, or
	// …/catalog-schema?sourceId= when sourceID is set.
	LLMProxySchema(sourceID string) ([]byte, error)
	// VerifyLLMProxy is POST {AIM}/llm-proxies/_verify/<check>, check
	// "paths" or "entity-id". It persists nothing.
	VerifyLLMProxy(check string, body any) ([]byte, error)
	// CreateLLMProxy is POST {AIM}/llm-proxies.
	CreateLLMProxy(body any) ([]byte, error)
	// ImportLLMProxy is POST {AIM}/llm-proxies/_import/definition, or PUT
	// …/{id}/_import/definition when id is set (a whole re-import).
	ImportLLMProxy(id string, body any) ([]byte, error)
	// ExportLLMProxy is GET {AIM}/llm-proxies/{id}/_export, redacted.
	ExportLLMProxy(id string) ([]byte, error)
	// DuplicateLLMProxy is POST {AIM}/llm-proxies/{id}/_duplicate.
	DuplicateLLMProxy(id string, body any) ([]byte, error)
	// UpdateLLMProxySection is PUT {AIM}/llm-proxies/{id}/<section>, one of
	// LLMWriteSections; group names the endpoint group for
	// "endpoint-groups".
	UpdateLLMProxySection(id, section, group string, body any) ([]byte, error)
	// StopLLMProxy is PATCH {AIM}/deployable/{id}?kind=LLM {started:false}.
	StopLLMProxy(id string) ([]byte, error)
	// DeleteLLMProxy is DELETE {AIM}/deployable/{id}?kind=LLM: the LLM
	// resource has no DELETE of its own (SB-LLM-1).
	DeleteLLMProxy(id string) error
	// EnvironmentSettings is GET {V1}/environments/{env}/settings (the portal
	// API-key header name for snippets).
	EnvironmentSettings() ([]byte, error)
}

// LLMReadSections are the GET sub-resources of an LLM proxy.
var LLMReadSections = []string{"endpoint-groups", "entrypoints", "flows", "guardrails", "plans"}

// LLMWriteSections are the PUT sub-resources of an LLM proxy.
var LLMWriteSections = []string{"providers", "entrypoints", "flows", "guardrails", "endpoint-groups"}

func oneOf(v string, allowed []string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}

	return false
}

func errSection(section string) error {
	return &client.IDError{Reason: fmt.Sprintf("unknown section %q", section)}
}

func (s *service) llm() *client.PathBuilder {
	return s.aim().Lit("llm-proxies")
}

// ListLLMProxies implements LLMService.
func (s *service) ListLLMProxies(opts ListOpts) (Page, error) {
	return s.list(s.llm(), SpringPage{}, opts, url.Values{})
}

// GetLLMProxy implements LLMService.
func (s *service) GetLLMProxy(id string) ([]byte, error) {
	return s.get(s.llm().ID(id).Build())
}

// LLMProxySection implements LLMService.
func (s *service) LLMProxySection(id, section string) ([]byte, error) {
	if !oneOf(section, LLMReadSections) {
		return nil, errSection(section)
	}

	return s.get(s.llm().ID(id).Lit(section).Build())
}

// LLMProxySchema implements LLMService.
func (s *service) LLMProxySchema(sourceID string) ([]byte, error) {
	raw, err := s.llmProxySchemaUnredacted(sourceID)
	if err != nil {
		return nil, err
	}

	return RedactSchema(raw)
}

// llmProxySchemaUnredacted is the raw schema GET. Only LLMProxySchema calls
// it, and it redacts the body with the schema rule (FB-25) before returning.
func (s *service) llmProxySchemaUnredacted(sourceID string) ([]byte, error) {
	if sourceID == "" {
		return s.getUnredacted(s.llm().Lit("_schema").Build())
	}

	if err := client.ValidateID(sourceID); err != nil {
		return nil, err
	}

	return s.getUnredacted(s.llm().Lit("catalog-schema").Query("sourceId", sourceID).Build())
}

// VerifyLLMProxy implements LLMService.
func (s *service) VerifyLLMProxy(check string, body any) ([]byte, error) {
	if check != "paths" && check != "entity-id" {
		return nil, errSection(check)
	}

	return s.postTo(s.llm().Lit("_verify", check).Build())(body)
}

// CreateLLMProxy implements LLMService.
func (s *service) CreateLLMProxy(body any) ([]byte, error) {
	return s.postTo(s.llm().Build())(body)
}

// ImportLLMProxy implements LLMService.
func (s *service) ImportLLMProxy(id string, body any) ([]byte, error) {
	if id == "" {
		return s.postTo(s.llm().Lit("_import", "definition").Build())(body)
	}

	return s.wp4Put(s.llm().ID(id).Lit("_import", "definition").Build())(body)
}

// ExportLLMProxy implements LLMService.
func (s *service) ExportLLMProxy(id string) ([]byte, error) {
	return s.get(s.llm().ID(id).Lit("_export").Build())
}

// DuplicateLLMProxy implements LLMService.
func (s *service) DuplicateLLMProxy(id string, body any) ([]byte, error) {
	return s.postTo(s.llm().ID(id).Lit("_duplicate").Build())(body)
}

// UpdateLLMProxySection implements LLMService.
func (s *service) UpdateLLMProxySection(id, section, group string, body any) ([]byte, error) {
	if !oneOf(section, LLMWriteSections) {
		return nil, errSection(section)
	}

	p := s.llm().ID(id).Lit(section)
	if section == "endpoint-groups" {
		p = p.ID(group)
	}

	return s.wp4Put(p.Build())(body)
}

// StopLLMProxy implements LLMService.
func (s *service) StopLLMProxy(id string) ([]byte, error) {
	return s.wp4Patch(s.aim().Lit("deployable").ID(id).Query("kind", "LLM").Build())(map[string]bool{"started": false})
}

// DeleteLLMProxy implements LLMService.
func (s *service) DeleteLLMProxy(id string) error {
	return s.wp4Delete(s.aim().Lit("deployable").ID(id).Query("kind", "LLM").Build())
}

// EnvironmentSettings implements LLMService.
func (s *service) EnvironmentSettings() ([]byte, error) {
	return s.get(s.v1org().Lit("environments").ID(s.resolved.Env).Lit("settings").Build())
}

// --- write helpers shared by the wp4-llm areas ---
//
// service.go (WP0) has get and post only. These live here, named for the
// work package, so they cannot clash with a helper another area adds in
// parallel; I3 may fold them into service.go.

// bodyFunc sends one request body and returns the redacted response.
type bodyFunc func(body any) ([]byte, error)

func failing(err error) bodyFunc {
	return func(any) ([]byte, error) { return nil, err }
}

// postTo is the curried form of service.post for one built path.
func (s *service) postTo(path string, err error) bodyFunc {
	if err != nil {
		return failing(err)
	}

	return func(body any) ([]byte, error) { return s.post(path, nil, body) }
}

// wp4Put performs a PUT and redacts the response.
func (s *service) wp4Put(path string, err error) bodyFunc {
	if err != nil {
		return failing(err)
	}

	return func(body any) ([]byte, error) {
		resp, perr := s.client.Put(path, body)
		if perr != nil {
			return nil, perr
		}

		return redact.JSON(resp)
	}
}

// wp4Patch performs a PATCH and redacts the response.
func (s *service) wp4Patch(path string, err error) bodyFunc {
	if err != nil {
		return failing(err)
	}

	return func(body any) ([]byte, error) {
		resp, perr := s.client.Patch(path, body)
		if perr != nil {
			return nil, perr
		}

		return redact.JSON(resp)
	}
}

// wp4Delete performs a DELETE.
func (s *service) wp4Delete(path string, err error) error {
	if err != nil {
		return err
	}

	return s.client.Delete(path)
}
