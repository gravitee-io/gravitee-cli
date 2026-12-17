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

package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/mcpcli"
	"gravitee.io/gctl/internal/mcpdiscover"
	"gravitee.io/gctl/internal/redact"
)

const defaultProtocolVersion = "2025-11-25"

var transports = map[string]bool{"http": true, "sse": true}

func checkTransport(t string) error {
	if !transports[t] {
		return clierr.Usage("invalid --transport %q", clierr.Sanitize(t)).WithHint("allowed values are http (Streamable HTTP), sse")
	}

	return nil
}

func newCreateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts                                                    aicmd.ConfirmOpts
		file, name, source, endpoint, transport, version, proto string
		description                                             string
	)

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a catalog MCP server",
		Long: "Create a catalog MCP server by hand on an existing catalog source: the environment's manual source " +
			"(sourceKind manual) or an mcp.server source. Nothing contacts the server. Server names are unique in the " +
			"catalog by their slug (lower case, spaces as dashes), across sources: a taken name exits 6 before any " +
			"write. Deleting a server held by an mcp.server source deletes that source too. To catalog a server from " +
			"what it reports, use 'mcp-server import'.",
		Example: `  gctl ai mcp-server create --name weather --source 7b2f…-source-id --url https://mcp.example.com/mcp --transport http
  gctl ai mcp-server create -f server.json --dry-run -o json`,
		Args: aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			body, err := createBody(file, name, source, endpoint, transport, version, proto, description)
			if err != nil {
				return err
			}

			doc := mcpcli.Object(body)
			if err = requireFreeServerName(f, mcpcli.Str(doc, "definition", "serverInfo", "name")); err != nil {
				return err
			}

			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts,
				Items: []aicmd.PlanItem{{Action: "create", Method: "POST", Path: aim("catalog", "mcp-servers"), Kind: "CatalogMcpServer",
					Description: "create " + mcpcli.Str(doc, "definition", "serverInfo", "name"), BodyDigest: aicmd.BodyDigest(body)}}}

			return w.Run(func() (aicmd.Action, error) {
				created, err := f.AI().CreateMCPServer(body)
				if err != nil {
					return aicmd.Action{}, duplicateNameError(err)
				}

				a, err := serverAction(f, mcpcli.Str(mcpcli.Object(created), "id"), "created", nil)
				if err != nil {
					return a, err
				}

				return a, serverShows(a, map[string]string{"name": mcpcli.Str(doc, "definition", "serverInfo", "name"),
					"sourceId": mcpcli.Str(doc, "sourceId")})
			})
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	mcpcli.AddFileFlag(cmd, &file, "Create from this JSON or YAML request body (AIM McpServerRequest)")
	cmd.Flags().StringVar(&name, "name", "", "Server name (serverInfo.name)")
	cmd.Flags().StringVar(&source, "source", "", "Id of a manual catalog source")
	cmd.Flags().StringVar(&endpoint, "url", "", "MCP server endpoint URL")
	cmd.Flags().StringVar(&transport, "transport", "http", "Transport: http (Streamable HTTP) or sse")
	cmd.Flags().StringVar(&version, "version", "1.0.0", "Server version (serverInfo.version)")
	cmd.Flags().StringVar(&proto, "protocol-version", defaultProtocolVersion, "MCP protocol version")
	cmd.Flags().StringVar(&description, "description", "", "Server description")
	cmdmeta.FlagEnum(cmd, "transport", "http", "sse")
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// createBody builds a create request from -f or the flags.
func createBody(file, name, source, endpoint, transport, version, proto, description string) (json.RawMessage, error) {
	var body json.RawMessage

	if file != "" {
		doc, err := mcpcli.ReadDocument(file)
		if err != nil {
			return nil, err
		}

		if err = mcpcli.RejectMasked(doc, "server definition"); err != nil {
			return nil, err
		}

		body = doc
	} else {
		if name == "" || source == "" || endpoint == "" {
			return nil, clierr.Usage("--name, --source and --url are required (or pass -f <file>)")
		}

		if err := checkTransport(transport); err != nil {
			return nil, err
		}

		if err := mcpcli.CheckURLHost("--url", endpoint); err != nil {
			return nil, err
		}

		ext := map[string]any{"transport": transport, "endpoint": endpoint}
		if description != "" {
			ext["description"] = description
		}

		b, _ := json.Marshal(map[string]any{
			"sourceId": source,
			"definition": map[string]any{"serverInfo": map[string]any{"name": name, "version": version},
				"protocolVersion": proto, "capabilities": map[string]any{"tools": map[string]any{}}},
			"extensions": ext,
		})
		body = b
	}

	return body, nil
}

// discovered summarises a discover result for the plan.
type discovered struct {
	result             json.RawMessage
	name               string
	tools              int
	prompts, resources int
}

func summarise(raw json.RawMessage) discovered {
	var r struct {
		ServerInfo struct {
			Name string `json:"name"`
		} `json:"serverInfo"`
		Tools     []json.RawMessage `json:"tools"`
		Prompts   []json.RawMessage `json:"prompts"`
		Resources []json.RawMessage `json:"resources"`
	}

	_ = json.Unmarshal(raw, &r)

	return discovered{result: raw, name: r.ServerInfo.Name, tools: len(r.Tools), prompts: len(r.Prompts), resources: len(r.Resources)}
}

