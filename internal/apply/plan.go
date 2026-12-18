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
	"errors"
	"fmt"
	"net/url"
	"strings"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/automation"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/gamma"
)

// Engine plans and runs apply, diff and delete.
type Engine struct {
	Auto     automation.Client
	Backends map[string]Backend
	// APIMVersion gates the server DELETE dry run (4.14+).
	APIMVersion string
	Lint        LintOptions
	// PruneFields resets the fields the server holds and the manifests
	// omit (--prune-fields).
	PruneFields bool
	// KeepGoing (diff) plans every item even when some fail the client
	// lint or cannot be planned: each item carries its own lint and error,
	// and Plan returns the lint error only after the whole set is planned.
	KeepGoing bool
	docs      []*Doc
	out       Outputs
	// planned marks the documents Plan has read; until then e.out has no
	// entry for an existing object either.
	planned map[*Doc]bool
}

// NewEngine builds an engine on the Automation client and its REST surface.
func NewEngine(auto automation.Client) *Engine {
	return &Engine{Auto: auto, Backends: NewBackends(auto.REST())}
}

// Plan orders the documents, lints them and reads every object once (zero
// writes): each item is create, update or noop, with its masked diff and
// its tier. A lint error returns the result and an INVALID error (exit 7)
// before any request.
func (e *Engine) Plan(set *Set, res *Result) error {
	ordered, err := Order(set.Docs)
	if err != nil {
		return err
	}

	e.docs, e.out, e.planned = ordered, Outputs{}, map[*Doc]bool{}
	res.Warnings = append(res.Warnings, set.Warnings...)

	failed := lintFailed(ordered, e.Lint, res)
	if failed && !e.KeepGoing {
		return lintError(res, "nothing was sent to the server")
	}

	for _, d := range ordered {
		it := res.item(d)

		if err := e.planItem(it); err != nil {
			if !e.KeepGoing || !itemError(err) {
				return err
			}

			it.Status, it.Error, it.err = StatusFailed, errorText(err), err
		}

		if hasLintError(it.Lint) {
			failed = true
		}

		res.Notes = append(res.Notes, unmanagedNotes(it)...)
	}

	e.warnDuplicates(res)
	res.Finish()

	if failed {
		return lintError(res, "every item was planned and nothing was written; fix or accept (--lint=warn) the refused ones "+
			"(APPLY-005, APPLY-007 and GAPL-010 stay errors)")
	}

	return nil
}

// createRequired is APPLY-007: a reconcile kind created without a field
// its create needs and the server never returns (an AuthProfile's
// credentials, which no export of it carries). The server would refuse the
// create once apply reached it, after the earlier items were written; the
// plan refuses it before any write. An update is not checked: the field is
// write-only and an update keeps the stored value.
func createRequired(d *Doc) []Finding {
	if d.rec == nil {
		return nil
	}

	var out []Finding

	for _, f := range d.rec.CreateRequires {
		if d.Body[f] == nil {
			out = append(out, Finding{Rule: "APPLY-007", Severity: SeverityError, Source: d.Source,
				Message: "/" + f + " is required to create this " + d.Kind + " and the server never returns it " +
					"(an export has a valueFrom.env placeholder for it): add " + f + " with valueFrom {env|file}"})
		}
	}

	return out
}

func lintError(res *Result, what string) error {
	res.Finish()

	return clierr.Invalid("the manifests fail the client lint").
		WithHint("see the lint findings on each item (also in error.details.findings); " + what).
		WithDetails(map[string]any{"findings": res.BlockingFindings()})
}

// itemError holds for an error about one item (its manifest, a reference,
// its server object), not about the connection or the credentials, which
// would fail every other item too.
func itemError(err error) bool {
	switch clierr.Classify(err).Code {
	case clierr.CodeAuth, clierr.CodeForbidden, clierr.CodeTransient:
		return false
	default:
		return true
	}
}

func lintFailed(docs []*Doc, opts LintOptions, res *Result) bool {
	failed := false

	for _, d := range docs {
		it := newItem(d)
		it.Lint = append(it.Lint, Lint(d, opts)...)

		for _, f := range it.Lint {
			if f.Severity == SeverityError {
				failed = true
			}
		}

		res.Items = append(res.Items, it)
	}

	return failed
}

// item returns the result item of d (created by lintFailed).
func (r *Result) item(d *Doc) *Item {
	for _, it := range r.Items {
		if it.doc == d {
			return it
		}
	}

	it := newItem(d)
	r.Items = append(r.Items, it)

	return it
}

