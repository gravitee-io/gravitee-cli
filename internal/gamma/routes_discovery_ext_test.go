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

func init() {
	registerRouteProbe("discovery_ext", func(s Service) {
		ext, _ := ExtOf(s)
		_, _ = ext.ObservabilityCapabilities()
		_, _ = ext.DoctorPDPs()
		_, _ = ext.DoctorPolicies()
		_, _ = ext.DoctorGroups()
		_, _ = ext.DoctorUsersSync()
		_, _ = ext.DoctorMCPProxy(probeID)
		_, _ = ext.DoctorLLMProxies()
		_, _ = ext.DoctorGatewayInstances()
		_, _ = ext.DoctorGatewayInstance(probeID)
		_, _ = ext.DoctorPublishEvents(1, 2, 0)
	})
}
