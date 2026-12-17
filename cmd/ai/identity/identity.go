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

// Package identity holds `gctl ai identity` (wp1-discovery): the AIM agent
// identity providers, and the AM agents, trust domains, identity providers
// and CIMD of an AM domain, reached through AIM.
package identity

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aileaf"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

// NewIdentityCmd builds `gctl ai identity`.
func NewIdentityCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("identity", "Manage agent identity providers, AM agents and trust domains")
	aicmd.ROHelp(cmd, "Browse agent identity providers, AM agents and trust domains", "")

	cmd.AddCommand(newProviderGroup(f), newAMAgentGroup(f), newTrustDomainGroup(f), newIDPGroup(f), newCimdGroup(f))

	return cmd
}

func target(f *factory.Factory) *aicmd.Target {
	t := aicmd.TargetOf(f)

	return &t
}

func decodeOrNil(data []byte) map[string]any {
	v, err := aileaf.Decode(data)
	if err != nil {
		return nil
	}

	m, _ := v.(map[string]any)

	return m
}

func norm(v any) any {
	data, _ := json.Marshal(v)

	var out any
	_ = json.Unmarshal(data, &out)

	return out
}

// sameKeys reports whether cur holds every key of want with an equal value.
func sameKeys(cur, want map[string]any) bool {
	for k, v := range want {
		if !reflect.DeepEqual(norm(cur[k]), norm(v)) {
			return false
		}
	}

	return true
}

// ---- agent identity providers ------------------------------------------

func newProviderGroup(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("provider", "Manage agent identity providers")
	aicmd.ROHelp(cmd, "Browse agent identity providers", "")

	idArg := func(a []string) error { return aileaf.ValidateID("provider id", a[0]) }

	cmd.AddCommand(
		aileaf.ListLeaf(f, aileaf.Help{
			Use: "list", Short: "List agent identity providers",
			Long:    "List the external agent identity providers (issuer URLs) of the AIM catalog (GET {AIM}/catalog/agent-identity-providers).",
			Example: "  gctl ai identity provider list -o json",
		}, aicmd.NoArgs, true, []aicmd.Column{
			aileaf.Col("ID", "id"), aileaf.Col("NAME", "name"), aileaf.Col("ISSUER", "issuerUrl"), aileaf.Col("AGENTS", "agentCount"),
		}, func(svc gamma.Service, _ []string, o gamma.ListOpts) (gamma.Page, error) {
			return svc.IdentityProviders(o)
		}),
		aileaf.ReadLeaf(f, aileaf.Help{
			Use: "get <id>", Short: "Show an agent identity provider",
			Long:    "Show one agent identity provider (GET {AIM}/catalog/agent-identity-providers/{id}).",
			Example: "  gctl ai identity provider get <id> -o json",
		}, aicmd.ExactArgs("id"), func(svc gamma.Service, a []string) ([]byte, error) {
			if err := idArg(a); err != nil {
				return nil, err
			}

			return svc.IdentityProvider(a[0])
		}),
		newProviderCreateCmd(f), newProviderUpdateCmd(f), newProviderDeleteCmd(f),
		aileaf.ReadLeaf(f, aileaf.Help{
			Use: "am-status", Short: "Show whether AM is available as an agent identity provider",
			Long:    "Show whether Access Management is connected as an agent identity provider: {connected, issuerUrl, agentCount} (GET {AIM}/catalog/agent-identity-providers/access-management).",
			Example: "  gctl ai identity provider am-status -o json",
		}, aicmd.NoArgs, func(svc gamma.Service, _ []string) ([]byte, error) { return svc.IdentityAMStatus() }),
	)

	return cmd
}

// providerMatch is what the provider list says about a create of
// {name, issuerUrl}: a provider with both values (same), another one with the
// name (name) or with the issuer URL (issuer).
type providerMatch struct {
	same, name, issuer string
}

// matchProviders reads every provider. The server stores a second provider
// under a taken name but refuses a taken issuer URL (409, its message names
// the other provider), so both are checked before any POST.
func matchProviders(svc gamma.Service, name, issuer string) (providerMatch, error) {
	var m providerMatch

	page, err := svc.IdentityProviders(gamma.ListOpts{All: true})
	if err != nil {
		return m, err
	}

	for _, raw := range page.Items {
		var item struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			IssuerURL string `json:"issuerUrl"`
		}

		if json.Unmarshal(raw, &item) != nil {
			continue
		}

		switch {
		case item.Name == name && item.IssuerURL == issuer && m.same == "":
			m.same = item.ID
		case item.Name == name && m.name == "":
			m.name = item.ID
		case item.IssuerURL == issuer && m.issuer == "":
			m.issuer = item.ID
		}
	}

	return m, nil
}

