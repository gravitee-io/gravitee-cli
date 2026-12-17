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

package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

const createLong = `Create an API, either from flags (a V4 HTTP proxy) or from a JSON definition
(the management v2 CreateApi body) read from a file or stdin.

Flags (V4 PROXY, HTTP proxy entrypoint and endpoint):
  --name, --context-path and --target are required; --http-proxy names the
  type explicitly (it is the only type the flags build). gctl first asks the
  server whether the context path is free (nothing is stored) and exits 6
  without creating anything when another API uses it, so a re-run never
  creates a second API. --dry-run prints the body and the path check, and
  sends no write. The API is created stopped, with no plan: add one with
  'gctl apim plan create --api <id> --type KEY_LESS' (see its --help).

--tag (repeatable, both forms) sets the API's sharding tags: the key or id of a
sharding tag of the organization ('gctl apim tag list'); an unknown tag is exit
5 before any write. A gateway started with sharding tags deploys only the APIs
that share one of its tags, so an API with no tag is served only by gateways
without tags. After the create, gctl compares the API's tags with the running
gateways and warns on stderr when none of them would deploy it.

--example prints the minimal V4 PROXY body below, ready for -f:

` + apiSkeleton + `

` + declarativeHelp + flowConditionHelp

// apiSkeleton is the minimal V4 PROXY CreateApi body (--example, help).
const apiSkeleton = `  {
    "name": "weather",
    "apiVersion": "1.0",
    "definitionVersion": "V4",
    "type": "PROXY",
    "listeners": [{"type": "HTTP", "paths": [{"path": "/weather/"}],
                   "entrypoints": [{"type": "http-proxy"}]}],
    "endpointGroups": [{"name": "default-group", "type": "http-proxy",
                        "endpoints": [{"name": "default", "type": "http-proxy",
                                       "configuration": {"target": "https://api.example.com"}}]}]
  }`

type createFlags struct {
	file        string
	name        string
	contextPath string
	target      string
	apiVersion  string
	description string
	httpProxy   bool
	example     bool
	dryRun      bool
	tags        []string
}

func (c *createFlags) flagMode(cmd *cobra.Command) bool {
	for _, n := range []string{"name", "context-path", "target", "api-version", "description", "http-proxy"} {
		if cmd.Flags().Changed(n) {
			return true
		}
	}

	return false
}

func newCreateCmd(f *factory.Factory) *cobra.Command {
	opts := &createFlags{}

	cmd := &cobra.Command{
		Use:   "create [-f <file> | --name <name> --context-path <path> --target <url>]",
		Short: "Create an API from flags, a JSON file or stdin",
		Long:  createLong,
		Example: `  gctl apim api create --name weather --context-path /weather/ --target https://api.example.com
  gctl apim api create --http-proxy --name weather --context-path /weather/ --target https://api.example.com --dry-run -o json
  gctl apim api create --name weather --context-path /weather/ --target https://api.example.com --tag internal
  gctl apim api create --example > api.json
  gctl apim api create -f api-definition.json
  envsubst < api-definition.json | gctl apim api create`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if opts.example {
				if opts.flagMode(cmd) || opts.file != "" || opts.dryRun || len(opts.tags) > 0 {
					return usageErr("--example cannot be combined with other flags")
				}

				_, err := fmt.Fprintln(f.IOStreams.Out, skeletonJSON())

				return err
			}

			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			if opts.flagMode(cmd) {
				if opts.file != "" {
					return usageErr("-f cannot be combined with --name, --context-path or --target")
				}

				return runCreateFromFlags(f, opts)
			}

			if opts.dryRun {
				return usageErr("--dry-run applies to the flag form (--name, --context-path, --target)").
					WithHint("check a JSON definition with 'gctl apim api import -f <file> --dry-run' or 'gctl ai apply --dry-run'")
			}

			return runCreate(f, opts.file, opts.tags)
		},
	}

	cmd.Flags().StringVarP(&opts.file, "file", "f", "", "Path to a JSON file (optional - reads from stdin if omitted)")
	cmd.Flags().StringVar(&opts.name, "name", "", "API name (flag form)")
	cmd.Flags().StringVar(&opts.contextPath, "context-path", "", "Context path, e.g. /weather/ (flag form)")
	cmd.Flags().StringVar(&opts.target, "target", "", "Backend URL the endpoint calls, http or https (flag form)")
	cmd.Flags().StringVar(&opts.apiVersion, "api-version", "1.0", "API version label (flag form)")
	cmd.Flags().StringVar(&opts.description, "description", "", "API description (flag form)")
	cmd.Flags().BoolVar(&opts.httpProxy, "http-proxy", false, "Build a V4 HTTP proxy (the flag form's only type; optional)")
	cmd.Flags().BoolVar(&opts.example, "example", false, "Print a minimal V4 PROXY definition for -f and exit")
	cmd.Flags().BoolVar(&opts.dryRun, "dry-run", false, "Flag form: print the body and the context path check, send no write")
	cmd.Flags().StringSliceVar(&opts.tags, "tag", nil, "Sharding tag key or id of the new API (repeatable)")

	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	return cmd
}

// skeletonJSON is apiSkeleton as compact, valid JSON.
func skeletonJSON() string {
	var v any
	_ = json.Unmarshal([]byte(apiSkeleton), &v)

	out, _ := json.MarshalIndent(v, "", "  ")

	return string(out)
}

