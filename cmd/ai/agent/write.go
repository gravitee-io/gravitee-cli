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
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/agent/leafkit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

// Plan paths. Ids travel in the item's id field; paths never carry secrets.
const (
	pathAgents = "{AIM}/catalog/agents"
	pathAgent  = "{AIM}/catalog/agents/{id}"
	kindAgent  = "agent"
)

// agentFields is what an agent action reports, read back from the server.
func agentFields(m map[string]any) map[string]any {
	out := leafkit.Pick(m, "catalogState", "switchState", "canStop", "sourceId", "entityId", "governanceState")
	if n := leafkit.Str(m, "definition.name"); n != "" {
		out["name"] = n
	}

	return out
}

// readAgent reads an agent back and decodes it.
func readAgent(svc gamma.Service, id string) (map[string]any, []byte, error) {
	raw, err := svc.GetAgent(id)
	if err != nil {
		return nil, nil, err
	}

	return leafkit.Decode(raw), raw, nil
}

func newCreateCmd(f *factory.Factory) *cobra.Command {
	var (
		file, source, name, desc, cardFile, origin, app, risk, sponsor string
	)

	s := spec("create", "Register an agent in the catalog", nil, cmdmeta.TierWrite)
	s.Long = "Register an agent from a full AgentRequest document (-f), or from flags: --source plus a name, or an A2A " +
		"card (--card-file). The read-back reports the stored agent. A card can be attached only to an agent of the " +
		"manual source (origin AGENT_CARD or CUSTOM)."
	s.Example = "gctl ai agent create -f agent.yaml\n" +
		"gctl ai agent create --source <sourceId> --name billing-agent --description \"Handles billing\" --dry-run\n" +
		"gctl ai agent create --source <sourceId> --name billing-agent --description \"Handles billing\" --confirm <token>"

	return leafkit.Mutate(f, s, func(cmd *cobra.Command) {
		cmd.Flags().StringVarP(&file, "file", "f", "", "AgentRequest document (JSON or YAML; - for stdin)")
		cmd.Flags().StringVar(&source, "source", "", "Catalog source id the agent belongs to")
		cmd.Flags().StringVar(&name, "name", "", "Agent name (default: the card's name)")
		cmd.Flags().StringVar(&desc, "description", "", "Agent description")
		cmd.Flags().StringVar(&cardFile, "card-file", "", "A2A agent card (JSON) kept verbatim as the definition's a2aCard")
		cmd.Flags().StringVar(&origin, "origin", "", "Origin on the manual source: CUSTOM or AGENT_CARD")
		cmd.Flags().StringVar(&app, "application", "", "Gateway application id acting for the agent")
		cmd.Flags().StringVar(&risk, "risk", "", "Risk classification: NEGLIGIBLE, LIMITED, MODERATE or HIGH")
		cmd.Flags().StringVar(&sponsor, "sponsor", "", "User id accountable for the agent")
		cmdmeta.FlagEnum(cmd, "origin", "CUSTOM", "AGENT_CARD")
		cmdmeta.FlagEnum(cmd, "risk", RiskClasses...)
	}, func(svc gamma.Service, _ []string) (*leafkit.Planned, error) {
		body, err := agentCreateBody(f, file, source, name, desc, cardFile, origin, app, risk, sponsor)
		if err != nil {
			return nil, err
		}

		return &leafkit.Planned{
			Steps: []leafkit.Step{{
				Item: leafkit.WithBody(leafkit.Item("create", http.MethodPost, pathAgents, kindAgent, "", "register the agent"), body),
				Run:  func() ([]byte, error) { return svc.CreateAgent(body) },
			}},
			Result: func(resp [][]byte) (aicmd.Action, error) {
				id := leafkit.Str(leafkit.Decode(resp[0]), "id")
				if id == "" {
					return aicmd.Action{}, clierr.New(clierr.CodeError, "the server answered no agent id")
				}

				m, _, err := readAgent(svc, id)
				if err != nil {
					return aicmd.Action{}, err
				}

				return aicmd.Action{ID: id, Status: "created", Fields: agentFields(m)}, nil
			},
		}, nil
	})
}

