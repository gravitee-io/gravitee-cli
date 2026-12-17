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

package subscription

import (
	"encoding/json"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

// Subscription statuses.
const (
	statusPending  = "PENDING"
	statusAccepted = "ACCEPTED"
	statusPaused   = "PAUSED"
	statusRejected = "REJECTED"
	statusClosed   = "CLOSED"
)

var allStatuses = []string{statusPending, statusAccepted, statusPaused, statusRejected, statusClosed}

const exampleAPI = "91b4d8f1-2d72-59a9-8073-7ea05e0638d4"

const exampleSub = "13045dc0-0343-5f6e-8fab-700e1779e7a5"

var columns = []aicmd.Column{
	aiop.Col("ID", "id"), aiop.Col("STATUS", "status"), aiop.Col("APPLICATION", "applicationName"),
	aiop.Col("PLAN", "planId"), aiop.Col("CREATED", "createdAt"),
}

// sub is one subscription read with its proxy type.
type sub struct {
	t     gamma.ProxyType
	apiID string
	id    string
	m     map[string]any
	raw   []byte
}

func resolve(f *factory.Factory, apiID string) (gamma.ProxyType, error) {
	if err := aiop.RequireAPI(apiID); err != nil {
		return gamma.ProxyType{}, err
	}

	return f.AI().ResolveProxyType(apiID)
}

// resolveV4 checks that apiID is a v4 API of any type before a key is read
// (FB-13): the v2 api-keys route serves every v4 API, so a plain PROXY or
// MESSAGE API (what 'ai bundle init --template proxy' creates) gets the same
// file-only reveal as an AI proxy. A body without definitionVersion counts
// as v4 only for an AI proxy type, which is always v4.
func resolveV4(f *factory.Factory, apiID string) error {
	if err := aiop.RequireAPI(apiID); err != nil {
		return err
	}

	data, err := f.AI().APIDefinition(apiID)
	if err != nil {
		return err
	}

	var api struct {
		DefinitionVersion string `json:"definitionVersion"`
		Type              string `json:"type"`
	}

	if err := json.Unmarshal(data, &api); err != nil {
		return clierr.Invalid("failed to parse API %q", clierr.Sanitize(apiID))
	}

	_, aiProxy := gamma.ProxyTypeOf(api.Type)
	if strings.EqualFold(api.DefinitionVersion, "V4") || (api.DefinitionVersion == "" && aiProxy) {
		return nil
	}

	return clierr.Unsupported("API %q is not a v4 API (definition version %q)", clierr.Sanitize(apiID), clierr.Sanitize(api.DefinitionVersion)).
		WithHint("API keys of a v2 API are listed, masked, with 'gctl apim api-key list'")
}

// checkIDs validates positional ids before the first call (exit 2, zero
// calls), by name: "subId", "keyId".
func checkIDs(ids ...[2]string) error {
	for _, id := range ids {
		if err := client.ValidateID(id[1]); err != nil {
			return clierr.Usage("<%s>: %s", id[0], err.Error())
		}
	}

	return nil
}

func loadSub(f *factory.Factory, apiID, subID string) (*sub, error) {
	if err := checkIDs([2]string{"subId", subID}); err != nil {
		return nil, err
	}

	t, err := resolve(f, apiID)
	if err != nil {
		return nil, err
	}

	return readSub(f, t, apiID, subID)
}

func readSub(f *factory.Factory, t gamma.ProxyType, apiID, subID string) (*sub, error) {
	data, err := f.AI().GetProxySubscription(t, apiID, subID)
	if err != nil {
		return nil, err
	}

	m, err := aiop.Decode(data)
	if err != nil {
		return nil, err
	}

	return &sub{t: t, apiID: apiID, id: subID, m: m, raw: data}, nil
}

func (s *sub) path(segs ...string) string {
	return aiop.P(aiop.AIM, append([]string{s.t.Collection(), s.apiID, "subscriptions", s.id}, segs...)...)
}

func fields(apiID string, m map[string]any) map[string]any {
	out := map[string]any{
		"apiId": apiID, "state": aiop.Str(m, "status"), "planId": aiop.Str(m, "planId"),
		"applicationId": aiop.Str(m, "applicationId"),
	}

	if v := aiop.Str(m, "endingAt"); v != "" {
		out["endingAt"] = v
	}

	return out
}

// addStatusFlag adds --status (one of allStatuses) to a list-like leaf.
func addStatusFlag(cmd *cobra.Command, status *string, usage string) {
	cmd.Flags().StringVar(status, "status", "", usage+": "+strings.Join(allStatuses, ", "))
	cmdmeta.FlagEnum(cmd, "status", allStatuses...)
}

// statusFlag is --status upper-cased and checked (exit 2), or "".
func statusFlag(status string) (string, error) {
	if status == "" {
		return "", nil
	}

	status = strings.ToUpper(status)

	return status, aiop.OneOf("status", status, allStatuses...)
}

// writeLeaf applies the annotations of a W or D subscription leaf.
func writeLeaf(cmd *cobra.Command, confirm *aicmd.ConfirmOpts, tier string, idempotent bool) {
	cmd.Flags().String("api", "", "The API id of the LLM, MCP or A2A proxy (required)")
	aiop.AddFlags(cmd, confirm)

	if tier == cmdmeta.TierDangerous {
		cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	} else {
		cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	}

	cmdmeta.MaxTier(cmd, tier)
	cmdmeta.Idempotent(cmd, idempotent)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement, cmdmeta.SurfaceGamma)
}

func apiFlag(cmd *cobra.Command) string {
	v, _ := cmd.Flags().GetString("api")

	return v
}
