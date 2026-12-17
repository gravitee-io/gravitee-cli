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
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/template"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/automation"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

type bundleOpts struct {
	template string
	dir      string
	name     string
	force    bool
}

func newBundleCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("bundle", "Scaffold declarative manifest bundles", "bundles")
	aicmd.ROHelp(cmd, "Scaffold declarative manifest bundles locally", "")
	cmd.AddCommand(newBundleInitCmd(f))

	return cmd
}

func newBundleInitCmd(f *factory.Factory) *cobra.Command {
	opts := &bundleOpts{}

	cmd := &cobra.Command{
		Use:   "init",
		Short: "Write a starter manifest bundle",
		Long: `Write a starter bundle: one manifest per object, in apply order, ready for
'gctl ai apply -f <dir>' (and 'gctl ai delete -f <dir>' to tear it down).

Templates:
  proxy       Application + ApiV4Definition (PROXY, HTTP proxy, API_KEY plan) + Subscription
  llm-proxy   Application + ApiV4Definition (LLM_PROXY, API_KEY plan) + Subscription
  a2a         Application + ApiV4Definition (A2A_PROXY, API_KEY plan) + Subscription
  mcp-studio  CatalogMcpServer + McpProxy (STUDIO, FGA on, API_KEY plan)
  provider    AuthProfile + Provider (models, price), gctl reconcile kinds

Nothing is written to a server: bundle init reads the module list once and warns when the
current server lacks a module the template needs. Without -f the bundle is printed as one multi-document YAML; with
-f <dir> each file is created with mode 0600 and never overwritten (--force replaces).
Upstream hosts are example.com placeholders and secrets come from valueFrom: edit before applying.
The API templates are created STOPPED and UNPUBLISHED; their plans omit validation, which the
Automation API stores as AUTO (a plan with validation MANUAL makes the Subscription dangerous).

A bundle is an upsert by hrid: keep it in Git and promote the same directory from one environment
to the next with --context, or run it in CI: 'gctl ai diff -f <dir> --exit-code' (exit 10 when
changes are planned), then 'gctl ai apply -f <dir> --dry-run -o json' and
'gctl ai apply -f <dir> --confirm <token>'. A second apply of an unchanged bundle sends no write.`,
		Example: `gctl ai bundle init --template proxy --name team-a -f ./team-a
gctl ai bundle init --template llm-proxy --name team-a -f ./team-a
gctl ai diff -f ./team-a --context staging --exit-code
gctl ai bundle init --template provider`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runBundleInit(f, opts)
		},
	}

	cmd.Flags().StringVar(&opts.template, "template", "", "Template: "+strings.Join(templateNames(), ", "))
	cmd.Flags().StringVarP(&opts.dir, "filename", "f", "", "Directory to write the files into (default: print)")
	cmd.Flags().StringVar(&opts.name, "name", "example", "Base name for every object (letters, digits, '-')")
	cmd.Flags().BoolVar(&opts.force, "force", false, "Replace existing files")
	_ = cmd.MarkFlagRequired("template")
	cmdmeta.FlagEnum(cmd, "template", templateNames()...)

	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func templateNames() []string {
	names := make([]string, 0, len(bundleTemplates))
	for n := range bundleTemplates {
		names = append(names, n)
	}

	sort.Strings(names)

	return names
}

// bundleFile is one rendered file of a bundle.
type bundleFile struct {
	Name    string
	Content []byte
}

// renderBundle renders a template's files for a base name.
func renderBundle(tmpl, name string) ([]bundleFile, error) {
	files, ok := bundleTemplates[tmpl]
	if !ok {
		return nil, clierr.Usage("unknown template %q", clierr.Sanitize(tmpl)).
			WithHint("use one of " + strings.Join(templateNames(), ", "))
	}

	if !automation.ValidHrid(name+"-x") || strings.ContainsAny(name, "._") {
		return nil, clierr.Usage("--name must use letters, digits and '-' only")
	}

	out := make([]bundleFile, 0, len(files))

	for _, file := range files {
		t, err := template.New(file[0]).Parse(file[1])
		if err != nil {
			return nil, err
		}

		var b bytes.Buffer
		if err := t.Execute(&b, map[string]string{"Name": name}); err != nil {
			return nil, err
		}

		out = append(out, bundleFile{Name: file[0], Content: b.Bytes()})
	}

	return out, nil
}

// templateModules are the modules a template's kinds need.
var templateModules = map[string][]string{
	"proxy": {"apim"}, "llm-proxy": {"apim"}, "a2a": {"apim"}, "mcp-studio": {"aim"}, "provider": {"aim"},
}

