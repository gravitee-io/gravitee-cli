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

package authz

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/redact"
)

var (
	scimAuthTypes = []string{"BEARER", "BASIC", "HEADER", "OAUTH2_CLIENT_CREDENTIALS"}
	scimScopes    = []string{"USERS", "GROUPS", "BOTH"}
	scimStatuses  = []string{"RUNNING", "SUCCESS", "FAILED", "TIMEOUT", "CANCELED"}
)

// pollInterval is the wait between status reads of --wait.
var pollInterval = 2 * time.Second

func newScimGroup(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("scim", "Manage SCIM principal sync")
	aicmd.ROHelp(cmd, "Browse SCIM principal sync", "")

	conn := aicmd.GroupCmd("connection", "Manage SCIM connections", "connections")
	aicmd.ROHelp(conn, "Browse SCIM connections", "")
	conn.AddCommand(newScimConnListCmd(f), newScimConnGetCmd(f), newScimConnCapabilitiesCmd(f), newScimConnLimitsCmd(f),
		newScimConnCreateCmd(f), newScimConnUpdateCmd(f), newScimConnDeleteCmd(f), newScimConnTestCmd(f), newScimConnDiscoverCmd(f))

	sync := aicmd.GroupCmd("sync", "Run SCIM syncs")
	aicmd.ROHelp(sync, "Show the SCIM sync status", "")
	sync.AddCommand(newScimSyncStatusCmd(f), newScimSyncStartCmd(f), newScimSyncCancelCmd(f), newScimSyncPurgeCmd(f))

	run := aicmd.GroupCmd("run", "Browse SCIM sync runs", "runs")
	run.AddCommand(newScimRunListCmd(f), newScimRunGetCmd(f))

	cmd.AddCommand(conn, sync, run)

	return cmd
}

var scimConnColumns = []aicmd.Column{
	col("name", "name"), col("slug", "slug"), col("base-url", "baseUrl"), col("auth", "authType"), col("enabled", "enabled"),
	col("scope", "scope"), col("id", "id"),
}

func newScimConnListCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List SCIM connections",
		Long:    "List the SCIM directory connections (their tokens are never returned).",
		Example: "  gctl ai authz scim connection list\n  gctl ai authz scim connection list -o json",
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			page, err := f.AI().ListScimConnections()
			if err != nil {
				return err
			}

			return printPage(f, page, "id", scimConnColumns)
		},
	}

	return read(cmd)
}

func newScimConnGetCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "get <id>",
		Short:   "Show a SCIM connection",
		Long:    "Show a SCIM connection (redacted; the server never returns its token).",
		Example: "  gctl ai authz scim connection get 1129e3dd-8555-4fb9-a892-0944de21ac43 -o json",
		Args:    aicmd.ExactArgs("id"),
		RunE: func(_ *cobra.Command, args []string) error {
			raw, err := f.AI().GetScimConnection(args[0])
			if err != nil {
				return err
			}

			return printDoc(f, raw, "id")
		},
	}

	return read(cmd)
}

func newScimConnCapabilitiesCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "capabilities <id>",
		Short:   "Show the capabilities of a SCIM connection",
		Long:    "Show what the connection's directory said it supports, as stored by the last discovery.",
		Example: "  gctl ai authz scim connection capabilities 1129e3dd-8555-4fb9-a892-0944de21ac43 -o json",
		Args:    aicmd.ExactArgs("id"),
		RunE: func(_ *cobra.Command, args []string) error {
			raw, err := f.AI().ScimConnectionCapabilities(args[0])
			if err != nil {
				return err
			}

			return printDoc(f, raw, "")
		},
	}

	return read(cmd)
}

func newScimConnLimitsCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "limits",
		Short:   "Show the SCIM connection limits",
		Long:    "Show the installation's SCIM limits (the highest sync limit a connection may ask for).",
		Example: "  gctl ai authz scim connection limits -o json",
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			raw, err := f.AI().ScimConnectionLimits()
			if err != nil {
				return err
			}

			return printDoc(f, raw, "")
		},
	}

	return read(cmd)
}

// Terminal hooks of readTokenStdin (replaced in tests).
var (
	stdinTerminal = func(r io.Reader) (int, bool) {
		fh, ok := r.(*os.File)
		if !ok {
			return 0, false
		}

		fd := int(fh.Fd()) //nolint:gosec // a file descriptor always fits in int

		return fd, term.IsTerminal(fd)
	}
	readPassword = term.ReadPassword
)

// readTokenStdin reads a secret from stdin (one line, trimmed) and
// registers it as a known secret before any request (07 P1b-5, SEC-03). On
// a terminal it prompts on stderr and reads without echo, so a typed token
// never reaches the screen or the scrollback.
func readTokenStdin(f *factory.Factory) (string, error) {
	var (
		line string
		err  error
	)

	if fd, tty := stdinTerminal(f.IOStreams.In); tty {
		_, _ = fmt.Fprint(f.IOStreams.Err, "SCIM token (input hidden): ")

		var b []byte

		b, err = readPassword(fd)
		_, _ = fmt.Fprintln(f.IOStreams.Err)
		line = string(b)
	} else {
		line, err = bufio.NewReader(io.LimitReader(f.IOStreams.In, 64<<10)).ReadString('\n')
	}

	if err != nil && !errors.Is(err, io.EOF) {
		return "", clierr.Usage("cannot read the token from stdin").WithCause(err)
	}

	token := strings.TrimSpace(line)
	if token == "" {
		return "", clierr.Usage("--token-stdin: stdin is empty").WithHint("pipe the token in, for example: printf '%s' \"$TOKEN\" | gctl …")
	}

	aicmd.RegisterSecret(token)

	return token, nil
}

