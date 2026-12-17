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

// Package apitool holds `gctl ai api-tool` (wp3-mcp): the API proxies that
// can become MCP tools, and the tool definitions generated from their
// OpenAPI pages.
package apitool

import (
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/mcpcli"
)

// NewAPIToolCmd builds the group.
func NewAPIToolCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("api-tool", "Generate MCP tools from API proxies", "api-tools")
	aicmd.ROHelp(cmd, "Browse the API proxies that can become MCP tools", "")
	cmd.AddCommand(newSourcesCmd(f), newGenerateCmd(f))

	return cmd
}

func newSourcesCmd(f *factory.Factory) *cobra.Command {
	var page aicmd.PageOpts

	cmd := &cobra.Command{
		Use:   "sources",
		Short: "List the API proxies that can become API tools",
		Long: "List the v4 HTTP proxy APIs that have an OpenAPI documentation page, so their operations can become " +
			"MCP tools ('api-tool generate', 'mcp-server tool import-from-apis') or workflow-tool sources.",
		Example: `  gctl ai api-tool sources --all -o json`,
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := page.Validate(); err != nil {
				return err
			}

			res, err := f.AI().ListAPIToolSources(gamma.ListOpts{Page: page.Page, PerPage: page.PerPage, All: page.All})
			if err != nil {
				return err
			}

			return aicmd.PrintList(f, aicmd.NewListEnvelope(res.Items, res.Page, res.PerPage, res.TotalCount, res.Truncated), []aicmd.Column{
				{Name: "name", Value: func(m map[string]any) string { return aicmd.Field(m, "name") }},
				{Name: "api-version", Value: func(m map[string]any) string { return aicmd.Field(m, "apiVersion") }},
				{Name: "plan-security", Value: func(m map[string]any) string { return joinStrings(m["planSecurityTypes"]) }},
				{Name: "id", Value: func(m map[string]any) string { return aicmd.Field(m, "id") }},
			})
		},
	}

	aicmd.AddPageFlags(cmd, &page)
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func joinStrings(v any) string {
	list, _ := v.([]any)
	out := ""

	for i, x := range list {
		s, _ := x.(string)
		if i > 0 {
			out += ","
		}

		out += s
	}

	return out
}

func newGenerateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts       aicmd.ConfirmOpts
		apis       []string
		gatewayURL string
	)

	cmd := &cobra.Command{
		Use:   "generate",
		Short: "Generate MCP tools from API proxies",
		Long: "Generate MCP tool definitions (with their gateway mappings) from the OpenAPI pages of API proxies. " +
			"Nothing is stored: feed the result to 'gctl ai mcp-server tool import-from-apis'. An API without an " +
			"OpenAPI page comes back with errors[].key missingOas. It is not in gctl-ro (a POST). Each result " +
			"gains target: the URL a studio serving these tools calls the API at, which AIM builds from the " +
			"environment's portal entrypoint and the API's context path. That entrypoint defaults to the placeholder host " +
			mcpcli.PlaceholderGatewayHost + ", a third-party domain: the plan and stderr warn, and --gateway-url shows the " +
			"targets with the URL to pass to 'mcp-studio create --gateway-url'.",
		Example: `  gctl ai api-tool generate --api 5a1c…-api-id --api 9d0e…-api-id -o json
  gctl ai api-tool generate --api 5a1c…-api-id --gateway-url http://localhost:8082 -o json`,
		Args: aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if len(apis) == 0 {
				return clierr.Usage("pass at least one --api <apiId>")
			}

			base, notes, err := targetBase(f, gatewayURL)
			if err != nil {
				return err
			}

			body := map[string][]string{"apiIds": apis}

			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts,
				Notes: append([]string{"stores nothing: the server reads each API's OpenAPI page and answers tool definitions"}, notes...),
				Items: []aicmd.PlanItem{{Action: "generate", Method: "POST", Path: mcpcli.Path(mcpcli.AIM, "catalog", "api-tools", "_generateCapabilities"),
					BodyDigest: aicmd.BodyDigest(body)}}}

			plan := w.Plan()

			ok, err := aicmd.Confirm(f, opts, plan)
			if err != nil || !ok {
				return err
			}

			raw, err := f.AI().GenerateAPIToolCapabilities(apis)
			if err != nil {
				return err
			}

			doc := mcpcli.Object(raw)
			if err = addTargets(f, doc, base); err != nil {
				return err
			}

			return mcpcli.PrintDocument(f, doc)
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	cmd.Flags().StringSliceVar(&apis, "api", nil, "API proxy id (repeatable)")
	cmd.Flags().StringVar(&gatewayURL, "gateway-url", "", "Gateway URL to show the targets with (default: the environment's portal entrypoint)")
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)
	cmdmeta.UntrustedOutputFields(cmd, "description")

	return cmd
}

// targetBase is the base of the API tool targets: --gateway-url, else the
// environment entrypoint (R2-C10, spike WP3-R2-1), with the plan notes.
func targetBase(f *factory.Factory, gatewayURL string) (string, []string, error) {
	if gatewayURL != "" {
		u, err := mcpcli.CheckGatewayURL(gatewayURL)
		if err != nil {
			return "", nil, err
		}

		return u, []string{"targets are shown with --gateway-url " + mcpcli.Endpoint(u) +
			"; a studio uses it only when created with the same --gateway-url"}, nil
	}

	ep, err := mcpcli.EnvEntrypoint(f)
	if err != nil {
		return "", nil, err
	}

	if !mcpcli.IsPlaceholderGateway(ep) {
		return ep, nil, nil
	}

	warn := mcpcli.PlaceholderWarning(ep)
	aicmd.NewPrinter(f).Warn("%s", warn)

	return ep, []string{warn}, nil
}

// addTargets sets target (base + the API's context path) on every result
// whose API has an HTTP listener path.
func addTargets(f *factory.Factory, doc map[string]any, base string) error {
	data, _ := doc["data"].([]any)

	for _, d := range data {
		m, ok := d.(map[string]any)
		if !ok || mcpcli.Str(m, "apiId") == "" {
			continue
		}

		raw, err := f.AI().APIDefinition(mcpcli.Str(m, "apiId"))
		if err != nil {
			return err
		}

		if p := contextPath(mcpcli.Object(raw)); p != "" && base != "" {
			// Endpoint drops user info, query and fragment (review SEC-WP3R2-03).
			m["target"] = mcpcli.Endpoint(base + strings.TrimRight(p, "/"))
		}
	}

	return nil
}

// contextPath is the first path of the API's HTTP listener.
func contextPath(api map[string]any) string {
	listeners, _ := api["listeners"].([]any)

	for _, l := range listeners {
		lm, _ := l.(map[string]any)
		if mcpcli.Str(lm, "type") != "HTTP" {
			continue
		}

		paths, _ := lm["paths"].([]any)
		for _, p := range paths {
			if pm, ok := p.(map[string]any); ok && mcpcli.Str(pm, "path") != "" {
				return mcpcli.Str(pm, "path")
			}
		}
	}

	return ""
}