// checkModules warns when the target server lacks a module the template
// needs (one read of the module list); scaffolding still happens.
func checkModules(f *factory.Factory, tmpl string) {
	p := aicmd.NewPrinter(f)

	caps, err := f.AI().Capabilities()
	if err != nil || caps == nil {
		p.Warn("the server's module list could not be read: the template was not checked against it")

		return
	}

	for _, m := range templateModules[tmpl] {
		if caps.Modules[m] == "" {
			p.Warn("the current server has no %s module: 'gctl ai apply' of this bundle will fail there", m)
		}
	}
}

func runBundleInit(f *factory.Factory, opts *bundleOpts) error {
	files, err := renderBundle(opts.template, opts.name)
	if err != nil {
		return err
	}

	checkModules(f, opts.template)

	if opts.dir == "" {
		if f.Quiet {
			return nil
		}

		parts := make([]string, len(files))
		for i, file := range files {
			parts[i] = strings.TrimRight(string(file.Content), "\n") + "\n"
		}

		_, err := f.IOStreams.Out.Write([]byte(strings.Join(parts, "---\n")))

		return err
	}

	if err := os.MkdirAll(opts.dir, 0o700); err != nil {
		return clierr.Usage("cannot create directory %s", opts.dir)
	}

	written := make([]string, 0, len(files))

	for _, file := range files {
		p := filepath.Join(opts.dir, file.Name)
		if err := writeNewFile(p, file.Content, opts.force); err != nil {
			return err
		}

		written = append(written, p)
	}

	return aicmd.PrintAction(f, aicmd.Action{ID: opts.template, Status: "written", Fields: map[string]any{
		"dir": opts.dir, "files": written, "next": "gctl ai apply -f " + opts.dir + " --dry-run",
	}})
}

// bundleTemplates maps a template to its files, in apply order. Values use
// {{.Name}}; hosts are example.com placeholders.
var bundleTemplates = map[string][][2]string{
	"proxy": {
		{"10-application.yaml", applicationTmpl},
		{"20-proxy.yaml", proxyTmpl},
		{"30-subscription.yaml", subscriptionTmpl("proxy")},
	},
	"llm-proxy": {
		{"10-application.yaml", applicationTmpl},
		{"20-llm-proxy.yaml", llmProxyTmpl},
		{"30-subscription.yaml", subscriptionTmpl("llm")},
	},
	"a2a": {
		{"10-application.yaml", applicationTmpl},
		{"20-a2a-proxy.yaml", a2aProxyTmpl},
		{"30-subscription.yaml", subscriptionTmpl("a2a")},
	},
	"mcp-studio": {
		{"10-catalog-mcp-server.yaml", catalogServerTmpl},
		{"20-mcp-studio.yaml", mcpStudioTmpl},
	},
	"provider": {
		{"10-auth-profile.yaml", authProfileTmpl},
		{"20-provider.yaml", providerTmpl},
	},
}

const applicationTmpl = `apiVersion: gravitee.io/v1alpha1
kind: Application
metadata:
  name: {{.Name}}-app
spec:
  hrid: {{.Name}}-app
  name: {{.Name}}-app
  description: Consumer application of {{.Name}}
  settings:
    app:
      type: simple
`

// proxyTmpl is a minimal valid PROXY ApiV4Definition (an HTTP proxy):
// plans are a list with mode STANDARD, the lifecycle state is set.
const proxyTmpl = `apiVersion: gravitee.io/v1alpha1
kind: ApiV4Definition
metadata:
  name: {{.Name}}-proxy
spec:
  hrid: {{.Name}}-proxy
  name: {{.Name}}-proxy
  version: "1.0"
  type: PROXY
  state: STOPPED
  lifecycleState: UNPUBLISHED
  listeners:
    - type: HTTP
      paths:
        - path: /{{.Name}}-proxy/
      entrypoints:
        - type: http-proxy
          qos: AUTO
  endpointGroups:
    - name: default-group
      type: http-proxy
      endpoints:
        - name: default
          type: http-proxy
          weight: 1
          inheritConfiguration: false
          configuration:
            target: https://api.example.com/
  plans:
    - hrid: {{.Name}}-proxy-plan
      name: {{.Name}}-proxy-plan
      mode: STANDARD
      status: PUBLISHED
      security:
        type: API_KEY
`