// checkBaseURL refuses a SCIM base URL that is not an absolute http(s) URL,
// or that carries userinfo: a credential in a URL would sit on the command
// line and in the plan (secrets come from stdin or a -f token, P1b-5).
func checkBaseURL(raw string) error {
	if raw == "" {
		return nil
	}

	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return clierr.Usage("invalid SCIM base URL: want an absolute http(s) URL")
	}

	if u.User != nil {
		return clierr.Usage("the SCIM base URL carries credentials (user:password@): they would be stored and printed in clear").
			WithHint("drop them from the URL and pass the secret with --token-stdin (or token in a -f file)")
	}

	return nil
}

// sameBaseURL compares two base URLs, ignoring a trailing slash.
func sameBaseURL(a, b string) bool {
	return strings.TrimRight(a, "/") == strings.TrimRight(b, "/")
}

// scimEscalations lists why a connection update is dangerous (07 §2 T2/T4):
// the stored token would follow a new base URL or auth type, a control that
// deprovisions departed users is turned off, or principal identities are
// re-mapped.
func scimEscalations(cur, patch map[string]any, changed []string, newToken bool) []string {
	var out []string

	has := func(k string) bool {
		for _, c := range changed {
			if c == k {
				return true
			}
		}

		return false
	}

	if !newToken && (has("baseUrl") || has("authType")) {
		out = append(out, "the base URL or auth type changes while the stored token is kept: the server sends it to the new target")
	}

	for _, k := range []string{"enabled", "deactivateAbsent"} {
		if was, _ := cur[k].(bool); was && patch[k] == false {
			out = append(out, k+" turns off: departed users are no longer deprovisioned")
		}
	}

	if has("identifierAttributePath") || has("attributeMapping") {
		out = append(out, "the identity mapping changes: synced principals are re-keyed or re-attributed")
	}

	return out
}

// scimConnInput holds the flags of create and update.
type scimConnInput struct {
	file, name, slug, baseURL, authType, scope, enabled string
	tokenStdin                                          bool
}

func (in *scimConnInput) flags(cmd *cobra.Command, create bool) {
	cmd.Flags().StringVarP(&in.file, "file", "f", "", "JSON body (the authz CreateScimConnectionRequest fields)")
	cmd.Flags().StringVar(&in.name, "name", "", "Connection name")
	cmd.Flags().StringVar(&in.baseURL, "base-url", "", "SCIM base URL, for example https://directory.example.com/scim/v2")
	cmd.Flags().StringVar(&in.authType, "auth-type", "", "BEARER, BASIC, HEADER or OAUTH2_CLIENT_CREDENTIALS")
	cmd.Flags().StringVar(&in.scope, "scope", "", "What to sync: USERS, GROUPS or BOTH")
	cmd.Flags().StringVar(&in.enabled, "enabled", "", "Run the scheduled sync (true) or not (false)")
	cmd.Flags().BoolVar(&in.tokenStdin, "token-stdin", false, "Read the directory token from stdin (never pass it as a flag)")

	if create {
		cmd.Flags().StringVar(&in.slug, "slug", "", "Slug (fixed at creation; principals get the source scim.<slug>)")
	}

	cmdmeta.FlagEnum(cmd, "auth-type", scimAuthTypes...)
	cmdmeta.FlagEnum(cmd, "scope", scimScopes...)
}

// body merges -f and the flags. The token (from stdin) is returned apart.
func (in *scimConnInput) body(f *factory.Factory, cmd *cobra.Command) (map[string]any, string, error) {
	body := map[string]any{}

	if in.file != "" {
		m, err := readJSONObject(f, in.file)
		if err != nil {
			return nil, "", err
		}

		body = m
	}

	for flag, key := range map[string]string{"name": "name", "slug": "slug", "base-url": "baseUrl"} {
		if fl := cmd.Flags().Lookup(flag); fl != nil && fl.Changed {
			body[key] = fl.Value.String()
		}
	}

	if cmd.Flags().Changed("auth-type") {
		v, err := enumFlag("auth-type", in.authType, scimAuthTypes...)
		if err != nil {
			return nil, "", err
		}

		body["authType"] = v
	}

	if cmd.Flags().Changed("scope") {
		v, err := enumFlag("scope", in.scope, scimScopes...)
		if err != nil {
			return nil, "", err
		}

		body["scope"] = v
	}

	if in.enabled != "" {
		b, err := parseActive(in.enabled)
		if err != nil {
			return nil, "", clierr.Usage("invalid --enabled %q: want true or false", clierr.Sanitize(in.enabled))
		}

		body["enabled"] = *b
	}

	if err := checkBaseURL(str(body, "baseUrl")); err != nil {
		return nil, "", err
	}

	token, _ := body["token"].(string)
	delete(body, "token")

	if in.tokenStdin {
		t, err := readTokenStdin(f)
		if err != nil {
			return nil, "", err
		}

		token = t
	}

	return body, token, nil
}

