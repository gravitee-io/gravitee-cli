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
	"bytes"
	"encoding/json"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

// DeployableAdminService covers the settings and administration of any AI
// proxy through {AIM}/deployable/{apiId} (wp11-platform).
type DeployableAdminService interface {
	// DeployableSection is GET {AIM}/deployable/{id}/<section>; kind (LLM,
	// MCP, A2A) is sent only for promotion-context, which requires it.
	DeployableSection(id, section, kind string) ([]byte, error)
	// SetDeployableSection is PUT {AIM}/deployable/{id}/<section>.
	SetDeployableSection(id, section string, body any) ([]byte, error)
	// SetDeployableStarted is PATCH {AIM}/deployable/{id} {started}.
	SetDeployableStarted(id string, started bool) ([]byte, error)
	// DeleteDeployable is DELETE {AIM}/deployable/{id}?kind=<kind>.
	DeleteDeployable(id, kind string) error
	// RollbackDeployable is POST …/_rollback {eventId}.
	RollbackDeployable(id, eventID string) ([]byte, error)
	// DeployableEvent is GET {V2}/apis/{id}/events/{eventId} without the
	// event's payload (the whole API definition, as a string).
	DeployableEvent(id, eventID string) ([]byte, error)
	// DeployablePublishEvents is GET {V2}/apis/{id}/events?types=PUBLISH_API
	// (page 1, newest first) without the events' payloads.
	DeployablePublishEvents(id string, perPage int) ([]byte, error)
	// TransferDeployableOwnership is POST …/_transfer-ownership.
	TransferDeployableOwnership(id string, body any) ([]byte, error)
	// RequestDeployment is POST …/deployment-request (a redeploy).
	RequestDeployment(id string) ([]byte, error)
	// DeployableAudit is GET …/audit (AuditPage); each entry's patch, a JSON
	// string, is redacted like a document.
	DeployableAudit(id string, opts ListOpts, from, to int64) (Page, error)
	// DeployableAuditEvents is GET …/audit/events.
	DeployableAuditEvents(id string) ([]byte, error)
	// DeployableLineage is GET …/lineage?from&to (epoch millis).
	DeployableLineage(id string, from, to int64) ([]byte, error)
	// EvaluateDeployableScore is POST …/scoring/_evaluate.
	EvaluateDeployableScore(id string) ([]byte, error)
	// DeployableMembers is GET …/members.
	DeployableMembers(id string) ([]byte, error)
	// AddDeployableMember is POST …/members {userId, roleName}.
	AddDeployableMember(id, userID, role string) ([]byte, error)
	// UpdateDeployableMember is PUT …/members/{memberId} {roleName}.
	UpdateDeployableMember(id, memberID, role string) ([]byte, error)
	// RemoveDeployableMember is DELETE …/members/{memberId}.
	RemoveDeployableMember(id, memberID string) error
	// SetDeployableGroups is PUT …/groups {groupIds}.
	SetDeployableGroups(id string, groupIDs []string) ([]byte, error)
	// DeployableGroupMembers is GET …/groups/members, or
	// …/groups/{groupId}/members when groupID is set.
	DeployableGroupMembers(id, groupID string) ([]byte, error)
	// DeployableRoles is GET {AIM}/deployable/api-roles.
	DeployableRoles() ([]byte, error)
	// DeployableGroups is GET {AIM}/deployable/groups.
	DeployableGroups() ([]byte, error)
	// DeployableMetadata is GET …/metadata (AuditPage).
	DeployableMetadata(id string, opts ListOpts) (Page, error)
	// CreateDeployableMetadata is POST …/metadata.
	CreateDeployableMetadata(id string, body any) ([]byte, error)
	// UpdateDeployableMetadata is PUT …/metadata/{key}.
	UpdateDeployableMetadata(id, key string, body any) ([]byte, error)
	// DeleteDeployableMetadata is DELETE …/metadata/{key}.
	DeleteDeployableMetadata(id, key string) error
	// AddDeployableNotification is POST …/notifications/generic.
	AddDeployableNotification(id string, body any) ([]byte, error)
	// UpdateDeployableNotification is PUT …/notifications/generic/{nid}.
	UpdateDeployableNotification(id, notificationID string, body any) ([]byte, error)
	// RemoveDeployableNotification is DELETE …/notifications/generic/{nid}.
	RemoveDeployableNotification(id, notificationID string) error
	// DeployableAlerts is GET …/alerts (a bare array).
	DeployableAlerts(id string) ([]byte, error)
	// DeployableAlert is GET …/alerts/{alertId}.
	DeployableAlert(id, alertID string) ([]byte, error)
	// CreateDeployableAlert is POST …/alerts.
	CreateDeployableAlert(id string, body any) ([]byte, error)
	// UpdateDeployableAlert is PUT …/alerts/{alertId}.
	UpdateDeployableAlert(id, alertID string, body any) ([]byte, error)
	// DeleteDeployableAlert is DELETE …/alerts/{alertId}.
	DeleteDeployableAlert(id, alertID string) error
	// DeployableAlertEvents is GET …/alerts/{alertId}/events (AuditPage).
	DeployableAlertEvents(id, alertID string, opts ListOpts) (Page, error)
	// DeployableAlertInfo is GET …/alerts/<status|catalog|notifiers>,
	// …/alerts/notifiers/{schemaID}/schema or …/alerts/values/<values>.
	DeployableAlertInfo(id, info, arg string) ([]byte, error)
}