// importLong is the help of mcp-server import.
const importLong = "Catalog an MCP server from what it reports (tools, prompts, resources). By default the control plane " +
	"discovers it. With --discover-locally, gctl runs MCP initialize and the list calls itself, with a separate " +
	"client that never carries the Gravitee token, and sends the result: use it for a private server the " +
	"control plane cannot reach (the control plane does not contact it on import). An upstream header " +
	"credential is read from stdin (--auth-header-stdin), never from a flag. A new catalog source is created " +
	"unless --source names one. Discovery contacts the server, so it runs only after the plan is confirmed: " +
	"--dry-run and a refused confirmation contact nothing (the plan names the endpoint host, and the tool " +
	"counts appear in the result). Without --source a new catalog source named after the server is created; " +
	"a name an existing source already has exits 6 (AIM would hand back that source and replace its " +
	"server). With --source, a source that already holds a server is re-imported: its server is REPLACED " +
	"(tools, endpoint and stored credential), so that run is dangerous and its result says reimported. " +
	"--endpoint stores another URL than the one discovered (--url): discover a private server from this " +
	"machine at http://localhost:9000/mcp and store the address the gateway reaches it at, e.g. " +
	"http://host.docker.internal:9000/mcp. A URL host with '_' (a Docker Compose service name such as " +
	"mcp_tenant_a) exits 2 before anything is sent: AIM cannot parse it (\"Endpoint must have a host\"); " +
	"use a network alias without underscores. An OAuth 2.0 client (client credentials: --oauth-client-id, " +
	"--oauth-token-url, --oauth-scope, and the secret from stdin with --oauth-client-secret-stdin) is used by " +
	"the control plane to fetch a token for the discovery, and stored with the server (authType oauth2) so " +
	"that resync and test-connection reuse it; it cannot be combined with a header credential or with " +
	"--discover-locally. Local discovery refuses a link-local or cloud-metadata address (169.254.0.0/16, " +
	"fe80::/10, metadata.google.internal …), also after DNS resolution, unless --allow-link-local."

