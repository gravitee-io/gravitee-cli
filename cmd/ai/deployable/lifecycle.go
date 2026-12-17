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
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

func newStartCmd(f *factory.Factory) *cobra.Command {
	return newStartedCmd(f, true)
}

func newStopCmd(f *factory.Factory) *cobra.Command {
	return newStartedCmd(f, false)
}

// newStartedCmd builds start and stop: both dangerous (T3: start can undo a
// containment; stop takes the API off the gateway).
func newStartedCmd(f *factory.Factory, started bool) *cobra.Command {
	var confirm aicmd.ConfirmOpts

	use, verb, long := "stop", "stopped", "Stop an AI API: the gateway stops serving it. Already stopped: nothing is sent."
	if started {
		use, verb, long = "start", "started", "Start an AI API: the gateway serves it again (this also deploys it). "+
			"Dangerous: starting can undo a containment. Already started: nothing is sent."
	}

	cmd := &cobra.Command{
		Use: use + " <apiId>", Short: strings.ToUpper(use[:1]) + use[1:] + " an AI API", Long: long,
		Example: "  gctl ai deployable " + use + " " + exampleAPI + " --dry-run -o json",
		Args:    aicmd.ExactArgs("apiId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]

			g, err := general(f, id)
			if err != nil {
				return err
			}

			w := &aiop.Write{
				F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierDangerous,
				Unchanged: aicmd.Action{ID: id, Status: "unchanged", Fields: generalFields(g.m)},
			}

			if (aiop.Str(g.m, "started") == "true") == started {
				return w.Run(nil)
			}

			w.Items = []aicmd.PlanItem{{
				Action: use, Method: http.MethodPatch, Path: dpath(id), Kind: "Deployable", ID: id,
				Description: fmt.Sprintf("started=%v", started), BeforeDigest: aicmd.BeforeDigest(g.raw),
				BodyDigest: aicmd.BodyDigest(map[string]bool{"started": started}),
			}}

			return w.Run(func() (aicmd.Action, error) {
				if _, err := f.AI().SetDeployableStarted(id, started); err != nil {
					return aicmd.Action{}, err
				}

				after, err := general(f, id)
				if err != nil {
					return aicmd.Action{}, err
				}

				if got := aiop.Str(after.m, "started"); got != fmt.Sprint(started) {
					return aicmd.Action{}, aiop.Mismatch("started", started, got)
				}

				return aicmd.Action{ID: id, Status: verb, Fields: generalFields(after.m)}, nil
			})
		},
	}

	return writeLeaf(cmd, &confirm, cmdmeta.TierDangerous, cmdmeta.TierDangerous, true)
}

func newDeleteCmd(f *factory.Factory) *cobra.Command {
	var confirm aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "delete <apiId>",
		Short: "Delete an AI API",
		Long: "Delete an LLM, MCP or A2A proxy with its plans and subscriptions, also when it has live " +
			"subscriptions. The server will not delete a running API, so a started proxy is stopped first (the " +
			"'gctl ai deployable stop' step); the plan shows that step and lists the plans. It cannot be undone.",
		Example: "  gctl ai deployable delete " + exampleAPI + " --dry-run -o json",
		Args:    aicmd.ExactArgs("apiId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDelete(f, cmd, args[0], confirm)
		},
	}

	return writeLeaf(cmd, &confirm, cmdmeta.TierDangerous, cmdmeta.TierDangerous, false)
}

