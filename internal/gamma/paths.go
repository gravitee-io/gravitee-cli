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

import "gravitee.io/gctl/internal/client"

// Path bases. Org and env are validated and escaped like any id; area files
// append constant segments with Lit and ids with ID/UUID.
//
// Recorded deviation (review F6): the plan placed GammaPath, AutomationPath
// and V2OrgPath string helpers in internal/client/http.go. The bases live
// here instead, as client.PathBuilder methods, so org and env go through the
// same id validation as every other segment. Area code must use these
// builders, never string concatenation.

func (s *service) gammaBase() *client.PathBuilder {
	return client.NewPath("/gamma/organizations").ID(s.resolved.Org).Lit("environments").ID(s.resolved.Env)
}

// aim is {GAMMA}/modules/aim.
func (s *service) aim() *client.PathBuilder {
	return s.gammaBase().Lit("modules", "aim")
}

// authz is {GAMMA}/modules/authz.
func (s *service) authz() *client.PathBuilder {
	return s.gammaBase().Lit("modules", "authz")
}

// edge is {GAMMA}/modules/edge.
func (s *service) edge() *client.PathBuilder {
	return s.gammaBase().Lit("modules", "edge")
}

// orgGamma is /gamma/organizations/{org}: the org-scoped Gamma routes
// (plugins), 07 §3.2.
func (s *service) orgGamma() *client.PathBuilder {
	return client.NewPath("/gamma/organizations").ID(s.resolved.Org)
}

// module is {GAMMA}/modules/<name>, for the platform and esm modules
// (07 §3.2). The name is a constant segment chosen by gctl, never input.
func (s *service) module(name string) *client.PathBuilder {
	return s.gammaBase().Lit("modules", name)
}

// gamma is {GAMMA} itself (modules list, observability, guardrails).
func (s *service) gamma() *client.PathBuilder {
	return s.gammaBase()
}

// v2 is /management/v2/organizations/{org}/environments/{env}.
func (s *service) v2() *client.PathBuilder {
	return client.NewPath("/management/v2/organizations").ID(s.resolved.Org).Lit("environments").ID(s.resolved.Env)
}

// v1org is /management/organizations/{org}.
func (s *service) v1org() *client.PathBuilder {
	return client.NewPath("/management/organizations").ID(s.resolved.Org)
}

// auto is /automation/organizations/{org}/environments/{env}.
func (s *service) auto() *client.PathBuilder {
	return client.NewPath("/automation/organizations").ID(s.resolved.Org).Lit("environments").ID(s.resolved.Env)
}
