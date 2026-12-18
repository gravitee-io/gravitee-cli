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

package cmdmeta

import (
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// FlagInfo describes one flag of a leaf.
type FlagInfo struct {
	Enum      []string `json:"enum"`
	Name      string   `json:"name"`
	Shorthand string   `json:"shorthand,omitempty"`
	Type      string   `json:"type"`
	Default   string   `json:"default"`
	Usage     string   `json:"usage"`
	// EscalatesTo is the tier a run reaches when the flag is given
	// (FlagEscalates); empty when the flag does not change the tier.
	EscalatesTo string `json:"escalatesTo,omitempty"`
	Required    bool   `json:"required"`
	Inherited   bool   `json:"inherited"`
}

// OutputField is one output field of a leaf; Secret is always true for the
// fields of SecretOutputFields: the command prints the mask and writes the
// value only to --secret-file.
type OutputField struct {
	Path   string `json:"path"`
	Secret bool   `json:"secret"`
}

// CommandInfo describes one leaf command for `gctl commands --json`.
type CommandInfo struct {
	Flags                 []FlagInfo    `json:"flags"`
	SecretOutputFields    []OutputField `json:"secretOutputFields,omitempty"`
	Requires              []string      `json:"requires"`
	Surfaces              []string      `json:"surfaces"`
	UntrustedOutputFields []string      `json:"untrustedOutputFields"`
	Examples              []string      `json:"examples"`
	Path                  string        `json:"path"`
	Short                 string        `json:"short"`
	Args                  string        `json:"args"`
	Tier                  string        `json:"tier"`
	MaxTier               string        `json:"maxTier"`
	DryRun                string        `json:"dryRun"`
	VerifiedOn            string        `json:"verifiedOn,omitempty"`
	OutputShape           string        `json:"outputShape,omitempty"`
	Idempotent            bool          `json:"idempotent"`
	SecurityRelevant      bool          `json:"securityRelevant"`
	AvailableInReadOnly   bool          `json:"availableInReadOnly"`
	Annotated             bool          `json:"annotated"`
	Hidden                bool          `json:"hidden"`
	Stub                  bool          `json:"stub"`
}

// Leaves returns every runnable leaf below root (root excluded), depth first.
func Leaves(root *cobra.Command) []*cobra.Command {
	var out []*cobra.Command

	var visit func(c *cobra.Command)

	visit = func(c *cobra.Command) {
		children := c.Commands()
		if len(children) == 0 {
			if c != root && c.Name() != "help" {
				out = append(out, c)
			}

			return
		}

		for _, child := range children {
			if child.Name() == "help" {
				continue
			}

			visit(child)
		}
	}

	visit(root)

	return out
}

// RelPath returns the command path without the root name ("ai mcp-proxy list").
func RelPath(c *cobra.Command) string {
	parts := strings.Fields(c.CommandPath())
	if len(parts) <= 1 {
		return ""
	}

	return strings.Join(parts[1:], " ")
}

// Walk describes every leaf below root. roPaths is the set of RelPath values
// that resolve in the read-only binary.
func Walk(root *cobra.Command, roPaths map[string]bool) []CommandInfo {
	leaves := Leaves(root)
	infos := make([]CommandInfo, 0, len(leaves))

	for _, c := range leaves {
		infos = append(infos, Describe(c, roPaths[RelPath(c)]))
	}

	sort.Slice(infos, func(i, j int) bool { return infos[i].Path < infos[j].Path })

	return infos
}

// PathSet returns the RelPath of every leaf below root.
func PathSet(root *cobra.Command) map[string]bool {
	out := map[string]bool{}
	for _, c := range Leaves(root) {
		out[RelPath(c)] = true
	}

	return out
}

// Describe builds the CommandInfo of one leaf.
func Describe(c *cobra.Command, availableInRO bool) CommandInfo {
	tier := Tier(c)
	annotated := tier != ""

	if !annotated {
		tier = GuessTier(c.Name())
	}

	maxTier := MaxTierOf(c)
	if maxTier == "" {
		maxTier = tier
	}

	dryRun := c.Annotations[KeyDryRun]
	if dryRun == "" {
		dryRun = DryRunNone
	}

	return CommandInfo{
		Path:                  RelPath(c),
		Short:                 c.Short,
		Args:                  argsOf(c),
		Flags:                 flagsOf(c),
		Tier:                  tier,
		MaxTier:               maxTier,
		Idempotent:            c.Annotations[KeyIdempotent] == "true",
		DryRun:                dryRun,
		Requires:              list(c, KeyRequires),
		Surfaces:              list(c, KeySurfaces),
		VerifiedOn:            verifiedOnOf(c),
		OutputShape:           ShapeOf(c),
		SecurityRelevant:      c.Annotations[KeySecurityRelevant] == "true",
		UntrustedOutputFields: list(c, KeyUntrustedOutputFields),
		SecretOutputFields:    secretFields(c),
		Examples:              examplesOf(c),
		AvailableInReadOnly:   availableInRO,
		Annotated:             annotated,
		Hidden:                isHidden(c),
		Stub:                  IsStub(c),
	}
}

// secretFields is the leaf's SecretOutputFields annotation, or nil.
func secretFields(c *cobra.Command) []OutputField {
	var out []OutputField

	for _, p := range list(c, KeySecretOutputFields) {
		out = append(out, OutputField{Path: p, Secret: true})
	}

	return out
}

// verifiedOnOf is the leaf's own KeyVerifiedOn annotation, else the
// generated verification table (verified.go).
func verifiedOnOf(c *cobra.Command) string {
	if v := c.Annotations[KeyVerifiedOn]; v != "" {
		return v
	}

	return verifiedOn[RelPath(c)]
}

// VerifiedTable returns a copy of the generated verification table.
func VerifiedTable() map[string]string {
	out := make(map[string]string, len(verifiedOn))
	for k, v := range verifiedOn {
		out[k] = v
	}

	return out
}

func isHidden(c *cobra.Command) bool {
	for p := c; p != nil; p = p.Parent() {
		if p.Hidden {
			return true
		}
	}

	return false
}

func argsOf(c *cobra.Command) string {
	use := strings.TrimSpace(c.Use)
	if i := strings.IndexByte(use, ' '); i >= 0 {
		return strings.TrimSpace(use[i+1:])
	}

	return ""
}

func examplesOf(c *cobra.Command) []string {
	out := []string{}

	for _, line := range strings.Split(c.Example, "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			out = append(out, line)
		}
	}

	return out
}

