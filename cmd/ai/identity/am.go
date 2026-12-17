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

package identity

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aileaf"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/redact"
)

// amScope is the --am-env / --domain pair of every AM-backed leaf.
type amScope struct {
	env, domain string
}

func (s *amScope) addFlags(cmd *cobra.Command) {
	cmd.Flags().StringVar(&s.env, "am-env", "", "AM environment id ('gctl ai platform am env list')")
	cmd.Flags().StringVar(&s.domain, "domain", "", "AM domain id ('gctl ai platform am domain list')")
}

func (s *amScope) validate() error {
	if s.env == "" || s.domain == "" {
		return clierr.Usage("--am-env and --domain are required").
			WithHint("run 'gctl ai platform am env list' and 'gctl ai platform am domain list --am-env <id>'")
	}

	if err := aileaf.ValidateID("AM environment id", s.env); err != nil {
		return err
	}

	return aileaf.ValidateID("AM domain id", s.domain)
}

// path is the plan path of the domain ({AIM}/identity/…/domains/{d}).
func (s *amScope) path() string {
	return "{AIM}/identity/environments/" + s.env + "/domains/" + s.domain
}

func scopedList(f *factory.Factory, h aileaf.Help, paged bool, cols []aicmd.Column,
	fetch func(svc gamma.Service, s *amScope, o gamma.ListOpts) (gamma.Page, error),
) *cobra.Command {
	s := &amScope{}
	cmd := aileaf.ListLeaf(f, h, aicmd.NoArgs, paged, cols, func(svc gamma.Service, _ []string, o gamma.ListOpts) (gamma.Page, error) {
		if err := s.validate(); err != nil {
			return gamma.Page{}, err
		}

		return fetch(svc, s, o)
	})
	s.addFlags(cmd)

	return cmd
}

func scopedRead(f *factory.Factory, h aileaf.Help, args cobra.PositionalArgs,
	fetch func(svc gamma.Service, s *amScope, a []string) ([]byte, error),
) *cobra.Command {
	s := &amScope{}
	cmd := aileaf.ReadLeaf(f, h, args, func(svc gamma.Service, a []string) ([]byte, error) {
		if err := s.validate(); err != nil {
			return nil, err
		}

		for _, id := range a {
			if err := aileaf.ValidateID("id", id); err != nil {
				return nil, err
			}
		}

		return fetch(svc, s, a)
	})
	s.addFlags(cmd)

	return cmd
}

// ---- AM agents ----------------------------------------------------------

func newAMAgentGroup(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("am-agent", "Manage AM agents")
	aicmd.ROHelp(cmd, "Browse AM agents", "")

	cmd.AddCommand(
		scopedList(f, aileaf.Help{
			Use: "list", Short: "List AM agents",
			Long:    "List the agent clients of an AM domain, through AIM (GET {AIM}/identity/environments/{amEnv}/domains/{domain}/agents).",
			Example: "  gctl ai identity am-agent list --am-env <amEnvId> --domain <domainId> -o json",
		}, true, []aicmd.Column{
			aileaf.Col("ID", "id"), aileaf.Col("NAME", "name"), aileaf.Col("SUBTYPE", "subType"), aileaf.Col("ENABLED", "enabled"),
		}, func(svc gamma.Service, s *amScope, o gamma.ListOpts) (gamma.Page, error) {
			return svc.AMAgents(s.env, s.domain, o)
		}),
		scopedRead(f, aileaf.Help{
			Use: "get <agentId>", Short: "Show an AM agent",
			Long:    "Show one AM agent client (GET …/agents/{agentId}). The client secret is never returned.",
			Example: "  gctl ai identity am-agent get --am-env <amEnvId> --domain <domainId> <agentId> -o json",
		}, aicmd.ExactArgs("agentId"), func(svc gamma.Service, s *amScope, a []string) ([]byte, error) {
			return readAMAgent(svc, s, a[0])
		}),
		newAMAgentCreateCmd(f), newAMAgentUpdateCmd(f), newAMAgentDeleteCmd(f), newAMAgentSetCredentialCmd(f),
	)

	return cmd
}