// DeployableGetSections are the sections `deployable get --section` reads,
// mapped to their path below {AIM}/deployable/{id}.
var DeployableGetSections = map[string][]string{
	"general": {"general"}, "properties": {"properties"}, "dynamic-properties": {"properties", "dynamic-provider"},
	"cors": {"cors"}, "failover": {"failover"}, "analytics": {"analytics"}, "response-templates": {"response-templates"},
	"resources": {"resources"}, "declared-resources": {"declared-resources"},
	"subscription-settings": {"subscription-settings"}, "notifications": {"notifications"}, "scoring": {"scoring"},
	"promotion-context": {"promotion-context"},
}

// DeployableSetSections are the sections `deployable set --section` writes.
var DeployableSetSections = map[string][]string{
	"general": {"general"}, "properties": {"properties"}, "dynamic-properties": {"properties", "dynamic-provider"},
	"cors": {"cors"}, "failover": {"failover"}, "analytics": {"analytics"}, "response-templates": {"response-templates"},
	"resources": {"resources"}, "subscription-settings": {"subscription-settings"}, "notifications": {"notifications"},
}

// SortedSections returns the section names of m in order.
func SortedSections(m map[string][]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}

	sort.Strings(out)

	return out
}

// Alert info values accepted by DeployableAlertInfo.
var alertInfo = map[string]bool{"status": true, "catalog": true, "notifiers": true, "schema": true, "values": true}

// AlertValues are the `--values` choices of `deployable alert info`.
var AlertValues = []string{"plans", "subscribers", "tenants"}

func (s *service) dep(id string) *client.PathBuilder {
	return s.aim().Lit("deployable").ID(id)
}

func sectionPath(m map[string][]string, section string) ([]string, error) {
	segs, ok := m[section]
	if !ok {
		return nil, clierr.Usage("unknown section %q", clierr.Sanitize(section))
	}

	return segs, nil
}

// DeployableSection implements DeployableAdminService.
func (s *service) DeployableSection(id, section, kind string) ([]byte, error) {
	segs, err := sectionPath(DeployableGetSections, section)
	if err != nil {
		return nil, err
	}

	b := s.dep(id).Lit(segs...)
	if section == "promotion-context" {
		b = b.Query("kind", kind)
	}

	return s.get(b.Build())
}

// SetDeployableSection implements DeployableAdminService.
func (s *service) SetDeployableSection(id, section string, body any) ([]byte, error) {
	segs, err := sectionPath(DeployableSetSections, section)
	if err != nil {
		return nil, err
	}

	path, err := s.dep(id).Lit(segs...).Build()

	return s.put(path, err, body)
}

// SetDeployableStarted implements DeployableAdminService.
func (s *service) SetDeployableStarted(id string, started bool) ([]byte, error) {
	path, err := s.dep(id).Build()

	return s.patch(path, err, map[string]bool{"started": started})
}

