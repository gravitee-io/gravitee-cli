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

package kit

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// APIDefSections are the sections of a V4 API definition that MCP and A2A
// proxies write through management v2 (AIM has no route for them).
var APIDefSections = []string{"flows", "analytics"}

// APIDefPath is the display path of the management v2 API definition.
func APIDefPath(id string) string { return "{V2}/apis/" + id }

// apiDef holds the definition and entity tag of the last read, so the write
// sends the rest of the definition back as read, with If-Match.
type apiDef struct {
	doc  map[string]any
	etag string
}

func (d *apiDef) read(f *factory.Factory, id string) ([]byte, error) {
	raw, etag, err := f.APIM().GetAPIWithETag(id)
	if err != nil {
		return nil, err
	}

	doc, err := Object(raw)
	if err != nil {
		return nil, err
	}

	d.doc, d.etag = doc, etag

	return raw, nil
}

// put lays the section keys over the definition last read and sends it
// back with If-Match: a 412 (another writer changed the API since) is exit 6.
func (d *apiDef) put(f *factory.Factory, id string, keys map[string]any) ([]byte, error) {
	if d.doc == nil {
		return nil, errors.New("the API definition was not read before the write")
	}

	for k, v := range keys {
		d.doc[k] = v
	}

	body, err := json.Marshal(d.doc)
	if err != nil {
		return nil, fmt.Errorf("failed to encode the API: %w", err)
	}

	out, err := f.APIM().UpdateAPIIfMatch(id, body, d.etag)
	if err != nil {
		var apiErr *client.APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusPreconditionFailed {
			return nil, clierr.Conflict("API %q was changed since gctl read it; nothing was written", clierr.Sanitize(id)).
				WithHint("run the command again: it reads the current definition")
		}

		return nil, err
	}

	return out, nil
}

// APIDefSection is a `set --section flows|analytics` section on the
// management v2 definition of an API (MCP proxy, MCP studio, A2A proxy).
// The PUT sends the definition back as read, with the section replaced
// and If-Match set to the entity tag of the read.
func APIDefSection(f *factory.Factory, id, name string) (Section, error) {
	def := &apiDef{}
	sec := Section{Name: name, BaseTier: cmdmeta.TierWrite, Path: APIDefPath(id),
		ServerKeys: map[string]bool{"id": true},
		Read:       func() ([]byte, error) { return def.read(f, id) }}

	switch name {
	case "flows":
		sec.Project = ProjectV4Flows
		sec.Normalize = NormalizeV4Flows
		sec.Complete = CompleteV4Flows
		sec.Escalate = EscalateV4Flows
		sec.Write = func(b any) ([]byte, error) {
			m, _ := b.(map[string]any)

			return def.put(f, id, map[string]any{"flows": m["flows"], "flowExecution": m["flowExecution"]})
		}
	case "analytics":
		sec.Project = projectAnalytics
		sec.Normalize = normalizeAnalytics
		sec.Escalate = EscalateAnalytics
		sec.Write = func(b any) ([]byte, error) { return def.put(f, id, map[string]any{"analytics": b}) }
	default:
		return sec, clierr.Usage("--section must be one of flows, analytics")
	}

	return sec, nil
}

// APIDefRead returns one section of the management v2 definition, in the
// shape `set --section` takes.
func APIDefRead(f *factory.Factory, id, name string) (any, error) {
	sec, err := APIDefSection(f, id, name)
	if err != nil {
		return nil, err
	}

	_, projected, err := readSection(sec)

	return projected, err
}

// ProjectV4Flows maps a V4 definition (or a {flows, flowExecution} body)
// onto the flows section: {flows, flowExecution}.
func ProjectV4Flows(v any) (any, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, clierr.Usage("the flows body must be a JSON object or a list of flows")
	}

	flows := m["flows"]
	if flows == nil {
		flows = []any{}
	}

	return map[string]any{"flows": flows, "flowExecution": m["flowExecution"]}, nil
}

// NormalizeV4Flows accepts {flows, flowExecution?} (the get --section
// shape), the same with commonFlows (the llm-proxy shape), or a bare list
// of flows. Plan flows are refused: they are not part of the API
// definition. Each flow and step without "enabled" gets the server default
// (true), so a body equal to the stored section is a no-op.
func NormalizeV4Flows(v any) (any, error) {
	if l, ok := v.([]any); ok {
		v = map[string]any{"flows": l}
	}

	m, ok := v.(map[string]any)
	if !ok {
		return nil, clierr.Usage("the flows body must be a JSON object or a list of flows")
	}

	if _, has := m["plans"]; has {
		return nil, clierr.Usage("a flows body cannot carry plans: plan flows are not part of the API definition").
			WithHint("drop the plans key; change a plan's flows with 'gctl apim plan update'")
	}

	flows, has := m["flows"]
	if !has {
		flows = m["commonFlows"]
	}

	if flows == nil {
		flows = []any{}
	}

	list, ok := flows.([]any)
	if !ok {
		return nil, clierr.Usage("flows must be a list")
	}

	for i, fl := range list {
		fm, isMap := fl.(map[string]any)
		if !isMap {
			return nil, clierr.Usage("flow #%d is not an object", i)
		}

		defaultEnabled(fm)

		for _, phase := range flowPhases {
			for _, s := range asSlice(fm[phase]) {
				if st, isStep := s.(map[string]any); isStep {
					defaultEnabled(st)
				}
			}
		}
	}

	return map[string]any{"flows": list, "flowExecution": m["flowExecution"]}, nil
}

// flowPhases are the step lists of a V4 flow.
var flowPhases = []string{"request", "response", "subscribe", "publish", "connect", "entrypointConnect", "interact"}

func defaultEnabled(m map[string]any) {
	if _, ok := m["enabled"]; !ok {
		m["enabled"] = true
	}
}

