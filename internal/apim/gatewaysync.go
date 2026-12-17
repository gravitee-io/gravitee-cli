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

package apim

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gravitee.io/gctl/internal/clierr"
)

// Gateway sync defaults. A gateway reports a heartbeat every 5 s
// (services.heartbeat.delay) and syncs every 5 s (services.sync.delay); the
// management API never says which deployment a gateway runs, so gctl reads
// the heartbeats: a gateway whose heartbeat is at least SyncMargin after
// the deployment was alive for two sync cycles after it.
const (
	DefaultSyncMargin = 10 * time.Second
	DefaultStaleAfter = 30 * time.Second
	DefaultSyncPoll   = 2 * time.Second
)

// Gateway sync states.
const (
	SyncSynced  = "synced"
	SyncWaiting = "waiting"
	SyncStale   = "stale"
)

// GatewaySyncService is what the gateway sync wait reads.
type GatewaySyncService interface {
	InstanceService
	GetAPI(apiID string) (json.RawMessage, error)
}

// GatewaySync is one gateway in a sync report.
type GatewaySync struct {
	ID              string   `json:"id"`
	Hostname        string   `json:"hostname"`
	Tags            []string `json:"tags"`
	LastHeartbeatAt string   `json:"lastHeartbeatAt,omitempty"`
	Status          string   `json:"status"`
}

// SyncReport says whether the running gateways that deploy an API have
// been alive long enough after its deployment to have picked it up.
type SyncReport struct {
	APIID      string        `json:"apiId"`
	DeployedAt string        `json:"deployedAt"`
	Confirmed  bool          `json:"confirmed"`
	Gateways   []GatewaySync `json:"gateways"`
	Reason     string        `json:"reason,omitempty"`
}

// SyncWait waits for the gateways. Zero values take the defaults; Now and
// Sleep are seams for tests.
type SyncWait struct {
	Now        func() time.Time
	Sleep      func(time.Duration)
	Timeout    time.Duration
	Margin     time.Duration
	StaleAfter time.Duration
	Poll       time.Duration
}

func (w SyncWait) withDefaults() SyncWait {
	if w.Now == nil {
		w.Now = time.Now
	}

	if w.Sleep == nil {
		w.Sleep = time.Sleep
	}

	if w.Margin <= 0 {
		w.Margin = DefaultSyncMargin
	}

	if w.StaleAfter <= 0 {
		w.StaleAfter = DefaultStaleAfter
	}

	if w.Poll <= 0 {
		w.Poll = DefaultSyncPoll
	}

	return w
}

// Wait polls the running gateways until every one that deploys the API
// (by its sharding tags) shows a heartbeat at least Margin after
// deployedAt, or until Timeout. It never fails the caller: a read error,
// no gateway, a stale heartbeat or the timeout give an unconfirmed report
// whose Reason says why.
func (w SyncWait) Wait(svc GatewaySyncService, apiID string, deployedAt time.Time) SyncReport {
	w = w.withDefaults()
	rep := SyncReport{APIID: apiID, DeployedAt: deployedAt.UTC().Format(time.RFC3339), Gateways: []GatewaySync{}}

	apiTags, err := apiTagsOf(svc, apiID)
	if err != nil {
		rep.Reason = "the API could not be read: " + clierr.Sanitize(err.Error())

		return rep
	}

	deadline := w.Now().Add(w.Timeout)

	for {
		instances, err := RunningInstances(svc)
		if err != nil {
			rep.Reason = "the gateway instances could not be read: " + clierr.Sanitize(err.Error())

			return rep
		}

		rep.Gateways = SyncStates(instances, apiTags, deployedAt.Add(w.Margin), w.Now(), w.StaleAfter)
		waiting, stale := countStates(rep.Gateways)

		switch {
		case len(rep.Gateways) == 0 && len(apiTags) == 0:
			rep.Reason = "no running gateway deploys this API: it has no sharding tag and every running gateway carries " +
				"tags (only gateways without tags deploy an untagged API; set one with 'gctl apim api set-tags')"

			return rep
		case len(rep.Gateways) == 0:
			rep.Reason = fmt.Sprintf("no running gateway deploys this API (its sharding tags are [%s])",
				clierr.Sanitize(strings.Join(apiTags, ",")))

			return rep
		case waiting == 0 && stale == 0:
			rep.Confirmed = true

			return rep
		case waiting == 0:
			rep.Reason = fmt.Sprintf("%d gateway(s) that deploy this API have a stale heartbeat (none for over %s): "+
				"they may have stopped without deregistering, so whether they serve it is unknown", stale, w.StaleAfter)

			return rep
		}

		if !w.Now().Before(deadline) {
			rep.Reason = fmt.Sprintf("%d gateway(s) showed no heartbeat %s after the deployment within %s "+
				"(a gateway clock behind the management API's also delays it)", waiting, w.Margin, w.Timeout)

			return rep
		}

		w.Sleep(w.Poll)
	}
}

func countStates(gws []GatewaySync) (waiting, stale int) {
	for _, g := range gws {
		switch g.Status {
		case SyncWaiting:
			waiting++
		case SyncStale:
			stale++
		}
	}

	return waiting, stale
}

func apiTagsOf(svc GatewaySyncService, apiID string) ([]string, error) {
	data, err := svc.GetAPI(apiID)
	if err != nil {
		return nil, err
	}

	var api struct {
		Tags []string `json:"tags"`
	}

	if err := json.Unmarshal(data, &api); err != nil {
		return nil, fmt.Errorf("failed to parse the API: %w", err)
	}

	return api.Tags, nil
}