func newImportCmd(f *factory.Factory) *cobra.Command {
	var (
		opts                                       aicmd.ConfirmOpts
		endpoint, transport, source, name, hdrName string
		stored                                     string
		oauth                                      oauthFlags
		hdrStdin, local, allowLinkLocal            bool
	)

	cmd := &cobra.Command{
		Use:   "import",
		Short: "Import an MCP server into the catalog from its URL",
		Long:  importLong,
		Example: `  gctl ai mcp-server import --url https://mcp.example.com/mcp --name weather
  echo "$UPSTREAM_TOKEN" | gctl ai mcp-server import --url http://localhost:9000/mcp --discover-locally --auth-header-name Authorization --auth-header-stdin --dry-run -o json
  gctl ai mcp-server import --url http://localhost:9000/mcp --discover-locally --endpoint http://host.docker.internal:9000/mcp --name tools --dry-run
  echo "$CLIENT_SECRET" | gctl ai mcp-server import --url https://mcp.example.com/mcp --oauth-client-id gctl-discovery --oauth-token-url https://auth.example.com/oauth/token --oauth-scope mcp.read --oauth-client-secret-stdin --dry-run -o json`,
		Args: aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			hdrValue, err := importCredentials(f, importChecks{endpoint: endpoint, transport: transport, stored: stored,
				local: local, hdrStdin: hdrStdin, allowLinkLocal: allowLinkLocal}, &oauth)
			if err != nil {
				return err
			}

			disc := discoverReq{endpoint: endpoint, stored: stored, transport: transport, hdrName: hdrName, hdrValue: hdrValue,
				local: local, allowLinkLocal: allowLinkLocal, oauth: oauth}
			items, notes := importPlan(source, name, disc)

			for _, warn := range cleartextWarnings(disc) {
				notes = append(notes, warn)
				aicmd.NewPrinter(f).Warn("%s", warn)
			}

			tgt, err := importTarget(f, source, name)
			if err != nil {
				return err
			}

			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, Items: items, Notes: append(notes, tgt.notes...), Tier: tgt.tier}

			// Discovery is an outbound call (07 T8): it runs only after the
			// plan is confirmed, never on --dry-run (review V-02, SEC-WP3-03).
			return w.Run(func() (aicmd.Action, error) { return discoverAndImport(f, disc, tgt, name) })
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	cmd.Flags().StringVar(&endpoint, "url", "", "MCP server endpoint URL")
	cmd.Flags().StringVar(&transport, "transport", "http", "Transport: http (Streamable HTTP) or sse")
	cmd.Flags().StringVar(&source, "source", "", "Import into this existing catalog source instead of a new one")
	cmd.Flags().StringVar(&name, "name", "", "Catalog name (default: the name the server reports)")
	cmd.Flags().StringVar(&hdrName, "auth-header-name", "Authorization", "Header that carries the upstream credential")
	cmd.Flags().BoolVar(&hdrStdin, "auth-header-stdin", false, "Read the upstream header value from stdin")
	cmd.Flags().BoolVar(&local, "discover-locally", false, "Discover from this machine with a credential-free client")
	cmd.Flags().BoolVar(&allowLinkLocal, "allow-link-local", false,
		"With --discover-locally, allow a link-local or cloud-metadata address (refused by default)")
	addImportR2Flags(cmd, &stored, &oauth)
	cmdmeta.FlagEnum(cmd, "transport", "http", "sse")
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// checkImportFlags refuses bad import flags before anything is read or sent.
func checkImportFlags(endpoint, transport string, local, allowLinkLocal bool) error {
	if endpoint == "" {
		return clierr.Usage("--url is required")
	}

	if err := mcpcli.CheckURLHost("--url", endpoint); err != nil {
		return err
	}

	if err := checkTransport(transport); err != nil {
		return err
	}

	if !local {
		return nil
	}

	if transport != "http" {
		return clierr.Unsupported("local discovery speaks Streamable HTTP only (--transport http)")
	}

	if _, err := mcpdiscover.CheckURL(endpoint); err != nil {
		return clierr.Usage("--url: %s", aicmd.ScrubString(redact.String(err.Error())))
	}

	if err := mcpdiscover.CheckHost(endpoint, allowLinkLocal); err != nil {
		return clierr.Usage("--url: %s", err.Error())
	}

	return nil
}

// importDest is where an import goes: a named source (and the servers it
// already holds, which the import replaces) or a new source.
type importDest struct {
	source   string
	existing map[string]string // servers the named source holds
	sources  map[string]string // every source, when listed for the plan
	tier     string
	notes    []string
}

// importTarget checks the destination before the plan (07 T9/T4, spikes
// WP3-COMPL-7/8): a new source must not take an existing source's name (AIM
// would return that source), and a named source that already holds a server
// makes the run dangerous, because the import replaces that server.
func importTarget(f *factory.Factory, source, name string) (importDest, error) {
	d := importDest{source: source, tier: cmdmeta.TierWrite}

	if source == "" {
		if name == "" {
			return d, nil
		}

		ids, err := sourceIDs(f)
		if err != nil {
			return d, err
		}

		d.sources = ids

		return d, requireFreeSourceName(ids, name)
	}

	existing, err := serversOfSource(f, source)
	if err != nil {
		return d, err
	}

	d.existing = existing

	for id, n := range existing {
		d.tier = cmdmeta.TierDangerous
		d.notes = append(d.notes, fmt.Sprintf("dangerous: source %s already holds catalog server %q (%s); the import REPLACES it "+
			"(name, tools, prompts, resources, endpoint and stored credential)", source, n, id))
	}

	return d, nil
}

// discoverAndImport is the confirmed part of an import: discover, then
// create the source (unless one is named) and import into it.
func discoverAndImport(f *factory.Factory, disc discoverReq, tgt importDest, name string) (aicmd.Action, error) {
	d, err := discover(f, disc)
	if err != nil {
		return aicmd.Action{}, err
	}

	if name == "" {
		name = d.name
	}

	if strings.TrimSpace(name) == "" {
		return aicmd.Action{}, clierr.Usage("the server reports no name: pass --name (nothing was stored)")
	}

	how := "by the control plane"
	if disc.local {
		how = "locally"
	}

	act, err := applyImport(f, tgt, sourceBody(name), importBody(disc, d.result, name), how)
	if err != nil {
		return act, err
	}

	return act, importReadBack(f, act.ID, disc)
}

// discoverReq is what discovery needs; the header value and the OAuth
// client secret never enter a plan (only its body digest).
type discoverReq struct {
	endpoint, stored, transport, hdrName, hdrValue string
	oauth                                          oauthFlags
	local, allowLinkLocal                          bool
}

// storedEndpoint is the endpoint the import stores: --endpoint, else the
// discovered --url.
func (d discoverReq) storedEndpoint() string {
	if d.stored != "" {
		return d.stored
	}

	return d.endpoint
}

// importBody is the import request for a discovered server. An OAuth client
// is stored as authType oauth2 (the console's value): without it AIM 4.14.3
// keeps the client id but no secret, and test-connection and resync then run
// without a token (spike WP3-R2-2).
func importBody(d discoverReq, result json.RawMessage, name string) map[string]any {
	body := map[string]any{"endpoint": d.storedEndpoint(), "transport": d.transport, "discoverResult": result, "name": name}
	if d.hdrValue != "" {
		body["authHeaderName"], body["authHeaderValue"] = d.hdrName, d.hdrValue
	}

	if d.oauth.set() {
		body["authType"], body["oauthClientId"], body["oauthTokenUrl"] = oauthAuthType, d.oauth.clientID, d.oauth.tokenURL
		body["oauthClientSecret"] = d.oauth.secret

		if d.oauth.scope != "" {
			body["oauthScope"] = d.oauth.scope
		}
	}

	return body
}

// sourceBody is the request of the catalog source created for an import.
func sourceBody(name string) map[string]any {
	return map[string]any{"sourceKind": "mcp.server", "definition": map[string]any{"type": "mcp-gateway", "name": name}}
}

// importPlan plans an import before anything is discovered: the discovery
// call (outbound, after confirmation), the source create and the import. The
// digests cover what is known up front (endpoint, transport, name, header
// name and the stored header value, never the discovered lists).
func importPlan(source, name string, d discoverReq) ([]aicmd.PlanItem, []string) {
	host := mcpcli.Host(d.endpoint)
	shown := name
	if shown == "" {
		shown = "(the name the server reports)"
	}

	discoverItem := aicmd.PlanItem{Action: "discover", Method: "POST", Path: aim("catalog", "sources", "_discover"),
		Description: "outbound: the control plane contacts " + host + " (nothing is stored)",
		BodyDigest:  aicmd.BodyDigest(importBody(d, nil, name))}
	if d.local {
		discoverItem = aicmd.PlanItem{Action: "discover", Method: "LOCAL", Path: mcpcli.Endpoint(d.endpoint),
			Description: "outbound: gctl contacts " + host + " from this machine, without the Gravitee token"}
	}

	items := []aicmd.PlanItem{discoverItem}
	srcRef := source

	if source == "" {
		srcRef = "<new source>"
		items = append(items, aicmd.PlanItem{Action: "create", Method: "POST", Path: aim("catalog", "sources"), Kind: "CatalogSource",
			Description: "a catalog source for the server", BodyDigest: aicmd.BodyDigest(sourceBody(name))})
	}

	items = append(items, aicmd.PlanItem{Action: "create", Method: "POST", Path: aim("catalog", "sources", srcRef, "imports", "mcp-server"),
		Kind: "CatalogMcpServer", Description: "import " + shown + " with what the server reports",
		BodyDigest: aicmd.BodyDigest(importBody(d, nil, name))})

	notes := []string{"upstream endpoint: " + mcpcli.Endpoint(d.storedEndpoint()), "transport: " + d.transport}
	if d.stored != "" && d.stored != d.endpoint {
		notes = append(notes, "discovered at "+mcpcli.Endpoint(d.endpoint)+"; the server is stored with the endpoint above")
	}

	if d.hdrValue != "" {
		notes = append(notes, "an upstream header credential ("+d.hdrName+") is sent with the discovery and stored with the server")
	}

	if d.oauth.set() {
		notes = append(notes, "OAuth client "+d.oauth.clientID+": the control plane fetches a token from "+
			mcpcli.Host(d.oauth.tokenURL)+" for the discovery; the client and its secret are stored with the server (authType oauth2)")
	}

	if d.local {
		notes = append(notes, "the control plane does not contact the server on import; resync and test-connection will")
	}

	return items, notes
}

// newSource creates the catalog source of an import. The name is checked
// again (it may come from the server), and an answer that names a source
// that existed before is refused: it is not this run's to import into or to
// delete (spike WP3-COMPL-7: an existing name answers 200 with that source).
func newSource(f *factory.Factory, ids map[string]string, srcBody map[string]any, name string) (string, error) {
	if ids == nil {
		var err error
		if ids, err = sourceIDs(f); err != nil {
			return "", err
		}
	}

	if err := requireFreeSourceName(ids, name); err != nil {
		return "", err
	}

	created, err := f.AI().CreateMCPServerSource(srcBody)
	if err != nil {
		return "", err
	}

	id := mcpcli.Str(mcpcli.Object(created), "id")
	if _, existed := ids[id]; existed {
		return "", clierr.Conflict("the server answered with an existing catalog source (%s) instead of a new one; nothing was imported",
			aicmd.Cell(id)).WithHint("choose another --name, or re-import into it on purpose with --source " + mcpcli.HintID(id, "<sourceId>"))
	}

	return id, nil
}

func applyImport(f *factory.Factory, tgt importDest, srcBody, body map[string]any, how string) (aicmd.Action, error) {
	srcID := tgt.source
	if srcID == "" {
		id, err := newSource(f, tgt.sources, srcBody, mcpcli.Str(body, "name"))
		if err != nil {
			return aicmd.Action{}, err
		}

		srcID = id
	}

	res, err := f.AI().ImportMCPServerIntoSource(srcID, body)
	if err != nil {
		if tgt.source == "" && srcID != "" {
			if derr := f.AI().DeleteMCPServerSource(srcID); derr != nil {
				aicmd.NewPrinter(f).Warn("the import failed and the new catalog source %s could not be removed", aicmd.Cell(srcID))
			}
		}

		return aicmd.Action{}, err
	}

	r := mcpcli.Object(res)
	server, _ := r["server"].(map[string]any)

	status := "imported"
	if _, replaced := tgt.existing[mcpcli.Str(server, "id")]; replaced {
		status = "reimported"
	}

	a, err := serverAction(f, mcpcli.Str(server, "id"), status, map[string]any{
		"toolCount": mcpcli.Int(r, "toolCount"), "promptCount": mcpcli.Int(r, "promptCount"),
		"resourceCount": mcpcli.Int(r, "resourceCount"), "discovery": how})
	if err != nil {
		return a, err
	}

	return a, serverShows(a, map[string]string{"sourceId": srcID})
}

// serverShows compares a read-back server (the fields of serverAction) with
// the requested values; an empty value is not checked. Exit 6 on a mismatch.
func serverShows(a aicmd.Action, want map[string]string) error {
	for _, k := range []string{"name", "sourceId"} {
		w, ok := want[k]
		if got, _ := a.Fields[k].(string); ok && w != "" && got != w {
			return mcpcli.ReadbackMismatch("the server reads back with %s %q, not %q", k, aicmd.Cell(got), aicmd.Cell(w))
		}
	}

	return nil
}

// stdinHeader reads the upstream header value when --auth-header-stdin is set.
func stdinHeader(f *factory.Factory, set bool) (string, error) {
	if !set {
		return "", nil
	}

	return mcpcli.ReadStdinSecret(f, "auth-header-stdin")
}

// discover runs local or control-plane discovery. Call it only after the
// plan is confirmed: both forms contact the server.
func discover(f *factory.Factory, d discoverReq) (discovered, error) {
	if d.local {
		res, err := mcpdiscover.Discover(context.Background(), mcpdiscover.Options{
			URL: d.endpoint, HeaderName: d.hdrName, HeaderValue: d.hdrValue, ClientVersion: f.Version,
			AllowLinkLocal: d.allowLinkLocal,
		})
		if err != nil {
			return discovered{}, clierr.Invalid("local discovery failed: %s", aicmd.ScrubString(redact.String(err.Error()))).
				WithHint("check the URL and the credential; the server must speak MCP Streamable HTTP")
		}

		raw, _ := json.Marshal(res)

		return summarise(raw), nil
	}

	body := map[string]any{"endpoint": d.endpoint, "transport": d.transport}
	if d.hdrValue != "" {
		body["authHeaderName"], body["authHeaderValue"] = d.hdrName, d.hdrValue
	}

	if d.oauth.set() {
		oa := map[string]any{"clientId": d.oauth.clientID, "clientSecret": d.oauth.secret, "tokenUrl": d.oauth.tokenURL}
		if d.oauth.scope != "" {
			oa["scope"] = d.oauth.scope
		}

		body["oauth"] = oa
	}

	raw, err := f.AI().DiscoverMCPServer(body)
	if err != nil {
		return discovered{}, discoverHint(err, d.endpoint)
	}

	return summarise(raw), nil
}

func newTestConnectionCmd(f *factory.Factory) *cobra.Command {
	var (
		opts                    aicmd.ConfirmOpts
		source, server, hdrName string
		hdrStdin                bool
	)

	cmd := &cobra.Command{
		Use:   "test-connection",
		Short: "Test the connection to an MCP server",
		Long: "Ask the control plane to discover an imported MCP server (--server, or the server of --source) with " +
			"its stored endpoint and either its stored credential or a new header credential read from stdin " +
			"(--auth-header-stdin). The stored credential is used by naming its header (or OAuth client) and leaving " +
			"the secret empty, so it never leaves the control plane; a server stored without one is tested without " +
			"one. Nothing is saved. It is an outbound call from the control plane, so it is not read-only.",
		Example: `  gctl ai mcp-server test-connection --server 7b2f467a-0000-4000-8000-000000000001 -o json
  echo "$NEW_TOKEN" | gctl ai mcp-server test-connection --source 7b2f…-source-id --auth-header-stdin --dry-run`,
		Args: aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if source == "" && server == "" {
				return clierr.Usage("--server or --source is required")
			}

			src, srv, err := testTarget(f, server, source)
			if err != nil {
				return err
			}

			ext, _ := srv["extensions"].(map[string]any)
			body, note := storedCredentialBody(ext)

			if hdrStdin {
				v, err := mcpcli.ReadStdinSecret(f, "auth-header-stdin")
				if err != nil {
					return err
				}

				if !c.Flags().Changed("auth-header-name") && mcpcli.Str(ext, "authHeaderName") != "" {
					hdrName = mcpcli.Str(ext, "authHeaderName")
				}

				body = map[string]any{"authHeaderName": hdrName, "authHeaderValue": v}
				note = "credential: a new header credential (" + hdrName + ") read from stdin; it is not saved"
			}

			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, ID: src,
				Items: []aicmd.PlanItem{{Action: "test", Method: "POST", Path: aim("catalog", "sources", src, "imports", "mcp-server", "_test-connection"),
					ID: src, Description: "outbound discovery from the control plane to " + mcpcli.Host(mcpcli.Str(ext, "endpoint")) +
						"; nothing is stored", BodyDigest: aicmd.BodyDigest(body)}},
				Notes: []string{"upstream endpoint: " + mcpcli.Endpoint(mcpcli.Str(ext, "endpoint")), note}}

			return w.Run(func() (aicmd.Action, error) {
				raw, err := f.AI().TestMCPServerConnection(src, body)
				if err != nil {
					return aicmd.Action{}, err
				}

				d := summarise(raw)

				return aicmd.Action{ID: src, Status: "reachable", Fields: map[string]any{
					"server": mcpcli.Str(srv, "id"), "tools": d.tools, "prompts": d.prompts, "resources": d.resources}}, nil
			})
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	cmd.Flags().StringVar(&server, "server", "", "Catalog MCP server id (its source is tested)")
	cmd.Flags().StringVar(&source, "source", "", "Catalog source id of the imported server")
	cmd.Flags().StringVar(&hdrName, "auth-header-name", "Authorization", "Header of the new credential (default: the stored header, else Authorization)")
	cmd.Flags().BoolVar(&hdrStdin, "auth-header-stdin", false, "Read a new header credential from stdin")
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// testTarget resolves the source and the catalog server of a
// test-connection: --server names the server (its sourceId is the source);
// --source alone is matched against the servers' sourceId (the list has no
// source filter). Both must agree when both are given.
func testTarget(f *factory.Factory, server, source string) (string, map[string]any, error) {
	if server != "" {
		_, srv, err := getServer(f, server)
		if err != nil {
			return "", nil, err
		}

		src := mcpcli.Str(srv, "sourceId")
		if source != "" && source != src {
			return "", nil, clierr.Usage("--source %s is not the source of catalog server %s", aicmd.Cell(source), aicmd.Cell(server))
		}

		return src, srv, nil
	}

	page, err := f.AI().ListMCPServers(gamma.ListOpts{All: true})
	if err != nil {
		return "", nil, err
	}

	for _, raw := range page.Items {
		if srv := mcpcli.Object(raw); mcpcli.Str(srv, "sourceId") == source {
			return source, srv, nil
		}
	}

	return "", nil, clierr.NotFound("no catalog MCP server was imported for source %s", aicmd.Cell(source)).
		WithHint("pass --server <id> ('gctl ai mcp-server list'); test-connection works on imported (mcp.server) sources")
}

// storedCredentialBody is the test-connection request that reuses the
// stored credential: AIM 4.14.3 sends the stored header value only when the
// request names the header (an empty body tests without any credential,
// spike 9013794b), and the stored OAuth client secret when the client id and
// token URL are named. The secret itself is never read or sent by gctl.
func storedCredentialBody(ext map[string]any) (map[string]any, string) {
	body := map[string]any{}
	if t := mcpcli.Str(ext, "authType"); t != "" {
		body["authType"] = t
	}

	switch {
	case mcpcli.Str(ext, "authHeaderName") != "":
		body["authHeaderName"] = mcpcli.Str(ext, "authHeaderName")

		return body, "credential: the stored header credential (" + mcpcli.Str(ext, "authHeaderName") + ")"
	case mcpcli.Str(ext, "oauthClientId") != "":
		for _, k := range []string{"oauthClientId", "oauthTokenUrl", "oauthScope"} {
			if v := mcpcli.Str(ext, k); v != "" {
				body[k] = v
			}
		}

		return body, "credential: the stored OAuth client (" + mcpcli.Str(ext, "oauthClientId") + ")"
	default:
		return body, "credential: none stored; the server is contacted without one"
	}
}

// childCounts counts the tools, prompts and resources of a server.
func childCounts(f *factory.Factory, id string) (map[string]any, error) {
	counts := map[string]any{}

	for _, k := range []gamma.MCPChildKind{gamma.MCPTools, gamma.MCPPrompts, gamma.MCPResources} {
		p, err := f.AI().ListMCPServerChildren(id, k, gamma.ListOpts{Page: 1, PerPage: 1})
		if err != nil {
			return nil, err
		}

		counts[string(k)] = p.TotalCount
	}

	return counts, nil
}

// resyncNotes say what a resync replaces (spike WP3-COMPL-11: tools added
// here are deleted, local edits are overwritten, upstream tools keep their
// ids).
func resyncNotes(counts map[string]any) []string {
	return []string{
		fmt.Sprintf("replaces the server's %v tool(s), %v prompt(s) and %v resource(s) with what the upstream reports now",
			counts["tools"], counts["prompts"], counts["resources"]),
		"tools, prompts and resources added or edited here are lost; a studio that serves a removed tool loses it",
	}
}

func newResyncCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "resync <id>",
		Short: "Re-synchronise a catalog MCP server from its upstream",
		Long: "Re-discover an imported MCP server with its stored connection and credential, and replace its tools, " +
			"prompts and resources with what it reports now. The control plane contacts the server. Dangerous: " +
			"tools, prompts and resources added or edited here (tool add, tool update) are deleted or overwritten, " +
			"and a studio that serves a removed tool loses it. The plan counts what the server holds now; the result " +
			"is read back (the server's tool count must equal the reported one).",
		Example: `  gctl ai mcp-server resync 7b2f467a-0000-4000-8000-000000000001 --dry-run -o json`,
		Args:    aicmd.ExactArgs("id"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]

			data, srv, err := getServer(f, id)
			if err != nil {
				return err
			}

			counts, err := childCounts(f, id)
			if err != nil {
				return err
			}

			src := mcpcli.Str(srv, "sourceId")

			w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, ID: id, Notes: resyncNotes(counts),
				Items: []aicmd.PlanItem{{Action: "resync", Method: "POST", Path: aim("catalog", "sources", src, "imports", "mcp-server", "resync"),
					ID: id, BeforeDigest: aicmd.BeforeDigest(data), Description: "replace tools, prompts and resources with what the server reports"}}}

			return w.Run(func() (aicmd.Action, error) {
				raw, err := f.AI().ResyncMCPServerSource(src)
				if err != nil {
					return aicmd.Action{}, err
				}

				r := mcpcli.Object(raw)

				after, err := childCounts(f, id)
				if err != nil {
					return aicmd.Action{}, err
				}

				if after["tools"] != mcpcli.Int(r, "toolCount") {
					return aicmd.Action{}, mcpcli.ReadbackMismatch("the server lists %v tool(s), the resync reported %d",
						after["tools"], mcpcli.Int(r, "toolCount"))
				}

				return serverAction(f, id, "resynced", map[string]any{
					"toolCount": mcpcli.Int(r, "toolCount"), "promptCount": mcpcli.Int(r, "promptCount"), "resourceCount": mcpcli.Int(r, "resourceCount"),
					"before": counts})
			})
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// mergeInto overlays the keys of patch onto a copy of base, one level deep
// for objects (definition, extensions, metadata).
func mergeInto(base, patch map[string]any, keys ...string) map[string]any {
	out := map[string]any{}

	for _, k := range keys {
		b, _ := base[k].(map[string]any)
		p, pok := patch[k].(map[string]any)

		if b == nil && !pok {
			continue
		}

		m := map[string]any{}
		for kk, v := range b {
			m[kk] = v
		}

		for kk, v := range p {
			m[kk] = v
		}

		out[k] = m
	}

	return out
}

// updateTier escalates a catalog server update to dangerous when it sets a
// credential or repoints the server (07 T4, review SEC-WP3-07), and shows
// the endpoint host and transport before and after.
func updateTier(cur, merged, patch map[string]any) (string, []string) {
	oldEP, newEP := mcpcli.Str(cur, "extensions", "endpoint"), mcpcli.Str(merged, "extensions", "endpoint")
	oldTr, newTr := mcpcli.Str(cur, "extensions", "transport"), mcpcli.Str(merged, "extensions", "transport")

	notes := []string{
		mcpcli.Transition("upstream endpoint", mcpcli.Endpoint(oldEP), mcpcli.Endpoint(newEP)),
		mcpcli.Transition("transport", orNone(oldTr), orNone(newTr)),
	}

	var why []string

	if mcpcli.HasSecretKey(patch) {
		why = append(why, "the file sets a credential")
	}

	if oldEP != newEP || oldTr != newTr {
		why = append(why, "the endpoint or transport changes")
	}

	if len(why) == 0 {
		return cmdmeta.TierWrite, notes
	}

	return cmdmeta.TierDangerous, append(notes, "escalated to dangerous: "+strings.Join(why, " and "))
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}

	return s
}