func newScimConnCreateCmd(f *factory.Factory) *cobra.Command {
	var (
		in   scimConnInput
		opts aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a SCIM connection",
		Long: "Create a SCIM directory connection. The token is read from stdin (--token-stdin) or a -f file, never " +
			"from a flag, and never printed. The server probes the directory when the connection is created. A " +
			"connection with the same name or slug exits 6.",
		Example: `  printf '%s' "$SCIM_TOKEN" | gctl ai authz scim connection create --name corp-dir --slug corp-dir --base-url https://directory.example.com/scim/v2 --token-stdin --enabled=false
  gctl ai authz scim connection create -f connection.json --dry-run -o json`,
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			body, token, err := in.body(f, cmd)
			if err != nil {
				return err
			}

			name, slug, baseURL := str(body, "name"), str(body, "slug"), str(body, "baseUrl")
			if name == "" || slug == "" || baseURL == "" || token == "" {
				return clierr.Usage("a SCIM connection needs a name, a slug, a base URL and a token").
					WithHint("pass --name, --slug, --base-url and --token-stdin, or -f <connection.json>")
			}

			if dup, ierr := scimConnByNameOrSlug(f, name, slug); ierr != nil {
				return ierr
			} else if dup != nil {
				return clierr.Conflict("a SCIM connection named %q or with slug %q exists already",
					clierr.Sanitize(name), clierr.Sanitize(slug)).WithDetails(map[string]any{"id": str(dup, "id")})
			}

			plan := newPlan(f, cmd, cmdmeta.TierWrite).Add(aicmd.PlanItem{Action: "create", Method: http.MethodPost,
				Path: planPath("scim", "connections"), Kind: "ScimConnection", ID: name, Description: redact.String(baseURL),
				BodyDigest: aicmd.BodyDigest(body)})
			plan.Note("the token is sent but never printed; the server probes the directory on create")

			if ok, ierr := aicmd.Confirm(f, opts, plan); !ok {
				return ierr
			}

			send := map[string]any{}
			for k, v := range body {
				send[k] = v
			}

			send["token"] = token

			raw, _ := json.Marshal(send)

			created, err := f.AI().CreateScimConnection(raw)
			if err != nil {
				return err
			}

			return scimConnReadBack(f, str(object(created), "id"), "created", body)
		},
	}

	in.flags(cmd, true)

	cmdmeta.SecurityRelevant(cmd)

	return write(cmd, &opts, cmdmeta.TierWrite)
}

func scimConnByNameOrSlug(f *factory.Factory, name, slug string) (map[string]any, error) {
	page, err := f.AI().ListScimConnections()
	if err != nil {
		return nil, err
	}

	for _, raw := range page.Items {
		if m := object(raw); str(m, "name") == name || (slug != "" && str(m, "slug") == slug) {
			return m, nil
		}
	}

	return nil, nil
}

// scimConnReadBack reads a connection after a write and checks the plain
// (non-secret) fields that were sent.
func scimConnReadBack(f *factory.Factory, id, status string, want map[string]any) error {
	raw, err := f.AI().GetScimConnection(id)
	if err != nil {
		return err
	}

	obs := object(raw)

	for _, k := range []string{"name", "slug", "baseUrl", "authType", "scope", "enabled", "syncLimit"} {
		if w, ok := want[k]; ok && fmt.Sprint(w) != fmt.Sprint(obs[k]) {
			return readBackMismatch("scim connection "+k, fmt.Sprint(w), fmt.Sprint(obs[k]))
		}
	}

	return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: status, Target: targetPtr(f), Fields: map[string]any{
		"name": str(obs, "name"), "slug": str(obs, "slug"), "source": str(obs, "source"), "enabled": obs["enabled"],
	}})
}

func newScimConnUpdateCmd(f *factory.Factory) *cobra.Command {
	var (
		in   scimConnInput
		opts aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update a SCIM connection",
		Long: "Change a SCIM connection (read, merge on the stored values, then PUT). Without --token-stdin (or a " +
			"token in -f) the stored token is kept. The slug is fixed at creation. Nothing is sent when nothing changes. " +
			"The update is dangerous when the stored token would follow a new base URL or auth type, when enabled or " +
			"deactivateAbsent turns off, or when identifierAttributePath or attributeMapping changes. A base URL " +
			"with user:password@ is refused.",
		Example: `  gctl ai authz scim connection update 1129e3dd-8555-4fb9-a892-0944de21ac43 --enabled=false
  printf '%s' "$SCIM_TOKEN" | gctl ai authz scim connection update 1129e3dd-8555-4fb9-a892-0944de21ac43 --token-stdin --dry-run -o json`,
		Args: aicmd.ExactArgs("id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runScimConnUpdate(f, cmd, args, in, opts)
		},
	}

	in.flags(cmd, false)

	cmdmeta.SecurityRelevant(cmd)

	return write(cmd, &opts, cmdmeta.TierDangerous)
}

func newScimConnDeleteCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a SCIM connection",
		Long:  "Delete a SCIM connection and its stored token. A missing connection exits 5.",
		Example: `  gctl ai authz scim connection delete 1129e3dd-8555-4fb9-a892-0944de21ac43 --dry-run -o json
  gctl ai authz scim connection delete 1129e3dd-8555-4fb9-a892-0944de21ac43 --confirm <token>`,
		Args: aicmd.ExactArgs("id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]

			before, err := f.AI().GetScimConnection(id)
			if err != nil {
				return err
			}

			cur := object(before)
			plan := newPlan(f, cmd, cmdmeta.TierDangerous).Add(aicmd.PlanItem{Action: "delete", Method: http.MethodDelete,
				Path: planPath("scim", "connections", "="+id), Kind: "ScimConnection", ID: id, Description: str(cur, "name"),
				BeforeDigest: aicmd.BeforeDigest(before)})
			plan.Note("principals it synced keep the source " + str(cur, "source") + "; 'scim sync purge' removes them")

			if ok, err := aicmd.Confirm(f, opts, plan); !ok {
				return err
			}

			if err := f.AI().DeleteScimConnection(id); err != nil {
				return err
			}

			return expectGone(f, id, func() error { _, err := f.AI().GetScimConnection(id); return err }, map[string]any{"name": str(cur, "name")})
		},
	}

	return dangerous(cmd, &opts)
}

