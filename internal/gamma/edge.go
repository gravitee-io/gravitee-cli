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
)

// EdgeConfigSections are the partial-save sections of the edge configuration
// (PUT {EDGE}/configuration/<section>). The empty section is the whole
// document.
var EdgeConfigSections = map[string]string{"proxy": "proxy", "shadow-ai": "shadowAi", "urls": ""}

// EdgeService covers the edge module (edge 3.0.1, no published spec; shapes
// from the WP1 spikes in design/spikes.md). Owned by WP1.
type EdgeService interface {
	// EdgeConfiguration is GET {EDGE}/configuration.
	EdgeConfiguration() ([]byte, error)
	// EdgeValidation is GET {EDGE}/configuration/validation: the outcomes
	// of the deployed configuration.
	EdgeValidation() ([]byte, error)
	// EdgeValidateDraft is POST {EDGE}/configuration/_validate. The body is
	// the proxy section ({apps,dnsDomains,routes}), not the whole document
	// (SB-EDGE-2). Nothing is persisted.
	EdgeValidateDraft(proxy any) ([]byte, error)
	// EdgeSaveConfiguration is PUT {EDGE}/configuration (section "") or
	// PUT {EDGE}/configuration/{proxy|shadow-ai|urls}.
	EdgeSaveConfiguration(section string, body any) ([]byte, error)
	// EdgeDaemon is GET {EDGE}/daemon.
	EdgeDaemon() ([]byte, error)
	// EdgeDaemonAuth is GET {EDGE}/daemon-authentication.
	EdgeDaemonAuth() ([]byte, error)
	// EdgeSetDaemonAuthMethods is PUT {EDGE}/daemon-authentication/methods.
	EdgeSetDaemonAuthMethods(body any) ([]byte, error)
	// EdgeInspectCertificate is POST …/certificate/_validate (no persistence).
	EdgeInspectCertificate(pem string) ([]byte, error)
	// EdgeEnrolCertificate is PUT {EDGE}/daemon-authentication/certificate.
	EdgeEnrolCertificate(pem string) ([]byte, error)
	// EdgeRemoveCertificate is DELETE …/certificate/{certificateId}.
	EdgeRemoveCertificate(certificateID string) error
	// EdgeAgentTemplates is GET {EDGE}/agents (bare array).
	EdgeAgentTemplates() (Page, error)
	// EdgeAPIs is GET {EDGE}/apis?q=: a search capped at 20 items by the
	// server, which reports matchingApis and truncated.
	EdgeAPIs(query string) (Page, error)
	// EdgeAPI is GET {EDGE}/apis/{apiId}. The server answers a bare array
	// (empty for an unknown id); EdgeAPI returns its only item, or a 404.
	EdgeAPI(apiID string) ([]byte, error)
	// EdgeCreateAPI is POST {EDGE}/apis {agentId,name,routePath,path}.
	EdgeCreateAPI(body any) ([]byte, error)
	// EdgeAPISubscriptions is GET {EDGE}/apis/{apiId}/plans/{planId}/subscriptions
	// (bare array; the server answers [] for an unknown API or plan).
	EdgeAPISubscriptions(apiID, planID string) (Page, error)
	// EdgePlatformURLs is GET {EDGE}/platform-urls.
	EdgePlatformURLs() ([]byte, error)
}

// EdgeConfiguration implements EdgeService.
func (s *service) EdgeConfiguration() ([]byte, error) {
	return s.get(s.edge().Lit("configuration").Build())
}

// EdgeValidation implements EdgeService.
func (s *service) EdgeValidation() ([]byte, error) {
	return s.get(s.edge().Lit("configuration", "validation").Build())
}

// EdgeValidateDraft implements EdgeService.
func (s *service) EdgeValidateDraft(proxy any) ([]byte, error) {
	path, err := s.edge().Lit("configuration", "_validate").Build()

	return s.post(path, err, proxy)
}

// EdgeSaveConfiguration implements EdgeService.
func (s *service) EdgeSaveConfiguration(section string, body any) ([]byte, error) {
	b := s.edge().Lit("configuration")

	if section != "" {
		if _, ok := EdgeConfigSections[section]; !ok {
			return nil, errUnknownSection(section)
		}

		b = b.Lit(section)
	}

	path, err := b.Build()

	return s.w1Put(path, err, body)
}

// EdgeDaemon implements EdgeService.
func (s *service) EdgeDaemon() ([]byte, error) {
	return s.get(s.edge().Lit("daemon").Build())
}

// EdgeDaemonAuth implements EdgeService.
func (s *service) EdgeDaemonAuth() ([]byte, error) {
	return s.get(s.edge().Lit("daemon-authentication").Build())
}

// EdgeSetDaemonAuthMethods implements EdgeService.
func (s *service) EdgeSetDaemonAuthMethods(body any) ([]byte, error) {
	path, err := s.edge().Lit("daemon-authentication", "methods").Build()

	return s.w1Put(path, err, body)
}

