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
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/agent/leafkit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/redact"
)

const pathIdentity = pathAgent + "/identity"

// noIdentity is printed (stderr) when the server answers 204.
const noIdentity = "the agent has no identity (HTTP 204)"

func newIdentityCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("identity", "Manage the identity binding of an agent")
	aicmd.ROHelp(cmd, "Show the identity binding of an agent", "")

	cmd.AddCommand(
		newIdentityGetCmd(f), newIdentitySuggestCmd(f), newIdentityLinkCmd(f), newIdentityUnlinkCmd(f),
		newIdentityLinkAMCmd(f), newIdentityCreateAMCmd(f), newIdentityAMClientsCmd(f),
	)

	return cmd
}

func newIdentityGetCmd(f *factory.Factory) *cobra.Command {
	s := spec("get", "Show an agent's identity binding", []string{"id"}, cmdmeta.TierRead)
	s.Example = "gctl ai agent identity get <id> -o json"

	return leafkit.Get(f, s, noIdentity, func(svc gamma.Service, args []string) ([]byte, error) {
		return svc.AgentIdentity(args[0])
	})
}

func newIdentitySuggestCmd(f *factory.Factory) *cobra.Command {
	s := spec("suggest", "Show the identity an import found for an agent", []string{"id"}, cmdmeta.TierRead)
	s.Example = "gctl ai agent identity suggest <id> -o json"

	return leafkit.Get(f, s, "nothing to suggest (HTTP 204)", func(svc gamma.Service, args []string) ([]byte, error) {
		return svc.AgentIdentitySuggestion(args[0])
	})
}

func newIdentityAMClientsCmd(f *factory.Factory) *cobra.Command {
	s := spec("am-clients", "List the AM clients an agent can take as its identity", []string{"id"}, cmdmeta.TierRead)
	s.Long = "List the agents of the default domain of the organization's Access Management connection that the " +
		"agent can take as its identity. Each item is {identityId, name, description}: pass identityId to " +
		"'gctl ai agent identity link-am <id> --identity-id <identityId>'; -o id prints the identityIds. A client " +
		"already bound to an agent is not listed."
	s.Example = "gctl ai agent identity am-clients <id>\n" +
		"gctl ai agent identity am-clients <id> -o id"

	return leafkit.List(f, s, leafkit.ListOpts{
		Unpaged: true,
		// Live items carry [description, identityId, name] (spike SB-AG-1,
		// re-read WP5-R10): no id and no clientId.
		IDKey: "identityId",
		Columns: []aicmd.Column{
			leafkit.Col("name", "name"), leafkit.Col("identity-id", "identityId"), leafkit.Col("description", "description"),
		},
	}, func(svc gamma.Service, args []string, _ gamma.ListOpts) (gamma.Page, error) {
		return svc.AgentAMClients(args[0])
	})
}

// identityFields reports a read-back identity.
func identityFields(raw []byte) map[string]any {
	m := leafkit.Decode(raw)
	out := leafkit.Pick(m, "source", "clientId", "accessManagementClient")

	if pid := leafkit.Str(m, "provider.id"); pid != "" {
		out["providerId"] = pid
	}

	if aid := leafkit.Str(m, "application.id"); aid != "" {
		out["applicationId"] = aid
	}

	out["bound"] = len(bytes.TrimSpace(raw)) > 0

	return out
}

// refuseBoundAgent exits 6 when the agent has an identity (live 4.14.3:
// GET identity 200 when bound, 204 when not). Unlinking archives the
// gateway application, so it is never done implicitly.
func refuseBoundAgent(svc gamma.Service, id, msg string) error {
	current, err := svc.AgentIdentity(id)
	if err != nil {
		return err
	}

	if len(bytes.TrimSpace(current)) == 0 {
		return nil
	}

	return clierr.Conflict("%s", msg).
		WithHint("run 'gctl ai agent identity unlink " + id + "' first (it archives the agent's gateway application)")
}

