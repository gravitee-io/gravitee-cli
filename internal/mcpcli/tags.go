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

package mcpcli

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
)

// TagFlagUsage is the usage of --tag on the AI create commands.
const TagFlagUsage = "Sharding tag key or id of the new API (repeatable): only gateways with a matching tag, or without tags, deploy it"

// TagHelp is the --tag paragraph of the AI create commands' help.
const TagHelp = " --tag (repeatable) gives the new API sharding tags (the key or id of an organization tag, 'gctl apim " +
	"tag list'; an unknown tag is exit 5 before any write): gctl sets them on the API after the create (management v2 " +
	"PUT with If-Match), reads them back and redeploys. A gateway started with sharding tags deploys only the APIs " +
	"that share one of its tags, so an API with no tag answers 404 on such a gateway (the plan notes it); with --tag, " +
	"gctl warns on stderr when no running gateway would deploy the API ('gctl apim gateway list --api <id>')."

// UntaggedNote is the plan note of an AI create without --tag.
const UntaggedNote = "no sharding tag (--tag): only gateways started without sharding tags deploy it; check with " +
	"'gctl apim gateway list'"

// TagNotes is the plan note of the create's sharding tags.
func TagNotes(keys []string) []string {
	if len(keys) == 0 {
		return []string{UntaggedNote}
	}

	return []string{"sharding tags: " + strings.Join(keys, ", ")}
}

// AddTagFlag adds --tag.
func AddTagFlag(cmd *cobra.Command, tags *[]string) {
	cmd.Flags().StringSliceVar(tags, "tag", nil, TagFlagUsage)
}

// ResolveTags maps --tag references to tag keys before any write (exit 5
// on an unknown one). No --tag reads nothing.
func ResolveTags(f *factory.Factory, refs []string) ([]string, error) {
	return apim.ResolveTagKeys(f.APIM(), refs)
}

// TagItem is the plan item of setting the sharding tags of a new API.
func TagItem(keys []string) aicmd.PlanItem {
	return aicmd.PlanItem{Action: "update", Method: "PUT", Path: Path(V2, "apis", "<new>"), Kind: "Api",
		Description: "set the sharding tags [" + strings.Join(keys, ",") + "] (the rest of the API definition is sent back as read)"}
}

// TagFailedAfterCreate names the new proxy in an error from a step after
// its create (setting or reading back its sharding tags, the redeploy): the
// proxy exists, possibly deployed without its tags, and the operator needs
// its id to fix or delete it (SEC-AF-02). The error keeps its exit code;
// error.details.id carries the id.
func TagFailedAfterCreate(err error, id string, keys []string) error {
	if err == nil || id == "" {
		return err
	}

	e := *clierr.Classify(err)
	e.Message = fmt.Sprintf("MCP proxy %s was created, but setting its sharding tags [%s] failed: %s",
		aicmd.Cell(id), aicmd.Cell(strings.Join(keys, ",")), e.Message)

	tagFlags := ""
	for _, k := range keys {
		tagFlags += " --tag " + k
	}

	hint := fmt.Sprintf("the proxy exists and may be deployed without its tags: set them with 'gctl apim api set-tags %s%s' "+
		"and redeploy ('gctl ai mcp-proxy deploy %s'), or delete it with 'gctl ai mcp-proxy delete %s'", id, tagFlags, id, id)
	if e.Hint != "" {
		hint += ". " + e.Hint
	}

	e.Hint = hint

	details := map[string]any{"id": id}
	if m, isMap := e.Details.(map[string]any); isMap {
		for k, v := range m {
			if k != "id" {
				details[k] = v
			}
		}
	} else if e.Details != nil {
		details["cause"] = e.Details
	}

	e.Details = details

	return &e
}

// SetTags sets the sharding tags of a created API and reads them back
// (exit 6 when they do not show). The caller redeploys.
func SetTags(f *factory.Factory, id string, keys []string) error {
	if _, err := apim.SetAPITags(f.APIM(), id, keys); err != nil {
		return err
	}

	data, err := f.APIM().GetAPI(id)
	if err != nil {
		return err
	}

	var api struct {
		Tags []string `json:"tags"`
	}

	_ = json.Unmarshal(data, &api)

	got, want := slices.Clone(api.Tags), slices.Clone(keys)
	slices.Sort(got)
	slices.Sort(want)

	if !slices.Equal(got, want) {
		return ReadbackMismatch("the API %s reads back with sharding tags [%s], not [%s]", aicmd.Cell(id),
			aicmd.Cell(strings.Join(got, ",")), aicmd.Cell(strings.Join(want, ",")))
	}

	return nil
}

// WarnGatewayCoverage warns on stderr when no running gateway would deploy
// an API with these tags. Best effort: a failed read, or no running
// gateway, prints nothing.
func WarnGatewayCoverage(f *factory.Factory, id string, keys []string) {
	instances, err := apim.RunningInstances(f.APIM())
	if err != nil || len(instances) == 0 {
		return
	}

	var seen []string

	for _, inst := range instances {
		tags := apim.StringList(inst["tags"])
		if apim.GatewayServes(tags, keys) {
			return
		}

		seen = append(seen, strings.Join(tags, ","))
	}

	aicmd.NewPrinter(f).Warn("%s", fmt.Sprintf("no running gateway deploys API %s: its sharding tags are [%s] and the running "+
		"gateways carry [%s]; calls answer 404 until a gateway with a matching tag runs ('gctl apim gateway list --api %s')",
		aicmd.Cell(id), clierr.Sanitize(strings.Join(keys, ",")), clierr.Sanitize(strings.Join(seen, "] [")), aicmd.Cell(id)))
}
