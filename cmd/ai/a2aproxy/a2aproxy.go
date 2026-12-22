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

package a2aproxy

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/agent/leafkit"
	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

const (
	pathProxies = "{AIM}/a2a-proxies"
	pathProxy   = "{AIM}/a2a-proxies/{id}"
	kindProxy   = "a2a-proxy"
)

// Fields under which an A2A proxy carries third-party text.
var proxyUntrusted = []string{"name", "description"}

// proxyFields is what an A2A proxy action reports, read back.
func proxyFields(m map[string]any) map[string]any {
	out := leafkit.Pick(m, "name", "contextPath", "targetUrl", "status", "agentId", "entityId")
	if t := leafkit.Str(m, "upstreamAuth.type"); t != "" {
		out["upstreamAuthType"] = t
	}

	if plans, ok := m["plans"].([]any); ok {
		out["plans"] = len(plans)
	}

	return out
}

func readProxy(svc gamma.Service, id string) (map[string]any, []byte, error) {
	raw, err := svc.GetA2AProxy(id)
	if err != nil {
		return nil, nil, err
	}

	return leafkit.Decode(raw), raw, nil
}

func newListCmd(f *factory.Factory) *cobra.Command {
	s := spec("list", "List A2A proxies", nil, cmdmeta.TierRead)
	s.Example = "gctl ai a2a-proxy list --all -o json\n" +
		"gctl ai a2a-proxy list --page 2 --per-page 20"

	return leafkit.List(f, s, leafkit.ListOpts{
		Columns: []aicmd.Column{
			leafkit.Col("name", "name"), leafkit.Col("status", "status"), leafkit.Col("target-url", "targetUrl"),
			leafkit.Col("context-path", "contextPath"), leafkit.Col("id", "id"),
		},
	}, func(svc gamma.Service, _ []string, opts gamma.ListOpts) (gamma.Page, error) {
		return svc.ListA2AProxies(opts)
	})
}

func newGetCmd(f *factory.Factory) *cobra.Command {
	var section string

	s := spec("get", "Show an A2A proxy, or one section of it (secrets redacted)", []string{"apiId"}, cmdmeta.TierRead)
	s.Long = "Show an A2A proxy. --section flows or analytics shows that section of the management v2 API " +
		"definition, in the shape 'set --section' takes."
	s.Example = "gctl ai a2a-proxy get <apiId> -o yaml\ngctl ai a2a-proxy get <apiId> --section flows -o json"
	s.Untrusted = proxyUntrusted
	s.Surfaces = []string{cmdmeta.SurfaceGamma, cmdmeta.SurfaceManagement}

	cmd := leafkit.GetWith(f, s, "", func(cmd *cobra.Command) {
		cmd.Flags().StringVar(&section, "section", "", "Show one section instead of the proxy: flows or analytics")
		cmdmeta.FlagEnum(cmd, "section", kit.APIDefSections...)
	}, func(svc gamma.Service, args []string) ([]byte, error) {
		return svc.GetA2AProxy(args[0])
	})

	whole := cmd.RunE
	cmd.RunE = func(c *cobra.Command, args []string) error {
		if section == "" {
			return whole(c, args)
		}

		if !slices.Contains(kit.APIDefSections, section) {
			return clierr.Usage("unknown --section %q", clierr.Sanitize(section)).WithHint("allowed values are flows, analytics")
		}

		if _, _, err := readProxy(f.AI(), args[0]); err != nil {
			return err
		}

		v, err := kit.APIDefRead(f, args[0], section)
		if err != nil {
			return err
		}

		return kit.PrintValue(f, v)
	}

	return cmd
}

func newAgentOptionsCmd(f *factory.Factory) *cobra.Command {
	s := spec("agent-options", "List the catalog agents an A2A proxy can front", nil, cmdmeta.TierRead)
	s.Example = "gctl ai a2a-proxy agent-options -o json"
	s.Untrusted = []string{"name"}

	return leafkit.List(f, s, leafkit.ListOpts{
		Unpaged: true,
		Columns: []aicmd.Column{
			leafkit.Col("name", "name"), leafkit.CountCol("endpoints", "endpointUrls"), leafkit.Col("id", "id"),
		},
	}, func(svc gamma.Service, _ []string, _ gamma.ListOpts) (gamma.Page, error) {
		return svc.A2AAgentOptions()
	})
}