func newScimConnTestCmd(f *factory.Factory) *cobra.Command {
	var (
		file, baseURL, connID string
		tokenStdin            bool
		opts                  aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "test",
		Short: "Test a SCIM connection without saving it",
		Long: "Probe a SCIM directory: is it reachable, is the token accepted, how many resources does it hold. " +
			"The call goes out from the server, so it is a write-tier command; it stores nothing, except that " +
			"--connection-id probes the connection's stored base URL with its stored token (another --base-url is " +
			"refused) and also stores what the directory supports on that connection; that stored view is read " +
			"back and printed under storedCapabilities.",
		Example: `  printf '%s' "$SCIM_TOKEN" | gctl ai authz scim connection test --base-url https://directory.example.com/scim/v2 --token-stdin
  gctl ai authz scim connection test --connection-id 1129e3dd-8555-4fb9-a892-0944de21ac43 -o json`,
		Args: aicmd.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runScimConnTest(f, cmd, file, baseURL, connID, tokenStdin, opts)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "JSON body (the authz ScimConnectionTestRequest fields)")
	cmd.Flags().StringVar(&baseURL, "base-url", "", "SCIM base URL to probe (no user:password@)")
	cmd.Flags().StringVar(&connID, "connection-id", "", "Probe this connection's stored base URL with its stored token")
	cmd.Flags().BoolVar(&tokenStdin, "token-stdin", false, "Read the directory token from stdin")

	cmdmeta.SecurityRelevant(cmd)

	return write(cmd, &opts, cmdmeta.TierWrite)
}

func newScimConnDiscoverCmd(f *factory.Factory) *cobra.Command {
	var (
		baseURL string
		opts    aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "discover [<id>]",
		Short: "Discover the capabilities of a SCIM server",
		Long: "Ask a SCIM directory what it supports. With <id> the stored connection is probed, its stored " +
			"capabilities are refreshed and read back (a missing connection exits 5); with --base-url a draft URL " +
			"is probed and nothing is stored. The call goes out from the server, so it is a write-tier command.",
		Example: `  gctl ai authz scim connection discover --base-url https://directory.example.com/scim/v2
  gctl ai authz scim connection discover 1129e3dd-8555-4fb9-a892-0944de21ac43 -o json`,
		Args: aicmd.MaximumArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			plan := newPlan(f, cmd, cmdmeta.TierWrite)

			switch {
			case len(args) == 1 && baseURL != "":
				return clierr.Usage("pass either <id> or --base-url, not both")
			case len(args) == 1:
				if _, err := f.AI().GetScimConnection(args[0]); err != nil {
					return err
				}

				plan.Add(aicmd.PlanItem{Action: "discover", Method: http.MethodPost, Path: planPath("scim", "connections", "="+args[0], "_discover"),
					Kind: "ScimConnection", ID: args[0]})
				plan.Note("stores what the directory supports on the connection")
			case baseURL != "":
				if err := checkBaseURL(baseURL); err != nil {
					return err
				}

				plan.Add(aicmd.PlanItem{Action: "discover", Method: http.MethodPost, Path: planPath("scim", "connections", "_discover"),
					Kind: "ScimConnection", ID: redact.String(baseURL)})
			default:
				return clierr.Usage("pass <id> or --base-url")
			}

			if ok, err := aicmd.Confirm(f, opts, plan); !ok {
				return err
			}

			raw, err := scimDiscover(f, args, baseURL)
			if err != nil {
				return err
			}

			return printDoc(f, raw, "")
		},
	}

	cmd.Flags().StringVar(&baseURL, "base-url", "", "SCIM base URL to probe (draft; nothing stored)")

	cmdmeta.SecurityRelevant(cmd)

	return write(cmd, &opts, cmdmeta.TierWrite)
}

// scimDiscover refreshes a stored connection's capabilities and reads them
// back, or probes a draft base URL (nothing stored).
func scimDiscover(f *factory.Factory, args []string, baseURL string) ([]byte, error) {
	if len(args) == 0 {
		return f.AI().DiscoverScim(baseURL)
	}

	raw, err := f.AI().RefreshScimCapabilities(args[0])
	if err != nil {
		return nil, err
	}

	return raw, capabilitiesReadBack(f, args[0], raw)
}

// capabilitiesReadBack checks that the connection's stored capabilities
// are what the refresh read (the refresh answers {failure, read}; the
// stored view has the read's shape: live on authz 3.25.3).
func capabilitiesReadBack(f *factory.Factory, id string, refreshed []byte) error {
	read, ok := object(refreshed)["read"].(map[string]any)
	if !ok {
		return nil
	}

	raw, err := f.AI().ScimConnectionCapabilities(id)
	if err != nil {
		return err
	}

	stored := object(raw)

	for _, k := range []string{"outcome", "discovered"} {
		if w, ok := read[k]; ok && fmt.Sprint(w) != fmt.Sprint(stored[k]) {
			return readBackMismatch("stored capabilities "+k, fmt.Sprint(w), fmt.Sprint(stored[k]))
		}
	}

	return nil
}

func newScimSyncStatusCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "status <connectionId>",
		Short:   "Show the SCIM sync status of a connection",
		Long:    "Show the latest sync run of a connection. A connection that never ran exits 5.",
		Example: "  gctl ai authz scim sync status 1129e3dd-8555-4fb9-a892-0944de21ac43 -o json",
		Args:    aicmd.ExactArgs("connectionId"),
		RunE: func(_ *cobra.Command, args []string) error {
			raw, err := f.AI().ScimSyncStatus(args[0])
			if err != nil {
				return err
			}

			return printDoc(f, raw, "id")
		},
	}

	return read(cmd)
}

// readRun reads a run back after a write: by its id when the write answered
// one (GET …/syncs/runs/{runId} serves a RUNNING run too, live on authz
// 3.25.3), else the connection's latest run. The run must belong to the
// connection and be of the kind the write starts; a run that is gone is a
// read-back mismatch (exit 6).
func readRun(f *factory.Factory, connectionID, runID, kind string) (map[string]any, error) {
	var (
		raw []byte
		err error
	)

	if runID != "" {
		raw, err = f.AI().GetScimRun(runID)
	} else {
		raw, err = f.AI().ScimSyncStatus(connectionID)
	}

	switch {
	case err != nil && isNotFound(err):
		return nil, readBackMismatch("the sync run", "present", "absent")
	case err != nil:
		return nil, err
	}

	run := object(raw)

	for k, want := range map[string]string{"id": runID, "connectionId": connectionID, "kind": kind} {
		if got := str(run, k); want != "" && got != want {
			return nil, readBackMismatch("sync run "+k, want, got)
		}
	}

	return run, nil
}

// waitForRun reads the run back (readRun) and polls it until it leaves
// RUNNING or the deadline, so --wait reports the end of this run only.
func waitForRun(f *factory.Factory, connectionID, runID, kind string, wait time.Duration) (map[string]any, error) {
	deadline := time.Now().Add(wait)

	for {
		run, err := readRun(f, connectionID, runID, kind)
		if err != nil {
			return nil, err
		}

		if str(run, "status") != "RUNNING" || !time.Now().Before(deadline) {
			return run, nil
		}

		time.Sleep(min(pollInterval, time.Until(deadline)))
	}
}

func runAction(f *factory.Factory, run map[string]any, status string) error {
	if s := strings.ToLower(str(run, "status")); s != "" && s != "running" {
		status = s
	}

	fields := map[string]any{
		"connectionId": str(run, "connectionId"), "runStatus": str(run, "status"), "kind": str(run, "kind"),
		"processed": run["processed"], "cancelRequested": run["cancelRequested"],
	}

	// What the run wrote, so an agent does not need a run get: the counters
	// and the error of a run that failed (live keys on authz 3.25.3).
	for _, k := range []string{"created", "updated", "unchanged", "deactivated", "deleted", "skippedTotal", "error"} {
		if v, ok := run[k]; ok && v != nil {
			fields[k] = v
		}
	}

	return aicmd.PrintAction(f, aicmd.Action{ID: str(run, "id"), Status: status, Target: targetPtr(f), Fields: fields})
}

// scimPurgeTypes are the entity types a purge of the scope deletes: the
// authz module purges PRINCIPAL entities of type User (USERS), Group
// (GROUPS) or both that carry the connection's source (authz 3.25.3).
func scimPurgeTypes(scope string) []string {
	switch scope {
	case "USERS":
		return []string{"User"}
	case "GROUPS":
		return []string{"Group"}
	default:
		return []string{"User", "Group"}
	}
}

// scimPrincipals counts, per entity type, the principals a purge of the
// scope would delete now. Only a SCIM sync writes principals with a SCIM
// source (the server refuses that source on a manual entity), so the
// counts are the purge's blast radius.
func scimPrincipals(f *factory.Factory, source, scope string) (map[string]int, error) {
	if source == "" {
		return nil, clierr.Conflict("the SCIM connection has no source, so the principals a purge deletes cannot be counted")
	}

	counts := map[string]int{}

	for _, t := range scimPurgeTypes(scope) {
		page, err := f.AI().ListAuthzEntities(gamma.ListOpts{Page: 1, PerPage: 1},
			gamma.AuthzEntityFilter{Kind: "PRINCIPAL", EntityType: t, Source: source})
		if err != nil {
			return nil, err
		}

		counts[t] = page.TotalCount
	}

	return counts, nil
}

// countsText is "User 3, Group 1" in scope order.
func countsText(scope string, counts map[string]int) string {
	parts := make([]string, 0, len(counts))
	for _, t := range scimPurgeTypes(scope) {
		parts = append(parts, fmt.Sprintf("%s %d", t, counts[t]))
	}

	return strings.Join(parts, ", ")
}

