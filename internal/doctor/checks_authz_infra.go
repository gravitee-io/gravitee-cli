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

package doctor

import (
	"encoding/json"
	"strings"
	"time"
)

// healthyPDPStatus are the PDP statuses AI-AUTHZ-001 accepts. PUBLISHED is
// the value seen on 4.14.3; the others are accepted for forward
// compatibility until WP2's S5 pins the vocabulary.
var healthyPDPStatus = map[string]bool{"PUBLISHED": true, "ACTIVE": true, "HEALTHY": true, "UP": true, "RUNNING": true}

// failedSyncStatus are the principal-sync statuses AI-AUTHZ-002 fails on.
var failedSyncStatus = map[string]bool{"FAILED": true, "FAILURE": true, "ERROR": true}

func init() {
	register(Check{
		ID: "AI-AUTHZ-001", Severity: SeverityError, Title: "A healthy PDP exists", Requires: []string{"authz"},
		Description: "At least one PDP exists (GET {AUTHZ}/pdps); a PDP whose status is not healthy is a warning. " +
			"A running gateway whose loaded plugins (GET {V1ENV}/instances/{id}) lack the Gamma PDP service " +
			"(" + pdpServicePlugin + ") is a warning: Gamma is not enabled on it (gravitee_gamma_enabled=true), so " +
			"its PDP never syncs policies and every decision is NOT_APPLICABLE. The management API does not expose " +
			"the generation a gateway's PDP has committed; the gateway log does (AuthzPdpEngine commit).",
		Run: checkPDPs,
	})
	register(Check{
		ID: "AI-AUTHZ-002", Severity: SeverityWarning, Title: "Principal sync recent and successful", Requires: []string{"authz"},
		Description: "The last principal sync (GET {AUTHZ}/users/sync) did not fail and completed within --sync-max-age.",
		Run:         checkSync,
	})
}

func checkPDPs(e *Env) []Finding {
	c, _ := Lookup("AI-AUTHZ-001")

	if e.ext == nil {
		return []Finding{skip(c, "the service cannot read PDPs")}
	}

	data, err := e.ext.DoctorPDPs()
	if err != nil {
		return []Finding{e.skipErr(c, err)}
	}

	var pdps []struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Status string `json:"status"`
	}

	if err := json.Unmarshal(data, &pdps); err != nil {
		return []Finding{skip(c, "the PDP list is not the expected array")}
	}

	if len(pdps) == 0 {
		return []Finding{fail(c, c.Severity, "no PDP exists: authorization decisions cannot be made, and a deployed policy is not enforced",
			&Resource{Kind: "Pdp"}, map[string]any{"pdps.count": 0}, nil, pdpCreateRemediation)}
	}

	out := gatewaysWithoutPDP(e, c)

	for _, p := range pdps {
		if !healthyPDPStatus[strings.ToUpper(p.Status)] {
			out = append(out, fail(c, SeverityWarning, "a PDP is not in a healthy status",
				&Resource{Kind: "Pdp", ID: p.ID, Name: p.Name}, map[string]any{"pdps[].status.healthy": false},
				[]string{"gctl", "ai", "authz", "pdp", "list"}, []string{"gctl", "ai", "authz", "pdp", "get", "{id}"}, p.ID))
		}
	}

	if len(out) == 0 {
		return []Finding{pass(c, plural(len(pdps), "PDP is", "PDPs are")+" healthy")}
	}

	return out
}

// pdpServicePlugin is the gateway plugin that runs the Gamma PDP; a gateway
// with Gamma enabled loads it (seen on 4.14.3).
const pdpServicePlugin = "service-authz-pdp"

// pdpCreateRemediation creates a PDP for the default target, the one
// `ai authz policy create --target default` uses (FB-35).
var pdpCreateRemediation = []string{"gctl", "ai", "authz", "pdp", "create", "--name", "default", "--target-pdp-id", "default"}

