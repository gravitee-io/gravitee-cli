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

package deployable

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

// securitySections change who can reach the API or what is recorded about
// its traffic (07 §12.1: securityRelevant for cors, analytics and general).
var securitySections = []string{"cors", "analytics", "general"}

func newGetCmd(f *factory.Factory) *cobra.Command {
	var section string

	get := gamma.SortedSections(gamma.DeployableGetSections)
	cmd := &cobra.Command{
		Use:   "get <apiId>",
		Short: "Show a settings section of an AI API",
		Long: "Show one settings section of an LLM, MCP or A2A proxy (default general): " + strings.Join(get, ", ") +
			". Secret values (AM resources' clientSecret, headers) are masked.",
		Example: "  gctl ai deployable get " + exampleAPI + "\n  gctl ai deployable get " + exampleAPI + " --section cors -o json",
		Args:    aicmd.ExactArgs("apiId"),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := aiop.OneOf("section", section, get...); err != nil {
				return err
			}

			kind := ""

			if section == "promotion-context" {
				t, err := f.AI().ResolveProxyType(args[0])
				if err != nil {
					return err
				}

				kind = t.Kind()
			}

			data, err := f.AI().DeployableSection(args[0], section, kind)
			if err != nil {
				return err
			}

			return aiop.PrintObject(f, data)
		},
	}

	cmd.Flags().StringVar(&section, "section", "general", "Section to show: "+strings.Join(get, ", "))
	cmdmeta.FlagEnum(cmd, "section", get...)
	cmdmeta.UntrustedOutputFields(cmd, "name", "description", "labels")

	return readLeaf(cmd)
}

func newSetCmd(f *factory.Factory) *cobra.Command {
	var (
		section, file string
		confirm       aicmd.ConfirmOpts
	)

	set := gamma.SortedSections(gamma.DeployableSetSections)
	cmd := &cobra.Command{
		Use:   "set <apiId>",
		Short: "Replace a settings section of an AI API",
		Long: "Replace one settings section of an LLM, MCP or A2A proxy with a JSON document (-f): " + strings.Join(set, ", ") +
			". The section is read first; when it already holds the document, nothing is sent. The resources section " +
			"carries credentials and can remove an authentication resource, so it is dangerous and needs --confirm; so " +
			"is a change that turns TLS checks off (trustAll true, verifyHostname false), makes the API PUBLIC, or " +
			"starts logging headers or payloads. A " +
			"document holding the redaction mask is refused (it would overwrite a secret). The change takes effect on " +
			"the gateway after a deployment ('gctl ai deployable request-deployment').",
		Example: "  gctl ai deployable set " + exampleAPI + " --section properties -f properties.json\n" +
			"  gctl ai deployable set " + exampleAPI + " --section cors -f cors.json --dry-run -o json",
		Args: aicmd.ExactArgs("apiId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSet(f, cmd, args[0], section, file, confirm)
		},
	}

	cmd.Flags().StringVar(&section, "section", "", "Section to replace (required): "+strings.Join(set, ", "))
	cmd.Flags().StringVarP(&file, "file", "f", "", "JSON document of the section (required); - reads stdin")
	cmdmeta.FlagEnum(cmd, "section", set...)
	writeLeaf(cmd, &confirm, cmdmeta.TierWrite, cmdmeta.TierDangerous, true)
	cmdmeta.SecurityRelevant(cmd)

	return cmd
}