func newScimSyncStartCmd(f *factory.Factory) *cobra.Command {
	var (
		full bool
		wait time.Duration
		opts aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "start <connectionId>",
		Short: "Start a SCIM sync",
		Long: "Start a sync from the connection's directory. It writes principals (users and groups) and their " +
			"group links, so it is security-relevant. A missing connection exits 5; a disabled connection or a sync " +
			"already running exits 6. The started run is read back by its id; --wait polls that run until it ends or " +
			"the duration passes.",
		Example: `  gctl ai authz scim sync start 1129e3dd-8555-4fb9-a892-0944de21ac43 --dry-run -o json
  gctl ai authz scim sync start 1129e3dd-8555-4fb9-a892-0944de21ac43 --full --wait 2m`,
		Args: aicmd.ExactArgs("connectionId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]

			conn, err := f.AI().GetScimConnection(id)
			if err != nil {
				return err
			}

			// The server refuses a sync of a disabled connection (409
			// ScimConnectionDisabled, live on authz 3.25.3): say so before the
			// plan instead of a misleading "a sync is running".
			if enabled, _ := object(conn)["enabled"].(bool); !enabled {
				return clierr.Conflict("SCIM connection %q is disabled, so it cannot sync", clierr.Sanitize(id)).
					WithHint("enable it first: gctl ai authz scim connection update " + hintID(id, "<connectionId>") + " --enabled true")
			}

			plan := newPlan(f, cmd, cmdmeta.TierWrite).Add(aicmd.PlanItem{Action: "sync", Method: http.MethodPost, Path: planPath("scim", "syncs", "="+id),
				Kind: "ScimSync", ID: id, Description: fmt.Sprintf("full=%t", full), BeforeDigest: aicmd.BeforeDigest(conn)})
			plan.Note("the sync writes principals with the source " + str(object(conn), "source") + " and their group links")

			if ok, ierr := aicmd.Confirm(f, opts, plan); !ok {
				return ierr
			}

			started, err := f.AI().StartScimSync(id, full)
			if err != nil {
				if e := clierr.Classify(err); e.Code == clierr.CodeConflict {
					return e.WithHint("a sync is running: watch it with 'gctl ai authz scim sync status " + hintID(id, "<connectionId>") + "'")
				}

				return err
			}

			run, err := waitForRun(f, id, str(object(started), "id"), "SYNC", wait)
			if err != nil {
				return err
			}

			return runAction(f, run, "started")
		},
	}

	cmd.Flags().BoolVar(&full, "full", false, "Run a full sync instead of an incremental one")
	cmd.Flags().DurationVar(&wait, "wait", 0, "Wait up to this long for the run to end (for example 2m)")
	cmdmeta.SecurityRelevant(cmd)

	return write(cmd, &opts, cmdmeta.TierWrite)
}

func newScimSyncCancelCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "cancel <connectionId>",
		Short: "Cancel a running SCIM sync",
		Long: "Ask the running sync of a connection to stop at its next page, then read that run back. It deletes " +
			"nothing. A missing connection exits 5; no running sync exits 6.",
		Example: `  gctl ai authz scim sync cancel 1129e3dd-8555-4fb9-a892-0944de21ac43
  gctl ai authz scim sync cancel 1129e3dd-8555-4fb9-a892-0944de21ac43 --dry-run -o json`,
		Args: aicmd.ExactArgs("connectionId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]

			// The status route answers the same 404 for a connection that is
			// gone and one that never ran (live on authz 3.25.3): read the
			// connection first, so a gone one exits 5.
			if _, err := f.AI().GetScimConnection(id); err != nil {
				return err
			}

			raw, err := f.AI().ScimSyncStatus(id)
			if err != nil && !isNotFound(err) {
				return err
			}

			before := object(raw)
			if err != nil || str(before, "status") != "RUNNING" {
				return clierr.Conflict("connection %q has no sync running", clierr.Sanitize(id))
			}

			// The digest names the run, not its counters: a running run's
			// counters move between the dry run and the confirmed run.
			plan := newPlan(f, cmd, cmdmeta.TierWrite).Add(aicmd.PlanItem{Action: "cancel", Method: http.MethodDelete, Path: planPath("scim", "syncs", "="+id),
				Kind: "ScimSync", ID: id, Description: "run " + str(before, "id"),
				BeforeDigest: aicmd.BodyDigest(map[string]any{"id": before["id"], "connectionId": before["connectionId"], "status": before["status"]})})

			if ok, ierr := aicmd.Confirm(f, opts, plan); !ok {
				return ierr
			}

			if ierr := f.AI().CancelScimSync(id); ierr != nil {
				return ierr
			}

			run, err := readRun(f, id, str(before, "id"), "")
			if err != nil {
				return err
			}

			if c, _ := run["cancelRequested"].(bool); !c && str(run, "status") != "CANCELED" {
				return readBackMismatch("sync cancelRequested", "true", "false")
			}

			return runAction(f, run, "cancel-requested")
		},
	}

	cmdmeta.SecurityRelevant(cmd)

	return write(cmd, &opts, cmdmeta.TierWrite)
}