// runUpdate is `mcp-server update`: GET, merge, mask check, PUT.
func runUpdate(f *factory.Factory, c *cobra.Command, opts aicmd.ConfirmOpts, id, file string) error {
	doc, err := mcpcli.ReadDocument(file)
	if err != nil {
		return err
	}

	if err = mcpcli.RejectMasked(doc, "update file"); err != nil {
		return err
	}

	data, srv, err := getServer(f, id)
	if err != nil {
		return err
	}

	patch := mcpcli.Object(doc)
	merged := mergeInto(srv, patch, "definition", "extensions", "metadata")
	merged["sourceId"] = mcpcli.Str(srv, "sourceId")

	if e := mcpcli.Str(srv, "entityId"); e != "" {
		merged["entityId"] = e
	}

	if masked := mcpcli.MaskedPaths(merged); len(masked) > 0 {
		return clierr.Usage("the server holds a stored credential (%s) that reads back masked", strings.Join(masked, ", ")).
			WithHint("put the credential in the file too, so the update does not overwrite it with the mask")
	}

	before := mergeInto(srv, map[string]any{}, "definition", "extensions", "metadata")
	unchanged := !mcpcli.Changed(before["definition"], merged["definition"]) &&
		!mcpcli.Changed(before["extensions"], merged["extensions"]) && !mcpcli.Changed(before["metadata"], merged["metadata"])

	if err = checkServerUpdate(f, id, srv, merged); err != nil {
		return err
	}

	tier, notes := updateTier(srv, merged, patch)
	notes = append(notes, renameNotes(srv, merged)...)

	w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, ID: id, Unchanged: unchanged, Tier: tier, Notes: notes,
		Items: []aicmd.PlanItem{{Action: "update", Method: "PUT", Path: aim("catalog", "mcp-servers", id), Kind: "CatalogMcpServer",
			ID: id, BeforeDigest: aicmd.BeforeDigest(data), BodyDigest: aicmd.BodyDigest(merged)}}}

	return w.Run(func() (aicmd.Action, error) {
		if _, err := f.AI().UpdateMCPServer(id, merged); err != nil {
			return aicmd.Action{}, err
		}

		_, after, err := getServer(f, id)
		if err != nil {
			return aicmd.Action{}, err
		}

		if mcpcli.Changed(mergeInto(after, map[string]any{}, "definition")["definition"], merged["definition"]) {
			return aicmd.Action{}, mcpcli.ReadbackMismatch("the definition does not show the change")
		}

		if err := sectionsReadBack(patch, after); err != nil {
			return aicmd.Action{}, err
		}

		return serverAction(f, id, "updated", nil)
	})
}

func newUpdateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		file string
	)

	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update a catalog MCP server",
		Long: "Update a catalog MCP server: the file's definition, extensions and metadata keys are laid over the " +
			"current ones (GET, merge, PUT). A stored credential reads back masked, so a server that has one must get " +
			"it again in the file (exit 2 otherwise). A file that changes nothing sends no request. Setting a " +
			"credential or changing the endpoint or transport is dangerous (confirm with a token): the plan shows " +
			"the endpoint host before and after. A transport other than http or sse is refused (exit 2) and a name " +
			"another catalog server answers to is refused (exit 6), before any write; a rename keeps the entityId. " +
			"Every extensions and metadata key of the file must read back as sent (exit 6 otherwise: AIM drops a key " +
			"it does not know).",
		Example: `  gctl ai mcp-server update 7b2f467a-0000-4000-8000-000000000001 -f patch.json --dry-run -o json`,
		Args:    aicmd.ExactArgs("id"),
		RunE:    func(c *cobra.Command, args []string) error { return runUpdate(f, c, opts, args[0], file) },
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	mcpcli.AddFileFlag(cmd, &file, "Patch document {definition?, extensions?, metadata?} (JSON or YAML)")
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func newImportEntryCmd(f *factory.Factory) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		file string
	)

	cmd := &cobra.Command{
		Use:   "import-entry",
		Short: "Import a catalog MCP server entry from a file",
		Long: "Store an MCP server with its tools, prompts and resources from an entry file (the 'mcp-server export' " +
			"format), without contacting the server. A new entry gets its own catalog source. An entry whose entityId " +
			"(or, without one, whose name) matches a server stored from an entry REPLACES that server: its tools, " +
			"prompts and resources become the entry's, and those added or edited here are lost, so that is dangerous " +
			"(confirm with a token); when the server already holds the entry nothing is sent (status unchanged). An " +
			"entry that matches a server of another source (an imported or hand-made server) is refused (exit 6). For " +
			"a Streamable HTTP entry the server checks the lists first (_parse, nothing stored) and the plan shows the " +
			"warnings count.",
		Example: `  gctl ai mcp-server import-entry -f server.json --dry-run -o json`,
		Args:    aicmd.NoArgs,
		RunE:    func(c *cobra.Command, _ []string) error { return runImportEntry(f, c, opts, file) },
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	mcpcli.AddFileFlag(cmd, &file, "Entry file (JSON or YAML)")
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunServer)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func runImportEntry(f *factory.Factory, c *cobra.Command, opts aicmd.ConfirmOpts, file string) error {
	entry, err := mcpcli.ReadDocument(file)
	if err != nil {
		return err
	}

	if err = mcpcli.RejectMasked(entry, "entry"); err != nil {
		return err
	}

	e := mcpcli.Object(entry)

	target, err := entryTarget(f, e)
	if err != nil {
		return err
	}

	w := &mcpcli.Write{F: f, Cmd: c, Opts: opts, Notes: []string{},
		Items: []aicmd.PlanItem{{Action: "create", Method: "POST", Path: aim("catalog", "mcp-servers", "_import"), Kind: "CatalogMcpServer",
			Description: "store " + mcpcli.Str(e, "definition", "serverInfo", "name"), BodyDigest: aicmd.BodyDigest(entry)}}}

	if target != nil {
		if err = entryReplacePlan(f, w, target, e); err != nil {
			return err
		}
	}

	if !w.Unchanged && mcpcli.Str(e, "extensions", "transport") == "http" {
		note, err := parseNote(f, e)
		if err != nil {
			return err
		}

		w.Notes = append(w.Notes, note)
	}

	return w.Run(func() (aicmd.Action, error) { return importEntry(f, entry, e, target) })
}