// agentCreateBody builds the AgentRequest from -f or the flags. Every check
// runs before any call.
func agentCreateBody(f *factory.Factory, file, source, name, desc, cardFile, origin, app, risk, sponsor string) (json.RawMessage, error) {
	flagsSet := source != "" || name != "" || desc != "" || cardFile != "" || origin != "" || app != "" || risk != "" || sponsor != ""

	if file != "" {
		if flagsSet {
			return nil, clierr.Usage("-f cannot be combined with the field flags").WithHint("put every field in the file, or use flags only")
		}

		return leafkit.ReadDoc(file, f.IOStreams.In, "-f")
	}

	if source == "" {
		return nil, clierr.Usage("--source is required without -f").WithHint("list sources with 'gctl ai catalog source list'")
	}

	if err := checkOptionalEnums(risk, origin); err != nil {
		return nil, err
	}

	def := map[string]any{}

	if cardFile != "" {
		card, cardName, err := readCardFile(f, cardFile)
		if err != nil {
			return nil, err
		}

		def["a2aCard"] = card

		if name == "" {
			name = cardName
		}
	}

	if name == "" {
		return nil, clierr.Usage("--name is required (or a --card-file whose card has a name)")
	}

	def["name"] = name

	if desc != "" {
		def["description"] = desc
	}

	body := map[string]any{"sourceId": source, "definition": def}

	for k, v := range map[string]string{"origin": origin, "applicationId": app, "riskClassification": risk, "sponsorId": sponsor} {
		if v != "" {
			body[k] = v
		}
	}

	return json.Marshal(body)
}

// checkOptionalEnums validates --risk and --origin when they are set.
func checkOptionalEnums(risk, origin string) error {
	if risk != "" {
		if err := checkEnum("risk", []string{risk}, RiskClasses); err != nil {
			return err
		}
	}

	if origin != "" {
		return checkEnum("origin", []string{origin}, []string{"CUSTOM", "AGENT_CARD"})
	}

	return nil
}

// readCardFile reads an A2A card and returns its text and its name.
func readCardFile(f *factory.Factory, file string) (card, name string, err error) {
	card, err = leafkit.ReadText(file, f.IOStreams.In, "--card-file")
	if err != nil {
		return "", "", err
	}

	var c map[string]any
	if json.Unmarshal([]byte(card), &c) != nil || c == nil {
		return "", "", clierr.Usage("--card-file must hold one JSON object (an A2A agent card)")
	}

	name, _ = c["name"].(string)

	return card, name, nil
}

func newUpdateCmd(f *factory.Factory) *cobra.Command {
	var file string

	s := spec("update", "Update an agent from a merge-patch document", []string{"id"}, cmdmeta.TierWrite)
	s.Idempotent = leafkit.True
	s.Long = "Merge the -f document (RFC 7386 JSON merge patch) into the agent's current request fields and send " +
		"the result: the server replaces every editable field, so gctl sends back what the patch leaves alone. " +
		"A patch that changes nothing sends nothing; a retired agent exits 6 and nothing is sent. Updatable fields: " + fmt.Sprint(gamma.AgentRequestFields) + "."
	s.Example = "gctl ai agent update <id> -f patch.yaml --dry-run\ngctl ai agent update <id> -f patch.yaml --confirm <token>"

	return leafkit.Mutate(f, s, func(cmd *cobra.Command) {
		cmd.Flags().StringVarP(&file, "file", "f", "", "Merge-patch document (JSON or YAML; - for stdin)")
	}, func(svc gamma.Service, args []string) (*leafkit.Planned, error) {
		patch, err := leafkit.ReadDoc(file, f.IOStreams.In, "-f")
		if err != nil {
			return nil, err
		}

		return planUpdate(svc, kindAgent, pathAgent, args[0], func() (*gamma.PreparedWrite, error) {
			pw, err := svc.PrepareAgentUpdate(args[0], patch)
			if err != nil {
				return nil, err
			}

			// A retired agent is read-only for good (live: PUT → 409
			// agent.retired): a change is refused before any write.
			if pw.Changed && leafkit.Str(leafkit.Decode(pw.Before), "catalogState") == "RETIRED" {
				return nil, clierr.Conflict("the agent is RETIRED; a retired agent is read-only").
					WithHint("register a new agent ('gctl ai agent create') instead")
			}

			return pw, nil
		}, func() (aicmd.Action, error) {
			m, _, err := readAgent(svc, args[0])
			if err != nil {
				return aicmd.Action{}, err
			}

			return aicmd.Action{ID: args[0], Status: "updated", Fields: agentFields(m)}, nil
		})
	})
}

