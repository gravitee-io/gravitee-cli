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

package tag

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
)

const deleteLong = `Delete a sharding tag of the organization, by id or key.

It is dangerous: the server also removes the tag from every API and API product
of every environment of the organization (APIs managed by Automation or
Kubernetes excepted), and a gateway started with only this tag then deploys
none of them. gctl reads the tag and counts the APIs of the current environment
that carry it, prints a plan and refuses to run it (exit 2, nothing sent) until
it is confirmed:
  --dry-run          print the plan and its confirm token, change nothing
  --confirm <token>  run exactly the plan the token was issued for (10 minutes)
  --yes              confirm interactively, accepted only when stdin is a terminal`

func newDeleteCmd(f *factory.Factory) *cobra.Command {
	var confirm aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "delete <id|key>",
		Short: "Delete a sharding tag",
		Long:  deleteLong,
		Example: `  gctl apim tag delete internal --dry-run -o json
  gctl apim tag delete internal --confirm <token>`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			return runDelete(f, cmd, args[0], confirm)
		},
	}

	aicmd.AddConfirmFlags(cmd, &confirm)

	return annotate(cmd, cmdmeta.TierDangerous)
}

func runDelete(f *factory.Factory, cmd *cobra.Command, ref string, confirm aicmd.ConfirmOpts) error {
	tags, err := listTags(f)
	if err != nil {
		return err
	}

	t, ok := findTag(tags, ref)
	if !ok {
		return notFound(ref)
	}

	carriers, err := apisCarrying(f, t)
	if err != nil {
		return err
	}

	w := &aiop.Write{F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierDangerous}
	w.Notes = []string{
		fmt.Sprintf("deletes the sharding tag %q (key %q, id %s) of organization %s", t.Name, t.Key, t.ID, f.Resolved.Org),
		"the server removes the tag from every API and API product of every environment of the organization",
		fmt.Sprintf("%d API(s) of environment %s carry it now", len(carriers), f.Resolved.Env),
	}

	for _, a := range carriers {
		w.Notes = append(w.Notes, "API "+a)
	}

	w.Items = []aicmd.PlanItem{{
		Action: "delete", Method: http.MethodDelete,
		Path: fmt.Sprintf("/management/organizations/%s/configuration/tags/%s", f.Resolved.Org, t.ID),
		Kind: "ShardingTag", ID: t.ID, BeforeDigest: aicmd.BeforeDigest(t.raw),
	}}

	return w.Run(func() (aicmd.Action, error) {
		if err := f.APIM().DeleteTag(t.ID); err != nil {
			return aicmd.Action{}, err
		}

		if _, err := f.APIM().GetTag(t.ID); err == nil {
			return aicmd.Action{}, aiop.Mismatch("sharding tag "+t.ID, "deleted", "still present")
		} else if clierr.Classify(err).Code != clierr.CodeNotFound {
			return aicmd.Action{}, err
		}

		return aicmd.Action{ID: t.ID, Status: "deleted", Fields: map[string]any{"key": t.Key, "name": t.Name}}, nil
	})
}

// apisCarrying lists "<id> (<name>)" of the APIs of the current environment
// whose tags hold the tag's key (or, for older data, its id).
func apisCarrying(f *factory.Factory, t tagEntry) ([]string, error) {
	all, err := apim.FetchAllPages(func(page int) (*apim.PaginatedResponse, error) {
		return f.APIM().ListAPIs(apim.ListAPIsParams{Page: page, PerPage: 100})
	})
	if err != nil {
		return nil, err
	}

	var out []string

	for _, raw := range all {
		var a struct {
			ID   string   `json:"id"`
			Name string   `json:"name"`
			Tags []string `json:"tags"`
		}

		if json.Unmarshal(raw, &a) != nil {
			continue
		}

		for _, v := range a.Tags {
			if v == t.Key || v == t.ID {
				out = append(out, a.ID+" ("+clierr.Sanitize(a.Name)+")")

				break
			}
		}
	}

	return out, nil
}

func decode(data []byte) map[string]any {
	var m map[string]any

	_ = json.Unmarshal(data, &m)

	return m
}
