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
	"strconv"
	"strings"

	"gravitee.io/gctl/internal/automation"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/redact"
)

// StatusUnchanged marks a noop or absent item after a run.
const StatusUnchanged = "unchanged"

// putBody is the request body of an Automation upsert: the resolved body
// without the gctl-only parent field of a nested kind.
func putBody(d *Doc, body map[string]any) (json.RawMessage, error) {
	send := body

	if d.auto != nil && d.auto.Nested() {
		send = map[string]any{}

		for k, v := range body {
			if k != d.auto.ParentField {
				send[k] = v
			}
		}
	}

	return json.Marshal(send)
}

// ServerDryRun runs the server's non-persisting validation for every create
// or update that has one: Automation PUT ?dryRun=true, or a reconcile
// kind's validate route. Items whose kind has no server dry run, or whose
// references wait for an object not created yet, are noted and skipped.
// Severe findings land on the item (exit 7 in the caller).
func (e *Engine) ServerDryRun(res *Result) error {
	res.ServerDryRun = true

	for _, it := range res.Items {
		if it.Action != ActionCreate && it.Action != ActionUpdate {
			continue
		}

		if len(it.PendingRefs) > 0 {
			res.Notes = append(res.Notes, it.Kind+"/"+it.Hrid+": server dry run skipped, it references objects not created yet")

			continue
		}

		if err := e.dryRunItem(res, it); err != nil {
			return err
		}
	}

	res.Finish()

	return nil
}

func (e *Engine) dryRunItem(res *Result, it *Item) error {
	d := it.doc

	if d.rec != nil {
		f, has, err := e.Backends[d.Kind].Validate(d, it.body)
		if err != nil {
			return err
		}

		if !has {
			res.Notes = append(res.Notes, d.Kind+"/"+d.Hrid+": client reconcile, no server dry run")
		}

		it.Findings.Merge(f)

		return nil
	}

	if !d.auto.DryRunPut {
		res.Notes = append(res.Notes, d.Kind+"/"+d.Hrid+": the server has no dry run for "+d.Kind+
			" (it would persist), so only the client plan was checked")

		return nil
	}

	body, err := putBody(d, it.body)
	if err != nil {
		return err
	}

	r, err := e.Auto.Put(d.Ref(), body, true)
	if err != nil {
		if f, ok := automation.ParseError(err); ok {
			it.Findings.Merge(f)

			return nil
		}

		return err
	}

	it.Findings.Merge(r.Findings)

	return nil
}

// Run applies the planned creates and updates in order. It stops at the
// first failure unless continueOnError; the rest are skipped. A reference
// is resolved just before its item is sent.
func (e *Engine) Run(res *Result, continueOnError bool) {
	stopped := false

	for _, it := range res.Items {
		switch {
		case it.Action == ActionNoop || it.Action == ActionAbsent:
			it.Status = StatusUnchanged
		case stopped:
			it.Status = StatusSkipped
		default:
			if err := e.runItem(it); err != nil {
				it.Status, it.Error, it.err = StatusFailed, errorText(err), err
				stopped = !continueOnError
			}
		}
	}

	res.Finish()
}

func (e *Engine) runItem(it *Item) error {
	d := it.doc

	body, pending, err := resolve(e.docs, d, e.out)
	if err != nil {
		return err
	}

	if len(pending) > 0 {
		return clierr.Invalid("references not resolved: %s", strings.Join(pending, ", "))
	}

	it.body = body

	var state map[string]any

	if d.rec != nil {
		state, err = e.runReconcile(it)
	} else {
		state, err = e.runAutomation(it)
	}

	if err != nil {
		return err
	}

	if id, _ := state["id"].(string); id != "" {
		it.ID = id
	}

	e.out[d] = withID(state, it.ID)
	it.Status = StatusApplied

	return nil
}

func (e *Engine) runAutomation(it *Item) (map[string]any, error) {
	body, err := putBody(it.doc, it.body)
	if err != nil {
		return nil, err
	}

	r, err := e.Auto.Put(it.doc.Ref(), body, false)
	if err != nil {
		if f, ok := automation.ParseError(err); ok {
			it.Findings.Merge(f)
		}

		return nil, err
	}

	it.Findings.Merge(r.Findings)

	if r.Findings.HasSevere() {
		return nil, clierr.Invalid("the server reported severe findings")
	}

	return decodeObject(r.State), nil
}

