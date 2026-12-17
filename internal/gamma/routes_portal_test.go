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

// Route probe of the portal area (owner: wp6-declarative).
func init() {
	registerRouteProbe("portal", func(s Service) {
		_, _ = s.ListPortals(ListOpts{Page: 1, PerPage: 10})
		_, _ = s.GetPortal(probeID)
		_, _ = s.ListPortalNav(probeID, "TOP_NAVBAR")
		_, _ = s.AddPortalNavItem(probeID, map[string]any{"type": "API"})
		_ = s.RemovePortalNavItem(probeID, probeID)
		_, _ = s.ListPortalCategories()
		_, _ = s.ListSubscriptionForms()
		_, _ = s.GetSubscriptionForm(probeID)
		_, _ = s.SubscriptionFormTemplate()
		_, _ = s.CreateSubscriptionForm(map[string]any{"name": "n"})
		_, _ = s.UpdateSubscriptionForm(probeID, map[string]any{"name": "n"})
		_, _ = s.SetSubscriptionFormEnabled(probeID, true)
		_, _ = s.SetSubscriptionFormEnabled(probeID, false)
		_ = s.DeleteSubscriptionForm(probeID)
	})
}