func findAMAgentByName(svc gamma.Service, s *amScope, name string) (string, error) {
	page, err := svc.AMAgents(s.env, s.domain, gamma.ListOpts{All: true})
	if err != nil {
		return "", err
	}

	for _, raw := range page.Items {
		var item struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}

		if json.Unmarshal(raw, &item) == nil && item.Name == name {
			return item.ID, nil
		}
	}

	return "", nil
}

// amAgentListed reports whether the domain lists an agent with this id.
func amAgentListed(svc gamma.Service, s *amScope, id string) (bool, error) {
	page, err := svc.AMAgents(s.env, s.domain, gamma.ListOpts{All: true})
	if err != nil {
		return false, err
	}

	for _, raw := range page.Items {
		var item struct {
			ID string `json:"id"`
		}

		if json.Unmarshal(raw, &item) == nil && item.ID == id {
			return true, nil
		}
	}

	return false, nil
}

// readAMAgent reads one AM agent. AIM 4.14.3 answers an agent id the domain
// never held with AM's 403 (code am_upstream_error, upstreamStatus 403,
// "Permission denied"), not 404 (a product gap, spikes.md WP1-C7; a deleted agent's id
// is a 404). On that 403 the domain's agents are listed: when the list
// succeeds and does not hold the id, the agent does not exist (exit 5);
// otherwise the 403 stands (exit 4).
func readAMAgent(svc gamma.Service, s *amScope, id string) ([]byte, error) {
	data, err := svc.AMAgent(s.env, s.domain, id)
	if err == nil || !isAMUpstream403(err) {
		return data, err
	}

	listed, lerr := amAgentListed(svc, s, id)
	if lerr != nil || listed {
		return nil, err
	}

	return nil, clierr.NotFound("the AM agent was not found in the domain").
		WithHint("run 'gctl ai identity am-agent list --am-env <amEnvId> --domain <domainId>'; " +
			"AIM answers 403 for an agent id the domain does not hold")
}

// isAMUpstream403 reports AIM's relay of an AM 403 ({code: am_upstream_error}).
func isAMUpstream403(err error) bool {
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusForbidden {
		return false
	}

	var body struct {
		Code string `json:"code"`
	}

	return json.Unmarshal(apiErr.Body, &body) == nil && body.Code == "am_upstream_error"
}

// SecretFile is the {path, bytes} stdout carries for a secret written to a
// file (07 P1b-6).
type SecretFile struct {
	Path  string `json:"path"`
	Bytes int    `json:"bytes"`
}