func newExportCmd(f *factory.Factory) *cobra.Command {
	var (
		out   string
		force bool
	)

	s := spec("export", "Export an A2A proxy (secrets redacted)", []string{"apiId"}, cmdmeta.TierRead)
	s.Example = "gctl ai a2a-proxy export <apiId> -o json\n" +
		"gctl ai a2a-proxy export <apiId> -f billing-a2a.json"
	s.Long = "Print the proxy's export document, redacted: upstream credentials are masked, so the export can be " +
		"shared but not re-imported as is (import refuses masked secrets). -f writes it to a new file (mode 0600)."
	s.Untrusted = proxyUntrusted
	s.Surfaces = []string{cmdmeta.SurfaceGamma, cmdmeta.SurfaceManagement}

	cmd := leafkit.GetWith(f, s, "", func(cmd *cobra.Command) {
		cmd.Flags().StringVarP(&out, "file", "f", "", "Write the export to this new file instead of stdout")
		cmd.Flags().BoolVar(&force, "force", false, "Overwrite the -f file when it exists")
	}, func(svc gamma.Service, args []string) ([]byte, error) {
		data, err := svc.ExportA2AProxy(args[0])
		if err != nil || out == "" {
			return data, err
		}

		// a new 0600 file created with O_EXCL; --force removes the
		// old file first, so its mode is not kept and a path planted after
		// the check is never opened or truncated.
		n, err := aiop.WriteNewFile(out, data, force)
		if err != nil {
			return nil, err
		}

		return json.Marshal(map[string]any{"path": out, "bytes": n})
	})

	// A proxy export carries the upstream credentials and is behind the
	// gctl-ro aim-export deny rule, so it leaves gctl-ro like the
	// llm-proxy and mcp-proxy exports.
	cmdmeta.ExcludeFromRO(cmd)

	return cmd
}

// defaultPlans is the plan a create sends when -f names none: an API key
// plan (the key travels in a header), so a new proxy is never open to
// anyone who reaches the gateway. --keyless sends the console's keyless
// plan instead, and the create plans as dangerous.
var (
	defaultPlans = []map[string]any{{"name": "Default API Key Plan", "security": map[string]any{"type": "API_KEY", "configuration": map[string]any{"source": "HEADER"}}}}
	keylessPlans = []map[string]any{{"name": "Default Keyless Plan", "security": map[string]any{"type": "KEY_LESS"}}}
)

// keylessReasons lists the KEY_LESS plans of a document (its plans, or the
// plans of an export's api): a published keyless plan lets anyone who
// reaches the gateway call the proxy.
func keylessReasons(doc map[string]any, what string) []string {
	var out []string

	for _, path := range []string{"plans", "api.plans"} {
		plans, _ := leafkit.At(doc, path).([]any)
		for _, p := range plans {
			pm, _ := p.(map[string]any)
			if strings.EqualFold(leafkit.Str(pm, "security.type"), "KEY_LESS") {
				out = append(out, fmt.Sprintf("%s a KEY_LESS plan %q: once deployed, anyone who reaches the gateway can call the proxy",
					what, clierr.Sanitize(leafkit.Str(pm, "name"))))
			}
		}
	}

	return out
}

