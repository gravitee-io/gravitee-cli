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
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

const (
	exampleAPI   = "91b4d8f1-2d72-59a9-8073-7ea05e0638d4"
	exampleAlert = "5d2e8c1a-3b4f-5a6b-9c7d-8e9f0a1b2c3d"
	exampleUser  = "06eda839-e274-5ff5-a84a-50b810207585"
	// exampleMember is a member that is not the primary owner.
	exampleMember = "4e5f6a7b-8c9d-5e0f-a1b2-c3d4e5f6a7b8"
)

func dpath(id string, segs ...string) string {
	return aiop.P(aiop.AIM, append([]string{"deployable", id}, segs...)...)
}

// object is one redacted object read before or after a write.
type object struct {
	m   map[string]any
	raw []byte
}

func read(data []byte, err error) (*object, error) {
	if err != nil {
		return nil, err
	}

	m, err := aiop.Decode(data)
	if err != nil {
		return nil, err
	}

	return &object{m: m, raw: data}, nil
}

func general(f *factory.Factory, id string) (*object, error) {
	return read(f.AI().DeployableSection(id, "general", ""))
}

func generalFields(m map[string]any) map[string]any {
	return map[string]any{
		"name": aiop.Str(m, "name"), "started": aiop.Str(m, "started") == "true",
		"deploymentState": aiop.Str(m, "deploymentState"), "lifecycleState": aiop.Str(m, "lifecycleState"),
		"visibility": aiop.Str(m, "visibility"),
	}
}

func readLeaf(cmd *cobra.Command) *cobra.Command {
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func writeLeaf(cmd *cobra.Command, confirm *aicmd.ConfirmOpts, tier, maxTier string, idempotent bool) *cobra.Command {
	aiop.AddFlags(cmd, confirm)

	if tier == cmdmeta.TierDangerous {
		cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	} else {
		cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	}

	cmdmeta.MaxTier(cmd, maxTier)
	cmdmeta.Idempotent(cmd, idempotent)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}

	return false
}

// checkIDs validates positional ids (names[i] names args[i]) before any
// call: an id that cannot be one path segment is exit 2 (05 §4.2 Refusal).
// Without it, a malformed member, key or notification id would cost a read
// and end as "not found".
func checkIDs(names []string, args []string) error {
	for i, name := range names {
		if i < len(args) {
			if err := client.ValidateID(args[i]); err != nil {
				return clierr.Usage("<%s>: %s", name, err.Error())
			}
		}
	}

	return nil
}