func (e *Engine) runReconcile(it *Item) (map[string]any, error) {
	b := e.Backends[it.doc.Kind]

	var (
		state map[string]any
		err   error
	)

	if it.Action == ActionCreate {
		state, err = b.Create(it.doc, it.body)
	} else {
		state, err = b.Update(it.doc, it.ID, it.body)
	}

	if err != nil {
		if f, ok := automation.ParseError(err); ok {
			it.Findings.Merge(f)
		}

		return nil, err
	}

	return state, nil
}

// errorText is the item's error line: gctl's classified message plus the
// cleaned server message, never a raw body.
func errorText(err error) string {
	ce := clierr.Classify(err)

	msg := ce.Message
	if ce.ServerMessage != "" {
		msg += ": " + ce.ServerMessage
	}

	return redact.Truncate(redact.ScrubKnownString(redact.Sanitize(msg)), 300)
}

// PlanDelete reads every document's object in reverse apply order: delete
// when it exists, absent otherwise. Every delete is dangerous (T1).
func (e *Engine) PlanDelete(set *Set, res *Result) error {
	ordered, err := Order(set.Docs)
	if err != nil {
		return err
	}

	e.docs, e.out = ordered, Outputs{}

	for i := len(ordered) - 1; i >= 0; i-- {
		d := ordered[i]
		it := newItem(d)
		res.Items = append(res.Items, it)

		if d.rec != nil && d.rec.Singleton {
			it.Action, it.Tier = ActionNoop, cmdmeta.TierWrite
			res.Notes = append(res.Notes, d.Kind+" is a singleton: delete leaves it unchanged")

			continue
		}

		current, id, err := e.read(d)
		if err != nil {
			return err
		}

		it.current, it.ID = current, id

		it.Action = ActionDelete
		if current == nil || archived(d, current) {
			it.Action = ActionAbsent
		}

		it.Tier, it.TierReasons = tierOf(d, it.Action, current, nil)
		if it.TierReasons == nil {
			it.TierReasons = []string{}
		}
	}

	res.Finish()

	if res.Summary.Delete > 0 {
		res.Tier = cmdmeta.TierDangerous
	}

	return nil
}

// archived: an Application is never deleted, only archived (spike S3).
func archived(d *Doc, current map[string]any) bool {
	s, _ := current["status"].(string)

	return d.Kind == "Application" && s == "ARCHIVED"
}

// DeleteDryRun sends DELETE ?dryRun=true only for kinds whose server honours
// it, and only on APIM 4.14 or later: an older server, and every other kind
// on 4.14, ignore dryRun and delete for real (01 §4.3, spike S3). Every
// other item is a client-side plan only.
func (e *Engine) DeleteDryRun(res *Result) error {
	gate := versionAtLeast(e.APIMVersion, 4, 14)
	sent := false

	for _, it := range res.Items {
		if it.Action != ActionDelete || it.doc.auto == nil || !it.doc.auto.DryRunDelete || !gate {
			continue
		}

		sent = true

		if err := e.Auto.Delete(it.doc.Ref(), true); err != nil {
			f, ok := automation.ParseError(err)
			if !ok {
				return err
			}

			it.Findings.Merge(f)
		}
	}

	res.ServerDryRun = sent
	if !gate {
		res.Notes = append(res.Notes, "no server delete dry run below APIM 4.14 (it would delete): client plan only")
	}

	res.Finish()
	res.Tier = cmdmeta.TierDangerous

	return nil
}

// RunDelete deletes the planned objects in reverse apply order.
func (e *Engine) RunDelete(res *Result, continueOnError bool) {
	stopped := false

	for _, it := range res.Items {
		switch {
		case it.Action != ActionDelete:
			it.Status = StatusUnchanged
		case stopped:
			it.Status = StatusSkipped
		default:
			if err := e.deleteItem(it); err != nil {
				it.Status, it.Error, it.err = StatusFailed, errorText(err), err
				stopped = !continueOnError

				continue
			}

			it.Status = StatusApplied
		}
	}

	res.Finish()
	res.Tier = cmdmeta.TierDangerous
}

func (e *Engine) deleteItem(it *Item) error {
	d := it.doc
	if d.rec != nil {
		return e.Backends[d.Kind].Delete(d, it.ID)
	}

	err := e.Auto.Delete(d.Ref(), false)
	if err != nil && isNotFound(err) {
		return nil
	}

	return err
}

// versionAtLeast compares the major.minor of an APIM version.
func versionAtLeast(v string, major, minor int) bool {
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 2 {
		return false
	}

	ma, err1 := strconv.Atoi(parts[0])
	mi, err2 := strconv.Atoi(parts[1])

	if errors.Join(err1, err2) != nil {
		return false
	}

	return ma > major || (ma == major && mi >= minor)
}
