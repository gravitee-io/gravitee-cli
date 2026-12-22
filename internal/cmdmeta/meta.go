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

// Package cmdmeta holds the command metadata of the ai contract: cobra
// annotation keys, helpers to set them, and Walk, which turns a command tree
// into the machine-readable list behind `gctl commands --json`.
package cmdmeta

import (
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Annotation keys (Rev 2).
const (
	KeyTier                  = "gctl.io/tier"
	KeyMaxTier               = "gctl.io/max-tier"
	KeyIdempotent            = "gctl.io/idempotent"
	KeyDryRun                = "gctl.io/dry-run"
	KeyRequires              = "gctl.io/requires"
	KeySurfaces              = "gctl.io/surfaces"
	KeyVerifiedOn            = "gctl.io/verified-on"
	KeySecurityRelevant      = "gctl.io/security-relevant"
	KeyUntrustedOutputFields = "gctl.io/untrusted-output-fields"
	KeySecretOutputFields    = "gctl.io/secret-output-fields" //nolint:gosec // an annotation key, not a credential
	KeyOutputShape           = "gctl.io/output-shape"
	KeyStub                  = "gctl.io/stub"
	KeyExcludeFromRO         = "gctl.io/exclude-from-ro"
	KeyLocalUnless           = "gctl.io/local-unless"
	// FlagEnumKey is set on a pflag's Annotations to declare its allowed values.
	FlagEnumKey = "gctl.io/enum"
	// FlagEscalatesKey is set on a pflag's Annotations to declare the tier a
	// run reaches when the flag is given, whatever the command's own tier
	// (--show-secrets: dangerous, it prints secret values).
	FlagEscalatesKey = "gctl.io/escalates-to"
)

// Tier values.
const (
	TierRead      = "read"
	TierWrite     = "write"
	TierDangerous = "dangerous"
)

// Dry-run modes.
const (
	DryRunServer = "server"
	DryRunClient = "client"
	DryRunNone   = "none"
	// DryRunIntercept is the --dry-run gctl adds to an apim or am write
	// that has no plan of its own: reads are sent, the first write is held
	// back and printed as the plan.
	DryRunIntercept = "intercept"
)

// Surfaces a command calls.
const (
	SurfaceManagement = "management"
	SurfaceGamma      = "gamma"
	SurfaceAutomation = "automation"
)

var tierRank = map[string]int{TierRead: 0, TierWrite: 1, TierDangerous: 2}

// TierRank orders tiers: read < write < dangerous. Unknown tiers rank highest.
func TierRank(tier string) int {
	if r, ok := tierRank[tier]; ok {
		return r
	}

	return 3
}

func set(cmd *cobra.Command, key, value string) {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}

	cmd.Annotations[key] = value
}

func mark(cmd *cobra.Command, tier string, idempotent bool, dryRun string) *cobra.Command {
	set(cmd, KeyTier, tier)
	set(cmd, KeyMaxTier, tier)
	Idempotent(cmd, idempotent)
	set(cmd, KeyDryRun, dryRun)

	return cmd
}

// MarkRead marks a read-tier leaf (idempotent, no dry run).
func MarkRead(cmd *cobra.Command) *cobra.Command {
	return mark(cmd, TierRead, true, DryRunNone)
}

// MarkWrite marks a write-tier leaf. Idempotent defaults to false.
func MarkWrite(cmd *cobra.Command, dryRun string) *cobra.Command {
	return mark(cmd, TierWrite, false, dryRun)
}

// MarkDangerous marks a dangerous-tier leaf. Idempotent defaults to false.
func MarkDangerous(cmd *cobra.Command, dryRun string) *cobra.Command {
	return mark(cmd, TierDangerous, false, dryRun)
}

// MaxTier records the highest tier the command can reach at runtime.
// It never lowers the max tier below the base tier.
func MaxTier(cmd *cobra.Command, tier string) *cobra.Command {
	if TierRank(tier) < TierRank(Tier(cmd)) {
		tier = Tier(cmd)
	}

	set(cmd, KeyMaxTier, tier)

	return cmd
}

// Idempotent declares whether a retry after exit 9 is safe.
func Idempotent(cmd *cobra.Command, idempotent bool) *cobra.Command {
	v := "false"
	if idempotent {
		v = "true"
	}

	set(cmd, KeyIdempotent, v)

	return cmd
}

// Requires declares server gates, e.g. "aim>=6.0.0" or "licence:gamma-aim-hitl".
func Requires(cmd *cobra.Command, reqs ...string) *cobra.Command {
	set(cmd, KeyRequires, strings.Join(reqs, ","))

	return cmd
}

// Surfaces declares which API surfaces the command calls.
func Surfaces(cmd *cobra.Command, surfaces ...string) *cobra.Command {
	set(cmd, KeySurfaces, strings.Join(surfaces, ","))

	return cmd
}

// VerifiedScratch is the verified-on value of a leaf whose confirmed write
// was proved only on a disposable scratch stack built from the documented
// template (the P1b-8 singletons, never written on a shared stack).
const VerifiedScratch = "4.14.3 (scratch)"