func runDelete(f *factory.Factory, cmd *cobra.Command, id string, confirm aicmd.ConfirmOpts) error {
	t, err := f.AI().ResolveProxyType(id)
	if err != nil {
		return err
	}

	g, err := general(f, id)
	if err != nil {
		return err
	}

	plansData, err := f.AI().ListProxyPlans(t, id)
	if err != nil {
		return err
	}

	plans, err := aiop.DecodeArray(plansData)
	if err != nil {
		return err
	}

	w := &aiop.Write{F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierDangerous}
	w.Notes = []string{fmt.Sprintf("deletes the %s %q (%s, started=%s) and its %d plan(s); this cannot be undone",
		t.APIType(), aiop.Str(g.m, "name"), aiop.Str(g.m, "deploymentState"), aiop.Str(g.m, "started"), len(plans))}

	for _, p := range plans {
		w.Notes = append(w.Notes, "plan "+aiop.Str(p, "id")+" ("+aiop.Str(p, "name")+", "+aiop.Str(p, "status")+")")
	}

	// The server refuses to delete a running API (400 api.running, V11-01):
	// a started proxy is stopped first, as a step of the same plan.
	started := aiop.Str(g.m, "started") == "true"
	if started {
		w.Notes = append(w.Notes, "the API is started: it is stopped first (the server refuses to delete a running API)")
		w.Items = append(w.Items, aicmd.PlanItem{
			Action: "stop", Method: http.MethodPatch, Path: dpath(id), Kind: "Deployable", ID: id,
			Description: "started=false", BodyDigest: aicmd.BodyDigest(map[string]bool{"started": false}),
		})
	}

	w.Items = append(w.Items, aicmd.PlanItem{
		Action: "delete", Method: http.MethodDelete, Path: dpath(id) + "?kind=" + t.Kind(), Kind: t.APIType(), ID: id,
		BeforeDigest: aicmd.BeforeDigest(append(append([]byte{}, g.raw...), plansData...)),
	})

	return w.Run(func() (aicmd.Action, error) {
		if started {
			if _, err := f.AI().SetDeployableStarted(id, false); err != nil {
				return aicmd.Action{}, err
			}
		}

		if err := f.AI().DeleteDeployable(id, t.Kind()); err != nil {
			return aicmd.Action{}, err
		}

		if _, err := f.AI().APIDefinition(id); err == nil {
			return aicmd.Action{}, aiop.Mismatch("API "+id, "deleted", "still present")
		} else if clierr.Classify(err).Code != clierr.CodeNotFound {
			return aicmd.Action{}, err
		}

		return aicmd.Action{ID: id, Status: "deleted", Fields: map[string]any{"name": aiop.Str(g.m, "name"), "type": t.APIType()}}, nil
	})
}

func newRollbackCmd(f *factory.Factory) *cobra.Command {
	var (
		eventID string
		confirm aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "rollback <apiId>",
		Short: "Roll an AI API back to a previous deployment",
		Long: "Roll an AI API back to the definition of a previous deployment. --to takes the id of a PUBLISH_API " +
			"event of the API: 'gctl apim api deployments <apiId>' lists them (its ID column), 'gctl apim api events " +
			"<apiId>' lists every event. The event is read first: " +
			"an event of another API, or none, is exit 5 and another event type exit 2, before any write. The " +
			"restored definition is not deployed (the API is left NEED_REDEPLOY): 'gctl ai deployable " +
			"request-deployment' puts it on the gateway. Dangerous: it can remove policies, settings and properties " +
			"added since. Not idempotent: every run restores the definition again.",
		Example: "  gctl ai deployable rollback " + exampleAPI + " --to 6f772455-a045-4c01-b724-55a0458c01ff --dry-run -o json",
		Args:    aicmd.ExactArgs("apiId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := aiop.RequireID("to", eventID); err != nil {
				return err
			}

			if err := checkIDs([]string{"apiId"}, args); err != nil {
				return err
			}

			return runRollback(f, cmd, args[0], eventID, confirm)
		},
	}

	cmd.Flags().StringVar(&eventID, "to", "", "PUBLISH_API event id to roll back to (required)")

	return writeLeaf(cmd, &confirm, cmdmeta.TierDangerous, cmdmeta.TierDangerous, false)
}

// newestPublishEvent returns the id of the newest PUBLISH_API event of the
// API ("" when it has none).
func newestPublishEvent(f *factory.Factory, id string) (string, error) {
	page, err := read(f.AI().DeployablePublishEvents(id, 1))
	if err != nil {
		return "", err
	}

	if data, _ := page.m["data"].([]any); len(data) > 0 {
		if m, ok := data[0].(map[string]any); ok {
			return aiop.Str(m, "id"), nil
		}
	}

	return "", nil
}

