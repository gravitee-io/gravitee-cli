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

// Route probes of the wp4-llm areas (01 §6.3 a): every service method is
// called once with the placeholder id; testdata/routes-used/<area>.txt pins
// the recorded "METHOD template" set.
func init() {
	registerRouteProbe("llm", func(s Service) {
		_, _ = s.ListLLMProxies(ListOpts{Page: 1, PerPage: 10})
		_, _ = s.GetLLMProxy(probeID)
		for _, sec := range LLMReadSections {
			_, _ = s.LLMProxySection(probeID, sec)
		}
		_, _ = s.LLMProxySchema("")
		_, _ = s.LLMProxySchema(probeID)
		_, _ = s.VerifyLLMProxy("paths", nil)
		_, _ = s.VerifyLLMProxy("entity-id", nil)
		_, _ = s.CreateLLMProxy(nil)
		_, _ = s.ImportLLMProxy("", nil)
		_, _ = s.ImportLLMProxy(probeID, nil)
		_, _ = s.ExportLLMProxy(probeID)
		_, _ = s.DuplicateLLMProxy(probeID, nil)
		for _, sec := range LLMWriteSections {
			_, _ = s.UpdateLLMProxySection(probeID, sec, probeID, nil)
		}
		_, _ = s.StopLLMProxy(probeID)
		_ = s.DeleteLLMProxy(probeID)
		_, _ = s.EnvironmentSettings()
	})
	registerRouteProbe("provider", func(s Service) {
		_, _ = s.ListProviders(ListOpts{Page: 1, PerPage: 10})
		_, _ = s.GetProvider(probeID)
		_, _ = s.ProviderServices()
		_, _ = s.VerifyProviderSlug(nil)
		_, _ = s.CreateProvider(nil)
		_, _ = s.UpdateProvider(probeID, nil)
		_ = s.DeleteProvider(probeID)
		_, _ = s.TestProvider(nil)
		_, _ = s.ListModels(ListOpts{Page: 1, PerPage: 10})
		_, _ = s.GetModel(probeID, probeID)
		_, _ = s.UpdateModel(probeID, probeID, nil)
	})
	registerRouteProbe("authprofile", func(s Service) {
		_, _ = s.ListAuthProfiles(ListOpts{Page: 1, PerPage: 10})
		_, _ = s.GetAuthProfile(probeID)
		_, _ = s.AuthProfileUsages(probeID)
		_, _ = s.CreateAuthProfile(nil)
		_, _ = s.UpdateAuthProfile(probeID, nil)
		_ = s.DeleteAuthProfile(probeID)
		_, _ = s.TestAuthProfile(probeID, nil)
	})
}