// planLink plans a binding. An agent already bound the way asked (same
// reports true for its identity) is "unchanged" and nothing is sent (the
// server answers 409 agent.identity.exists to a second POST, WP5-R3); any
// other binding exits 6.
func planLink(svc gamma.Service, id, action, path, desc string, body any, same func(map[string]any) bool,
	run func() ([]byte, error),
) (*leafkit.Planned, error) {
	current, err := svc.AgentIdentity(id)
	if err != nil {
		return nil, err
	}

	if len(bytes.TrimSpace(current)) > 0 {
		if same(leafkit.Decode(current)) {
			return &leafkit.Planned{Unchanged: &aicmd.Action{ID: id, Status: "unchanged", Fields: identityFields(current)}}, nil
		}

		return nil, clierr.Conflict("the agent already has another identity").
			WithHint("run 'gctl ai agent identity get " + id + "'; unlink it first to bind another")
	}

	return &leafkit.Planned{
		Notes: []string{"creates the agent's gateway application, carrying the client id"},
		Steps: []leafkit.Step{{
			Item: leafkit.WithBody(leafkit.Item(action, http.MethodPost, path, "agent-identity", id, desc), body),
			Run:  run,
		}},
		Result: func([][]byte) (aicmd.Action, error) {
			after, err := svc.AgentIdentity(id)
			if err != nil {
				return aicmd.Action{}, err
			}

			fields := identityFields(after)
			if fields["bound"] != true {
				return aicmd.Action{}, clierr.Conflict("the agent has no identity after the link")
			}

			return aicmd.Action{ID: id, Status: "linked", Fields: fields}, nil
		},
	}, nil
}

func newIdentityLinkCmd(f *factory.Factory) *cobra.Command {
	var provider, clientID string

	s := spec("link", "Bind an agent to a client of an Agent Identity Provider", []string{"id"}, cmdmeta.TierWrite)
	s.Example = "gctl ai agent identity link <id> --provider <providerId> --client-id <clientId> --dry-run\n" +
		"gctl ai agent identity link <id> --provider <providerId> --client-id <clientId> --confirm <token>"
	s.SecurityRelevant = true
	s.Idempotent = leafkit.True
	s.Long = "Associate the agent with an OAuth client that exists at an Agent Identity Provider. The server " +
		"creates the agent's gateway application, named after the agent and carrying the client id (it grants the " +
		"agent a gateway identity). An agent bound to that client already reports \"unchanged\"; an agent with another " +
		"identity exits 6. Either way nothing is sent. While the " +
		"agent is bound, neither the agent nor the provider can be deleted; 'agent identity unlink' removes the " +
		"binding and archives the application."

	return leafkit.Mutate(f, s, func(cmd *cobra.Command) {
		cmd.Flags().StringVar(&provider, "provider", "", "Agent Identity Provider id")
		cmd.Flags().StringVar(&clientID, "client-id", "", "Client id the agent presents")
	}, func(svc gamma.Service, args []string) (*leafkit.Planned, error) {
		if provider == "" || clientID == "" {
			return nil, clierr.Usage("--provider and --client-id are required")
		}

		if len(clientID) > 256 {
			return nil, clierr.Usage("--client-id is longer than 256 characters")
		}

		body := map[string]string{"providerId": provider, "clientId": clientID}

		same := func(cur map[string]any) bool {
			return leafkit.Str(cur, "source") == "EXTERNAL_PROVIDER" && leafkit.Str(cur, "provider.id") == provider &&
				leafkit.Str(cur, "clientId") == clientID
		}

		return planLink(svc, args[0], "link", pathIdentity, "provider "+provider, body, same, func() ([]byte, error) {
			return svc.LinkAgentIdentity(args[0], body)
		})
	})
}