func newCreateCmd(f *factory.Factory) *cobra.Command {
	var (
		file, name, ctxPath, target, agentID string
		keyless                              bool
	)

	s := spec("create", "Create an A2A proxy", nil, cmdmeta.TierWrite)
	s.MaxTier = cmdmeta.TierDangerous
	s.SecurityRelevant = true
	s.Long = "Create an A2A proxy from a document (-f: {name, contextPath, targetUrl, agentId?, plans}) or from " +
		"flags. Without -f the proxy gets one published API key plan (the key in a header); --keyless gives it the " +
		"console's KEY_LESS plan instead. The server starts and deploys the new proxy, so a KEY_LESS plan (from " +
		"--keyless or in -f) opens it to anyone who reaches the gateway: that create is dangerous and needs --confirm.\n\n" +
		"--agent fronts a catalog agent. The agent must be running (gctl refuses a stopped agent with exit 6: a new " +
		"front would bypass its kill switch; 'agent start' reverses a containment and is dangerous), must declare an " +
		"HTTP A2A endpoint (JSONRPC or HTTP+JSON), and must not be fronted already. The target is one of its " +
		"endpoints: without --target-url, the first one; any other --target-url is refused (exit 2). Once created, " +
		"the target of an agent-fronted proxy cannot change.\n\n" +
		"Planning sends the context path to the server's path check (a POST that stores nothing)."
	s.Example = "gctl ai a2a-proxy create --name billing-a2a --context-path /a2a/billing --agent <agentId> --dry-run\n" +
		"gctl ai a2a-proxy create --name billing-a2a --context-path /a2a/billing --agent <agentId> --confirm <token>\n" +
		"gctl ai a2a-proxy create --name echo-a2a --context-path /a2a/echo --target-url https://agents.example.com/echo"

	return leafkit.Mutate(f, s, func(cmd *cobra.Command) {
		cmd.Flags().StringVarP(&file, "file", "f", "", "A2A proxy create document (JSON or YAML; - for stdin)")
		cmd.Flags().StringVar(&name, "name", "", "Proxy name")
		cmd.Flags().StringVar(&ctxPath, "context-path", "", "Gateway context path, e.g. /a2a/billing")
		cmd.Flags().StringVar(&target, "target-url", "", "A2A endpoint (or agent card URL) the proxy forwards to")
		cmd.Flags().StringVar(&agentID, "agent", "", "Catalog agent the proxy fronts (see agent-options)")
		cmd.Flags().BoolVar(&keyless, "keyless", false, "Give the proxy a KEY_LESS plan, open to anyone (dangerous)")
	}, func(svc gamma.Service, _ []string) (*leafkit.Planned, error) {
		body, err := createBody(f, svc, createFlags{file: file, name: name, ctxPath: ctxPath, target: target, agentID: agentID, keyless: keyless})
		if err != nil {
			return nil, err
		}

		req := leafkit.Decode(body)

		notes, err := verifyPath(svc, leafkit.Str(req, "contextPath"))
		if err != nil {
			return nil, err
		}

		if a := leafkit.Str(req, "agentId"); a != "" {
			notes = append(notes, "fronts catalog agent "+clierr.Sanitize(a)+" (running), target host "+leafkit.HostOf(leafkit.Str(req, "targetUrl")))
		} else {
			notes = append(notes, "target host "+leafkit.HostOf(leafkit.Str(req, "targetUrl")))
		}

		return &leafkit.Planned{
			Notes:     notes,
			Dangerous: keylessReasons(req, "adds"),
			Steps: []leafkit.Step{{
				Item: leafkit.WithBody(leafkit.Item("create", http.MethodPost, pathProxies, kindProxy, "", leafkit.Str(req, "contextPath")), body),
				Run:  func() ([]byte, error) { return svc.CreateA2AProxy(body) },
			}},
			Result: func(resp [][]byte) (aicmd.Action, error) {
				return readBackCreated(svc, resp[0], "created")
			},
		}, nil
	})
}

type createFlags struct {
	file, name, ctxPath, target, agentID string
	keyless                              bool
}

func createBody(f *factory.Factory, svc gamma.Service, fl createFlags) (json.RawMessage, error) {
	if fl.file != "" {
		return createDoc(f, svc, fl)
	}

	if fl.name == "" || fl.ctxPath == "" {
		return nil, clierr.Usage("--name and --context-path are required without -f")
	}

	if !strings.HasPrefix(fl.ctxPath, "/") {
		return nil, clierr.Usage("--context-path must start with /")
	}

	if fl.target == "" && fl.agentID == "" {
		return nil, clierr.Usage("give --target-url or --agent")
	}

	if err := checkTarget(fl.target); err != nil {
		return nil, err
	}

	plans := defaultPlans
	if fl.keyless {
		plans = keylessPlans
	}

	body := map[string]any{"name": fl.name, "contextPath": fl.ctxPath, "plans": plans}
	target := fl.target

	if fl.agentID != "" {
		body["agentId"] = fl.agentID

		endpoint, err := checkAgent(svc, fl.agentID, target)
		if err != nil {
			return nil, err
		}

		target = endpoint
	}

	body["targetUrl"] = target

	return json.Marshal(body)
}

// createDoc reads the -f document of a create and checks the agent it
// fronts, if any.
func createDoc(f *factory.Factory, svc gamma.Service, fl createFlags) (json.RawMessage, error) {
	if fl.name != "" || fl.ctxPath != "" || fl.target != "" || fl.agentID != "" || fl.keyless {
		return nil, clierr.Usage("-f cannot be combined with the field flags")
	}

	doc, err := leafkit.ReadDoc(fl.file, f.IOStreams.In, "-f")
	if err != nil {
		return nil, err
	}

	req := leafkit.Decode(doc)
	if a := leafkit.Str(req, "agentId"); a != "" {
		if _, err := checkAgent(svc, a, leafkit.Str(req, "targetUrl")); err != nil {
			return nil, err
		}
	}

	return doc, nil
}

