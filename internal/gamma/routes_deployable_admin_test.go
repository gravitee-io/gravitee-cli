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
	registerRouteProbe("deployable_admin", func(s Service) {
		for _, sec := range SortedSections(DeployableGetSections) {
			_, _ = s.DeployableSection(probeID, sec, "MCP")
		}

		for _, sec := range SortedSections(DeployableSetSections) {
			_, _ = s.SetDeployableSection(probeID, sec, map[string]string{})
		}

		_, _ = s.SetDeployableStarted(probeID, true)
		_ = s.DeleteDeployable(probeID, "MCP")
		_, _ = s.RollbackDeployable(probeID, probeID)
		_, _ = s.DeployableEvent(probeID, probeID)
		_, _ = s.DeployablePublishEvents(probeID, 1)
		_, _ = s.TransferDeployableOwnership(probeID, map[string]string{})
		_, _ = s.RequestDeployment(probeID)
		_, _ = s.DeployableAudit(probeID, ListOpts{Page: 1, PerPage: 10}, 1, 2)
		_, _ = s.DeployableAuditEvents(probeID)
		_, _ = s.DeployableLineage(probeID, 1, 2)
		_, _ = s.EvaluateDeployableScore(probeID)
		_, _ = s.DeployableMembers(probeID)
		_, _ = s.AddDeployableMember(probeID, probeID, "USER")
		_, _ = s.UpdateDeployableMember(probeID, probeID, "USER")
		_ = s.RemoveDeployableMember(probeID, probeID)
		_, _ = s.SetDeployableGroups(probeID, nil)
		_, _ = s.DeployableGroupMembers(probeID, "")
		_, _ = s.DeployableGroupMembers(probeID, probeID)
		_, _ = s.DeployableRoles()
		_, _ = s.DeployableGroups()
		_, _ = s.DeployableMetadata(probeID, ListOpts{Page: 1, PerPage: 10})
		_, _ = s.CreateDeployableMetadata(probeID, map[string]string{})
		_, _ = s.UpdateDeployableMetadata(probeID, probeID, map[string]string{})
		_ = s.DeleteDeployableMetadata(probeID, probeID)
		_, _ = s.AddDeployableNotification(probeID, map[string]string{})
		_, _ = s.UpdateDeployableNotification(probeID, probeID, map[string]string{})
		_ = s.RemoveDeployableNotification(probeID, probeID)
		_, _ = s.DeployableAlerts(probeID)
		_, _ = s.DeployableAlert(probeID, probeID)
		_, _ = s.CreateDeployableAlert(probeID, map[string]string{})
		_, _ = s.UpdateDeployableAlert(probeID, probeID, map[string]string{})
		_ = s.DeleteDeployableAlert(probeID, probeID)
		_, _ = s.DeployableAlertEvents(probeID, probeID, ListOpts{Page: 1, PerPage: 10})

		for _, info := range []string{"status", "catalog", "notifiers"} {
			_, _ = s.DeployableAlertInfo(probeID, info, "")
		}

		_, _ = s.DeployableAlertInfo(probeID, "schema", probeID)

		for _, v := range AlertValues {
			_, _ = s.DeployableAlertInfo(probeID, "values", v)
		}
	})
}