// proxyBody builds the V4 PROXY CreateApi body of the flag form.
func proxyBody(o *createFlags) (map[string]any, string, error) {
	name := strings.TrimSpace(o.name)
	if name == "" {
		return nil, "", usageErr("--name is required in the flag form")
	}

	path := strings.TrimSpace(o.contextPath)
	if !strings.HasPrefix(path, "/") || strings.ContainsAny(path, " ?#") {
		return nil, "", usageErr("--context-path must start with / and hold no space, ? or #, got %q", path)
	}

	if !strings.HasSuffix(path, "/") {
		path += "/"
	}

	u, err := url.Parse(strings.TrimSpace(o.target))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, "", usageErr("--target must be an absolute http or https URL")
	}

	body := map[string]any{
		"name": name, "apiVersion": o.apiVersion, "definitionVersion": "V4", "type": "PROXY",
		"listeners": []any{map[string]any{
			"type": "HTTP", "paths": []any{map[string]any{"path": path}},
			"entrypoints": []any{map[string]any{"type": "http-proxy"}},
		}},
		"endpointGroups": []any{map[string]any{
			"name": "default-group", "type": "http-proxy",
			"endpoints": []any{map[string]any{
				"name": "default", "type": "http-proxy", "configuration": map[string]any{"target": u.String()},
			}},
		}},
	}

	if o.description != "" {
		body["description"] = o.description
	}

	return body, path, nil
}

func runCreateFromFlags(f *factory.Factory, o *createFlags) error {
	body, path, err := proxyBody(o)
	if err != nil {
		return err
	}

	keys, err := apim.ResolveTagKeys(f.APIM(), o.tags)
	if err != nil {
		return err
	}

	if len(keys) > 0 {
		body["tags"] = keys
	}

	free, reason, err := f.APIM().VerifyAPIPaths("", []string{path})
	if err != nil {
		return err
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if o.dryRun {
		plan := map[string]any{
			"dryRun": true, "action": "create", "method": "POST", "path": apiCollectionPath(f),
			"body": body, "contextPath": path, "contextPathFree": free,
		}
		if !free {
			plan["reason"] = reason
		}

		if f.OutputFormat == printer.FormatTable {
			p.PrintMessage("Would create the V4 PROXY API %q at %s (target %s).", body["name"], path, o.target)
			p.PrintMessage("Context path free: %v%s", free, reasonSuffix(reason))

			if len(keys) > 0 {
				p.PrintMessage("Sharding tags: %s", strings.Join(keys, ", "))
			}

			return nil
		}

		return p.PrintDetail(plan)
	}

	if !free {
		return pathTakenErr(path, reason)
	}

	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}

	data, err := f.APIM().CreateAPI(raw)
	if err != nil {
		return definitionError(err)
	}

	warnCreatedTags(f, data)

	if f.OutputFormat != printer.FormatTable {
		return p.PrintDetail(data)
	}

	if err := printAPICreateDetail(p, data); err != nil {
		return err
	}

	p.PrintMessage("Next: add a plan ('gctl apim plan create --api <id> --type KEY_LESS'), then deploy and start the API.")

	return nil
}

func reasonSuffix(reason string) string {
	if reason == "" {
		return ""
	}

	return " (" + reason + ")"
}

func runCreate(f *factory.Factory, file string, tags []string) error {
	body, err := readJSONInput(f, file)
	if err != nil {
		return err
	}

	var doc any
	if json.Unmarshal(body, &doc) == nil {
		if cerr := apim.CheckSharedPolicyGroupRefs(f.APIM(), doc); cerr != nil {
			return cerr
		}
	}

	if body, err = withTags(f, body, tags); err != nil {
		return err
	}

	data, err := f.APIM().CreateAPI(body)
	if err != nil {
		return definitionError(err)
	}

	warnCreatedTags(f, data)

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if f.OutputFormat != printer.FormatTable {
		return p.PrintDetail(data)
	}

	return printAPICreateDetail(p, data)
}

func printAPICreateDetail(p *printer.Printer, data []byte) error {
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return fmt.Errorf("failed to parse response: %w", err)
	}

	for _, field := range []struct{ label, key string }{
		{"Name", "name"},
		{"ID", "id"},
		{"Status", "state"},
		{"Definition", "definitionVersion"},
		{"Type", "type"},
	} {
		if v, ok := m[field.key]; ok && v != nil {
			p.PrintMessage("%-16s%v", field.label+":", v)
		}
	}

	return nil
}

// withTags sets the resolved --tag keys on a JSON definition; no --tag
// leaves it as read.
func withTags(f *factory.Factory, body json.RawMessage, tags []string) (json.RawMessage, error) {
	if len(tags) == 0 {
		return body, nil
	}

	keys, err := apim.ResolveTagKeys(f.APIM(), tags)
	if err != nil {
		return nil, err
	}

	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()

	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, usageErr("--tag needs a JSON object definition: %v", err)
	}

	doc["tags"] = keys

	return json.Marshal(doc)
}

// warnCreatedTags warns on stderr when no running gateway would deploy the
// new API (best effort: a failed read, or no gateway at all, prints
// nothing; deploy warns again).
func warnCreatedTags(f *factory.Factory, created []byte) {
	var api map[string]any
	if json.Unmarshal(created, &api) != nil {
		return
	}

	instances, err := apim.RunningInstances(f.APIM())
	if err != nil || len(instances) == 0 {
		return
	}

	if w := gatewayTagWarning(stringList(api["tags"]), instances); w != "" {
		fmt.Fprintln(f.IOStreams.Err, "Warning: "+w)
	}
}