// checkTarget validates --target-url when it is set.
func checkTarget(target string) error {
	if target == "" {
		return nil
	}

	u, err := url.Parse(target)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return clierr.Usage("--target-url must be an http or https URL")
	}

	if u.User != nil {
		return clierr.Usage("--target-url must not carry credentials").WithHint("set them with 'a2a-proxy set-connection'")
	}

	return nil
}

// checkAgent checks a catalog agent before an A2A proxy fronts it and
// returns the target to use: target itself, or the agent's first endpoint
// when target is empty.
//
// A stopped agent is refused (exit 6): the server accepts a new running
// proxy for an agent whose kill switch is pulled, so a write-tier create
// would quietly reverse a containment. The other checks mirror the server's
// 400s with an exit-2 hint: the agent must declare an HTTP A2A
// endpoint, and the target must be one of its endpoints.
func checkAgent(svc gamma.Service, agentID, target string) (string, error) {
	sw, err := svc.AgentSwitch(agentID)
	if err != nil {
		return "", err
	}

	if stored := leafkit.Str(leafkit.Decode(sw), "stored"); strings.EqualFold(stored, "STOPPED") {
		return "", clierr.Conflict("agent %s is stopped (its kill switch is pulled): a new A2A proxy would expose it again", clierr.Sanitize(agentID)).
			WithHint("if the containment is over, run 'gctl ai agent start " + clierr.Sanitize(agentID) + "' first (dangerous)")
	}

	endpoints, listed, err := agentEndpoints(svc, agentID)

	switch {
	case err != nil:
		return "", err
	case !listed:
		return "", clierr.NotFound("agent %s is not one an A2A proxy can front", clierr.Sanitize(agentID)).
			WithHint("it may have no A2A endpoint, or be fronted already; list them with 'gctl ai a2a-proxy agent-options'")
	case len(endpoints) == 0:
		return "", clierr.Usage("the agent declares no HTTP A2A endpoint (JSONRPC or HTTP+JSON) an A2A proxy can front").
			WithHint("give the agent an A2A entrypoint ('gctl ai agent update' or 'gctl ai agent card set')")
	case target == "":
		return endpoints[0], nil
	}

	for _, e := range endpoints {
		if e == target {
			return target, nil
		}
	}

	return "", clierr.Usage("the target URL must be one of the agent's A2A endpoints (%d declared)", len(endpoints)).
		WithHint("leave --target-url out to use the first endpoint; list them with 'gctl ai a2a-proxy agent-options -o json'")
}

// agentEndpoints returns the endpoints _agent-options lists for an agent,
// and whether it lists the agent at all.
func agentEndpoints(svc gamma.Service, agentID string) ([]string, bool, error) {
	pg, err := svc.A2AAgentOptions()
	if err != nil {
		return nil, false, err
	}

	for _, raw := range pg.Items {
		m := leafkit.Decode(raw)
		if leafkit.Str(m, "id") != agentID {
			continue
		}

		eps, _ := m["endpointUrls"].([]any)
		out := make([]string, 0, len(eps))

		for _, e := range eps {
			if s, ok := e.(string); ok && s != "" {
				out = append(out, s)
			}
		}

		return out, true, nil
	}

	return nil, false, nil
}

// verifyPath runs the context-path pre-flight (stores nothing).
func verifyPath(svc gamma.Service, ctxPath string) ([]string, error) {
	if ctxPath == "" {
		return nil, clierr.Usage("the document needs a contextPath")
	}

	resp, err := svc.VerifyA2APaths([]string{ctxPath})
	if err != nil {
		return nil, err
	}

	if ok, isBool := leafkit.Decode(resp)["ok"].(bool); isBool && !ok {
		return nil, clierr.Conflict("the context path %s is not available", clierr.Sanitize(ctxPath)).
			WithDetails(leafkit.Decode(resp))
	}

	return []string{"context path " + ctxPath + " is available (checked by the server)"}, nil
}

// readBackCreated reads a new proxy back by the id of the create answer.
func readBackCreated(svc gamma.Service, resp []byte, status string) (aicmd.Action, error) {
	id := leafkit.Str(leafkit.Decode(resp), "id")
	if id == "" {
		return aicmd.Action{}, clierr.New(clierr.CodeError, "the server answered no proxy id")
	}

	m, _, err := readProxy(svc, id)
	if err != nil {
		return aicmd.Action{}, err
	}

	fields := proxyFields(m)

	if state, err := svc.DeploymentState(id); err == nil {
		fields["deploymentState"] = state
	}

	return aicmd.Action{ID: id, Status: status, Fields: fields}, nil
}