func runRollback(f *factory.Factory, cmd *cobra.Command, id, eventID string, confirm aicmd.ConfirmOpts) error {
	g, err := general(f, id)
	if err != nil {
		return err
	}

	// The event must be one of this API's deployments: the server answers
	// 400 data.invalid for an unknown or foreign event (spikes.md WP11 r1s3).
	ev, err := read(f.AI().DeployableEvent(id, eventID))
	if err != nil {
		if clierr.Classify(err).Code == clierr.CodeNotFound {
			return clierr.NotFound("event %q is not an event of API %q", clierr.Sanitize(eventID), clierr.Sanitize(id)).
				WithHint("list the deployments with 'gctl apim api deployments " + clierr.Sanitize(id) + "'")
		}

		return err
	}

	if typ := aiop.Str(ev.m, "type"); typ != "PUBLISH_API" {
		return clierr.Usage("event %q is a %s event; --to takes a PUBLISH_API event", clierr.Sanitize(eventID), clierr.Sanitize(typ))
	}

	before, err := newestPublishEvent(f, id)
	if err != nil {
		return err
	}

	body := map[string]string{"eventId": eventID}
	w := &aiop.Write{F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierDangerous}
	w.Notes = []string{
		fmt.Sprintf("the API returns to the definition published by event %s (deployment %s, %s)", eventID,
			aiop.Str(ev.m, "properties.DEPLOYMENT_NUMBER"), aiop.Str(ev.m, "createdAt")),
		"changes made since that deployment are lost; the API is left NEED_REDEPLOY (deploy it with request-deployment)",
	}

	if before == eventID {
		w.Notes = append(w.Notes, "the event is the newest deployment: only changes not deployed yet are discarded")
	}

	w.Items = []aicmd.PlanItem{{
		Action: "rollback", Method: http.MethodPost, Path: dpath(id, "_rollback"), Kind: "Deployable", ID: id,
		Description: "to event " + eventID, BeforeDigest: aicmd.BeforeDigest(append(append([]byte{}, g.raw...), ev.raw...)),
		BodyDigest: aicmd.BodyDigest(body),
	}}

	return w.Run(func() (aicmd.Action, error) {
		if _, err := f.AI().RollbackDeployable(id, eventID); err != nil {
			return aicmd.Action{}, err
		}

		// Read-back: the server updated the API (general.updatedAt moved).
		// A new PUBLISH_API event is not a reliable sign: 4.14.3 records one
		// only for an API that was never started (spikes.md WP11 r1s3).
		after, err := general(f, id)
		if err != nil {
			return aicmd.Action{}, err
		}

		if got := aiop.Str(after.m, "updatedAt"); got == aiop.Str(g.m, "updatedAt") {
			return aicmd.Action{}, aiop.Mismatch("updatedAt", "a later time", got)
		}

		fields := generalFields(after.m)
		fields["restoredFrom"], fields["updatedAt"] = eventID, aiop.Str(after.m, "updatedAt")

		return aicmd.Action{ID: id, Status: "rolled-back", Fields: fields}, nil
	})
}

func newTransferCmd(f *factory.Factory) *cobra.Command {
	var (
		user, group, role string
		confirm           aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "transfer-ownership <apiId>",
		Short: "Transfer the primary ownership of an AI API",
		Long: "Make a user (--user) or a group (--group) the primary owner of an AI API. The previous owner keeps " +
			"--previous-owner-role (default OWNER). A group needs a member with the API role PRIMARY_OWNER. Already " +
			"the primary owner: nothing is sent. Dangerous: it changes who controls the API.",
		Example: "  gctl ai deployable transfer-ownership " + exampleAPI + " --user " + exampleUser + " --dry-run -o json",
		Args:    aicmd.ExactArgs("apiId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTransfer(f, cmd, args[0], user, group, role, confirm)
		},
	}

	cmd.Flags().StringVar(&user, "user", "", "New primary owner: a user id")
	cmd.Flags().StringVar(&group, "group", "", "New primary owner: a group id")
	cmd.Flags().StringVar(&role, "previous-owner-role", "OWNER", "Role the previous primary owner keeps: OWNER, REVIEWER or USER")
	cmdmeta.FlagEnum(cmd, "previous-owner-role", "OWNER", "REVIEWER", "USER")

	return writeLeaf(cmd, &confirm, cmdmeta.TierDangerous, cmdmeta.TierDangerous, false)
}