//nolint:gocognit,cyclop,funlen // one linear validate → plan → confirm → write → read-back sequence, kept in one place so the order is reviewable
func newAMAgentCreateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts                              aicmd.ConfirmOpts
		s                                 amScope
		file, name, agentType, secretFile string
		force                             bool
	)

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an AM agent",
		Long: "Create an agent client in an AM domain through AIM (POST …/agents {name, agentType, …}). AM returns " +
			"the client secret once: it is written to --secret-file (mode 0600; an existing file is refused unless " +
			"--force, a symbolic link always) and never printed; stdout carries {path, bytes}. A name that already " +
			"exists in the domain exits 6 and sends nothing (AM itself would store a second agent under the same " +
			"name), so a re-run never creates a duplicate client. The command reads the agent back and exits 6 if " +
			"it differs.",
		Example: "  gctl ai identity am-agent create --am-env <amEnvId> --domain <domainId> --name my-agent \\\n" +
			"      --agent-type AUTONOMOUS --secret-file ./my-agent.secret",
		Args: aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if err := s.validate(); err != nil {
				return err
			}

			if secretFile == "" && !opts.DryRun {
				return clierr.Usage("--secret-file is required: AM returns the client secret only once")
			}

			body := map[string]any{"name": name, "agentType": agentType}

			if file != "" {
				if name != "" || agentType != "" {
					return clierr.Usage("-f cannot be combined with --name or --agent-type")
				}

				doc, err := aileaf.ReadJSONObject(f, file)
				if err != nil {
					return err
				}

				body = doc
			}

			n, _ := body["name"].(string)
			t, _ := body["agentType"].(string)

			if strings.TrimSpace(n) == "" {
				return clierr.Usage("a name is required (--name)")
			}

			if err := aileaf.StringFlagEnum("agent-type", t, gamma.AMAgentTypes); err != nil {
				return err
			}

			for k := range body {
				if redact.IsSecretKey(k) {
					return clierr.Usage("the file holds a secret field %q; AM generates the client secret", clierr.Sanitize(k))
				}
			}

			// Nested secret-keyed values (settings.…) are sent as given:
			// register them so a server error echoing one is scrubbed.
			aileaf.RegisterSecrets(body, false)

			if secretFile != "" {
				if cerr := gamma.CheckSecretFile(secretFile, force); cerr != nil {
					return secretFileError(cerr, "")
				}
			}

			svc, err := aileaf.Service(f)
			if err != nil {
				return err
			}

			// AM stores a second agent under a taken name (201, a new client
			// and secret): this check is the only guard against a re-run
			// creating a duplicate client.
			if id, ferr := findAMAgentByName(svc, &s, n); ferr != nil {
				return ferr
			} else if id != "" {
				return clierr.Conflict("an AM agent with this name already exists in the domain; nothing was created").
					WithHint(existingAgentHint(id))
			}

			plan := aileaf.NewPlan(f, c, cmdmeta.TierWrite)
			plan.Add(aicmd.PlanItem{Action: "create", Method: "POST", Path: s.path() + "/agents", Kind: "AmAgent",
				Description: "agentType " + t, BodyDigest: aicmd.BodyDigest(body)})
			plan.Add(aicmd.PlanItem{Action: "read-back", Method: "GET", Path: s.path() + "/agents/{id}"})
			plan.Note("the one-time client secret is written to --secret-file (0600) and never printed")

			proceed, err := aicmd.Confirm(f, opts, plan)
			if !proceed || err != nil {
				return err
			}

			created, secret, err := svc.AMAgentCreate(s.env, s.domain, body)
			if err != nil {
				return err
			}

			id := aileaf.Field(decodeOrNil(created), "id")

			written := SecretFile{Path: secretFile}

			if !secret.Empty() {
				n, werr := secret.WriteFile(secretFile, force)
				if werr != nil {
					return secretFileError(werr, id)
				}

				written.Bytes = n
			} else {
				aicmd.NewPrinter(f).Warn("AM returned no client secret; nothing was written")
			}

			if aileaf.ValidateID("created agent id", id) != nil {
				return aileaf.ReadBackMismatch("the server returned no usable id")
			}

			after, err := svc.AMAgent(s.env, s.domain, id)
			if err != nil {
				return err
			}

			if aileaf.Field(decodeOrNil(after), "name") != n {
				return aileaf.ReadBackMismatch("the agent name differs")
			}

			return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: "created", Target: target(f),
				Fields: map[string]any{"name": n, "clientId": aileaf.Field(decodeOrNil(after), "clientId"), "secretFile": written}})
		},
	}

	s.addFlags(cmd)
	cmd.Flags().StringVarP(&file, "file", "f", "", "The body {name, agentType, …} as JSON; - for stdin")
	cmd.Flags().StringVar(&name, "name", "", "Agent name")
	cmd.Flags().StringVar(&agentType, "agent-type", "", "Agent type: "+strings.Join(gamma.AMAgentTypes, ", "))
	cmd.Flags().StringVar(&secretFile, "secret-file", "", "Write the one-time client secret to this new file (0600)")
	cmd.Flags().BoolVar(&force, "force", false, "Replace an existing --secret-file (never a symbolic link)")
	cmdmeta.FlagEnum(cmd, "agent-type", gamma.AMAgentTypes...)
	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.SecurityRelevant(cmd) // T6: a new client; -f can set grant types and redirect URIs
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// existingAgentHint names the agent that holds a taken name. A re-run is not
// reported as "exists": AM returns the client secret only at creation, so a
// re-run can never fill --secret-file.
func existingAgentHint(id string) string {
	if aileaf.ValidateID("id", id) != nil {
		return "list the agents with 'gctl ai identity am-agent list'; the one-time secret cannot be issued again"
	}

	return "the agent " + id + " has this name: read it with 'gctl ai identity am-agent get " + id +
		"'; the one-time secret cannot be issued again"
}