// providerConflict is the exit-6 error of a create whose name or issuer URL
// another provider holds. Only a validated id reaches the hint.
func providerConflict(m providerMatch) error {
	id, what, verb := m.name, "name", "update"
	if id == "" {
		id, what, verb = m.issuer, "issuer URL", "get"
	}

	err := clierr.Conflict("another agent identity provider has this %s; nothing was created", what)
	if aileaf.ValidateID("id", id) != nil {
		return err.WithHint("run 'gctl ai identity provider list'")
	}

	return err.WithHint("run 'gctl ai identity provider " + verb + " " + id + "'")
}

//nolint:gocognit,cyclop,funlen // one linear validate → plan → confirm → write → read-back sequence, kept in one place so the order is reviewable
func newProviderCreateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts                  aicmd.ConfirmOpts
		file, name, issuerURL string
	)

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an agent identity provider",
		Long: "Register an external agent identity provider by its issuer URL (POST " +
			"{AIM}/catalog/agent-identity-providers {name, issuerUrl}): tokens from that issuer are then recognised " +
			"as agent identities. The issuer URL must be https (http only for a loopback host). When a provider " +
			"with this name and issuer URL exists nothing is sent (status exists, exit 0), so a re-run is safe; " +
			"another provider with the name or the issuer URL exits 6 and sends nothing. The command reads the " +
			"provider back and exits 6 if it differs.",
		Example: "  gctl ai identity provider create --name my-idp --issuer-url https://idp.example.com\n" +
			"  gctl ai identity provider create -f provider.json --dry-run -o json",
		Args: aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			body := map[string]any{"name": name, "issuerUrl": issuerURL}

			if file != "" {
				if name != "" || issuerURL != "" {
					return clierr.Usage("-f cannot be combined with --name or --issuer-url")
				}

				doc, err := aileaf.ReadJSONObject(f, file)
				if err != nil {
					return err
				}

				body = doc
			}

			n, _ := body["name"].(string)
			iss, _ := body["issuerUrl"].(string)

			if strings.TrimSpace(n) == "" {
				return clierr.Usage("a name is required (--name)")
			}

			if !validIssuer(iss) {
				return issuerUsage()
			}

			svc, err := aileaf.Service(f)
			if err != nil {
				return err
			}

			match, err := matchProviders(svc, n, iss)
			if err != nil {
				return err
			}

			plan := aileaf.NewPlan(f, c, cmdmeta.TierWrite)

			if match.same != "" {
				return providerExists(f, opts, plan, match.same, n, iss)
			}

			if match.name != "" || match.issuer != "" {
				return providerConflict(match)
			}

			plan.Add(aicmd.PlanItem{Action: "create", Method: "POST", Path: "{AIM}/catalog/agent-identity-providers",
				Kind: "AgentIdentityProvider", BodyDigest: aicmd.BodyDigest(body)})
			plan.Add(aicmd.PlanItem{Action: "read-back", Method: "GET", Path: "{AIM}/catalog/agent-identity-providers/{id}"})

			proceed, err := aicmd.Confirm(f, opts, plan)
			if !proceed || err != nil {
				return err
			}

			created, err := svc.IdentityProviderCreate(body)
			if err != nil {
				return err
			}

			id := aileaf.Field(decodeOrNil(created), "id")
			if aileaf.ValidateID("created provider id", id) != nil {
				return aileaf.ReadBackMismatch("the server returned no usable id")
			}

			after, err := svc.IdentityProvider(id)
			if err != nil {
				return err
			}

			got := decodeOrNil(after)
			if aileaf.Field(got, "name") != n || aileaf.Field(got, "issuerUrl") != iss {
				return aileaf.ReadBackMismatch("the provider name or issuer URL differs")
			}

			return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: "created", Target: target(f),
				Fields: map[string]any{"name": n, "issuerUrl": iss}})
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "The body {name, issuerUrl} as JSON; - for stdin")
	cmd.Flags().StringVar(&name, "name", "", "Provider name")
	cmd.Flags().StringVar(&issuerURL, "issuer-url", "", "Issuer URL of the provider (https; http only for a loopback host)")
	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.SecurityRelevant(cmd) // T6: a new trusted issuer
	cmdmeta.Idempotent(cmd, true) // an equal provider is "exists", no POST
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// providerExists ends a create whose provider already exists with the same
// name and issuer URL: no POST; a dry run prints the empty plan.
func providerExists(f *factory.Factory, opts aicmd.ConfirmOpts, plan *aicmd.Plan, id, name, issuer string) error {
	if err := aileaf.ValidateID("provider id", id); err != nil {
		return err
	}

	plan.Note("no change: a provider with this name and issuer URL exists, no POST is sent")

	if opts.DryRun {
		_, err := aicmd.Confirm(f, opts, plan)

		return err
	}

	return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: "exists", Target: target(f),
		Fields: map[string]any{"name": name, "issuerUrl": issuer}})
}

func newProviderUpdateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		file string
	)

	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update an agent identity provider",
		Long: "Change an agent identity provider's name or issuer URL (PUT {AIM}/catalog/agent-identity-providers/{id} " +
			"{name, issuerUrl}). The command merges the file into the current provider and sends the PUT only when " +
			"something changes (a second identical run sends none), then reads it back and exits 6 if it differs. " +
			"A rename is a write; a new issuer URL replaces the trust anchor of the provider's agents, so it is " +
			"dangerous: confirm with --confirm <token> from --dry-run. The issuer URL must be https (http only for a " +
			"loopback host). The PUT carries name and issuerUrl only: the server-owned fields of a get output (id, " +
			"agentCount, createdAt, updatedAt) are ignored (an id of another provider exits 2), and any other key " +
			"must keep the provider's current value, so a change to another field exits 2 and no PUT is sent. " +
			"A field that reads back masked must be set in the file: a body holding the mask exits 2.",
		Example: "  gctl ai identity provider update <id> -f change.json --dry-run -o json\n" +
			"  gctl ai identity provider update <id> -f change.json --confirm <token>",
		Args: aicmd.ExactArgs("id"),
		RunE: func(c *cobra.Command, a []string) error {
			id := a[0]
			if err := aileaf.ValidateID("provider id", id); err != nil {
				return err
			}

			change, err := aileaf.ReadJSONObject(f, file)
			if err != nil {
				return err
			}

			if change, err = providerChange(id, change); err != nil {
				return err
			}

			if ierr := checkIssuerChange(change); ierr != nil {
				return ierr
			}

			svc, err := aileaf.Service(f)
			if err != nil {
				return err
			}

			before, err := svc.IdentityProvider(id)
			if err != nil {
				return err
			}

			cur := decodeOrNil(before)

			body, err := providerPutBody(cur, change)
			if err != nil {
				return err
			}

			tier, notes := providerUpdateTier(cur, change)

			return putIfChanged(f, c, opts, putSpec{
				id: id, kind: "AgentIdentityProvider", path: "{AIM}/catalog/agent-identity-providers/" + id,
				method: "PUT", before: before, cur: cur, body: body, tier: tier, notes: notes,
				write: func() error { _, err := svc.IdentityProviderUpdate(id, body); return err },
				read:  func() ([]byte, error) { return svc.IdentityProvider(id) },
			})
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "The change {name?, issuerUrl?} as JSON; - for stdin")
	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous) // a new issuer URL (T4: replacing a trust anchor)
	cmdmeta.SecurityRelevant(cmd)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// providerPutBody merges a provider update into the current provider: the
// PUT body {name, issuerUrl}. A change to any other field exits 2 (the PUT
// would drop it), and so does a masked value.
func providerPutBody(cur, change map[string]any) (map[string]any, error) {
	if dropped := droppedChanges(cur, change, providerUpdateKeys); len(dropped) > 0 {
		return nil, droppedProviderFieldsUsage(dropped)
	}

	body := map[string]any{}

	for _, k := range []string{"name", "issuerUrl"} {
		if v, ok := change[k]; ok {
			body[k] = v
		} else if v, ok := cur[k]; ok {
			body[k] = v
		}
	}

	if p := aileaf.MaskedPath(body); p != "" {
		return nil, aileaf.MaskedValueError(p, "set this field to its real value in the file")
	}

	return body, nil
}

// putSpec is one read → compare → write → read-back update. tier is the
// runtime tier of the plan (write when empty); notes say why it escalated.
type putSpec struct {
	write                        func() error
	read                         func() ([]byte, error)
	cur, body                    map[string]any
	check                        map[string]any // the read-back compares these keys; body when nil
	id, kind, path, method, tier string
	before                       []byte
	notes                        []string
}

func putIfChanged(f *factory.Factory, c *cobra.Command, opts aicmd.ConfirmOpts, s putSpec) error {
	tier := s.tier
	if tier == "" {
		tier = cmdmeta.TierWrite
	}

	plan := aileaf.NewPlan(f, c, tier)

	if sameKeys(s.cur, s.body) {
		plan.Note("no change: the object already has these values, no " + s.method + " is sent")

		if opts.DryRun {
			_, err := aicmd.Confirm(f, opts, plan)

			return err
		}

		return aicmd.PrintAction(f, aicmd.Action{ID: s.id, Status: "unchanged", Target: target(f)})
	}

	plan.Add(aicmd.PlanItem{Action: "update", Method: s.method, Path: s.path, Kind: s.kind, ID: s.id,
		BeforeDigest: aicmd.BeforeDigest(s.before), BodyDigest: aicmd.BodyDigest(s.body)})
	plan.Add(aicmd.PlanItem{Action: "read-back", Method: "GET", Path: s.path})

	for _, n := range s.notes {
		plan.Note(n)
	}

	proceed, err := aicmd.Confirm(f, opts, plan)
	if !proceed || err != nil {
		return err
	}

	if werr := s.write(); werr != nil {
		return werr
	}

	after, err := s.read()
	if err != nil {
		return err
	}

	want := s.body
	if s.check != nil {
		want = s.check
	}

	if !sameKeys(decodeOrNil(after), want) {
		return aileaf.ReadBackMismatch("a changed field differs after the write")
	}

	return aicmd.PrintAction(f, aicmd.Action{ID: s.id, Status: "updated", Target: target(f)})
}