// planUpdate turns a prepared merge update into a plan: one PUT, or none
// when nothing changes (status "unchanged").
func planUpdate(svc gamma.Service, kind, path, id string, prepare func() (*gamma.PreparedWrite, error),
	readBack func() (aicmd.Action, error),
) (*leafkit.Planned, error) {
	pw, err := prepare()
	if err != nil {
		return nil, err
	}

	if !pw.Changed {
		return &leafkit.Planned{Unchanged: &aicmd.Action{ID: id, Status: "unchanged", Fields: map[string]any{"kind": kind}}}, nil
	}

	item := leafkit.WithBefore(leafkit.Item("update", http.MethodPut, path, kind, id, "send the merged request fields"), pw.Before)
	item.BodyDigest = aicmd.BodyDigest(pw.RedactedBody())

	return &leafkit.Planned{
		Steps:  []leafkit.Step{{Item: item, Run: func() ([]byte, error) { return svc.CommitWrite(pw) }}},
		Result: func([][]byte) (aicmd.Action, error) { return readBack() },
	}, nil
}

func newDeleteCmd(f *factory.Factory) *cobra.Command {
	s := spec("delete", "Delete an agent", []string{"id"}, cmdmeta.TierDangerous)
	s.Example = "gctl ai agent delete <id> --dry-run\n" +
		"gctl ai agent delete <id> --confirm <token>"
	s.Long = "Delete an agent from the catalog. An agent with an identity exits 6 and nothing is sent: the server " +
		"refuses it (agent.identity.present), so unlink the identity first. The plan lists the gateway " +
		"subscriptions of the agent's application."

	return leafkit.Mutate(f, s, nil, func(svc gamma.Service, args []string) (*leafkit.Planned, error) {
		id := args[0]

		m, raw, err := readAgent(svc, id)
		if err != nil {
			return nil, err
		}

		if err := refuseBoundAgent(svc, id, "the agent has an identity; the server refuses to delete it (agent.identity.present)"); err != nil {
			return nil, err
		}

		notes := []string{fmt.Sprintf("deletes agent %q (catalog state %s)", leafkit.Str(m, "definition.name"), leafkit.Str(m, "catalogState"))}

		if subs, err := svc.AgentGatewaySubscriptions(id, ""); err == nil {
			if a, ok := leafkit.Decode(subs)["subscriptions"].([]any); ok && len(a) > 0 {
				notes = append(notes, fmt.Sprintf("the agent's application holds %d gateway subscription(s)", len(a)))
			}
		}

		return &leafkit.Planned{
			Notes: notes,
			Steps: []leafkit.Step{{
				Item: leafkit.WithBefore(leafkit.Item("delete", http.MethodDelete, pathAgent, kindAgent, id, ""), raw),
				Run:  func() ([]byte, error) { return nil, svc.DeleteAgent(id) },
			}},
			Result: func([][]byte) (aicmd.Action, error) {
				return leafkit.ConfirmGone(kindAgent, id, func() ([]byte, error) { return svc.GetAgent(id) })
			},
		}, nil
	})
}

