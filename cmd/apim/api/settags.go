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
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

func newSetTagsCmd(f *factory.Factory) *cobra.Command {
	var (
		tags  []string
		clear bool
	)

	cmd := &cobra.Command{
		Use:   "set-tags <apiId> (--tag <key>... | --clear)",
		Short: "Set the sharding tags of an API",
		Long: `Set the sharding tags of an API: only gateways started with one of these tags
deploy it (an API with no tag is deployed by every gateway without tags). The
list replaces the current one.

Each --tag is the key (or id) of a sharding tag of the organization ('gctl apim
tag list'); the API stores keys. gctl reads the API, replaces its tags and sends
the whole definition it read back (management v2 PUT); a list equal to the
current one sends nothing (status 'unchanged'). The PUT carries the entity tag of
the read (If-Match): if the API was changed in between, the server refuses it and
gctl exits 6 without writing; read again and re-run. A server that sends no
entity tag gets a plain PUT, and a concurrent edit can then be overwritten.

The gateways see the change after the next deploy:
'gctl apim api deploy <apiId> --wait'.`,
		Example: `  gctl apim api set-tags /my/api --tag internal --tag eu-west
  gctl apim api set-tags 8a7b3c4d-1234-5678-abcd-ef0123456789 --clear -o json`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			if clear == (len(tags) > 0) {
				return clierr.Usage("give --tag (repeatable) or --clear").
					WithHint("list the sharding tags with 'gctl apim tag list'")
			}

			apiID, err := f.APIM().ResolveAPI(args[0])
			if err != nil {
				return err
			}

			return runSetTags(f, apiID, tags)
		},
	}

	cmd.Flags().StringSliceVar(&tags, "tag", nil, "Sharding tag key or id (repeatable); the list replaces the current tags")
	cmd.Flags().BoolVar(&clear, "clear", false, "Remove every sharding tag from the API")

	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunNone)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	return cmd
}

func runSetTags(f *factory.Factory, apiID string, refs []string) error {
	keys, err := tagKeys(f, refs)
	if err != nil {
		return err
	}

	data, etag, err := f.APIM().GetAPIWithETag(apiID)
	if err != nil {
		return err
	}

	// UseNumber: the definition goes back as read, numbers included (a
	// float64 round trip would rewrite large integers).
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	var api map[string]any
	if err = dec.Decode(&api); err != nil {
		return fmt.Errorf("failed to parse response: %w", err)
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if slices.Equal(sortedStrings(api["tags"]), sortedCopy(keys)) {
		return cmdutil.PrintActionResult(p, apiID, "unchanged", fmt.Sprintf("API '%s' already has tags [%s].", apiID, strings.Join(keys, ", ")))
	}

	api["tags"] = keys

	body, err := json.Marshal(api)
	if err != nil {
		return fmt.Errorf("failed to encode the API: %w", err)
	}

	if _, err := f.APIM().UpdateAPIIfMatch(apiID, body, etag); err != nil {
		var apiErr *client.APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusPreconditionFailed {
			return clierr.Conflict("API %q was changed since gctl read it; its tags were not set", apiID).
				WithHint("re-run 'gctl apim api set-tags " + apiID + "': it reads the current definition again")
		}

		return err
	}

	if f.OutputFormat == printer.FormatTable {
		p.PrintHint("The gateways see the new tags after the next deploy: gctl apim api deploy %s --wait", apiID)
	}

	return cmdutil.PrintActionResult(p, apiID, "updated", fmt.Sprintf("API '%s' tags set to [%s].", apiID, strings.Join(keys, ", ")))
}

// tagKeys maps each reference (a key or an id) to the tag's key, and fails
// on one the organization does not have.
func tagKeys(f *factory.Factory, refs []string) ([]string, error) {
	return apim.ResolveTagKeys(f.APIM(), refs)
}

func sortedStrings(v any) []string {
	arr, _ := v.([]any)
	out := make([]string, 0, len(arr))

	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}

	slices.Sort(out)

	return out
}

func sortedCopy(s []string) []string {
	out := slices.Clone(s)
	slices.Sort(out)

	return out
}