// deleteSpec is one read → plan → delete → 404 read-back.
type deleteSpec struct {
	del            func() error
	read           func() ([]byte, error)
	guard          func(before []byte) error // refuses before the plan when non-nil and failing
	id, kind, path string
	notes          []string
}

func deleteWithReadBack(f *factory.Factory, c *cobra.Command, opts aicmd.ConfirmOpts, s deleteSpec) error {
	before, err := s.read()
	if err != nil {
		return err
	}

	if s.guard != nil {
		if gerr := s.guard(before); gerr != nil {
			return gerr
		}
	}

	plan := aileaf.NewPlan(f, c, cmdmeta.TierDangerous)
	plan.Add(aicmd.PlanItem{Action: "delete", Method: "DELETE", Path: s.path, Kind: s.kind, ID: s.id,
		BeforeDigest: aicmd.BeforeDigest(before)})
	plan.Add(aicmd.PlanItem{Action: "read-back", Method: "GET", Path: s.path})

	for _, n := range s.notes {
		plan.Note(n)
	}

	proceed, err := aicmd.Confirm(f, opts, plan)
	if !proceed || err != nil {
		return err
	}

	if err := s.del(); err != nil {
		return err
	}

	if _, err := s.read(); err == nil {
		return aileaf.ReadBackMismatch("the object still exists")
	} else if !gone(err) {
		return err
	}

	return aicmd.PrintAction(f, aicmd.Action{ID: s.id, Status: "deleted", Target: target(f)})
}

// gone reports a read that proves the object absent: the server's 404, or a
// not-found the command derived itself (readAMAgent).
func gone(err error) bool {
	var ce *clierr.Error

	return aileaf.IsNotFound(err) || (errors.As(err, &ce) && ce.Code == clierr.CodeNotFound)
}

func newProviderDeleteCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete an agent identity provider",
		Long: "Delete an agent identity provider (DELETE {AIM}/catalog/agent-identity-providers/{id}). Agents that " +
			"trust its issuer stop being recognised. Dangerous: confirm with --confirm <token> from --dry-run. A " +
			"provider that agents still use (agentCount above 0) exits 6 before any DELETE, dry run included: the " +
			"server refuses it (409) until their identities are unlinked ('gctl ai agent identity unlink <agentId>'). " +
			"The command reads the provider back and exits 6 if it still exists.",
		Example: "  gctl ai identity provider delete <id> --dry-run -o json\n  gctl ai identity provider delete <id> --confirm <token>",
		Args:    aicmd.ExactArgs("id"),
		RunE: func(c *cobra.Command, a []string) error {
			id := a[0]
			if err := aileaf.ValidateID("provider id", id); err != nil {
				return err
			}

			svc, err := aileaf.Service(f)
			if err != nil {
				return err
			}

			return deleteWithReadBack(f, c, opts, deleteSpec{
				id: id, kind: "AgentIdentityProvider", path: "{AIM}/catalog/agent-identity-providers/" + id,
				del:   func() error { return svc.IdentityProviderDelete(id) },
				read:  func() ([]byte, error) { return svc.IdentityProvider(id) },
				guard: providerInUse,
			})
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// providerInUse refuses the delete of a provider that agents still use: the
// server answers 409 until their identities are unlinked (spikes.md WP6C,
// WP1-R2S3), and a provider whose agent was removed with its catalog source
// keeps its count for good (a product gap of the wp5 claims). An
// unreadable or missing count does not refuse; the server still decides.
func providerInUse(before []byte) error {
	var p struct {
		AgentCount json.Number `json:"agentCount"`
	}

	if json.Unmarshal(before, &p) != nil {
		return nil
	}

	if n, err := p.AgentCount.Int64(); err != nil || n <= 0 {
		return nil
	}

	return clierr.Conflict("the provider is the identity provider of %s agent(s); the server refuses its delete", p.AgentCount.String()).
		WithHint("unlink their identities first: gctl ai agent identity unlink <agentId>")
}