// CompleteV4Flows keeps the stored flowExecution when the body has none.
func CompleteV4Flows(before, want any) any {
	w, _ := want.(map[string]any)
	b, _ := before.(map[string]any)

	if w != nil && w["flowExecution"] == nil && b["flowExecution"] != nil {
		w["flowExecution"] = b["flowExecution"]
	}

	return want
}

// EscalateV4Flows is dangerous when an enabled policy step (an authz PEP
// included) is removed, disabled or changed, or its flow's selectors or
// condition change; when any policy step is added, enabled or changed (a
// step that can send request data to another host, run a script or set
// identity attributes says so); and when the flow execution mode changes.
// This matches 'ai apply', where any flows change of an API is dangerous.
func EscalateV4Flows(before, after any) []string {
	b, _ := before.(map[string]any)
	a, _ := after.(map[string]any)

	bs, as := Steps(b["flows"]), Steps(a["flows"])
	reasons := append(RemovedSteps(bs, as), AddedSteps(bs, as)...)

	if a["flowExecution"] != nil && !Equal(Prune(a["flowExecution"]), Prune(b["flowExecution"])) {
		reasons = append(reasons, "the flow execution mode changes (it decides which flows run)")
	}

	return reasons
}

func projectAnalytics(v any) (any, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, clierr.Usage("the analytics body must be a JSON object")
	}

	a, _ := m["analytics"].(map[string]any)
	if a == nil {
		a = map[string]any{}
	}

	return a, nil
}

// normalizeAnalytics accepts the analytics object, or an object that holds
// it under "analytics" (a whole definition).
func normalizeAnalytics(v any) (any, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, clierr.Usage("the analytics body must be a JSON object")
	}

	if inner, has := m["analytics"].(map[string]any); has {
		m = inner
	}

	// The server stores every logging switch, false included: fill the
	// switches a body leaves out with false, so a re-run is a no-op.
	if logging, has := m["logging"].(map[string]any); has {
		for key, switches := range loggingSwitches {
			sub, _ := logging[key].(map[string]any)
			if sub == nil {
				sub = map[string]any{}
				logging[key] = sub
			}

			for _, k := range switches {
				if _, set := sub[k]; !set {
					sub[k] = false
				}
			}
		}
	}

	return m, nil
}

// loggingSwitches are the boolean switches of analytics.logging.
var loggingSwitches = map[string][]string{
	"content": contentKeys,
	"mode":    {"entrypoint", "endpoint"},
	"phase":   {"request", "response"},
}

// contentKeys are the logging switches that write headers or bodies (which
// can hold credentials and personal data) to the logs.
var contentKeys = []string{"headers", "messageHeaders", "payload", "messagePayload", "messageMetadata"}

// EscalateAnalytics is dangerous when analytics are turned off (no request
// metrics or logs) or when logging starts to record headers or payloads.
func EscalateAnalytics(before, after any) []string {
	b, _ := before.(map[string]any)
	a, _ := after.(map[string]any)

	var reasons []string

	if b["enabled"] != false && a["enabled"] == false {
		reasons = append(reasons, "analytics are turned off: the API records no request metrics or logs")
	}

	bc := nested(b, "logging", "content")
	ac := nested(a, "logging", "content")

	for _, k := range contentKeys {
		if ac[k] == true && bc[k] != true {
			reasons = append(reasons, "logging now records "+k+" (they can hold credentials and personal data)")
		}
	}

	return reasons
}

func nested(m map[string]any, keys ...string) map[string]any {
	cur := m

	for _, k := range keys {
		next, _ := cur[k].(map[string]any)
		if next == nil {
			return map[string]any{}
		}

		cur = next
	}

	return cur
}

// APIDefSet holds what RunAPIDefSet needs besides the section.
type APIDefSet struct {
	// Kind is the plan item kind ("McpProxy", "A2AProxy").
	Kind string
	// Deploy deploys the API and returns the observed state.
	Deploy func() (string, error)
	// Notes are added to the plan.
	Notes    []string
	NoDeploy bool
}

// RunAPIDefSet plans and runs `set --section flows|analytics` on the
// management v2 definition: a body equal to the stored section makes no
// PUT; the plan is dangerous when Escalate finds a reason; the read-back
// must hold the request. The API is deployed afterwards only when it was
// DEPLOYED before the change (so no earlier pending change is published
// with it), unless NoDeploy.
func RunAPIDefSet(f *factory.Factory, cmd *cobra.Command, opts aicmd.ConfirmOpts, id string, sec Section, body any, o APIDefSet) error {
	pre, err := f.AI().DeploymentState(id)
	if err != nil {
		return err
	}

	deployAfter := !o.NoDeploy && pre == "DEPLOYED"
	sec.Notes = append(sec.Notes, o.Notes...)
	sec.Notes = append(sec.Notes, "deploymentState before the change: "+pre)

	var extra []aicmd.PlanItem

	switch {
	case deployAfter:
		extra = append(extra, Mutation("deploy", "POST", "{V2}/apis/"+id+"/deployments", o.Kind, id,
			"deploy when the change leaves the API NEED_REDEPLOY", nil))
	case !o.NoDeploy:
		sec.Notes = append(sec.Notes, "not deployed afterwards: the API was "+pre+" before this change, and a deploy "+
			"would also publish the earlier pending change; review it, then deploy it")
	}

	return RunSet(f, cmd, opts, id, sec, body, extra, func(fields map[string]any) error {
		state, err := f.AI().DeploymentState(id)
		if err != nil {
			return err
		}

		if state == "NEED_REDEPLOY" && deployAfter {
			if state, err = o.Deploy(); err != nil {
				return err
			}
		}

		fields["deploymentState"] = state

		return nil
	})
}
