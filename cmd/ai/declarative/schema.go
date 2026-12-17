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

package declarative

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/apply"
	"gravitee.io/gctl/internal/automation"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// KindInfo describes one apply kind for `gctl ai schema`.
type KindInfo struct {
	ID             string   `json:"id"`
	APIVersion     string   `json:"apiVersion"`
	Reconcile      string   `json:"reconcile"`
	Route          string   `json:"route"`
	Tier           string   `json:"tier"`
	ParentField    string   `json:"parentField,omitempty"`
	NaturalKey     string   `json:"naturalKey"`
	Leaf           string   `json:"leaf,omitempty"`
	Shape          string   `json:"shape"`
	Description    string   `json:"description"`
	RequiredFields []string `json:"requiredFields"`
	Rank           int      `json:"rank"`
	ServerDryRun   bool     `json:"serverDryRun"`
	DeleteDryRun   bool     `json:"deleteDryRun"`
	Singleton      bool     `json:"singleton"`
	// Available reports whether the server has the module the kind needs
	// (null when the module list could not be read).
	Available *bool `json:"available"`
}

// kindModule names the module a kind needs ("" = APIM core).
var kindModule = map[string]string{
	"AuthzSchema": "authz", "AuthzPdp": "authz", "AuthzEntity": "authz", "AuthzPolicy": "authz",
	"CatalogMcpServer": "aim", "McpProxy": "aim", "AuthProfile": "aim", "Provider": "aim",
	"WorkflowTool": "aim", "EdgeConfiguration": "edge",
}

// availability fills Available from the server's modules; the declarative
// authz kinds also need APIM 4.14 (new in 4.14).
func availability(f *factory.Factory, infos []KindInfo) {
	caps, err := f.AI().Capabilities()
	if err != nil || caps == nil {
		aicmd.NewPrinter(f).Warn("the server's module list could not be read: availability is unknown")

		return
	}

	for i := range infos {
		mod := kindModule[infos[i].ID]

		ok := caps.APIM != ""
		if mod != "" {
			ok = caps.Modules[mod] != ""
		}

		if mod == "authz" {
			ok = ok && versionAtLeast414(caps.APIM)
		}

		infos[i].Available = &ok
	}
}

func versionAtLeast414(v string) bool {
	var major, minor int
	if _, err := fmt.Sscanf(v, "%d.%d", &major, &minor); err != nil {
		return false
	}

	return major > 4 || (major == 4 && minor >= 14)
}

// requiredFields are the spec's required fields (bundled 4.14.3 specs);
// gctl adds the parent field of a nested kind.
var requiredFields = map[string][]string{
	"Application":         {"hrid", "name", "description"},
	"Group":               {"hrid", "name"},
	"Dictionary":          {"hrid", "name", "type", "deployed"},
	"AuthzSchema":         {"hrid", "name", "schema"},
	"AuthzPdp":            {"hrid", "name", "targetPdpId"},
	"AuthzEntity":         {"hrid", "entityId", "kind", "entityType"},
	"AuthzPolicy":         {"hrid", "entityId", "name", "policyType", "policyText"},
	"CatalogMcpServer":    {"hrid", "entityId", "connection"},
	"McpProxy":            {"hrid", "entityId", "name", "contextPath", "mode", "plans"},
	"SharedPolicyGroup":   {"hrid", "apiType", "name", "phase"},
	"ApiV4Definition":     {"hrid", "name", "type", "listeners", "endpointGroups", "version", "lifecycleState"},
	"Subscription":        {"apiHrid", "hrid", "applicationHrid", "planHrid"},
	"ApiDocumentation":    {"apiHrid", "hrid", "name", "type", "content"},
	"ApiLink":             {"apiHrid", "hrid", "name", "href"},
	"PortalTheme":         {"hrid", "name", "definition"},
	"Portal":              {"hrid", "name"},
	"PortalDocumentation": {"portalHrid", "hrid", "name", "type", "content"},
	"PortalLink":          {"portalHrid", "hrid", "name", "href"},
	"PortalListing":       {"portalHrid", "hrid", "apis"},
	"AuthProfile":         {"name", "strategy", "credentials (valueFrom)"},
	"Provider":            {"name", "slug", "connection", "models"},
	"EdgeConfiguration":   {},
}

