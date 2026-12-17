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

// Package status holds `gctl ai status` (wp1-discovery): every AI API with
// its deployment state.
package status

import (
	"encoding/json"
	"sort"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aileaf"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/doctor"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

// Concurrency is how many deployable reads run at once.
const Concurrency = 4

// typeFlags maps --type to the v2 API type.
var typeFlags = map[string]string{"llm": "LLM_PROXY", "mcp": "MCP_PROXY", "a2a": "A2A_PROXY"}

// Item is one row of `ai status`.
type Item struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Type            string `json:"type"`
	State           string `json:"state"`
	LifecycleState  string `json:"lifecycleState"`
	DeploymentState string `json:"deploymentState"`
}

// NewCommands returns `gctl ai status`.
func NewCommands(f *factory.Factory) []*cobra.Command {
	var (
		types               []string
		notDeployed, exitCd bool
	)

	cmd := &cobra.Command{
		Use:   "status",
		Short: "List every AI API with its deployment state",
		Long: "List every LLM, MCP and A2A proxy (GET {V2}/apis, all pages, AI types kept on the client because the " +
			"server ignores ?types=) with its state, lifecycle and deploymentState (GET {AIM}/deployable/{id}/general, " +
			"4 at a time). --not-deployed keeps the APIs whose deploymentState is not DEPLOYED; --exit-code exits 10 " +
			"when any listed API is not DEPLOYED.",
		Example: "  gctl ai status\n  gctl ai status --type mcp --not-deployed -o json\n  gctl ai status --exit-code -q",
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			want := map[string]bool{}

			for _, t := range types {
				v, ok := typeFlags[strings.ToLower(t)]
				if !ok {
					return clierr.Usage("invalid --type %q", clierr.Sanitize(t)).WithHint("allowed values are llm, mcp, a2a")
				}

				want[v] = true
			}

			svc, err := aileaf.Service(f)
			if err != nil {
				return err
			}

			items, truncated, err := Collect(svc, want)
			if err != nil {
				return err
			}

			kept := make([]json.RawMessage, 0, len(items))
			undeployed := 0

			for _, it := range items {
				if it.DeploymentState != "DEPLOYED" {
					undeployed++
				} else if notDeployed {
					continue
				}

				raw, _ := json.Marshal(it)
				kept = append(kept, raw)
			}

			env := aicmd.NewListEnvelope(kept, 1, len(kept), len(kept), truncated)
			if err := aicmd.PrintList(f, env, []aicmd.Column{
				aileaf.Col("NAME", "name"), aileaf.Col("TYPE", "type"), aileaf.Col("STATE", "state"),
				aileaf.Col("DEPLOYMENT", "deploymentState"), aileaf.Col("ID", "id"),
			}); err != nil {
				return err
			}

			if exitCd && undeployed > 0 {
				return clierr.Findings("%d AI API(s) are not deployed", undeployed).
					WithHint("run 'gctl ai doctor --check AI-DEPLOY-001' for the deploy commands")
			}

			return nil
		},
	}

	cmd.Flags().StringSliceVar(&types, "type", nil, "Keep only these types: llm, mcp, a2a (repeatable)")
	cmd.Flags().BoolVar(&notDeployed, "not-deployed", false, "Keep only APIs whose deploymentState is not DEPLOYED")
	cmd.Flags().BoolVar(&exitCd, "exit-code", false, "Exit 10 when any listed API is not DEPLOYED")
	cmdmeta.FlagEnum(cmd, "type", "llm", "mcp", "a2a")
	cmdmeta.MarkRead(cmd)
	// API names are written by any environment user (04 R8).
	cmdmeta.UntrustedOutputFields(cmd, "name")
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement, cmdmeta.SurfaceGamma)

	return []*cobra.Command{cmd}
}

// Collect lists the AI APIs of the wanted types (all when empty) with their
// deployment state, sorted by name then id. An API deleted between the list
// and its state read is left out; any other per-API read error stops the
// command: a partial status would hide an undeployed API.
func Collect(svc gamma.Service, want map[string]bool) ([]Item, bool, error) {
	page, err := svc.ListAIAPIs()
	if err != nil {
		return nil, false, err
	}

	var items []Item

	for _, raw := range page.Items {
		var it Item
		if json.Unmarshal(raw, &it) != nil || it.ID == "" {
			continue
		}

		if len(want) == 0 || want[it.Type] {
			it.DeploymentState = ""
			items = append(items, it)
		}
	}

	gone, err := fillStates(svc, items)
	if err != nil {
		return nil, false, err
	}

	if len(gone) > 0 {
		live := items[:0]

		for i, it := range items {
			if !gone[i] {
				live = append(live, it)
			}
		}

		items = live
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].Name != items[j].Name {
			return items[i].Name < items[j].Name
		}

		return items[i].ID < items[j].ID
	})

	return items, page.Truncated, nil
}

// fillStates reads each item's deploymentState with Concurrency workers and
// returns the indexes of the APIs deleted after the v2 list (their deployable
// read and their v2 detail both 404: doctor.APIGone). Any other error wins:
// a partial status would hide an undeployed API.
func fillStates(svc gamma.Service, items []Item) (map[int]bool, error) {
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
		gone     = map[int]bool{}
	)

	work := make(chan int)

	for range min(Concurrency, max(len(items), 1)) {
		wg.Add(1)

		go func() {
			defer wg.Done()

			for i := range work {
				s, err := svc.DeploymentState(items[i].ID)
				vanished := err != nil && doctor.APIGone(svc, items[i].ID, err)

				mu.Lock()
				switch {
				case vanished:
					gone[i] = true
				case err != nil && firstErr == nil:
					firstErr = err
				}

				items[i].DeploymentState = s
				mu.Unlock()
			}
		}()
	}

	for i := range items {
		work <- i
	}

	close(work)
	wg.Wait()

	return gone, firstErr
}