// DeleteDeployable implements DeployableAdminService.
func (s *service) DeleteDeployable(id, kind string) error {
	if kind != "LLM" && kind != "MCP" && kind != "A2A" {
		return clierr.Usage("unknown proxy kind %q", clierr.Sanitize(kind))
	}

	return s.del(s.dep(id).Query("kind", kind).Build())
}

// RollbackDeployable implements DeployableAdminService.
func (s *service) RollbackDeployable(id, eventID string) ([]byte, error) {
	path, err := s.dep(id).Lit("_rollback").Build()

	return s.post(path, err, map[string]string{"eventId": eventID})
}

// DeployableEvent implements DeployableAdminService.
func (s *service) DeployableEvent(id, eventID string) ([]byte, error) {
	return dropPayloads(s.get(s.v2().Lit("apis").ID(id).Lit("events").ID(eventID).Build()))
}

// DeployablePublishEvents implements DeployableAdminService.
func (s *service) DeployablePublishEvents(id string, perPage int) ([]byte, error) {
	return dropPayloads(s.get(s.v2().Lit("apis").ID(id).Lit("events").
		Query("types", "PUBLISH_API").Query("page", "1").Query("perPage", strconv.Itoa(perPage)).Build()))
}

// dropPayloads removes the "payload" of an event, or of each event of a
// {data:[…]} page: it is a whole API definition carried as a string, which
// the document redaction does not look into.
func dropPayloads(body []byte, err error) ([]byte, error) {
	if err != nil {
		return nil, err
	}

	var doc map[string]any
	if json.Unmarshal(body, &doc) != nil {
		return nil, clierr.Invalid("failed to parse the server response")
	}

	delete(doc, "payload")

	if data, ok := doc["data"].([]any); ok {
		for _, e := range data {
			if m, ok := e.(map[string]any); ok {
				delete(m, "payload")
			}
		}
	}

	return json.Marshal(doc)
}

// TransferDeployableOwnership implements DeployableAdminService.
func (s *service) TransferDeployableOwnership(id string, body any) ([]byte, error) {
	path, err := s.dep(id).Lit("_transfer-ownership").Build()

	return s.post(path, err, body)
}

// RequestDeployment implements DeployableAdminService.
func (s *service) RequestDeployment(id string) ([]byte, error) {
	path, err := s.dep(id).Lit("deployment-request").Build()

	return s.post(path, err, nil)
}

// DeployableAudit implements DeployableAdminService.
func (s *service) DeployableAudit(id string, opts ListOpts, from, to int64) (Page, error) {
	extra := url.Values{}
	if from > 0 {
		extra.Set("from", strconv.FormatInt(from, 10))
	}

	if to > 0 {
		extra.Set("to", strconv.FormatInt(to, 10))
	}

	page, err := s.list(s.dep(id).Lit("audit"), AuditPage{}, opts, extra)
	if err != nil {
		return Page{}, err
	}

	for i, item := range page.Items {
		page.Items[i] = redactPatch(item)
	}

	return page, nil
}

// redactPatch redacts the JSON documents an audit entry carries as strings
// ("patch" and any other embedded document), which the generic walk cannot
// see into.
func redactPatch(item json.RawMessage) json.RawMessage {
	out, err := redactEmbedded(item)
	if err != nil {
		return item
	}

	return out
}

// redactEmbedded redacts every string value of a redacted document that is
// itself a JSON object or array (audit patches, alert notifier
// configurations): it is parsed, redacted like a document and re-encoded.
// A "patch" string that does not parse is replaced by the mask: it may hold
// anything.
func redactEmbedded(data []byte) ([]byte, error) {
	var doc any

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	if err := dec.Decode(&doc); err != nil {
		return data, nil //nolint:nilerr // not a JSON document: nothing embedded to redact
	}

	return redact.Marshal(walkEmbedded(doc, ""))
}

