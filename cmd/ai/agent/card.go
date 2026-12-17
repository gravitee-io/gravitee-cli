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
	"net/http"
	"net/url"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/agent/leafkit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

// Card fields are written by whoever publishes the card: untrusted.
var cardUntrusted = []string{"name", "description", "a2aCard", "entrypoints"}

func newCardCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("card", "Manage agent A2A cards")
	aicmd.ROHelp(cmd, "Parse agent A2A cards", "")
	cmd.AddCommand(newCardSetCmd(f), newCardRemoveCmd(f), newCardFetchCmd(f), newCardParseCmd(f))

	return cmd
}

// readCard reads an A2A card file and checks it is one JSON object.
func readCard(f *factory.Factory, file string) (string, error) {
	card, err := leafkit.ReadText(file, f.IOStreams.In, "-f")
	if err != nil {
		return "", err
	}

	var c map[string]any
	if json.Unmarshal([]byte(card), &c) != nil || c == nil {
		return "", clierr.Usage("-f must hold one JSON object (an A2A agent card)")
	}

	return card, nil
}

func entrypointCount(m map[string]any) int {
	a, _ := leafkit.At(m, "definition.entrypoints").([]any)

	return len(a)
}

func newCardSetCmd(f *factory.Factory) *cobra.Command {
	var file string

	s := spec("set", "Give an agent its A2A card, or replace it", []string{"id"}, cmdmeta.TierWrite)
	s.Example = "gctl ai agent card set <id> -f card.json --dry-run\n" +
		"gctl ai agent card set <id> -f card.json --confirm <token>"
	s.Idempotent = leafkit.True
	s.Long = "Attach an A2A agent card to an agent of the manual source: the card's name, description, version and " +
		"endpoints replace the agent's. An agent imported from a provider is refused by the server."

	return leafkit.Mutate(f, s, func(cmd *cobra.Command) {
		cmd.Flags().StringVarP(&file, "file", "f", "", "A2A agent card (JSON; - for stdin)")
	}, func(svc gamma.Service, args []string) (*leafkit.Planned, error) {
		id := args[0]

		card, err := readCard(f, file)
		if err != nil {
			return nil, err
		}

		m, raw, err := readAgent(svc, id)
		if err != nil {
			return nil, err
		}

		if leafkit.Str(m, "definition.a2aCard") == card {
			return &leafkit.Planned{Unchanged: &aicmd.Action{ID: id, Status: "unchanged", Fields: agentFields(m)}}, nil
		}

		body := map[string]string{"card": card}

		return &leafkit.Planned{
			Steps: []leafkit.Step{{
				Item: leafkit.WithBody(leafkit.WithBefore(leafkit.Item("set-card", http.MethodPut, pathAgent+"/a2aCard", kindAgent, id, ""), raw), body),
				Run:  func() ([]byte, error) { return svc.SetAgentCard(id, body) },
			}},
			Result: func([][]byte) (aicmd.Action, error) {
				after, _, err := readAgent(svc, id)
				if err != nil {
					return aicmd.Action{}, err
				}

				fields := agentFields(after)
				fields["entrypoints"] = entrypointCount(after)

				return aicmd.Action{ID: id, Status: "card-set", Fields: fields}, nil
			},
		}, nil
	})
}

func newCardRemoveCmd(f *factory.Factory) *cobra.Command {
	s := spec("remove", "Remove the A2A card of a custom agent", []string{"id"}, cmdmeta.TierDangerous)
	s.Example = "gctl ai agent card remove <id> --dry-run\n" +
		"gctl ai agent card remove <id> --confirm <token>"
	s.Idempotent = leafkit.True
	s.Long = "Take the card off a custom agent of the manual source, with its A2A endpoints. The name, description " +
		"and version the card gave stay."

	return leafkit.Mutate(f, s, nil, func(svc gamma.Service, args []string) (*leafkit.Planned, error) {
		id := args[0]

		m, raw, err := readAgent(svc, id)
		if err != nil {
			return nil, err
		}

		if leafkit.Str(m, "definition.a2aCard") == "" && entrypointCount(m) == 0 {
			return &leafkit.Planned{Unchanged: &aicmd.Action{ID: id, Status: "unchanged", Fields: agentFields(m)}}, nil
		}

		return &leafkit.Planned{
			Notes: []string{"removes the agent's A2A endpoints with the card"},
			Steps: []leafkit.Step{{
				Item: leafkit.WithBefore(leafkit.Item("remove-card", http.MethodDelete, pathAgent+"/a2aCard", kindAgent, id, ""), raw),
				Run:  func() ([]byte, error) { return svc.RemoveAgentCard(id) },
			}},
			Result: func([][]byte) (aicmd.Action, error) {
				after, _, err := readAgent(svc, id)
				if err != nil {
					return aicmd.Action{}, err
				}

				n := entrypointCount(after)
				if n != 0 || leafkit.Str(after, "definition.a2aCard") != "" {
					return aicmd.Action{}, clierr.Conflict("the agent still has a card or %d endpoint(s) after the removal", n)
				}

				fields := agentFields(after)
				fields["entrypoints"] = 0

				return aicmd.Action{ID: id, Status: "card-removed", Fields: fields}, nil
			},
		}, nil
	})
}

