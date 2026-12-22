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
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// Confirmation. A dangerous op, or a write op on a protected
// context, makes zero mutating calls until it is confirmed with a
// plan-bound token:
//
//	gct1.<issuedAtUnix>.<hex16(sha256(cliVersion, target, command, tier, plan items, notes, issuedAt))>
//
// Plan items carry the before-state digest and the request-body digest, so a
// token confirms one exact request: a changed object or a changed body
// (a policy text, an edited -f file) needs a new token.
//
// The token needs no server state and no secret: it proves the caller saw
// this exact plan, for this exact target, less than TokenTTL ago.
//
// Known limits, by design of the confirmation model (record them in docs/ai/security.md and
// AGENTS.md when docs/verify write them). The token is a guard against
// acting on an unread or stale plan; it is NOT an authorisation control:
//   - Tokens are forgeable. The digest is unkeyed and its inputs are public
//     (CLI version, target, plan, time), so anyone who can build the plan
//     can mint a valid token offline without running --dry-run. Only the
//     server's own authorisation of the bearer protects the resource.
//   - --yes is accepted whenever stdin is a terminal, and a pseudo-terminal
//     counts (script, expect, unbuffer). It marks human intent only when a
//     human is at that terminal.
//   - Tokens are not single-use. Within TokenTTL the same token confirms the
//     same plan again; for a plan with no before-state (a create) nothing
//     else changes, so a replay re-runs it. Keeping a used-token record
//     would need state on disk, which the confirmation model rules out.
//   - BeforeDigest hashes the redacted before-state, so a change to a secret
//     value alone (a rotation) does not invalidate a pending token. A keyed
//     digest over the raw state would need a key shared by the planning and
//     the confirming process, which the "no secret" rule also rules out; an
//     unkeyed hash of raw secrets would expose low-entropy ones to guessing.

// TokenTTL is how long a confirm token stays valid.
const TokenTTL = 10 * time.Minute

const (
	tokenPrefix   = "gct1"
	maxClockSkew  = time.Minute
	reasonConfirm = "confirmation-required"
)

var (
	now             = time.Now
	stdinIsTerminal = defaultStdinIsTerminal
)

func defaultStdinIsTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)

	return ok && term.IsTerminal(int(f.Fd())) //nolint:gosec // a file descriptor always fits in int
}

// ConfirmOpts are the flags of a write or dangerous leaf.
type ConfirmOpts struct {
	Confirm string
	DryRun  bool
	Yes     bool
}

// AddConfirmFlags registers --dry-run, --confirm and --yes.
func AddConfirmFlags(cmd *cobra.Command, opts *ConfirmOpts) {
	cmd.Flags().BoolVar(&opts.DryRun, "dry-run", false,
		"Print the plan and its confirm token on stdout, change nothing")
	cmd.Flags().StringVar(&opts.Confirm, "confirm", "",
		"Run the plan confirmed by this token (from --dry-run or the exit-2 error envelope; valid 10 minutes)")
	cmd.Flags().BoolVar(&opts.Yes, "yes", false,
		"Confirm interactively; accepted only when stdin is a terminal (agents and CI use --confirm)")
}

// NeedsConfirmation reports whether the plan's tier requires a token.
func NeedsConfirmation(tier string, target Target) bool {
	return tier == cmdmeta.TierDangerous || (tier == cmdmeta.TierWrite && target.Protected)
}

