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

package agent

import (
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/agent/leafkit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

// Enums of the agent list filters (aim 6.0.0 spec). The server answers 400
// for an unknown value; the client refuses it first (exit 2, no call).
var (
	CatalogStates = []string{"REGISTERED", "PUBLISHED", "DEPRECATED", "RETIRED"}
	SwitchStates  = []string{"RUNNING", "STOPPED"}
	RiskFilters   = []string{"NEGLIGIBLE", "LIMITED", "MODERATE", "HIGH", "UNCLASSIFIED"}
	RiskClasses   = []string{"NEGLIGIBLE", "LIMITED", "MODERATE", "HIGH"}
	SortKeys      = []string{
		"name", "-name", "entityId", "-entityId", "source", "-source", "owner", "-owner", "sponsor", "-sponsor",
		"catalogState", "-catalogState", "switchState", "-switchState", "riskClassification", "-riskClassification",
		"updatedAt", "-updatedAt",
	}
	ProxyTypes = []string{"llm", "mcp", "a2a"}
)

// checkEnum refuses a value outside allowed (exit 2).
func checkEnum(flag string, values, allowed []string) error {
	ok := map[string]bool{}
	for _, a := range allowed {
		ok[a] = true
	}

	for _, v := range values {
		if !ok[v] {
			return clierr.Usage("invalid --%s %q", flag, clierr.Sanitize(v)).
				WithHint("allowed values: " + strings.Join(allowed, ", "))
		}
	}

	return nil
}

func spec(use, short string, args []string, tier string) leafkit.Spec {
	return leafkit.Spec{Use: use, Short: short, Args: args, Tier: tier}
}

var agentColumns = []aicmd.Column{
	leafkit.Col("name", "definition.name"),
	leafkit.Col("catalog-state", "catalogState"),
	leafkit.Col("switch", "switchState"),
	leafkit.Col("can-stop", "canStop"),
	leafkit.Col("source", "sourceName"),
	leafkit.Col("id", "id"),
}

func newListCmd(f *factory.Factory) *cobra.Command {
	var (
		q, sortBy                        string
		sources, states, switches, risks []string
	)

	s := spec("list", "List catalog agents", nil, cmdmeta.TierRead)
	s.Example = "gctl ai agent list --catalog-state PUBLISHED -o json\ngctl ai agent list --all --switch-state STOPPED"

	return leafkit.List(f, s, leafkit.ListOpts{
		Columns: agentColumns,
		Flags: func(cmd *cobra.Command) {
			cmd.Flags().StringVar(&q, "q", "", "Keep agents whose name, description or card skills contain this text")
			cmd.Flags().StringSliceVar(&sources, "source", nil, "Keep agents of these source ids (or CUSTOM, AGENT_CARD); repeatable")
			cmd.Flags().StringSliceVar(&states, "catalog-state", nil, "Keep agents in these catalog states; repeatable")
			cmd.Flags().StringSliceVar(&switches, "switch-state", nil, "Keep agents whose kill switch is in these states; repeatable")
			cmd.Flags().StringSliceVar(&risks, "risk", nil, "Keep agents with these risk classifications; repeatable")
			cmd.Flags().StringVar(&sortBy, "sort", "", "Sort key, prefixed with - for descending (server-side)")
			cmdmeta.FlagEnum(cmd, "catalog-state", CatalogStates...)
			cmdmeta.FlagEnum(cmd, "switch-state", SwitchStates...)
			cmdmeta.FlagEnum(cmd, "risk", RiskFilters...)
			cmdmeta.FlagEnum(cmd, "sort", SortKeys...)
		},
		Check: func() error {
			for _, c := range []struct {
				flag    string
				values  []string
				allowed []string
			}{
				{"catalog-state", states, CatalogStates}, {"switch-state", switches, SwitchStates},
				{"risk", risks, RiskFilters},
			} {
				if err := checkEnum(c.flag, c.values, c.allowed); err != nil {
					return err
				}
			}

			if sortBy != "" {
				return checkEnum("sort", []string{sortBy}, SortKeys)
			}

			return nil
		},
	}, func(svc gamma.Service, _ []string, opts gamma.ListOpts) (gamma.Page, error) {
		filter := url.Values{}
		if q != "" {
			filter.Set("q", q)
		}

		if sortBy != "" {
			filter.Set("sortBy", sortBy)
		}

		for key, vs := range map[string][]string{"sourceId": sources, "catalogState": states, "switchState": switches, "riskClassification": risks} {
			for _, v := range vs {
				filter.Add(key, v)
			}
		}

		return svc.ListAgents(opts, filter)
	})
}

func newGetCmd(f *factory.Factory) *cobra.Command {
	s := spec("get", "Show a catalog agent", []string{"id"}, cmdmeta.TierRead)
	s.Example = "gctl ai agent get <id> -o yaml"
	s.Untrusted = []string{"definition.description", "definition.a2aCard", "definition.instructions"}

	return leafkit.Get(f, s, "", func(svc gamma.Service, args []string) ([]byte, error) {
		return svc.GetAgent(args[0])
	})
}

func newSwitchCmd(f *factory.Factory) *cobra.Command {
	s := spec("switch", "Show the live kill-switch state of an agent", []string{"id"}, cmdmeta.TierRead)
	s.Example = "gctl ai agent switch <id> -o json"
	s.Long = "Read every lever of the kill switch live: whether a stop would pull it and, on a stopped agent, " +
		"whether what the stop pulled still holds. Nothing is changed."

	return leafkit.Get(f, s, "", func(svc gamma.Service, args []string) ([]byte, error) {
		return svc.AgentSwitch(args[0])
	})
}

// now is the clock of the lineage window (tests pin it).
var now = time.Now

func newLineageCmd(f *factory.Factory) *cobra.Command {
	var w aicmd.Window

	s := spec("lineage", "Show what an agent called through the gateway in a window", []string{"id"}, cmdmeta.TierRead)
	s.Example = "gctl ai agent lineage <id> --since 7d\ngctl ai agent lineage <id> --from 2026-12-01T00:00:00Z --to 2026-12-02T00:00:00Z"

	return leafkit.GetWith(f, s, "", func(cmd *cobra.Command) {
		aicmd.AddWindowFlags(cmd, &w)
	}, func(svc gamma.Service, args []string) ([]byte, error) {
		from, to, err := w.Resolve(now())
		if err != nil {
			return nil, err
		}

		return svc.AgentLineage(args[0], from, to)
	})
}

func newSubscriptionsCmd(f *factory.Factory) *cobra.Command {
	var typ string

	s := spec("subscriptions", "List the proxies an agent's gateway application subscribes to", []string{"id"}, cmdmeta.TierRead)
	s.Example = "gctl ai agent subscriptions <id>\n" +
		"gctl ai agent subscriptions <id> --type a2a -o json"

	return leafkit.GetWith(f, s, "", func(cmd *cobra.Command) {
		cmd.Flags().StringVar(&typ, "type", "", "Only proxies of this kind: llm, mcp or a2a")
		cmdmeta.FlagEnum(cmd, "type", ProxyTypes...)
	}, func(svc gamma.Service, args []string) ([]byte, error) {
		if typ != "" {
			if err := checkEnum("type", []string{typ}, ProxyTypes); err != nil {
				return nil, err
			}
		}

		return svc.AgentGatewaySubscriptions(args[0], typ)
	})
}
