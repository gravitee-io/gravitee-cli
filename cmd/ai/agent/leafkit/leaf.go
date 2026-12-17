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

// Package leafkit builds the leaves of `gctl ai agent`, `ai catalog` and
// `ai a2a-proxy` (owner: wp5-agent). Most of those leaves wrap one AIM route;
// leafkit gives each kind of leaf one implementation of the agent contract:
//
//   - Get and List print redacted server data (01 §5.4);
//   - Mutate plans a write, asks for confirmation (SEC-05: --dry-run plan
//     and token, --confirm, --yes on a TTY only), makes the calls, reads the
//     result back and prints an action with the OBSERVED state (01 §4.5);
//   - ReadDoc reads a -f document (JSON or YAML), refuses masked secrets and
//     registers every secret value with the scrubber before any call
//     (07 P1b-5, SEC-03).
package leafkit

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

// Spec describes a leaf's help and metadata.
type Spec struct {
	Use     string // name only; positional names come from Args
	Short   string
	Long    string
	Example string
	// Args are the positional argument names, all required.
	Args             []string
	Tier             string
	MaxTier          string
	Surfaces         []string
	Untrusted        []string
	Requires         []string
	SecurityRelevant bool
	// ExcludeFromRO keeps a read leaf out of gctl-ro (cmdmeta.ExcludeFromRO).
	ExcludeFromRO bool
	// Idempotent overrides the tier default (read: true, write/dangerous:
	// false).
	Idempotent *bool
	// VerifiedOn records where the leaf was proved (cmdmeta.KeyVerifiedOn).
	VerifiedOn string
}

// True and False are Spec.Idempotent values.
var (
	True  = ptr(true)
	False = ptr(false)
)

func ptr(b bool) *bool { return &b }

// newLeaf builds an annotated leaf. A spec with no surface calls the Gamma
// module API.
func newLeaf(spec Spec) *cobra.Command {
	use := spec.Use
	for _, a := range spec.Args {
		use += " <" + a + ">"
	}

	cmd := &cobra.Command{
		Use:     use,
		Short:   spec.Short,
		Long:    spec.Long,
		Example: spec.Example,
		Args:    aicmd.ExactArgs(spec.Args...),
	}

	if len(spec.Args) == 0 {
		cmd.Args = aicmd.NoArgs
	}

	switch spec.Tier {
	case cmdmeta.TierWrite:
		cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	case cmdmeta.TierDangerous:
		cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	default:
		cmdmeta.MarkRead(cmd)
	}

	maxTier := spec.MaxTier
	if maxTier == "" {
		maxTier = spec.Tier
	}

	cmdmeta.MaxTier(cmd, maxTier)

	surfaces := spec.Surfaces
	if len(surfaces) == 0 {
		surfaces = []string{cmdmeta.SurfaceGamma}
	}

	cmdmeta.Surfaces(cmd, surfaces...)

	if len(spec.Untrusted) > 0 {
		cmdmeta.UntrustedOutputFields(cmd, spec.Untrusted...)
	}

	if len(spec.Requires) > 0 {
		cmdmeta.Requires(cmd, spec.Requires...)
	}

	if spec.SecurityRelevant {
		cmdmeta.SecurityRelevant(cmd)
	}

	if spec.ExcludeFromRO {
		cmdmeta.ExcludeFromRO(cmd)
	}

	if spec.Idempotent != nil {
		cmdmeta.Idempotent(cmd, *spec.Idempotent)
	}

	if spec.VerifiedOn != "" {
		cmd.Annotations[cmdmeta.KeyVerifiedOn] = spec.VerifiedOn
	}

	return cmd
}

// Service returns the Gamma service of the factory (built by the ai hook).
func Service(f *factory.Factory) gamma.Service {
	return f.AI()
}

// Decode parses redacted JSON into a generic map (numbers kept exact).
func Decode(data []byte) map[string]any {
	var m map[string]any

	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.UseNumber()

	if err := dec.Decode(&m); err != nil || m == nil {
		return map[string]any{}
	}

	return m
}

// Str reads a string at a dotted path ("definition.name") of a decoded map.
func Str(m map[string]any, path string) string {
	v := At(m, path)

	switch t := v.(type) {
	case string:
		return t
	case nil:
		return ""
	case json.Number, bool, float64:
		return fmt.Sprint(t)
	default:
		return ""
	}
}

// At reads a value at a dotted path of a decoded map, or nil.
func At(m map[string]any, path string) any {
	var cur any = m

	for _, k := range strings.Split(path, ".") {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}

		cur = mm[k]
	}

	return cur
}

// Pick copies the listed top-level keys of a decoded object that are set.
func Pick(m map[string]any, keys ...string) map[string]any {
	out := map[string]any{}

	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			out[k] = v
		}
	}

	return out
}

// Col is a table column on a top-level or dotted field.
func Col(name, path string) aicmd.Column {
	return aicmd.Column{Name: name, Value: func(item map[string]any) string { return Str(item, path) }}
}

// CountCol is a table column showing the length of an array field.
func CountCol(name, path string) aicmd.Column {
	return aicmd.Column{Name: name, Value: func(item map[string]any) string {
		if a, ok := At(item, path).([]any); ok {
			return fmt.Sprint(len(a))
		}

		return ""
	}}
}