// parseNote has the server check a Streamable HTTP entry (_parse, nothing
// stored) and returns the plan note with its warnings count.
func parseNote(f *factory.Factory, e map[string]any) (string, error) {
	parsed, err := f.AI().ParseMCPServerEntry(parseBody(e))
	if err != nil {
		return "", err
	}

	var p struct {
		Warnings []json.RawMessage `json:"warnings"`
	}

	_ = json.Unmarshal(parsed, &p)

	return fmt.Sprintf("checked by the server: %d warning(s)", len(p.Warnings)), nil
}

// importEntry posts the entry and reads the server back: a replacement must
// answer the server it replaces, and the export must list the entry's
// tools, prompts and resources.
func importEntry(f *factory.Factory, entry json.RawMessage, e, target map[string]any) (aicmd.Action, error) {
	raw, err := f.AI().ImportMCPServerEntry(entry)
	if err != nil {
		return aicmd.Action{}, duplicateNameError(err)
	}

	r := mcpcli.Object(raw)
	server, _ := r["server"].(map[string]any)
	id := mcpcli.Str(server, "id")

	status := "updated"
	if mcpcli.Bool(r, "created") {
		status = "imported"
	}

	if target != nil && id != mcpcli.Str(target, "id") {
		return aicmd.Action{}, mcpcli.ReadbackMismatch("the import answered server %s, not the server it replaces", aicmd.Cell(id))
	}

	if target == nil && !mcpcli.Bool(r, "created") {
		return aicmd.Action{}, mcpcli.ReadbackMismatch("the import replaced catalog MCP server %s, which the plan did not name "+
			"(it was planned as a new server)", aicmd.Cell(id))
	}

	if id != "" {
		if err := entryReadBack(f, id, e); err != nil {
			return aicmd.Action{}, err
		}
	}

	return serverAction(f, id, status, map[string]any{
		"toolCount": mcpcli.Int(r, "toolCount"), "promptCount": mcpcli.Int(r, "promptCount"), "resourceCount": mcpcli.Int(r, "resourceCount")})
}