func newCardFetchCmd(f *factory.Factory) *cobra.Command {
	var (
		rawURL, headerName string
		headerStdin        bool
	)

	s := spec("fetch", "Fetch an A2A card from a URL through the control plane", nil, cmdmeta.TierWrite)
	s.Untrusted = cardUntrusted
	s.Long = "The control plane fetches the card (a .json URL as is, otherwise {url}/.well-known/agent-card.json) " +
		"and answers the definition it prefills. Nothing is stored, but the server makes an outbound call, so the " +
		"leaf is a write and is not in gctl-ro (07 T8). A credential for the fetch is read from stdin only."
	s.Example = "gctl ai agent card fetch --url https://agents.example.com/billing -o json\n" +
		"gctl ai agent card fetch --url https://agents.example.com/billing --dry-run\n" +
		"gctl ai agent card fetch --url https://agents.example.com/billing --confirm <token>\n" +
		"printf '%s' \"$TOKEN\" | gctl ai agent card fetch --url https://agents.example.com/billing --auth-header-name Authorization --auth-header-stdin"

	return leafkit.Mutate(f, s, func(cmd *cobra.Command) {
		cmd.Flags().StringVar(&rawURL, "url", "", "Card URL or agent base URL (http or https)")
		cmd.Flags().StringVar(&headerName, "auth-header-name", "", "Header that carries the credential for this fetch")
		cmd.Flags().BoolVar(&headerStdin, "auth-header-stdin", false, "Read the header value from stdin (never a flag)")
	}, func(svc gamma.Service, _ []string) (*leafkit.Planned, error) {
		u, err := url.Parse(rawURL)
		if rawURL == "" || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, clierr.Usage("--url must be an http or https URL")
		}

		if u.User != nil {
			return nil, clierr.Usage("--url must not carry credentials").WithHint("use --auth-header-name with --auth-header-stdin")
		}

		if headerStdin != (headerName != "") {
			return nil, clierr.Usage("--auth-header-name and --auth-header-stdin go together")
		}

		body := map[string]any{"url": rawURL}

		if headerStdin {
			v, err := leafkit.ReadSecretLine(f.IOStreams.In, "--auth-header-stdin")
			if err != nil {
				return nil, err
			}

			body["authHeaderName"] = headerName
			body["authHeaderValue"] = v
		}

		return &leafkit.Planned{
			Notes: []string{"the control plane makes an outbound call to the URL host; nothing is stored"},
			Steps: []leafkit.Step{{
				Item: leafkit.WithBody(leafkit.Item("fetch", http.MethodPost, pathAgents+"/_fetchCard", "agent-card", "", u.Host), body),
				Run: func() ([]byte, error) {
					out, err := svc.FetchAgentCard(body)

					return out, cardFetchError(err)
				},
			}},
			Output: func(resp [][]byte) error { return leafkit.PrintDoc(f, resp[0], "") },
		}, nil
	})
}

// cardFetchError keeps the server's classification of a failed card fetch
// and names what to do for the three codes the AIM spec documents. The
// control plane answers 502 for all of them; only fetch_failed (an
// unreachable host among its causes) can pass on a retry. Live, a host that
// is not public is fetch_failed too, not invalid_url (K5b.6).
func cardFetchError(err error) error {
	if err == nil {
		return nil
	}

	ce := clierr.Classify(err)

	switch ce.TechnicalCode {
	case "agent.card.auth_required":
		return ce.WithRetryable(false).
			WithHint("the card endpoint asks for credentials: pass --auth-header-name with --auth-header-stdin")
	case "agent.card.invalid_url":
		return ce.WithHint("--url must be an http(s) URL of a public host")
	case "agent.card.invalid":
		return ce.WithHint("the URL answered a body that is not an A2A agent card")
	case "agent.card.fetch_failed":
		return ce.WithHint("the control plane could not fetch a card from the URL: the host is unreachable or not " +
			"public, it redirected to a host that is not public, answered a non-2xx status, or sent over 1 MiB")
	}

	return ce
}

func newCardParseCmd(f *factory.Factory) *cobra.Command {
	var file string

	s := spec("parse", "Read an A2A card file into the definition it prefills", nil, cmdmeta.TierRead)
	s.Untrusted = cardUntrusted
	s.Long = "Send a pasted card to the server's parser (no network call, nothing stored) and print the agent " +
		"definition it yields, with every endpoint and its transport. This read is a POST that stores nothing; " +
		"gctl-ro allows it."
	s.Example = "gctl ai agent card parse -f card.json -o json"

	return leafkit.GetWith(f, s, "", func(cmd *cobra.Command) {
		cmd.Flags().StringVarP(&file, "file", "f", "", "A2A agent card (JSON; - for stdin)")
	}, func(svc gamma.Service, _ []string) ([]byte, error) {
		card, err := readCard(f, file)
		if err != nil {
			return nil, err
		}

		return svc.ParseAgentCard(map[string]string{"card": card})
	})
}
