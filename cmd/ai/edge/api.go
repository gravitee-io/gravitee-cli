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

package edge

import (
	"encoding/json"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aileaf"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/printer"
)

// defaultAPIQuery lists every edge API: the server answers nothing without a
// query and treats * as a wildcard (live probe).
const defaultAPIQuery = "*"

func newAPIGroup(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("api", "Browse or create the gateway APIs edge routes target")
	aicmd.ROHelp(cmd, "Browse the gateway APIs edge routes target", "")

	cmd.AddCommand(newAPIListCmd(f),
		cmdmeta.UntrustedOutputFields(read(f, "get <apiId>", "Show an edge API",
			"Show one gateway API as the edge module sees it: id, name, url, paths and plans (GET "+
				"{EDGE}/apis/{apiId}). An unknown id exits 5.",
			"  gctl ai edge api get <apiId> -o json", aicmd.ExactArgs("apiId"),
			func(svc gamma.Service, a []string) ([]byte, error) {
				if err := aileaf.ValidateID("api id", a[0]); err != nil {
					return nil, err
				}

				return svc.EdgeAPI(a[0])
			}), "name"),
		newAPICreateCmd(f), newAPISubscriptionsCmd(f))

	return cmd
}

func newAPIListCmd(f *factory.Factory) *cobra.Command {
	var query string

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List edge APIs",
		Long: "Search the gateway APIs an edge route can target (GET {EDGE}/apis?q=). The server answers at most 20 " +
			"items per search and has no paging. When more match, the answer is one page of a longer list, as in " +
			"every other list: pagination.totalCount is the server's matchingApis, truncated stays false (it means " +
			"an --all cap) and stderr says \"showing N of TOTAL\"; narrow the search with --query.",
		Example: "  gctl ai edge api list\n  gctl ai edge api list --query claude -o json",
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if strings.TrimSpace(query) == "" {
				return clierr.Usage("--query must not be empty").WithHint("omit --query to list every edge API")
			}

			svc, err := aileaf.Service(f)
			if err != nil {
				return err
			}

			page, err := svc.EdgeAPIs(query)
			if err != nil {
				return err
			}

			return aicmd.PrintList(f, edgeAPIEnvelope(page), []aicmd.Column{
				aileaf.Col("ID", "id"), aileaf.Col("NAME", "name"), aileaf.Count("PATHS", "paths"),
				aileaf.Count("PLANS", "plans"),
			})
		},
	}

	cmd.Flags().StringVar(&query, "query", defaultAPIQuery, "Search text (the server caps the answer at 20 items)")
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)
	cmdmeta.UntrustedOutputFields(cmd, "name")

	return cmd
}

// edgeAPIEnvelope reads the server's capped search as the first page of a
// longer list: truncated means an --all cap in every list, so it stays
// false, and the stderr note says how to see the rest.
func edgeAPIEnvelope(page gamma.Page) aicmd.ListEnvelope {
	env := aileaf.Envelope(page)
	if page.Truncated {
		env.Truncated = false
		env.MoreHint = "the server answers at most 20 APIs per search: narrow it with --query"
	}

	return env
}

func newAPISubscriptionsCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "subscriptions <apiId> <planId>",
		Short: "List the subscriptions of an edge API plan (redacted)",
		Long: "List the subscriptions of one plan of an edge API: subscription id, application id and application " +
			"name (GET {EDGE}/apis/{apiId}/plans/{planId}/subscriptions). The server answers an empty list for an " +
			"unknown API or for a plan of another API, so the command first reads the API (GET {EDGE}/apis/{apiId}) " +
			"and exits 5 when the API is unknown or the plan is not one of its plans ('gctl ai edge api get " +
			"<apiId>' lists them). A keyless plan has no subscriptions. Keys and secrets are redacted.",
		Example: "  gctl ai edge api subscriptions <apiId> <planId>\n" +
			"  gctl ai edge api subscriptions <apiId> <planId> -o json",
		Args: aicmd.ExactArgs("apiId", "planId"),
		RunE: func(_ *cobra.Command, a []string) error {
			for i, name := range []string{"api id", "plan id"} {
				if err := aileaf.ValidateID(name, a[i]); err != nil {
					return err
				}
			}

			svc, err := aileaf.Service(f)
			if err != nil {
				return err
			}

			if err = requirePlanOf(svc, a[0], a[1]); err != nil {
				return err
			}

			page, err := svc.EdgeAPISubscriptions(a[0], a[1])
			if err != nil {
				return err
			}

			return aileaf.PrintPage(f, idsFrom(f, page, "subscriptionId"), []aicmd.Column{
				aileaf.Col("SUBSCRIPTION ID", "subscriptionId"), aileaf.Col("APPLICATION ID", "applicationId"),
				aileaf.Col("APPLICATION", "applicationName"),
			})
		},
	}

	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)
	cmdmeta.UntrustedOutputFields(cmd, "applicationName")

	return cmd
}