func newScimSyncPurgeCmd(f *factory.Factory) *cobra.Command {
	var (
		scope string
		wait  time.Duration
		opts  aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "purge <connectionId>",
		Short: "Purge the principals a SCIM sync imported",
		Long: "Delete the principals (users, groups or both) the connection's syncs imported. Dangerous: policies " +
			"that name them stop matching. The connection must be disabled first (an enabled one exits 6; a missing " +
			"one exits 5). The plan counts the principals of the scope that carry the connection's source (the " +
			"confirm token is bound to that count). The purge run is read back by its id; --wait polls it until " +
			"it ends and then checks that no principal of the scope is left (exit 6 if one is).",
		Example: `  gctl ai authz scim sync purge 1129e3dd-8555-4fb9-a892-0944de21ac43 --scope BOTH --dry-run -o json
  gctl ai authz scim sync purge 1129e3dd-8555-4fb9-a892-0944de21ac43 --scope USERS --confirm <token>`,
		Args: aicmd.ExactArgs("connectionId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]

			s, err := enumFlag("scope", scope, scimScopes...)
			if err != nil {
				return err
			}

			if s == "" {
				return clierr.Usage("--scope USERS, GROUPS or BOTH is required")
			}

			conn, err := f.AI().GetScimConnection(id)
			if err != nil {
				return err
			}

			// The server purges only a disabled connection (409
			// ScimConnectionEnabled, live on authz 3.25.3), so a scheduled
			// sync cannot re-import what the purge removes.
			if enabled, _ := object(conn)["enabled"].(bool); enabled {
				return clierr.Conflict("SCIM connection %q is enabled: disable it before purging its principals", clierr.Sanitize(id)).
					WithHint("gctl ai authz scim connection update " + hintID(id, "<connectionId>") + " --enabled false (dangerous: it needs --confirm)")
			}

			source := str(object(conn), "source")

			counts, err := scimPrincipals(f, source, s)
			if err != nil {
				return err
			}

			// The token is bound to the connection and to how many principals
			// the purge deletes: a token approved for 0 is void once a sync
			// has written some.
			plan := newPlan(f, cmd, cmdmeta.TierDangerous).Add(aicmd.PlanItem{Action: "purge", Method: http.MethodPost,
				Path: planPath("scim", "syncs", "="+id, "_purge"), Kind: "ScimSync", ID: id, Description: "scope " + s,
				BeforeDigest: aicmd.BodyDigest(map[string]any{"connection": aicmd.BeforeDigest(conn), "principals": counts})})
			plan.Note("deletes the " + strings.ToLower(s) + " principals with the source " + source + " (" + countsText(s, counts) + " now)")

			if total(counts) == 0 {
				plan.Note("no principal carries that source now: the run deletes nothing (it is still recorded as a PURGE run)")
			}

			if ok, ierr := aicmd.Confirm(f, opts, plan); !ok {
				return ierr
			}

			return runScimPurge(f, id, source, s, wait)
		},
	}

	cmd.Flags().StringVar(&scope, "scope", "", "USERS, GROUPS or BOTH (required)")
	cmd.Flags().DurationVar(&wait, "wait", 0, "Wait up to this long for the purge to end, then check that no principal of the scope is left (for example 1m)")
	cmdmeta.FlagEnum(cmd, "scope", scimScopes...)

	return dangerous(cmd, &opts)
}

// runScimPurge sends the purge and reads its run back by id; with --wait it
// follows the run to its end and, once it succeeded, re-counts the
// principals of the scope: any left is a read-back mismatch (exit 6).
func runScimPurge(f *factory.Factory, id, source, scope string, wait time.Duration) error {
	raw, err := f.AI().PurgeScimSync(id, scope)
	if err != nil {
		return err
	}

	run, err := waitForRun(f, id, str(object(raw), "id"), "PURGE", wait)
	if err != nil {
		return err
	}

	if wait > 0 && str(run, "status") == "SUCCESS" {
		left, err := scimPrincipals(f, source, scope)
		if err != nil {
			return err
		}

		if n := total(left); n != 0 {
			return readBackMismatch("principals with the source "+source+" after the purge", "0", countsText(scope, left))
		}
	}

	return runAction(f, run, "purge-started")
}

// total sums the counts.
func total(counts map[string]int) int {
	n := 0
	for _, c := range counts {
		n += c
	}

	return n
}

var scimRunColumns = []aicmd.Column{
	col("connection", "connectionId"), col("kind", "kind"), col("status", "status"), col("processed", "processed"),
	col("started", "startedAt"), col("id", "id"),
}

func newScimRunListCmd(f *factory.Factory) *cobra.Command {
	var (
		po             aicmd.PageOpts
		latest         bool
		conns, statusF []string
	)

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List SCIM sync runs",
		Long:  "List SCIM sync runs (paged; filtered on the server). --latest lists the latest run of every connection instead.",
		Example: `  gctl ai authz scim run list
  gctl ai authz scim run list --connection 1129e3dd-8555-4fb9-a892-0944de21ac43 --status FAILED -o json
  gctl ai authz scim run list --latest`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if latest {
				page, err := f.AI().LatestScimRuns()
				if err != nil {
					return err
				}

				return printPage(f, page, "id", scimRunColumns)
			}

			opts, err := pageOpts(po)
			if err != nil {
				return err
			}

			for _, c := range conns {
				if ierr := client.ValidateUUID(c); ierr != nil {
					return clierr.Usage("invalid --connection %q: want a connection id (UUID)", clierr.Sanitize(c))
				}
			}

			statuses := make([]string, 0, len(statusF))

			for _, s := range statusF {
				v, ierr := enumFlag("status", s, scimStatuses...)
				if ierr != nil {
					return ierr
				}

				statuses = append(statuses, v)
			}

			page, err := f.AI().ListScimRuns(opts, conns, statuses)
			if err != nil {
				return err
			}

			return printPage(f, page, "id", scimRunColumns)
		},
	}

	aicmd.AddPageFlags(cmd, &po)
	cmd.Flags().BoolVar(&latest, "latest", false, "List the latest run of every connection")
	cmd.Flags().StringArrayVar(&conns, "connection", nil, "Only runs of this connection id (repeatable)")
	cmd.Flags().StringArrayVar(&statusF, "status", nil, "Only runs in this status (repeatable): "+strings.Join(scimStatuses, ", "))
	cmdmeta.FlagEnum(cmd, "status", scimStatuses...)

	return read(cmd)
}

func newScimRunGetCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "get <runId>",
		Short:   "Show a SCIM sync run",
		Long:    "Show one SCIM sync run, with its changed and skipped entries.",
		Example: "  gctl ai authz scim run get 5d1c2a8e-1b2c-4d3e-8f90-123456789abc -o json",
		Args:    aicmd.ExactArgs("runId"),
		RunE: func(_ *cobra.Command, args []string) error {
			raw, err := f.AI().GetScimRun(args[0])
			if err != nil {
				return err
			}

			return printDoc(f, raw, "id")
		},
	}

	return read(cmd)
}

