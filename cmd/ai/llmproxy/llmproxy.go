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

// Package llmproxy holds `gctl ai llm-proxy`: LLM proxies (APIM v4 APIs of
// type LLM_PROXY), read through AIM, deployed through management v2, and
// created, imported, edited and deleted through the AIM routes the console
// uses.
package llmproxy

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aileaf"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

// NewLLMProxyCmd builds the group.
func NewLLMProxyCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("llm-proxy", "Manage LLM proxies", "llm-proxies", "llmp")
	aicmd.ROHelp(cmd, "Browse LLM proxies", "")

	cmd.AddCommand(
		newListCmd(f), newGetCmd(f), newDeployCmd(f), newStatsCmd(f), newCreateCmd(f), newSchemaCmd(f),
		newImportCmd(f), newReimportCmd(f), newExportCmd(f), newDuplicateCmd(f), newSetCmd(f),
		newDeleteCmd(f), newSnippetCmd(f),
	)

	return cmd
}

// Path is the display path of an LLM proxy in plans.
func Path(id string) string {
	return "{AIM}/llm-proxies/" + id
}

func newListCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.PageOpts

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List LLM proxies",
		Long: "List the LLM proxies AIM serves. AIM hides some LLM_PROXY APIs that management v2 lists; when v2 has " +
			"more, one stderr line says so. A --page past the end is an empty page (exit 0).",
		Example: `  gctl ai llm-proxy list
  gctl ai llm-proxy list --all -o json`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			env, err := kit.ListEnvelope(opts, f.AI().ListLLMProxies)
			if err != nil {
				return err
			}

			if err := aicmd.PrintList(f, env, []aicmd.Column{
				kit.Col("name", "name"), kit.Col("status", "status"), kit.Col("routing", "routing"),
				kit.Col("models", "modelCount"), kit.Col("context-path", "contextPath"), kit.Col("id", "id"),
			}); err != nil {
				return err
			}

			hintHidden(f, env.Pagination.TotalCount)

			return nil
		},
	}

	aicmd.AddPageFlags(cmd, &opts)
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma, cmdmeta.SurfaceManagement)

	return cmd
}

// hintHidden prints one stderr line when management v2 lists more LLM_PROXY
// APIs than AIM does (research #2). A failure to count is silent.
func hintHidden(f *factory.Factory, aim int) {
	all, err := f.AI().ListAIAPIs()
	if err != nil {
		return
	}

	v2 := 0

	for _, raw := range all.Items {
		var api struct {
			Type string `json:"type"`
		}

		if json.Unmarshal(raw, &api) == nil && api.Type == "LLM_PROXY" {
			v2++
		}
	}

	if v2 > aim {
		aicmd.NewPrinter(f).Hint("management v2 lists %d LLM_PROXY APIs, AIM lists %d: AIM hides %d (see 'gctl apim api list')", v2, aim, v2-aim)
	}
}

func newGetCmd(f *factory.Factory) *cobra.Command {
	var section string

	cmd := &cobra.Command{
		Use:   "get <apiId>",
		Short: "Show an LLM proxy, or one section of it (secrets redacted)",
		Long: "Show an LLM proxy, or one section of it with --section. Every 'llm-proxy set' section name works " +
			"here and prints a body that 'set --section <same name> -f' takes back unchanged: providers and " +
			"endpoint-group:<name> print the body set compares and sends, entrypoints, flows and guardrails the " +
			"stored section. endpoint-groups and plans are read-only. A provider credential prints masked: a masked " +
			"body is refused by set, so put the real value (or a secret:// reference) back first.",
		Example: `  gctl ai llm-proxy get 9f0a1b2c-3d4e-4f50-8a6b-7c8d9e0f1a2b
  gctl ai llm-proxy get 9f0a1b2c-3d4e-4f50-8a6b-7c8d9e0f1a2b --section flows -o json
  gctl ai llm-proxy get 9f0a1b2c-3d4e-4f50-8a6b-7c8d9e0f1a2b --section providers -o json > providers.json`,
		Args: kit.IDArgs("api id"),
		RunE: func(_ *cobra.Command, args []string) error {
			if section == "" {
				raw, err := f.AI().GetLLMProxy(args[0])
				if err != nil {
					return err
				}

				return kit.PrintDoc(f, raw)
			}

			return printSection(f, args[0], section)
		},
	}

	cmd.Flags().StringVar(&section, "section", "", "Show one section instead of the proxy: "+getSections)
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// getSections are the --section names of get: every set name, and the
// read-only sections.
const getSections = "providers | endpoint-group:<name> | entrypoints | flows | guardrails | endpoint-groups | plans"

// printSection prints one section. The sections whose set body differs
// from the stored document (providers, endpoint-group:<name>) print the
// projection set compares and sends, so get and set round-trip.
func printSection(f *factory.Factory, id, name string) error {
	if name == "providers" || strings.HasPrefix(name, "endpoint-group:") {
		sec, err := section(f, id, name)
		if err != nil {
			return err
		}

		raw, err := sec.Read()
		if err != nil {
			return err
		}

		cur, err := kit.Decode(raw)
		if err != nil {
			return err
		}

		projected, err := sec.Project(cur)
		if err != nil {
			return err
		}

		return kit.PrintValue(f, projected)
	}

	if !contains(gamma.LLMReadSections, name) {
		return clierr.Usage("unknown --section %q", clierr.Sanitize(name)).
			WithHint("allowed values are " + strings.ReplaceAll(getSections, " | ", ", "))
	}

	raw, err := f.AI().LLMProxySection(id, name)
	if err != nil {
		return err
	}

	return kit.PrintDoc(f, raw)
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}

	return false
}

