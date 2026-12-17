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
	registerRouteProbe("subscription", func(s Service) {
		for _, t := range []ProxyType{LLMProxy, MCPProxy, A2AProxy} {
			_, _ = s.ListProxySubscriptions(t, probeID, ListOpts{Page: 1, PerPage: 10}, "")
			_, _ = s.ListProxySubscriptions(t, probeID, ListOpts{Page: 1, PerPage: 10}, "ACCEPTED")
			_, _ = s.GetProxySubscription(t, probeID, probeID)
			_, _ = s.CreateProxySubscription(t, probeID, probeID, probeID)

			for _, a := range []string{SubAccept, SubReject, SubPause, SubResume, SubClose, SubTransfer, SubChangeEndDate} {
				_, _ = s.ProxySubscriptionAction(t, probeID, probeID, a, nil)
			}

			_, _ = s.ExportProxySubscriptions(t, probeID, "")
			_, _ = s.ExportProxySubscriptions(t, probeID, "CLOSED")
			_, _ = s.RenewProxySubscriptionKey(t, probeID, probeID)

			for _, a := range []string{KeyRevoke, KeySetExpiry} {
				_, _ = s.ProxySubscriptionKeyAction(t, probeID, probeID, probeID, a, nil)
			}
		}

		_, _ = s.SubscriptionAPIKeys(probeID, probeID)
		_, _, _ = s.RevealSubscriptionAPIKey(probeID, probeID, "")
	})
}