func runScimConnUpdate(f *factory.Factory, cmd *cobra.Command, args []string, in scimConnInput, opts aicmd.ConfirmOpts) error {
	id := args[0]

	patch, token, err := in.body(f, cmd)
	if err != nil {
		return err
	}

	if _, ok := patch["slug"]; ok {
		return clierr.Usage("the slug is fixed at creation")
	}

	before, err := f.AI().GetScimConnection(id)
	if err != nil {
		return err
	}

	cur := object(before)

	var changed []string

	for _, k := range sortedKeys(patch) {
		if !sameJSON(toAny(patch[k]), toAny(cur[k])) {
			changed = append(changed, k)
		}
	}

	if token != "" {
		changed = append(changed, "token")
	}

	if len(changed) == 0 && !opts.DryRun {
		return scimConnReadBack(f, id, "unchanged", nil)
	}

	plan := newPlan(f, cmd, cmdmeta.TierWrite)

	for _, why := range scimEscalations(cur, patch, changed, token != "") {
		plan.Tier = cmdmeta.TierDangerous
		plan.Note(why)
	}

	if len(changed) > 0 {
		plan.Add(aicmd.PlanItem{Action: "update", Method: http.MethodPut, Path: planPath("scim", "connections", "="+id),
			Kind: "ScimConnection", ID: id, Description: "change " + strings.Join(changed, ", "),
			BeforeDigest: aicmd.BeforeDigest(before), BodyDigest: aicmd.BodyDigest(patch)})
	}

	if ok, err := aicmd.Confirm(f, opts, plan); !ok {
		return err
	}

	if _, err := f.AI().UpdateScimConnection(id, patch, token); err != nil {
		return err
	}

	return scimConnReadBack(f, id, "updated", patch)
}

// pinStoredBaseURL: with a connection id the server probes with the stored
// token, so only the connection's stored base URL may be probed (review
// SR-WP2-03). It fills baseUrl with the stored one.
func pinStoredBaseURL(f *factory.Factory, body map[string]any) error {
	id := str(body, "connectionId")
	if id == "" {
		return nil
	}

	raw, err := f.AI().GetScimConnection(id)
	if err != nil {
		return err
	}

	stored := str(object(raw), "baseUrl")

	switch {
	case stored == "" || redact.ContainsMask(stored):
		return clierr.Usage("the stored base URL of the connection cannot be read back, so it cannot be probed with the stored token")
	case str(body, "baseUrl") != "" && !sameBaseURL(str(body, "baseUrl"), stored):
		return clierr.Usage("--connection-id probes with the stored token, so only the connection's stored base URL may be probed").
			WithHint("drop --base-url, or pass a token with --token-stdin and no --connection-id to probe another URL")
	}

	body["baseUrl"] = stored

	return nil
}

func runScimConnTest(f *factory.Factory, cmd *cobra.Command, file, baseURL, connID string, tokenStdin bool, opts aicmd.ConfirmOpts) error {
	body := map[string]any{}

	if file != "" {
		m, err := readJSONObject(f, file)
		if err != nil {
			return err
		}

		body = m
	}

	if baseURL != "" {
		body["baseUrl"] = baseURL
	}

	if connID != "" {
		body["connectionId"] = connID
	}

	if tokenStdin {
		t, err := readTokenStdin(f)
		if err != nil {
			return err
		}

		body["token"] = t
	}

	if err := checkBaseURL(str(body, "baseUrl")); err != nil {
		return err
	}

	if err := pinStoredBaseURL(f, body); err != nil {
		return err
	}

	if str(body, "baseUrl") == "" {
		return clierr.Usage("--base-url (or baseUrl in -f) is required")
	}

	digest := map[string]any{}
	for k, v := range body {
		if k != "token" {
			digest[k] = v
		}
	}

	plan := newPlan(f, cmd, cmdmeta.TierWrite).Add(aicmd.PlanItem{Action: "test", Method: http.MethodPost,
		Path: planPath("scim", "connections", "_test"), Kind: "ScimConnection", ID: redact.String(str(body, "baseUrl")), BodyDigest: aicmd.BodyDigest(digest)})
	plan.Note("the server calls the directory; nothing is stored unless --connection-id is given")

	if ok, err := aicmd.Confirm(f, opts, plan); !ok {
		return err
	}

	raw, _ := json.Marshal(body)

	res, err := f.AI().TestScimConnection(raw)
	if err != nil {
		return err
	}

	if connID == "" {
		return printDoc(f, res, "")
	}

	return storedCapabilitiesReadBack(f, connID, res)
}

// storedCapabilitiesReadBack reads back what a probe of a stored connection
// stores. The server runs a discovery of its own beside the probe and keeps
// its result on the connection (authz 3.25.3), so the probe answer has no
// field to compare with: the stored view must exist and is printed under
// storedCapabilities. A connection gone after the probe is exit 6.
func storedCapabilitiesReadBack(f *factory.Factory, connID string, res []byte) error {
	caps, err := f.AI().ScimConnectionCapabilities(connID)

	switch {
	case err != nil && isNotFound(err):
		return readBackMismatch("the stored capabilities", "present", "absent")
	case err != nil:
		return err
	}

	stored := object(caps)
	if _, ok := stored["outcome"]; !ok {
		return readBackMismatch("the stored capabilities outcome", "present", "absent")
	}

	out := object(res)
	out["storedCapabilities"] = stored

	return printValue(f, out)
}