func newStatsCmd(f *factory.Factory) *cobra.Command {
	var w aicmd.Window

	cmd := &cobra.Command{
		Use:   "stats <apiId>",
		Short: "Show request counts and status ranges of an LLM proxy (management v2 analytics)",
		Long: "Show the request count and the response status ranges of an LLM proxy over a window, read from " +
			"management v2 analytics (never from AIM /stats, which under-counts). The document is the one of " +
			"'mcp-proxy stats': {id, from, to, requests, statusRanges: {1xx, 2xx, 3xx, 4xx, 5xx, unknown}}.",
		Example: `  gctl ai llm-proxy stats 9f0a1b2c-3d4e-4f50-8a6b-7c8d9e0f1a2b --since 7d -o json`,
		Args:    kit.IDArgs("api id"),
		RunE: func(_ *cobra.Command, args []string) error {
			from, to, err := w.Resolve(nowFunc())
			if err != nil {
				return err
			}

			count, err := f.AI().RequestsCount(args[0], from, to)
			if err != nil {
				return err
			}

			ranges, err := f.AI().StatusRanges(args[0], from, to)
			if err != nil {
				return err
			}

			out, err := aicmd.NewProxyStats(args[0], from, to, count, ranges)
			if err != nil {
				return err
			}

			return kit.PrintValue(f, out)
		},
	}

	aicmd.AddWindowFlags(cmd, &w)
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	return cmd
}