// Confirm decides whether a planned command may make its mutating calls.
// It returns proceed=false with a nil error after a --dry-run (the plan was
// printed on stdout). Every refusal happens before any mutating call.
//
// The plan's tier never falls below the executing leaf's base tier
// (f.LeafTier): a dangerous leaf that builds a "write" plan is still
// confirmed as dangerous.
func Confirm(f *factory.Factory, opts ConfirmOpts, plan *Plan) (bool, error) {
	if raiseTier(f.LeafTier, plan.Tier) {
		plan.Tier = f.LeafTier
	}

	if opts.DryRun {
		issueToken(f, plan)
		plan.DryRun = true

		return false, NewPrinter(f).Value(plan)
	}

	if opts.Confirm != "" {
		if err := verifyToken(f, opts.Confirm, plan); err != nil {
			return false, err
		}

		return true, nil
	}

	if !NeedsConfirmation(plan.Tier, plan.Target) {
		return true, nil
	}

	issueToken(f, plan)

	if opts.Yes {
		if stdinIsTerminal(f.IOStreams.In) {
			return true, nil
		}

		return false, confirmationError(f, plan, "--yes is accepted only when stdin is a terminal")
	}

	return false, confirmationError(f, plan, "confirmation required: this command is "+plan.Tier)
}

// raiseTier reports whether a known leaf tier ranks above the plan's tier.
func raiseTier(leafTier, planTier string) bool {
	switch leafTier {
	case cmdmeta.TierRead, cmdmeta.TierWrite, cmdmeta.TierDangerous:
		return cmdmeta.TierRank(leafTier) > cmdmeta.TierRank(planTier)
	}

	return false
}

// confirmationError is the exit-2 refusal. The plan travels in
// error.details.plan for json and yaml, and is printed above the hint in
// text mode, so the token is never shown without the plan.
func confirmationError(f *factory.Factory, plan *Plan, message string) *clierr.Error {
	where := "the plan above"
	if IsStructured(NewPrinter(f).Format()) {
		where = "error.details.plan"
	}

	return clierr.Usage("%s", message).WithDetails(map[string]any{
		"reason":       reasonConfirm,
		"plan":         plan,
		"confirmToken": plan.ConfirmToken,
		"target":       plan.Target,
	}).WithTextDetails(plan.TextLines()).
		WithHint("review " + where + ", then re-run with --confirm " + plan.ConfirmToken)
}

func issueToken(f *factory.Factory, plan *Plan) {
	issued := now().Unix()
	plan.ConfirmToken = mintToken(f.Version, plan, issued)
	plan.ExpiresAt = time.Unix(issued, 0).Add(TokenTTL).UTC().Format(time.RFC3339)
	plan.Next = NextCommand("--confirm", plan.ConfirmToken)
}

func tokenDigest(version string, plan *Plan, issued int64) string {
	h := sha256.New()
	for _, part := range [][]byte{[]byte(version), plan.canonical(), []byte(strconv.FormatInt(issued, 10))} {
		h.Write(part)
		h.Write([]byte{0})
	}

	return hex.EncodeToString(h.Sum(nil)[:8])
}

func mintToken(version string, plan *Plan, issued int64) string {
	return fmt.Sprintf("%s.%d.%s", tokenPrefix, issued, tokenDigest(version, plan, issued))
}

// verifyToken accepts the token only if it was minted for this exact plan
// and target by this CLI version, no more than TokenTTL ago.
func verifyToken(f *factory.Factory, token string, plan *Plan) error {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != tokenPrefix {
		return clierr.Conflict("the confirm token is malformed").
			WithHint("run the command without --confirm to get a fresh plan and token")
	}

	issued, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return clierr.Conflict("the confirm token is malformed").
			WithHint("run the command without --confirm to get a fresh plan and token")
	}

	age := now().Sub(time.Unix(issued, 0))
	if age > TokenTTL || age < -maxClockSkew {
		return clierr.Conflict("the confirm token has expired").
			WithHint("run the command without --confirm to get a fresh plan and token")
	}

	want := tokenDigest(f.Version, plan, issued)
	if subtle.ConstantTimeCompare([]byte(want), []byte(parts[2])) != 1 {
		return clierr.Conflict("the confirm token does not match the current plan or target").
			WithHint("the plan changed since the token was issued: review the new plan and confirm again")
	}

	plan.ConfirmToken = token

	return nil
}