// EdgeInspectCertificate implements EdgeService.
func (s *service) EdgeInspectCertificate(pem string) ([]byte, error) {
	path, err := s.edge().Lit("daemon-authentication", "certificate", "_validate").Build()

	return s.post(path, err, map[string]string{"certificate": pem})
}

// EdgeEnrolCertificate implements EdgeService.
func (s *service) EdgeEnrolCertificate(pem string) ([]byte, error) {
	path, err := s.edge().Lit("daemon-authentication", "certificate").Build()

	return s.w1Put(path, err, map[string]string{"certificate": pem})
}

// EdgeRemoveCertificate implements EdgeService.
func (s *service) EdgeRemoveCertificate(certificateID string) error {
	return s.w1Delete(s.edge().Lit("daemon-authentication", "certificate").ID(certificateID).Build())
}

// EdgeAgentTemplates implements EdgeService.
func (s *service) EdgeAgentTemplates() (Page, error) {
	return s.list(s.edge().Lit("agents"), BareArray{}, ListOpts{All: true}, url.Values{})
}

// EdgeAPIs implements EdgeService.
func (s *service) EdgeAPIs(query string) (Page, error) {
	data, err := s.get(s.edge().Lit("apis").Query("q", query).Build())
	if err != nil {
		return Page{}, err
	}

	var env struct {
		Items        []json.RawMessage `json:"items"`
		MatchingAPIs int               `json:"matchingApis"`
		Truncated    bool              `json:"truncated"`
	}

	if err := decode(data, &env); err != nil {
		return Page{}, err
	}

	items := nonNil(env.Items)

	return Page{
		Items: items, Page: 1, PerPage: len(items),
		TotalCount: max(env.MatchingAPIs, len(items)), Truncated: env.Truncated,
	}, nil
}

// EdgeAPI implements EdgeService.
func (s *service) EdgeAPI(apiID string) ([]byte, error) {
	data, err := s.get(s.edge().Lit("apis").ID(apiID).Build())
	if err != nil {
		return nil, err
	}

	var items []json.RawMessage
	if err := decode(data, &items); err != nil {
		return nil, err
	}

	if len(items) == 0 {
		return nil, errEdgeAPINotFound
	}

	return items[0], nil
}

// EdgeCreateAPI implements EdgeService.
func (s *service) EdgeCreateAPI(body any) ([]byte, error) {
	path, err := s.edge().Lit("apis").Build()

	return s.post(path, err, body)
}

// EdgeAPISubscriptions implements EdgeService.
func (s *service) EdgeAPISubscriptions(apiID, planID string) (Page, error) {
	return s.list(s.edge().Lit("apis").ID(apiID).Lit("plans").ID(planID).Lit("subscriptions"), BareArray{},
		ListOpts{All: true}, url.Values{})
}

// EdgePlatformURLs implements EdgeService.
func (s *service) EdgePlatformURLs() ([]byte, error) {
	return s.get(s.edge().Lit("platform-urls").Build())
}

// EdgeFailure is one failing edge route check: severity FAIL and status
// NOT_MET. NOT_APPLICABLE and MET are never failures (05 F9).
type EdgeFailure struct {
	App   string `json:"app"`
	Route string `json:"route"`
	Check string `json:"check"`
}

// EdgeOutcome is one flattened route check of an edge validation document.
type EdgeOutcome struct {
	App      string `json:"app"`
	Route    string `json:"route"`
	Check    string `json:"check"`
	Severity string `json:"severity"`
	Status   string `json:"status"`
}

// EdgeOutcomes flattens a validation document ({apps[].routes[].outcomes[]}).
func EdgeOutcomes(validation []byte) ([]EdgeOutcome, error) {
	var doc struct {
		Apps []struct {
			Name   string `json:"name"`
			Routes []struct {
				Path     string `json:"path"`
				Outcomes []struct {
					ID       string `json:"id"`
					Severity string `json:"severity"`
					Status   string `json:"status"`
				} `json:"outcomes"`
			} `json:"routes"`
		} `json:"apps"`
	}

	if err := decode(validation, &doc); err != nil {
		return nil, err
	}

	out := []EdgeOutcome{}

	for _, a := range doc.Apps {
		for _, r := range a.Routes {
			for _, o := range r.Outcomes {
				out = append(out, EdgeOutcome{App: a.Name, Route: r.Path, Check: o.ID, Severity: o.Severity, Status: o.Status})
			}
		}
	}

	return out, nil
}

// EdgeFailures returns the failing checks of a validation document.
func EdgeFailures(validation []byte) ([]EdgeFailure, error) {
	outcomes, err := EdgeOutcomes(validation)
	if err != nil {
		return nil, err
	}

	failures := []EdgeFailure{}

	for _, o := range outcomes {
		if o.Severity == "FAIL" && o.Status == "NOT_MET" {
			failures = append(failures, EdgeFailure{App: o.App, Route: o.Route, Check: o.Check})
		}
	}

	return failures, nil
}