func runTransfer(f *factory.Factory, cmd *cobra.Command, id, user, group, role string, confirm aicmd.ConfirmOpts) error {
	if (user == "") == (group == "") {
		return clierr.Usage("pass exactly one of --user or --group")
	}

	if user != "" {
		if err := aiop.RequireID("user", user); err != nil {
			return err
		}
	} else if err := aiop.RequireID("group", group); err != nil {
		return err
	}

	if err := aiop.OneOf("previous-owner-role", role, "OWNER", "REVIEWER", "USER"); err != nil {
		return err
	}

	g, err := general(f, id)
	if err != nil {
		return err
	}

	owner, typ := user, "USER"
	if group != "" {
		owner, typ = group, "GROUP"
	}

	w := &aiop.Write{
		F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierDangerous,
		Unchanged: aicmd.Action{ID: id, Status: "unchanged", Fields: map[string]any{"primaryOwner": owner}},
	}

	if aiop.Str(g.m, "primaryOwner.id") == owner {
		return w.Run(nil)
	}

	body := map[string]string{"userId": owner, "userType": typ, "poRole": role}
	w.Notes = []string{"the new primary owner controls the API; the previous owner keeps role " + role}
	w.Items = []aicmd.PlanItem{{
		Action: "transfer-ownership", Method: http.MethodPost, Path: dpath(id, "_transfer-ownership"), Kind: "Deployable",
		ID: id, Description: typ + " " + owner, BeforeDigest: aicmd.BeforeDigest(g.raw), BodyDigest: aicmd.BodyDigest(body),
	}}

	return w.Run(func() (aicmd.Action, error) {
		if _, err := f.AI().TransferDeployableOwnership(id, body); err != nil {
			// A group can own an API only when one of its members holds the
			// API PRIMARY_OWNER role (400 api.transferNotAllowed otherwise,
			// spikes.md WP11 r1s3).
			if ce := clierr.Classify(err); group != "" && ce.TechnicalCode == "api.transferNotAllowed" {
				return aicmd.Action{}, ce.WithHint("a group can be primary owner only when one of its members holds " +
					"the API role PRIMARY_OWNER (and the environment allows GROUP or HYBRID primary owners)")
			}

			return aicmd.Action{}, err
		}

		after, err := general(f, id)
		if err != nil {
			return aicmd.Action{}, err
		}

		if got := aiop.Str(after.m, "primaryOwner.id"); got != owner {
			return aicmd.Action{}, aiop.Mismatch("primaryOwner.id", owner, got)
		}

		return aicmd.Action{ID: id, Status: "transferred", Fields: map[string]any{"primaryOwner": owner, "type": typ}}, nil
	})
}