func secretFileError(err error, id string) *clierr.Error {
	hint := "choose a new --secret-file path; nothing was created"
	if id != "" {
		hint = "the agent was created but its secret could not be saved: delete it and create it again"
	}

	if id != "" && aileaf.ValidateID("id", id) == nil {
		hint = "the agent " + id + " was created but its secret could not be saved: delete it and create it again"
	}

	switch {
	case errors.Is(err, gamma.ErrSecretFileExists):
		return clierr.Conflict("the --secret-file already exists").WithHint(hint + " (or pass --force)")
	case errors.Is(err, gamma.ErrSecretFileSymlink):
		return clierr.Usage("the --secret-file is a symbolic link").WithHint(hint)
	default:
		return clierr.New(clierr.CodeError, "could not write the --secret-file").WithHint(hint).WithCause(err)
	}
}

func newAMAgentUpdateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		s    amScope
		file string
	)

	cmd := &cobra.Command{
		Use:   "update <agentId>",
		Short: "Update an AM agent",
		Long: "Change an AM agent's name or description (PATCH …/agents/{agentId}) with the fields of a JSON file. " +
			"The AIM agent update applies only these two fields and silently drops any other, so a change to any " +
			"other field (enabled, redirectUris, settings …) exits 2 before the PATCH; fields that keep the agent's " +
			"current value are allowed (the output of 'get', edited) and are not sent; the file's id must be the " +
			"agent's, and its createdAt and updatedAt are ignored. The PATCH is sent only when a " +
			"field differs (a second identical run sends none); the agent is read back and the command exits 6 if a " +
			"field differs. Secret fields, at any depth, exit 2: use 'set-credential'. A name or description change " +
			"is a write. The declared maximum tier stays dangerous: re-enabling an agent or widening its access " +
			"would be, if the update could carry those fields.",
		Example: "  gctl ai identity am-agent update --am-env <amEnvId> --domain <domainId> <agentId> -f change.json",
		Args:    aicmd.ExactArgs("agentId"),
		RunE: func(c *cobra.Command, a []string) error {
			if err := s.validate(); err != nil {
				return err
			}

			id := a[0]
			if err := aileaf.ValidateID("agent id", id); err != nil {
				return err
			}

			change, err := aileaf.ReadJSONObject(f, file)
			if err != nil {
				return err
			}

			if p := aileaf.SecretKeyPath(change); p != "" {
				return clierr.Usage("update cannot send the secret field %s", p).
					WithHint("change the agent's credential with 'gctl ai identity am-agent set-credential'")
			}

			if change, err = agentChange(id, change); err != nil {
				return err
			}

			svc, err := aileaf.Service(f)
			if err != nil {
				return err
			}

			before, err := readAMAgent(svc, &s, id)
			if err != nil {
				return err
			}

			cur := decodeOrNil(before)
			if dropped := droppedAgentChanges(cur, change); len(dropped) > 0 {
				return droppedAgentFieldsUsage(dropped)
			}

			tier, notes := agentUpdateTier(cur, change)
			patch := agentPatchBody(change)

			return putIfChanged(f, c, opts, putSpec{
				id: id, kind: "AmAgent", path: s.path() + "/agents/" + id, method: "PATCH",
				before: before, cur: cur, body: change, check: patch, tier: tier, notes: notes,
				write: func() error { _, err := svc.AMAgentUpdate(s.env, s.domain, id, patch); return err },
				read:  func() ([]byte, error) { return svc.AMAgent(s.env, s.domain, id) },
			})
		},
	}

	s.addFlags(cmd)
	cmd.Flags().StringVarP(&file, "file", "f", "", "The fields to change as JSON; - for stdin")
	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous) // T3/T7: re-enabling or widening access
	cmdmeta.SecurityRelevant(cmd)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func newAMAgentDeleteCmd(f *factory.Factory) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		s    amScope
	)

	cmd := &cobra.Command{
		Use:   "delete <agentId>",
		Short: "Delete an AM agent",
		Long: "Delete an AM agent client (DELETE …/agents/{agentId}); its tokens stop working. Dangerous: confirm " +
			"with --confirm <token> from --dry-run. The command reads the agent back and exits 6 if it still exists.",
		Example: "  gctl ai identity am-agent delete --am-env <amEnvId> --domain <domainId> <agentId> --dry-run -o json",
		Args:    aicmd.ExactArgs("agentId"),
		RunE: func(c *cobra.Command, a []string) error {
			if err := s.validate(); err != nil {
				return err
			}

			id := a[0]
			if err := aileaf.ValidateID("agent id", id); err != nil {
				return err
			}

			svc, err := aileaf.Service(f)
			if err != nil {
				return err
			}

			return deleteWithReadBack(f, c, opts, deleteSpec{
				id: id, kind: "AmAgent", path: s.path() + "/agents/" + id,
				del:  func() error { return svc.AMAgentDelete(s.env, s.domain, id) },
				read: func() ([]byte, error) { return readAMAgent(svc, &s, id) },
			})
		},
	}

	s.addFlags(cmd)
	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// setCredentialLong is the help of am-agent set-credential.
