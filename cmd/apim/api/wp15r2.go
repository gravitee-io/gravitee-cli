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
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
)

func usageErr(format string, args ...any) *clierr.Error {
	return clierr.Usage(format, args...)
}

func apiCollectionPath(f *factory.Factory) string {
	return client.V2Path(f.Resolved.Env, "apis")
}

// serverFields reads technicalCode, message and parameters of an error body.
func serverFields(apiErr *client.APIError) (code, message string, params map[string]any) {
	var body struct {
		Parameters    map[string]any `json:"parameters"`
		TechnicalCode string         `json:"technicalCode"`
		Message       string         `json:"message"`
	}

	_ = json.Unmarshal(apiErr.Body, &body)

	return body.TechnicalCode, body.Message, body.Parameters
}

// definitionError turns the server answers that mean "this definition
// cannot be stored" into clear errors: an unknown plugin (404
// plugin.notFound, spikes WP15-R2) is an invalid definition, not a missing
// resource; a context path in use (400 "Path [...] already exists") is a
// conflict. Every other error is returned unchanged.
func definitionError(err error) error {
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) {
		return err
	}

	code, message, params := serverFields(apiErr)

	switch {
	case apiErr.Status == 404 && code == "plugin.notFound":
		plugin := ""
		for _, v := range params {
			if s, ok := v.(string); ok {
				plugin = s

				break
			}
		}

		return clierr.Invalid("invalid definition: it names a plugin this APIM does not have%s", quoted(plugin)).
			WithHint("list the installed plugins with 'gctl apim plugin list'; a plugin's configuration schema: 'gctl apim plugin schema <id>'").
			WithCause(err)
	case apiErr.Status == 400 && strings.HasPrefix(message, "Path [") && strings.HasSuffix(message, "already exists"):
		return clierr.Conflict("a context path of this definition is already used by another API; nothing was created").
			WithHint("find the API with 'gctl apim api list', or change the context path").
			WithCause(err)
	}

	return err
}

func quoted(s string) string {
	if s == "" {
		return ""
	}

	return fmt.Sprintf(" (%q)", clierr.Sanitize(s))
}

// pathTakenErr is the exit-6 refusal of a taken context path. The server's
// reason is untrusted text: it goes to error.details.reason, never into the
// hint (SEC-10).
func pathTakenErr(path, reason string) error {
	msg := fmt.Sprintf("context path %s is already used by another API; nothing was created", clierr.Sanitize(path))

	details := map[string]any{"contextPath": path}
	if r := strings.TrimSpace(reason); r != "" {
		details["reason"] = clierr.Sanitize(r)
	}

	return clierr.Conflict("%s", msg).
		WithHint("find the API with 'gctl apim api list', or change the context path").
		WithDetails(details)
}

// resolveValidID resolves an id or context path and refuses an id that is
// not a safe path segment ('.', '..', '/', controls): it is placed in a
// request path, and url.PathEscape leaves a dot segment as it is (SEC-09).
func resolveValidID(f *factory.Factory, arg string) (string, error) {
	id, err := f.APIM().ResolveAPI(arg)
	if err != nil {
		return "", err
	}

	if verr := client.ValidateID(id); verr != nil {
		return "", usageErr("invalid API id: %s", verr.Error())
	}

	return id, nil
}

// readJSONInput reads a JSON document from a file or stdin and registers
// the values under its secret keys (endpoint credentials, resource
// secrets) as known secrets, so a server error that echoes one is
// scrubbed from every error line and envelope (SEC-03).
func readJSONInput(f *factory.Factory, file string) (json.RawMessage, error) {
	body, err := cmdutil.ReadJSONInput(file, f.IOStreams.In)
	if err != nil {
		return nil, err
	}

	aiop.RegisterSecretsJSON(body)

	return body, nil
}

// isExportEnvelope reports whether doc is the management v2 export envelope
// ({api, plans, pages, ...}) rather than an API object.
func isExportEnvelope(doc map[string]any) bool {
	_, hasAPI := doc["api"].(map[string]any)
	_, hasDefinitionVersion := doc["definitionVersion"]

	return hasAPI && !hasDefinitionVersion
}

// listenerPaths returns the HTTP listener paths of an API object.
func listenerPaths(api map[string]any) []string {
	var out []string

	listeners, _ := api["listeners"].([]any)
	for _, l := range listeners {
		lm, _ := l.(map[string]any)
		paths, _ := lm["paths"].([]any)

		for _, p := range paths {
			pm, _ := p.(map[string]any)
			if s, ok := pm["path"].(string); ok && s != "" {
				out = append(out, s)
			}
		}
	}

	return out
}

// changedFields lists the top-level keys whose value differs between the
// current API and the new body (ignoring server-managed keys).
func changedFields(current, next map[string]any) []string {
	ignore := map[string]bool{
		"_links": true, "createdAt": true, "updatedAt": true, "deployedAt": true, "state": true,
		"deploymentState": true, "id": true, "originContext": true, "definitionContext": true,
	}

	keys := map[string]bool{}
	for k := range next {
		keys[k] = true
	}

	var out []string

	for k := range keys {
		if ignore[k] {
			continue
		}

		a, _ := json.Marshal(current[k])
		b, _ := json.Marshal(next[k])

		if string(a) != string(b) {
			out = append(out, k)
		}
	}

	sort.Strings(out)

	return out
}

// gatewayTagWarning returns a warning when no running gateway would deploy
// an API with apiTags: a gateway without sharding tags deploys every API; a
// gateway with tags deploys an API that has one of its tags and none of its
// excluded (!tag) ones. "" when some gateway serves it or nothing is known.
func gatewayTagWarning(apiTags []string, instances []map[string]any) string {
	if len(instances) == 0 {
		return "no running gateway instance is registered: the deployment is recorded, but no gateway serves it until one starts ('gctl apim gateway list')"
	}

	var seen []string

	for _, inst := range instances {
		tags := stringList(inst["tags"])
		if apim.GatewayServes(tags, apiTags) {
			return ""
		}

		seen = append(seen, strings.Join(tags, ","))
	}

	apiDesc := "none"
	if len(apiTags) > 0 {
		apiDesc = strings.Join(apiTags, ",")
	}

	// Tags are server strings printed on stderr: sanitised (SEC-10).
	return fmt.Sprintf("no running gateway deploys this API: its sharding tags are [%s] and the running gateways carry [%s]; "+
		"change the API tags ('gctl apim api set-tags') or start a gateway with a matching tag ('gctl apim gateway list')",
		clierr.Sanitize(apiDesc), clierr.Sanitize(strings.Join(seen, "] [")))
}

func stringList(v any) []string {
	items, _ := v.([]any)
	out := make([]string, 0, len(items))

	for _, it := range items {
		if s, ok := it.(string); ok && s != "" {
			out = append(out, s)
		}
	}

	return out
}

// warnGatewayTags prints gatewayTagWarning on stderr after a deploy. It is
// best effort: a failed read prints nothing.
func warnGatewayTags(f *factory.Factory, apiID string) {
	data, err := f.APIM().GetAPI(apiID)
	if err != nil {
		return
	}

	var api map[string]any
	if json.Unmarshal(data, &api) != nil {
		return
	}

	instances, err := apim.RunningInstances(f.APIM())
	if err != nil {
		return
	}

	if w := gatewayTagWarning(stringList(api["tags"]), instances); w != "" {
		fmt.Fprintln(f.IOStreams.Err, "Warning: "+w)
	}
}