func newSchemaCmd(f *factory.Factory) *cobra.Command {
	var source string

	cmd := &cobra.Command{
		Use:   "schema",
		Short: "Show the LLM proxy connector schemas (provider, entrypoint, shared configuration)",
		Long: "Show the JSON schemas the console builds LLM proxies from. --source gives the schema of a provider " +
			"backed by one catalog source (the credentials and model overrides it takes).",
		Example: `  gctl ai llm-proxy schema -o json
  gctl ai llm-proxy schema --source 5d6e7f80-91a2-4b3c-8d4e-5f6a7b8c9d0e`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			raw, err := f.AI().LLMProxySchema(source)
			if err != nil {
				return err
			}

			return aileaf.PrintSchema(f, raw)
		},
	}

	cmd.Flags().StringVar(&source, "source", "", "Catalog source id (catalog-backed provider schema)")
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func newExportCmd(f *factory.Factory) *cobra.Command {
	var (
		out   string
		force bool
	)

	cmd := &cobra.Command{
		Use:   "export <apiId>",
		Short: "Export an LLM proxy definition (secrets redacted)",
		Long: "Export the definition envelope ({api, plans, gamma, …}) the console exports, redacted: a secret reads " +
			"as ********, and 'import' refuses a body that still carries one, so put the real value or a secret:// " +
			"reference back before importing. -f writes it to a new file (mode 0600).",
		Example: `  gctl ai llm-proxy export 9f0a1b2c-3d4e-4f50-8a6b-7c8d9e0f1a2b -f proxy.json`,
		Args:    kit.IDArgs("api id"),
		RunE: func(_ *cobra.Command, args []string) error {
			raw, err := f.AI().ExportLLMProxy(args[0])
			if err != nil {
				return err
			}

			if out == "" {
				return kit.PrintDoc(f, raw)
			}

			v, err := kit.Decode(raw)
			if err != nil {
				return err
			}

			doc, err := aicmd.EncodeJSON(v)
			if err != nil {
				return err
			}

			n, err := kit.WriteNewFile(out, doc, force)
			if err != nil {
				return clierr.Usage("%s", clierr.Sanitize(err.Error()))
			}

			return kit.Done(f, args[0], "exported", map[string]any{"path": out, "bytes": n})
		},
	}

	cmd.Flags().StringVarP(&out, "file", "f", "", "Write the export to this new file (mode 0600) instead of stdout")
	cmd.Flags().BoolVar(&force, "force", false, "Overwrite an existing file (never a symlink)")
	cmdmeta.MarkRead(cmd)
	// A proxy export carries the upstream provider credentials; redaction
	// would be their only guard in gctl-ro.
	cmdmeta.ExcludeFromRO(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func newSnippetCmd(f *factory.Factory) *cobra.Command {
	var sdk string

	cmd := &cobra.Command{
		Use:   "snippet <apiId>",
		Short: "Print a client snippet for calling an LLM proxy",
		Long: "Print a snippet that calls the proxy with the OpenAI or Anthropic SDK, or curl. The base URL is the " +
			"proxy's exposed URL (no /v1 suffix is added) and the API key header is the portal's. The key itself is " +
			"a placeholder ($GRAVITEE_API_KEY); gctl never prints one.",
		Example: `  gctl ai llm-proxy snippet 9f0a1b2c-3d4e-4f50-8a6b-7c8d9e0f1a2b --sdk openai -o table`,
		Args:    kit.IDArgs("api id"),
		RunE: func(_ *cobra.Command, args []string) error {
			return runSnippet(f, args[0], sdk)
		},
	}

	cmd.Flags().StringVar(&sdk, "sdk", "curl", "Client the snippet uses")
	cmdmeta.FlagEnum(cmd, "sdk", "openai", "anthropic", "curl")
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma, cmdmeta.SurfaceManagement)

	return cmd
}

func runSnippet(f *factory.Factory, id, sdk string) error {
	if sdk != "openai" && sdk != "anthropic" && sdk != "curl" {
		return clierr.Usage("--sdk must be openai, anthropic or curl")
	}

	raw, err := f.AI().LLMProxySection(id, "entrypoints")
	if err != nil {
		return err
	}

	ep, err := kit.Object(raw)
	if err != nil {
		return err
	}

	urls, _ := ep["exposedUrls"].([]any)
	if len(urls) == 0 {
		return clierr.Invalid("the proxy exposes no URL (is it deployed and started?)")
	}

	base, _ := urls[0].(string)
	header := "X-Gravitee-Api-Key"

	if sraw, serr := f.AI().EnvironmentSettings(); serr == nil {
		if s, perr := kit.Object(sraw); perr == nil {
			if portal, _ := s["portal"].(map[string]any); kit.Str(portal, "apikeyHeader") != "" {
				header = kit.Str(portal, "apikeyHeader")
			}
		}
	}

	if err = snippetSafe(base, header); err != nil {
		return err
	}

	text := snippet(sdk, base, header)
	p := aicmd.NewPrinter(f)

	if aicmd.IsStructured(p.Format()) {
		return p.Value(map[string]any{"id": id, "sdk": sdk, "baseUrl": base, "apiKeyHeader": header, "snippet": text})
	}

	if f.Quiet {
		return nil
	}

	_, err = f.IOStreams.Out.Write([]byte(aicmd.Cell(base) + "\n\n" + sanitizeLines(text)))

	return err
}

func sanitizeLines(s string) string {
	out := ""

	for _, line := range splitLines(s) {
		out += aicmd.Cell(line) + "\n"
	}

	return out
}

func splitLines(s string) []string {
	var lines []string

	start := 0

	for i := range len(s) {
		if s[i] == '\n' {
			lines = append(lines, s[start:i])
			start = i + 1
		}
	}

	if start < len(s) {
		lines = append(lines, s[start:])
	}

	return lines
}

// headerNameRE is an RFC 7230 token without the characters a shell gives a
// meaning to ($ & ' ` |).
var headerNameRE = regexp.MustCompile("^[A-Za-z0-9!#%*+.^_~-]+$")

// snippetSafe refuses (exit 7) a server-supplied base URL or API-key header
// name that is not a plain http(s) URL or header token: the snippet is code
// meant to be pasted and run, so a crafted value must never reach it.
func snippetSafe(base, header string) error {
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil ||
		strings.ContainsAny(base, "$`\"'\\;|&<>(){} \t\r\n") || hasControl(base) {
		return clierr.Invalid("the proxy's exposed URL %q is not a plain http(s) URL; no snippet is printed", clierr.Sanitize(base))
	}

	if !headerNameRE.MatchString(header) {
		return clierr.Invalid("the portal API-key header name %q is not a plain header token; no snippet is printed", clierr.Sanitize(header))
	}

	return nil
}

func hasControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r > 0x7e {
			return true
		}
	}

	return false
}

// shellQuote single-quotes a shell word; a quote inside closes the quoting,
// adds an escaped quote and reopens it.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func snippet(sdk, base, header string) string {
	switch sdk {
	case "openai":
		return fmt.Sprintf(`from openai import OpenAI
import os

client = OpenAI(
    base_url=%q,
    api_key="unused",
    default_headers={%q: os.environ["GRAVITEE_API_KEY"]},
)
resp = client.chat.completions.create(model="<provider>:<model>", messages=[{"role": "user", "content": "Hello"}])
print(resp.choices[0].message.content)
`, base, header)
	case "anthropic":
		return fmt.Sprintf(`from anthropic import Anthropic
import os

client = Anthropic(
    base_url=%q,
    api_key="unused",
    default_headers={%q: os.environ["GRAVITEE_API_KEY"]},
)
msg = client.messages.create(model="<provider>:<model>", max_tokens=256, messages=[{"role": "user", "content": "Hello"}])
print(msg.content[0].text)
`, base, header)
	default:
		return fmt.Sprintf(`curl -s %s \
  -H 'Content-Type: application/json' \
  -H %s"$GRAVITEE_API_KEY" \
  -d '{"model": "<provider>:<model>", "messages": [{"role": "user", "content": "Hello"}]}'
`, shellQuote(base+"/chat/completions"), shellQuote(header+": "))
	}
}