// previewNotes summarises an import preview for the plan.
func previewNotes(resp []byte) []string {
	m := leafkit.Decode(resp)
	notes := []string{fmt.Sprintf("preview: name %q, context path %s, target %s", leafkit.Str(m, "name"),
		leafkit.Str(m, "contextPath"), leafkit.Str(m, "targetUrl"))}

	if plans, ok := m["plans"].([]any); ok {
		notes = append(notes, fmt.Sprintf("preview: %d plan(s)", len(plans)))
	}

	if b, _ := m["upstreamAuthProvided"].(bool); b {
		notes = append(notes, "preview: the definition carries upstream credentials")
	}

	return notes
}

func newImportCmd(f *factory.Factory) *cobra.Command {
	var file string

	s := spec("import", "Create an A2A proxy from an export document", nil, cmdmeta.TierWrite)
	s.Example = "gctl ai a2a-proxy import -f a2a-export.json --dry-run\n" +
		"gctl ai a2a-proxy import -f a2a-export.json --confirm <token>"
	s.MaxTier = cmdmeta.TierDangerous
	s.SecurityRelevant = true
	s.Long = "Create a proxy from an export document (-f). Planning sends the document to the server's import " +
		"preview (which stores nothing) and summarises it in the plan; --dry-run stops there. A document with " +
		"masked secrets is refused. A document with a KEY_LESS plan opens the proxy to anyone who reaches the " +
		"gateway: that import is dangerous and needs --confirm."

	return leafkit.Mutate(f, s, func(cmd *cobra.Command) {
		cmd.Flags().StringVarP(&file, "file", "f", "", "Export document (JSON or YAML; - for stdin)")
	}, func(svc gamma.Service, _ []string) (*leafkit.Planned, error) {
		body, err := leafkit.ReadDoc(file, f.IOStreams.In, "-f")
		if err != nil {
			return nil, err
		}

		preview, err := svc.PreviewA2AImport(body)
		if err != nil {
			return nil, err
		}

		return &leafkit.Planned{
			Notes:     previewNotes(preview),
			Dangerous: keylessReasons(leafkit.Decode(body), "adds"),
			Steps: []leafkit.Step{{
				Item: leafkit.WithBody(leafkit.Item("import", http.MethodPost, pathProxies+"/_import/definition", kindProxy, "", ""), body),
				Run:  func() ([]byte, error) { return svc.ImportA2AProxy(body) },
			}},
			Result: func(resp [][]byte) (aicmd.Action, error) { return readBackCreated(svc, resp[0], "imported") },
		}, nil
	})
}

func newReimportCmd(f *factory.Factory) *cobra.Command {
	var file string

	s := spec("reimport", "Replace the whole definition of an A2A proxy", []string{"apiId"}, cmdmeta.TierDangerous)
	s.Example = "gctl ai a2a-proxy reimport <apiId> -f a2a-export.json --dry-run\n" +
		"gctl ai a2a-proxy reimport <apiId> -f a2a-export.json --confirm <token>"
	s.Long = "Replace the proxy's definition with an export document (-f). A whole replace can drop a policy step " +
		"(an authz PEP, for one), so it is dangerous. Planning sends the document to the server's " +
		"import preview (which stores nothing; shown by a live probe) and summarises it in the plan; " +
		"the proxy needs a deploy afterwards."

	return leafkit.Mutate(f, s, func(cmd *cobra.Command) {
		cmd.Flags().StringVarP(&file, "file", "f", "", "Export document (JSON or YAML; - for stdin)")
	}, func(svc gamma.Service, args []string) (*leafkit.Planned, error) {
		id := args[0]

		body, err := leafkit.ReadDoc(file, f.IOStreams.In, "-f")
		if err != nil {
			return nil, err
		}

		_, raw, err := readProxy(svc, id)
		if err != nil {
			return nil, err
		}

		preview, err := svc.PreviewA2AReimport(id, body)
		if err != nil {
			return nil, err
		}

		notes := append(previewNotes(preview), "replaces the whole definition: flows and policies not in the document are removed")

		return &leafkit.Planned{
			Notes: notes,
			Steps: []leafkit.Step{{
				Item: leafkit.WithBody(leafkit.WithBefore(leafkit.Item("reimport", http.MethodPut, pathProxy+"/_import/definition", kindProxy, id, ""), raw), body),
				Run:  func() ([]byte, error) { return svc.ReimportA2AProxy(id, body) },
			}},
			Result: func([][]byte) (aicmd.Action, error) {
				m, _, err := readProxy(svc, id)
				if err != nil {
					return aicmd.Action{}, err
				}

				fields := proxyFields(m)
				if state, err := svc.DeploymentState(id); err == nil {
					fields["deploymentState"] = state
				}

				return aicmd.Action{ID: id, Status: "reimported", Fields: fields}, nil
			},
		}, nil
	})
}