const setCredentialLong = "Replace how an AM agent authenticates (PUT …/agents/{agentId}/{identity|jwks|spiffe}) with the JSON " +
	"of -f: identity {idpId} links an AM identity provider ({} unlinks; AUTONOMOUS agents take none), jwks " +
	"{enabled, jwksUri|jwks} switches the agent to private_key_jwt, spiffe {enabled, trustDomain, subject, " +
	"subjectMatchMode} binds a SPIFFE id (the trust domain must be registered in the AM domain). jwks and " +
	"spiffe need an explicit enabled: the server disables the credential when it is missing. Any other key " +
	"exits 2, and so does a private JWK member (d, p, q, dp, dq, qi, k): a JWKS credential takes public keys " +
	"only. When the agent already holds the credential (every field of the kind equal; an omitted " +
	"subjectMatchMode counts as EXACT) nothing is sent (status unchanged), so a re-run is safe. Replacing a " +
	"credential is dangerous: confirm with --confirm <token> from --dry-run. The command reads the agent " +
	"back and exits 6 if the credential is not in place."

func newAMAgentSetCredentialCmd(f *factory.Factory) *cobra.Command {
	var (
		opts       aicmd.ConfirmOpts
		s          amScope
		file, kind string
	)

	cmd := &cobra.Command{
		Use:   "set-credential <agentId>",
		Short: "Replace the credential of an AM agent",
		Long:  setCredentialLong,
		Example: "  gctl ai identity am-agent set-credential --am-env <amEnvId> --domain <domainId> <agentId> \\\n" +
			"      --kind jwks -f jwks.json --dry-run -o json",
		Args: aicmd.ExactArgs("agentId"),
		RunE: func(c *cobra.Command, a []string) error {
			id := a[0]

			body, err := readCredentialInput(f, &s, id, kind, file)
			if err != nil {
				return err
			}

			svc, err := aileaf.Service(f)
			if err != nil {
				return err
			}

			before, err := readAMAgent(svc, &s, id)
			if err != nil {
				return err
			}

			plan := aileaf.NewPlan(f, c, cmdmeta.TierDangerous)

			if credentialHolds(decodeOrNil(before), kind, body) {
				return credentialUnchanged(f, opts, plan, id, kind)
			}

			plan.Add(aicmd.PlanItem{Action: "replace", Method: "PUT", Path: s.path() + "/agents/" + id + "/" + kind,
				Kind: "AmAgentCredential", ID: id, BeforeDigest: aicmd.BeforeDigest(before), BodyDigest: aicmd.BodyDigest(body)})
			plan.Add(aicmd.PlanItem{Action: "read-back", Method: "GET", Path: s.path() + "/agents/" + id})

			proceed, err := aicmd.Confirm(f, opts, plan)
			if !proceed || err != nil {
				return err
			}

			if _, werr := svc.AMAgentSetCredential(s.env, s.domain, id, kind, body); werr != nil {
				return werr
			}

			after, err := svc.AMAgent(s.env, s.domain, id)
			if err != nil {
				return err
			}

			if !credentialReadBackOK(decodeOrNil(after), kind, body) {
				return aileaf.ReadBackMismatch("the agent does not hold the " + kind + " credential")
			}

			return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: "credential-set", Target: target(f),
				Fields: map[string]any{"kind": kind}})
		},
	}

	s.addFlags(cmd)
	cmd.Flags().StringVarP(&file, "file", "f", "", "The credential document as JSON; - for stdin")
	cmd.Flags().StringVar(&kind, "kind", "", "Credential kind: identity, jwks or spiffe")
	cmdmeta.FlagEnum(cmd, "kind", gamma.AMAgentCredentialKinds...)
	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Idempotent(cmd, true) // a re-run of a credential in place is "unchanged", no PUT
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// readCredentialInput validates the scope, the agent id and the kind, and
// reads the -f body of set-credential (checked against its kind's DTO).
func readCredentialInput(f *factory.Factory, s *amScope, id, kind, file string) (map[string]any, error) {
	if err := s.validate(); err != nil {
		return nil, err
	}

	if err := aileaf.ValidateID("agent id", id); err != nil {
		return nil, err
	}

	if err := aileaf.StringFlagEnum("kind", kind, gamma.AMAgentCredentialKinds); err != nil {
		return nil, err
	}

	body, err := aileaf.ReadJSONObject(f, file)
	if err != nil {
		return nil, err
	}

	// Registered first, so a refused body's secret is scrubbed too.
	aileaf.RegisterSecrets(body, false)

	if err := checkCredentialBody(kind, body); err != nil {
		return nil, err
	}

	return body, nil
}

