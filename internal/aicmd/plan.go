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

package aicmd

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"gravitee.io/gctl/internal/redact"
)

// APIVersion marks gctl-owned envelopes; a breaking change bumps it.
const APIVersion = "gctl.gravitee.io/v1alpha1"

// PlanItem is one planned request. Paths never carry secrets: ids only.
type PlanItem struct {
	Action string `json:"action"`
	Method string `json:"method"`
	Path   string `json:"path"`
	Kind   string `json:"kind,omitempty"`
	ID     string `json:"id,omitempty"`
	// Name is the object's display name, when the command knows it, so an
	// approver can tell the items of a plan apart.
	Name         string `json:"name,omitempty"`
	Description  string `json:"description,omitempty"`
	BeforeDigest string `json:"beforeDigest,omitempty"`
	// BodyDigest fingerprints the request body (see BodyDigest), so a
	// token never confirms a body other than the one planned.
	BodyDigest string `json:"bodyDigest,omitempty"`
}

// Plan describes what a write or dangerous command is about to do. It is
// what an agent (or human) reads before confirming.
type Plan struct {
	APIVersion   string     `json:"apiVersion"`
	Kind         string     `json:"kind"`
	Command      string     `json:"command"`
	Tier         string     `json:"tier"`
	Target       Target     `json:"target"`
	Items        []PlanItem `json:"items"`
	Notes        []string   `json:"notes"`
	DryRun       bool       `json:"dryRun"`
	ConfirmToken string     `json:"confirmToken"`
	ExpiresAt    string     `json:"expiresAt"`
	InvocationID string     `json:"invocationId"`
	// Next is the command that confirms this plan (NextCommand), set with
	// the token. It is not part of what the token signs.
	Next string `json:"next,omitempty"`
}

// NewPlan starts a plan for the command at commandPath (e.g. "ai agent stop").
func NewPlan(commandPath, tier string, target Target) *Plan {
	return &Plan{
		APIVersion:   APIVersion,
		Kind:         "Plan",
		Command:      commandPath,
		Tier:         tier,
		Target:       target,
		Items:        []PlanItem{},
		Notes:        []string{},
		InvocationID: InvocationID(),
	}
}

// Add appends a planned request.
func (p *Plan) Add(item PlanItem) *Plan {
	p.Items = append(p.Items, item)

	return p
}

// Note appends a gctl-authored note (for example a cascade warning).
func (p *Plan) Note(note string) *Plan {
	p.Notes = append(p.Notes, note)

	return p
}

// BeforeDigest fingerprints a before-state read with a GET. The body is
// redacted first, so the digest never depends on (or reveals) a secret; it
// changes when the object changes, which invalidates old confirm tokens.
func BeforeDigest(body []byte) string {
	red, err := redact.JSON(body)
	if err != nil {
		red = body
	}

	sum := sha256.Sum256(red)

	return hex.EncodeToString(sum[:8])
}

// BodyDigest fingerprints a request body: its canonical JSON (sorted keys),
// redacted first like BeforeDigest, so the digest never reveals a secret. A
// body that is a []byte or json.RawMessage is taken as JSON text.
//
// Because of the redaction, two bodies that differ only in a secret value
// share a digest (the rotation limit recorded in confirm.go).
func BodyDigest(body any) string {
	var raw []byte

	switch b := body.(type) {
	case nil:
		raw = []byte("null")
	case []byte:
		raw = b
	case json.RawMessage:
		raw = b
	default:
		enc, err := json.Marshal(body)
		if err != nil {
			enc = []byte(fmt.Sprintf("%#v", body))
		}

		raw = enc
	}

	red, err := redact.JSON(raw)
	if err != nil {
		red = raw
	}

	sum := sha256.Sum256(red)

	return hex.EncodeToString(sum[:8])
}

// canonical is the deterministic encoding hashed into confirm tokens. Notes
// are included: they can carry the text that differs between two plans for
// the same path.
func (p *Plan) canonical() []byte {
	type canon struct {
		Command string     `json:"command"`
		Tier    string     `json:"tier"`
		Target  Target     `json:"target"`
		Items   []PlanItem `json:"items"`
		Notes   []string   `json:"notes"`
	}

	b, _ := json.Marshal(canon{Command: p.Command, Tier: p.Tier, Target: p.Target, Items: p.Items, Notes: p.Notes})

	return b
}

// TextLines renders the plan for text mode, one line per entry. Every
// server-derived string goes through Cell.
func (p *Plan) TextLines() []string {
	t := p.Target

	protected := ""
	if t.Protected {
		protected = ", protected"
	}

	lines := []string{
		fmt.Sprintf("Plan for %q (%s) on context %s (%s, org %s, env %s%s):",
			Cell(p.Command), Cell(p.Tier), Cell(t.Context), Cell(t.Host), Cell(t.Org), Cell(t.Env), protected),
	}

	for i, it := range p.Items {
		line := fmt.Sprintf("  %d. %s %s %s", i+1, Cell(it.Action), Cell(it.Method), Cell(it.Path))
		if ref := strings.TrimSpace(Cell(it.Kind) + " " + Cell(it.ID)); ref != "" {
			line += " [" + ref + "]"
		}

		if it.Description != "" {
			line += " - " + Cell(it.Description)
		}

		lines = append(lines, line)
	}

	if len(p.Items) == 0 {
		lines = append(lines, "  (no requests)")
	}

	for _, n := range p.Notes {
		lines = append(lines, "Note: "+Cell(n))
	}

	if p.ExpiresAt != "" {
		lines = append(lines, "Token expires at "+Cell(p.ExpiresAt))
	}

	return lines
}