func newDuplicateCmd(f *factory.Factory) *cobra.Command {
	var ctxPath string

	s := spec("duplicate", "Duplicate an A2A proxy under another context path", []string{"apiId"}, cmdmeta.TierWrite)
	s.Example = "gctl ai a2a-proxy duplicate <apiId> --context-path /a2a/billing-copy --dry-run\n" +
		"gctl ai a2a-proxy duplicate <apiId> --context-path /a2a/billing-copy --confirm <token>"
	s.MaxTier = cmdmeta.TierDangerous
	s.SecurityRelevant = true
	s.Long = "Copy a proxy (plans, connection and its credentials included) under a new context path. The copy " +
		"keeps the source proxy's name, is stopped, and needs a deploy. Copying a KEY_LESS plan opens the copy to " +
		"anyone who reaches the gateway once deployed: that duplicate is dangerous and needs --confirm. Planning " +
		"sends the context path to the server's path check (a POST that stores nothing)."

	return leafkit.Mutate(f, s, func(cmd *cobra.Command) {
		cmd.Flags().StringVar(&ctxPath, "context-path", "", "Context path of the copy")
	}, func(svc gamma.Service, args []string) (*leafkit.Planned, error) {
		id := args[0]

		if !strings.HasPrefix(ctxPath, "/") {
			return nil, clierr.Usage("--context-path is required and must start with /")
		}

		src, raw, err := readProxy(svc, id)
		if err != nil {
			return nil, err
		}

		notes, err := verifyPath(svc, ctxPath)
		if err != nil {
			return nil, err
		}

		body := map[string]string{"contextPath": ctxPath}

		return &leafkit.Planned{
			Notes:     append(notes, "the copy carries the source proxy's upstream credentials, target host "+leafkit.HostOf(leafkit.Str(src, "targetUrl"))),
			Dangerous: keylessReasons(src, "copies"),
			Steps: []leafkit.Step{{
				Item: leafkit.WithBody(leafkit.WithBefore(leafkit.Item("duplicate", http.MethodPost, pathProxy+"/_duplicate", kindProxy, id, ctxPath), raw), body),
				Run:  func() ([]byte, error) { return svc.DuplicateA2AProxy(id, body) },
			}},
			Result: func(resp [][]byte) (aicmd.Action, error) { return readBackCreated(svc, resp[0], "duplicated") },
		}, nil
	})
}

// deployWait bounds the deploy read-back (30 s).
var (
	deployWait     = 30 * time.Second
	deployInterval = time.Second
)

// awaitDeployed reads the deployment state until it is DEPLOYED.
func awaitDeployed(svc gamma.Service, id string) (string, error) {
	deadline := time.Now().Add(deployWait)

	for {
		state, err := svc.DeploymentState(id)
		if err != nil {
			return "", err
		}

		if state == "DEPLOYED" || time.Now().After(deadline) {
			return state, nil
		}

		time.Sleep(deployInterval)
	}
}

func deployStep(svc gamma.Service, id, label string) leafkit.Step {
	return leafkit.Step{
		Item: leafkit.WithBody(leafkit.Item("deploy", http.MethodPost, "{V2}/apis/{id}/deployments", kindProxy, id, ""),
			map[string]string{"deploymentLabel": gamma.TruncateLabel(label)}),
		Run: func() ([]byte, error) { return svc.DeployAPI(id, label) },
	}
}