func (e *Engine) planItem(it *Item) error {
	d := it.doc

	body, pending, err := resolve(e.docs, d, e.out)
	if err != nil {
		return err
	}

	it.body, it.PendingRefs = body, append([]string{}, pending...)
	registerSecrets(body, false)

	current, id, err := e.read(d)
	if err != nil {
		return err
	}

	it.current, it.ID = current, id
	e.planned[d] = true

	var changes []Change

	if current == nil {
		it.Action = ActionCreate
	} else {
		var pruned []Change

		body, pruned = e.unmanagedFields(it, body, current)
		changes = Subset(e.compareBody(d, body), e.compareView(d, current))
		changes = append(changes, missing(changes, pruned)...)
		changes = append(changes, removals(d, body, current)...)
		it.Diff = MaskChanges(changes)

		it.Action = ActionUpdate
		if len(changes) == 0 {
			it.Action = ActionNoop
		}

		e.out[d] = withID(current, id)
	}

	if it.Action == ActionCreate {
		it.Diff = []Change{{Path: "/", To: "(new object)"}}
		it.Lint = append(it.Lint, createRequired(d)...)
	}

	if err := checkEdgeURLLock(d, current, body); err != nil {
		return err
	}

	it.Tier, it.TierReasons = tierOf(d, it.Action, current, effectiveBody(d, body))
	if it.TierReasons == nil {
		it.TierReasons = []string{}
	}

	if area := append(areaEscalations(d.Kind, it.Action, changes), unmanagedEscalations(it)...); len(area) > 0 {
		it.Tier = cmdmeta.TierDangerous
		it.TierReasons = append(it.TierReasons, area...)
	}

	approval, aerr := e.subscriptionEscalations(d, it.Action, current, body)
	if aerr != nil {
		return aerr
	}

	if len(approval) > 0 {
		it.Tier = cmdmeta.TierDangerous
		it.TierReasons = append(it.TierReasons, approval...)
	}

	if rules := acceptedRules(it.Lint); len(rules) > 0 && (it.Action == ActionCreate || it.Action == ActionUpdate) {
		it.Tier = cmdmeta.TierDangerous
		it.TierReasons = append(it.TierReasons, "--lint=warn accepts "+strings.Join(rules, ", "))
	}

	if d.Kind == "AuthzPolicy" && e.Lint.AllowBroadPermit {
		it.Tier = cmdmeta.TierDangerous
		it.TierReasons = append(it.TierReasons, "--allow-broad-permit (GAPL-010)")
	}

	return nil
}

func withID(m map[string]any, id string) map[string]any {
	if id == "" {
		return m
	}

	if v, _ := m["id"].(string); v != "" {
		return m
	}

	out := map[string]any{"id": id}
	for k, v := range m {
		out[k] = v
	}

	return out
}

// compareBody is the part of the body the server can return: write-only
// fields (credentials) are never compared, a body is compared in the
// backend's write shape (writeShaper), and named lists (models, budgets)
// are compared by name, as the backends present them.
func (e *Engine) compareBody(d *Doc, body map[string]any) map[string]any {
	if d.rec == nil {
		return body
	}

	if ws, ok := e.Backends[d.Kind].(writeShaper); ok {
		body = ws.WriteShape(body)
	}

	out := map[string]any{}

	for k, v := range body {
		if !contains(d.rec.WriteOnly, k) {
			out[k] = v
		}
	}

	return sortByName(out, "models", "budgets")
}

func (e *Engine) compareView(d *Doc, current map[string]any) map[string]any {
	if d.rec == nil {
		return current
	}

	return e.Backends[d.Kind].Compare(current)
}

// read returns the raw server object of d and its id, or nil when absent.
func (e *Engine) read(d *Doc) (map[string]any, string, error) {
	if d.rec != nil {
		b, ok := e.Backends[d.Kind]
		if !ok {
			return nil, "", clierr.Unsupported("no backend for kind %s", d.Kind)
		}

		return b.Find(d)
	}

	raw, err := e.Auto.GetUnredacted(d.Ref())
	if err != nil {
		if isNotFound(err) {
			return nil, "", nil
		}

		return nil, "", err
	}

	m := decodeObject(raw)
	id, _ := m["id"].(string)

	return m, id, nil
}

func isNotFound(err error) bool {
	var apiErr *client.APIError

	return errors.As(err, &apiErr) && apiErr.Status == 404 &&
		clierr.FromHTTP(404, apiErr.Body).TechnicalCode == clierr.TechHridNotFound
}