// credentialUnchanged ends a set-credential whose credential is already in
// place: no PUT; a dry run prints the empty plan.
func credentialUnchanged(f *factory.Factory, opts aicmd.ConfirmOpts, plan *aicmd.Plan, id, kind string) error {
	plan.Note("no change: the agent already holds this " + kind + " credential, no PUT is sent")

	if opts.DryRun {
		_, err := aicmd.Confirm(f, opts, plan)

		return err
	}

	return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: "unchanged", Target: target(f),
		Fields: map[string]any{"kind": kind}})
}

// ---- trust domains, identity providers, CIMD ---------------------------

func newTrustDomainGroup(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("trust-domain", "Manage trust domains")
	aicmd.ROHelp(cmd, "Browse trust domains", "")

	cmd.AddCommand(scopedList(f, aileaf.Help{
		Use: "list", Short: "List trust domains",
		Long: "List the SPIFFE trust domains of an AM domain (GET …/domains/{domain}/trust-domains). The domain id " +
			"alone selects the domain: AIM 6.0.0 does not check --am-env against it. An unknown domain exits 5.",
		Example: "  gctl ai identity trust-domain list --am-env <amEnvId> --domain <domainId> -o json",
	}, false, []aicmd.Column{
		aileaf.Col("ID", "id"), aileaf.Col("NAME", "name"), aileaf.Col("BUNDLE", "bundleSource"), aileaf.Col("JWKS-URL", "jwksUrl"),
	}, func(svc gamma.Service, s *amScope, _ gamma.ListOpts) (gamma.Page, error) {
		return svc.AMTrustDomains(s.env, s.domain)
	}),
		newTrustDomainCreateCmd(f))

	return cmd
}