func newIdentityLinkAMCmd(f *factory.Factory) *cobra.Command {
	var identityID string

	s := spec("link-am", "Bind an agent to an existing Access Management client", []string{"id"}, cmdmeta.TierWrite)
	s.Example = "gctl ai agent identity link-am <id> --identity-id <identityId> --dry-run\n" +
		"gctl ai agent identity link-am <id> --identity-id <identityId> --confirm <token>"
	s.SecurityRelevant = true
	s.Idempotent = leafkit.True
	s.Long = "Create the agent's gateway application with the client id of an Access Management client that " +
		"exists already (see 'agent identity am-clients'). Nothing is written in Access Management. An agent " +
		"linked to that client already reports \"unchanged\"; an agent with another identity (a created AM client " +
		"included) exits 6. Either way nothing is sent."

	return leafkit.Mutate(f, s, func(cmd *cobra.Command) {
		cmd.Flags().StringVar(&identityID, "identity-id", "", "The id Access Management gives the client (am-clients IDENTITY-ID)")
	}, func(svc gamma.Service, args []string) (*leafkit.Planned, error) {
		if identityID == "" {
			return nil, clierr.Usage("--identity-id is required").WithHint("list them with 'gctl ai agent identity am-clients " + args[0] + "'")
		}

		body := map[string]string{"identityId": identityID}

		// Only a LINKED client is the same binding: a CREATED one (create-am)
		// is deleted from Access Management by the unlink, a linked one is not.
		same := func(cur map[string]any) bool {
			return leafkit.Str(cur, "source") == "ACCESS_MANAGEMENT" && leafkit.Str(cur, "accessManagementClient") == "LINKED" &&
				leafkit.Str(cur, "accessManagementIdentityId") == identityID
		}

		return planLink(svc, args[0], "link-am", pathIdentity+"/access-management/_link", "AM client "+identityID, body, same, func() ([]byte, error) {
			return svc.LinkAgentIdentityAM(args[0], body)
		})
	})
}

func newIdentityUnlinkCmd(f *factory.Factory) *cobra.Command {
	s := spec("unlink", "Remove the identity binding of an agent", []string{"id"}, cmdmeta.TierDangerous)
	s.Example = "gctl ai agent identity unlink <id> --dry-run\n" +
		"gctl ai agent identity unlink <id> --confirm <token>"
	s.Idempotent = leafkit.True
	s.Long = "Delete the agent's identity and archive its gateway application: every subscription the application " +
		"holds is closed and its API keys are deleted. This cannot be undone (APIM keeps the archived application; a " +
		"later link creates a new one). An AM client this module created (create-am) is deleted with it; a linked " +
		"one (link-am) stays in Access Management. An agent with no identity reports \"unchanged\" and nothing is sent."

	return leafkit.Mutate(f, s, nil, func(svc gamma.Service, args []string) (*leafkit.Planned, error) {
		id := args[0]

		current, err := svc.AgentIdentity(id)
		if err != nil {
			return nil, err
		}

		if len(bytes.TrimSpace(current)) == 0 {
			return &leafkit.Planned{Unchanged: &aicmd.Action{ID: id, Status: "unchanged", Fields: map[string]any{"bound": false}}}, nil
		}

		return &leafkit.Planned{
			Notes: []string{
				"archives the agent's gateway application: its subscriptions close and its API keys are deleted; this cannot be undone",
			},
			Steps: []leafkit.Step{{
				Item: leafkit.WithBefore(leafkit.Item("unlink", http.MethodDelete, pathIdentity, "agent-identity", id, ""), current),
				Run:  func() ([]byte, error) { return nil, svc.UnlinkAgentIdentity(id) },
			}},
			Result: func([][]byte) (aicmd.Action, error) {
				after, err := svc.AgentIdentity(id)
				if err != nil {
					return aicmd.Action{}, err
				}

				if len(bytes.TrimSpace(after)) > 0 {
					return aicmd.Action{}, clierr.Conflict("the agent still has an identity after the unlink")
				}

				return aicmd.Action{ID: id, Status: "unlinked", Fields: map[string]any{"bound": false}}, nil
			},
		}, nil
	})
}

// amAgentTypes are the agent types of an Access Management agent (aim 6.0.0
// AccessManagementAgentIdentityRequest.agentType).
var amAgentTypes = []string{"USER_EMBEDDED", "HOSTED_DELEGATED", "AUTONOMOUS"}

// amSecretFile is what create-am reports about the secret file.
type amSecretFile struct {
	Path  string `json:"path"`
	Bytes int    `json:"bytes"`
}

// createAMBody builds the AccessManagementAgentIdentityRequest from -f or
// the flags and checks it before any call.
func createAMBody(f *factory.Factory, file, agentType, clientID string, redirects []string) (map[string]any, error) {
	var body map[string]any

	if file != "" {
		if agentType != "" || clientID != "" || len(redirects) > 0 {
			return nil, clierr.Usage("-f cannot be combined with --agent-type, --client-id or --redirect-uri")
		}

		raw, err := leafkit.ReadDoc(file, f.IOStreams.In, "-f")
		if err != nil {
			return nil, err
		}

		if body = leafkit.Decode(raw); body == nil {
			return nil, clierr.Usage("-f must hold one object (AccessManagementAgentIdentityRequest)")
		}
	} else {
		body = map[string]any{"agentType": agentType}

		if clientID != "" {
			body["clientId"] = clientID
		}

		if len(redirects) > 0 {
			body["redirectUris"] = redirects
		}
	}

	return body, checkCreateAMBody(body)
}