// warnDuplicates adds APPLY-004 when an ApiV4Definition or McpProxy is about
// to be created while an API with the same name exists: Automation never
// adopts a console-made object, so apply would make a second one.
func (e *Engine) warnDuplicates(res *Result) {
	var creates []*Item

	for _, it := range res.Items {
		if it.Action == ActionCreate && (it.Kind == "ApiV4Definition" || it.Kind == "McpProxy") {
			creates = append(creates, it)
		}
	}

	if len(creates) == 0 {
		return
	}

	names, err := e.apiNames()
	if err != nil {
		res.Notes = append(res.Notes, "APPLY-004 skipped: the API list could not be read")

		return
	}

	for _, it := range creates {
		name, _ := it.body["name"].(string)
		if name != "" && names[name] {
			it.Lint = append(it.Lint, Finding{Rule: "APPLY-004", Severity: SeverityWarning, Source: it.Source,
				Message: "an API with this name already exists and Automation never adopts it: apply creates a second one"})
		}
	}
}

func (e *Engine) apiNames() (map[string]bool, error) {
	rest := e.Auto.REST()

	base, err := rest.V2().Lit("apis").Build()
	if err != nil {
		return nil, err
	}

	fetch := func(q url.Values) ([]byte, error) { return rest.Get(base + "?" + q.Encode()) }

	page, err := gamma.FetchAll(fetch, gamma.V2Page{}, 100, gamma.FetchAllCap)
	if err != nil {
		return nil, err
	}

	names := map[string]bool{}

	for _, raw := range page.Items {
		var api struct {
			Name string `json:"name"`
		}

		if json.Unmarshal(raw, &api) == nil {
			names[api.Name] = true
		}
	}

	return names, nil
}

// ConfirmPlan turns the result into the plan an operator confirms:
// one entry per request, with the before-state and body digests, so a token
// confirms exactly these requests on these objects.
func (e *Engine) ConfirmPlan(res *Result, command string) (*aicmd.Plan, error) {
	tier := res.Tier
	if tier == cmdmeta.TierRead {
		tier = cmdmeta.TierWrite
	}

	plan := aicmd.NewPlan(command, tier, res.Target)

	for _, it := range res.Items {
		if it.Action == ActionNoop || it.Action == ActionAbsent {
			continue
		}

		calls, err := e.calls(it)
		if err != nil {
			return nil, clierr.Usage("%s: %v", it.Source, err)
		}

		for _, c := range calls {
			plan.Add(aicmd.PlanItem{
				Action: it.Action, Method: c.Method, Path: c.Path, Kind: it.Kind, ID: it.Hrid, Name: it.Name,
				BeforeDigest: digestOf(it.current), BodyDigest: aicmd.BodyDigest(it.body),
				Description: strings.Join(it.TierReasons, "; "),
			})
		}
	}

	for _, n := range planNotes(res) {
		plan.Note(n)
	}

	return plan, nil
}

func (e *Engine) calls(it *Item) ([]Call, error) {
	d := it.doc
	if d.rec != nil {
		return e.Backends[d.Kind].Calls(d, it.Action, it.ID)
	}

	switch it.Action {
	case ActionDelete:
		p, err := e.Auto.Path(d.Ref(), false)

		return []Call{{Method: "DELETE", Path: p}}, err
	default:
		p, err := e.Auto.Path(d.Ref(), true)

		return []Call{{Method: "PUT", Path: p}}, err
	}
}

// escalationNotes: every escalation of a dangerous item, as a plan note
// that names the item and its trigger, so an approver reading
// plan.notes sees why the plan is dangerous.
func escalationNotes(it *Item) []string {
	if it.Tier != cmdmeta.TierDangerous || it.Action == ActionNoop || it.Action == ActionAbsent {
		return nil
	}

	label := it.Kind + "/" + it.Hrid
	if it.Name != "" && it.Name != it.Hrid {
		label += " (" + it.Name + ")"
	}

	if len(it.TierReasons) == 0 {
		return []string{label + " is dangerous: the " + it.Kind + " kind is dangerous"}
	}

	out := make([]string, 0, len(it.TierReasons))
	for _, r := range it.TierReasons {
		out = append(out, label+" is dangerous: "+r)
	}

	return out
}

func planNotes(res *Result) []string {
	var notes []string

	kinds := map[string]bool{}
	client := false

	for _, it := range res.Items {
		if it.Action == ActionCreate && it.Reconcile == ReconcileServer && !kinds[it.Kind] {
			kinds[it.Kind] = true
			notes = append(notes, fmt.Sprintf("%s objects created by apply are managed by Automation "+
				"(origin KUBERNETES): the console shows them read-only", it.Kind))
		}

		if it.Reconcile == ReconcileClient && it.Action != ActionNoop && it.Action != ActionAbsent {
			client = true
		}

		if len(it.PendingRefs) > 0 {
			notes = append(notes, it.Kind+"/"+it.Hrid+" waits for "+strings.Join(it.PendingRefs, ", "))
		}

		notes = append(notes, escalationNotes(it)...)
	}

	if client {
		notes = append(notes, "client-reconcile items are not atomic and have no server dry run: "+
			"a failure part-way leaves the earlier items applied")
	}

	return notes
}