func flagsOf(c *cobra.Command) []FlagInfo {
	out := []FlagInfo{}

	add := func(fs *pflag.FlagSet, inherited bool) {
		fs.VisitAll(func(fl *pflag.Flag) {
			if fl.Name == "help" || fl.Hidden {
				return
			}

			out = append(out, flagInfo(fl, inherited))
		})
	}

	add(c.NonInheritedFlags(), false)
	add(c.InheritedFlags(), true)

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Inherited != out[j].Inherited {
			return !out[i].Inherited
		}

		return out[i].Name < out[j].Name
	})

	return out
}

func flagInfo(fl *pflag.Flag, inherited bool) FlagInfo {
	info := FlagInfo{
		Name:      fl.Name,
		Shorthand: fl.Shorthand,
		Type:      fl.Value.Type(),
		Default:   fl.DefValue,
		Usage:     fl.Usage,
		Inherited: inherited,
		Enum:      []string{},
	}

	if req, ok := fl.Annotations[cobra.BashCompOneRequiredFlag]; ok && len(req) > 0 && req[0] == "true" {
		info.Required = true
	}

	if enum, ok := fl.Annotations[FlagEnumKey]; ok {
		info.Enum = enum
	}

	if tier, ok := fl.Annotations[FlagEscalatesKey]; ok && len(tier) > 0 {
		info.EscalatesTo = tier[0]
	}

	return info
}

var verbTiers = map[string]string{
	"create": TierWrite, "update": TierWrite, "set": TierWrite, "import": TierWrite, "deploy": TierWrite,
	"start": TierWrite, "stop": TierWrite, "login": TierWrite, "logout": TierWrite, "use": TierWrite,
	"renew": TierWrite, "accept": TierWrite, "reject": TierWrite, "pause": TierWrite, "resume": TierWrite,
	"transfer": TierWrite, "reactivate": TierWrite, "add": TierWrite, "apply": TierWrite, "enable": TierWrite,
	"publish": TierWrite, "bootstrap": TierWrite,
	"delete": TierDangerous, "remove": TierDangerous, "revoke": TierDangerous, "close": TierDangerous,
	"rollback": TierDangerous, "disable": TierDangerous, "rotate": TierDangerous, "reset": TierDangerous,
	"clear": TierDangerous, "unlink": TierDangerous,
	// Verbs that only read or print. Anything not listed is guessed write:
	// an agent must never be told that an unknown verb is safe to retry.
	"get": TierRead, "list": TierRead, "view": TierRead, "version": TierRead, "status": TierRead,
	"doctor": TierRead, "completion": TierRead, "current": TierRead, "diff": TierRead, "export": TierRead,
	"health": TierRead, "lint": TierRead, "schema": TierRead, "wait": TierRead, "watch": TierRead,
	"whoami": TierRead, "analytics": TierRead, "permissions": TierRead, "key": TierRead, "keys": TierRead,
	"active": TierRead, "evaluate": TierRead, "trace": TierRead, "discover": TierRead, "describe": TierRead,
	"search": TierRead, "inspect": TierRead, "show": TierRead, "support-dump": TierRead,
	"client-credentials": TierRead,
	// `login am|apim` only store a local context (no platform write); gctl-ro
	// has them too.
	"am": TierRead, "apim": TierRead,
}

// GuessTier guesses a tier from the verb of a non-annotated (house) command.
// A compound verb ("update-status", "remove-vhost") is guessed from its first
// word. It fails safe: a verb it does not know is write, never read.
func GuessTier(verb string) string {
	if t, ok := verbTiers[verb]; ok {
		return t
	}

	if head, _, ok := strings.Cut(verb, "-"); ok {
		if t, ok := verbTiers[head]; ok && t != TierRead {
			return t
		}
	}

	return TierWrite
}