// entryReplacePlan turns the write into the replacement of an existing
// server: refused for a server of another source, unchanged when the server
// already holds the entry, otherwise dangerous with the counts it replaces.
func entryReplacePlan(f *factory.Factory, w *mcpcli.Write, target, e map[string]any) error {
	if err := foreignTarget(target); err != nil {
		return err
	}

	id := mcpcli.Str(target, "id")
	w.ID = id
	w.Items[0].Action, w.Items[0].ID = "update", id

	raw, err := f.AI().ExportMCPServer(id)
	if err != nil {
		return err
	}

	if entryHeld(e, mcpcli.Object(raw)) {
		w.Unchanged = true

		return nil
	}

	counts, err := childCounts(f, id)
	if err != nil {
		return err
	}

	w.Tier = cmdmeta.TierDangerous
	w.Items[0].BeforeDigest = aicmd.BeforeDigest(raw)
	w.Notes = append(w.Notes, entryReplaceNotes(target, e, counts)...)

	return nil
}

// parseBody turns an entry into the _parse request.
func parseBody(e map[string]any) map[string]any {
	ext, _ := e["extensions"].(map[string]any)

	body := map[string]any{
		"name": mcpcli.Str(e, "definition", "serverInfo", "name"), "version": mcpcli.Str(e, "definition", "serverInfo", "version"),
		"endpoint": mcpcli.Str(ext, "endpoint"), "transport": "http",
		"tools": map[string]any{"tools": orEmpty(e["tools"])},
	}

	if pv, ok := ext["protocolVersions"]; ok {
		body["protocolVersions"] = pv
	}

	if p, ok := e["prompts"]; ok {
		body["prompts"] = map[string]any{"prompts": orEmpty(p)}
	}

	if r, ok := e["resources"]; ok {
		body["resources"] = map[string]any{"resources": orEmpty(r)}
	}

	return body
}

func orEmpty(v any) any {
	if v == nil {
		return []any{}
	}

	return v
}