//nolint:gocognit,cyclop,funlen // one linear validate → plan → confirm → write → read-back sequence, kept in one place so the order is reviewable
func newTrustDomainCreateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		s    amScope
		file string
	)

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a trust domain",
		Long: "Add a SPIFFE trust domain to an AM domain (POST …/trust-domains) from a JSON file {name, jwksUrl}; " +
			"both are required and any other key exits 2. The JWKS URL becomes a trust anchor of the domain: it " +
			"must be https (http only for a loopback host), without userinfo. A trust domain with this name and " +
			"JWKS URL is reported as exists and nothing is sent, so a re-run is safe; the name with another JWKS URL " +
			"exits 6 and sends nothing. The command reads the list back and exits 6 if the trust domain is not " +
			"there. AIM 6.0.0 has no route to delete a trust domain: remove one in the AM console. So the create is " +
			"dangerous: it needs --confirm <token> from --dry-run (or --yes on a terminal). The domain id alone " +
			"selects the domain (AIM 6.0.0 does not check --am-env against it).",
		Example: "  gctl ai identity trust-domain create --am-env <amEnvId> --domain <domainId> -f trust.json --dry-run -o json",
		Args:    aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if err := s.validate(); err != nil {
				return err
			}

			body, err := aileaf.ReadJSONObject(f, file)
			if err != nil {
				return err
			}

			name, _ := body["name"].(string)
			if strings.TrimSpace(name) == "" {
				return clierr.Usage("the file needs a name")
			}

			if verr := checkTrustDomainBody(body); verr != nil {
				return verr
			}

			svc, err := aileaf.Service(f)
			if err != nil {
				return err
			}

			page, err := svc.AMTrustDomains(s.env, s.domain)
			if err != nil {
				return err
			}

			jwksURL, _ := body["jwksUrl"].(string)
			// Dangerous (WP9-R1-04): a new trust anchor that AIM 6.0.0
			// cannot delete (T4 trust anchor, irreversible).
			plan := aileaf.NewPlan(f, c, cmdmeta.TierDangerous)

			if held, ok := trustDomainNamed(page, name); ok {
				if held.JwksURL != jwksURL {
					return clierr.Conflict("a trust domain with this name already exists with another JWKS URL; nothing was created").
						WithHint("AIM 6.0.0 cannot update or delete a trust domain: change it in the AM console")
				}

				return trustDomainExists(f, opts, plan, held)
			}

			plan.Add(aicmd.PlanItem{Action: "create", Method: "POST", Path: s.path() + "/trust-domains", Kind: "TrustDomain",
				BodyDigest: aicmd.BodyDigest(body)})
			plan.Add(aicmd.PlanItem{Action: "read-back", Method: "GET", Path: s.path() + "/trust-domains"})

			proceed, err := aicmd.Confirm(f, opts, plan)
			if !proceed || err != nil {
				return err
			}

			created, err := svc.AMTrustDomainCreate(s.env, s.domain, body)
			if err != nil {
				return err
			}

			id := aileaf.Field(decodeOrNil(created), "id")

			after, err := svc.AMTrustDomains(s.env, s.domain)
			if err != nil {
				return err
			}

			if held, ok := trustDomainNamed(after, name); !ok || held.JwksURL != jwksURL {
				return aileaf.ReadBackMismatch("the trust domain is not listed with this JWKS URL")
			}

			return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: "created", Target: target(f),
				Fields: map[string]any{"name": name}})
		},
	}

	s.addFlags(cmd)
	cmd.Flags().StringVarP(&file, "file", "f", "", "The trust domain as JSON; - for stdin")
	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient) // a trust anchor with no delete route
	cmdmeta.SecurityRelevant(cmd)                    // T6: a new SPIFFE bundle or JWKS URL is trusted
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// trustDomain is the part of a trust-domain list item the create compares.
type trustDomain struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	JwksURL string `json:"jwksUrl"`
}

// trustDomainNamed finds the trust domain with this name in a list page.
func trustDomainNamed(page gamma.Page, name string) (trustDomain, bool) {
	for _, raw := range page.Items {
		var item trustDomain
		if json.Unmarshal(raw, &item) == nil && item.Name == name {
			return item, true
		}
	}

	return trustDomain{}, false
}