// gatewaysWithoutPDP returns one warning per running gateway whose plugin
// list is known and lacks the PDP service. Unreadable instances give no
// finding: this part is best effort.
func gatewaysWithoutPDP(e *Env, c Check) []Finding {
	if e.ext == nil {
		return nil
	}

	data, err := e.ext.DoctorGatewayInstances()
	if err != nil {
		return nil
	}

	var page struct {
		Content []struct {
			Event    string `json:"event"`
			ID       string `json:"id"`
			Hostname string `json:"hostname"`
			State    string `json:"state"`
		} `json:"content"`
	}

	if json.Unmarshal(data, &page) != nil {
		return nil
	}

	var out []Finding

	for _, i := range page.Content {
		if i.State != "STARTED" || i.Event == "" {
			continue
		}

		detail, err := e.ext.DoctorGatewayInstance(i.Event)
		if err != nil {
			continue
		}

		var d struct {
			Plugins []struct {
				ID string `json:"id"`
			} `json:"plugins"`
		}

		if json.Unmarshal(detail, &d) != nil || len(d.Plugins) == 0 {
			continue
		}

		if !hasPlugin(d.Plugins, pdpServicePlugin) {
			out = append(out, fail(c, SeverityWarning, "this gateway does not run the Gamma PDP ("+pdpServicePlugin+
				" not loaded): Gamma is not enabled on it, so FGA decisions there are NOT_APPLICABLE (default deny); set "+
				"gravitee_gamma_enabled=true on the gateway and restart it",
				&Resource{Kind: "Gateway", ID: i.ID, Name: i.Hostname}, map[string]any{"gateway.plugins." + pdpServicePlugin: false},
				nil, []string{"gctl", "apim", "instance", "get", "{id}"}, i.Event))
		}
	}

	return out
}

func hasPlugin(plugins []struct {
	ID string `json:"id"`
}, id string,
) bool {
	for _, p := range plugins {
		if p.ID == id {
			return true
		}
	}

	return false
}

func checkSync(e *Env) []Finding {
	c, _ := Lookup("AI-AUTHZ-002")

	if e.ext == nil {
		return []Finding{skip(c, "the service cannot read the principal sync")}
	}

	data, err := e.ext.DoctorUsersSync()
	if err != nil {
		return []Finding{e.skipErr(c, err)}
	}

	var s struct {
		CompletedAt any    `json:"completedAt"`
		Status      string `json:"status"`
	}

	if err := json.Unmarshal(data, &s); err != nil || s.Status == "" {
		return []Finding{skip(c, "no principal sync has run")}
	}

	remediation := []string{"gctl", "ai", "authz", "principals", "sync"}
	res := &Resource{Kind: "PrincipalSync"}

	if failedSyncStatus[strings.ToUpper(s.Status)] {
		return []Finding{fail(c, c.Severity, "the last principal sync failed: GAPL policies see stale users and groups",
			res, map[string]any{"users.sync.status.failed": true}, nil, remediation)}
	}

	if at, ok := parseInstant(s.CompletedAt); ok && e.opts.Now().Sub(at) > e.opts.SyncMaxAge {
		return []Finding{fail(c, c.Severity, "the last principal sync is older than --sync-max-age: GAPL policies may see stale users and groups",
			res, map[string]any{"users.sync.completedAt.stale": true}, nil, remediation)}
	}

	return []Finding{pass(c, "the last principal sync succeeded and is recent")}
}

// parseInstant reads epoch seconds or milliseconds (a number) or RFC 3339.
func parseInstant(v any) (time.Time, bool) {
	switch n := v.(type) {
	case float64:
		if n > 1e12 {
			return time.UnixMilli(int64(n)), true
		}

		return time.Unix(int64(n), 0), true
	case string:
		t, err := time.Parse(time.RFC3339, n)

		return t, err == nil
	}

	return time.Time{}, false
}