func newRequestDeploymentCmd(f *factory.Factory) *cobra.Command {
	var confirm aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "request-deployment <apiId>",
		Short: "Deploy the current definition of an AI API",
		Long: "Push the current definition of an AI API to the gateway (the console's deploy action; it creates " +
			"nothing else). Every pending change goes live, whoever made it (a 'deployable set' only takes effect " +
			"here). The plan shows the deployment state. Already in sync (DEPLOYED): nothing is sent.",
		Example: "  gctl ai deployable request-deployment " + exampleAPI,
		Args:    aicmd.ExactArgs("apiId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]

			g, err := general(f, id)
			if err != nil {
				return err
			}

			w := &aiop.Write{
				F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierWrite,
				Unchanged: aicmd.Action{ID: id, Status: "unchanged", Fields: generalFields(g.m)},
			}

			if aiop.Str(g.m, "deploymentState") == "DEPLOYED" {
				return w.Run(nil)
			}

			state := fmt.Sprintf("deploymentState=%s lifecycleState=%s started=%s", aiop.Str(g.m, "deploymentState"),
				aiop.Str(g.m, "lifecycleState"), aiop.Str(g.m, "started"))
			w.Notes = []string{
				state,
				"every pending change of the API goes live, from any author (including section changes made with 'deployable set')",
			}
			w.Items = []aicmd.PlanItem{{
				Action: "deploy", Method: http.MethodPost, Path: dpath(id, "deployment-request"), Kind: "Deployable", ID: id,
				Description: state, BeforeDigest: aicmd.BeforeDigest(g.raw),
			}}

			return w.Run(func() (aicmd.Action, error) {
				if _, err := f.AI().RequestDeployment(id); err != nil {
					return aicmd.Action{}, err
				}

				after, err := general(f, id)
				if err != nil {
					return aicmd.Action{}, err
				}

				if got := aiop.Str(after.m, "deploymentState"); got != "DEPLOYED" {
					return aicmd.Action{}, aiop.Mismatch("deploymentState", "DEPLOYED", got)
				}

				return aicmd.Action{ID: id, Status: "deployed", Fields: generalFields(after.m)}, nil
			})
		},
	}

	return writeLeaf(cmd, &confirm, cmdmeta.TierWrite, cmdmeta.TierWrite, true)
}

func newScoreCmd(f *factory.Factory) *cobra.Command {
	var confirm aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "score <apiId>",
		Short: "Ask the API Score service to score an MCP proxy",
		Long: "Send an MCP proxy to the API Score service (the report arrives asynchronously; read it with " +
			"'gctl ai deployable get <apiId> --section scoring'). Only MCP proxies have scoring routes: an LLM or A2A " +
			"proxy is refused (exit 2; --dry-run checks the type before planning). Refused when API Score is disabled " +
			"for the environment (exit 7); when the installation cannot reach the API Score service the request answers " +
			"scoring_unavailable (exit 9) and the scoring section shows the server's error.",
		Example: "  gctl ai deployable score " + exampleAPI,
		Args:    aicmd.ExactArgs("apiId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]

			if confirm.DryRun {
				if err := scoreTypeCheck(f, id); err != nil {
					return err
				}
			}

			w := &aiop.Write{F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierWrite}
			w.Items = []aicmd.PlanItem{{
				Action: "score", Method: http.MethodPost, Path: dpath(id, "scoring", "_evaluate"), Kind: "Deployable", ID: id,
			}}

			return w.Run(func() (aicmd.Action, error) {
				data, err := f.AI().EvaluateDeployableScore(id)
				if err != nil {
					// The scoring routes answer 404 for an LLM or A2A proxy:
					// name the type instead of "not found".
					if clierr.Classify(err).Code == clierr.CodeNotFound {
						if terr := scoreTypeCheck(f, id); terr != nil {
							return aicmd.Action{}, terr
						}
					}

					return aicmd.Action{}, err
				}

				m, err := aiop.Decode(data)
				if err != nil {
					return aicmd.Action{}, err
				}

				return aicmd.Action{ID: id, Status: "requested", Fields: map[string]any{"scoring": aiop.Str(m, "status")}}, nil
			})
		},
	}

	return writeLeaf(cmd, &confirm, cmdmeta.TierWrite, cmdmeta.TierWrite, false)
}

// scoreTypeCheck refuses an AI API that is not an MCP proxy (exit 2): the
// API Score routes exist for MCP proxies only (LLM and A2A proxies answer 404
// on both scoring routes, 4.14.3). Best effort: when the type cannot be read,
// nothing is refused and the server answers.
func scoreTypeCheck(f *factory.Factory, id string) error {
	t, err := f.AI().ResolveProxyType(id)
	if err != nil || t == gamma.MCPProxy {
		return nil //nolint:nilerr // best effort, see above
	}

	return clierr.Usage("API Score scores MCP proxies only: %s is an %s; nothing was scored", clierr.Sanitize(id), t.APIType()).
		WithHint("score an MCP proxy ('gctl ai mcp-proxy list'); LLM and A2A proxies have no scoring report")
}