const llmProxyTmpl = `apiVersion: gravitee.io/v1alpha1
kind: ApiV4Definition
metadata:
  name: {{.Name}}-llm
spec:
  hrid: {{.Name}}-llm
  name: {{.Name}}-llm
  version: "1.0"
  type: LLM_PROXY
  state: STOPPED
  lifecycleState: UNPUBLISHED
  listeners:
    - type: HTTP
      paths:
        - path: /{{.Name}}-llm/
      entrypoints:
        - type: llm-proxy
          qos: AUTO
          configuration: {}
  endpointGroups:
    - name: default-group
      type: llm-proxy
      endpoints:
        - name: default
          type: llm-proxy
          weight: 1
          inheritConfiguration: false
          configuration:
            provider: OPEN_AI_COMPATIBLE
            target: https://llm.example.com/v1
            authentication:
              type: NONE
            models:
              - name: example-model
                inputPrice: 0
                outputPrice: 0
  plans:
    - hrid: {{.Name}}-llm-plan
      name: {{.Name}}-llm-plan
      mode: STANDARD
      status: PUBLISHED
      security:
        type: API_KEY
`

const a2aProxyTmpl = `apiVersion: gravitee.io/v1alpha1
kind: ApiV4Definition
metadata:
  name: {{.Name}}-a2a
spec:
  hrid: {{.Name}}-a2a
  name: {{.Name}}-a2a
  version: "1.0"
  type: A2A_PROXY
  state: STOPPED
  lifecycleState: UNPUBLISHED
  listeners:
    - type: HTTP
      paths:
        - path: /{{.Name}}-a2a/
      entrypoints:
        - type: a2a-proxy
          qos: AUTO
          configuration: {}
  endpointGroups:
    - name: default-group
      type: a2a-proxy
      endpoints:
        - name: default
          type: a2a-proxy
          weight: 1
          inheritConfiguration: false
          configuration:
            target: https://agent.example.com/a2a
            upstreamAuth:
              type: passthrough
  plans:
    - hrid: {{.Name}}-a2a-plan
      name: {{.Name}}-a2a-plan
      mode: STANDARD
      status: PUBLISHED
      security:
        type: API_KEY
`

func subscriptionTmpl(api string) string {
	return `apiVersion: gravitee.io/v1alpha1
kind: Subscription
metadata:
  name: {{.Name}}-sub
spec:
  apiHrid: {{.Name}}-` + api + `
  hrid: {{.Name}}-sub
  applicationHrid: {{.Name}}-app
  planHrid: {{.Name}}-` + api + `-plan
`
}

const catalogServerTmpl = `apiVersion: gravitee.io/v1alpha1
kind: CatalogMcpServer
metadata:
  name: {{.Name}}-mcp
spec:
  hrid: {{.Name}}-mcp
  entityId: mcp-server.{{.Name}}
  connection:
    endpoint: https://mcp.example.com/mcp/
    transport: HTTP
    auth:
      type: NONE
`

const mcpStudioTmpl = `apiVersion: gravitee.io/v1alpha1
kind: McpProxy
metadata:
  name: {{.Name}}-studio
spec:
  hrid: {{.Name}}-studio
  entityId: mcp-proxy.{{.Name}}-studio
  name: {{.Name}}-studio
  contextPath: /{{.Name}}-studio
  mode: STUDIO
  studio:
    tools:
      - server: {{.Name}}-mcp
        tool: example_tool
    upstreamAuth:
      - server: {{.Name}}-mcp
        auth:
          type: NONE
    enableFGA: true
  plans:
    - name: {{.Name}}-plan
      security:
        type: API_KEY
        source: HEADER
`

const authProfileTmpl = `apiVersion: gctl.gravitee.io/v1alpha1
kind: AuthProfile
metadata:
  name: {{.Name}}-credential
spec:
  name: {{.Name}}-credential
  strategy: BEARER
  credentials:
    type: bearer
    token:
      valueFrom:
        env: LLM_API_TOKEN
`

const providerTmpl = `apiVersion: gctl.gravitee.io/v1alpha1
kind: Provider
metadata:
  name: {{.Name}}-provider
spec:
  name: {{.Name}}-provider
  slug: {{.Name}}-provider
  visibility: RESTRICTED
  connection:
    type: openai-compatible
    targetUri: https://llm.example.com/v1
  authProfileId:
    valueFrom:
      ref:
        kind: AuthProfile
        name: {{.Name}}-credential
        field: id
  models:
    - name: example-model
      taskType: CHAT
      pricingOverride:
        currency: USD
        inputPer1M: 1.5
        outputPer1M: 2
`