// SyncStates classifies the running instances that deploy an API with
// apiTags: synced when the heartbeat is at or after syncedAt, stale when
// it is older than staleAfter (or unreadable), else waiting.
func SyncStates(instances []map[string]any, apiTags []string, syncedAt, now time.Time, staleAfter time.Duration) []GatewaySync {
	out := []GatewaySync{}

	for _, inst := range instances {
		tags := StringList(inst["tags"])
		if !GatewayServes(tags, apiTags) {
			continue
		}

		g := GatewaySync{ID: str(inst["id"]), Hostname: str(inst["hostname"]), Tags: tags}
		hb, ok := InstanceTime(inst["last_heartbeat_at"])

		switch {
		case !ok || now.Sub(hb) > staleAfter:
			g.Status = SyncStale
		case !hb.Before(syncedAt):
			g.Status = SyncSynced
		default:
			g.Status = SyncWaiting
		}

		if ok {
			g.LastHeartbeatAt = hb.UTC().Format(time.RFC3339)
		}

		out = append(out, g)
	}

	return out
}

// HeartbeatAge is how long ago an instance's last heartbeat was; ok is
// false when the instance reports none.
func HeartbeatAge(inst map[string]any, now time.Time) (time.Duration, bool) {
	hb, ok := InstanceTime(inst["last_heartbeat_at"])
	if !ok {
		return 0, false
	}

	return now.Sub(hb), true
}

// InstanceTime reads a management timestamp: epoch milliseconds (a JSON
// number or a numeric string) or RFC 3339.
func InstanceTime(v any) (time.Time, bool) {
	switch t := v.(type) {
	case float64:
		return time.UnixMilli(int64(t)), true
	case json.Number:
		n, err := t.Int64()

		return time.UnixMilli(n), err == nil
	case string:
		if n, err := strconv.ParseInt(t, 10, 64); err == nil {
			return time.UnixMilli(n), true
		}

		ts, err := time.Parse(time.RFC3339Nano, t)

		return ts, err == nil
	}

	return time.Time{}, false
}

// StringList keeps the non-empty strings of a JSON array.
func StringList(v any) []string {
	items, _ := v.([]any)
	out := make([]string, 0, len(items))

	for _, it := range items {
		if s, ok := it.(string); ok && s != "" {
			out = append(out, s)
		}
	}

	return out
}

func str(v any) string {
	s, _ := v.(string)

	return s
}

// UnknownGatewayTags lists, per gateway, the sharding tags it reports
// that the organization does not define (orgTags holds the keys and ids
// of 'tag list'). An excluded tag (!x) counts by its key.
func UnknownGatewayTags(instances []map[string]any, orgTags []string) map[string][]string {
	known := map[string]bool{}
	for _, t := range orgTags {
		known[t] = true
	}

	out := map[string][]string{}

	for _, inst := range instances {
		for _, t := range StringList(inst["tags"]) {
			key := strings.TrimPrefix(strings.TrimSpace(t), "!")
			if key != "" && !known[key] {
				name := str(inst["hostname"])
				if name == "" {
					name = str(inst["id"])
				}

				out[name] = append(out[name], key)
			}
		}
	}

	return out
}

// OrgTagKeys returns the keys and ids of the organization's sharding tags.
func OrgTagKeys(svc TagLister) ([]string, error) {
	data, err := svc.ListTags()
	if err != nil {
		return nil, err
	}

	var tags []orgTag

	if err := json.Unmarshal(data, &tags); err != nil {
		return nil, fmt.Errorf("failed to parse the tag list: %w", err)
	}

	out := make([]string, 0, 2*len(tags))
	for _, t := range tags {
		out = append(out, t.ID, t.Key)
	}

	return out, nil
}

// DeploymentSyncService is what WaitDeployed reads.
type DeploymentSyncService interface {
	GatewaySyncService
	ListAPIEvents(apiID string, params ListEventsParams) (*PaginatedResponse, error)
}

// LatestDeploymentAt is the time of the API's newest deployment (its
// newest PUBLISH_API event); ok is false when it was never deployed.
func LatestDeploymentAt(svc DeploymentSyncService, apiID string) (time.Time, bool, error) {
	resp, err := svc.ListAPIEvents(apiID, ListEventsParams{Types: []string{EventTypePublishAPI}, Page: 1, PerPage: 5})
	if err != nil {
		return time.Time{}, false, err
	}

	var latest time.Time

	for _, raw := range resp.Data {
		var ev struct {
			CreatedAt any `json:"createdAt"`
		}

		if json.Unmarshal(raw, &ev) != nil {
			continue
		}

		if at, ok := InstanceTime(ev.CreatedAt); ok && at.After(latest) {
			latest = at
		}
	}

	return latest, !latest.IsZero(), nil
}

// WaitDeployed waits for the gateways to sync the API's latest
// deployment (see Wait); an API never deployed, or whose events cannot be
// read, gives an unconfirmed report.
func (w SyncWait) WaitDeployed(svc DeploymentSyncService, apiID string) SyncReport {
	at, ok, err := LatestDeploymentAt(svc, apiID)

	switch {
	case err != nil:
		return SyncReport{APIID: apiID, Gateways: []GatewaySync{},
			Reason: "the deployments could not be read: " + clierr.Sanitize(err.Error())}
	case !ok:
		return SyncReport{APIID: apiID, Gateways: []GatewaySync{}, Reason: "the API has no deployment"}
	}

	return w.Wait(svc, apiID, at)
}

// SyncHint is the stderr hint of an unconfirmed sync report, "" when it is
// confirmed.
func SyncHint(rep SyncReport) string {
	if rep.Confirmed {
		return ""
	}

	id := clierr.Sanitize(rep.APIID)

	return fmt.Sprintf("Hint: gateway pickup of API '%s' not confirmed: %s. Check 'gctl apim gateway list --api %s' "+
		"and 'gctl apim instance list', or call the API through the gateway.", id, rep.Reason, id)
}