// checkCreateAMBody refuses what the server would refuse, and any secret:
// Access Management generates the client secret.
func checkCreateAMBody(body map[string]any) error {
	if t := leafkit.Str(body, "agentType"); !slices.Contains(amAgentTypes, t) {
		return clierr.Usage("an agent type is required: one of %s", strings.Join(amAgentTypes, ", ")).
			WithHint("pass --agent-type, or agentType in -f")
	}

	for k := range body {
		if redact.IsSecretKey(k) {
			return clierr.Usage("-f holds the secret field %q; Access Management generates the client secret", clierr.Sanitize(k))
		}
	}

	if _, ok := body["cimdUrl"]; !ok {
		return nil
	}

	for _, k := range []string{"jwks", "jwksUri", "spiffe"} {
		if _, both := body[k]; both {
			return clierr.Usage("cimdUrl cannot be combined with %s", k)
		}
	}

	return nil
}

// createAMPreflight checks the secret file and that the agent has no
// identity yet, before any write.
func createAMPreflight(svc gamma.Service, id, secretFile string, force, dryRun bool) error {
	if secretFile == "" && !dryRun {
		return clierr.Usage("--secret-file is required: Access Management returns the client secret only once")
	}

	if secretFile != "" {
		if err := gamma.CheckSecretFile(secretFile, force); err != nil {
			return createAMFileError(err, "")
		}
	}

	current, err := svc.AgentIdentity(id)
	if err != nil {
		return err
	}

	if len(bytes.TrimSpace(current)) > 0 {
		return clierr.Conflict("the agent already has an identity; nothing was created").
			WithHint("run 'gctl ai agent identity get " + id + "'; unlink it first to bind another")
	}

	return nil
}

// createAMRun makes the call and writes the one-time secret to the file at
// once, so it is saved even when the read-back fails.
func createAMRun(f *factory.Factory, svc gamma.Service, id string, body any, written *amSecretFile, force bool) func() ([]byte, error) {
	return func() ([]byte, error) {
		out, secret, err := svc.CreateAgentIdentityAM(id, body)
		if err != nil {
			return nil, err
		}

		if secret.IsZero() {
			aicmd.NewPrinter(f).Warn("Access Management returned no client secret; nothing was written")

			return out, nil
		}

		n, err := secret.WriteFile(written.Path, force)
		if err != nil {
			return nil, createAMFileError(err, id)
		}

		written.Bytes = n

		return out, nil
	}
}