// lifecycle is a catalog transition: publish, unpublish, retire.
type lifecycle struct {
	use, short, tier, verb, status, target string
	from                                   []string // states the transition starts from
	run                                    func(svc gamma.Service, id string) ([]byte, error)
	securityRelevant                       bool
}

func newPublishCmd(f *factory.Factory) *cobra.Command {
	return newLifecycleCmd(f, lifecycle{
		use: "publish", short: "Publish an agent in the catalog", tier: cmdmeta.TierWrite, verb: "_publish",
		status: "published", target: "PUBLISHED", from: []string{"REGISTERED"}, securityRelevant: true,
		run: func(svc gamma.Service, id string) ([]byte, error) { return svc.PublishAgent(id) },
	})
}

func newUnpublishCmd(f *factory.Factory) *cobra.Command {
	return newLifecycleCmd(f, lifecycle{
		use: "unpublish", short: "Move a published agent back to registered", tier: cmdmeta.TierWrite, verb: "_unpublish",
		status: "unpublished", target: "REGISTERED", from: []string{"PUBLISHED"},
		run: func(svc gamma.Service, id string) ([]byte, error) { return svc.UnpublishAgent(id) },
	})
}

func newRetireCmd(f *factory.Factory) *cobra.Command {
	return newLifecycleCmd(f, lifecycle{
		use: "retire", short: "Retire an agent for good (read-only afterwards)", tier: cmdmeta.TierDangerous, verb: "_retire",
		status: "retired", target: "RETIRED", from: []string{"REGISTERED", "PUBLISHED", "DEPRECATED"},
		run: func(svc gamma.Service, id string) ([]byte, error) { return svc.RetireAgent(id) },
	})
}

func newLifecycleCmd(f *factory.Factory, lc lifecycle) *cobra.Command {
	s := spec(lc.use, lc.short, []string{"id"}, lc.tier)
	s.Example = "gctl ai agent " + lc.use + " <id> --dry-run\ngctl ai agent " + lc.use + " <id> --confirm <token>"
	s.SecurityRelevant = lc.securityRelevant
	s.Idempotent = leafkit.True

	return leafkit.Mutate(f, s, nil, func(svc gamma.Service, args []string) (*leafkit.Planned, error) {
		id := args[0]

		m, raw, err := readAgent(svc, id)
		if err != nil {
			return nil, err
		}

		state := leafkit.Str(m, "catalogState")
		if state == lc.target {
			return &leafkit.Planned{Unchanged: &aicmd.Action{ID: id, Status: "unchanged", Fields: agentFields(m)}}, nil
		}

		allowed := false

		for _, s := range lc.from {
			if s == state {
				allowed = true
			}
		}

		if !allowed {
			return nil, clierr.Conflict("the agent is %s; %s applies to an agent that is %v", clierr.Sanitize(state), lc.use, lc.from)
		}

		var notes []string
		if lc.target == "RETIRED" {
			notes = append(notes, "a retired agent is read-only for good: no update, owner, sponsor or card change")
		}

		return &leafkit.Planned{
			Notes: notes,
			Steps: []leafkit.Step{{
				Item: leafkit.WithBefore(leafkit.Item(lc.use, http.MethodPost, pathAgent+"/"+lc.verb, kindAgent, id, state+" -> "+lc.target), raw),
				Run:  func() ([]byte, error) { return lc.run(svc, id) },
			}},
			Result: func([][]byte) (aicmd.Action, error) {
				after, _, err := readAgent(svc, id)
				if err != nil {
					return aicmd.Action{}, err
				}

				if err := leafkit.Expect("catalogState", leafkit.Str(after, "catalogState"), lc.target); err != nil {
					return aicmd.Action{}, err
				}

				return aicmd.Action{ID: id, Status: lc.status, Fields: agentFields(after)}, nil
			},
		}, nil
	})
}
