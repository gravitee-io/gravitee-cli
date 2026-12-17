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

// MockService implements Service for command tests. It embeds one mock per
// area file, so each work package edits only its own mock_<area>.go. An unset
// func field makes the method fail with errNotMocked.
type MockService struct {
	MockDiscovery
	MockDeployable
	MockAnalytics
	MockAuthz
	MockMCP
	MockLLM
	MockAgent
	MockCatalog
	MockEdge
	MockA2A
	MockPlatform
	MockPlugin
	MockCredential
	MockIdentity
	MockStudio
	MockWorkflow
	MockAuthProfile
	MockPortal
	MockProxyPlan
	MockSubscription
	MockApplication
	MockDeployableAdmin
	MockGuardrail
	MockObserve
	MockApproval
	MockESM
}

var _ Service = (*MockService)(nil)