func newIdentityCreateAMCmd(f *factory.Factory) *cobra.Command {
	var (
		file, agentType, clientID, secretFile string
		redirects                             []string
		force                                 bool
		leaf                                  *cobra.Command
	)

	s := spec("create-am", "Create an Access Management client for an agent and bind it", []string{"id"}, cmdmeta.TierWrite)
	s.SecurityRelevant = true // T6: a new OAuth client and gateway application grant the agent an identity
	s.Long = "Create an OAuth client for the agent in the default domain of the organization's Access Management " +
		"connection (named after the agent) and the agent's gateway application carrying its client id. Access " +
		"Management returns the client secret ONCE: it is written to --secret-file (a new file, mode 0600; an " +
		"existing regular file only with --force, a symbolic link never) and never printed; stdout carries " +
		"{path, bytes}. An agent that already has an identity exits 6 and nothing is sent. 'agent identity unlink' " +
		"deletes the client again and archives the application (this cannot be undone). The confirm token binds " +
		"--secret-file and --force: give the dry run the same ones as the confirmed run."
	s.Example = "gctl ai agent identity create-am <agentId> --agent-type AUTONOMOUS --secret-file ./agent.secret --dry-run\n" +
		"gctl ai agent identity create-am <agentId> -f am-identity.yaml --secret-file ./agent.secret --confirm <token>"

	return leafkit.Mutate(f, s, func(cmd *cobra.Command) {
		leaf = cmd
		cmd.Flags().StringVarP(&file, "file", "f", "", "AccessManagementAgentIdentityRequest (JSON or YAML; - for stdin)")
		cmd.Flags().StringVar(&agentType, "agent-type", "", "Agent type: "+strings.Join(amAgentTypes, ", "))
		cmd.Flags().StringVar(&clientID, "client-id", "", "Client id to give the client (Access Management picks one when absent)")
		cmd.Flags().StringSliceVar(&redirects, "redirect-uri", nil, "Redirect URI of the client (repeatable)")
		cmd.Flags().StringVar(&secretFile, "secret-file", "", "Write the one-time client secret to this new file (0600)")
		cmd.Flags().BoolVar(&force, "force", false, "Replace an existing regular --secret-file (never a symbolic link)")
		cmdmeta.FlagEnum(cmd, "agent-type", amAgentTypes...)
	}, func(svc gamma.Service, args []string) (*leafkit.Planned, error) {
		id := args[0]

		body, err := createAMBody(f, file, agentType, clientID, redirects)
		if err != nil {
			return nil, err
		}

		dryRun, _ := leaf.Flags().GetBool("dry-run")
		if err := createAMPreflight(svc, id, secretFile, force, dryRun); err != nil {
			return nil, err
		}

		written := &amSecretFile{Path: secretFile}

		return &leafkit.Planned{
			Notes: []string{
				"creates an OAuth client in the default domain of the organization's Access Management connection and the agent's gateway application",
				secretFileNote(secretFile, force),
			},
			Steps: []leafkit.Step{{
				Item: leafkit.WithBody(leafkit.Item("create-am", http.MethodPost, pathIdentity+"/access-management", "agent-identity", id,
					"agentType "+leafkit.Str(body, "agentType")), body),
				Run: createAMRun(f, svc, id, body, written, force),
			}},
			Result: func([][]byte) (aicmd.Action, error) {
				after, err := svc.AgentIdentity(id)
				if err != nil {
					return aicmd.Action{}, err
				}

				fields := identityFields(after)
				if fields["bound"] != true || fields["source"] != "ACCESS_MANAGEMENT" {
					return aicmd.Action{}, clierr.Conflict("the agent has no Access Management identity after the create")
				}

				fields["secretFile"] = *written

				return aicmd.Action{ID: id, Status: "created", Fields: fields}, nil
			},
		}, nil
	})
}

// secretFileNote names where the one-time secret goes. It is a plan note,
// so the confirm token binds the --secret-file path and --force
// (SEC-WP5C1-04): a token from a dry run for one file, or without --force,
// does not confirm a run that writes, or replaces, another file.
func secretFileNote(path string, force bool) string {
	switch {
	case path == "":
		return "the one-time client secret is written to --secret-file (0600) and never printed; no --secret-file " +
			"given: this plan confirms no run (give the dry run the --secret-file of the confirmed run)"
	case force:
		return fmt.Sprintf("the one-time client secret is written to %q (0600, replacing an existing regular file: --force) and never printed",
			clierr.Sanitize(path))
	default:
		return fmt.Sprintf("the one-time client secret is written to the new file %q (0600) and never printed", clierr.Sanitize(path))
	}
}

// createAMFileError explains a --secret-file that cannot be used: before
// the call nothing was created; after it the identity exists without its
// saved secret, so the way out is unlink and create again.
func createAMFileError(err error, id string) *clierr.Error {
	hint := "choose a new --secret-file path; nothing was created"
	if id != "" {
		hint = "the identity was created but its secret could not be saved: run 'gctl ai agent identity unlink " + id +
			"' (it deletes the client) and create it again"
	}

	if ce, ok := clierr.As(err); ok {
		return ce.WithHint(hint)
	}

	switch {
	case errors.Is(err, gamma.ErrSecretFileExists):
		return clierr.Conflict("the --secret-file already exists").WithHint(hint + " (or pass --force)")
	case errors.Is(err, gamma.ErrSecretFileSymlink):
		return clierr.Usage("the --secret-file is a symbolic link").WithHint(hint)
	default:
		return clierr.Usage("cannot use the --secret-file: %s", clierr.Sanitize(err.Error())).WithHint(hint)
	}
}
