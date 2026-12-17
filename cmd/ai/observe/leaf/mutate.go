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

package leaf

import (
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// Mutation is one write or dangerous leaf run: the plan it shows, and the
// calls it makes once confirmed.
type Mutation struct {
	Cmd   *cobra.Command
	Do    func() (aicmd.Action, error)
	Tier  string
	Items []aicmd.PlanItem
	Notes []string
	Opts  aicmd.ConfirmOpts
	// Body is the request body the mutation sends (nil when none). Run
	// refuses it when it holds the redaction mask outside MaskOK (SEC-02).
	Body any
	// MaskOK lists the body paths where the server documents that a masked
	// value sent back keeps the stored one (RefuseMask path syntax).
	MaskOK []string
}

// Run builds the plan, applies the confirmation model (SEC-05: --dry-run
// prints the plan and token, a dangerous plan or a protected context needs
// --confirm <token>, --yes only on a terminal) and, once confirmed, makes
// the calls and prints the observed result. Every refusal happens before
// any mutating call; a body that would send the redaction mask back is
// refused first (exit 2).
func Run(f *factory.Factory, m Mutation) error {
	if err := RefuseMask(m.Body, m.MaskOK...); err != nil {
		return err
	}

	target := aicmd.TargetOf(f)
	plan := aicmd.NewPlan(cmdmeta.RelPath(m.Cmd), m.Tier, target)

	for _, it := range m.Items {
		plan.Add(it)
	}

	for _, n := range m.Notes {
		plan.Note(n)
	}

	ok, err := aicmd.Confirm(f, m.Opts, plan)
	if err != nil || !ok {
		return err
	}

	act, err := m.Do()
	if err != nil {
		return err
	}

	act.Target = &target

	return aicmd.PrintAction(f, act)
}

// Item is one planned request. before is the redacted before-state read
// with a GET (nil when none); body is the request body (nil when none).
func Item(action, method, path, kind, id string, body any, before []byte) aicmd.PlanItem {
	it := aicmd.PlanItem{Action: action, Method: method, Path: path, Kind: kind, ID: id}

	if body != nil {
		it.BodyDigest = aicmd.BodyDigest(body)
	}

	if before != nil {
		it.BeforeDigest = aicmd.BeforeDigest(before)
	}

	return it
}

// Observed returns the given top-level fields of a redacted read-back.
func Observed(data []byte, keys ...string) map[string]any {
	doc, err := Decode(data)
	if err != nil {
		return map[string]any{}
	}

	m, _ := doc.(map[string]any)

	return Pick(m, keys...)
}

// IDOf returns the "id" of a redacted document, or "".
func IDOf(data []byte) string {
	doc, err := Decode(data)
	if err != nil {
		return ""
	}

	m, _ := doc.(map[string]any)
	id, _ := m["id"].(string)

	return id
}

// CheckReadBack fails with exit 6 when an observed field differs from the
// intended one (05 §4.2 Read-back).
func CheckReadBack(observed, want map[string]any) error {
	var diff []string

	for k, v := range want {
		if !Same(observed[k], v) {
			diff = append(diff, k)
		}
	}

	if len(diff) == 0 {
		return nil
	}

	return clierr.Conflict("the read-back differs from the intended state: %s", strings.Join(diff, ", ")).
		WithHint("re-read the object; another writer may have changed it")
}

// IsNotFound reports a 404 (exit 5).
func IsNotFound(err error) bool {
	return err != nil && clierr.Classify(err).Code == clierr.CodeNotFound
}

// ConfirmGone verifies a delete with a GET that must answer 404.
func ConfirmGone(get func() ([]byte, error), what, id string) (aicmd.Action, error) {
	_, err := get()

	switch {
	case IsNotFound(err):
		return aicmd.Action{ID: id, Status: "deleted", Fields: map[string]any{}}, nil
	case err != nil:
		return aicmd.Action{}, err
	default:
		return aicmd.Action{}, clierr.Conflict("the %s still exists after the delete", what).
			WithHint("re-run the command, or check the server logs")
	}
}

// MarkWrite annotates a write leaf (client-side dry run, Gamma surface). An
// idempotent declaration made before it is kept (cmdmeta.MarkWrite resets
// it to false).
func MarkWrite(cmd *cobra.Command, maxTier string, opts *aicmd.ConfirmOpts) *cobra.Command {
	idempotent := isIdempotent(cmd)

	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Idempotent(cmd, idempotent)
	cmdmeta.MaxTier(cmd, maxTier)
	aicmd.AddConfirmFlags(cmd, opts)

	return cmd
}

// MarkDangerous annotates a dangerous leaf, keeping an earlier idempotent
// declaration.
func MarkDangerous(cmd *cobra.Command, opts *aicmd.ConfirmOpts) *cobra.Command {
	idempotent := isIdempotent(cmd)

	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Idempotent(cmd, idempotent)
	aicmd.AddConfirmFlags(cmd, opts)

	return cmd
}

func isIdempotent(cmd *cobra.Command) bool {
	return cmd.Annotations[cmdmeta.KeyIdempotent] == "true"
}

// FileFlag registers -f/--file.
func FileFlag(cmd *cobra.Command, file *string, usage string) {
	cmd.Flags().StringVarP(file, "file", "f", "", usage)
}

// Unchanged reports a write whose merge changes nothing: no request is
// made. Under --dry-run it prints a plan without items (so an agent still
// gets a plan document); otherwise the action with status "unchanged".
func Unchanged(f *factory.Factory, m Mutation, act aicmd.Action) error {
	return noop(f, m, act, "unchanged", "no change: the object already has these values, nothing would be sent")
}

// Exists reports a create whose object is already there with the intended
// values (a client-chosen id): no request is made, status "exists".
func Exists(f *factory.Factory, m Mutation, act aicmd.Action) error {
	return noop(f, m, act, "exists", "the object already exists with these values, nothing would be sent")
}

func noop(f *factory.Factory, m Mutation, act aicmd.Action, status, note string) error {
	act.Status = status

	if m.Opts.DryRun {
		m.Items = nil
		m.Body = nil
		m.Notes = append(m.Notes, note)

		return Run(f, m)
	}

	target := aicmd.TargetOf(f)
	act.Target = &target

	return aicmd.PrintAction(f, act)
}