// idsFrom makes -o id print key (a subscription item has subscriptionId, no
// id); every other format gets the page unchanged.
func idsFrom(f *factory.Factory, page gamma.Page, key string) gamma.Page {
	if aicmd.NewPrinter(f).Format() != printer.FormatID {
		return page
	}

	items := make([]json.RawMessage, 0, len(page.Items))

	for _, raw := range page.Items {
		var m map[string]any
		_ = json.Unmarshal(raw, &m)

		s, _ := m[key].(string)
		id, _ := json.Marshal(map[string]string{"id": s})
		items = append(items, id)
	}

	page.Items = items

	return page
}

// requirePlanOf exits 5 unless planID is one of the plans of the edge API
// apiID: the subscriptions route answers [] for any unknown pair, which
// would read as "no subscriptions".
func requirePlanOf(svc gamma.Service, apiID, planID string) error {
	data, err := svc.EdgeAPI(apiID)
	if err != nil {
		return err
	}

	var api struct {
		Plans []struct {
			ID string `json:"id"`
		} `json:"plans"`
	}

	if err := json.Unmarshal(data, &api); err != nil {
		return clierr.New(clierr.CodeError, "the server response is not JSON").WithCause(err)
	}

	for _, p := range api.Plans {
		if p.ID == planID {
			return nil
		}
	}

	return clierr.NotFound("plan %q is not a plan of edge API %q", clierr.Sanitize(planID), clierr.Sanitize(apiID)).
		WithHint("list the API's plans with 'gctl ai edge api get " + apiID + "'")
}

type apiCreateOpts struct {
	confirm                                aicmd.ConfirmOpts
	file, name, contextPath, agent, routeP string
}

func newAPICreateCmd(f *factory.Factory) *cobra.Command {
	opts := &apiCreateOpts{}

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an edge API",
		Long: "Create the gateway API an edge route targets (POST {EDGE}/apis {agentId, name, routePath, path}). " +
			"--agent is an agent template id ('gctl ai edge agent-template list'); --route-path defaults to the " +
			"template's first route. The server creates a stopped LLM proxy with a keyless published plan; it does " +
			"not change the edge configuration (add the route with 'gctl ai edge config apply'). A name that already " +
			"exists exits 6 and sends nothing. The command reads the API back and exits 6 if it differs.",
		Example: "  gctl ai edge api create --name my-edge-api --context-path /my-edge-api --agent claude-code\n" +
			"  gctl ai edge api create -f edge-api.json --dry-run -o json",
		Args: aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			return runAPICreate(f, c, opts)
		},
	}

	cmd.Flags().StringVarP(&opts.file, "file", "f", "", "The body {agentId, name, routePath, path} as JSON; - for stdin")
	cmd.Flags().StringVar(&opts.name, "name", "", "API name")
	cmd.Flags().StringVar(&opts.contextPath, "context-path", "", "Gateway context path, starting with /")
	cmd.Flags().StringVar(&opts.agent, "agent", "", "Agent template id")
	cmd.Flags().StringVar(&opts.routeP, "route-path", "", "Intercepted route path (default: the template's first route)")
	aicmd.AddConfirmFlags(cmd, &opts.confirm)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.SecurityRelevant(cmd) // T6: the server publishes a KEY_LESS plan
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

