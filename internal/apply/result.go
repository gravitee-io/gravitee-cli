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

package apply

import (
	"encoding/json"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/automation"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/redact"
)

// Item actions.
const (
	ActionCreate = "create"
	ActionUpdate = "update"
	ActionNoop   = "noop"
	ActionDelete = "delete"
	ActionAbsent = "absent"
)

// Item statuses.
const (
	StatusPlanned = "planned"
	StatusApplied = "applied"
	StatusFailed  = "failed"
	StatusSkipped = "skipped"
)

// Reconcile modes of an item.
const (
	ReconcileServer = "server" // Automation API upsert by hrid
	ReconcileClient = "client" // gctl read → compare → imperative write
)

// Item is one document's line in an ApplyResult.
type Item struct {
	err     error
	doc     *Doc
	body    map[string]any
	current map[string]any
	Kind    string `json:"kind"`
	Hrid    string `json:"hrid"`
	// Name is the manifest's display name, when it has one.
	Name   string `json:"name,omitempty"`
	Parent string `json:"parent,omitempty"`
	Source string `json:"source"`
	Action string `json:"action"`
	Status string `json:"status"`
	// Reconcile is "server" (Automation) or "client" (not
	// atomic, no server dry run).
	Reconcile   string   `json:"reconcile"`
	Leaf        string   `json:"leaf,omitempty"`
	Tier        string   `json:"tier"`
	TierReasons []string `json:"tierReasons"`
	// SecurityRelevant marks an item that grants access.
	SecurityRelevant bool                `json:"securityRelevant"`
	ID               string              `json:"id,omitempty"`
	Diff             []Change            `json:"diff"`
	Findings         automation.Findings `json:"findings"`
	Lint             []Finding           `json:"lint"`
	PendingRefs      []string            `json:"pendingRefs"`
	// Unmanaged are the fields the server holds that the manifest omits:
	// apply leaves them unless --prune-fields resets them.
	Unmanaged []string `json:"unmanaged,omitempty"`
	// Pruned are the fields --prune-fields resets.
	Pruned []string `json:"pruned,omitempty"`
	Error  string   `json:"error,omitempty"`
}

// Summary counts items by action and outcome.
type Summary struct {
	Create int `json:"create"`
	Update int `json:"update"`
	Noop   int `json:"noop"`
	Delete int `json:"delete"`
	Absent int `json:"absent"`
	Failed int `json:"failed"`
	Severe int `json:"severe"`
	// Blocked counts the items with a client lint error.
	Blocked int `json:"blocked"`
}

// Result is the ApplyResult envelope of apply, diff and delete.
type Result struct {
	APIVersion   string       `json:"apiVersion"`
	Kind         string       `json:"kind"`
	Command      string       `json:"command"`
	Tier         string       `json:"tier"`
	DryRun       bool         `json:"dryRun"`
	ServerDryRun bool         `json:"serverDryRun"`
	Target       aicmd.Target `json:"target"`
	Summary      Summary      `json:"summary"`
	Items        []*Item      `json:"items"`
	Warnings     []Finding    `json:"warnings"`
	Notes        []string     `json:"notes"`
	Plan         *aicmd.Plan  `json:"plan,omitempty"`
	InvocationID string       `json:"invocationId"`
	// GatewaySync is set by apply --wait-gateways: one report per API
	// the run changed.
	GatewaySync []apim.SyncReport `json:"gatewaySync,omitempty"`
}

// DeployedAPIs are the ids of the APIs (ApiV4Definition, McpProxy) this run
// created or updated.
func (r *Result) DeployedAPIs() []string {
	var out []string

	for _, it := range r.Items {
		if it.Status == StatusApplied && it.ID != "" && (it.Kind == "ApiV4Definition" || it.Kind == "McpProxy") &&
			(it.Action == ActionCreate || it.Action == ActionUpdate) {
			out = append(out, it.ID)
		}
	}

	return out
}

// NewResult starts an empty result.
func NewResult(command string, target aicmd.Target) *Result {
	return &Result{
		APIVersion: aicmd.APIVersion, Kind: "ApplyResult", Command: command, Target: target,
		Tier: cmdmeta.TierRead, Items: []*Item{}, Warnings: []Finding{}, Notes: []string{},
		InvocationID: aicmd.InvocationID(),
	}
}