func kindInfos() []KindInfo {
	var out []KindInfo

	for _, k := range automation.Kinds {
		route := k.Route
		if k.Nested() {
			route = k.ParentRoute + "/{" + k.ParentField + "}/" + k.Route
		}

		out = append(out, KindInfo{
			ID: k.Name, APIVersion: "gravitee.io/v1alpha1", Reconcile: apply.ReconcileServer, Route: "{AUTO}/" + route,
			Tier: k.Tier, ParentField: k.ParentField, NaturalKey: "hrid", Shape: "spec", Description: k.Description,
			RequiredFields: fieldsOf(k.Name), Rank: k.Rank, ServerDryRun: k.DryRunPut, DeleteDryRun: k.DryRunDelete,
		})
	}

	for _, k := range apply.ReconcileKinds() {
		key := k.KeyField
		if k.Singleton {
			key = "(singleton)"
		}

		out = append(out, KindInfo{
			ID: k.Name, APIVersion: apply.GctlAPIVersion, Reconcile: apply.ReconcileClient, Route: "module API (" + k.Leaf + ")",
			Tier: k.Tier, NaturalKey: key, Leaf: k.Leaf, Shape: k.Shape, Description: k.Description,
			RequiredFields: fieldsOf(k.Name), Rank: k.Rank, ServerDryRun: k.Name == "EdgeConfiguration", Singleton: k.Singleton,
		})
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Rank != out[j].Rank {
			return out[i].Rank < out[j].Rank
		}

		return out[i].ID < out[j].ID
	})

	return out
}

func fieldsOf(kind string) []string {
	if f, ok := requiredFields[kind]; ok {
		return f
	}

	return []string{}
}

func newSchemaCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "schema [Kind]",
		Short: "List the declarative kinds, or describe one",
		Long: `List every kind apply, diff, export and delete accept, in apply (rank) order, or describe one:
its route, natural key, tier, whether the server has a dry run, its required fields, and whether
the current server has the module it needs (one read of the module list).`,
		Example: `gctl ai schema
gctl ai schema ApiV4Definition -o json`,
		Args: aicmd.MaximumArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return runSchema(f, args)
		},
	}

	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func runSchema(f *factory.Factory, args []string) error {
	infos := kindInfos()
	availability(f, infos)

	if len(args) == 1 {
		for _, k := range infos {
			if k.ID == args[0] {
				return printKind(f, k)
			}
		}

		if hint := automation.ImperativeHint(args[0]); hint != "" {
			return clierr.Unsupported("kind %s cannot be applied declaratively", args[0]).WithHint("use " + hint)
		}

		return clierr.NotFound("unknown kind %s", clierr.Sanitize(args[0])).
			WithHint("run 'gctl ai schema' to list the kinds")
	}

	items := make([]json.RawMessage, 0, len(infos))

	for _, k := range infos {
		b, err := json.Marshal(k)
		if err != nil {
			return err
		}

		items = append(items, b)
	}

	return aicmd.PrintList(f, aicmd.NewListEnvelope(items, 1, len(items), len(items), false), []aicmd.Column{
		{Name: "KIND", Value: func(m map[string]any) string { return aicmd.Field(m, "id") }},
		{Name: "RECONCILE", Value: func(m map[string]any) string { return aicmd.Field(m, "reconcile") }},
		{Name: "RANK", Value: func(m map[string]any) string { return aicmd.Field(m, "rank") }},
		{Name: "TIER", Value: func(m map[string]any) string { return aicmd.Field(m, "tier") }},
		{Name: "DRY-RUN", Value: func(m map[string]any) string { return aicmd.Field(m, "serverDryRun") }},
		{Name: "AVAILABLE", Value: func(m map[string]any) string { return aicmd.Field(m, "available") }},
		{Name: "ROUTE", Value: func(m map[string]any) string { return aicmd.Field(m, "route") }},
	})
}

func printKind(f *factory.Factory, k KindInfo) error {
	p := aicmd.NewPrinter(f)

	switch p.Format() {
	case "json", "yaml":
		return p.Value(k)
	case "id":
		_, err := f.IOStreams.Out.Write([]byte(k.ID + "\n"))

		return err
	}

	lines := [][2]string{
		{"KIND", k.ID}, {"API VERSION", k.APIVersion}, {"RECONCILE", k.Reconcile}, {"ROUTE", k.Route},
		{"NATURAL KEY", k.NaturalKey}, {"RANK", strconv.Itoa(k.Rank)}, {"TIER", k.Tier},
		{"SERVER DRY RUN", strconv.FormatBool(k.ServerDryRun)}, {"DELETE DRY RUN", strconv.FormatBool(k.DeleteDryRun)},
		{"SHAPE", k.Shape}, {"DESCRIPTION", k.Description},
	}

	if k.Available != nil {
		lines = append(lines, [2]string{"AVAILABLE", strconv.FormatBool(*k.Available)})
	}

	var out []byte

	for _, l := range lines {
		out = append(out, []byte(l[0]+": "+aicmd.Cell(l[1])+"\n")...)
	}

	for _, rf := range k.RequiredFields {
		out = append(out, []byte("REQUIRED: "+rf+"\n")...)
	}

	_, err := f.IOStreams.Out.Write(out)

	return err
}
