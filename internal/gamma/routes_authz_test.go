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

import "encoding/json"

// The authz route probe calls every AuthzService method once (WP2).
func init() {
	registerRouteProbe("authz", func(s Service) {
		opts := ListOpts{Page: 1, PerPage: 10}
		raw := json.RawMessage(`{}`)
		name, text, targets := "n", "t", []string{}
		active := true

		_, _ = s.ListAuthzPolicies(opts, "DEPLOYED")
		_, _ = s.GetAuthzPolicy(probeUUID)
		_, _ = s.CreateAuthzPolicy(AuthzPolicyCreate{Name: name, PolicyText: text})
		_, _ = s.UpdateAuthzPolicy(probeUUID, AuthzPolicyPatch{Name: &name})
		_, _ = s.DeployAuthzPolicy(probeUUID)
		_, _ = s.DisableAuthzPolicy(probeUUID)
		_ = s.DeleteAuthzPolicy(probeUUID)
		_, _ = s.ValidateAuthzPolicy(AuthzPolicyValidate{PolicyText: text})
		_, _ = s.EvaluateAuthz(AuthzEvaluateRequest{})
		_, _ = s.AuthzUserSyncStatus()
		_, _ = s.StartAuthzUserSync()

		_, _ = s.ListAuthzEntities(opts, AuthzEntityFilter{EntityType: "MCPTool", Kind: "RESOURCE", EntityIDPrefix: "p", ParentEntityID: "p", ParentEntityType: "T", Active: &active, EntityIDs: []string{"a"}})
		_, _ = s.GetAuthzEntity(probeID)
		_, _ = s.UpsertAuthzEntity(raw)
		_, _ = s.UpdateAuthzEntity(probeID, AuthzEntityPatch{Active: &active})
		_ = s.DeleteAuthzEntity(probeID)
		_, _ = s.AuthzEntityFacets()
		_, _ = s.AuthzEntityChildrenCounts([]string{probeID})
		_, _ = s.AuthzEntityImportLimits()
		_, _ = s.ImportAuthzEntities(raw, true)
		_, _ = s.BulkUpsertAuthzEntities([]json.RawMessage{raw})
		_, _ = s.BulkDeleteAuthzEntities([]string{"a"})
		_, _ = s.BulkSetAuthzEntitiesActive([]string{"a"}, false)

		_, _ = s.ListAuthzPDPs()
		_, _ = s.GetAuthzPDP(probeUUID)
		_, _ = s.AuthzPDPSchemaProblems(probeUUID, opts)
		_, _ = s.AuthzPDPDraftPolicyProblems(probeUUID)
		_, _ = s.CreateAuthzPDP(AuthzPDPCreate{Name: name})
		_ = s.DeleteAuthzPDP(probeUUID)
		_, _ = s.SetAuthzPDPStrict(probeUUID, true)
		_, _ = s.AuthzShardingTags()
		_, _ = s.ListAuthzPDPEndpoints(probeUUID)
		_, _ = s.AddAuthzPDPEndpoint(probeUUID, AuthzEndpointCreate{Path: "/p"})
		_ = s.RemoveAuthzPDPEndpoint(probeUUID, probeUUID)

		_, _ = s.GetAuthzBaseSchema()
		_, _ = s.GetAuthzBaseSchemaParsed()
		_, _ = s.SetAuthzBaseSchema(text)
		_ = s.DeleteAuthzBaseSchema()
		_, _ = s.ValidateAuthzSchema(text)
		_, _ = s.ListAuthzSchemas()
		_, _ = s.AuthzSchemaParsed(probeUUID)
		_, _ = s.CreateAuthzSchema(AuthzSchemaDocument{Name: name, Schema: text, Targets: targets})
		_, _ = s.UpdateAuthzSchema(probeUUID, AuthzSchemaPatch{Name: &name})
		_, _ = s.ReplaceAuthzSchema(probeUUID, AuthzSchemaDocument{Name: name, Schema: text})
		_ = s.DeleteAuthzSchema(probeUUID)
		_, _ = s.AuthzSchemaImpact(AuthzSchemaDocument{Name: name, Schema: text, Targets: targets})
		_, _ = s.AuthzSchemaDeleteImpact(probeUUID)

		_, _ = s.ListScimConnections()
		_, _ = s.GetScimConnection(probeUUID)
		_, _ = s.ScimConnectionCapabilities(probeUUID)
		_, _ = s.ScimConnectionLimits()
		_, _ = s.CreateScimConnection(raw)
		_, _ = s.UpdateScimConnection(probeUUID, map[string]any{"name": name}, "")
		_ = s.DeleteScimConnection(probeUUID)
		_, _ = s.TestScimConnection(raw)
		_, _ = s.DiscoverScim("https://example.com/scim")
		_, _ = s.RefreshScimCapabilities(probeUUID)
		_, _ = s.ScimSyncStatus(probeUUID)
		_, _ = s.StartScimSync(probeUUID, false)
		_ = s.CancelScimSync(probeUUID)
		_, _ = s.PurgeScimSync(probeUUID, "BOTH")
		_, _ = s.ListScimRuns(opts, []string{"c"}, []string{"SUCCESS"})
		_, _ = s.LatestScimRuns()
		_, _ = s.GetScimRun(probeUUID)
	})
}