func newItem(d *Doc) *Item {
	it := &Item{
		doc: d, Kind: d.Kind, Hrid: d.Hrid, Name: displayName(d.Body), Parent: d.Parent, Source: d.Source, Status: StatusPlanned,
		Reconcile: ReconcileServer, Findings: automation.Empty(), Diff: []Change{}, Lint: []Finding{},
		PendingRefs: []string{}, TierReasons: []string{},
	}

	if d.rec != nil {
		it.Reconcile = ReconcileClient
		it.Leaf = d.rec.Leaf
	}

	if d.auto != nil {
		it.SecurityRelevant = d.auto.SecurityRelevant
	}

	return it
}

// displayName is a manifest's name (or displayName) as one printable line.
func displayName(body map[string]any) string {
	for _, k := range []string{"name", "displayName"} {
		if s, ok := body[k].(string); ok && s != "" {
			return redact.Sanitize(s)
		}
	}

	return ""
}

// ErrorFinding is one blocking finding as the error envelope carries it
// (error.details.findings): CI systems often show only stderr.
type ErrorFinding struct {
	Kind     string `json:"kind"`
	Hrid     string `json:"hrid"`
	Name     string `json:"name,omitempty"`
	Source   string `json:"source"`
	Origin   string `json:"origin"` // server (dry-run finding) or lint
	Rule     string `json:"rule,omitempty"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

// BlockingFindings lists the severe server findings and the lint errors of
// every item, in item order.
func (r *Result) BlockingFindings() []ErrorFinding {
	out := []ErrorFinding{}

	for _, it := range r.Items {
		base := ErrorFinding{Kind: it.Kind, Hrid: it.Hrid, Name: it.Name, Source: it.Source}

		for _, l := range it.Lint {
			if l.Severity == SeverityError {
				f := base
				f.Origin, f.Rule, f.Severity, f.Message = "lint", l.Rule, SeverityError, l.Message
				out = append(out, f)
			}
		}

		for _, s := range it.Findings.Severe {
			f := base
			f.Origin, f.Severity, f.Message = "server", "severe", s
			out = append(out, f)
		}
	}

	return out
}

// FirstError returns the error of the first failed item, or nil.
func (r *Result) FirstError() error {
	for _, it := range r.Items {
		if it.err != nil {
			return it.err
		}
	}

	return nil
}

// Changes reports whether any item creates, updates or deletes.
func (r *Result) Changes() bool {
	return r.Summary.Create+r.Summary.Update+r.Summary.Delete > 0
}

// SecurityUnmanaged lists, as "<Kind>/<hrid>: <path>", the security-relevant
// fields the server holds and the manifests omit: the gateway still
// enforces them, so a CI drift gate treats them as drift.
func (r *Result) SecurityUnmanaged() []string {
	var out []string

	for _, it := range r.Items {
		for _, p := range securityPaths(it.Unmanaged) {
			out = append(out, redact.Sanitize(it.Kind+"/"+it.Hrid+": "+p))
		}
	}

	return out
}

// Finish recomputes the summary and the overall tier.
func (r *Result) Finish() {
	s := Summary{}
	tier := cmdmeta.TierRead

	for _, it := range r.Items {
		switch it.Action {
		case ActionCreate:
			s.Create++
		case ActionUpdate:
			s.Update++
		case ActionNoop:
			s.Noop++
		case ActionDelete:
			s.Delete++
		case ActionAbsent:
			s.Absent++
		}

		if it.Status == StatusFailed {
			s.Failed++
		}

		if it.Findings.HasSevere() {
			s.Severe++
		}

		if hasLintError(it.Lint) {
			s.Blocked++
		}

		if it.Action != ActionNoop && it.Action != ActionAbsent && cmdmeta.TierRank(it.Tier) > cmdmeta.TierRank(tier) {
			tier = it.Tier
		}
	}

	r.Summary = s
	r.Tier = tier
}

// digest marshals v for BeforeDigest/BodyDigest; nil stays nil.
func digestOf(v map[string]any) string {
	if v == nil {
		return ""
	}

	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}

	return aicmd.BeforeDigest(b)
}

func hasLintError(fs []Finding) bool {
	for _, f := range fs {
		if f.Severity == SeverityError {
			return true
		}
	}

	return false
}
