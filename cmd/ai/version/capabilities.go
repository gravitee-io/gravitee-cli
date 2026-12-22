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

package version

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/printer"
)

// groupModules maps each `gctl ai` group to the module it needs ("" = the
// APIM core, always present when the server answers).
var groupModules = map[string]string{
	"a2a-proxy": "aim", "agent": "aim", "api-tool": "aim", "application": "aim", "approval": "aim",
	"auth-profile": "aim", "catalog": "aim", "deployable": "aim", "identity": "aim", "llm-proxy": "aim",
	"mcp-proxy": "aim", "mcp-server": "aim", "mcp-studio": "aim", "model": "aim", "plan": "aim",
	"provider": "aim", "subscription": "aim", "workflow-tool": "aim",
	"authz":      "authz",
	"edge":       "edge",
	"esm":        "esm",
	"platform":   "platform",
	"portal":     "portals",
	"credential": "", "guardrail": "", "observe": "", "plugin": "",
	"apply": "", "diff": "", "export": "", "delete": "", "schema": "", "bundle": "",
}

// GroupAvailability says whether a group can work against this server.
type GroupAvailability struct {
	Group     string `json:"group"`
	Module    string `json:"module,omitempty"`
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
}

// CapabilitiesOutput is the `ai capabilities` document.
type CapabilitiesOutput struct {
	Output
	LicensedFeatures []string            `json:"licensedFeatures"`
	Surfaces         map[string]string   `json:"surfaces"`
	Observability    map[string]bool     `json:"observability"`
	Groups           []GroupAvailability `json:"groups"`
	Notes            []string            `json:"notes"`
	// GammaDisabled is set when the server answers but none of the Gamma
	// modules (aim, authz, edge) is loaded: Gamma is installed but
	// disabled.
	GammaDisabled bool `json:"gammaDisabled,omitempty"`
}

func newCapabilitiesCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "capabilities",
		Short: "Show server modules, licensed features and API surfaces",
		Long: "Show what this server offers gctl ai: the version document (CLI, APIM, every module and the " +
			"verified-matrix verdict), the licensed features (GET {AIM}/_settings), the base URLs of the management, " +
			"Gamma and Automation surfaces, the observability capabilities as booleans (GET " +
			"{GAMMA}/observability/capabilities), and for every gctl ai group whether its module is present. A part " +
			"the token cannot read is left empty with a note; the command still exits 0.",
		Example: "  gctl ai capabilities\n  gctl ai capabilities -o json",
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runCapabilities(f)
		},
	}

	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func runCapabilities(f *factory.Factory) error {
	if aicmd.NewPrinter(f).Format() == printer.FormatID {
		return clierr.Usage("-o id is not supported by %q: it has no id", "ai capabilities").
			WithHint("use -o table, json or yaml")
	}

	svc := f.AI()
	if svc == nil {
		return clierr.Auth("no context is configured").WithHint("run 'gctl login'")
	}

	caps, err := svc.Capabilities()
	if err != nil {
		return gammaNotFound(err)
	}

	out := CapabilitiesOutput{
		LicensedFeatures: []string{}, Observability: map[string]bool{}, Notes: []string{},
		Surfaces: surfaces(f),
	}
	out.CLI.Version = f.Version
	out.Server.APIM = caps.APIM
	out.Server.Modules = caps.Modules
	out.Verified = caps.Verified
	out.Compatible = caps.Compatible

	if _, ok := caps.Modules["aim"]; ok {
		if feats, err := licensedFeatures(svc); err == nil {
			out.LicensedFeatures = feats
		} else {
			out.Notes = append(out.Notes, "licensedFeatures could not be read ("+clierr.Classify(err).Code.Name()+")")
		}
	} else {
		out.Notes = append(out.Notes, "licensedFeatures need the aim module, which is absent")
	}

	if ext, ok := gamma.ExtOf(svc); ok {
		if obs, err := observability(ext); err == nil {
			out.Observability = obs
		} else {
			out.Notes = append(out.Notes, "observability capabilities could not be read ("+clierr.Classify(err).Code.Name()+")")
		}
	}

	out.Groups = groups(caps.Modules)
	markGammaDisabled(&out, caps.Modules)

	p := aicmd.NewPrinter(f)
	if aicmd.IsStructured(p.Format()) {
		return p.Value(out)
	}

	return printCapabilitiesTable(f, out)
}