//nolint:gocognit,gocyclo,cyclop,funlen // one linear validate → plan → write → read-back sequence
func runAPICreate(f *factory.Factory, c *cobra.Command, opts *apiCreateOpts) error {
	body := map[string]any{}

	if opts.file != "" {
		if opts.name != "" || opts.contextPath != "" || opts.agent != "" || opts.routeP != "" {
			return clierr.Usage("-f cannot be combined with --name, --context-path, --agent or --route-path")
		}

		doc, err := aileaf.ReadJSONObject(f, opts.file)
		if err != nil {
			return err
		}

		body = doc
	} else {
		body["name"], body["path"], body["agentId"] = opts.name, opts.contextPath, opts.agent
		if opts.routeP != "" {
			body["routePath"] = opts.routeP
		}
	}

	name, _ := body["name"].(string)
	path, _ := body["path"].(string)
	agent, _ := body["agentId"].(string)

	switch {
	case strings.TrimSpace(name) == "":
		return clierr.Usage("a name is required (--name)")
	case !strings.HasPrefix(path, "/"):
		return clierr.Usage("the context path must start with / (--context-path)")
	case agent == "":
		return clierr.Usage("an agent template id is required (--agent)").
			WithHint("run 'gctl ai edge agent-template list'")
	}

	svc, err := aileaf.Service(f)
	if err != nil {
		return err
	}

	if rp, _ := body["routePath"].(string); rp == "" {
		rp, err = templateRoute(svc, agent)
		if err != nil {
			return err
		}

		body["routePath"] = rp
	}

	existing, err := svc.EdgeAPIs(name)
	if err != nil {
		return err
	}

	for _, raw := range existing.Items {
		var item struct {
			Name string `json:"name"`
		}

		if json.Unmarshal(raw, &item) == nil && item.Name == name {
			return clierr.Conflict("an edge API with this name already exists; nothing was created").
				WithHint("run 'gctl ai edge api list --query <name>' to find it")
		}
	}

	plan := aileaf.NewPlan(f, c, cmdmeta.TierWrite)
	plan.Add(aicmd.PlanItem{Action: "create", Method: "POST", Path: "{EDGE}/apis", Kind: "EdgeApi",
		Description: "a stopped LLM proxy with a keyless published plan", BodyDigest: aicmd.BodyDigest(body)})
	plan.Add(aicmd.PlanItem{Action: "read-back", Method: "GET", Path: "{EDGE}/apis/{id}"})
	plan.Note("the server publishes a KEY_LESS plan on the new API: once the API is started, any caller that " +
		"reaches its context path is accepted without a key")

	proceed, err := aicmd.Confirm(f, opts.confirm, plan)
	if !proceed || err != nil {
		return err
	}

	created, err := svc.EdgeCreateAPI(body)
	if err != nil {
		return err
	}

	id, _ := decodeField(created, "id")
	if aileaf.ValidateID("created api id", id) != nil {
		return aileaf.ReadBackMismatch("the server returned no usable id")
	}

	after, err := svc.EdgeAPI(id)
	if err != nil {
		return err
	}

	gotName, _ := decodeField(after, "name")
	if gotName != name {
		return aileaf.ReadBackMismatch("the API name differs")
	}

	return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: "created", Target: targetPtr(f),
		Fields: map[string]any{"name": gotName, "path": path}})
}

// templateRoute returns the first default route path of an agent template.
func templateRoute(svc gamma.Service, agent string) (string, error) {
	page, err := svc.EdgeAgentTemplates()
	if err != nil {
		return "", err
	}

	for _, raw := range page.Items {
		var t struct {
			ID       string `json:"id"`
			Defaults struct {
				Routes []struct {
					Path string `json:"path"`
				} `json:"routes"`
			} `json:"defaults"`
		}

		if json.Unmarshal(raw, &t) != nil || t.ID != agent {
			continue
		}

		if len(t.Defaults.Routes) == 0 || t.Defaults.Routes[0].Path == "" {
			return "", clierr.Usage("the agent template has no default route").WithHint("pass --route-path")
		}

		return t.Defaults.Routes[0].Path, nil
	}

	return "", clierr.Usage("unknown agent template").WithHint("run 'gctl ai edge agent-template list'")
}