// maskPatchOp masks the value of a JSON Patch operation ({op, path, value})
// whose path names a secret field in any segment: the generic rules see
// only the key "value" and cannot link it to the path (WP11-SEC-05).
func maskPatchOp(n map[string]any) {
	op, _ := n["op"].(string)
	p, _ := n["path"].(string)

	if _, has := n["value"]; !has || op == "" || p == "" {
		return
	}

	for _, seg := range strings.Split(p, "/") {
		seg = strings.NewReplacer("~1", "/", "~0", "~").Replace(seg)
		if seg != "" && (redact.IsSecretKey(seg) || redact.IsSecretName(seg)) {
			if v, ok := n["value"].(string); ok && redact.IsReference(v) {
				return
			}

			n["value"] = redact.Mask

			return
		}
	}
}

func walkEmbedded(v any, key string) any {
	switch n := v.(type) {
	case map[string]any:
		maskPatchOp(n)

		for k, c := range n {
			n[k] = walkEmbedded(c, k)
		}
	case []any:
		for i, c := range n {
			n[i] = walkEmbedded(c, key)
		}
	case string:
		t := strings.TrimSpace(n)
		isDoc := strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[")

		switch {
		case isDoc && json.Valid([]byte(t)):
			var inner any

			dec := json.NewDecoder(strings.NewReader(t))
			dec.UseNumber()

			if err := dec.Decode(&inner); err == nil {
				if red, err := redact.Marshal(walkEmbedded(inner, key)); err == nil {
					return string(red)
				}
			}

			return redact.Mask
		case key == "patch" && n != "":
			return redact.Mask
		}
	}

	return v
}

// DeployableAuditEvents implements DeployableAdminService.
func (s *service) DeployableAuditEvents(id string) ([]byte, error) {
	return s.get(s.dep(id).Lit("audit", "events").Build())
}

// DeployableLineage implements DeployableAdminService.
func (s *service) DeployableLineage(id string, from, to int64) ([]byte, error) {
	return s.get(s.dep(id).Lit("lineage").
		Query("from", strconv.FormatInt(from, 10)).Query("to", strconv.FormatInt(to, 10)).Build())
}

// EvaluateDeployableScore implements DeployableAdminService.
func (s *service) EvaluateDeployableScore(id string) ([]byte, error) {
	path, err := s.dep(id).Lit("scoring", "_evaluate").Build()

	return s.post(path, err, nil)
}

// DeployableMembers implements DeployableAdminService.
func (s *service) DeployableMembers(id string) ([]byte, error) {
	return s.get(s.dep(id).Lit("members").Build())
}

// AddDeployableMember implements DeployableAdminService.
func (s *service) AddDeployableMember(id, userID, role string) ([]byte, error) {
	path, err := s.dep(id).Lit("members").Build()

	return s.post(path, err, map[string]string{"userId": userID, "roleName": role})
}

// UpdateDeployableMember implements DeployableAdminService.
func (s *service) UpdateDeployableMember(id, memberID, role string) ([]byte, error) {
	path, err := s.dep(id).Lit("members").ID(memberID).Build()

	return s.put(path, err, map[string]string{"roleName": role})
}

// RemoveDeployableMember implements DeployableAdminService.
func (s *service) RemoveDeployableMember(id, memberID string) error {
	return s.del(s.dep(id).Lit("members").ID(memberID).Build())
}

// SetDeployableGroups implements DeployableAdminService.
func (s *service) SetDeployableGroups(id string, groupIDs []string) ([]byte, error) {
	if groupIDs == nil {
		groupIDs = []string{}
	}

	path, err := s.dep(id).Lit("groups").Build()

	return s.put(path, err, map[string][]string{"groupIds": groupIDs})
}

// DeployableGroupMembers implements DeployableAdminService.
func (s *service) DeployableGroupMembers(id, groupID string) ([]byte, error) {
	if groupID != "" {
		return s.get(s.dep(id).Lit("groups").ID(groupID).Lit("members").Build())
	}

	return s.get(s.dep(id).Lit("groups", "members").Build())
}

// DeployableRoles implements DeployableAdminService.
func (s *service) DeployableRoles() ([]byte, error) {
	return s.get(s.aim().Lit("deployable", "api-roles").Build())
}

// DeployableGroups implements DeployableAdminService.
func (s *service) DeployableGroups() ([]byte, error) {
	return s.get(s.aim().Lit("deployable", "groups").Build())
}

// DeployableMetadata implements DeployableAdminService.
func (s *service) DeployableMetadata(id string, opts ListOpts) (Page, error) {
	return s.list(s.dep(id).Lit("metadata"), AuditPage{}, opts, url.Values{})
}

// CreateDeployableMetadata implements DeployableAdminService.
func (s *service) CreateDeployableMetadata(id string, body any) ([]byte, error) {
	path, err := s.dep(id).Lit("metadata").Build()

	return s.post(path, err, body)
}

// UpdateDeployableMetadata implements DeployableAdminService.
func (s *service) UpdateDeployableMetadata(id, key string, body any) ([]byte, error) {
	path, err := s.dep(id).Lit("metadata").ID(key).Build()

	return s.put(path, err, body)
}

// DeleteDeployableMetadata implements DeployableAdminService.
func (s *service) DeleteDeployableMetadata(id, key string) error {
	return s.del(s.dep(id).Lit("metadata").ID(key).Build())
}

// AddDeployableNotification implements DeployableAdminService.
func (s *service) AddDeployableNotification(id string, body any) ([]byte, error) {
	path, err := s.dep(id).Lit("notifications", "generic").Build()

	return s.post(path, err, body)
}

// UpdateDeployableNotification implements DeployableAdminService.
func (s *service) UpdateDeployableNotification(id, notificationID string, body any) ([]byte, error) {
	path, err := s.dep(id).Lit("notifications", "generic").ID(notificationID).Build()

	return s.put(path, err, body)
}

// RemoveDeployableNotification implements DeployableAdminService.
func (s *service) RemoveDeployableNotification(id, notificationID string) error {
	return s.del(s.dep(id).Lit("notifications", "generic").ID(notificationID).Build())
}

// DeployableAlerts implements DeployableAdminService. Notifier
// configurations are JSON strings: they are redacted as documents.
func (s *service) DeployableAlerts(id string) ([]byte, error) {
	data, err := s.get(s.dep(id).Lit("alerts").Build())
	if err != nil {
		return nil, err
	}

	return redactEmbedded(data)
}

// DeployableAlert implements DeployableAdminService.
func (s *service) DeployableAlert(id, alertID string) ([]byte, error) {
	data, err := s.get(s.dep(id).Lit("alerts").ID(alertID).Build())
	if err != nil {
		return nil, err
	}

	return redactEmbedded(data)
}

// CreateDeployableAlert implements DeployableAdminService.
func (s *service) CreateDeployableAlert(id string, body any) ([]byte, error) {
	path, err := s.dep(id).Lit("alerts").Build()

	return s.post(path, err, body)
}

// UpdateDeployableAlert implements DeployableAdminService.
func (s *service) UpdateDeployableAlert(id, alertID string, body any) ([]byte, error) {
	path, err := s.dep(id).Lit("alerts").ID(alertID).Build()

	return s.put(path, err, body)
}

// DeleteDeployableAlert implements DeployableAdminService.
func (s *service) DeleteDeployableAlert(id, alertID string) error {
	return s.del(s.dep(id).Lit("alerts").ID(alertID).Build())
}

// DeployableAlertEvents implements DeployableAdminService.
func (s *service) DeployableAlertEvents(id, alertID string, opts ListOpts) (Page, error) {
	return s.list(s.dep(id).Lit("alerts").ID(alertID).Lit("events"), AuditPage{}, opts, url.Values{})
}

// DeployableAlertInfo implements DeployableAdminService.
func (s *service) DeployableAlertInfo(id, info, arg string) ([]byte, error) {
	if !alertInfo[info] {
		return nil, clierr.Usage("unknown alert information %q", clierr.Sanitize(info))
	}

	b := s.dep(id).Lit("alerts")

	switch info {
	case "schema":
		b = b.Lit("notifiers").ID(arg).Lit("schema")
	case "values":
		if !validAlertValue(arg) {
			return nil, clierr.Usage("unknown alert values %q", clierr.Sanitize(arg)).WithHint("use plans, subscribers or tenants")
		}

		b = b.Lit("values", arg)
	default:
		b = b.Lit(info)
	}

	return s.get(b.Build())
}

func validAlertValue(v string) bool {
	for _, a := range AlertValues {
		if a == v {
			return true
		}
	}

	return false
}