func newSetConnectionCmd(f *factory.Factory) *cobra.Command {
	var (
		file     string
		noDeploy bool
	)

	s := spec("set-connection", "Replace the upstream connection of an A2A proxy", []string{"apiId"}, cmdmeta.TierDangerous)
	s.Idempotent = leafkit.True
	s.Long = "Replace the proxy's target and upstream credentials with -f ({targetUrl, upstreamAuth?}), then deploy " +
		"(unless --no-deploy). Replacing a credential is dangerous. The plan shows the target host before " +
		"and after and the upstreamAuth type change. Secrets enter through the file only and are never printed. " +
		"A document without secrets that equals the stored connection sends nothing; a document with a secret is " +
		"always sent. Without upstreamAuth, the server keeps the stored one. The target of a proxy that fronts a " +
		"catalog agent cannot change: gctl refuses it (exit 2), like the server."
	s.Example = "gctl ai a2a-proxy set-connection <apiId> -f connection.yaml --dry-run\n" +
		"gctl ai a2a-proxy set-connection <apiId> -f connection.yaml --confirm <token>"

	return leafkit.Mutate(f, s, func(cmd *cobra.Command) {
		cmd.Flags().StringVarP(&file, "file", "f", "", "Connection document (JSON or YAML; - for stdin)")
		cmd.Flags().BoolVar(&noDeploy, "no-deploy", false, "Leave the proxy undeployed (NEED_REDEPLOY)")
	}, func(svc gamma.Service, args []string) (*leafkit.Planned, error) {
		id := args[0]

		doc, err := leafkit.ReadDoc(file, f.IOStreams.In, "-f")
		if err != nil {
			return nil, err
		}

		pw, err := svc.PrepareA2AConnection(id, doc)
		if err != nil {
			return nil, err
		}

		before := leafkit.Decode(pw.Before)
		want := leafkit.Decode(doc)

		if agent := leafkit.Str(before, "agentId"); agent != "" && leafkit.Str(want, "targetUrl") != leafkit.Str(before, "targetUrl") {
			return nil, clierr.Usage("the proxy fronts catalog agent %s: its target URL cannot change (the server refuses it)", clierr.Sanitize(agent)).
				WithHint("keep targetUrl as stored (see 'gctl ai a2a-proxy get " + clierr.Sanitize(id) + "'), or create another proxy")
		}

		if !pw.Changed {
			return &leafkit.Planned{Unchanged: &aicmd.Action{ID: id, Status: "unchanged", Fields: proxyFields(before)}}, nil
		}

		item := leafkit.WithBefore(leafkit.Item("set-connection", http.MethodPut, pathProxy+"/connection", kindProxy, id, ""), pw.Before)
		item.BodyDigest = aicmd.BodyDigest(pw.RedactedBody())

		steps := []leafkit.Step{{Item: item, Run: func() ([]byte, error) { return svc.CommitWrite(pw) }}}

		notes := append([]string{"replaces the upstream target and credentials"}, connectionNotes(before, want)...)
		if !noDeploy {
			steps = append(steps, deployStep(svc, id, "gctl set-connection"))
		} else {
			notes = append(notes, "the proxy stays NEED_REDEPLOY until 'a2a-proxy deploy'")
		}

		return &leafkit.Planned{
			Notes: notes,
			Steps: steps,
			Result: func([][]byte) (aicmd.Action, error) {
				return connectionResult(svc, id, leafkit.Str(want, "targetUrl"), noDeploy)
			},
		}, nil
	})
}

// connectionNotes shows where the traffic and the credentials go: the
// target host before and after (host only, no userinfo) and the
// upstreamAuth type change (the type only, never a value). Both are part
// of the confirm-token digest.
func connectionNotes(before, want map[string]any) []string {
	notes := []string{fmt.Sprintf("target host: %s -> %s", leafkit.HostOf(leafkit.Str(before, "targetUrl")), leafkit.HostOf(leafkit.Str(want, "targetUrl")))}

	oldType := authType(before)

	if _, set := want["upstreamAuth"]; !set {
		return append(notes, fmt.Sprintf("upstreamAuth: not in the document, the stored one (%s) is kept", oldType))
	}

	return append(notes, fmt.Sprintf("upstreamAuth type: %s -> %s", oldType, authType(want)))
}

func authType(m map[string]any) string {
	if leafkit.At(m, "upstreamAuth") == nil {
		return "none"
	}

	if t := leafkit.Str(m, "upstreamAuth.type"); t != "" {
		return clierr.Sanitize(t)
	}

	return "(no type)"
}

// connectionResult reads the proxy back after set-connection: the target
// must be the one sent and, unless --no-deploy, the proxy DEPLOYED.
func connectionResult(svc gamma.Service, id, target string, noDeploy bool) (aicmd.Action, error) {
	m, _, err := readProxy(svc, id)
	if err != nil {
		return aicmd.Action{}, err
	}

	if mismatch := leafkit.Expect("targetUrl", leafkit.Str(m, "targetUrl"), target); mismatch != nil {
		return aicmd.Action{}, mismatch
	}

	fields := proxyFields(m)

	if noDeploy {
		if state, stateErr := svc.DeploymentState(id); stateErr == nil {
			fields["deploymentState"] = state
		}

		return aicmd.Action{ID: id, Status: "connection-set", Fields: fields}, nil
	}

	state, err := awaitDeployed(svc, id)
	if err != nil {
		return aicmd.Action{}, err
	}

	fields["deploymentState"] = state

	if mismatch := leafkit.Expect("deploymentState", state, "DEPLOYED"); mismatch != nil {
		return aicmd.Action{}, mismatch
	}

	return aicmd.Action{ID: id, Status: "connection-set", Fields: fields}, nil
}