func runSet(f *factory.Factory, cmd *cobra.Command, id, section, file string, confirm aicmd.ConfirmOpts) error {
	if err := aiop.OneOf("section", section, gamma.SortedSections(gamma.DeployableSetSections)...); err != nil {
		return err
	}

	if err := aiop.RequireFlag("file", file); err != nil {
		return err
	}

	body, err := aiop.ReadObject(file, cmd.InOrStdin())
	if err != nil {
		return err
	}

	if aiop.HasMask(body) {
		return aiop.MaskRefusal("the " + section + " document")
	}

	before, err := read(f.AI().DeployableSection(id, section, ""))
	if err != nil {
		return err
	}

	w := &aiop.Write{
		F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierWrite,
		Unchanged: aicmd.Action{ID: id, Status: "unchanged", Fields: map[string]any{"section": section}},
	}

	if aiop.Subset(body, before.m) {
		return w.Run(nil)
	}

	if section == "resources" {
		w.Tier = cmdmeta.TierDangerous
		w.Notes = append(w.Notes, "the resources section holds credentials and authentication resources")
	}

	if widened := widenings(section, before.m, body); len(widened) > 0 {
		w.Tier = cmdmeta.TierDangerous
		w.Notes = append(w.Notes, widened...)
	}

	if contains(securitySections, section) {
		w.Notes = append(w.Notes, "the "+section+" section changes who can reach the API or what is recorded about it")
	}

	segs := gamma.DeployableSetSections[section]
	w.Items = []aicmd.PlanItem{{
		Action: "set", Method: http.MethodPut, Path: dpath(id, segs...), Kind: "DeployableSection", ID: id,
		Description: section, BeforeDigest: aicmd.BeforeDigest(before.raw), BodyDigest: aicmd.BodyDigest(body),
	}}

	return w.Run(func() (aicmd.Action, error) {
		if _, err := f.AI().SetDeployableSection(id, section, body); err != nil {
			return aicmd.Action{}, err
		}

		after, err := read(f.AI().DeployableSection(id, section, ""))
		if err != nil {
			return aicmd.Action{}, err
		}

		if !aiop.Subset(body, after.m) {
			return aicmd.Action{}, aiop.Mismatch("section "+section, "the document", "different values")
		}

		return aicmd.Action{ID: id, Status: "updated", Fields: map[string]any{"section": section}}, nil
	})
}

// loggedContent are the analytics logging switches that put request and
// response content (personal data, credentials) into the logs.
var loggedContent = []string{"headers", "messageHeaders", "payload", "messagePayload", "messageMetadata"}

// widenings lists the changes of a section document that widen access or
// what is recorded, each of which makes the set dangerous (WP11-SEC-07):
// TLS checks turned off anywhere (trustAll true, verifyHostname or the v4
// hostnameVerifier false), the
// API made PUBLIC, and analytics starting to log headers or payloads.
func widenings(section string, before, after map[string]any) []string {
	var out []string

	walkBools(after, "", func(path, key string, v bool) {
		switch {
		case key == "trustAll" && v && boolAt(before, path) != true:
			out = append(out, path+" becomes true: the gateway trusts any TLS certificate")
		case (key == "verifyHostname" || key == "hostnameVerifier") && !v && boolAt(before, path) != false:
			out = append(out, path+" becomes false: the gateway stops checking TLS host names")
		}
	})

	if section == "general" && aiop.Str(after, "visibility") == "PUBLIC" && aiop.Str(before, "visibility") != "PUBLIC" {
		out = append(out, "visibility becomes PUBLIC: the API is listed for every portal user")
	}

	if section == "analytics" {
		for _, k := range loggedContent {
			p := "/logging/content/" + k
			if boolAt(after, p) == true && boolAt(before, p) != true {
				out = append(out, "analytics starts logging "+k+": request and response content (personal data, credentials) is recorded")
			}
		}
	}

	return out
}

// walkBools calls fn for every boolean of v with its JSON pointer and key.
func walkBools(v any, path string, fn func(path, key string, v bool)) {
	switch n := v.(type) {
	case map[string]any:
		for k, c := range n {
			if b, ok := c.(bool); ok {
				fn(path+"/"+k, k, b)

				continue
			}

			walkBools(c, path+"/"+k, fn)
		}
	case []any:
		for i, c := range n {
			walkBools(c, path+"/"+strconv.Itoa(i), fn)
		}
	}
}

// boolAt returns the boolean at a JSON pointer of v, or nil.
func boolAt(v any, path string) any {
	cur := v

	for _, seg := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		switch n := cur.(type) {
		case map[string]any:
			cur = n[seg]
		case []any:
			i, err := strconv.Atoi(seg)
			if err != nil || i < 0 || i >= len(n) {
				return nil
			}

			cur = n[i]
		default:
			return nil
		}
	}

	if b, ok := cur.(bool); ok {
		return b
	}

	return nil
}