// gammaNotFound adds the Gamma switch to a 404 of the modules read.
func gammaNotFound(err error) error {
	if ce := clierr.Classify(err); ce.Code == clierr.CodeNotFound {
		return ce.WithHint("the Gamma API does not answer: Gamma is not installed, or disabled; to enable it set " +
			"gravitee_gamma_enabled=true on the management API and on every gateway, then restart them")
	}

	return err
}

// markGammaDisabled sets gammaDisabled, the note and the group reasons
// when no Gamma module is loaded.
func markGammaDisabled(out *CapabilitiesOutput, modules map[string]string) {
	if !gamma.GammaDisabled(modules) {
		return
	}

	out.GammaDisabled = true
	out.Notes = append(out.Notes, gamma.GammaDisabledHint)

	for i := range out.Groups {
		if !out.Groups[i].Available {
			out.Groups[i].Reason += " (Gamma is disabled)"
		}
	}
}

// surfaces returns the base URLs of the three API surfaces of the context.
func surfaces(f *factory.Factory) map[string]string {
	if f.Resolved == nil {
		return map[string]string{}
	}

	host := strings.TrimRight(f.Resolved.URL, "/")
	if u, err := url.Parse(host); err == nil {
		u.User, u.RawQuery, u.Fragment = nil, "", ""
		host = strings.TrimRight(u.String(), "/")
	}

	org, env := url.PathEscape(f.Resolved.Org), url.PathEscape(f.Resolved.Env)

	return map[string]string{
		"management": host + "/management/v2/organizations/" + org + "/environments/" + env,
		"gamma":      host + "/gamma/organizations/" + org + "/environments/" + env,
		"automation": host + "/automation/organizations/" + org + "/environments/" + env,
	}
}

func licensedFeatures(svc gamma.Service) ([]string, error) {
	data, err := svc.Settings()
	if err != nil {
		return nil, err
	}

	var s struct {
		LicensedFeatures []string `json:"licensedFeatures"`
	}

	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}

	feats := append([]string{}, s.LicensedFeatures...)
	sort.Strings(feats)

	return feats, nil
}

// observability keeps only the boolean capabilities, keyed without the
// "observability." prefix.
func observability(ext gamma.DiscoveryExt) (map[string]bool, error) {
	data, err := ext.ObservabilityCapabilities()
	if err != nil {
		return nil, err
	}

	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}

	out := map[string]bool{}

	for k, v := range raw {
		if b, ok := v.(bool); ok {
			out[strings.TrimPrefix(k, "observability.")] = b
		}
	}

	return out, nil
}

func groups(modules map[string]string) []GroupAvailability {
	names := make([]string, 0, len(groupModules))
	for g := range groupModules {
		names = append(names, g)
	}

	sort.Strings(names)

	out := make([]GroupAvailability, 0, len(names))

	for _, g := range names {
		m := groupModules[g]
		ga := GroupAvailability{Group: g, Module: m, Available: true}

		if m != "" {
			if _, ok := modules[m]; !ok {
				ga.Available = false
				ga.Reason = "the " + m + " module is absent"
			}
		}

		out = append(out, ga)
	}

	return out
}

func printCapabilitiesTable(f *factory.Factory, out CapabilitiesOutput) error {
	if f.Quiet {
		return nil
	}

	if err := printVersionTable(f, out.Output); err != nil {
		return err
	}

	var b strings.Builder

	fmt.Fprintf(&b, "%-10s %s\n", "LICENSED", aicmd.Cell(strings.Join(out.LicensedFeatures, ", ")))

	obs := make([]string, 0, len(out.Observability))
	for k, v := range out.Observability {
		obs = append(obs, fmt.Sprintf("%s=%t", k, v))
	}

	sort.Strings(obs)
	fmt.Fprintf(&b, "%-10s %s\n", "OBSERVE", aicmd.Cell(strings.Join(obs, ", ")))

	var unavailable []string

	for _, g := range out.Groups {
		if !g.Available {
			unavailable = append(unavailable, g.Group)
		}
	}

	// No row when every group is available: an empty UNAVAIL row reads
	// like a missing value. The JSON output keeps every group.
	if len(unavailable) > 0 {
		fmt.Fprintf(&b, "%-10s %s\n", "UNAVAIL", strings.Join(unavailable, ", "))
	}

	for _, n := range out.Notes {
		fmt.Fprintf(&b, "%-10s %s\n", "NOTE", aicmd.Cell(n))
	}

	_, err := f.IOStreams.Out.Write([]byte(b.String()))

	return err
}