func newDeployCmd(f *factory.Factory) *cobra.Command {
	var (
		label string
		force bool
	)

	s := spec("deploy", "Deploy an A2A proxy", []string{"apiId"}, cmdmeta.TierWrite)
	s.Example = "gctl ai a2a-proxy deploy <apiId> --force --label release-2 --dry-run\n" +
		"gctl ai a2a-proxy deploy <apiId> --force --label release-2 --confirm <token>"
	s.Idempotent = leafkit.True
	s.Surfaces = []string{cmdmeta.SurfaceManagement, cmdmeta.SurfaceGamma}
	s.Long = "Deploy the proxy's current definition to the gateway (management v2 deployments), then read the " +
		"deployment state back until DEPLOYED (30 s). A proxy already DEPLOYED is left alone unless --force."

	return leafkit.Mutate(f, s, func(cmd *cobra.Command) {
		cmd.Flags().StringVar(&label, "label", "gctl deploy", "Deployment label (at most 32 characters are kept)")
		cmd.Flags().BoolVar(&force, "force", false, "Deploy even when the state is DEPLOYED")
	}, func(svc gamma.Service, args []string) (*leafkit.Planned, error) {
		id := args[0]

		m, _, err := readProxy(svc, id)
		if err != nil {
			return nil, err
		}

		general, err := svc.DeployableGeneral(id)
		if err != nil {
			return nil, err
		}

		state := leafkit.Str(leafkit.Decode(general), "deploymentState")
		if state == "DEPLOYED" && !force {
			fields := proxyFields(m)
			fields["deploymentState"] = state

			return &leafkit.Planned{Unchanged: &aicmd.Action{ID: id, Status: "deployed", Fields: fields}}, nil
		}

		step := deployStep(svc, id, label)
		step.Item = leafkit.WithBefore(step.Item, general)

		return &leafkit.Planned{
			Notes: []string{"deployment state now: " + state},
			Steps: []leafkit.Step{step},
			Result: func([][]byte) (aicmd.Action, error) {
				after, err := awaitDeployed(svc, id)
				if err != nil {
					return aicmd.Action{}, err
				}

				fields := proxyFields(m)
				fields["deploymentState"] = after

				if err := leafkit.Expect("deploymentState", after, "DEPLOYED"); err != nil {
					return aicmd.Action{}, err
				}

				return aicmd.Action{ID: id, Status: "deployed", Fields: fields}, nil
			},
		}, nil
	})
}

func newDeleteCmd(f *factory.Factory) *cobra.Command {
	s := spec("delete", "Delete an A2A proxy", []string{"apiId"}, cmdmeta.TierDangerous)
	s.Example = "gctl ai a2a-proxy delete <apiId> --dry-run\n" +
		"gctl ai a2a-proxy delete <apiId> --confirm <token>"
	s.Long = "Delete the proxy, its plans and its gateway API. A running proxy is deleted too: its callers lose " +
		"access at once. The plan lists the plans that go with it."

	return leafkit.Mutate(f, s, nil, func(svc gamma.Service, args []string) (*leafkit.Planned, error) {
		id := args[0]

		m, raw, err := readProxy(svc, id)
		if err != nil {
			return nil, err
		}

		notes := []string{fmt.Sprintf("deletes A2A proxy %q at %s", leafkit.Str(m, "name"), leafkit.Str(m, "contextPath"))}

		if plans, ok := m["plans"].([]any); ok && len(plans) > 0 {
			notes = append(notes, fmt.Sprintf("its %d plan(s) and their subscriptions go with it", len(plans)))
		}

		if leafkit.Str(m, "status") == "RUNNING" {
			notes = append(notes, "the proxy is running: callers lose access at once")
		}

		if a := leafkit.Str(m, "agentId"); a != "" {
			notes = append(notes, "the proxy fronts catalog agent "+a+": the agent's A2A_PROXY kill-switch lever goes with it")
		}

		return &leafkit.Planned{
			Notes: notes,
			Steps: []leafkit.Step{{
				Item: leafkit.WithBefore(leafkit.Item("delete", http.MethodDelete, pathProxy, kindProxy, id, ""), raw),
				Run:  func() ([]byte, error) { return nil, svc.DeleteA2AProxy(id) },
			}},
			Result: func([][]byte) (aicmd.Action, error) {
				return leafkit.ConfirmGone(kindProxy, id, func() ([]byte, error) { return svc.GetA2AProxy(id) })
			},
		}, nil
	})
}