// trustDomainExists is the re-run of a create whose trust domain is already
// held with the same JWKS URL: nothing is sent (a dry run plans no item).
func trustDomainExists(f *factory.Factory, opts aicmd.ConfirmOpts, plan *aicmd.Plan, held trustDomain) error {
	if err := aileaf.ValidateID("trust domain id", held.ID); err != nil {
		return err
	}

	plan.Note("no change: a trust domain with this name and JWKS URL exists, no POST is sent")

	if opts.DryRun {
		_, err := aicmd.Confirm(f, opts, plan)

		return err
	}

	return aicmd.PrintAction(f, aicmd.Action{ID: held.ID, Status: "exists", Target: target(f),
		Fields: map[string]any{"name": held.Name}})
}

func newIDPGroup(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("idp", "Browse AM identity providers")
	cmd.AddCommand(scopedList(f, aileaf.Help{
		Use: "list", Short: "List AM identity providers",
		Long: "List the identity providers of an AM domain (GET …/domains/{domain}/identity-providers). The domain " +
			"id alone selects the domain: AIM 6.0.0 does not check --am-env against it. An unknown domain exits 5.",
		Example: "  gctl ai identity idp list --am-env <amEnvId> --domain <domainId> -o json",
	}, false, []aicmd.Column{aileaf.Col("ID", "id"), aileaf.Col("NAME", "name"), aileaf.Col("TYPE", "type")},
		func(svc gamma.Service, s *amScope, _ gamma.ListOpts) (gamma.Page, error) {
			return svc.AMIdentityProviders(s.env, s.domain)
		}))

	return cmd
}

func newCimdGroup(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("cimd", "Check CIMD client metadata")
	aicmd.ROHelp(cmd, "Show the CIMD status", "")

	cmd.AddCommand(scopedRead(f, aileaf.Help{
		Use: "status", Short: "Show the CIMD status of an AM domain",
		Long:    "Show whether client ID metadata documents (CIMD) are enabled for an AM domain: {enabled} (GET …/domains/{domain}/cimd-status).",
		Example: "  gctl ai identity cimd status --am-env <amEnvId> --domain <domainId> -o json",
	}, aicmd.NoArgs, func(svc gamma.Service, s *amScope, _ []string) ([]byte, error) {
		return svc.AMCimdStatus(s.env, s.domain)
	}),
		newCimdValidateCmd(f))

	return cmd
}

func newCimdValidateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		s    amScope
		u    string
	)

	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Validate a client metadata document URL",
		Long: "Ask AM to fetch and validate a client ID metadata document (POST …/domains/{domain}/cimd/validate " +
			"{url}); nothing is saved. AM makes an outbound call to the URL, so this is a write-tier command that " +
			"gctl-ro does not offer.",
		Example: "  gctl ai identity cimd validate --am-env <amEnvId> --domain <domainId> --url https://client.example.com/metadata.json",
		Args:    aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if err := s.validate(); err != nil {
				return err
			}

			if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
				return clierr.Usage("--url must be an http(s) URL")
			}

			svc, err := aileaf.Service(f)
			if err != nil {
				return err
			}

			body := map[string]any{"url": u}

			plan := aileaf.NewPlan(f, c, cmdmeta.TierWrite)
			plan.Add(aicmd.PlanItem{Action: "validate", Method: "POST", Path: s.path() + "/cimd/validate", Kind: "Cimd",
				Description: "outbound fetch of the URL by AM", BodyDigest: aicmd.BodyDigest(body)})

			proceed, err := aicmd.Confirm(f, opts, plan)
			if !proceed || err != nil {
				return err
			}

			data, err := svc.AMCimdValidate(s.env, s.domain, body)
			if err != nil {
				return err
			}

			return aileaf.PrintObject(f, data)
		},
	}

	s.addFlags(cmd)
	cmd.Flags().StringVar(&u, "url", "", "The client metadata document URL")
	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}