// VerifiedOn records where a leaf was proved (KeyVerifiedOn), for example
// "unit-only" or VerifiedScratch.
func VerifiedOn(cmd *cobra.Command, where string) *cobra.Command {
	set(cmd, KeyVerifiedOn, where)

	return cmd
}

// SecurityRelevant flags a cost- or governance-affecting command.
func SecurityRelevant(cmd *cobra.Command) *cobra.Command {
	set(cmd, KeySecurityRelevant, "true")

	return cmd
}

// UntrustedOutputFields lists third-party-controlled output fields.
func UntrustedOutputFields(cmd *cobra.Command, fields ...string) *cobra.Command {
	set(cmd, KeyUntrustedOutputFields, strings.Join(fields, ","))

	return cmd
}

// Output shapes of a list command's -o json.
const (
	// ShapeEnvelope is {"data": [...], "pagination": {...}, "truncated": ...}
	// (every gctl ai list).
	ShapeEnvelope = "envelope"
	// ShapeArray is a bare JSON array.
	ShapeArray = "array"
	// ShapeServer is the server's own JSON, as the API returns it (an array
	// or the API's page object): the upstream apim and am lists.
	ShapeServer = "server"
)

// OutputShape records the -o json shape of a list command that is not the
// default of its tree (see ShapeOf).
func OutputShape(cmd *cobra.Command, shape string) *cobra.Command {
	set(cmd, KeyOutputShape, shape)

	return cmd
}

// ShapeOf returns the -o json shape of a list leaf ("" for other leaves):
// the annotation, else envelope under ai, else server.
func ShapeOf(c *cobra.Command) string {
	if c.Name() != "list" {
		return ""
	}

	if s := c.Annotations[KeyOutputShape]; s != "" {
		return s
	}

	if p := strings.Fields(c.CommandPath()); len(p) > 1 && p[1] == "ai" {
		return ShapeEnvelope
	}

	return ShapeServer
}

// SecretOutputFields lists the output fields that hold a secret the command
// masks: paths in secretout.MaskValue syntax ("data[].key",
// "settings.oauth.clientSecret"). `gctl commands --json` lists them as
// {path, secret: true}.
func SecretOutputFields(cmd *cobra.Command, paths ...string) *cobra.Command {
	set(cmd, KeySecretOutputFields, strings.Join(paths, ","))

	return cmd
}

// MarkStub marks a placeholder leaf that a later change implements.
func MarkStub(cmd *cobra.Command) *cobra.Command {
	set(cmd, KeyStub, "true")

	return cmd
}

// ExcludeFromRO keeps a read leaf out of gctl-ro: it bulk-exports personal
// data, which does not belong in an agent's default read surface (07
// P1b-10). `commands --json` then shows availableInReadOnly: false.
func ExcludeFromRO(cmd *cobra.Command) *cobra.Command {
	set(cmd, KeyExcludeFromRO, "true")

	return cmd
}

// LocalUnless marks a leaf that runs locally, with no context and no
// client, unless one of the named flags is set (for example `authz lint
// <file>` versus `authz lint --policy <id>`). The ai setup hook then skips
// context resolution for the local form.
func LocalUnless(cmd *cobra.Command, flags ...string) *cobra.Command {
	set(cmd, KeyLocalUnless, strings.Join(flags, ","))

	return cmd
}

// IsLocalRun reports whether a LocalUnless leaf runs locally this time: none
// of its server flags is set.
func IsLocalRun(cmd *cobra.Command) bool {
	v, ok := cmd.Annotations[KeyLocalUnless]
	if !ok {
		return false
	}

	for _, name := range strings.Split(v, ",") {
		if fl := cmd.Flags().Lookup(name); fl != nil && fl.Changed {
			return false
		}
	}

	return true
}

// IsExcludedFromRO reports whether ExcludeFromRO marked the leaf.
func IsExcludedFromRO(cmd *cobra.Command) bool {
	return cmd.Annotations[KeyExcludeFromRO] == "true"
}

// FlagEnum declares the allowed values of a flag.
func FlagEnum(cmd *cobra.Command, name string, values ...string) {
	_ = cmd.Flags().SetAnnotation(name, FlagEnumKey, values)
}

// FlagEscalates declares that giving the flag name of fs raises a run to
// tier (TierDangerous for a flag that reveals secrets). `gctl commands
// --json` lists it as the flag's escalatesTo.
func FlagEscalates(fs *pflag.FlagSet, name, tier string) {
	_ = fs.SetAnnotation(name, FlagEscalatesKey, []string{tier})
}

// Tier returns the base tier, or "" when the command is not annotated.
func Tier(cmd *cobra.Command) string {
	return cmd.Annotations[KeyTier]
}

// MaxTierOf returns the max tier, falling back to the base tier.
func MaxTierOf(cmd *cobra.Command) string {
	if t := cmd.Annotations[KeyMaxTier]; t != "" {
		return t
	}

	return Tier(cmd)
}

// IsStub reports whether the leaf is a placeholder.
func IsStub(cmd *cobra.Command) bool {
	return cmd.Annotations[KeyStub] == "true"
}

func list(cmd *cobra.Command, key string) []string {
	v := cmd.Annotations[key]
	if v == "" {
		return []string{}
	}

	return strings.Split(v, ",")
}
